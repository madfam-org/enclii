package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/lockbox"
)

const couplerCredentialPresenceRoute = "/secrets/custody/coupler-key-presence"

type couplerCredentialPresenceReader interface {
	ReadCouplerCredentialPresence(context.Context) (lockbox.CouplerCredentialPresence, error)
}

func (h *Handler) couplerCredentialPresence(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if c.Request.URL.RawQuery != "" || c.Request.URL.ForceQuery ||
		c.Request.ContentLength != 0 || len(c.Request.TransferEncoding) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "coupler_key_presence_accepts_no_controls"})
		return
	}
	reader, ok := h.vaultClient.(couplerCredentialPresenceReader)
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "coupler_key_presence_unavailable"})
		return
	}
	presence, err := reader.ReadCouplerCredentialPresence(c.Request.Context())
	if err != nil || presence.VaultVersion <= 0 {
		failure := gin.H{"error": "coupler_key_presence_unavailable"}
		switch {
		case errors.Is(err, lockbox.ErrCouplerSubkeysDenied):
			failure["reason"] = "vault_read_denied"
		case errors.Is(err, lockbox.ErrCouplerSubkeysNotFound):
			failure["reason"] = "vault_record_or_route_missing"
		case errors.Is(err, lockbox.ErrCouplerSubkeysUnverified):
			failure["reason"] = "vault_metadata_unverified"
		}
		c.JSON(http.StatusServiceUnavailable, failure)
		return
	}
	c.JSON(http.StatusOK, presence)
}
