package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/lockbox"
	"github.com/stretchr/testify/require"
)

func TestJanuaStagingCustodyRouteRequiresExactProjectAndOperator(t *testing.T) {
	t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "false")
	gin.SetMode(gin.TestMode)
	const path = "/v1/admin/projects/janua/environments/staging/custody-readiness"
	for _, tc := range []struct {
		name, method, path, body string
		operator, project        bool
		vaultStatus, wantStatus  int
		wantBody                 string
		foreignActingTeam        bool
	}{
		{"tenant admin denied", http.MethodGet, path, "", false, false, 0, http.StatusForbidden, "", false},
		{"different project denied", http.MethodGet, strings.Replace(path, "/janua/", "/other/", 1), "", true, false, 0, http.StatusBadRequest, "", false},
		{"query denied", http.MethodGet, path + "?apply=false", "", true, false, 0, http.StatusBadRequest, "", false},
		{"body denied", http.MethodGet, path, "{}", true, false, 0, http.StatusBadRequest, "", false},
		{"method denied", http.MethodPost, path, "", true, false, 0, http.StatusNotFound, "", false},
		{"no persisted project", http.MethodGet, path, "", true, false, 0, http.StatusNotFound, "", false},
		{"writer unavailable", http.MethodGet, path, "", true, true, 0, http.StatusServiceUnavailable, `{"crypto":"unverified","redis":"unverified"}`, false},
		{"only aggregate states", http.MethodGet, path, "", true, true, http.StatusOK, http.StatusOK, `{"crypto":"absent","redis":"partial"}`, false},
		{"upstream conflict redacted", http.MethodGet, path, "", true, true, http.StatusConflict, http.StatusBadGateway, `{"crypto":"unverified","redis":"unverified"}`, false},
		{"platform operator acting for a foreign team", http.MethodGet, path, "", true, true, 0, http.StatusNotFound, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = database.Close() }()
			actor, project := uuid.New(), uuid.New()
			if tc.method == http.MethodGet {
				mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(actor).WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(tc.operator))
			}
			if tc.operator && tc.path == path && tc.method == http.MethodGet && tc.body == "" {
				rows := sqlmock.NewRows([]string{"id", "name", "slug", "ci_runner_mode", "created_at", "updated_at"})
				if tc.project {
					rows.AddRow(project, "Fixture", "janua", "", time.Now(), time.Now())
				}
				mock.ExpectQuery(`FROM projects WHERE slug`).WithArgs("janua").WillReturnRows(rows)
				if tc.foreignActingTeam {
					mock.ExpectQuery(`SELECT team_id FROM projects WHERE id`).WithArgs(project).WillReturnRows(sqlmock.NewRows([]string{"team_id"}).AddRow(uuid.New()))
				}
			}
			h := &Handler{auth: &auth.JWTManager{}, repos: db.NewRepositories(database), logger: testLogger(t)}
			var calls atomic.Int32
			if tc.vaultStatus != 0 {
				vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/secret/data/janua-staging" {
						t.Error("expected only the closed Vault read")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					w.WriteHeader(tc.vaultStatus)
					_, _ = fmt.Fprint(w, `{"data":{"data":{"redis_password":"sensitive-fixture"},"metadata":{"version":5,"destroyed":false,"deletion_time":""}}}`)
				}))
				t.Cleanup(vault.Close)
				h.SetVaultClient(lockbox.NewVaultClient(&lockbox.VaultConfig{Address: vault.URL, Enabled: true}))
			}
			router := gin.New()
			router.Use(withUserContext(actor, "admin"), func(c *gin.Context) {
				c.Set("user_role", "admin")
				if tc.foreignActingTeam {
					setActingTeam(c, uuid.New())
				}
				c.Next()
			})
			h.registerAdminRoutes(router.Group("/v1"))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
			require.Equal(t, tc.wantStatus, response.Code, response.Body.String())
			if tc.wantBody != "" {
				require.JSONEq(t, tc.wantBody, response.Body.String())
				require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			}
			if tc.vaultStatus != 0 {
				require.EqualValues(t, 1, calls.Load())
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
