package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"

	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
)

const (
	hetznerFixtureReadToken  = "fixture-read-token"  // pragma: allowlist secret -- test fixture, not a credential
	hetznerFixtureWriteToken = "fixture-write-token" // pragma: allowlist secret -- test fixture, not a credential
	hetznerFixtureServer     = "box-a.example.test"
)

// hetznerVault is a Vault stand-in holding the two intake targets' keys.
type hetznerVault struct {
	mu   sync.Mutex
	data map[string]map[string]any
}

func (v *hetznerVault) IsEnabled() bool { return true }
func (v *hetznerVault) MergeSecretData(_ context.Context, path string, updates map[string]interface{}) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.data[path] == nil {
		v.data[path] = map[string]any{}
	}
	for k, val := range updates {
		v.data[path][k] = val
	}
	return len(updates), nil
}

func (v *hetznerVault) get(path, key string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	value, _ := v.data[path][key].(string)
	return value
}
func (v *hetznerVault) GetSecretData(_ context.Context, path string) (map[string]interface{}, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := map[string]any{}
	for k, val := range v.data[path] {
		out[k] = val
	}
	return out, nil
}

// hetznerFake is the Hetzner API for one box with id 42.
type hetznerFake struct {
	mu          sync.Mutex
	protection  bool
	manualSnaps int
	posts       []string
	postBodies  []map[string]any
	authSeen    []string
	snapLimit   int
	// plan is the box's snapshot_plan as JSON ("null" for none).
	plan      string
	autoSnaps int
	// subs are the box's subaccounts; a created one gets id 1 + len(subs).
	subs []map[string]any
	// actionRunning keeps create_subaccount's action running.
	actionRunning bool
	// onCreate sees the password a subaccount is created with.
	onCreate func(password string)
}

func (f *hetznerFake) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.authSeen = append(f.authSeen, r.Header.Get("Authorization"))
		box := func() string {
			return `{"id":42,"name":"backups","status":"active",
				"storage_box_type":{"name":"bx11","size":1000,"snapshot_limit":` + hetznerItoa(f.snapLimit) + `,"automatic_snapshot_limit":10,"subaccounts_limit":100},
				"location":{"name":"loc-a","city":"City A"},"protection":{"delete":` + boolStr(f.protection) + `},
				"access_settings":{"ssh_enabled":false,"samba_enabled":false,"webdav_enabled":false,"reachable_externally":true},
				"server":"` + hetznerFixtureServer + `","username":"u000","stats":{"size":250,"size_data":200,"size_snapshots":50},
				"snapshot_plan":` + f.plan + `,
				"created":"2026-05-04T00:00:00+00:00"}`
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/storage_boxes":
			_, _ = io.WriteString(w, `{"storage_boxes":[`+box()+`],"meta":{"pagination":{"next_page":null}}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/storage_boxes/42":
			_, _ = io.WriteString(w, `{"storage_box":`+box()+`}`)
		case r.Method == http.MethodGet && r.URL.Path == "/storage_boxes/7":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"Storage Box not found"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/storage_boxes/42/snapshots":
			var items []string
			for i := 0; i < f.autoSnaps; i++ {
				items = append(items, `{"id":`+hetznerItoa(900+i)+`,"name":"auto","is_automatic":true,"created":"2026-12-1`+hetznerItoa(6-i%7)+`T03:00:00+00:00","stats":{"size":10}}`)
			}
			for i := 0; i < f.manualSnaps; i++ {
				items = append(items, `{"id":`+hetznerItoa(100+i)+`,"name":"manual","is_automatic":false,"created":"2026-12-01T00:00:00+00:00","stats":{"size":5}}`)
			}
			_, _ = io.WriteString(w, `{"snapshots":[`+strings.Join(items, ",")+`]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/storage_boxes/42/subaccounts":
			raw, _ := json.Marshal(map[string]any{"subaccounts": f.subs})
			_, _ = w.Write(raw)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/storage_boxes/42/subaccounts/"):
			for _, sub := range f.subs {
				if "/storage_boxes/42/subaccounts/"+hetznerItoa(int(sub["id"].(float64))) == r.URL.Path {
					raw, _ := json.Marshal(map[string]any{"subaccount": sub})
					_, _ = w.Write(raw)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"no such subaccount"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/storage_boxes/actions/7":
			status := "success"
			if f.actionRunning {
				status = "running"
			}
			_, _ = io.WriteString(w, `{"action":{"id":7,"command":"create_subaccount","status":"`+status+`"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/storage_boxes/42/folders":
			_, _ = io.WriteString(w, `{"folders":["pgbackrest","longhorn","cluster-state"]}`)
		case r.Method == http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.posts = append(f.posts, r.URL.Path)
			f.postBodies = append(f.postBodies, body)
			w.WriteHeader(http.StatusCreated)
			if r.URL.Path == "/storage_boxes/42/subaccounts" {
				id := float64(1 + len(f.subs))
				name := "u000-sub" + hetznerItoa(int(id))
				f.subs = append(f.subs, map[string]any{
					"id": id, "username": name, "name": body["name"], "server": name + ".box-a.example.test",
					"home_directory": body["home_directory"], "labels": body["labels"], "access_settings": body["access_settings"],
				})
				if password, _ := body["password"].(string); f.onCreate != nil {
					f.onCreate(password)
				}
				_, _ = io.WriteString(w, `{"subaccount":{"id":`+hetznerItoa(int(id))+`,"storage_box":42},"action":{"id":7,"command":"create_subaccount","status":"running"}}`)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/enable_snapshot_plan") {
				raw, _ := json.Marshal(body)
				f.plan = string(raw)
				_, _ = io.WriteString(w, `{"action":{"id":3,"command":"enable_snapshot_plan","status":"running"}}`)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/snapshots") {
				f.manualSnaps++
				_, _ = io.WriteString(w, `{"snapshot":{"id":555},"action":{"id":1,"command":"create_snapshot","status":"running"}}`)
				return
			}
			f.protection, _ = body["delete"].(bool)
			_, _ = io.WriteString(w, `{"action":{"id":2,"command":"change_protection","status":"success"}}`)
		default:
			t.Errorf("unexpected Hetzner call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	})
}

func hetznerItoa(n int) string { b, _ := json.Marshal(n); return string(b) }
func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

type hetznerFixture struct {
	router  *gin.Engine
	fake    *hetznerFake
	vault   *hetznerVault
	handler *Handler
}

func newHetznerRouter(h *Handler) *gin.Engine {
	router := gin.New()
	router.POST("/v1/providers/:provider/:action", h.HandleProviderOperation)
	return router
}

func pgbackrestConfigMap(conf string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: pgbackrestConfigMapName, Namespace: pgbackrestConfigNamespace},
		Data:       map[string]string{pgbackrestConfigKey: conf},
	}
}

func newHetznerFixture(t *testing.T, readToken, writeToken, pgbackrestConf string) *hetznerFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	fake := &hetznerFake{manualSnaps: 1, snapLimit: 10, autoSnaps: 1,
		plan: `{"max_snapshots":10,"minute":0,"hour":3,"day_of_week":null,"day_of_month":null}`,
		subs: []map[string]any{{"id": 1.0, "username": "u000-sub1", "home_directory": "pgbackrest", "access_settings": map[string]any{"readonly": false}}}}
	srv := httptest.NewServer(fake.handler(t))
	t.Cleanup(srv.Close)
	vault := &hetznerVault{data: map[string]map[string]any{"secret/enclii": {}}}
	if readToken != "" {
		vault.data["secret/enclii"]["hetzner_storage_read_token"] = readToken
	}
	if writeToken != "" {
		vault.data["secret/enclii"]["hetzner_storage_write_token"] = writeToken
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		longhornBackupTargetGVR: "BackupTargetList",
	}, longhornObject("longhorn.io/v1beta2", "BackupTarget", "default", nil, map[string]any{
		"spec": map[string]any{"backupTargetURL": "s3://enclii-backups@auto/"},
	}))
	previous := hetznerAPIBaseURL
	hetznerAPIBaseURL = srv.URL
	t.Cleanup(func() { hetznerAPIBaseURL = previous })
	h := &Handler{
		vaultClient: vault,
		k8sClient: &k8sclient.Client{
			KubeClient:    kubefake.NewSimpleClientset(pgbackrestConfigMap(pgbackrestConf)),
			DynamicClient: dyn,
		},
	}
	return &hetznerFixture{router: newHetznerRouter(h), fake: fake, vault: vault, handler: h}
}

func (f *hetznerFixture) call(t *testing.T, action string, req operatorOperationRequest) (int, map[string]any, string) {
	t.Helper()
	body, err := json.Marshal(req)
	require.NoError(t, err)
	httpReq := httptest.NewRequest(http.MethodPost, "/v1/providers/hetzner/"+action, bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, httpReq)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
	require.NotContains(t, rec.Body.String(), hetznerFixtureReadToken)
	require.NotContains(t, rec.Body.String(), hetznerFixtureWriteToken)
	return rec.Code, resp, rec.Body.String()
}

const pgbackrestR2Only = "[global]\nrepo1-type=s3\nrepo1-path=/pgbackrest/main\n"

func TestHetznerStorageReadIsUnconfiguredUntilTheReadTokenIsEntered(t *testing.T) {
	f := newHetznerFixture(t, "", "", pgbackrestR2Only)
	code, resp, _ := f.call(t, "storage", operatorOperationRequest{DryRun: true})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "adapter_unconfigured", resp["status"])
	next, _ := json.Marshal(resp["next"])
	require.Contains(t, string(next), "enclii secrets intake enclii/hetzner-storage-read")
	require.Contains(t, string(next), "no API that mints one")
	require.Empty(t, f.fake.authSeen, "no Hetzner call without a token")
}

func TestHetznerStorageListsTheBoxesOfTheTokensProject(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, "", pgbackrestR2Only)
	code, resp, _ := f.call(t, "storage", operatorOperationRequest{DryRun: true})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "succeeded", resp["status"])
	data := resp["data"].(map[string]any)
	require.EqualValues(t, 1, data["count"])
	box := data["storage_boxes"].([]any)[0].(map[string]any)
	require.EqualValues(t, 42, box["id"])
	require.EqualValues(t, 25, box["usage"].(map[string]any)["used_percent"])
	require.Equal(t, []string{"Bearer " + hetznerFixtureReadToken}, f.fake.authSeen)
}

func TestHetznerStorageReadsOneBoxSectionBySection(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, "", pgbackrestR2Only)
	code, resp, _ := f.call(t, "storage", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42"}})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "succeeded", resp["status"], resp)
	data := resp["data"].(map[string]any)

	snaps := data["snapshots"].(map[string]any)
	require.EqualValues(t, 1, snaps["manual_count"])
	require.EqualValues(t, 1, snaps["automatic_count"])
	require.Equal(t, "2026-12-16T03:00:00Z", snaps["latest_at"])
	require.EqualValues(t, 1, data["subaccounts"].(map[string]any)["count"])
	require.Equal(t, []any{"cluster-state", "longhorn", "pgbackrest"}, data["folders"].(map[string]any)["root"])
	require.Equal(t, false, data["ssh_keys"].(map[string]any)["readable"])

	streams := map[string]map[string]any{}
	for _, raw := range data["streams"].([]any) {
		row := raw.(map[string]any)
		streams[row["name"].(string)] = row
	}
	require.Len(t, streams, 5)
	status := func(name string) string {
		return streams[name]["freshness"].(map[string]any)["status"].(string)
	}
	require.Equal(t, "no_writer", status("pgbackrest"), "repo1 is S3, not this box")
	require.Equal(t, "no_writer", status("longhorn"), "the backup target is S3, not this box")
	require.Equal(t, "no_writer", status("cluster-state"))
	require.Equal(t, "no_writer", status("secrets-backup"))
	require.Equal(t, "no_writer", status(archiveStream))
	require.Equal(t, true, streams["longhorn"]["present_on_box"])
	require.Equal(t, false, streams["secrets-backup"]["present_on_box"])

	warnings, _ := json.Marshal(resp["warnings"])
	require.Contains(t, string(warnings), "/pgbackrest is on the box but nothing Enclii runs writes it")
	require.Contains(t, string(warnings), "/cluster-state is on the box")
	require.NotContains(t, string(warnings), "/secrets-backup is on the box")

	for _, op := range data["operations"].([]any) {
		require.Equal(t, false, op.(map[string]any)["available"], "no write token, no operations")
	}
	require.Empty(t, f.fake.posts)
}

func TestHetznerStorageSeesAPgBackRestRepositoryOnTheBox(t *testing.T) {
	conf := pgbackrestR2Only + "repo2-type=sftp\nrepo2-sftp-host=" + strings.ToUpper(hetznerFixtureServer) + "\nrepo2-path=/pgbackrest\n"
	f := newHetznerFixture(t, hetznerFixtureReadToken, "", conf)
	_, resp, _ := f.call(t, "storage", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42"}})
	for _, raw := range resp["data"].(map[string]any)["streams"].([]any) {
		row := raw.(map[string]any)
		if row["name"] == "pgbackrest" {
			require.Equal(t, true, row["writer"].(map[string]any)["writes_to_box"])
			require.Equal(t, "unmeasured", row["freshness"].(map[string]any)["status"])
		}
	}
}

func TestHetznerStorageRejectsABadOrUnknownBox(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, "", pgbackrestR2Only)
	_, resp, _ := f.call(t, "storage", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "box-a"}})
	require.Equal(t, "invalid_request", resp["status"])
	_, resp, _ = f.call(t, "storage", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "7"}})
	require.Equal(t, "invalid_request", resp["status"])
}

func TestHetznerSnapshotApplyExecutesOnlyTheReviewedPlan(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, hetznerFixtureWriteToken, pgbackrestR2Only)
	args := map[string]string{"target": "42", "description": "before the restore drill"}

	code, plan, _ := f.call(t, "storage-snapshot-apply", operatorOperationRequest{DryRun: true, Args: args})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "ready_to_apply", plan["status"], plan)
	fingerprint := plan["data"].(map[string]any)["plan_fingerprint"].(string)
	require.Len(t, fingerprint, 12)

	// Without the plan, and with a stale one, nothing is applied.
	code, resp, _ := f.call(t, "storage-snapshot-apply", operatorOperationRequest{Reason: "drill", Args: args})
	require.Equal(t, http.StatusBadRequest, code)
	require.Equal(t, "plan_required", resp["status"])
	stale := map[string]string{"target": "42", "description": "before the restore drill", "expect_plan": "000000000000"}
	code, resp, _ = f.call(t, "storage-snapshot-apply", operatorOperationRequest{Reason: "drill", Args: stale})
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, "plan_changed", resp["status"])
	require.Empty(t, f.fake.posts)

	withPlan := map[string]string{"target": "42", "description": "before the restore drill", "expect_plan": fingerprint}
	code, resp, _ = f.call(t, "storage-snapshot-apply", operatorOperationRequest{Reason: "drill", Args: withPlan})
	require.Equal(t, http.StatusOK, code, resp)
	require.Equal(t, "succeeded", resp["status"])
	require.Equal(t, []string{"/storage_boxes/42/snapshots"}, f.fake.posts)
	require.Equal(t, "before the restore drill", f.fake.postBodies[0]["description"])
	require.Equal(t, "Bearer "+hetznerFixtureWriteToken, f.fake.authSeen[len(f.fake.authSeen)-1])

	// The same plan again is stale: the snapshot it created changed the box.
	code, resp, _ = f.call(t, "storage-snapshot-apply", operatorOperationRequest{Reason: "drill", Args: withPlan})
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, "plan_changed", resp["status"])
	require.Len(t, f.fake.posts, 1)
}

func TestHetznerSnapshotApplyRefusesWithoutTheWriteTokenAndAtTheLimit(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, "", pgbackrestR2Only)
	args := map[string]string{"target": "42"}
	_, plan, _ := f.call(t, "storage-snapshot-apply", operatorOperationRequest{DryRun: true, Args: args})
	require.Equal(t, false, plan["data"].(map[string]any)["write_configured"])
	args["expect_plan"] = plan["data"].(map[string]any)["plan_fingerprint"].(string)
	code, resp, _ := f.call(t, "storage-snapshot-apply", operatorOperationRequest{Reason: "r", Args: args})
	require.Equal(t, http.StatusServiceUnavailable, code)
	require.Equal(t, "adapter_unconfigured", resp["status"])

	f.fake.snapLimit = 1
	_, resp, _ = f.call(t, "storage-snapshot-apply", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42"}})
	require.Equal(t, "snapshot_limit_reached", resp["status"])
	require.Empty(t, f.fake.posts)
}

func TestHetznerProtectionApplyIsANoopWhenAlreadySetAndChangesOtherwise(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, hetznerFixtureWriteToken, pgbackrestR2Only)
	_, resp, _ := f.call(t, "storage-protection-apply", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42", "delete_protection": "off"}})
	require.Equal(t, "noop", resp["status"])

	_, resp, _ = f.call(t, "storage-protection-apply", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42"}})
	require.Equal(t, "invalid_request", resp["status"])

	_, plan, _ := f.call(t, "storage-protection-apply", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42", "delete_protection": "on"}})
	require.Equal(t, "ready_to_apply", plan["status"])
	require.Equal(t, "enable", plan["data"].(map[string]any)["mutation"])
	fingerprint := plan["data"].(map[string]any)["plan_fingerprint"].(string)
	code, resp, _ := f.call(t, "storage-protection-apply", operatorOperationRequest{Reason: "protect production backups", Args: map[string]string{"target": "42", "delete_protection": "on", "expect_plan": fingerprint}})
	require.Equal(t, http.StatusOK, code, resp)
	require.Equal(t, "succeeded", resp["status"])
	require.Equal(t, []string{"/storage_boxes/42/actions/change_protection"}, f.fake.posts)
	require.Equal(t, map[string]any{"delete": true}, f.fake.postBodies[0])
}

func TestPgBackRestSFTPHostsReadsOnlySFTPRepositories(t *testing.T) {
	conf := "# repo9-type=sftp\n[global]\nrepo1-type=s3\nrepo1-sftp-host=ignored\nrepo2-type=sftp\nrepo2-sftp-host= box.example.test \nrepox-type=sftp\n"
	require.Equal(t, map[string]string{"2": "box.example.test"}, pgbackrestSFTPHosts(conf))
}

func TestHetznerIsAPartialProviderWithItsApplies(t *testing.T) {
	for _, capability := range providerCapabilities {
		if capability.Name != "hetzner" {
			continue
		}
		require.Equal(t, "partial", capability.Status)
		require.True(t, operationSupported("hetzner", "storage", providerCapabilities))
		require.True(t, operationSupported("hetzner", "storage-snapshot-apply", providerCapabilities))
		require.True(t, operationSupported("hetzner", "storage-protection-apply", providerCapabilities))
		require.True(t, operationSupported("hetzner", "storage-snapshot-plan-apply", providerCapabilities))
		require.False(t, isReadOnlyOperatorAction("providers", "hetzner", "storage-snapshot-plan-apply"))
		require.True(t, isReadOnlyOperatorAction("providers", "hetzner", "storage"))
		require.False(t, isReadOnlyOperatorAction("providers", "hetzner", "storage-snapshot-apply"))
		return
	}
	t.Fatal("hetzner capability missing")
}
