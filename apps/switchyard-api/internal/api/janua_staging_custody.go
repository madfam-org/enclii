package api

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/lockbox"
)

type vaultJanuaStagingCustodyReader interface {
	ReadJanuaStagingCustodyReadiness(context.Context) (lockbox.JanuaStagingCustodyReadiness, error)
}

func (h *Handler) JanuaStagingCustodyReadiness(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	if _, ok := canonicalStagingIntentID(c.GetString("user_id")); !ok || c.Param("slug") != "janua" ||
		c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery || c.Request.ContentLength != 0 || len(c.Request.TransferEncoding) != 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "fixed Janua staging custody read accepts no request inputs"})
		return
	}
	if c.Request.Body != nil {
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1))
		if err != nil || len(body) != 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "fixed Janua staging custody read accepts no request inputs"})
			return
		}
	}
	if _, ok := h.januaStagingIntentStore(c); !ok {
		return
	}
	unverified := lockbox.JanuaStagingCustodyReadiness{
		Crypto: lockbox.JanuaStagingCustodyUnverified, Redis: lockbox.JanuaStagingCustodyUnverified,
	}
	reader, ok := h.vaultClient.(vaultJanuaStagingCustodyReader)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, unverified)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	readiness, err := reader.ReadJanuaStagingCustodyReadiness(ctx)
	if err != nil {
		c.JSON(http.StatusBadGateway, unverified)
		return
	}
	c.JSON(http.StatusOK, readiness)
}
