package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	storage "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
)

func TestWriteDrainClaim(t *testing.T) {
	for _, mode := range []string{"good", "xfs", "unsettled", "offline", "wrong-class", "foreign", "deleting", "disabled", "unknown-fs", "missing", "unbound", "partial", "wrong-driver", "read-only", "block"} {
		t.Run(mode, func(t *testing.T) {
			qty := func(s string) core.ResourceList {
				return core.ResourceList{core.ResourceStorage: resource.MustParse(s)}
			}
			pvc := &core.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "postgres-pvc", Namespace: "data", UID: "claim-id"}}
			pvc.Spec.VolumeMode = ptr.To(core.PersistentVolumeFilesystem)
			pvc.Spec.VolumeName = "synthetic"
			pvc.Spec.StorageClassName = ptr.To("longhorn")
			pvc.Spec.Resources.Requests = qty("10Gi")
			pvc.Status.Phase = core.ClaimBound
			pvc.Status.Capacity = qty("10Gi")
			pv := &core.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "synthetic"}}
			pv.Status.Phase = core.VolumeBound
			pv.Spec.StorageClassName = "longhorn"
			pv.Spec.VolumeMode = ptr.To(core.PersistentVolumeFilesystem)
			pv.Spec.ClaimRef = &core.ObjectReference{UID: pvc.UID, Name: pvc.Name, Namespace: pvc.Namespace}
			pv.Spec.CSI = &core.CSIPersistentVolumeSource{Driver: "driver.longhorn.io", VolumeHandle: "private-volume", FSType: "ext4"}
			pv.Spec.Capacity = qty("10Gi")
			sc := &storage.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "longhorn"}, Provisioner: "driver.longhorn.io", AllowVolumeExpansion: ptr.To(true)}
			expected := "unknown"
			switch mode {
			case "good":
				expected = "observed"
			case "xfs":
				pv.Spec.CSI.FSType = "xfs"
				expected = "observed"
			case "disabled":
				sc.AllowVolumeExpansion = nil
				expected = "observed"
			case "unsettled":
				pvc.Spec.Resources.Requests = qty("16Gi")
				expected = "unsettled"
			case "partial":
				pvc.Status.Conditions = []core.PersistentVolumeClaimCondition{{Type: core.PersistentVolumeClaimFileSystemResizePending, Status: core.ConditionTrue}}
				expected = "unsettled"
			case "offline":
				pv.Status.Phase = core.VolumeFailed
			case "wrong-class":
				pv.Spec.StorageClassName = "unknown"
			case "wrong-driver":
				pv.Spec.CSI.Driver = "other"
			case "foreign":
				pv.Spec.ClaimRef.UID = "previous"
			case "deleting":
				pvc.DeletionTimestamp = ptr.To(metav1.Now())
			case "unknown-fs":
				pv.Spec.CSI.FSType = ""
			case "missing":
				pv.Spec.CSI = nil
			case "unbound":
				pvc.Spec.VolumeName = ""
			case "read-only":
				pv.Spec.CSI.ReadOnly = true
			case "block":
				pvc.Spec.VolumeMode = ptr.To(core.PersistentVolumeBlock)
			}
			client := fake.NewSimpleClientset(pvc, pv, sc)
			result := readDatabaseClaim(t.Context(), client)
			require.Equal(t, expected, result.Status)
			for _, a := range client.Actions() {
				require.Equal(t, "get", a.GetVerb())
			}
			if expected == "observed" {
				require.Equal(t, mode != "disabled", result.Expansion)
				require.EqualValues(t, 10<<30, result.Capacity)
			}
			body, err := json.Marshal(result)
			require.NoError(t, err)
			for _, s := range []string{"synthetic", "private-volume", "claim-id"} {
				require.NotContains(t, string(body), s)
			}
		})
	}
}
func activityFixture(now time.Time, n int, change string) []byte {
	rows := []any{}
	for j, k := range []string{"observed_seconds", "row_changes", "database_count", "reset_sum", "started_seconds", "open_transactions", "assigned_transactions", "prepared_transactions", "observable"} {
		vals := [][]any{}
		for i := n - 1; i >= 0; i-- {
			ts := now.Unix() - int64(i*30+5)
			numbers := []int64{ts, 1200 - int64(i*3), 2, 100, now.Unix() - 999, 2, 1, 0, 1}
			if i == 2 {
				switch change {
				case "gap":
					numbers[0] -= 27
				case "clock":
					numbers[0] += 9
				case "rows":
					numbers[1] = 1
				case "db":
					numbers[2]++
				case "reset":
					numbers[3]++
				case "start":
					numbers[4]++
				case "prepared":
					numbers[7] = 2
				case "visibility":
					numbers[8] = 0
				case "missing":
					if j == 1 {
						continue
					}
				}
			}
			vals = append(vals, []any{ts, strconv.FormatInt(numbers[j], 10)})
		}
		rows = append(rows, map[string]any{"metric": map[string]string{"job": "postgres", "instance": "private-host", "__name__": "pg_drain_activity_" + k}, "values": vals})
	}
	body, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": rows}})
	return body
}
func TestWriteDrainActivity(t *testing.T) {
	now := time.Now()
	for _, change := range []string{"gap", "clock", "rows", "db", "reset", "start", "visibility", "missing"} {
		require.Equal(t, "unknown", parseWriteActivity(activityFixture(now, 6, change), now).Status, change)
	}
	require.Equal(t, "unknown", parseWriteActivity(activityFixture(now.Add(-time.Minute), 6, ""), now).Status)
	require.Equal(t, "warming", parseWriteActivity(activityFixture(now, 3, ""), now).Status)
	body := activityFixture(now, 6, "prepared")
	require.Equal(t, "unknown", parseWriteActivity([]byte(strings.Replace(string(body), "private-host", "changed", 1)), now).Status)
	got := parseWriteActivity(body, now)
	require.Equal(t, "observed", got.Status)
	require.EqualValues(t, 15, got.Window.Changes)
	require.EqualValues(t, 2, got.Window.Prepared)
	require.EqualValues(t, 1, got.Window.Assigned)
	require.EqualValues(t, 2, got.Window.Open)
	out, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(out), "private-host")
	require.NotContains(t, string(out), "reset_sum")
}
func TestWriteDrainFixedQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") != writeActivityQuery || r.Method != "GET" || r.URL.Path != "/api/v1/query" {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, string(activityFixture(time.Now(), 6, "")))
	}))
	defer srv.Close()
	h := &Handler{config: &config.Config{LoggingDeliveryPrometheusURL: srv.URL}}
	require.Equal(t, "observed", h.writeDrain(t.Context()).Activity.Status)
}
func TestInventoryWriteDrainPlatformRoute(t *testing.T) {
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	h.auth = &auth.JWTManager{}
	h.config = &config.Config{}
	id := uuid.New()
	engine := gin.New()
	engine.Use(withUserContext(id, "admin"))
	registerOperatorRoutes(engine.Group("/v1"), h)
	for _, body := range []string{`{"dry_run":true}`, `{"dry_run":true,"scope":{"namespace":"other"}}`, `{"dry_run":true,"args":{"target":"other"}}`} {
		mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(true))
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/ops/inventory/write-drain", strings.NewReader(body))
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
