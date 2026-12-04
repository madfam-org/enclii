package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// RequirePlatformOperator gates estate operations on the server-resolved
// platform rank. Unlike the staged tenant-access guard, this gate cannot be
// disabled by ENCLII_TENANT_SCOPE_ENFORCE: operator/provider actions address
// shared infrastructure, and are not needed to run the tenant dry-run report.
func (h *Handler) RequirePlatformOperator() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.callerIsPlatformAdmin(c) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error":   "Forbidden",
				"message": "platform_admin rank required for platform operations (ADR-003)",
			})
			return
		}
		c.Next()
	}
}

// Every /ops and /providers route requires the platform rank.
//
// Until the project-role change (internal/auth/project_role.go), the older
// /ops verbs and the whole /providers tree were gated on the global `admin`
// role only. Post-ADR-003 that role string means tenant_admin, so a tenant
// administrator could plan and apply shared Cloudflare DNS, tunnels and zone
// settings, the Porkbun registrar and Resend sending domains — resources no
// tenant owns — and read cluster-wide pod diagnostics. The rank is resolved
// server-side (users.is_platform_admin), is enforced immediately, and is not
// switched off by ENCLII_TENANT_SCOPE_ENFORCE: these routes address shared
// infrastructure. Both this guard and adapter dispatch use the same domain
// param; an operation name in the body cannot select or authorize another
// adapter.
func registerOperatorRoutes(protected *gin.RouterGroup, h *Handler) {
	platformOperator := h.RequirePlatformOperator()
	ops := protected.Group("/ops", platformOperator)
	ops.GET("/capabilities", h.GetOpsCapabilities)
	ops.GET("/apps/bind-target/:idempotency_id", h.ReadServiceDeploymentTargetReceipt)
	ops.POST("/:domain/:action", h.HandleOpsOperation)

	providers := protected.Group("/providers", platformOperator)
	providers.GET("/capabilities", h.GetProviderCapabilities)
	providers.POST("/:provider/:action", h.HandleProviderOperation)
}
