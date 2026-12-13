package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
)

func longhornObject(apiVersion, kind, name string, labels map[string]string, body map[string]any) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{}}
	for k, v := range body {
		obj.Object[k] = v
	}
	obj.SetAPIVersion(apiVersion)
	obj.SetKind(kind)
	obj.SetNamespace(longhornSystemNamespace)
	obj.SetName(name)
	if labels != nil {
		obj.SetLabels(labels)
	}
	return obj
}

const gib = int64(1024 * 1024 * 1024)

// backupTargetFixtureObjects is a small store: three backup volumes, one for
// an attached volume in the default group, one for an attached high-churn
// volume and one whose volume is detached; plus a backup volume with no volume
// left in the cluster.
func backupTargetFixtureObjects() []runtime.Object {
	setting := func(name, value string) runtime.Object {
		return longhornObject("longhorn.io/v1beta1", "Setting", name, nil, map[string]any{"value": value})
	}
	volume := func(name, state string, labels map[string]string) runtime.Object {
		return longhornObject("longhorn.io/v1beta2", "Volume", name, labels, map[string]any{"status": map[string]any{"state": state}})
	}
	backupVolume := func(name string, stored int64) runtime.Object {
		return longhornObject("longhorn.io/v1beta2", "BackupVolume", name, nil, map[string]any{"status": map[string]any{
			"dataStored": strconv.FormatInt(stored, 10), "lastBackupAt": "2026-12-05T03:10:00Z", "lastSyncedAt": "2026-12-05T21:00:00Z",
		}})
	}
	backup := func(name, volume string) runtime.Object {
		return longhornObject("longhorn.io/v1beta2", "Backup", name, map[string]string{"backup-volume": volume},
			map[string]any{"status": map[string]any{"state": "Completed"}})
	}
	job := func(name, task, cron string, retain int64, groups ...any) runtime.Object {
		return longhornObject("longhorn.io/v1beta2", "RecurringJob", name, nil, map[string]any{"spec": map[string]any{
			"task": task, "cron": cron, "retain": retain, "concurrency": int64(1), "groups": groups,
		}})
	}
	objects := []runtime.Object{
		setting("backupstore-poll-interval", "300"),
		setting("backup-target", "s3://backups-fixture@auto/"),
		setting("backup-target-credential-secret", "longhorn-backup-secret"),
		setting("backup-concurrent-limit", "1"),
		setting("allow-recurring-job-while-volume-detached", "false"),
		setting("guaranteed-instance-manager-cpu", "3"),
		longhornObject("longhorn.io/v1beta2", "BackupTarget", "default", nil, map[string]any{
			"spec":   map[string]any{"backupTargetURL": "s3://backups-fixture@auto/", "pollInterval": "5m0s"},
			"status": map[string]any{"available": true, "lastSyncedAt": "2026-12-05T21:00:00Z"},
		}),
		volume("pvc-app", "attached", nil),
		volume("pvc-metrics", "attached", map[string]string{"recurring-job-group.longhorn.io/high-churn": "enabled"}),
		volume("pvc-idle", "detached", nil),
		volume("pvc-never-backed-up", "attached", nil),
		backupVolume("pvc-app", 2*gib),
		backupVolume("pvc-metrics", 40*gib),
		backupVolume("pvc-idle", 1*gib),
		backupVolume("pvc-gone", 3*gib),
		job("daily-s3-backup", "backup", "0 3 * * *", 7, "default"),
		job("high-churn-s3-backup", "backup", "30 3 * * *", 7, "high-churn"),
		job("daily-snapshot", "snapshot", "0 2 * * *", 7, "default"),
	}
	for i := 0; i < 7; i++ {
		objects = append(objects, backup("backup-app-"+strconv.Itoa(i), "pvc-app"), backup("backup-metrics-"+strconv.Itoa(i), "pvc-metrics"))
	}
	objects = append(objects, backup("backup-idle-0", "pvc-idle"), backup("backup-gone-0", "pvc-gone"), backup("backup-gone-1", "pvc-gone"))
	return objects
}

type backupTargetFixture struct {
	router *gin.Engine
	dyn    *dynamicfake.FakeDynamicClient
}

func newBackupTargetFixture(t *testing.T) *backupTargetFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		longhornSettingGVR:      "SettingList",
		longhornVolumeGVR:       "VolumeList",
		longhornBackupTargetGVR: "BackupTargetList",
		longhornBackupVolumeGVR: "BackupVolumeList",
		longhornBackupGVR:       "BackupList",
		longhornRecurringJobGVR: "RecurringJobList",
	}, backupTargetFixtureObjects()...)
	h := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dyn}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", h.HandleOpsOperation)
	return &backupTargetFixture{router: router, dyn: dyn}
}

func (f *backupTargetFixture) read(t *testing.T) (map[string]any, map[string]any) {
	t.Helper()
	body, err := json.Marshal(operatorOperationRequest{Operation: "ops.storage.backup-target", DryRun: true})
	require.NoError(t, err)
	httpReq := httptest.NewRequest(http.MethodPost, "/v1/ops/storage/backup-target", bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, httpReq)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	data, _ := resp["data"].(map[string]any)
	return resp, data
}

func TestOpsStorageBackupTargetIsAnAdvertisedReadOnlyOperation(t *testing.T) {
	require.True(t, operationSupported("storage", "backup-target", opsCapabilities))
	require.True(t, isReadOnlyOperatorAction("ops", "storage", "backup-target"))
}

func TestOpsStorageBackupTargetReadsThePollIntervalAndTheBackupSettings(t *testing.T) {
	f := newBackupTargetFixture(t)
	resp, data := f.read(t)
	require.Equal(t, "succeeded", resp["status"], resp)

	poll := data["poll_interval"].(map[string]any)
	assert.Equal(t, true, poll["known"])
	assert.EqualValues(t, 300, poll["seconds"])
	assert.Equal(t, true, poll["polling_enabled"])
	assert.EqualValues(t, 300, poll["default_seconds"])

	names := map[string]string{}
	for _, raw := range data["settings"].([]any) {
		s := raw.(map[string]any)
		names[s["name"].(string)] = s["value"].(string)
	}
	assert.Equal(t, "300", names["backupstore-poll-interval"])
	assert.Equal(t, "longhorn-backup-secret", names["backup-target-credential-secret"], "the NAME of the Secret, never its content")
	assert.NotContains(t, names, "guaranteed-instance-manager-cpu", "only the backup settings are returned")

	target := data["backup_targets"].([]any)[0].(map[string]any)
	assert.Equal(t, "default", target["name"])
	assert.Equal(t, "5m0s", target["poll_interval"])
	assert.Equal(t, true, target["available"])
}

func TestOpsStorageBackupTargetCountsBackupVolumesAgainstClusterVolumes(t *testing.T) {
	f := newBackupTargetFixture(t)
	_, data := f.read(t)
	bv := data["backup_volumes"].(map[string]any)
	assert.EqualValues(t, 4, bv["count"])
	assert.EqualValues(t, 17, bv["backups"])
	assert.EqualValues(t, 46*gib, bv["data_stored_bytes"])
	assert.Equal(t, map[string]any{"attached": 2.0, "detached": 1.0, "absent": 1.0}, bv["by_volume_state"])

	rows := bv["rows"].([]any)
	first := rows[0].(map[string]any)
	assert.Equal(t, "pvc-metrics", first["name"], "largest stored first")
	assert.EqualValues(t, 7, first["backups"])
	assert.EqualValues(t, 40*gib/longhornBackupBlockBytes, first["blocks"])
	assert.Equal(t, "attached", first["volume_state"])
	assert.Equal(t, []any{"high-churn"}, first["recurring_groups"])
	byName := map[string]map[string]any{}
	for _, raw := range rows {
		row := raw.(map[string]any)
		byName[row["name"].(string)] = row
	}
	assert.Equal(t, "absent", byName["pvc-gone"]["volume_state"], "a backup volume whose volume no longer exists is still polled")
	assert.EqualValues(t, 2, byName["pvc-gone"]["backups"])
	assert.Equal(t, "detached", byName["pvc-idle"]["volume_state"])
	assert.Equal(t, []any{"default"}, byName["pvc-app"]["recurring_groups"], "a volume without recurring labels is in the default group")

	volumes := data["volumes"].(map[string]any)
	assert.EqualValues(t, 4, volumes["count"])
	assert.Equal(t, map[string]any{"attached": 3.0, "detached": 1.0}, volumes["by_state"])
	assert.Equal(t, map[string]any{"Completed": 17.0}, data["backups"].(map[string]any)["by_state"])
}

func TestOpsStorageBackupTargetSaysWhichJobPrunesWhat(t *testing.T) {
	f := newBackupTargetFixture(t)
	_, data := f.read(t)
	jobs := map[string]map[string]any{}
	for _, raw := range data["recurring_jobs"].([]any) {
		job := raw.(map[string]any)
		jobs[job["name"].(string)] = job
	}
	daily := jobs["daily-s3-backup"]
	assert.Equal(t, "0 3 * * *", daily["cron"])
	assert.EqualValues(t, 7, daily["retain"])
	assert.EqualValues(t, 2, daily["attached_volumes_selected"], "pvc-app and pvc-never-backed-up; the detached volume is not backed up")
	assert.EqualValues(t, longhornDeleteListings(2*gib/longhornBackupBlockBytes), daily["estimated_listings_per_run"],
		"only a volume that already holds `retain` backups deletes one per run")

	churn := jobs["high-churn-s3-backup"]
	assert.EqualValues(t, 1, churn["attached_volumes_selected"])
	assert.EqualValues(t, longhornDeleteListings(40*gib/longhornBackupBlockBytes), churn["estimated_listings_per_run"])
	assert.Greater(t, churn["estimated_listings_per_run"].(float64), 10*daily["estimated_listings_per_run"].(float64),
		"a deletion lists the volume's whole block tree, so the large volume dominates")

	snapshot := jobs["daily-snapshot"]
	assert.Nil(t, snapshot["estimated_listings_per_run"], "a snapshot job never touches the backup store")
}

func TestOpsStorageBackupTargetEstimatesListingsPerPollFromTheStoreLayout(t *testing.T) {
	f := newBackupTargetFixture(t)
	_, data := f.read(t)
	est := data["estimate"].(map[string]any)
	l1, l2 := est["store_layer1_dirs"].(float64), est["store_layer2_dirs"].(float64)
	assert.EqualValues(t, 4, est["backup_volumes"])
	assert.LessOrEqual(t, l1, 4.0)
	assert.LessOrEqual(t, l1, l2)
	assert.EqualValues(t, 6+l1+l2+3*4, est["listings_per_poll"])
	assert.EqualValues(t, 16, est["head_requests_per_poll"])
	assert.EqualValues(t, 288, est["polls_per_day"])
	assert.EqualValues(t, (6+l1+l2+12)*288, est["listings_per_day_polled"])
	assert.Contains(t, est["basis"], "Estimates, not readings")
}

func TestLonghornStoreLayoutHelpers(t *testing.T) {
	// SHA-512("abc") starts ddaf35a1...: backupstore keeps the first two and
	// the next two hex characters as the volume's directory layers.
	l1, l2 := longhornStoreVolumeLayers("abc")
	assert.Equal(t, "dd", l1)
	assert.Equal(t, "ddaf", l2)

	assert.EqualValues(t, 7, longhornDeleteListings(0))
	assert.EqualValues(t, 7+1+1, longhornDeleteListings(1))
	big := longhornDeleteListings(20000)
	assert.Greater(t, big, int64(7+256+15000))
	assert.Less(t, big, int64(7+256+20000), "blocks share second-level directories")
}

func TestOpsStorageBackupTargetIsPartialWhenAResourceIsForbiddenAndNeverWrites(t *testing.T) {
	f := newBackupTargetFixture(t)
	f.dyn.PrependReactor("list", "backupvolumes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewForbidden(schema.GroupResource{Group: "longhorn.io", Resource: "backupvolumes"}, "", errors.New("not allowed"))
	})
	resp, data := f.read(t)
	assert.Equal(t, "partial", resp["status"], "what could be read is still returned")
	unreadable := data["unreadable"].([]any)
	require.Len(t, unreadable, 1)
	assert.Equal(t, "backupvolumes", unreadable[0].(map[string]any)["resource"])
	assert.EqualValues(t, 300, data["poll_interval"].(map[string]any)["seconds"])

	for _, action := range f.dyn.Actions() {
		assert.Equal(t, "list", action.GetVerb(), "the read only lists")
	}
}

func TestOpsStorageBackupTargetReportsAnUnsetOrDisabledPoll(t *testing.T) {
	f := newBackupTargetFixture(t)
	setting, err := f.dyn.Resource(longhornSettingGVR).Namespace(longhornSystemNamespace).Get(t.Context(), "backupstore-poll-interval", metav1.GetOptions{})
	require.NoError(t, err)
	setting.Object["value"] = "0"
	_, err = f.dyn.Resource(longhornSettingGVR).Namespace(longhornSystemNamespace).Update(t.Context(), setting, metav1.UpdateOptions{})
	require.NoError(t, err)
	_, data := f.read(t)
	poll := data["poll_interval"].(map[string]any)
	assert.EqualValues(t, 0, poll["seconds"])
	assert.Equal(t, false, poll["polling_enabled"])
	assert.EqualValues(t, 0, data["estimate"].(map[string]any)["listings_per_day_polled"])
}

func TestOpsStorageBackupTargetCompletionEvidence(t *testing.T) {
	f := newBackupTargetFixture(t)
	add := func(obj *unstructured.Unstructured) {
		t.Helper()
		require.NoError(t, f.dyn.Tracker().Add(obj))
	}
	backup := func(name, label, volume, state, at string) *unstructured.Unstructured {
		return longhornObject("longhorn.io/v1beta2", "Backup", name,
			map[string]string{longhornBackupVolumeLabel: label}, map[string]any{
				"status": map[string]any{"volumeName": volume, "state": state, "backupCreatedAt": at},
			})
	}
	for _, name := range []string{"dated", "empty", "mixed", "future"} {
		add(longhornObject("longhorn.io/v1beta2", "BackupVolume", name, nil, nil))
	}
	const earlier = "2020-02-01T13:00:00Z"
	add(backup("a", "dated", "", "Completed", "2020-02-01T08:00:00.5-05:00"))
	add(backup("b", "", "dated", "Completed", earlier))
	for _, state := range []string{"Error", "InProgress", "Unknown", "Pending"} {
		add(backup("other-"+state, "dated", "dated", state, "2020-02-02T13:00:00Z"))
	}
	deleting := backup("deleting", "dated", "", "Completed", "2020-02-02T13:00:00Z")
	now := metav1.Now()
	deleting.SetDeletionTimestamp(&now)
	add(deleting)
	add(backup("valid", "mixed", "", "Completed", earlier))
	add(backup("invalid", "mixed", "", "Completed", "bad-date"))
	add(backup("future", "future", "", "Completed", "9999-01-01T00:00:00Z"))

	rows := func() map[string]map[string]any {
		t.Helper()
		resp, data := f.read(t)
		require.Equal(t, "succeeded", resp["status"])
		byName := map[string]map[string]any{}
		for _, raw := range data["backup_volumes"].(map[string]any)["rows"].([]any) {
			row := raw.(map[string]any)
			require.Contains(t, row, "completed_backups")
			require.Contains(t, row, "last_completed_at")
			byName[row["name"].(string)] = row
		}
		return byName
	}
	got := rows()
	assert.EqualValues(t, 7, got["dated"]["backups"], "listing estimate still counts every CR")
	assert.EqualValues(t, 2, got["dated"]["completed_backups"])
	assert.Equal(t, "2020-02-01T13:00:00.5Z", got["dated"]["last_completed_at"])
	for name, count := range map[string]int{"empty": 0, "mixed": 2, "future": 1, "pvc-app": 7} {
		assert.EqualValues(t, count, got[name]["completed_backups"], name)
		assert.Nil(t, got[name]["last_completed_at"], name)
	}
	assert.NotEmpty(t, got["pvc-app"]["last_backup_at"], "volume timestamp is separate")
	require.Len(t, f.dyn.Actions(), 6)
	for _, action := range f.dyn.Actions() {
		assert.Equal(t, "list", action.GetVerb())
		assert.Equal(t, longhornSystemNamespace, action.GetNamespace())
	}

	add(backup("conflict", "dated", "empty", "Completed", earlier))
	got = rows()
	for _, name := range []string{"dated", "empty"} {
		assert.Nil(t, got[name]["completed_backups"])
		assert.Nil(t, got[name]["last_completed_at"])
	}
	assert.EqualValues(t, 7, got["pvc-app"]["completed_backups"])
	add(backup("unbound", "", "", "Completed", earlier))
	assert.Nil(t, rows()["pvc-app"]["completed_backups"])
}

func TestOpsStorageBackupTargetUnreadableBackupsAreUnknown(t *testing.T) {
	f := newBackupTargetFixture(t)
	f.dyn.PrependReactor("list", "backups", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("denied")
	})
	resp, data := f.read(t)
	require.Equal(t, "partial", resp["status"])
	rows := data["backup_volumes"].(map[string]any)["rows"].([]any)
	require.NotEmpty(t, rows)
	for _, raw := range rows {
		row := raw.(map[string]any)
		for _, key := range []string{"completed_backups", "last_completed_at"} {
			require.Contains(t, row, key)
			assert.Nil(t, row[key])
		}
	}
}
