package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
)

// The hetzner provider is the operating organization's own estate. It answers
// to tenant zero only: the platform rank AND membership of the team named by
// ENCLII_TENANT_ZERO_TEAM_ID. Invalid JSON proves the refusal happens before
// any parsing or adapter; a caller let through gets 400 for that body.
func TestHetznerRoutesAnswerToTenantZeroOnly(t *testing.T) {
	tenantZero := uuid.New()
	otherTeam := uuid.New()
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
		teams    []uuid.UUID
		teamErr  bool
		want     int
	}{
		{name: "tenant-zero operator", env: tenantZero.String(), platform: true, teams: []uuid.UUID{otherTeam, tenantZero}, want: http.StatusBadRequest},
		{name: "platform rank in another team", env: tenantZero.String(), platform: true, teams: []uuid.UUID{otherTeam}, want: http.StatusForbidden},
		{name: "tenant-zero member without platform rank", env: tenantZero.String(), platform: false, want: http.StatusForbidden},
		{name: "membership lookup fails", env: tenantZero.String(), platform: true, teamErr: true, want: http.StatusForbidden},
		{name: "tenant zero not configured", env: "", platform: true, want: http.StatusForbidden},
		{name: "tenant zero malformed", env: "madfam", platform: true, want: http.StatusForbidden},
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
					if _, err := tenantZeroTeamID(); err == nil {
						mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).
							WithArgs(userID).
							WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(tc.platform))
						if tc.platform {
							q := mock.ExpectQuery(`SELECT team_id FROM team_members WHERE user_id`).WithArgs(userID)
							if tc.teamErr {
								q.WillReturnError(errors.New("database unavailable"))
							} else {
								rows := sqlmock.NewRows([]string{"team_id"})
								for _, team := range tc.teams {
									rows.AddRow(team)
								}
								q.WillReturnRows(rows)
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

func TestTenantZeroTeamIDFailsClosed(t *testing.T) {
	t.Setenv(tenantZeroTeamEnv, "")
	_, err := tenantZeroTeamID()
	require.ErrorIs(t, err, errTenantZeroUnset)
	t.Setenv(tenantZeroTeamEnv, uuid.Nil.String())
	_, err = tenantZeroTeamID()
	require.Error(t, err)
	id := uuid.New()
	t.Setenv(tenantZeroTeamEnv, " "+id.String()+" ")
	got, err := tenantZeroTeamID()
	require.NoError(t, err)
	require.Equal(t, id, got)
}
