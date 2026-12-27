package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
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

// During the additive inventory rollout, existing operator routes retain
// their original admin role guard. Inventory is new and requires platform rank
// immediately, as do jobs suspend/pause-retired-cleanup, apps bind-target/tracking, pods restart
// and addons hibernate/delete-retired/backup-credential/cpu-request/memory, and secrets
// provision-cloudflare-analytics (it mints a provider credential), and providers
// cloudflare r2 and redirect-apply: a tenant admin must not reach another tenant's workloads, and the
// admin role guard cannot tell a tenant admin from a platform operator. Both
// this guard and adapter dispatch use the same domain param; an operation name
// in the body cannot select or authorize another adapter.
//
// RFC 0102 IR-3: every route here is also a Dispatch surface, so each one
// runs the staged tenant-zero gate (tenant_zero_staged.go) AFTER its own
// check. Report-only until ENCLII_TENANT_ZERO_ENFORCE=true; it never admits a
// caller the route's own check refused.
func registerOperatorRoutes(protected *gin.RouterGroup, h *Handler) {
	legacyAdmin := h.auth.RequireRole(string(types.RoleAdmin))
	platformOperator := h.RequirePlatformOperator()
	opsTenantZero := h.RequireTenantZeroStaged(tenantZeroSurfaceOps)
	ops := protected.Group("/ops")
	ops.GET("/capabilities", legacyAdmin, opsTenantZero, h.GetOpsCapabilities)
	ops.GET("/apps/bind-target/:idempotency_id", platformOperator, opsTenantZero, h.ReadServiceDeploymentTargetReceipt)
	ops.GET("/secrets/telesia-web-custody", platformOperator, opsTenantZero, h.ReadTelesiaWebSecretCustody)
	ops.POST("/:domain/:action", func(c *gin.Context) {
		if c.Param("domain") == "inventory" || c.Param("domain") == "logging" ||
			(c.Param("domain") == "jobs" && (c.Param("action") == "suspend" || c.Param("action") == "run-target" || c.Param("action") == "pause-retired-cleanup")) ||
			(c.Param("domain") == "apps" && (c.Param("action") == "bind-target" || c.Param("action") == "tracking" ||
				c.Param("action") == "sync" || c.Param("action") == "sync-sweep" || c.Param("action") == "retire" || c.Param("action") == "rollback")) ||
			(c.Param("domain") == "pods" && c.Param("action") == "restart") ||
			(c.Param("domain") == "addons" && (c.Param("action") == "hibernate" || c.Param("action") == "delete-retired" || c.Param("action") == "backup-credential" || c.Param("action") == "cpu-request" || c.Param("action") == "memory")) ||
			(c.Param("domain") == "secrets" && c.Param("action") == "provision-cloudflare-analytics") ||
			(c.Param("domain") == "storage" && c.Param("action") == "prune-detached") {
			platformOperator(c)
			return
		}
		legacyAdmin(c)
	}, opsTenantZero, h.HandleOpsOperation)

	// Provider routes keep the admin role guard, except two cloudflare
	// actions that require platform rank like the operations above: the R2
	// usage read answers for the platform's whole Cloudflare account, any
	// bucket; an edge redirect answers for any hostname in a shared zone and
	// so reaches every tenant's traffic there (dry run included). The Web
	// Analytics switch writes an account-level site for any zone in the
	// account, so it needs the rank too.
	//
	// The hetzner provider addresses the operating organization's own estate
	// (its servers, Storage Boxes and network), so every hetzner action,
	// read or apply, answers to tenant zero only: platform rank AND
	// membership of the team ENCLII_TENANT_ZERO_TEAM names by slug (tenant_zero.go).
	// So do the Cloudflare estate reads (tunnel, r2-bucket, access): the
	// account's tunnels, buckets and Access applications, one page each.
	tenantZero := h.RequireTenantZeroOperator()
	providersTenantZero := h.RequireTenantZeroStaged(tenantZeroSurfaceProviders)
	providers := protected.Group("/providers")
	providers.GET("/capabilities", legacyAdmin, providersTenantZero, h.GetProviderCapabilities)
	providers.POST("/:provider/:action", func(c *gin.Context) {
		if c.Param("provider") == "hetzner" || (c.Param("provider") == "cloudflare" && isCloudflareEstateAction(c.Param("action"))) {
			tenantZero(c)
			return
		}
		if c.Param("provider") == "cloudflare" && (c.Param("action") == "r2" || c.Param("action") == "redirect-apply" || c.Param("action") == cloudflareRouteDeleteAction || c.Param("action") == "web-analytics-apply") {
			platformOperator(c)
			return
		}
		legacyAdmin(c)
	}, providersTenantZero, h.HandleProviderOperation)

	// RFC 0102 IR-3: any authenticated principal may ask whether it is tenant
	// zero; Dispatch's own gate asks on every request (tenant_zero_staged.go).
	protected.GET("/tenant-zero/caller", h.TenantZeroCaller)
}
