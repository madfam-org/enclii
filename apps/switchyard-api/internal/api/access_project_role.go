package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	apperrors "github.com/madfam-org/enclii/apps/switchyard-api/internal/errors"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/middleware"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// Per-project roles at the target. The model is described in
// internal/auth/project_role.go; this file is where it is applied.
//
// HOW A ROUTE SAYS WHAT IT NEEDS
// ==============================
// Routes declare their level with h.requireRole(types.RoleX) instead of
// h.auth.RequireRole(string(types.RoleX)). requireRole runs the same global
// check, unchanged, and records X as the role the request needs on the
// project it acts on. Routes with no requireRole need `viewer`, which every
// caller that reaches the project already has, so reads cost nothing extra.
//
// WHERE THE PROJECT IS KNOWN
// ==========================
//   - /projects/:slug/... routes: the project is resolved by the group-wide
//     RequireProjectAccessBySlug before requireRole runs, so requireRole
//     checks it itself.
//   - every other tenant-owned route: the handler resolves its resource to a
//     project and calls enforceUserProjectAccess (directly or through a
//     loader in access_resource.go; tenant_scope_route_coverage_test.go
//     proves every such route does), and the guard applies the check there.
//
// WHO IS NOT SUBJECT TO IT IN THIS CHANGE
// =======================================
// Platform admins (users.is_platform_admin, resolved server-side), a platform
// admin acting as a tenant (XC-2), and admins while ENCLII_TENANT_SCOPE_ENFORCE
// is off (the ADR-003 rollback lever) pass exactly as before. The MADFAM
// operators, their API tokens and every agent running on their login are in
// that set, so this change cannot refuse them.
//
// REPORT FIRST
// ============
// ENCLII_PROJECT_ROLE_ENFORCE (auth.ProjectRoleEnforcement) defaults to
// log-only: a request the check would refuse is let through and logged at
// WARN as "project role below route requirement". Set the variable to `true`
// to refuse with 403 PROJECT_ROLE_REQUIRED once the log is clean.

const (
	ctxKeyRequiredProjectRole = "project_role_required"
	// ctxKeyProjectRoleCheckedPrefix + project id marks a project already
	// checked in this request, so a handler that calls the guard again for the
	// same project neither queries nor logs twice.
	ctxKeyProjectRoleCheckedPrefix = "project_role_checked:"
)

// ErrCodeProjectRoleRequired is the error code of a project-role refusal. The
// CLI and the UI key their message on it.
const ErrCodeProjectRoleRequired = "PROJECT_ROLE_REQUIRED"

// requireRole is RequireRole plus the per-project requirement. Use it on every
// route that acts on a tenant-owned resource.
func (h *Handler) requireRole(role types.Role) gin.HandlerFunc {
	global := h.auth.RequireRole(string(role))
	required := auth.Role(role)
	return func(c *gin.Context) {
		c.Set(ctxKeyRequiredProjectRole, required)
		// The global check decides first; when it refuses, let it write its
		// own refusal, unchanged, and do not report a project-role refusal
		// for a caller who was never going to get through.
		if auth.RoleSatisfies(c.GetString("user_role"), string(role)) {
			if projectID, ok := slugRouteProjectID(c); ok && !h.checkProjectRole(c, projectID) {
				c.Abort()
				return
			}
		}
		global(c)
	}
}

// slugRouteProjectID returns the project RequireProjectAccessBySlug resolved,
// on routes addressed by /projects/:slug. Other :slug routes (teams,
// templates) do not name a project.
func slugRouteProjectID(c *gin.Context) (uuid.UUID, bool) {
	if !strings.Contains(c.FullPath(), "/projects/:slug") {
		return uuid.Nil, false
	}
	v, ok := c.Get("project_id")
	if !ok {
		return uuid.Nil, false
	}
	id, ok := v.(uuid.UUID)
	return id, ok && id != uuid.Nil
}

// requiredProjectRole is the role this request needs on the project it acts
// on: what requireRole recorded, or viewer.
func requiredProjectRole(c *gin.Context) auth.Role {
	if v, ok := c.Get(ctxKeyRequiredProjectRole); ok {
		if r, ok := v.(auth.Role); ok && r != "" {
			return r
		}
	}
	return auth.RoleViewer
}

// effectiveProjectRole is the caller's role on the project: the highest of its
// unexpired grants there and its role in the owning team. source names where
// the winning role came from, for the log line.
func (h *Handler) effectiveProjectRole(c *gin.Context, userID, projectID uuid.UUID) (role auth.Role, source string, err error) {
	if h.repos == nil || h.repos.ProjectAccess == nil || h.repos.TenantScope == nil {
		return "", "", fmt.Errorf("project role repositories unavailable")
	}
	ctx := c.Request.Context()
	source = "none"

	grants, err := h.repos.ProjectAccess.RolesForProject(ctx, userID, projectID)
	if err != nil {
		return "", "", err
	}
	for _, g := range grants {
		if r := auth.ProjectRoleFromGrant(g); auth.HigherRole(role, r) != role {
			role, source = auth.HigherRole(role, r), "project_access"
		}
	}

	teamRoles, err := h.repos.TenantScope.TeamRolesForProject(ctx, userID, projectID)
	if err != nil {
		return "", "", err
	}
	for _, t := range teamRoles {
		if r := auth.ProjectRoleFromTeamRole(t); auth.HigherRole(role, r) != role {
			role, source = auth.HigherRole(role, r), "team_membership"
		}
	}
	return role, source, nil
}

// checkProjectRole applies the per-project requirement to a caller that has
// already been found to reach projectID. Returns false when a response has
// been written.
func (h *Handler) checkProjectRole(c *gin.Context, projectID uuid.UUID) bool {
	required := requiredProjectRole(c)
	if !auth.RoleAtLeast(required, auth.RoleDeveloper) {
		// viewer: reaching the project is the whole requirement.
		return true
	}
	checkedKey := ctxKeyProjectRoleCheckedPrefix + projectID.String()
	if c.GetBool(checkedKey) {
		return true
	}

	// Principals this change leaves exactly as they were (see file comment).
	if _, acting := middleware.ActingTeamID(c); acting {
		return true
	}
	if !auth.TenantScopeEnforced() && callerHasTenantAdminRank(c) {
		return true
	}
	if flag, known := platformAdminFromContext(c); known && flag {
		return true
	}

	mode := auth.ProjectRoleEnforcement()
	userID, _ := authenticatedUserID(c)
	effective, source, err := h.effectiveProjectRole(c, userID, projectID)
	if err != nil {
		if h.logger != nil {
			h.logger.Error(c.Request.Context(), "project role lookup failed",
				logging.String("mode", string(mode)),
				logging.String("project_id", projectID.String()),
				logging.Error("error", err))
		}
		if h.callerIsPlatformAdmin(c) {
			c.Set(checkedKey, true)
			return true
		}
		if mode == auth.ProjectRoleEnforce {
			// A role that cannot be proved is a role the caller does not
			// have — the guard's own rule for an unavailable lookup.
			respondAppError(c, apperrors.ErrInternal.WithDetails(map[string]string{"reason": "authorization unavailable"}))
			return false
		}
		c.Set(checkedKey, true)
		return true
	}

	if auth.RoleAtLeast(effective, required) {
		c.Set(checkedKey, true)
		return true
	}
	// Last, and only on the path that would refuse: a platform admin that
	// reached the project through a grant or a team is still not subject.
	if h.callerIsPlatformAdmin(c) {
		c.Set(checkedKey, true)
		return true
	}

	have := string(effective)
	if have == "" {
		have = "none"
	}
	if h.logger != nil {
		h.logger.Warn(c.Request.Context(), "project role below route requirement",
			logging.String("mode", string(mode)),
			logging.String("user_id", c.GetString("user_id")),
			logging.String("project_id", projectID.String()),
			logging.String("required_role", string(required)),
			logging.String("project_role", have),
			logging.String("role_source", source),
			logging.String("method", c.Request.Method),
			logging.String("route", c.FullPath()))
	}
	if mode != auth.ProjectRoleEnforce {
		c.Set(checkedKey, true)
		return true
	}

	project := h.projectLabel(c, projectID)
	c.AbortWithStatusJSON(http.StatusForbidden, apperrors.GetErrorResponse(&apperrors.AppError{
		Code: ErrCodeProjectRoleRequired,
		Message: fmt.Sprintf("This action needs the %q role on project %q; your role there is %q.",
			required, project, have),
		HTTPStatus: http.StatusForbidden,
		Details: map[string]string{
			"project":       project,
			"project_id":    projectID.String(),
			"required_role": string(required),
			"project_role":  have,
		},
	}))
	return false
}

// projectLabel names the project in a refusal: its slug when the route
// carries it or it can be read, otherwise its id.
func (h *Handler) projectLabel(c *gin.Context, projectID uuid.UUID) string {
	if strings.Contains(c.FullPath(), "/projects/:slug") {
		if slug := c.Param("slug"); slug != "" {
			return slug
		}
	}
	if h.repos != nil && h.repos.Projects != nil {
		if p, err := h.repos.Projects.GetByID(c.Request.Context(), projectID); err == nil && p != nil && p.Slug != "" {
			return p.Slug
		}
	}
	return projectID.String()
}
