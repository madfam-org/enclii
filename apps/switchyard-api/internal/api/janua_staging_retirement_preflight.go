package api

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastageretire"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// januaRetireListLimit makes an oversized collection a continued, therefore
// unknown, read instead of an unbounded one.
const januaRetireListLimit = 500

// januaRetireReader is the preflight's only dynamic adapter: a named GET of the
// six ordered coordinates and a namespaced LIST of the fixed collections. It
// has no create, update, patch or delete path.
type januaRetireReader struct{ client dynamic.Interface }

func (r januaRetireReader) Get(ctx context.Context, resource schema.GroupVersionResource, namespace, name string) (*unstructured.Unstructured, error) {
	for _, coordinate := range januastageretire.Order() {
		if coordinate.Resource == resource && coordinate.Namespace == namespace && coordinate.Name == name {
			return r.client.Resource(resource).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		}
	}
	return nil, januastage.ErrRefused
}

func (r januaRetireReader) List(ctx context.Context, resource schema.GroupVersionResource, namespace string) (*unstructured.UnstructuredList, error) {
	if allowed, ok := januastageretire.Lists()[resource]; !ok || allowed != namespace {
		return nil, januastage.ErrRefused
	}
	return r.client.Resource(resource).Namespace(namespace).List(ctx, metav1.ListOptions{Limit: januaRetireListLimit})
}

// JanuaInertRetirementPreflight is read-only evidence for a later, separately
// reviewed retirement. It authorizes nothing and returns only counts,
// booleans, closed reason codes and one SHA-256 fingerprint.
func (h *Handler) JanuaInertRetirementPreflight(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	id, idOK := canonicalStagingIntentID(c.Param("operation_id"))
	actor, actorOK := canonicalStagingIntentID(c.GetString("user_id"))
	if !idOK || !actorOK || c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery ||
		c.Request.ContentLength != 0 || len(c.Request.TransferEncoding) != 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "exact_inert_operation_required"})
		return
	}
	if c.Request.Body != nil {
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1))
		if err != nil || len(body) != 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "exact_inert_operation_required"})
			return
		}
	}
	intent, ok := h.januaStagingIntentStore(c)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	operation, err := januastage.Store{DB: h.repos.DB()}.LoadOperation(ctx, id, actor, intent.ProjectID)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, sql.ErrNoRows) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": "inert_retirement_preflight_unavailable"})
		return
	}
	if h.k8sClient == nil || h.k8sClient.DynamicClient == nil || h.k8sClient.Kube() == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "inert_retirement_preflight_unavailable"})
		return
	}
	observed, err := h.readJanuaStageNamespace(ctx, januastage.Namespace, operation.Plan.ProjectID)
	namespace := januastageretire.NamespaceEvidence{
		Read: err == nil, Owned: observed.State == "OWNED", UID: observed.UID,
		BaselineExact: observed.DNSOnlyBaseline == "EXACT_OWNED", BaselineUID: observed.BaselineUID,
		SignatureAdmissionLabel: observed.SignatureAdmissionLabel,
	}
	admission := (januaInertNative{h: h}).readHeldAppProjectAdmission(ctx)
	result := januastageretire.Preflight(ctx, januastageretire.Input{Operation: operation, Namespace: namespace, Admission: admission, Now: time.Now()},
		januaRetireReader{client: h.k8sClient.DynamicClient})
	c.JSON(http.StatusOK, result)
}
