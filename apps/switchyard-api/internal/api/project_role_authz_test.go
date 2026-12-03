package api

// Per-project role matrix: each caller shape × each sensitive route level ×
// each mode of ENCLII_PROJECT_ROLE_ENFORCE. The model is in
// internal/auth/project_role.go; the gate in access_project_role.go.
//
// Routes are wired the way production wires them — the group-wide
// RequireProjectAccessBySlug for /projects/:slug routes, h.requireRole on the
// route, and a handler that resolves its resource through the same loader the
// real handler uses — with a stub body, so what is under test is the gate and
// nothing else.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// projectRoleCaller is one principal shape.
type projectRoleCaller struct {
	name string
	// globalRole is users.role (or the token's effective role) — what
	// RequireRole compares against.
	globalRole string
	// platformInContext: the auth layer already resolved the platform rank.
	platformInContext bool
	// platformInDB: users.is_platform_admin, read by the guard on demand.
	platformInDB bool
	// grants are project_access.role values on the project.
	grants []string
	// teamRoles are team_members.role values in the team that owns the
	// project. Non-empty means the caller is a member of that team.
	teamRoles []string
}

func (pc projectRoleCaller) adminRank() bool { return auth.IsTenantAdminRole(pc.globalRole) }

// effective is the role the model says the caller has on the project.
func (pc projectRoleCaller) effective() auth.Role {
	var r auth.Role
	for _, g := range pc.grants {
		r = auth.HigherRole(r, auth.ProjectRoleFromGrant(g))
	}
	for _, t := range pc.teamRoles {
		r = auth.HigherRole(r, auth.ProjectRoleFromTeamRole(t))
	}
	return r
}

type projectRoleRoute struct {
	name     string
	method   string
	required types.Role
	bySlug   bool
}

var projectRoleRoutes = []projectRoleRoute{
	{"read by slug (no role gate)", http.MethodGet, "", true},
	{"create environment (developer, by slug)", http.MethodPost, types.RoleDeveloper, true},
	{"delete project (admin, by slug)", http.MethodDelete, types.RoleAdmin, true},
	{"deploy service (developer, by id)", http.MethodPost, types.RoleDeveloper, false},
	{"delete service (admin, by id)", http.MethodDelete, types.RoleAdmin, false},
}

var projectRoleCallers = []projectRoleCaller{
	{name: "developer with viewer grant", globalRole: "developer", grants: []string{"viewer"}},
	{name: "developer with developer grant", globalRole: "developer", grants: []string{"developer"}},
	{name: "developer with env-scoped viewer and developer grants", globalRole: "developer", grants: []string{"viewer", "developer"}},
	{name: "viewer with admin grant", globalRole: "viewer", grants: []string{"admin"}},
	{name: "developer with unknown legacy grant string", globalRole: "developer", grants: []string{"superuser"}},
	{name: "tenant admin, team viewer", globalRole: "admin", teamRoles: []string{"viewer"}},
	{name: "tenant admin, team member", globalRole: "admin", teamRoles: []string{"member"}},
	{name: "tenant admin, team admin", globalRole: "admin", teamRoles: []string{"admin"}},
	{name: "tenant admin, team owner", globalRole: "admin", teamRoles: []string{"owner"}},
	{name: "tenant admin, viewer grant raised by team admin", globalRole: "admin", grants: []string{"viewer"}, teamRoles: []string{"admin"}},
	{name: "tenant admin, developer grant, no team", globalRole: "admin", grants: []string{"developer"}},
	{name: "platform admin resolved by the auth layer", globalRole: "admin", platformInContext: true},
	{name: "platform admin with only a viewer grant", globalRole: "admin", platformInDB: true, grants: []string{"viewer"}},
	{name: "platform admin, team viewer", globalRole: "admin", platformInDB: true, teamRoles: []string{"viewer"}},
	{name: "platform admin with no relationship to the project", globalRole: "admin", platformInDB: true},
}

// expectGuardQueries queues every query the request will make, in any order.
func expectGuardQueries(mock sqlmock.Sqlmock, pc projectRoleCaller, rt projectRoleRoute,
	userID, projectID, serviceID, teamID uuid.UUID, slug string) {
	now := time.Now()
	if !rt.bySlug && !globalPasses(pc, rt) {
		return // RequireRole refuses before the handler resolves anything
	}
	if rt.bySlug {
		mock.ExpectQuery(`FROM projects WHERE slug = \$1`).WithArgs(slug).
			WillReturnRows(sqlmock.NewRows(projectSelectColumns).
				AddRow(projectID, "Example", slug, "github", now, now))
	} else {
		mock.ExpectQuery(`FROM services WHERE id = \$1`).
			WillReturnRows(sqlmock.NewRows(serviceGetByIDColumns).AddRow(
				serviceID, projectID, "api", "https://github.com/org/repo", "",
				[]byte(`{"type":"dockerfile"}`), []byte("[]"),
				true, "main", "production",
				now, now, []byte(`[]`), "web", "default", nil, nil,
			))
	}
	if pc.platformInContext {
		return
	}

	// Reach (ADR-003, unchanged by this change).
	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM project_access`).WithArgs(userID, projectID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(len(pc.grants)))
	platformRead := false
	if len(pc.grants) == 0 && pc.adminRank() {
		mock.ExpectQuery(`SELECT team_id FROM projects WHERE id`).WithArgs(projectID).
			WillReturnRows(sqlmock.NewRows([]string{"team_id"}).AddRow(teamID))
		callerTeams := sqlmock.NewRows([]string{"team_id"})
		if len(pc.teamRoles) > 0 {
			callerTeams.AddRow(teamID)
		}
		mock.ExpectQuery(`SELECT team_id FROM team_members WHERE user_id`).WithArgs(userID).
			WillReturnRows(callerTeams)
		if len(pc.teamRoles) == 0 {
			platformRead = true // the reach guard's last resort
		}
	}

	// Role (this change): only when the route needs more than viewer and the
	// caller reached the project as a member, not by platform rank.
	needsRole := rt.required == types.RoleDeveloper || rt.required == types.RoleAdmin
	reachedAsMember := len(pc.grants) > 0 || (pc.adminRank() && len(pc.teamRoles) > 0)
	if needsRole && reachedAsMember && globalPasses(pc, rt) {
		grantRows := sqlmock.NewRows([]string{"role"})
		for _, g := range pc.grants {
			grantRows.AddRow(g)
		}
		mock.ExpectQuery(`SELECT role FROM project_access`).WithArgs(userID, projectID).
			WillReturnRows(grantRows)
		teamRows := sqlmock.NewRows([]string{"role"})
		for _, r := range pc.teamRoles {
			teamRows.AddRow(r)
		}
		mock.ExpectQuery(`SELECT tm.role FROM team_members tm`).WithArgs(projectID, userID).
			WillReturnRows(teamRows)
		if !auth.RoleAtLeast(pc.effective(), auth.Role(rt.required)) && pc.adminRank() {
			platformRead = true
		}
	}
	if platformRead {
		mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(pc.platformInDB))
	}
}

func globalPasses(pc projectRoleCaller, rt projectRoleRoute) bool {
	if rt.required == "" {
		return true
	}
	return auth.RoleSatisfies(pc.globalRole, string(rt.required))
}

// wantStatus is the model, stated independently of the implementation.
func wantStatus(pc projectRoleCaller, rt projectRoleRoute, mode auth.ProjectRoleMode) int {
	if !rt.bySlug && !globalPasses(pc, rt) {
		return http.StatusForbidden // RequireRole runs before the handler resolves the service
	}
	reaches := pc.platformInContext || len(pc.grants) > 0 ||
		(pc.adminRank() && (len(pc.teamRoles) > 0 || pc.platformInDB))
	if !reaches {
		return http.StatusNotFound
	}
	if !globalPasses(pc, rt) {
		return http.StatusForbidden // unchanged global refusal
	}
	if rt.required == "" || pc.platformInContext || pc.platformInDB {
		return http.StatusOK
	}
	if auth.RoleAtLeast(pc.effective(), auth.Role(rt.required)) {
		return http.StatusOK
	}
	if mode == auth.ProjectRoleEnforce {
		return http.StatusForbidden
	}
	return http.StatusOK
}

func registerProjectRoleRoute(engine *gin.Engine, h *Handler, rt projectRoleRoute) {
	ok := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) }
	byID := func(c *gin.Context) {
		if _, allowed := h.mustServiceAccess(c); !allowed {
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
	group := engine.Group("/v1")
	group.Use(h.RequireProjectAccessBySlug())
	switch {
	case rt.bySlug && rt.required == "":
		group.GET("/projects/:slug/services", ok)
	case rt.bySlug && rt.required == types.RoleDeveloper:
		group.POST("/projects/:slug/environments", h.requireRole(types.RoleDeveloper), ok)
	case rt.bySlug && rt.required == types.RoleAdmin:
		group.DELETE("/projects/:slug", h.requireRole(types.RoleAdmin), ok)
	case rt.required == types.RoleDeveloper:
		group.POST("/services/:id/deploy", h.requireRole(types.RoleDeveloper), byID)
	default:
		group.DELETE("/services/:id", h.requireRole(types.RoleAdmin), byID)
	}
}

func projectRoleRequest(rt projectRoleRoute, slug string, serviceID uuid.UUID) *http.Request {
	path := ""
	switch {
	case rt.bySlug && rt.required == "":
		path = "/v1/projects/" + slug + "/services"
	case rt.bySlug && rt.required == types.RoleDeveloper:
		path = "/v1/projects/" + slug + "/environments"
	case rt.bySlug:
		path = "/v1/projects/" + slug
	case rt.required == types.RoleDeveloper:
		path = "/v1/services/" + serviceID.String() + "/deploy"
	default:
		path = "/v1/services/" + serviceID.String()
	}
	req, _ := http.NewRequest(rt.method, path, nil)
	return req
}

// fileLogger writes WARN and above as JSON to a file the test can read.
func fileLogger(t *testing.T) (logging.Logger, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	logger, err := logging.NewStructuredLogger(&logging.LogConfig{
		Level: "warn", Format: "json", Output: path,
		ServiceName: "test", Version: "test", Environment: "test",
	})
	require.NoError(t, err)
	return logger, path
}

func TestProjectRole_Matrix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, mode := range []auth.ProjectRoleMode{auth.ProjectRoleLogOnly, auth.ProjectRoleEnforce} {
		t.Run(string(mode), func(t *testing.T) {
			if mode == auth.ProjectRoleEnforce {
				t.Setenv("ENCLII_PROJECT_ROLE_ENFORCE", "true")
			} else {
				t.Setenv("ENCLII_PROJECT_ROLE_ENFORCE", "")
			}
			for _, pc := range projectRoleCallers {
				for _, rt := range projectRoleRoutes {
					t.Run(pc.name+"/"+rt.name, func(t *testing.T) {
						h, mock, cleanup := setupAuthzHandler(t)
						defer cleanup()
						mock.MatchExpectationsInOrder(false)
						h.auth = &auth.JWTManager{}
						logger, logPath := fileLogger(t)
						h.logger = logger

						userID, projectID, serviceID, teamID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
						slug := "example-project"
						expectGuardQueries(mock, pc, rt, userID, projectID, serviceID, teamID, slug)

						engine := gin.New()
						engine.Use(func(c *gin.Context) {
							c.Set("user_id", userID.String())
							c.Set("user_role", pc.globalRole)
							c.Set("user_roles", []string{pc.globalRole})
							if pc.platformInContext {
								c.Set("is_platform_admin", true)
							}
							c.Next()
						})
						registerProjectRoleRoute(engine, h, rt)

						w := httptest.NewRecorder()
						engine.ServeHTTP(w, projectRoleRequest(rt, slug, serviceID))

						want := wantStatus(pc, rt, mode)
						require.Equal(t, want, w.Code, w.Body.String())
						require.NoError(t, mock.ExpectationsWereMet())

						wouldDeny := wantStatus(pc, rt, auth.ProjectRoleEnforce) == http.StatusForbidden &&
							globalPasses(pc, rt)
						logged, _ := os.ReadFile(logPath)
						if wouldDeny {
							assert.Contains(t, string(logged), "project role below route requirement")
							assert.Contains(t, string(logged), `"mode":"`+string(mode)+`"`)
						} else {
							assert.NotContains(t, string(logged), "project role below route requirement")
						}
						if mode == auth.ProjectRoleEnforce && wouldDeny {
							assertErrorCode(t, w, ErrCodeProjectRoleRequired)
							var body struct {
								Error struct {
									Message string            `json:"message"`
									Details map[string]string `json:"details"`
								} `json:"error"`
							}
							require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
							assert.Equal(t, string(rt.required), body.Error.Details["required_role"])
							assert.Contains(t, body.Error.Message, string(rt.required))
							if rt.bySlug {
								assert.Equal(t, slug, body.Error.Details["project"])
								assert.Contains(t, body.Error.Message, slug)
							}
						}
					})
				}
			}
		})
	}
}

// TestProjectRole_ModelFromAuditGaps pins the two defects the change exists
// for, by name, so the matrix above cannot quietly regress them.
func TestProjectRole_ModelFromAuditGaps(t *testing.T) {
	t.Setenv("ENCLII_PROJECT_ROLE_ENFORCE", "true")
	find := func(name string) projectRoleCaller {
		for _, pc := range projectRoleCallers {
			if pc.name == name {
				return pc
			}
		}
		t.Fatalf("no caller %q", name)
		return projectRoleCaller{}
	}
	deploy := projectRoleRoutes[3]
	deleteProject := projectRoleRoutes[2]
	// A project_access row's role used to be ignored.
	assert.Equal(t, http.StatusForbidden, wantStatus(find("developer with viewer grant"), deploy, auth.ProjectRoleEnforce))
	// A tenant admin's team role used to be ignored.
	assert.Equal(t, http.StatusForbidden, wantStatus(find("tenant admin, team member"), deleteProject, auth.ProjectRoleEnforce))
	assert.Equal(t, http.StatusOK, wantStatus(find("tenant admin, team member"), deploy, auth.ProjectRoleEnforce))
	// Platform admins are unaffected in this change.
	assert.Equal(t, http.StatusOK, wantStatus(find("platform admin with only a viewer grant"), deleteProject, auth.ProjectRoleEnforce))
}

// TestProjectRole_LookupFailure: a role that cannot be read is not a role the
// caller has when enforcing (500, the guard's "authorization unavailable"),
// and does not block when only reporting.
func TestProjectRole_LookupFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		enforce string
		want    int
	}{{"true", http.StatusInternalServerError}, {"", http.StatusOK}} {
		t.Run("enforce="+tc.enforce, func(t *testing.T) {
			t.Setenv("ENCLII_PROJECT_ROLE_ENFORCE", tc.enforce)
			h, mock, cleanup := setupAuthzHandler(t)
			defer cleanup()
			h.auth = &auth.JWTManager{}
			userID, projectID := uuid.New(), uuid.New()
			now := time.Now()
			mock.ExpectQuery(`FROM projects WHERE slug = \$1`).
				WillReturnRows(sqlmock.NewRows(projectSelectColumns).AddRow(projectID, "Example", "p", "github", now, now))
			mock.ExpectQuery(`SELECT COUNT\(\*\) FROM project_access`).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
			mock.ExpectQuery(`SELECT role FROM project_access`).WillReturnError(assert.AnError)

			engine := gin.New()
			engine.Use(func(c *gin.Context) {
				c.Set("user_id", userID.String())
				c.Set("user_role", "developer")
				c.Next()
			})
			registerProjectRoleRoute(engine, h, projectRoleRoutes[1])
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, projectRoleRequest(projectRoleRoutes[1], "p", uuid.Nil))
			require.Equal(t, tc.want, w.Code, w.Body.String())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// TestProjectRole_RollbackLeverUnaffected: any admin while
// ENCLII_TENANT_SCOPE_ENFORCE is off (the ADR-003 rollback lever) passes
// without a single role query, as before this change.
func TestProjectRole_RollbackLeverUnaffected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("ENCLII_PROJECT_ROLE_ENFORCE", "true")
	t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "false")
	h, mock, cleanup := setupAuthzHandler(t)
	defer cleanup()
	h.auth = &auth.JWTManager{}
	now := time.Now()
	projectID := uuid.New()
	mock.ExpectQuery(`FROM projects WHERE slug = \$1`).
		WillReturnRows(sqlmock.NewRows(projectSelectColumns).AddRow(projectID, "Example", "p", "github", now, now))

	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("user_id", uuid.New().String())
		c.Set("user_role", "admin")
		c.Set("user_roles", []string{"admin"})
		c.Next()
	})
	registerProjectRoleRoute(engine, h, projectRoleRoutes[2])
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, projectRoleRequest(projectRoleRoutes[2], "p", uuid.Nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestProjectRole_ModeFlag pins the default: only an explicit opt-in refuses.
func TestProjectRole_ModeFlag(t *testing.T) {
	for value, want := range map[string]auth.ProjectRoleMode{
		"": auth.ProjectRoleLogOnly, "false": auth.ProjectRoleLogOnly, "log-only": auth.ProjectRoleLogOnly,
		"garbage": auth.ProjectRoleLogOnly, "true": auth.ProjectRoleEnforce, "1": auth.ProjectRoleEnforce,
		"enforce": auth.ProjectRoleEnforce, " ON ": auth.ProjectRoleEnforce,
	} {
		t.Setenv("ENCLII_PROJECT_ROLE_ENFORCE", value)
		assert.Equal(t, want, auth.ProjectRoleEnforcement(), "value %q", value)
	}
}
