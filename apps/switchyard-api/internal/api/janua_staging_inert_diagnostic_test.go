package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/checks"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	ktypes "k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestJanuaInertDiagnosticActualRouteScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "false")
	id, actor, project := uuid.New(), uuid.New(), uuid.New()
	path := "/v1/admin/projects/janua/environments/staging/inert-materialization/" + id.String() + "/diagnostic"
	for _, item := range []struct {
		name, method, target, body string
		operator, readsProject     bool
		queryOutcome               string
		status                     int
	}{
		{"tenant admin denied", http.MethodGet, path, "", false, false, "", http.StatusForbidden},
		{"query denied", http.MethodGet, path + "?apply=true", "", true, false, "", http.StatusBadRequest},
		{"body denied", http.MethodGet, path, "{}", true, false, "", http.StatusBadRequest},
		{"operation must be UUID", http.MethodGet, strings.Replace(path, id.String(), "another-operation", 1), "", true, false, "", http.StatusBadRequest},
		{"project fixed", http.MethodGet, strings.Replace(path, "/janua/", "/foreign/", 1), "", true, false, "", http.StatusBadRequest},
		{"no write route", http.MethodPost, path, "", true, false, "", http.StatusNotFound},
		{"absent or foreign operation", http.MethodGet, path, "", true, true, "absent", http.StatusNotFound},
		{"journal failure redacted", http.MethodGet, path, "", true, true, "failed", http.StatusServiceUnavailable},
	} {
		t.Run(item.name, func(t *testing.T) {
			_, mock, client, router := inertDiagnosticRouteFixture(t, actor, item.operator, item.method == http.MethodGet)
			if item.readsProject {
				expectInertDiagnosticProject(mock, project)
				query := mock.ExpectQuery(`SELECT o.payload, .*WHERE o.id=\$1 AND o.actor_id=\$2 AND o.project_id=\$3`).WithArgs(id, actor, project)
				if item.queryOutcome == "failed" {
					query.WillReturnError(errors.New("private-journal-error-fixture"))
				} else {
					query.WillReturnRows(sqlmock.NewRows([]string{"plan", "completion", "objects", "history"}))
				}
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(item.method, item.target, strings.NewReader(item.body)))
			require.Equal(t, item.status, response.Code, response.Body.String())
			require.NotContains(t, response.Body.String(), "private-journal-error-fixture")
			require.Empty(t, client.Actions())
		})
	}
}

func TestJanuaInertDiagnosticActualRouteNamesOnlySixObjects(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "true")
	id, actor, project := uuid.New(), uuid.New(), uuid.New()
	var files []checks.ManifestFile
	for _, name := range []string{"api.yaml", "service.yaml", "secrets.yaml", "redis.yaml", "kustomization.yaml"} {
		body, err := os.ReadFile("../januastage/testdata/v1/" + name)
		require.NoError(t, err)
		files = append(files, checks.ManifestFile{Path: name, Content: string(body)})
	}
	intent := types.NewJanuaStagingIntent()
	intent.ID, intent.ProjectID, intent.EnvironmentID, intent.RepositoryRegistrationID = uuid.New(), project, uuid.New(), uuid.New()
	intent.PlanSHA256, intent.Recorded, intent.RecordedAt = strings.Repeat("a", 64), new(bool), time.Now().UTC().Format(time.RFC3339)
	*intent.Recorded = true
	plan, err := januastage.BuildPlan(id, intent, strings.Repeat("b", 40), "fixture-namespace", "fixture-baseline", files)
	require.NoError(t, err)
	encoded, err := json.Marshal(plan)
	require.NoError(t, err)
	h, mock, client, router := inertDiagnosticRouteFixture(t, actor, true, true)
	expectInertDiagnosticProject(mock, project)
	mock.ExpectQuery(`SELECT o.payload`).WithArgs(id, actor, project).
		WillReturnRows(sqlmock.NewRows([]string{"plan", "completion", "objects", "history"}).AddRow(encoded, false, []byte(`{}`), []byte(`{}`)))
	for _, object := range plan.Objects[:2] {
		actual := object.Body.DeepCopy()
		actual.SetUID(ktypes.UID("private-uid-" + object.Kind))
		require.NoError(t, client.Tracker().Add(actual))
	}
	response := httptest.NewRecorder()
	path := "/v1/admin/projects/janua/environments/staging/inert-materialization/" + id.String() + "/diagnostic"
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	var result januastage.InertOperationDiagnostic
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.Equal(t, "prepared", result.JournalState)
	require.Len(t, result.Objects, 6)
	require.Len(t, client.Actions(), 6)
	for i, action := range client.Actions() {
		planned := plan.Objects[i]
		gvr, ok := januaInertGVR(planned)
		require.True(t, ok)
		require.Equal(t, "get", action.GetVerb())
		require.Equal(t, gvr, action.GetResource())
		require.Equal(t, planned.Namespace, action.GetNamespace())
		require.Equal(t, planned.Name, action.(ktesting.GetAction).GetName())
	}
	require.Equal(t, "unretained_match", result.Objects[0].Observation)
	require.Equal(t, "unretained_match", result.Objects[1].Observation)
	require.Equal(t, "absent", result.Objects[2].Observation)
	require.NotContains(t, response.Body.String(), "private-uid-")
	require.NotContains(t, response.Body.String(), plan.SHA256)
	require.Nil(t, h.k8sClient.Kube())
}

func inertDiagnosticRouteFixture(t *testing.T, actor uuid.UUID, operator, expectAuthentication bool) (*Handler, sqlmock.Sqlmock, *dynamicfake.FakeDynamicClient, *gin.Engine) {
	t.Helper()
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, mock.ExpectationsWereMet())
		_ = database.Close()
	})
	if expectAuthentication {
		mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(actor).
			WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(operator))
	}
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	h := &Handler{auth: &auth.JWTManager{}, repos: db.NewRepositories(database), k8sClient: &k8s.Client{DynamicClient: client}, logger: testLogger(t)}
	router := gin.New()
	router.Use(withUserContext(actor, "admin"), func(c *gin.Context) { c.Set("user_role", "admin"); c.Next() })
	h.registerAdminRoutes(router.Group("/v1"))
	return h, mock, client, router
}

func expectInertDiagnosticProject(mock sqlmock.Sqlmock, project uuid.UUID) {
	now := time.Now()
	mock.ExpectQuery(`FROM projects WHERE slug`).WithArgs("janua").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "slug", "ci_runner_mode", "created_at", "updated_at"}).AddRow(project, "Fixture", "janua", "", now, now))
}
