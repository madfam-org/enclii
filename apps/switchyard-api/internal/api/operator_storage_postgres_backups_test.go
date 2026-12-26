package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
)

func backupEvidenceCluster() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "postgresql.cnpg.io/v1", "kind": "Cluster",
		"metadata": map[string]any{"name": "example-db", "namespace": "fixture", "uid": "private-uid", "resourceVersion": "17"},
		"spec":     map[string]any{"backup": map[string]any{"destinationPath": "private-bucket"}},
		"status": map[string]any{
			"firstRecoverabilityPoint":     "2026-02-01T00:00:00Z",
			"lastSuccessfulBackup":         "2026-02-02T03:00:00+02:00",
			"lastFailedBackup":             "2026-02-03T01:00:00Z",
			"lastSuccessfulBackupByMethod": map[string]any{"barmanObjectStore": "2026-02-02T01:00:00Z", "volumeSnapshot": "2026-02-01T00:00:00Z"},
			"conditions":                   []any{map[string]any{"type": "ContinuousArchiving", "status": "False", "message": "private-message"}},
			"phaseReason":                  "private-phase",
		},
	}}
}
func backupEvidenceRequest() operatorOperationRequest {
	return operatorOperationRequest{Operation: postgresBackupOperation, DryRun: true, Scope: map[string]string{"namespace": "fixture"}, Args: map[string]string{"target": "example-db"}}
}

func TestOpsStoragePostgresBackups(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cluster := backupEvidenceCluster()
	dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), cluster)
	h := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dyn}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", h.HandleOpsOperation)
	req := backupEvidenceRequest()
	request := func() *httptest.ResponseRecorder {
		payload, err := json.Marshal(req)
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		httpReq := httptest.NewRequest(http.MethodPost, "/v1/ops/storage/postgres-backups", bytes.NewReader(payload))
		httpReq.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, httpReq)
		require.NotContains(t, rec.Body.String(), "private-")
		return rec
	}
	rec := request()
	require.Equal(t, http.StatusOK, rec.Code)
	var reply struct {
		DryRun bool                   `json:"dry_run"`
		Data   postgresBackupEvidence `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &reply))
	require.True(t, reply.DryRun)
	data := reply.Data
	require.Equal(t, "observed", data.Status)
	require.NotNil(t, data.LastSuccess)
	require.NotNil(t, data.LastFailure)
	require.NotNil(t, data.FirstRecoverability)
	require.Equal(t, "2026-02-02T01:00:00Z", data.LastSuccess.Format(time.RFC3339))
	require.True(t, data.LastFailure.After(*data.LastSuccess))
	require.Equal(t, "False", data.ContinuousArchiving)
	require.Len(t, data.SuccessByMethod, 2)
	require.Equal(t, *data.LastSuccess, data.SuccessByMethod["barmanObjectStore"])
	require.Len(t, dyn.Actions(), 1)
	action := dyn.Actions()[0].(k8stesting.GetAction)
	require.Equal(t, "get", action.GetVerb())
	require.Equal(t, "postgresql.cnpg.io/v1, Resource=clusters", action.GetResource().String())
	require.Equal(t, "fixture", action.GetNamespace())
	require.Equal(t, "example-db", action.GetName())
	req.DryRun = false
	req.Reason = "read only"
	rec = request()
	require.NotContains(t, rec.Body.String(), `"status":"succeeded"`)
	require.Len(t, dyn.Actions(), 1)
}

func TestOpsStoragePostgresBackupsRequiresExactScope(t *testing.T) {
	for test, change := range map[string]func(*operatorOperationRequest){
		"apply":               func(r *operatorOperationRequest) { r.DryRun = false },
		"another operation":   func(r *operatorOperationRequest) { r.Operation = "ops.storage.longhorn" },
		"empty namespace":     func(r *operatorOperationRequest) { r.Scope = nil },
		"empty target":        func(r *operatorOperationRequest) { r.Args = nil },
		"all namespaces":      func(r *operatorOperationRequest) { r.Scope["namespace"] = "*" },
		"target path":         func(r *operatorOperationRequest) { r.Args["target"] = "a/b" },
		"extra scope":         func(r *operatorOperationRequest) { r.Scope["project"] = "other" },
		"unexpected argument": func(r *operatorOperationRequest) { r.Args["selector"] = "anything" },
	} {
		t.Run(test, func(t *testing.T) {
			dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
			h := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dyn}}
			req := backupEvidenceRequest()
			change(&req)
			result := h.handleOpsReadOperation(t.Context(), "storage", "postgres-backups", req.Operation, req)
			require.Equal(t, "failed", result.Status)
			require.Empty(t, dyn.Actions())
		})
	}
}

func TestOpsStoragePostgresBackupsUnknown(t *testing.T) {
	for test, change := range map[string]func(*unstructured.Unstructured){
		"wrong name":       func(c *unstructured.Unstructured) { c.SetName("another") },
		"wrong namespace":  func(c *unstructured.Unstructured) { c.SetNamespace("another") },
		"unexpected group": func(c *unstructured.Unstructured) { c.SetAPIVersion("example.test/v1") },
		"deleted":          func(c *unstructured.Unstructured) { now := metav1.Now(); c.SetDeletionTimestamp(&now) },
		"missing identity": func(c *unstructured.Unstructured) { c.SetUID("") },
		"missing version":  func(c *unstructured.Unstructured) { c.SetResourceVersion("") },
		"missing status":   func(c *unstructured.Unstructured) { delete(c.Object, "status") },
		"no timestamp":     func(c *unstructured.Unstructured) { c.Object["status"] = map[string]any{} },
		"malformed": func(c *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(c.Object, "private-malformed", "status", "lastFailedBackup")
		},
		"invalid type": func(c *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(c.Object, true, "status", "lastSuccessfulBackup")
		},
		"future": func(c *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(c.Object, time.Now().Add(time.Hour).Format(time.RFC3339), "status", "lastSuccessfulBackup")
		},
		"invalid method": func(c *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(c.Object, "2026-02-02T00:00:00Z", "status", "lastSuccessfulBackupByMethod", "private-method")
		},
		"invalid method date": func(c *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(c.Object, "private-invalid", "status", "lastSuccessfulBackupByMethod", "plugin")
		},
		"duplicate conditions": func(c *unstructured.Unstructured) {
			entry := map[string]any{"type": "ContinuousArchiving", "status": "True"}
			_ = unstructured.SetNestedSlice(c.Object, []any{entry, entry}, "status", "conditions")
		},
		"invalid archiving": func(c *unstructured.Unstructured) {
			_ = unstructured.SetNestedSlice(c.Object, []any{map[string]any{"type": "ContinuousArchiving", "status": "private-state"}}, "status", "conditions")
		},
		"unreadable": nil,
	} {
		t.Run(test, func(t *testing.T) {
			dyn := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
			dyn.PrependReactor("get", "clusters", func(k8stesting.Action) (bool, runtime.Object, error) {
				if change == nil {
					return true, nil, errors.New("private-error")
				}
				c := backupEvidenceCluster()
				change(c)
				return true, c, nil
			})
			h := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dyn}}
			r := h.readPostgresBackups(t.Context(), postgresBackupOperation, backupEvidenceRequest())
			encoded, err := json.Marshal(r)
			require.NoError(t, err)
			require.NotContains(t, string(encoded), "private-")
			data := r.Data.(postgresBackupEvidence)
			require.Equal(t, postgresBackupEvidence{Status: "unknown", ObservedAt: data.ObservedAt}, data)
			require.Len(t, dyn.Actions(), 1)
		})
	}
}

func TestOpsStoragePostgresBackupsFailureAlone(t *testing.T) {
	c := backupEvidenceCluster()
	c.Object["status"] = map[string]any{"lastFailedBackup": "2026-01-01T00:00:00Z"}
	result, ok := parsePostgresBackups(c, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	require.True(t, ok)
	require.Nil(t, result.LastSuccess)
	require.NotNil(t, result.LastFailure)
	require.Empty(t, result.SuccessByMethod)
	require.Equal(t, "Unknown", result.ContinuousArchiving)
}
