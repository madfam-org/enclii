package auth

import (
	"os"
	"strings"
)

// Per-project roles.
//
// Before this file, what a caller could do to a project was decided by the
// caller's GLOBAL role alone (users.role, or the token's scopes): a
// project_access row only answered "may this caller see the project at all",
// and its role column was never read; a team_members row did the same for a
// tenant administrator, whose team role was never read either. A developer
// granted `viewer` on one project could therefore deploy it, and a tenant
// administrator who was only a `member` of the owning team could delete it.
//
// The model is one ladder of three project roles, the same three names the
// route gates already use:
//
//	viewer    < developer (the "operator" level: deploy, env vars, domains) < admin
//
// A caller's role on a project is the highest of:
//   - every unexpired project_access row it holds on that project, in any
//     environment (ProjectRoleFromGrant);
//   - its role in the team that owns the project (ProjectRoleFromTeamRole).
//
// A route that requires role R now requires R twice: globally, exactly as
// before (RequireRole), and on the project the request resolves to. The
// project check only ever narrows; it never lets a caller do something its
// global role did not already allow. Reach (whether the project answers at
// all, ADR-003) is unchanged.
//
// Platform admins (users.is_platform_admin) are not subject to the project
// check in this change; see internal/api/access_project_role.go.

// ProjectRoleFromGrant maps a project_access.role value onto the project role
// ladder. Values the grant API writes (admin, developer, viewer) map to
// themselves; any other stored string maps to viewer, the least a row that
// grants reach can mean. No migration rewrites existing rows.
func ProjectRoleFromGrant(role string) Role {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "admin", "owner":
		return RoleAdmin
	case "developer", "operator":
		return RoleDeveloper
	default:
		return RoleViewer
	}
}

// ProjectRoleFromTeamRole maps a team_members.role value (owner, admin,
// member, viewer — the values the team API accepts) onto the project role
// ladder, for the projects that team owns. Unknown strings map to viewer.
func ProjectRoleFromTeamRole(role string) Role {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "owner", "admin":
		return RoleAdmin
	case "member", "developer":
		return RoleDeveloper
	default:
		return RoleViewer
	}
}

// HigherRole returns the higher-ranked of a and b, in canonical form. The
// empty role ranks lowest.
func HigherRole(a, b Role) Role {
	if roleRank(b) > roleRank(a) {
		return canonicalRole(roleRank(b))
	}
	return canonicalRole(roleRank(a))
}

// ProjectRoleMode says what the project-role check does when a caller's role
// on the project is below what the route requires.
type ProjectRoleMode string

const (
	// ProjectRoleLogOnly lets the request through and logs, at WARN, the
	// refusal enforcement would have produced. It is the default: which users
	// and teams exist in production is not known to this change, so its first
	// deploy reports instead of refusing.
	ProjectRoleLogOnly ProjectRoleMode = "log-only"
	// ProjectRoleEnforce refuses with 403 PROJECT_ROLE_REQUIRED.
	ProjectRoleEnforce ProjectRoleMode = "enforce"
)

// ProjectRoleEnforcement reads ENCLII_PROJECT_ROLE_ENFORCE. Only an explicit
// true/1/yes/on/enforce turns refusals on; unset, empty or anything else is
// log-only.
func ProjectRoleEnforcement() ProjectRoleMode {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ENCLII_PROJECT_ROLE_ENFORCE"))) {
	case "true", "1", "yes", "on", "enforce":
		return ProjectRoleEnforce
	default:
		return ProjectRoleLogOnly
	}
}
