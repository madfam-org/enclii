package api

// Project-role route coverage: derives, from the source, the level every
// route asks for on the project it acts on, and fails when a tenant-owned
// route that changes something carries no level — the same "the inventory is
// the source, not a list" approach as tenant_scope_route_coverage_test.go.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type roleGatedRoute struct {
	method, path, handler string
	// projectRole is the argument of h.requireRole, "" when absent.
	projectRole string
	// bareRequireRole: the route uses h.auth.RequireRole directly, i.e. a
	// global gate with no project requirement.
	bareRequireRole bool
	// platformOnly: the route carries RequirePlatformOperator or
	// RequirePlatformAdmin, so no project role can admit a caller.
	platformOnly bool
	file         string
}

// projectRoleViewerLevelMutations are tenant-owned, non-GET routes that
// deliberately need only `viewer` on the project (that is, reaching it), each
// with why. Anything else that writes must declare a level with requireRole.
var projectRoleViewerLevelMutations = map[string]string{
	"POST /services/:id/logs/search":                  "read: a search query sent as a body",
	"POST /previews/:id/access":                       "records that the caller opened a preview",
	"POST /previews/:id/comments":                     "preview feedback, a collaboration feature for every member",
	"POST /previews/:id/comments/:comment_id/resolve": "preview feedback, a collaboration feature for every member",
	"POST /addons/:id/refresh":                        "re-reads provider status into the row; changes nothing in the cluster",
	"POST /projects/:slug/exports":                    "export service requires project admin itself (export/service.go requireProjectAdmin)",
	"POST /exports/:export_id/approve":                "export service requires project admin itself",
	"DELETE /exports/:export_id":                      "export service requires project admin itself",
}

func parseRoleGatedRoutes(t *testing.T) []roleGatedRoute {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	require.NoError(t, err)

	var out []roleGatedRoute
	for _, pkg := range pkgs {
		for name, file := range pkg.Files {
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !httpVerbs[sel.Sel.Name] || len(call.Args) < 2 {
					return true
				}
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				path, err := strconv.Unquote(lit.Value)
				if err != nil || !strings.HasPrefix(path, "/") {
					return true
				}
				r := roleGatedRoute{method: sel.Sel.Name, path: path, file: name}
				for _, arg := range call.Args[1:] {
					switch a := arg.(type) {
					case *ast.SelectorExpr:
						r.handler = a.Sel.Name
					case *ast.CallExpr:
						ms, ok := a.Fun.(*ast.SelectorExpr)
						if !ok {
							continue
						}
						switch ms.Sel.Name {
						case "requireRole":
							if len(a.Args) == 1 {
								if rs, ok := a.Args[0].(*ast.SelectorExpr); ok {
									r.projectRole = strings.ToLower(strings.TrimPrefix(rs.Sel.Name, "Role"))
								}
							}
						case "RequireRole":
							r.bareRequireRole = true
						case "RequirePlatformOperator", "RequirePlatformAdmin":
							r.platformOnly = true
						}
					}
				}
				out = append(out, r)
				return true
			})
		}
	}
	return out
}

// TestProjectRole_NoBareGlobalRoleGateOnTenantRoutes: h.auth.RequireRole on a
// route checks the global role only. Outside the platform-only secret-intake
// family, every route must use h.requireRole, which adds the project level.
func TestProjectRole_NoBareGlobalRoleGateOnTenantRoutes(t *testing.T) {
	routes := parseRoleGatedRoutes(t)
	require.NotEmpty(t, routes)
	var bare []string
	for _, r := range routes {
		if r.bareRequireRole && !strings.HasPrefix(r.path, "/secrets/intake") {
			bare = append(bare, r.method+" "+r.path+" ("+r.file+")")
		}
	}
	sort.Strings(bare)
	require.Emptyf(t, bare, "use h.requireRole(types.RoleX) instead of h.auth.RequireRole on:\n  %s",
		strings.Join(bare, "\n  "))
}

// TestProjectRole_EveryTenantMutationDeclaresALevel: a tenant-owned route that
// is not a GET either declares the project role it needs, is platform-only
// (RequirePlatformOperator / RequirePlatformAdmin on the route), or is listed,
// with a reason, in projectRoleViewerLevelMutations.
func TestProjectRole_EveryTenantMutationDeclaresALevel(t *testing.T) {
	var missing []string
	live := map[string]bool{}
	for _, r := range parseRoleGatedRoutes(t) {
		if r.method == "GET" || !isTenantOwnedPath(r.path) {
			continue
		}
		key := r.method + " " + r.path
		if r.projectRole != "" || r.platformOnly {
			continue
		}
		live[key] = true
		if _, ok := projectRoleViewerLevelMutations[key]; ok {
			continue
		}
		missing = append(missing, key+"  -> "+r.handler)
	}
	sort.Strings(missing)
	require.Emptyf(t, missing,
		"these tenant-owned routes change state but declare no project role; add h.requireRole(types.RoleX) "+
			"or list them in projectRoleViewerLevelMutations with a reason:\n  %s", strings.Join(missing, "\n  "))

	var stale []string
	for key := range projectRoleViewerLevelMutations {
		if !live[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	require.Emptyf(t, stale, "stale projectRoleViewerLevelMutations entries (route gone, renamed, or now declaring a level):\n  %s",
		strings.Join(stale, "\n  "))
}

// TestProjectRole_DestructiveRoutesNeedProjectAdmin pins the routes the audit
// singles out as irreversible or outage-capable to the admin level.
func TestProjectRole_DestructiveRoutesNeedProjectAdmin(t *testing.T) {
	want := map[string]string{
		"DELETE /projects/:slug":                           "admin",
		"PUT /projects/:slug/team":                         "admin",
		"DELETE /services/:id":                             "admin",
		"DELETE /addons/:id":                               "admin",
		"POST /services/:id/exec":                          "admin",
		"POST /services/:id/restart":                       "admin",
		"POST /services/:id/scale":                         "admin",
		"POST /services/:id/migrate":                       "admin",
		"POST /services/:id/env-vars/sync-from-pod":        "admin",
		"POST /projects/:slug/reconcile-services":          "admin",
		"POST /services/:id/deploy":                        "developer",
		"POST /services/:id/rollback":                      "developer",
		"POST /deployments/:id/rollback":                   "developer",
		"POST /services/:id/env-vars":                      "developer",
		"DELETE /addons/:id/bindings/:service_id":          "developer",
		"POST /services/:id/domains":                       "developer",
		"POST /projects/:slug/services":                    "developer",
		"PATCH /projects/:slug/billing/budgets/:budget_id": "developer",
	}
	got := map[string]string{}
	for _, r := range parseRoleGatedRoutes(t) {
		got[r.method+" "+r.path] = r.projectRole
	}
	for key, level := range want {
		require.Equalf(t, level, got[key], "%s", key)
	}
}
