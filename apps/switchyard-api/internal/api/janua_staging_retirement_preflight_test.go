package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/checks"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastageretire"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
	"github.com/stretchr/testify/require"
	admissionv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktypes "k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func TestJanuaRetirementPreflightRouteScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("ENCLII_TENANT_SCOPE_ENFORCE", "false")
	id, actor, project := uuid.New(), uuid.New(), uuid.New()
	path := "/v1/admin/projects/janua/environments/staging/inert-materialization/" + id.String() + "/retirement-preflight"
	for _, item := range []struct {
		name, method, target, body string
		operator, readsProject     bool
		queryOutcome               string
		status                     int
	}{
		{"tenant admin denied", http.MethodGet, path, "", false, false, "", http.StatusForbidden},
		{"query denied", http.MethodGet, path + "?apply=true", "", true, false, "", http.StatusBadRequest},
		{"empty query denied", http.MethodGet, path + "?", "", true, false, "", http.StatusBadRequest},
		{"body denied", http.MethodGet, path, "{}", true, false, "", http.StatusBadRequest},
		{"operation must be UUID", http.MethodGet, strings.Replace(path, id.String(), "another-operation", 1), "", true, false, "", http.StatusBadRequest},
		{"operation must be canonical", http.MethodGet, strings.Replace(path, id.String(), strings.ToUpper(id.String()), 1), "", true, false, "", http.StatusBadRequest},
		{"project fixed", http.MethodGet, strings.Replace(path, "/janua/", "/foreign/", 1), "", true, false, "", http.StatusBadRequest},
		{"no write route", http.MethodPost, path, "", true, false, "", http.StatusNotFound},
		{"no delete route", http.MethodDelete, path, "", true, false, "", http.StatusNotFound},
		{"another actor's operation", http.MethodGet, path, "", true, true, "absent", http.StatusNotFound},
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

func TestJanuaRetirementPreflightReadsOnlyAndRedacts(t *testing.T) {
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
	plan, err := januastage.BuildPlan(id, intent, strings.Repeat("b", 40), "private-uid-namespace", "private-uid-baseline", files)
	require.NoError(t, err)
	encoded, err := json.Marshal(plan)
	require.NoError(t, err)

	h, mock, _, router := inertDiagnosticRouteFixture(t, actor, true, true)
	expectInertDiagnosticProject(mock, project)
	mock.ExpectQuery(`SELECT o.payload`).WithArgs(id, actor, project).
		WillReturnRows(sqlmock.NewRows([]string{"plan", "completion", "objects", "history"}).AddRow(encoded, false, []byte(`{}`), []byte(`{}`)))

	listKinds := map[schema.GroupVersionResource]string{}
	for resource := range januastageretire.Lists() {
		listKinds[resource] = "List"
	}
	dynamic := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds)
	for i, coordinate := range januastageretire.Order() {
		for _, object := range plan.Objects {
			if object.Kind == coordinate.Kind && object.Name == coordinate.Name {
				live := object.Body.DeepCopy()
				live.SetUID(ktypes.UID(fmt.Sprintf("private-uid-%d", i)))
				live.SetResourceVersion(fmt.Sprintf("private-rv-%d", i))
				if object.Kind == "Application" {
					require.NoError(t, unstructured.SetNestedSlice(live.Object, []any{map[string]any{"status": "Unknown"}}, "status", "resources"))
				}
				require.NoError(t, dynamic.Tracker().Add(live))
			}
		}
	}
	policy, binding := januastage.HeldAppProjectAdmission()
	policy.UID, policy.Generation, policy.Status.ObservedGeneration = "private-uid-policy", 1, 1
	policy.Status.TypeChecking = &admissionv1.TypeChecking{}
	binding.UID, binding.Generation = "private-uid-binding", 1
	kube := kubefake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: januastage.Namespace, UID: "private-uid-namespace",
			Labels: map[string]string{k8s.LabelProjectNamespace: project.String(), "enclii.dev/verify-signatures": "true"}}},
		&networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "default-deny", Namespace: januastage.Namespace, UID: "private-uid-baseline",
			Labels: map[string]string{"enclii.dev/managed-by": "onboarding-api", k8s.LabelProjectNamespace: project.String()}}, Spec: januaStageDNSOnlyBaseline()},
		policy, binding,
	)
	h.k8sClient = &k8s.Client{KubeClient: kube, DynamicClient: dynamic}

	response := httptest.NewRecorder()
	path := "/v1/admin/projects/janua/environments/staging/inert-materialization/" + id.String() + "/retirement-preflight"
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	var result januastageretire.Result
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Ready, response.Body.String())
	require.Equal(t, "prepared", result.JournalState)
	require.False(t, result.RetirementAuthorized)
	require.False(t, result.DeleteCapability)
	require.Len(t, result.Rows, 6)

	// Read-only: every native verb is get or list, on the closed reads.
	require.Len(t, dynamic.Actions(), 16)
	for _, action := range append(dynamic.Actions(), kube.Actions()...) {
		require.Contains(t, []string{"get", "list"}, action.GetVerb(), action.GetResource().String())
	}
	require.Len(t, kube.Actions(), 4)
	body := response.Body.String()
	for _, private := range []string{"private-uid", "private-rv", plan.SHA256, plan.SourceRevision, `"spec"`} {
		require.NotContains(t, body, private)
	}
}

func TestJanuaRetireReaderRefusesReadsOutsideTheClosedSet(t *testing.T) {
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	reader := januaRetireReader{client: client}
	_, err := reader.Get(t.Context(), januastageretire.ServicesResource, januastage.Namespace, "other")
	require.ErrorIs(t, err, januastage.ErrRefused)
	_, err = reader.Get(t.Context(), januastageretire.ApplicationsResource, januastage.Namespace, januastage.Application)
	require.ErrorIs(t, err, januastage.ErrRefused)
	_, err = reader.List(t.Context(), januastageretire.PodsResource, "argocd")
	require.ErrorIs(t, err, januastage.ErrRefused)
	_, err = reader.List(t.Context(), januastageretire.ServicesResource, januastage.Namespace)
	require.ErrorIs(t, err, januastage.ErrRefused)
	require.Empty(t, client.Actions())
}
