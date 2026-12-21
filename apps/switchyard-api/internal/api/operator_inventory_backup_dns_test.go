package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func dnsMetadataFixture(t *testing.T, mode string) *Handler {
	t.Helper()
	routes := map[string]bool{
		"/apis/batch/v1/namespaces/data/jobs?metadata.name=backup-dns-allowed":                          true,
		"/apis/batch/v1/namespaces/data/jobs?metadata.name=backup-dns-control":                          true,
		"/api/v1/namespaces/data/configmaps?metadata.name=backup-dns-rehearsal":                         true,
		"/apis/networking.k8s.io/v1/namespaces/data/networkpolicies?metadata.name=backup-dns-rehearsal": true,
		"/api/v1/namespaces/data/pods?":                                                                 true,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		selector := r.URL.Query().Get("fieldSelector")
		if !routes[r.URL.Path+"?"+selector] || r.Method != "GET" || r.Header.Get("Accept") != "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1" {
			t.Error("unexpected request")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		metadata := map[string]string{"resourceVersion": "12"}
		items := []any{}
		if mode == "empty-null" {
			items = nil
		}
		if mode == "occupied" || (mode == "orphan" && selector == "") {
			name := strings.TrimPrefix(selector, "metadata.name=")
			if name == "" {
				name = "backup-dns-control-fixture"
			}
			items = append(items, map[string]any{"metadata": map[string]any{"uid": "synthetic", "namespace": "data", "name": name, "annotations": map[string]string{"example": "private-value"}}})
		}
		if strings.HasSuffix(r.URL.Path, "/configmaps") {
			switch mode {
			case "unavailable":
				http.Error(w, "private-value", 403)
				return
			case "notfound":
				http.Error(w, "private-value", 404)
				return
			case "partial":
				metadata["continue"] = "more"
			case "missing":
				_ = json.NewEncoder(w).Encode(map[string]any{"kind": "PartialObjectMetadataList", "apiVersion": "meta.k8s.io/v1", "metadata": metadata})
				return
			case "malformed":
				_, _ = w.Write([]byte("{}"))
				return
			case "other":
				items = append(items, map[string]any{"metadata": map[string]string{"name": "other", "namespace": "data", "uid": "synthetic"}})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"kind": "PartialObjectMetadataList", "apiVersion": "meta.k8s.io/v1", "metadata": metadata, "items": items})
	}))
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	return &Handler{k8sClient: &k8s.Client{KubeClient: client}}
}

func TestInventoryBackupDNS(t *testing.T) {
	for _, mode := range []string{"absent", "empty-null", "missing", "occupied", "orphan", "unavailable", "notfound", "partial", "malformed", "other"} {
		t.Run(mode, func(t *testing.T) {
			h := dnsMetadataFixture(t, mode)
			res := h.readPlatformInventory(context.Background(), "backup-dns", "ops.inventory.backup-dns", operatorOperationRequest{DryRun: true})
			encoded, err := json.Marshal(res)
			require.NoError(t, err)
			require.NotContains(t, string(encoded), "private-value")
			require.NotContains(t, string(encoded), "synthetic")
			absent := mode == "absent" || mode == "empty-null"
			if !absent && mode != "occupied" && mode != "orphan" {
				require.Equal(t, "failed", res.Status)
				require.Nil(t, res.Data)
				return
			}
			require.Equal(t, "succeeded", res.Status)
			state := res.Data.(backupDNSInventory)
			require.Equal(t, absent, state.AllAbsent)
			require.Len(t, state.Present, 4)
			for _, flag := range state.Present {
				require.Equal(t, mode == "occupied", flag)
			}
			require.Equal(t, !absent, state.Pods == 1)
		})
	}
}

func TestInventoryBackupDNSPlatformRoute(t *testing.T) {
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	h.auth = &auth.JWTManager{}
	h.k8sClient = dnsMetadataFixture(t, "absent").k8sClient
	id := uuid.New()
	engine := gin.New()
	engine.Use(withUserContext(id, "admin"))
	registerOperatorRoutes(engine.Group("/v1"), h)
	for _, body := range []string{`{"dry_run":true}`, `{"dry_run":true,"scope":{"namespace":"other"}}`, `{"dry_run":true,"args":{"target":"other"}}`} {
		mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(true))
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/ops/inventory/backup-dns", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, req)
		var got operatorOperationResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		if body == `{"dry_run":true}` {
			require.Equal(t, "succeeded", got.Status)
			require.True(t, got.DryRun)
		} else {
			require.Equal(t, "failed", got.Status)
			require.Nil(t, got.Data)
		}
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
