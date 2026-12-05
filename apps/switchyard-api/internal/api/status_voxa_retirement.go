package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
)

const voxaStatusRetirementAction = "status.retire_voxa_staging"

type voxaStatusRow struct {
	Name  string `json:"name"`
	Group string `json:"group"`
	URL   string `json:"url"`
}

var retiredVoxaStatusRows = [...]voxaStatusRow{
	{Name: "Voxa Staging", Group: "Voxa", URL: "https://voxa-staging.madfam.io/api/health"},
	{Name: "Voxa API Staging", Group: "Voxa", URL: "https://voxa-api-staging.madfam.io/health"},
}

type voxaStatusRetirementRequest struct {
	DryRun       *bool  `json:"dry_run"`
	ExpectedPlan string `json:"expect_plan_sha256"`
	Reason       string `json:"reason"`
}

type voxaStatusRetirementPlan struct {
	SourceBlobSHA string          `json:"source_blob_sha"`
	ConfigMap     string          `json:"configmap"`
	Before        int             `json:"service_count_before"`
	After         int             `json:"service_count_after"`
	Remove        []voxaStatusRow `json:"remove"`
	PlanSHA256    string          `json:"plan_sha256,omitempty"`
}

func parseVoxaStatusRetirementRequest(body []byte) (voxaStatusRetirementRequest, bool) {
	var req voxaStatusRetirementRequest
	var fields map[string]json.RawMessage
	if k8s.DecodeInitialBootstrapJSON(body, &fields) != nil ||
		k8s.DecodeInitialBootstrapJSON(body, &req) != nil ||
		req.DryRun == nil || fields["dry_run"] == nil {
		return req, false
	}
	if *req.DryRun {
		return req, len(fields) == 1
	}
	return req, len(fields) == 3 && fields["expect_plan_sha256"] != nil && fields["reason"] != nil &&
		isLowerHex(req.ExpectedPlan, 64) && req.Reason != "" && len(req.Reason) <= 512 &&
		strings.TrimSpace(req.Reason) == req.Reason && strings.IndexFunc(req.Reason, unicode.IsControl) < 0
}

func isLowerHex(text string, length int) bool {
	return len(text) == length && strings.Trim(text, "0123456789abcdef") == ""
}

// Read the current owning manifest without the status projection's snapshot fallback.
// A staging deployment declared again under the same status identity or host is protected.
func voxaProtectedStatusRows(content string) (map[voxaStatusRow]bool, error) {
	const repo = "madfam-org/voxa"
	docs, err := manifest.ParseEncliiYAMLDocuments([]byte(content))
	if err != nil {
		return nil, err
	}
	declared := make(map[string]bool)
	hosts := make(map[string]bool)
	for _, doc := range docs {
		for _, entry := range statusEntriesForDocument(doc, repo) {
			declared[statusEntryIdentity(entry)] = true
			if parsed, err := url.Parse(entry.URL); err == nil && parsed.Hostname() != "" {
				hosts[strings.ToLower(parsed.Hostname())] = true
			}
		}
		for _, domain := range doc.Spec.Domains {
			hosts[strings.ToLower(domain.Name)] = true
		}
	}
	for _, name := range []string{"Voxa", "Voxa App", "Voxa API"} {
		if !declared[statusEntryIdentity(statusServiceEntry{Name: name, Group: "Voxa"})] {
			return nil, errors.New("current Voxa production status declarations missing")
		}
	}

	protected := make(map[voxaStatusRow]bool)
	for _, row := range retiredVoxaStatusRows {
		parsed, _ := url.Parse(row.URL)
		protected[row] = declared[statusEntryIdentity(statusServiceEntry{Name: row.Name, Group: row.Group})] ||
			hosts[parsed.Hostname()]
	}
	return protected, nil
}

func planVoxaStatusRetirement(raw string, protected map[voxaStatusRow]bool) ([]byte, []voxaStatusRow, int, error) {
	var rows []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &rows); err != nil || rows == nil {
		return nil, nil, 0, errors.New("expected a services-config JSON array")
	}

	remaining := make([]json.RawMessage, 0, len(rows))
	remove := make([]voxaStatusRow, 0, len(retiredVoxaStatusRows))
	seen := make(map[voxaStatusRow]bool)
	for _, item := range rows {
		var row voxaStatusRow
		if err := json.Unmarshal(item, &row); err != nil {
			return nil, nil, 0, errors.New("invalid services-config row")
		}
		if (row == retiredVoxaStatusRows[0] || row == retiredVoxaStatusRows[1]) && !protected[row] {
			if seen[row] {
				return nil, nil, 0, errors.New("duplicate retired Voxa row")
			}
			seen[row] = true
			remove = append(remove, row)
			continue
		}
		remaining = append(remaining, item)
	}

	if len(remove) == 0 {
		return []byte(raw), remove, len(rows), nil
	}
	if len(remaining) < minimumStatusServiceCount(statusSiteMadfam) {
		return nil, nil, 0, errors.New("MADFAM status minimum service count would be breached")
	}
	next, err := json.MarshalIndent(remaining, "    ", "  ")
	return next, remove, len(rows), err
}

func (h *Handler) RetireVoxaStagingStatus(c *gin.Context) {
	h.retireVoxaStagingStatus(c, func(ctx context.Context) (string, string, error) {
		return getGitHubFileContent(ctx, h.config.GitHubToken, "madfam-org", "voxa", "enclii.yaml", "main")
	})
}

func (h *Handler) retireVoxaStagingStatus(c *gin.Context, readSource func(context.Context) (string, string, error)) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 2048))
	req, ok := parseVoxaStatusRetirementRequest(body)
	if err != nil || !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "explicit dry_run or reviewed plan SHA and reason required"})
		return
	}
	kube := h.opsKubeClient()
	if h.config == nil || kube == nil || h.statusProjectionMode() != statusProjectionModeRuntime ||
		h.statusConfigNamespace() != defaultStatusConfigNamespace {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MADFAM runtime status projection unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	name := statusSiteMadfam.configmapName()
	maps := kube.CoreV1().ConfigMaps(defaultStatusConfigNamespace)
	current, err := maps.Get(ctx, name, metav1.GetOptions{})
	if err != nil || current.UID == "" || current.ResourceVersion == "" || current.DeletionTimestamp != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "live MADFAM status ConfigMap unavailable"})
		return
	}
	content, blob, err := readSource(ctx)
	if err != nil || !isLowerHex(blob, 40) {
		c.JSON(http.StatusBadGateway, gin.H{"error": "current Voxa source unavailable"})
		return
	}
	protected, err := voxaProtectedStatusRows(content)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "current Voxa status declarations could not be verified"})
		return
	}
	raw := current.Data["services-config"]
	next, remove, before, err := planVoxaStatusRetirement(raw, protected)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	plan := voxaStatusRetirementPlan{
		SourceBlobSHA: blob, ConfigMap: statusConfigMapRef(defaultStatusConfigNamespace, statusSiteMadfam),
		Before: before, After: before - len(remove), Remove: remove,
	}
	// Bind the reviewed rows to this incarnation, version and content of the
	// live ConfigMap and the freshly verified contents of Voxa's main manifest.
	plan.PlanSHA256 = voxaRetirementFingerprint(plan, string(current.UID), current.ResourceVersion, raw)
	response := gin.H{"dry_run": *req.DryRun, "plan": plan}
	if *req.DryRun {
		c.JSON(http.StatusOK, response)
		return
	}
	if req.ExpectedPlan != plan.PlanSHA256 || len(remove) == 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "review a fresh nonempty retirement plan"})
		return
	}

	actor := opsActorFromContext(c)
	details := map[string]any{
		"reason": req.Reason, "plan": plan, "previous_resource_version": current.ResourceVersion,
	}
	auditID, err := h.writeOpsAuditResource(ctx, actor, voxaStatusRetirementAction, "requested", "configmap", string(current.UID), name, details)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "retirement audit unavailable"})
		return
	}
	// Update uses the observed resourceVersion as a Kubernetes compare-and-swap.
	// Never retry a conflict with a different plan.
	current.Data["services-config"] = string(next)
	updated, updateErr := maps.Update(ctx, current, metav1.UpdateOptions{})
	details["request_audit_id"] = auditID
	response["audit_id"] = auditID

	outcome, code := "success", http.StatusOK
	if updateErr != nil {
		outcome, code = "failure", http.StatusBadGateway
		response["error"] = "retirement update was not confirmed; review a fresh dry run"
		if apierrors.IsConflict(updateErr) {
			code = http.StatusConflict
		}
	} else {
		details["resource_version"] = updated.ResourceVersion
		response["resource_version"] = updated.ResourceVersion
	}
	if _, err := h.writeOpsAuditResource(ctx, actor, voxaStatusRetirementAction, outcome, "configmap", string(current.UID), name, details); err != nil {
		response["warning"] = "result audit unavailable; request audit was preserved"
	}
	c.JSON(code, response)
}

func voxaRetirementFingerprint(plan voxaStatusRetirementPlan, uid, version, raw string) string {
	data, _ := json.Marshal(plan)
	payload := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s", voxaStatusRetirementAction, uid, version, data, raw)
	hash := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(hash[:])
}
