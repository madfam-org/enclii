package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
)

// listedAdminAuth is an auth manager whose ENCLII_ADMIN_EMAILS set is given.
type listedAdminAuth struct {
	*auth.JWTManager
	emails map[string]bool
}

func (a listedAdminAuth) IsAdminEmail(email string) bool { return a.emails[email] }

func TestTenantZeroReachMirrorsTheRouteGuards(t *testing.T) {
	cases := []struct {
		name       string
		role       string
		rank       bool
		tenantZero bool
		adr003     bool
		today      []string
		loses      []string
	}{
		{"tenant-zero operator", "admin", true, true, true, []string{"admin", "ops", "providers"}, []string{}},
		{"platform rank outside the team", "admin", true, false, true, []string{"admin", "ops", "providers"}, []string{"admin", "ops", "providers"}},
		{"tenant administrator", "admin", false, false, true, []string{"ops", "providers"}, []string{"ops", "providers"}},
		{"tenant administrator, ADR-003 off", "superadmin", false, false, false, []string{"admin", "ops", "providers"}, []string{"admin", "ops", "providers"}},
		{"tenant_admin string, ranked", "tenant_admin", true, false, true, []string{"ops", "providers"}, []string{"ops", "providers"}},
		{"developer", "developer", false, false, true, []string{}, []string{}},
		{"developer with the rank bit", "developer", true, false, true, []string{}, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			today, loses := tenantZeroReach(tc.role, tc.rank, tc.tenantZero, tc.adr003)
			require.Equal(t, tc.today, today)
			require.Equal(t, tc.loses, loses)
		})
	}
}

func TestTenantZeroDryRunNamesWhoLosesReach(t *testing.T) {
	resetTenantZeroObservations(t)
	t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "true")
	t.Setenv(tenantZeroTeamEnv, testTenantZeroTeam)
	t.Setenv(tenantZeroEnforceEnv, "")
	t.Setenv("ENCLII_PLATFORM_ADMIN_EMAILS", "owner@example.org,Operator@example.org")
	t.Setenv("ENCLII_ADMIN_EMAILS", "operator@example.org")

	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	h.auth = listedAdminAuth{JWTManager: &auth.JWTManager{}, emails: map[string]bool{"operator@example.org": true}}

	owner, operator, tenantAdmin, machine, memberNoRank := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mock.ExpectQuery(`FROM users u`).
		WithArgs(pq.Array([]string{"owner@example.org", "operator@example.org"}), testTenantZeroTeam).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "role", "is_platform_admin", "service_account", "member", "teams"}).
			AddRow(owner, "owner@example.org", "admin", true, false, true, 2).
			AddRow(operator, "operator@example.org", "developer", true, false, false, 1).
			AddRow(tenantAdmin, "tenant-admin@example.org", "admin", false, false, false, 1).
			AddRow(machine, "", "developer", false, true, false, 0).
			AddRow(memberNoRank, "member@example.org", "developer", false, false, true, 1))
	used := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	ownerToken, ciToken, viewerToken := uuid.New(), uuid.New(), uuid.New()
	mock.ExpectQuery(`FROM api_tokens`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "name", "prefix", "scopes", "expires_at", "last_used_at", "created_at"}).
			AddRow(ownerToken, owner, "dispatch-service", "enclii_ab", "{admin}", nil, used, used).
			AddRow(ciToken, operator, "ci", "enclii_cd", "{admin}", nil, used, used).
			AddRow(viewerToken, operator, "read", "enclii_ef", "{viewer}", nil, nil, used))

	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set(ctxKeyTenantZero, tenantZeroVerdict{Operator: true})
		c.Next()
	})
	engine.GET("/v1/admin/tenant-zero/dry-run", h.TenantZeroDryRun)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/admin/tenant-zero/dry-run", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())

	var resp TenantZeroDryRunResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.False(t, resp.EnforcementActive)
	require.True(t, resp.TenantZeroConfigured)
	require.Equal(t, testTenantZeroTeam, resp.TenantZeroTeam)
	require.True(t, resp.CallerIsTenantZero)
	require.Equal(t, 3, resp.PrincipalsReachingToday)
	require.Equal(t, 2, resp.PrincipalsLosingReach)
	require.Equal(t, 1, resp.APITokensLosingReach)
	require.Equal(t, 1, resp.TenantZeroOperators)
	require.Equal(t, 1, resp.ServiceAccounts)

	rows := map[uuid.UUID]TenantZeroPrincipalReach{}
	for _, p := range resp.Principals {
		rows[p.UserID] = p
	}
	require.True(t, rows[owner].TenantZero)
	require.Empty(t, rows[owner].Loses)
	require.Equal(t, "admin", rows[owner].APITokens[0].EffectiveRole)
	require.Empty(t, rows[owner].APITokens[0].Loses, "a tenant-zero operator's token keeps its reach")

	require.Equal(t, "admin", rows[operator].SessionRole, "ENCLII_ADMIN_EMAILS raises the session to admin")
	require.Equal(t, []string{"admin", "ops", "providers"}, rows[operator].Loses)
	require.Equal(t, []string{"admin", "ops", "providers"}, rows[operator].APITokens[0].Loses)
	require.Equal(t, "viewer", rows[operator].APITokens[1].EffectiveRole)
	require.Empty(t, rows[operator].APITokens[1].ReachesToday)

	require.Equal(t, []string{"ops", "providers"}, rows[tenantAdmin].Loses)
	require.Equal(t, "service_account", rows[machine].Kind)
	require.Empty(t, rows[machine].ReachesToday)
	require.True(t, rows[memberNoRank].TenantZeroMember)
	require.False(t, rows[memberNoRank].TenantZero)

	require.Len(t, resp.Warnings, 3)
	require.Contains(t, resp.Warnings[0], "lack the platform rank")
	require.Contains(t, resp.Warnings[1], "principals lose reach")
	require.Contains(t, resp.Warnings[2], "API tokens lose reach")
	require.Contains(t, resp.Surfaces, tenantZeroSurfaceDispatch)
}

func TestTenantZeroDryRunWarnsWhenNobodyWouldPass(t *testing.T) {
	for _, slug := range []string{"", testTenantZeroTeam} {
		t.Run("team="+slug, func(t *testing.T) {
			resetTenantZeroObservations(t)
			t.Setenv(tenantZeroTeamEnv, slug)
			t.Setenv("ENCLII_PLATFORM_ADMIN_EMAILS", "")
			t.Setenv("ENCLII_ADMIN_EMAILS", "")
			h, mock, cleanup := setupTenantScopeHandler(t)
			defer cleanup()
			h.auth = &auth.JWTManager{}
			machine := uuid.New()
			mock.ExpectQuery(`FROM users u`).
				WillReturnRows(sqlmock.NewRows([]string{"id", "email", "role", "is_platform_admin", "service_account", "member", "teams"}).
					AddRow(machine, "", "admin", false, true, false, 0))
			mock.ExpectQuery(`FROM api_tokens`).
				WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "name", "prefix", "scopes", "expires_at", "last_used_at", "created_at"}))
			engine := gin.New()
			engine.GET("/r", h.TenantZeroDryRun)
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/r", nil))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var resp TenantZeroDryRunResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			require.Contains(t, resp.Warnings[0], "every caller would be refused")
			require.Contains(t, resp.Warnings[len(resp.Warnings)-1], "client_credentials principal cannot be tenant zero")
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestTenantZeroDryRunReportsObservedRefusals(t *testing.T) {
	resetTenantZeroObservations(t)
	t.Setenv(tenantZeroTeamEnv, testTenantZeroTeam)
	tenantZeroObserved.record(TenantZeroObservation{Surface: tenantZeroSurfaceOps, Reason: tenantZeroReasonNotMember,
		UserID: "u1", AuthType: "api_token", APITokenID: "t1", Route: "POST /v1/ops/:domain/:action", Count: 1, LastSeen: time.Now()})
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	h.auth = &auth.JWTManager{}
	mock.ExpectQuery(`FROM users u`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "role", "is_platform_admin", "service_account", "member", "teams"}))
	engine := gin.New()
	engine.GET("/r", h.TenantZeroDryRun)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/r", nil))
	var resp TenantZeroDryRunResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Len(t, resp.ObservedRefusals, 1)
	require.Equal(t, "t1", resp.ObservedRefusals[0].APITokenID)
	require.False(t, resp.ObservedSince.IsZero())
}

func TestTenantZeroDryRunFailsClosedOnDatabaseError(t *testing.T) {
	t.Setenv(tenantZeroTeamEnv, testTenantZeroTeam)
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	mock.ExpectQuery(`FROM users u`).WillReturnError(errors.New("database unavailable"))
	engine := gin.New()
	engine.GET("/r", h.TenantZeroDryRun)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/r", nil))
	require.Equal(t, http.StatusInternalServerError, w.Code)
}
