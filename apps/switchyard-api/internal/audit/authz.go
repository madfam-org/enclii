package audit

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/middleware"
)

// ginAuthzChecker is the production implementation of AuthzChecker.
//
// It reads the caller's identity from the gin context keys the switchyard-api
// auth middleware sets, and delegates the administrator decision to the
// platform-rank resolver it was built with. We avoid importing the api package
// directly: it imports this one.
type ginAuthzChecker struct {
	isPlatformAdmin func(*gin.Context) bool
}

// NewGinAuthz returns the production AuthzChecker.
//
// isPlatformAdmin decides who gets the cross-team view. In production it is
// api.Handler.CallerIsPlatformAdmin, so this surface and the rest of the API
// share one definition of the platform rank. A nil resolver means nobody is an
// administrator.
func NewGinAuthz(isPlatformAdmin func(*gin.Context) bool) AuthzChecker {
	return &ginAuthzChecker{isPlatformAdmin: isPlatformAdmin}
}

// IsAdmin returns true iff the caller holds the ADR-003 platform rank.
//
// The administrator view of this surface covers every team, so the role string
// is not enough: `user_role` is `admin` for a caller who administers only
// their own team. Such a caller is limited to their own rows, like any other
// member. The rank is users.is_platform_admin, resolved server-side; see
// callerIsPlatformAdmin in internal/api/access.go.
func (g *ginAuthzChecker) IsAdmin(c *gin.Context) bool {
	return g.isPlatformAdmin != nil && g.isPlatformAdmin(c)
}

// GinActingTeamReader is the production ActingTeamReader. It defers to
// middleware.ActingTeamID, which reads the value the ActingAsMiddleware
// stashed in the gin context after validating the active acting-as session.
//
// Kept as a zero-value struct (rather than a function) so callers wire it
// uniformly with NewGinAuthz.
type GinActingTeamReader struct{}

// ActingTeamID resolves the team a master admin is currently acting on
// behalf of, or (uuid.Nil, false) if no session is active. Non-admin
// callers always observe (uuid.Nil, false) — the middleware only sets the
// context key after a defense-in-depth admin-role check.
func (GinActingTeamReader) ActingTeamID(c *gin.Context) (uuid.UUID, bool) {
	return middleware.ActingTeamID(c)
}

// ActorSub returns the caller's stable identifier for self-RBAC forcing.
//
// It is the `user_id` key, which the auth middleware sets to the local user
// UUID (string) on every path: local session, external token and API token. An
// external token's subject is resolved to the linked local account first, so
// this is never the identity provider's sub. audit_logs.actor_id holds the same
// UUID, which is what narrows a non-admin caller to their own rows.
func (g *ginAuthzChecker) ActorSub(c *gin.Context) string {
	v, ok := c.Get("user_id")
	if !ok {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	// user_id can also be a uuid.UUID; convert via String() if so.
	type stringer interface{ String() string }
	if s, ok := v.(stringer); ok {
		return s.String()
	}
	return ""
}
