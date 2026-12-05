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
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func (h *Handler) JanuaInertMaterializationDiagnostic(c *gin.Context) {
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
	var get func(context.Context, januastage.Object) (*unstructured.Unstructured, error)
	if h.k8sClient != nil && h.k8sClient.DynamicClient != nil {
		get = (januaInertNative{h: h}).Get
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	store := januastage.Store{DB: h.repos.DB()}
	diagnostic, err := store.InspectOperation(ctx, id, actor, intent.ProjectID, get)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, sql.ErrNoRows) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": "inert_operation_diagnostic_unavailable"})
		return
	}
	c.JSON(http.StatusOK, diagnostic)
}
