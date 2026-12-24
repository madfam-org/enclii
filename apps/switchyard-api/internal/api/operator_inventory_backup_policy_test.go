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
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
)

func policyPod(role, ip string) core.Pod {
	job := "backup-policy-" + role + "-job"
	return core.Pod{ObjectMeta: metav1.ObjectMeta{Name: "fixture-" + role, Namespace: "data", UID: types.UID("private-" + role), Labels: map[string]string{policyRehearsalKey: role}, OwnerReferences: []metav1.OwnerReference{{Name: job, Kind: "Job", UID: types.UID(job), Controller: ptr.To(true)}}}, Spec: core.PodSpec{NodeName: "node-a"}, Status: core.PodStatus{PodIPs: []core.PodIP{{IP: ip}}, Phase: core.PodRunning, Conditions: []core.PodCondition{{Type: core.PodReady, Status: core.ConditionTrue}}}}
}
func policySlice() discovery.EndpointSlice {
	return discovery.EndpointSlice{ObjectMeta: metav1.ObjectMeta{Name: "fixture", UID: "slice", Namespace: "data", Labels: map[string]string{discovery.LabelServiceName: policyService}, OwnerReferences: []metav1.OwnerReference{{Name: policyService, Kind: "Service", UID: policyService, Controller: ptr.To(true)}}}, AddressType: "IPv4", Ports: []discovery.EndpointPort{{Protocol: ptr.To(core.ProtocolTCP), Port: ptr.To(int32(18080))}}, Endpoints: []discovery.Endpoint{{Conditions: discovery.EndpointConditions{Ready: ptr.To(true)}, TargetRef: &core.ObjectReference{Name: "fixture-echo", Kind: "Pod", Namespace: "data", UID: "private-echo"}, Addresses: []string{"192.0.2.2"}}}}
}

func policyFixture(t *testing.T, mode string) *Handler {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.Contains(r.URL.Path, "/namespaces/data/") {
			t.Error("unexpected operation")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		list := map[string]any{"resourceVersion": "12"}
		items := []any{}
		kind, version := "PartialObjectMetadataList", "meta.k8s.io/v1"
		field := r.URL.Query().Get("fieldSelector")
		switch r.URL.Query().Get("labelSelector") {
		case databaseSelector:
			kind, version = "PodList", "v1"
			db := policyPod("database", "192.0.2.1")
			if mode == "dual" {
				db.Status.PodIPs = append(db.Status.PodIPs, core.PodIP{IP: "2001:db8::1"})
			}
			items = append(items, db)
			if mode == "ambiguous" {
				items = append(items, db)
			}
		case policyRehearsalKey:
			kind, version = "PodList", "v1"
			items = []any{policyPod("echo", "192.0.2.2"), policyPod("allowed", "192.0.2.3"), policyPod("control", "192.0.2.4")}
		case discovery.LabelServiceName + "=" + policyService:
			kind, version = "EndpointSliceList", "discovery.k8s.io/v1"
			items = []any{policySlice()}
		case "":
			if r.Header.Get("Accept") != "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1" {
				t.Error("unexpected contents")
			}
			meta := metav1.ObjectMeta{Namespace: "data", Name: "orphan", UID: "private-value"}
			if field != "" {
				meta.Name = strings.TrimPrefix(field, "metadata.name=")
				meta.UID = types.UID(meta.Name)
				if mode == "live" || mode == "replaced" || mode == "terminating" {
					if mode == "terminating" {
						meta.DeletionTimestamp = ptr.To(metav1.Now())
					}
					items = append(items, metav1.PartialObjectMetadata{ObjectMeta: meta})
				}
			} else if strings.HasSuffix(r.URL.Path, "/endpointslices") {
				switch mode {
				case "forbidden":
					http.Error(w, "private-value", 403)
					return
				case "partial":
					list["continue"] = "more"
				case "owner":
					meta.OwnerReferences = policySlice().OwnerReferences
					items = append(items, metav1.PartialObjectMetadata{ObjectMeta: meta})
				case "live", "slice", "replaced":
					meta = policySlice().ObjectMeta
					if mode == "replaced" {
						meta.UID = "old"
					}
					meta.Labels = policySlice().Labels
					items = append(items, metav1.PartialObjectMetadata{ObjectMeta: meta})
				}
			} else if strings.HasSuffix(r.URL.Path, "/pods") {
				if mode == "live" || mode == "replaced" || mode == "pod" {
					for _, role := range []string{"echo", "control", "allowed"} {
						meta.OwnerReferences = policyPod(role, "").OwnerReferences
						meta.Name = "orphan-" + role
						if mode != "pod" {
							meta = policyPod(role, "").ObjectMeta
						}
						items = append(items, metav1.PartialObjectMetadata{ObjectMeta: meta})
					}
				}
			} else {
				t.Error("unexpected metadata inventory")
			}
		default:
			t.Error("arbitrary selector")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"kind": kind, "apiVersion": version, "metadata": list, "items": items})
	}))
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL, QPS: 100, Burst: 100})
	require.NoError(t, err)
	return &Handler{k8sClient: &k8s.Client{KubeClient: client}}
}

func TestBackupPolicyObservation(t *testing.T) {
	for _, mode := range []string{"empty", "replaced", "dual", "ambiguous", "live", "pod", "slice", "owner", "partial", "forbidden", "terminating"} {
		t.Run(mode, func(t *testing.T) {
			h := policyFixture(t, mode)
			r := h.readPlatformInventory(context.Background(), "backup-policy", "ops.inventory.backup-policy", operatorOperationRequest{DryRun: true})
			b, err := json.Marshal(r)
			require.NoError(t, err)
			for _, s := range []string{"private", "fixture-", "node-a", "192.0.2.", "2001:db8"} {
				require.NotContains(t, string(b), s)
			}
			if mode == "forbidden" || mode == "partial" {
				require.Equal(t, "failed", r.Status)
				require.Nil(t, r.Data)
				return
			}
			require.Equal(t, "succeeded", r.Status)
			v := r.Data.(backupPolicyInventory)
			require.Len(t, v.Present, 8)
			require.Equal(t, mode == "empty" || mode == "dual" || mode == "ambiguous", v.AllAbsent)
			require.Equal(t, mode == "live", v.Colocated)
			require.Equal(t, mode == "live", v.ListenerMatches)
			if mode == "dual" {
				require.Equal(t, []string{"IPv4", "IPv6"}, v.DatabaseFamilies)
			}
			if mode == "ambiguous" {
				require.Empty(t, v.DatabaseFamilies)
			}
		})
	}
}

func TestBackupPolicyPlacement(t *testing.T) {
	db := policyPod("database", "192.0.2.1")
	owners := map[string]types.UID{policyService: policyService, "backup-policy-echo-job": "backup-policy-echo-job"}
	echo := policyPod("echo", "192.0.2.2")
	for _, mode := range []string{"alone", "stale", "wrong-node", "wrong-ip", "extra", "missing-family", "terminating", "not-ready", "stale-pod", "stale-target", "wrong-port"} {
		t.Run(mode, func(t *testing.T) {
			s := policySlice()
			p := echo.DeepCopy()
			slices := []discovery.EndpointSlice{s}
			switch mode {
			case "stale":
				s.OwnerReferences[0].UID = "stale"
			case "wrong-node":
				p.Spec.NodeName = "node-b"
			case "wrong-ip":
				s.Endpoints[0].Addresses[0] = "192.0.2.3"
			case "extra":
				slices = append(slices, s)
			case "missing-family":
				p.Status.PodIPs = append(p.Status.PodIPs, core.PodIP{IP: "2001:db8::2"})
			case "terminating":
				s.Endpoints[0].Conditions.Terminating = ptr.To(true)
			case "not-ready":
				s.Endpoints[0].Conditions.Ready = nil
			case "stale-pod":
				p.OwnerReferences[0].UID = "stale"
			case "stale-target":
				s.Endpoints[0].TargetRef.UID = "stale"
			case "wrong-port":
				s.Ports[0].Port = nil
			}
			all, match := policyPlacement(&db, []core.Pod{*p}, slices, owners)
			require.False(t, all)
			require.Equal(t, mode == "alone", match)
		})
	}
}
func TestInventoryBackupPolicyPlatformRoute(t *testing.T) {
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	h.auth = &auth.JWTManager{}
	h.k8sClient = policyFixture(t, "absent").k8sClient
	id := uuid.New()
	engine := gin.New()
	engine.Use(withUserContext(id, "admin"))
	registerOperatorRoutes(engine.Group("/v1"), h)
	for _, body := range []string{`{"dry_run":true}`, `{"dry_run":true,"scope":{"namespace":"other"}}`, `{"dry_run":true,"args":{"target":"other"}}`} {
		mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(true))
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/ops/inventory/backup-policy", strings.NewReader(body))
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
