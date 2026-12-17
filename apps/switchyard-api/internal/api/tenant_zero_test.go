package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
)

// The hetzner provider is the operating organization's own estate. It answers
// to tenant zero only: the platform rank AND membership of the team whose slug
// ENCLII_TENANT_ZERO_TEAM names. Invalid JSON proves the refusal happens
// before any parsing or adapter; a caller let through gets 400 for that body.
func TestHetznerRoutesAnswerToTenantZeroOnly(t *testing.T) {
	const tenantZero = "operating-team"
	paths := []string{
		"/v1/providers/hetzner/storage",
		"/v1/providers/hetzner/storage-snapshot-apply",
		"/v1/providers/hetzner/storage-protection-apply",
		"/v1/providers/hetzner/nodes",
		"/v1/providers/hetzner/%73torage",
	}
	cases := []struct {
		name     string
		env      string
		platform bool
		member   bool
		teamErr  bool
		want     int
	}{
		{name: "tenant-zero operator", env: tenantZero, platform: true, member: true, want: http.StatusBadRequest},
		{name: "platform rank outside the team", env: tenantZero, platform: true, member: false, want: http.StatusForbidden},
		{name: "team member without platform rank", env: tenantZero, platform: false, want: http.StatusForbidden},
		{name: "membership lookup fails", env: tenantZero, platform: true, teamErr: true, want: http.StatusForbidden},
		{name: "tenant zero not configured", env: "", platform: true, want: http.StatusForbidden},
		{name: "tenant zero malformed", env: "Operating Team", platform: true, want: http.StatusForbidden},
	}
	for _, enforce := range []string{"true", "false"} {
		for _, tc := range cases {
			for _, path := range paths {
				t.Run(enforce+"/"+tc.name+path, func(t *testing.T) {
					t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", enforce)
					t.Setenv(tenantZeroTeamEnv, tc.env)
					h, mock, cleanup := setupTenantScopeHandler(t)
					defer cleanup()
					h.auth = &auth.JWTManager{}
					userID := uuid.New()
					if _, err := tenantZeroTeamSlug(); err == nil {
						mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).
							WithArgs(userID).
							WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(tc.platform))
						if tc.platform {
							q := mock.ExpectQuery(`SELECT EXISTS \(SELECT 1 FROM team_members tm JOIN teams t`).WithArgs(userID, tenantZero)
							if tc.teamErr {
								q.WillReturnError(errors.New("database unavailable"))
							} else {
								q.WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.member))
							}
						}
					}
					engine := gin.New()
					engine.Use(withUserContext(userID, "admin"))
					registerOperatorRoutes(engine.Group("/v1"), h)
					w := httptest.NewRecorder()
					req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{"))
					req.Header.Set("Content-Type", "application/json")
					engine.ServeHTTP(w, req)
					require.Equal(t, tc.want, w.Code, w.Body.String())
					require.NoError(t, mock.ExpectationsWereMet())
				})
			}
		}
	}
}

func TestTenantZeroTeamSlugFailsClosed(t *testing.T) {
	t.Setenv(tenantZeroTeamEnv, "")
	_, err := tenantZeroTeamSlug()
	require.ErrorIs(t, err, errTenantZeroUnset)
	for _, bad := range []string{"Operating", "-team", "team-", "team zero", "a"} {
		t.Setenv(tenantZeroTeamEnv, bad)
		_, err = tenantZeroTeamSlug()
		require.Error(t, err, bad)
	}
	t.Setenv(tenantZeroTeamEnv, " operating-team ")
	got, err := tenantZeroTeamSlug()
	require.NoError(t, err)
	require.Equal(t, "operating-team", got)
}

// The production manifests name tenant zero, in both places that must agree.
func TestTenantZeroIsSetInBothProductionEnvironmentFiles(t *testing.T) {
	for _, path := range []string{
		"../../../../infra/k8s/production/environment-patch.yaml",
		"../../../../infra/k8s/components/environment/production.env",
	} {
		raw, err := os.ReadFile(path)
		require.NoError(t, err, path)
		require.Contains(t, string(raw), tenantZeroTeamEnv, path)
		require.Contains(t, string(raw), "madfam-infra", path)
	}
}
