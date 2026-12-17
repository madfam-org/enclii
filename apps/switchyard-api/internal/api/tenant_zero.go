package api

import (
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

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
// The team is named at runtime by its slug in ENCLII_TENANT_ZERO_TEAM. A slug,
// not the team's UUID, because the production value sits in this repository's
// public manifests, where team slugs already appear and database ids do not.
// Unset or malformed means no caller qualifies: the surfaces fail closed
// rather than fall back to the platform rank.
const tenantZeroTeamEnv = "ENCLII_TENANT_ZERO_TEAM"

const ctxKeyTenantZero = "tenant_zero_operator_resolved"

var errTenantZeroUnset = errors.New(tenantZeroTeamEnv + " is not set on this deployment")

// The team slug rule of the team handlers (lowercase letters, digits, inner
// hyphens).
var tenantZeroSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)

// tenantZeroTeamSlug returns the configured tenant-zero team slug.
func tenantZeroTeamSlug() (string, error) {
	slug := strings.TrimSpace(os.Getenv(tenantZeroTeamEnv))
	if slug == "" {
		return "", errTenantZeroUnset
	}
	if !tenantZeroSlugPattern.MatchString(slug) {
		return "", errors.New(tenantZeroTeamEnv + " is not a team slug")
	}
	return slug, nil
}

// Why a caller is not tenant zero. The staged guard (tenant_zero_staged.go)
// reports these in its refusals, its report-only log and the dry-run report,
// so an operator reading any of them knows which half is missing.
const (
	tenantZeroReasonNotConfigured  = "tenant_zero_not_configured"
	tenantZeroReasonNoPrincipal    = "no_authenticated_principal"
	tenantZeroReasonNoPlatformRank = "no_platform_rank"
	tenantZeroReasonNotMember      = "not_a_tenant_zero_member"
	tenantZeroReasonLookupFailed   = "membership_lookup_failed"
)

// tenantZeroVerdict is the resolved answer for one request: whether the
// caller is a tenant-zero operator and, when it is not, why.
type tenantZeroVerdict struct {
	Operator bool
	Reason   string
}

// callerIsTenantZeroOperator reports whether the caller holds the platform
// rank and belongs to the tenant-zero team. Every failure to prove either
// half is a refusal.
func (h *Handler) callerIsTenantZeroOperator(c *gin.Context) bool {
	return h.resolveTenantZero(c).Operator
}

// resolveTenantZero resolves the verdict once per request and memoizes it.
func (h *Handler) resolveTenantZero(c *gin.Context) tenantZeroVerdict {
	if v, ok := c.Get(ctxKeyTenantZero); ok {
		if resolved, ok := v.(tenantZeroVerdict); ok {
			return resolved
		}
	}
	verdict := h.decideTenantZero(c)
	c.Set(ctxKeyTenantZero, verdict)
	return verdict
}

func (h *Handler) decideTenantZero(c *gin.Context) tenantZeroVerdict {
	slug, err := tenantZeroTeamSlug()
	if err != nil {
		return tenantZeroVerdict{Reason: tenantZeroReasonNotConfigured}
	}
	userID, ok := authenticatedUserID(c)
	if !ok {
		return tenantZeroVerdict{Reason: tenantZeroReasonNoPrincipal}
	}
	if !h.callerIsPlatformAdmin(c) {
		return tenantZeroVerdict{Reason: tenantZeroReasonNoPlatformRank}
	}
	if h.repos == nil || h.repos.TenantScope == nil {
		return tenantZeroVerdict{Reason: tenantZeroReasonLookupFailed}
	}
	member, err := h.repos.TenantScope.IsMemberOfTeamSlug(c.Request.Context(), userID, slug)
	if err != nil {
		if h.logger != nil {
			h.logger.Error(c.Request.Context(), "tenant-zero membership lookup failed, refusing the estate surface",
				logging.Error("error", err))
		}
		return tenantZeroVerdict{Reason: tenantZeroReasonLookupFailed}
	}
	if !member {
		return tenantZeroVerdict{Reason: tenantZeroReasonNotMember}
	}
	return tenantZeroVerdict{Operator: true}
}

// RequireTenantZeroOperator gates the estate surfaces (the hetzner provider
// today) on tenant zero. It cannot be relaxed by ENCLII_TENANT_SCOPE_ENFORCE.
func (h *Handler) RequireTenantZeroOperator() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, err := tenantZeroTeamSlug(); err != nil {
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
