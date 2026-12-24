package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"
)

const telesiaCustodyRoute = "/v1/ops/secrets/telesia-web-custody"

func telesiaMetadataFixture(extra string) string {
	return `{"kind":"PartialObjectMetadata","apiVersion":"meta.k8s.io/v1","metadata":{` +
		`"name":"telesia-web-secrets","namespace":"telesia","uid":"fixture-current",` +
		`"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"fixture-private"}` +
		extra + "}}"
}

func TestTelesiaWebCustodyReadIsRestrictedToMetadataAndCurrentOwner(t *testing.T) {
	const matchingOwner = `,"ownerReferences":[{"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","controller":true,"name":"telesia-web-secrets","uid":"fixture-current"}]`
	const staleOwner = `,"ownerReferences":[{"apiVersion":"external-secrets.io/v1beta1","kind":"ExternalSecret","controller":true,"name":"telesia-web-secrets","uid":"fixture-stale"}]`
	const foreignOwner = `,"ownerReferences":[{"apiVersion":"v1","kind":"ConfigMap","controller":true,"name":"fixture-other","uid":"fixture-current"}]`
	const notFound = `{"apiVersion":"v1","kind":"Status","reason":"NotFound","code":404,"details":{"kind":"secrets","name":"telesia-web-secrets"}}`
	const missingESO = `{"apiVersion":"v1","kind":"Status","reason":"NotFound","code":404,"details":{"group":"external-secrets.io","kind":"externalsecrets","name":"telesia-web-secrets"}}`
	tests := []struct {
		name, secret, eso, ownership string
		secretStatus, esoStatus      int
	}{
		{name: "absent", secret: notFound, secretStatus: 404, ownership: "absent"},
		{name: "unowned", secret: telesiaMetadataFixture(""), ownership: "unowned"},
		{name: "foreign owner", secret: telesiaMetadataFixture(foreignOwner), ownership: "other_owner"},
		{name: "current ESO", secret: telesiaMetadataFixture(matchingOwner), eso: telesiaMetadataFixture(""), ownership: "external_secret_owned"},
		{name: "stale ESO", secret: telesiaMetadataFixture(staleOwner), eso: telesiaMetadataFixture(""), ownership: "other_owner"},
		{name: "missing ESO", secret: telesiaMetadataFixture(matchingOwner), eso: missingESO, esoStatus: 404, ownership: "other_owner"},
		{name: "full Secret refused", secret: `{"kind":"Secret","apiVersion":"v1","data":{"value":"full-object-private"}}`},
		{name: "forged metadata with Secret fields refused", secret: strings.TrimSuffix(telesiaMetadataFixture(""), "}") + `,"data":{"value":"full-object-private"}}`},
		{name: "wrong name", secret: strings.ReplaceAll(telesiaMetadataFixture(""), "telesia-web-secrets", "foreign-secret")},
		{name: "wrong namespace", secret: strings.ReplaceAll(telesiaMetadataFixture(""), `"namespace":"telesia"`, `"namespace":"foreign"`)},
		{name: "terminating object", secret: telesiaMetadataFixture(`,"deletionTimestamp":"2026-01-01T00:00:00Z"`)},
		{name: "untyped 404 is not evidence", secret: "not found", secretStatus: 404},
		{name: "unnegotiated 406 is not retried", secret: "unsupported", secretStatus: 406},
		{name: "redirect is not followed", secret: "redirect", secretStatus: 302},
		{name: "authorization errors are not absence", secret: "private upstream refusal", secretStatus: 403},
		{name: "oversized body", secret: telesiaMetadataFixture("") + strings.Repeat(" ", telesiaMetadataLimit)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var requests []string
			var mu sync.Mutex
			cluster := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests = append(requests, r.URL.Path)
				mu.Unlock()
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, []string{telesiaMetadataMedia}, r.Header.Values("Accept"))
				assert.Empty(t, r.URL.RawQuery)
				body, status := tc.secret, tc.secretStatus
				if r.URL.Path == telesiaESOPath {
					body, status = tc.eso, tc.esoStatus
				}
				if status == 0 {
					status = http.StatusOK
				}
				w.Header().Set("Content-Type", "application/json")
				if status == http.StatusFound {
					w.Header().Set("Location", "/forbidden-redirect")
				}
				w.WriteHeader(status)
				fmt.Fprint(w, body)
			}))
			defer cluster.Close()
			state, err := readTelesiaWebSecretCustody(t.Context(), &rest.Config{Host: cluster.URL})
			wantPaths := []string{telesiaWebObjectPath}
			if tc.eso != "" {
				wantPaths = append(wantPaths, telesiaESOPath)
			}
			mu.Lock()
			observedPaths := append([]string(nil), requests...)
			mu.Unlock()
			require.Equal(t, wantPaths, observedPaths)
			require.Equal(t, tc.ownership, state)
			if tc.ownership == "" {
				require.ErrorIs(t, err, errTelesiaCustodyUnverified)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestTelesiaWebCustodyRouteEnforcesPlatformAndExistingProject(t *testing.T) {
	t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "false")
	for _, tc := range []struct {
		name, query, body                string
		platform, project, foreignActing bool
		code                             int
	}{
		{name: "tenant admin", code: 403},
		{name: "foreign selector", platform: true, query: "?namespace=foreign", code: 400},
		{name: "empty selector", platform: true, query: "?", code: 400},
		{name: "body", platform: true, body: "{}", code: 400},
		{name: "unknown project", platform: true, code: 404},
		{name: "platform acting outside Telesia tenant", platform: true, project: true, foreignActing: true, code: 404},
		{name: "fixed target", platform: true, project: true, code: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			cluster := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, telesiaMetadataFixture(""))
			}))
			defer cluster.Close()
			kubeconfig := filepath.Join(t.TempDir(), "fixture-kubeconfig")
			require.NoError(t, os.WriteFile(kubeconfig, []byte(fmt.Sprintf(`
apiVersion: v1
kind: Config
clusters:
- name: fixture
  cluster:
    server: %s
contexts:
- name: fixture
  context:
    cluster: fixture
current-context: fixture
`, cluster.URL)), 0o600))
			kube, err := k8s.NewClient(kubeconfig, "")
			require.NoError(t, err)

			database, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer database.Close()
			user := uuid.New()
			project := uuid.New()
			mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(user).
				WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(tc.platform))
			if tc.platform && tc.query == "" && tc.body == "" {
				lookup := mock.ExpectQuery(`SELECT id, name, slug, ci_runner_mode, created_at, updated_at FROM projects WHERE slug`).WithArgs(telesiaProject)
				rows := sqlmock.NewRows([]string{"id", "name", "slug", "ci_runner_mode", "created_at", "updated_at"})
				if tc.project {
					rows.AddRow(project, "Telesia", telesiaProject, "auto", time.Now(), time.Now())
				}
				lookup.WillReturnRows(rows)
			}
			if tc.foreignActing {
				mock.ExpectQuery(`SELECT team_id FROM projects WHERE id`).WithArgs(project).
					WillReturnRows(sqlmock.NewRows([]string{"team_id"}).AddRow(uuid.New()))
			}
			h := &Handler{
				auth: &auth.JWTManager{}, k8sClient: kube, logger: testLogger(t),
				repos: &db.Repositories{TenantScope: db.NewTenantScopeRepository(database), Projects: db.NewProjectRepository(database)},
			}
			gin.SetMode(gin.TestMode)
			router := gin.New()
			router.Use(withUserContext(user, "admin"))
			if tc.foreignActing {
				router.Use(func(c *gin.Context) {
					c.Set("acting_team_id", uuid.New())
					c.Next()
				})
			}
			registerOperatorRoutes(router.Group("/v1"), h)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, telesiaCustodyRoute+tc.query, strings.NewReader(tc.body)))
			require.Equal(t, tc.code, response.Code, response.Body.String())
			require.NoError(t, mock.ExpectationsWereMet())
			if tc.code == http.StatusOK {
				require.JSONEq(t, `{"ownership":"unowned"}`, response.Body.String())
				require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
				require.EqualValues(t, 1, requests.Load())
			} else {
				require.Zero(t, requests.Load())
			}
		})
	}
}
