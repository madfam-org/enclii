package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
)

const testTenantZeroTeam = "operating-team"

func resetTenantZeroObservations(t *testing.T) {
	t.Helper()
	tenantZeroObserved = newTenantZeroObservations(tenantZeroObservationLimit)
	t.Cleanup(func() { tenantZeroObserved = newTenantZeroObservations(tenantZeroObservationLimit) })
}

// withRoleContext is what the session auth paths set: the singular role the
// legacy RequireRole reads and the plural one the ADR-003 guards read.
func withRoleContext(userID uuid.UUID, role string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("user_id", userID.String())
		c.Set("user_role", role)
		c.Set("user_roles", []string{role})
		c.Next()
	}
}

func TestTenantZeroEnforcedOnlyOnExplicitTrue(t *testing.T) {
	for value, want := range map[string]bool{
		"": false, "false": false, "0": false, "off": false, "enforce": false, "maybe": false,
		"true": true, "TRUE": true, " true ": true, "1": true, "yes": true, "on": true,
	} {
		t.Setenv(tenantZeroEnforceEnv, value)
		require.Equal(t, want, TenantZeroEnforced(), "value %q", value)
	}
}

// dispatchCaller is one principal shape the staged gate must decide on.
type dispatchCaller struct {
	name     string
	role     string
	platform bool // users.is_platform_admin
	member   bool // member of the tenant-zero team
	teamErr  bool // the membership lookup fails
}

var dispatchCallers = []dispatchCaller{
	{name: "tenant-zero operator", role: "admin", platform: true, member: true},
	{name: "platform rank outside the team", role: "admin", platform: true},
	{name: "team member without the platform rank", role: "admin", member: true},
	{name: "membership lookup fails", role: "admin", platform: true, teamErr: true},
}

// expectDispatchCaller queues the rank read and, when the rank holds, the
// membership read. Both are read once per request (memoized), whichever
// guard asks first.
func expectDispatchCaller(mock sqlmock.Sqlmock, userID uuid.UUID, caller dispatchCaller) {
	mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(caller.platform))
	if !caller.platform {
		return
	}
	q := mock.ExpectQuery(`SELECT EXISTS \(SELECT 1 FROM team_members tm JOIN teams t`).WithArgs(userID, testTenantZeroTeam)
	if caller.teamErr {
		q.WillReturnError(errors.New("database unavailable"))
		return
	}
	q.WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(caller.member))
}

// The /v1/ops and /v1/providers routes Dispatch calls: each route's own check
// runs first, then the staged gate. Invalid JSON proves a refused caller never
// reaches parsing; a caller let through gets 400 for that body.
func TestOpsAndProvidersAnswerToTenantZeroWhenEnforced(t *testing.T) {
	routes := []struct {
		method, path string
		rankOnly     bool // the route's own check is the platform rank
	}{
		{http.MethodPost, "/v1/ops/dns/list", false},
		{http.MethodPost, "/v1/ops/pods/restart", true},
		{http.MethodPost, "/v1/ops/inventory/topology", true},
		{http.MethodPost, "/v1/providers/cloudflare/zones", false},
		{http.MethodPost, "/v1/providers/cloudflare/r2", true},
		{http.MethodPost, "/v1/providers/github/repos", false},
		{http.MethodGet, "/v1/ops/capabilities", false},
		{http.MethodGet, "/v1/providers/capabilities", false},
	}
	for _, enforce := range []bool{false, true} {
		for _, caller := range dispatchCallers {
			for _, route := range routes {
				name := map[bool]string{false: "report-only", true: "enforced"}[enforce] + "/" + caller.name + "/" + route.method + route.path
				t.Run(name, func(t *testing.T) {
					resetTenantZeroObservations(t)
					t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "true")
					t.Setenv(tenantZeroTeamEnv, testTenantZeroTeam)
					t.Setenv(tenantZeroEnforceEnv, map[bool]string{false: "", true: "true"}[enforce])
					h, mock, cleanup := setupTenantScopeHandler(t)
					defer cleanup()
					h.auth = &auth.JWTManager{}
					userID := uuid.New()
					expectDispatchCaller(mock, userID, caller)

					engine := gin.New()
					engine.Use(withRoleContext(userID, caller.role))
					registerOperatorRoutes(engine.Group("/v1"), h)
					w := httptest.NewRecorder()
					req := httptest.NewRequest(route.method, route.path, strings.NewReader("{"))
					req.Header.Set("Content-Type", "application/json")
					engine.ServeHTTP(w, req)

					tenantZero := caller.platform && caller.member && !caller.teamErr
					ownCheckPasses := !route.rankOnly || caller.platform
					switch {
					case !ownCheckPasses:
						require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
						require.NotContains(t, w.Body.String(), "tenant zero", "the route's own check refuses first")
					case enforce && !tenantZero:
						require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
						require.Contains(t, w.Body.String(), "tenant zero only")
					default:
						require.NotEqual(t, http.StatusForbidden, w.Code, w.Body.String())
					}
					require.NoError(t, mock.ExpectationsWereMet())

					observed, _, _ := tenantZeroObserved.snapshot()
					if ownCheckPasses && !tenantZero {
						require.Len(t, observed, 1, "the gate records every refusal, made or would-be")
						require.Equal(t, enforce, observed[0].Enforced)
						require.Equal(t, userID.String(), observed[0].UserID)
					} else {
						require.Empty(t, observed)
					}
				})
			}
		}
	}
}

// The hetzner provider answers to tenant zero whatever the staged switch says.
func TestHetznerStaysEnforcedInReportOnlyMode(t *testing.T) {
	resetTenantZeroObservations(t)
	t.Setenv(tenantZeroTeamEnv, testTenantZeroTeam)
	t.Setenv(tenantZeroEnforceEnv, "")
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	h.auth = &auth.JWTManager{}
	userID := uuid.New()
	expectDispatchCaller(mock, userID, dispatchCaller{role: "admin", platform: true, member: false})
	engine := gin.New()
	engine.Use(withRoleContext(userID, "admin"))
	registerOperatorRoutes(engine.Group("/v1"), h)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/providers/hetzner/storage", strings.NewReader("{"))
	engine.ServeHTTP(w, req)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())
}

// The /v1/admin/* platform routes: RequireRole(admin), the platform rank,
// then the staged gate. The dry-run route is the probe: a caller let through
// runs its two report queries.
func TestAdminPlatformRoutesAnswerToTenantZeroWhenEnforced(t *testing.T) {
	for _, enforce := range []bool{false, true} {
		for _, caller := range dispatchCallers {
			name := map[bool]string{false: "report-only", true: "enforced"}[enforce] + "/" + caller.name
			t.Run(name, func(t *testing.T) {
				resetTenantZeroObservations(t)
				t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "true")
				t.Setenv(tenantZeroTeamEnv, testTenantZeroTeam)
				t.Setenv(tenantZeroEnforceEnv, map[bool]string{false: "", true: "true"}[enforce])
				h, mock, cleanup := setupTenantScopeHandler(t)
				defer cleanup()
				h.auth = &auth.JWTManager{}
				userID := uuid.New()
				expectDispatchCaller(mock, userID, caller)

				tenantZero := caller.platform && caller.member && !caller.teamErr
				letThrough := caller.platform && (tenantZero || !enforce)
				if letThrough {
					mock.ExpectQuery(`FROM users u`).
						WillReturnRows(sqlmock.NewRows([]string{"id", "email", "role", "is_platform_admin", "service_account", "member", "teams"}))
				}

				engine := gin.New()
				engine.Use(withRoleContext(userID, caller.role))
				h.registerAdminRoutes(engine.Group("/v1"))
				w := httptest.NewRecorder()
				engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/admin/tenant-zero/dry-run", nil))

				switch {
				case !caller.platform:
					require.Equal(t, http.StatusForbidden, w.Code)
					require.Contains(t, w.Body.String(), "platform_admin rank", "the rank refuses first")
				case !letThrough:
					require.Equal(t, http.StatusForbidden, w.Code)
					require.Contains(t, w.Body.String(), "tenant zero only")
				default:
					require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				}
				require.NoError(t, mock.ExpectationsWereMet())
			})
		}
	}
}

// The one tenant-visible admin route is not a Dispatch surface: a tenant
// administrator still reaches its handler with enforcement on.
func TestReconcileServicesStaysOffTheTenantZeroGate(t *testing.T) {
	t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "true")
	t.Setenv(tenantZeroTeamEnv, testTenantZeroTeam)
	t.Setenv(tenantZeroEnforceEnv, "true")
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	h.auth = &auth.JWTManager{}
	mock.ExpectQuery(`FROM projects`).WillReturnError(errors.New("no such project"))
	engine := gin.New()
	engine.Use(withRoleContext(uuid.New(), "admin"))
	h.registerAdminRoutes(engine.Group("/v1"))
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/admin/projects/acme/reconcile-services", nil))
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
}

// With tenant zero unconfigured, enforcement refuses everyone and report-only
// lets everyone through, each without a membership read.
func TestStagedGateWithTenantZeroUnconfigured(t *testing.T) {
	for _, enforce := range []string{"", "true"} {
		t.Run("enforce="+enforce, func(t *testing.T) {
			resetTenantZeroObservations(t)
			t.Setenv(tenantZeroTeamEnv, "")
			t.Setenv(tenantZeroEnforceEnv, enforce)
			h, mock, cleanup := setupTenantScopeHandler(t)
			defer cleanup()
			h.auth = &auth.JWTManager{}
			engine := gin.New()
			engine.Use(withPlatformAdminContext(uuid.New()))
			registerOperatorRoutes(engine.Group("/v1"), h)
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/ops/pods/restart", strings.NewReader("{")))
			if enforce == "true" {
				require.Equal(t, http.StatusForbidden, w.Code)
				require.Contains(t, w.Body.String(), tenantZeroReasonNotConfigured)
			} else {
				require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestTenantZeroCallerAnswersForTheCaller(t *testing.T) {
	for _, enforce := range []bool{false, true} {
		for _, caller := range dispatchCallers {
			for _, surface := range []string{"", "dispatch"} {
				t.Run(caller.name+"/"+surface, func(t *testing.T) {
					resetTenantZeroObservations(t)
					t.Setenv(tenantZeroTeamEnv, testTenantZeroTeam)
					t.Setenv(tenantZeroEnforceEnv, map[bool]string{false: "", true: "true"}[enforce])
					h, mock, cleanup := setupTenantScopeHandler(t)
					defer cleanup()
					userID := uuid.New()
					expectDispatchCaller(mock, userID, caller)
					engine := gin.New()
					engine.Use(withRoleContext(userID, caller.role))
					engine.GET("/v1/tenant-zero/caller", h.TenantZeroCaller)
					w := httptest.NewRecorder()
					engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/tenant-zero/caller?surface="+surface, nil))
					require.Equal(t, http.StatusOK, w.Code)
					require.Equal(t, "no-store", w.Header().Get("Cache-Control"))

					var resp TenantZeroCallerResponse
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
					tenantZero := caller.platform && caller.member && !caller.teamErr
					require.Equal(t, tenantZero, resp.TenantZero)
					require.Equal(t, enforce, resp.Enforced)
					require.True(t, resp.Configured)
					switch {
					case tenantZero:
						require.Empty(t, resp.Reason)
					case !caller.platform:
						require.Equal(t, tenantZeroReasonNoPlatformRank, resp.Reason)
					case caller.teamErr:
						require.Equal(t, tenantZeroReasonLookupFailed, resp.Reason)
					default:
						require.Equal(t, tenantZeroReasonNotMember, resp.Reason)
					}

					observed, _, _ := tenantZeroObserved.snapshot()
					if !tenantZero && surface == "dispatch" {
						require.Len(t, observed, 1)
						require.Equal(t, tenantZeroSurfaceDispatch, observed[0].Surface)
					} else {
						require.Empty(t, observed)
					}
					require.NoError(t, mock.ExpectationsWereMet())
				})
			}
		}
	}
}

func TestTenantZeroCallerWithoutPrincipalOrConfiguration(t *testing.T) {
	t.Setenv(tenantZeroTeamEnv, "")
	h, _, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	engine := gin.New()
	engine.GET("/v1/tenant-zero/caller", h.TenantZeroCaller)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/tenant-zero/caller", nil))
	var resp TenantZeroCallerResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.False(t, resp.TenantZero)
	require.False(t, resp.Configured)
	require.Equal(t, tenantZeroReasonNotConfigured, resp.Reason)

	t.Setenv(tenantZeroTeamEnv, testTenantZeroTeam)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/tenant-zero/caller", nil))
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.False(t, resp.TenantZero)
	require.Equal(t, tenantZeroReasonNoPrincipal, resp.Reason)
}

func TestTenantZeroObservationsAggregateAndBound(t *testing.T) {
	o := newTenantZeroObservations(2)
	base := TenantZeroObservation{Surface: "ops", Reason: tenantZeroReasonNotMember, UserID: "u1", AuthType: "session", Route: "POST /v1/ops/:domain/:action", Count: 1, LastSeen: time.Now()}
	require.True(t, o.record(base), "a new key is logged")
	require.False(t, o.record(base), "a repeated key only counts")
	other := base
	other.APITokenID = "token-1"
	require.True(t, o.record(other))
	third := base
	third.UserID = "u2"
	require.True(t, o.record(third), "a key past the limit is still logged")
	got, _, dropped := o.snapshot()
	require.Len(t, got, 2)
	require.Equal(t, 1, dropped)
	counts := map[string]int{}
	for _, obs := range got {
		counts[obs.APITokenID] = obs.Count
	}
	require.Equal(t, 2, counts[""])
	require.Equal(t, 1, counts["token-1"])
}

func TestTenantZeroObservationNamesTheMachineCaller(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/ops/dns/list", nil)
	tokenID := uuid.New()
	c.Set("user_id", "owner")
	c.Set("auth_type", "api_token")
	c.Set("api_token_id", tokenID)
	c.Set("api_token_name", "dispatch-service")
	obs := tenantZeroObservationFromRequest(c, tenantZeroSurfaceOps, tenantZeroReasonNotMember)
	require.Equal(t, "api_token", obs.AuthType)
	require.Equal(t, tokenID.String(), obs.APITokenID)
	require.Equal(t, "dispatch-service", obs.APITokenName)
	require.Equal(t, "/v1/ops/dns/list", obs.LastPath)
}
