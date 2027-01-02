package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	strictjson "sigs.k8s.io/json"
)

// #925 removed this manually installed CronJob from source. It has no
// Switchyard service binding. Never relax the service hold validator for it.
const (
	pauseCleanupOp   = "ops.jobs.pause-retired-cleanup"
	cleanupNamespace = "enclii"
	cleanupJob       = "replicaset-cleanup"
	// Source: the command and pinned image in e1fe6fae^, before #925.
	cleanupScriptSHA = "sha256:912714c7785c942164af2bce838b3b426319096fc88c53c68efe413d8ec63b9b"
	cleanupImage     = "docker.io/bitnamilegacy/kubectl:1.33.4@sha256:ed0b31a0508da84ee655c5c6e01bd3897fc56ad6cf69debb27fa1893a06d2246"
)

type pauseCleanupRequest struct {
	Operation string `json:"operation"`
	DryRun    *bool  `json:"dry_run"`
	Reason    string `json:"reason"`
	Args      *struct {
		UID     string `json:"expect_uid"`
		Version string `json:"expect_resource_version"`
	} `json:"args"`
}

func (h *Handler) pauseRetiredCleanup(c *gin.Context) {
	var req pauseCleanupRequest
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	issues, decodeErr := strictjson.UnmarshalStrict(raw, &req, strictjson.DisallowUnknownFields, strictjson.DisallowDuplicateFields)
	if err != nil || decodeErr != nil || len(issues) != 0 || req.Operation != pauseCleanupOp || req.DryRun == nil ||
		(*req.DryRun && (req.Args != nil || req.Reason != "")) ||
		(!*req.DryRun && (req.Args == nil || req.Args.UID == "" || req.Args.Version == "" || strings.TrimSpace(req.Reason) == "")) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "expected a fixed cleanup plan or a reason and reviewed UID and resourceVersion for apply"})
		return
	}
	resp, status := h.reviewCleanupPause(c.Request.Context(), req, opsActorFromContext(c), cleanupScriptSHA)
	h.writeOperatorResult(c, status, resp)
}

// Reject replacements, active runs, ownership changes and different payloads.
// Only the fixed digest above reaches this comparison from the route.
func retiredCleanupMatches(job *batchv1.CronJob, scriptSHA string) bool {
	if job == nil || job.Name != cleanupJob || job.Namespace != cleanupNamespace ||
		job.UID == "" || job.ResourceVersion == "" || job.DeletionTimestamp != nil ||
		job.CreationTimestamp.IsZero() || !job.CreationTimestamp.Time.Before(time.Date(2026, 11, 4, 10, 51, 7, 0, time.UTC)) ||
		len(job.OwnerReferences) != 0 || len(job.Status.Active) != 0 ||
		job.Spec.Schedule != "0 4 * * 0" || job.Spec.TimeZone != nil || job.Spec.ConcurrencyPolicy != batchv1.ForbidConcurrent ||
		!maps.Equal(job.Labels, map[string]string{
			"app": cleanupJob, "app.kubernetes.io/name": cleanupJob,
			"app.kubernetes.io/component": "maintenance", "app.kubernetes.io/part-of": cleanupNamespace,
		}) {
		return false
	}
	for key := range job.Annotations {
		if key != "kubectl.kubernetes.io/last-applied-configuration" {
			return false
		}
	}
	template := job.Spec.JobTemplate.Spec
	pod := template.Template.Spec
	if template.ActiveDeadlineSeconds == nil || *template.ActiveDeadlineSeconds != 300 ||
		pod.ServiceAccountName != cleanupJob || pod.RestartPolicy != corev1.RestartPolicyNever ||
		len(pod.InitContainers) != 0 || len(pod.Containers) != 1 {
		return false
	}
	container := pod.Containers[0]
	return container.Name == "cleanup" && container.Image == cleanupImage && len(container.Args) == 0 &&
		len(container.Command) == 3 && container.Command[0] == "/bin/sh" && container.Command[1] == "-c" &&
		fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(container.Command[2]))) == scriptSHA
}

func (h *Handler) reviewCleanupPause(ctx context.Context, req pauseCleanupRequest, actor opsActor, scriptSHA string) (operatorOperationResponse, int) {
	resp := operatorOperationResponse{Operation: pauseCleanupOp, OperationID: uuid.NewString(), DryRun: *req.DryRun, Status: "failed"}
	client := h.opsKubeClient()
	if client == nil {
		resp.Summary = "CronJob client unavailable"
		return resp, http.StatusServiceUnavailable
	}
	jobs := client.BatchV1().CronJobs(cleanupNamespace)
	job, err := jobs.Get(ctx, cleanupJob, metav1.GetOptions{})
	if err != nil {
		resp.Summary = "could not read the retired cleanup schedule"
		return resp, http.StatusFailedDependency
	}
	if !retiredCleanupMatches(job, scriptSHA) {
		resp.Summary = "the schedule is active or its identity differs from the retired job"
		return resp, http.StatusConflict
	}
	paused := job.Spec.Suspend != nil && *job.Spec.Suspend
	resp.Data = map[string]any{"namespace": cleanupNamespace, "name": cleanupJob, "uid": job.UID,
		"resourceVersion": job.ResourceVersion, "schedule": job.Spec.Schedule, "suspended": paused}
	if resp.DryRun {
		resp.Status, resp.Summary = "planned", "only spec.suspend would be set to true"
		if paused {
			resp.Summary = "already suspended, no change needed"
		}
		return resp, http.StatusOK
	}
	if string(job.UID) != req.Args.UID || job.ResourceVersion != req.Args.Version || paused {
		resp.Summary = "schedule changed or already suspended, review a fresh plan"
		return resp, http.StatusConflict
	}
	details := map[string]any{"namespace": cleanupNamespace, "operation_id": resp.OperationID,
		"reviewed_resource_version": job.ResourceVersion, "reason": strings.TrimSpace(req.Reason)}
	audit := func(outcome string) (string, error) {
		return h.writeOpsAuditResource(ctx, actor, pauseCleanupOp, outcome, "cronjob", string(job.UID), cleanupJob, details)
	}
	if resp.AuditID, err = audit("requested"); err != nil {
		resp.Summary = "could not record the request, nothing changed"
		return resp, http.StatusServiceUnavailable
	}
	details["request_audit_id"] = resp.AuditID
	// Test both preconditions in the same request as the only mutation. An
	// add also covers a legacy CronJob with the optional field absent.
	patch, err := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": job.UID},
		{"op": "test", "path": "/metadata/resourceVersion", "value": job.ResourceVersion},
		{"op": "add", "path": "/spec/suspend", "value": true},
	})
	if err == nil {
		_, err = jobs.Patch(ctx, cleanupJob, types.JSONPatchType, patch, metav1.PatchOptions{})
	}
	confirmed := false
	if err == nil {
		current, readErr := jobs.Get(ctx, cleanupJob, metav1.GetOptions{})
		wanted := job.Spec.DeepCopy()
		yes := true
		wanted.Suspend = &yes
		confirmed = readErr == nil && retiredCleanupMatches(current, scriptSHA) && current.UID == job.UID &&
			equality.Semantic.DeepEqual(*wanted, current.Spec)
	}
	outcome, status := "failure", http.StatusFailedDependency
	resp.Summary = "pause unconfirmed, inspect a fresh plan before any retry"
	resp.Data = nil
	if confirmed {
		outcome, status = "success", http.StatusOK
		resp.Status, resp.Summary = "succeeded", "retired cleanup schedule confirmed suspended"
	}
	if _, auditErr := audit(outcome); auditErr != nil {
		resp.Warnings = append(resp.Warnings, "outcome audit unavailable, retain the request audit ID")
	}
	return resp, status
}
