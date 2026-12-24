package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
)

const voxaStatusManifest = `apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: voxa-web
  project: voxa
spec:
  status:
    enabled: true
    entries:
      - {name: Voxa, group: Voxa, url: "https://voxa.madfam.io/api/health"}
      - {name: Voxa App, group: Voxa, url: "https://voxa-app.madfam.io/api/health"}
      - {name: Voxa API, group: Voxa, url: "https://voxa-api.madfam.io/health/ready"}
`

func voxaStatusRowsFixture(t *testing.T) (*corev1.ConfigMap, []json.RawMessage) {
	t.Helper()
	rows := []json.RawMessage{
		json.RawMessage(`{"name":"Voxa Staging","group":"Another Group","url":"https://voxa-staging.madfam.io/api/health","extension":{"keep":true}}`),
		json.RawMessage(`{"name":"Voxa Staging","group":"Voxa","url":"https://other.example.test/health"}`),
	}
	for i := len(rows); i < minimumStatusServiceCount(statusSiteMadfam); i++ {
		rows = append(rows, json.RawMessage(fmt.Sprintf(`{"name":"Service %d","group":"Other","url":"https://svc-%d.example.test/health"}`, i, i)))
	}
	all := append([]json.RawMessage(nil), rows...)
	for _, row := range retiredVoxaStatusRows {
		item, err := json.Marshal(row)
		require.NoError(t, err)
		all = append(all, json.RawMessage(item))
	}
	raw, err := json.Marshal(all)
	require.NoError(t, err)
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "enclii", Name: "status-config-madfam", UID: "configmap-uid", ResourceVersion: "77",
			Labels: map[string]string{"keep": "label"}, Annotations: map[string]string{"keep": "annotation"},
		},
		Data: map[string]string{"services-config": string(raw), "site-name": "MADFAM Status"},
	}, rows
}

func TestVoxaStatusRetirementPreservesReintroducedAndUnrelatedRows(t *testing.T) {
	current, retained := voxaStatusRowsFixture(t)
	protected, err := voxaProtectedStatusRows(voxaStatusManifest)
	require.NoError(t, err)
	next, remove, before, err := planVoxaStatusRetirement(current.Data["services-config"], protected)
	require.NoError(t, err)
	require.Equal(t, len(retained)+2, before)
	require.Equal(t, retiredVoxaStatusRows[:], remove)
	var actual []json.RawMessage
	require.NoError(t, json.Unmarshal(next, &actual))
	require.Len(t, actual, len(retained))
	for i, row := range actual {
		require.JSONEq(t, string(retained[i]), string(row))
	}

	reintroduced := voxaStatusManifest + `      - {name: Voxa Staging, group: VOXA, url: "https://reintroduced.example.test/health"}
      - {name: Voxa Staging API Reintroduced, group: Voxa, url: "https://voxa-api-staging.madfam.io/health/ready"}
`
	protected, err = voxaProtectedStatusRows(reintroduced)
	require.NoError(t, err)
	next, remove, _, err = planVoxaStatusRetirement(current.Data["services-config"], protected)
	require.NoError(t, err)
	require.Empty(t, remove)
	require.Equal(t, current.Data["services-config"], string(next))
	_, err = voxaProtectedStatusRows("kind: Service")
	require.Error(t, err)

	retired, err := json.Marshal(retiredVoxaStatusRows[:])
	require.NoError(t, err)
	_, _, _, err = planVoxaStatusRetirement(string(retired), nil)
	require.ErrorContains(t, err, "minimum service count")
	duplicate := strings.TrimSuffix(string(retired), "]") + "," + strings.TrimPrefix(string(retired), "[")
	_, _, _, err = planVoxaStatusRetirement(duplicate, nil)
	require.ErrorContains(t, err, "duplicate retired Voxa row")
}

func TestVoxaStatusRetirementOnlyAcceptsClosedRequests(t *testing.T) {
	for _, raw := range []string{
		`{}`, `null`, `{"Dry_Run":true}`, `{"dry_run":null}`, `{"dry_run":true,"dry_run":false}`,
		`{"dry_run":true,"reason":null}`, `{"dry_run":true,"site":"enclii"}`, `{"dry_run":true}{}`, `{"dry_run":false}`,
	} {
		_, ok := parseVoxaStatusRetirementRequest([]byte(raw))
		require.False(t, ok, raw)
	}
	_, ok := parseVoxaStatusRetirementRequest([]byte(`{"dry_run":true}`))
	require.True(t, ok)
}

func TestVoxaStatusRetirementPlanAuditAndCAS(t *testing.T) {
	for _, scenario := range []string{"apply", "changed source", "audit unavailable", "conflict"} {
		t.Run(scenario, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			current, _ := voxaStatusRowsFixture(t)
			client := k8sfake.NewSimpleClientset(current)
			database, audit, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = database.Close() })
			handler := &Handler{
				config: &config.Config{}, k8sClient: &k8sclient.Client{KubeClient: client},
				repos: &db.Repositories{AuditLogs: db.NewAuditLogRepository(database)},
			}
			actor := uuid.New()
			router := gin.New()
			router.Use(withUserContext(actor, "admin"))
			revision := strings.Repeat("a", 40)
			router.POST("/retire", func(c *gin.Context) {
				handler.retireVoxaStagingStatus(c, func(context.Context) (string, string, error) {
					return voxaStatusManifest, revision, nil
				})
			})
			request := func(raw string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/retire", strings.NewReader(raw)))
				return rec
			}

			preview := request(`{"dry_run":true}`)
			require.Equal(t, http.StatusOK, preview.Code, preview.Body.String())
			var response struct{ Plan voxaStatusRetirementPlan }
			require.NoError(t, json.Unmarshal(preview.Body.Bytes(), &response))
			require.Equal(t, retiredVoxaStatusRows[:], response.Plan.Remove)
			require.Len(t, client.Actions(), 1)
			require.Equal(t, "get", client.Actions()[0].GetVerb())
			client.ClearActions()

			updates := 0
			client.PrependReactor("update", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
				updates++
				obj := action.(k8stesting.UpdateAction).GetObject().(*corev1.ConfigMap)
				require.Equal(t, current.ResourceVersion, obj.ResourceVersion)
				require.Equal(t, current.UID, obj.UID)
				require.Equal(t, current.Labels, obj.Labels)
				require.Equal(t, current.Annotations, obj.Annotations)
				require.Equal(t, current.Data["site-name"], obj.Data["site-name"])
				require.NotContains(t, obj.Data["services-config"], retiredVoxaStatusRows[1].URL)
				if scenario == "conflict" {
					return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, current.Name, fmt.Errorf("changed version"))
				}
				return false, nil, nil
			})

			wantStatus, wantUpdates := http.StatusConflict, 0
			switch scenario {
			case "changed source":
				revision = strings.Repeat("b", 40)
			case "audit unavailable":
				audit.ExpectExec("INSERT INTO audit_logs").WillReturnError(fmt.Errorf("audit unavailable"))
				wantStatus = http.StatusServiceUnavailable
			case "apply", "conflict":
				for range 2 {
					audit.ExpectExec("INSERT INTO audit_logs").WillReturnResult(sqlmock.NewResult(1, 1))
				}
				wantUpdates = 1
				if scenario == "apply" {
					wantStatus = http.StatusOK
				}
			}
			apply := request(fmt.Sprintf(`{"dry_run":false,"expect_plan_sha256":%q,"reason":"Reviewed retired staging checks"}`, response.Plan.PlanSHA256))
			require.Equal(t, wantStatus, apply.Code, apply.Body.String())
			require.Equal(t, wantUpdates, updates)
			require.NoError(t, audit.ExpectationsWereMet())
		})
	}
}

func TestVoxaStatusRetirementRouteRequiresPlatformRank(t *testing.T) {
	t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "false")
	gin.SetMode(gin.TestMode)
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	actor := uuid.New()
	mock.ExpectQuery("SELECT is_platform_admin FROM users WHERE id").WithArgs(actor).
		WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(false))
	handler := &Handler{auth: &auth.JWTManager{}, repos: &db.Repositories{TenantScope: db.NewTenantScopeRepository(database)}, logger: testLogger(t)}
	router := gin.New()
	router.Use(withUserContext(actor, "admin"), func(c *gin.Context) { c.Set("user_role", "admin"); c.Next() })
	handler.registerAdminRoutes(router.Group("/v1"))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/status/retire-voxa-staging", strings.NewReader(`{"dry_run":true}`))
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.NoError(t, mock.ExpectationsWereMet())
}
