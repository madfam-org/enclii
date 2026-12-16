package api

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
)

// Tenant zero is the organization that operates this Enclii deployment: the
// team whose own estate (the servers, storage and network the platform runs
// on) the deployment manages. Its estate is nobody else's business, so the
// surfaces that read or change it answer to tenant zero alone.
//
// The platform rank (users.is_platform_admin, ADR-003) is not enough on its
// own. It is a cross-tenant rank granted from an email allow-list, and the
// estate surfaces must not follow that list if it ever grows to people who
// operate tenants without belonging to the operating organization. So a
// caller must hold the platform rank AND be a member of the tenant-zero team.
//
// The team is named at runtime by ENCLII_TENANT_ZERO_TEAM_ID (a team UUID in
// this deployment's database). Unset or malformed means no caller qualifies:
// the surfaces fail closed rather than fall back to the platform rank.
const tenantZeroTeamEnv = "ENCLII_TENANT_ZERO_TEAM_ID"

const ctxKeyTenantZero = "tenant_zero_operator_resolved"

var errTenantZeroUnset = errors.New(tenantZeroTeamEnv + " is not set on this deployment")

// tenantZeroTeamID returns the configured tenant-zero team.
func tenantZeroTeamID() (uuid.UUID, error) {
	raw := strings.TrimSpace(os.Getenv(tenantZeroTeamEnv))
	if raw == "" {
		return uuid.Nil, errTenantZeroUnset
	}
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, errors.New(tenantZeroTeamEnv + " is not a team UUID")
	}
	return id, nil
}

// callerIsTenantZeroOperator reports whether the caller holds the platform
// rank and belongs to the tenant-zero team. Every failure to prove either
// half is a refusal.
func (h *Handler) callerIsTenantZeroOperator(c *gin.Context) bool {
	if v, ok := c.Get(ctxKeyTenantZero); ok {
		if resolved, ok := v.(bool); ok {
			return resolved
		}
	}
	resolved := false
	defer func() { c.Set(ctxKeyTenantZero, resolved) }()

	teamID, err := tenantZeroTeamID()
	if err != nil {
		return false
	}
	if !h.callerIsPlatformAdmin(c) {
		return false
	}
	userID, ok := authenticatedUserID(c)
	if !ok || h.repos == nil || h.repos.TenantScope == nil {
		return false
	}
	teams, err := h.repos.TenantScope.TeamIDsForUser(c.Request.Context(), userID)
	if err != nil {
		if h.logger != nil {
			h.logger.Error(c.Request.Context(), "tenant-zero membership lookup failed, refusing the estate surface",
				logging.Error("error", err))
		}
		return false
	}
	for _, team := range teams {
		if team == teamID {
			resolved = true
			return true
		}
	}
	return false
}

// RequireTenantZeroOperator gates the estate surfaces (the hetzner provider
// today) on tenant zero. It cannot be relaxed by ENCLII_TENANT_SCOPE_ENFORCE.
func (h *Handler) RequireTenantZeroOperator() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, err := tenantZeroTeamID(); err != nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error":   "Forbidden",
				"message": "the estate surfaces answer to tenant zero only, and tenant zero is not configured on this deployment (" + err.Error() + ")",
			})
			return
		}
		if !h.callerIsTenantZeroOperator(c) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error":   "Forbidden",
				"message": "the estate surfaces answer to tenant zero only: platform rank and membership of the operating team are both required",
			})
			return
		}
		c.Next()
	}
}
