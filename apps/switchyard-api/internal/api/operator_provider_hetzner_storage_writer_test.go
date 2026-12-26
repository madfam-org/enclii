package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"

	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/storagebox"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/storagebox/storageboxtest"
)

// writerFixture is the Hetzner fixture plus a fake subaccount SSH service
// that accepts whatever password Hetzner was asked to create.
type writerFixture struct {
	*hetznerFixture
	box  *storageboxtest.Box
	kube *kubefake.Clientset
}

func externalSecretObject(name string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("external-secrets.io/v1beta1")
	obj.SetKind("ExternalSecret")
	obj.SetNamespace(storageBoxWriterNamespace)
	obj.SetName(name)
	return obj
}

func newWriterFixture(t *testing.T, writeToken string) *writerFixture {
	t.Helper()
	f := newHetznerFixture(t, hetznerFixtureReadToken, writeToken, pgbackrestR2Only)
	box := storageboxtest.New(t, "nobody-yet", "")
	f.fake.onCreate = func(password string) {
		box.SetUser("u000-sub2")
		box.SetPassword(password)
	}
	kube := kubefake.NewSimpleClientset(pgbackrestConfigMap(pgbackrestR2Only))
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		longhornBackupTargetGVR: "BackupTargetList",
		externalSecretGVR:       "ExternalSecretList",
	}, externalSecretObject("storage-box-cluster-state"), externalSecretObject("pgbackrest-repo2"), externalSecretObject("pgbackrest-repo2-ssh"))
	// Swap the fixture's Kubernetes clients for ones that know ExternalSecrets.
	f.handler = &Handler{vaultClient: f.vault, k8sClient: &k8sclient.Client{KubeClient: kube, DynamicClient: dyn}}
	f.router = newHetznerRouter(f.handler)

	previousEnroller, previousWait := storageBoxEnroller, storageBoxActionWait
	storageBoxEnroller = &storagebox.Enroller{Dial: box.Dial, Timeout: 5 * time.Second}
	storageBoxActionWait = 1500 * time.Millisecond
	t.Cleanup(func() { storageBoxEnroller, storageBoxActionWait = previousEnroller, previousWait })
	return &writerFixture{hetznerFixture: f, box: box, kube: kube}
}

func (f *writerFixture) vaultProp(name string) string {
	return f.vault.get(storageBoxWriterVaultPath, name)
}

func (f *writerFixture) requireNoSecretIn(t *testing.T, body string) {
	t.Helper()
	for _, writer := range storageBoxWriters {
		for _, key := range []string{"password", "private_key", "cipher_pass"} {
			if value := f.vaultProp(writer.prop(key)); value != "" {
				require.NotContains(t, body, value, "a response must never carry %s", writer.prop(key))
			}
		}
	}
	require.NotContains(t, body, "PRIVATE KEY")
}

func writerArgs(stream string, extra map[string]string) map[string]string {
	args := map[string]string{"target": "42", "stream": stream}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func TestStorageWriterEnrollsTheClusterStateWriter(t *testing.T) {
	f := newWriterFixture(t, hetznerFixtureWriteToken)

	code, plan, body := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("cluster-state", nil)})
	require.Equal(t, http.StatusOK, code, body)
	require.Equal(t, "ready_to_apply", plan["status"], plan)
	data := plan["data"].(map[string]any)
	require.Equal(t, "create", data["mutation"])
	subPlan := data["subaccount_plan"].(map[string]any)
	require.Equal(t, "cluster-state", subPlan["home_directory"])
	require.Equal(t, map[string]any{"reachable_externally": false, "samba_enabled": false, "ssh_enabled": true, "webdav_enabled": false, "readonly": false}, subPlan["access_settings"])
	require.Empty(t, f.fake.posts, "a dry run creates nothing")
	require.Empty(t, f.vaultProp("storage_box_cluster_state_password"), "a dry run generates nothing")

	args := writerArgs("cluster-state", map[string]string{"expect_plan": data["plan_fingerprint"].(string)})
	code, resp, body := f.call(t, storageWriterAction, operatorOperationRequest{Reason: "IR-10 cluster-state stream", Args: args})
	require.Equal(t, http.StatusOK, code, body)
	require.Equal(t, "succeeded", resp["status"], resp)
	f.requireNoSecretIn(t, body)

	// Hetzner got exactly the planned subaccount, with the password Vault holds.
	require.Equal(t, []string{"/storage_boxes/42/subaccounts"}, f.fake.posts)
	created := f.fake.postBodies[0]
	require.Equal(t, "cluster-state", created["home_directory"])
	require.Equal(t, "enclii-cluster-state", created["name"])
	require.Equal(t, map[string]any{"managed-by": "enclii", "enclii.dev/stream": "cluster-state"}, created["labels"])
	password := f.vaultProp("storage_box_cluster_state_password")
	require.Equal(t, password, created["password"])
	require.True(t, storagebox.MeetsPasswordPolicy(password))
	require.Contains(t, f.fake.authSeen, "Bearer "+hetznerFixtureWriteToken, "the subaccount is created with the read-and-write token")

	// The key went in over SSH and Vault records a ready writer.
	require.Equal(t, []string{"install-ssh-key"}, f.box.Commands())
	require.Equal(t, 1, f.box.Installed())
	require.Equal(t, "ready", f.vaultProp("storage_box_cluster_state_state"))
	require.Equal(t, "u000-sub2", f.vaultProp("storage_box_cluster_state_username"))
	require.Equal(t, "u000-sub2.box-a.example.test", f.vaultProp("storage_box_cluster_state_host"))
	require.Equal(t, "2", f.vaultProp("storage_box_cluster_state_subaccount_id"))
	require.Contains(t, f.vaultProp("storage_box_cluster_state_known_hosts"), "[u000-sub2.box-a.example.test]:23 ssh-ed25519 ")
	require.Contains(t, f.vaultProp("storage_box_cluster_state_private_key"), "OPENSSH PRIVATE KEY")
	require.Empty(t, f.vaultProp("storage_box_cluster_state_cipher_pass"), "cluster-state needs no passphrase")
	require.Len(t, resp["data"].(map[string]any)["host_key_fingerprints"], 2)

	// Its ExternalSecret was asked to sync now.
	es, err := f.handler.k8sClient.DynamicClient.Resource(externalSecretGVR).Namespace("data").Get(context.Background(), "storage-box-cluster-state", metav1.GetOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, es.GetAnnotations()["force-sync"])
	require.Equal(t, "IR-10 cluster-state stream", es.GetAnnotations()["enclii.dev/last-ops-reason"])

	// Enrolled: a second dry run is a noop.
	_, again, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("cluster-state", nil)})
	require.Equal(t, "noop", again["status"], again)
}

func TestStorageWriterResumesWhenHetznerIsStillCreatingTheSubaccount(t *testing.T) {
	f := newWriterFixture(t, hetznerFixtureWriteToken)
	f.fake.actionRunning = true

	_, plan, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("pgbackrest", nil)})
	require.Equal(t, "create", plan["data"].(map[string]any)["mutation"])
	warnings, _ := json.Marshal(plan["warnings"])
	require.Contains(t, string(warnings), "subaccount u000-sub1, which Enclii did not create, also has /pgbackrest as its home")

	args := writerArgs("pgbackrest", map[string]string{"expect_plan": plan["data"].(map[string]any)["plan_fingerprint"].(string)})
	code, resp, body := f.call(t, storageWriterAction, operatorOperationRequest{Reason: "repo2", Args: args})
	require.Equal(t, http.StatusAccepted, code, body)
	require.Equal(t, "in_progress", resp["status"])
	f.requireNoSecretIn(t, body)
	require.Equal(t, "pending", f.vaultProp("storage_box_pgbackrest_state"))
	require.Equal(t, "2", f.vaultProp("storage_box_pgbackrest_subaccount_id"))
	cipher := f.vaultProp("storage_box_pgbackrest_cipher_pass")
	require.Len(t, cipher, 64, "repo2 gets its own passphrase")
	require.Zero(t, f.box.Installed())

	// Hetzner finishes; the dry run now plans a resume with what Vault holds.
	f.fake.actionRunning = false
	_, plan, _ = f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("pgbackrest", nil)})
	require.Equal(t, "resume", plan["data"].(map[string]any)["mutation"], plan)
	args["expect_plan"] = plan["data"].(map[string]any)["plan_fingerprint"].(string)
	code, resp, body = f.call(t, storageWriterAction, operatorOperationRequest{Reason: "repo2", Args: args})
	require.Equal(t, http.StatusOK, code, body)
	require.Equal(t, "succeeded", resp["status"], resp)
	require.Len(t, f.fake.posts, 1, "resume creates nothing")
	require.Equal(t, "ready", f.vaultProp("storage_box_pgbackrest_state"))
	require.Equal(t, cipher, f.vaultProp("storage_box_pgbackrest_cipher_pass"))
	next, _ := json.Marshal(resp["next"])
	require.Contains(t, string(next), "repo2 is not active yet")
}

func TestStorageWriterKeepsAnExistingRepositoryPassphrase(t *testing.T) {
	f := newWriterFixture(t, hetznerFixtureWriteToken)
	f.vault.data[storageBoxWriterVaultPath]["storage_box_pgbackrest_cipher_pass"] = "existing-pass-fixture" // pragma: allowlist secret -- test fixture, not a credential
	_, plan, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("pgbackrest", nil)})
	warnings, _ := json.Marshal(plan["warnings"])
	require.Contains(t, string(warnings), "existing repository passphrase in Vault is kept")
	args := writerArgs("pgbackrest", map[string]string{"expect_plan": plan["data"].(map[string]any)["plan_fingerprint"].(string)})
	code, resp, body := f.call(t, storageWriterAction, operatorOperationRequest{Reason: "r", Args: args})
	require.Equal(t, http.StatusOK, code, body)
	require.Equal(t, "succeeded", resp["status"])
	require.Equal(t, "existing-pass-fixture", f.vaultProp("storage_box_pgbackrest_cipher_pass"))
}

func TestStorageWriterRefusals(t *testing.T) {
	f := newWriterFixture(t, hetznerFixtureWriteToken)

	_, resp, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("longhorn", nil)})
	require.Equal(t, "invalid_request", resp["status"])
	warnings, _ := json.Marshal(resp["warnings"])
	require.Contains(t, string(warnings), "cluster-state, labspace-archives, pgbackrest")

	// A subaccount labelled for the stream whose password Vault never held.
	f.fake.subs = append(f.fake.subs, map[string]any{"id": 9.0, "username": "u000-sub9", "home_directory": "cluster-state",
		"labels": map[string]any{"managed-by": "enclii", "enclii.dev/stream": "cluster-state"}})
	code, resp, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("cluster-state", nil)})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "subaccount_without_credential", resp["status"])
	code, resp, _ = f.call(t, storageWriterAction, operatorOperationRequest{Reason: "r", Args: writerArgs("cluster-state", map[string]string{"expect_plan": "x"})})
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, "subaccount_without_credential", resp["status"])
	require.Empty(t, f.fake.posts)
	require.Zero(t, f.box.Installed())
}

func TestStorageWriterCreateNeedsTheWriteToken(t *testing.T) {
	f := newWriterFixture(t, "")
	_, plan, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("cluster-state", nil)})
	require.Equal(t, "ready_to_apply", plan["status"])
	require.Equal(t, false, plan["data"].(map[string]any)["write_configured"])
	args := writerArgs("cluster-state", map[string]string{"expect_plan": plan["data"].(map[string]any)["plan_fingerprint"].(string)})
	code, resp, _ := f.call(t, storageWriterAction, operatorOperationRequest{Reason: "r", Args: args})
	require.Equal(t, http.StatusServiceUnavailable, code)
	require.Equal(t, "adapter_unconfigured", resp["status"])
	require.Empty(t, f.vaultProp("storage_box_cluster_state_password"), "nothing is generated without the token to use it")
	require.Empty(t, f.fake.posts)
}

func writerPod(name, stream string, finished time.Time, exitCode int32, message string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "data", Labels: map[string]string{storageBoxPodStreamLabel: stream}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: storageBoxWriterContainer,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				ExitCode: exitCode, Message: message, FinishedAt: metav1.NewTime(finished),
			}},
		}}},
	}
}

func TestStorageBoxPageMeasuresAnEnrolledWritersFreshness(t *testing.T) {
	f := newWriterFixture(t, hetznerFixtureWriteToken)
	_, plan, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("cluster-state", nil)})
	args := writerArgs("cluster-state", map[string]string{"expect_plan": plan["data"].(map[string]any)["plan_fingerprint"].(string)})
	_, resp, _ := f.call(t, storageWriterAction, operatorOperationRequest{Reason: "r", Args: args})
	require.Equal(t, "succeeded", resp["status"])

	stream := func() map[string]any {
		_, page, body := f.call(t, "storage", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42"}})
		f.requireNoSecretIn(t, body)
		for _, raw := range page["data"].(map[string]any)["streams"].([]any) {
			if row := raw.(map[string]any); row["name"] == "cluster-state" {
				return row
			}
		}
		t.Fatal("no cluster-state row")
		return nil
	}

	// Enrolled, but its Secret has not synced: nothing writes yet.
	row := stream()
	require.Equal(t, true, row["enrollment"].(map[string]any)["enrolled"])
	require.Equal(t, "no_writer", row["freshness"].(map[string]any)["status"])
	require.Contains(t, row["writer"].(map[string]any)["detail"], "has not synced yet")

	// The Secret exists: the writer writes, and has reported nothing yet.
	ctx := context.Background()
	_, err := f.kube.CoreV1().Secrets("data").Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "storage-box-cluster-state", Namespace: "data"}}, metav1.CreateOptions{})
	require.NoError(t, err)
	row = stream()
	require.Equal(t, true, row["writer"].(map[string]any)["writes_to_box"])
	require.Equal(t, "unmeasured", row["freshness"].(map[string]any)["status"])

	// A skipped run does not count; a write two hours ago is fresh.
	now := time.Now().UTC()
	for _, pod := range []*corev1.Pod{
		writerPod("w-1", "cluster-state", now.Add(-50*time.Hour), 0, `{"stream":"cluster-state","skipped":"not-enrolled"}`),
		writerPod("w-2", "cluster-state", now.Add(-2*time.Hour), 0, `{"stream":"cluster-state","wrote":"k3s-20261216.tar.gz","at":"`+now.Add(-2*time.Hour).Format(time.RFC3339)+`"}`),
		writerPod("other", "pgbackrest", now, 0, `{"stream":"pgbackrest","wrote":"x","at":"`+now.Format(time.RFC3339)+`"}`),
	} {
		_, err := f.kube.CoreV1().Pods("data").Create(ctx, pod, metav1.CreateOptions{})
		require.NoError(t, err)
	}
	freshness := stream()["freshness"].(map[string]any)
	require.Equal(t, "fresh", freshness["status"], freshness)
	require.Equal(t, "k3s-20261216.tar.gz", freshness["wrote"])
	require.InDelta(t, 2.0, freshness["age_hours"].(float64), 0.1)

	// A newer failed run keeps the last write but says so; past 26 hours it is stale.
	_, err = f.kube.CoreV1().Pods("data").Create(ctx, writerPod("w-3", "cluster-state", now.Add(-time.Hour), 1, ""), metav1.CreateOptions{})
	require.NoError(t, err)
	freshness = stream()["freshness"].(map[string]any)
	require.Equal(t, "fresh", freshness["status"])
	require.Contains(t, freshness["detail"], "its newest run failed")
	require.NoError(t, f.kube.CoreV1().Pods("data").Delete(ctx, "w-2", metav1.DeleteOptions{}))
	_, err = f.kube.CoreV1().Pods("data").Create(ctx, writerPod("w-4", "cluster-state", now.Add(-30*time.Hour), 0,
		`{"stream":"cluster-state","wrote":"k3s-20261215.tar.gz","at":"`+now.Add(-30*time.Hour).Format(time.RFC3339)+`"}`), metav1.CreateOptions{})
	require.NoError(t, err)
	freshness = stream()["freshness"].(map[string]any)
	require.Equal(t, "stale", freshness["status"], freshness)
}

func TestPgBackRestWriterIsActiveOnlyWhenPostgresLoadsRepo2(t *testing.T) {
	f := newWriterFixture(t, hetznerFixtureWriteToken)
	_, plan, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs("pgbackrest", nil)})
	args := writerArgs("pgbackrest", map[string]string{"expect_plan": plan["data"].(map[string]any)["plan_fingerprint"].(string)})
	_, resp, _ := f.call(t, storageWriterAction, operatorOperationRequest{Reason: "r", Args: args})
	require.Equal(t, "succeeded", resp["status"])

	ctx := context.Background()
	created := metav1.NewTime(time.Now().Add(-time.Hour))
	_, err := f.kube.CoreV1().Secrets("data").Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: pgbackrestRepo2SecretName, Namespace: "data", CreationTimestamp: created}}, metav1.CreateOptions{})
	require.NoError(t, err)
	postgres := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "postgres-a", Namespace: "data", Labels: map[string]string{"app": "postgres"}},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "postgres"}}},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning, StartTime: &metav1.Time{Time: time.Now()}},
	}
	_, err = f.kube.CoreV1().Pods("data").Create(ctx, postgres, metav1.CreateOptions{})
	require.NoError(t, err)

	row := func() map[string]any {
		_, page, _ := f.call(t, "storage", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42"}})
		for _, raw := range page["data"].(map[string]any)["streams"].([]any) {
			if r := raw.(map[string]any); r["name"] == "pgbackrest" {
				return r
			}
		}
		return nil
	}
	writer := row()["writer"].(map[string]any)
	require.Equal(t, false, writer["writes_to_box"])
	require.Contains(t, writer["detail"], "repo2 is not active")

	postgres.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: pgbackrestRepo2SecretName}}}}
	_, err = f.kube.CoreV1().Pods("data").Update(ctx, postgres, metav1.UpdateOptions{})
	require.NoError(t, err)
	r := row()
	require.Equal(t, true, r["writer"].(map[string]any)["writes_to_box"], r)
	require.Equal(t, "unmeasured", r["freshness"].(map[string]any)["status"])
	require.True(t, strings.Contains(r["writer"].(map[string]any)["detail"].(string), "repo2 writes to subaccount u000-sub2"))
}

func TestRedactSecretsScrubsEveryGeneratedValue(t *testing.T) {
	require.Equal(t, "refused [redacted] for u1 ([redacted])", redactSecrets("refused Pw-123abc for u1 (KEYDATA)", []string{"Pw-123abc", "", "KEYDATA"}))
}

func TestArchiveEnrollmentIsSeparateFromVerifiedUpload(t *testing.T) {
	f := newWriterFixture(t, hetznerFixtureWriteToken)
	dry := operatorOperationRequest{DryRun: true, Args: writerArgs(archiveStream, nil)}
	code, plan, body := f.call(t, storageWriterAction, dry)
	require.Equal(t, http.StatusOK, code, body)
	data := plan["data"].(map[string]any)
	require.Equal(t, "create", data["mutation"])
	require.Equal(t, "labspace-archives", data["subaccount_plan"].(map[string]any)["home_directory"])
	require.Empty(t, data["external_secrets"])
	require.Empty(t, f.fake.posts)
	require.Empty(t, f.vaultProp("storage_box_labspace_archives_password"))

	args := writerArgs(archiveStream, map[string]string{"expect_plan": data["plan_fingerprint"].(string)})
	code, resp, body := f.call(t, storageWriterAction, operatorOperationRequest{Reason: "enroll an archive writer", Args: args})
	require.Equal(t, http.StatusOK, code, body)
	require.Equal(t, "succeeded", resp["status"])
	require.Contains(t, body, "No upload was started")
	f.requireNoSecretIn(t, body)
	require.Equal(t, []string{"/storage_boxes/42/subaccounts"}, f.fake.posts)
	require.Equal(t, "labspace-archives", f.fake.postBodies[0]["home_directory"])
	require.Equal(t, "ready", f.vaultProp("storage_box_labspace_archives_state"))
	require.Empty(t, f.vaultProp("storage_box_cluster_state_private_key"))
	require.Empty(t, f.vaultProp("storage_box_pgbackrest_private_key"))
	require.Equal(t, 1, f.box.Installed())

	_, again, _ := f.call(t, storageWriterAction, dry)
	require.Equal(t, "noop", again["status"])

	row := func() map[string]any {
		_, page, body := f.call(t, "storage", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42"}})
		f.requireNoSecretIn(t, body)
		for _, raw := range page["data"].(map[string]any)["streams"].([]any) {
			if stream := raw.(map[string]any); stream["name"] == archiveStream {
				return stream
			}
		}
		t.Fatal("archive stream missing")
		return nil
	}
	initial := row()
	require.Equal(t, true, initial["enrollment"].(map[string]any)["enrolled"])
	require.Equal(t, false, initial["writer"].(map[string]any)["writes_to_box"])
	require.Equal(t, "unmeasured", initial["freshness"].(map[string]any)["status"])

	now := time.Now().UTC()
	report := `{"stream":"labspace-archives","wrote":"dated-batch","verified":true}`
	pods := f.kube.CoreV1().Pods("data")
	for _, pod := range []*corev1.Pod{
		writerPod("too-early", archiveStream, now.Add(-time.Hour), 0, report),
		writerPod("no-confirmation", archiveStream, now, 0, `{"stream":"labspace-archives","wrote":"unverified"}`),
		writerPod("failed", archiveStream, now, 1, report),
	} {
		_, err := pods.Create(context.Background(), pod, metav1.CreateOptions{})
		require.NoError(t, err)
	}
	require.Equal(t, "unmeasured", row()["freshness"].(map[string]any)["status"])
	_, err := pods.Create(context.Background(), writerPod("read-back", archiveStream, time.Now().UTC(), 0, report), metav1.CreateOptions{})
	require.NoError(t, err)
	verified := row()
	require.Equal(t, true, verified["writer"].(map[string]any)["writes_to_box"])
	fresh := verified["freshness"].(map[string]any)
	require.Equal(t, "fresh", fresh["status"])
	require.Equal(t, "dated-batch", fresh["wrote"])
	require.NotContains(t, fresh, "max_age_hours")

	// A receipt alone must not keep an incomplete enrollment green.
	key := "storage_box_labspace_archives_known_hosts"
	pins := f.vaultProp(key)
	require.NotEmpty(t, pins)
	delete(f.vault.data[storageBoxWriterVaultPath], key)
	_, missingPins, _ := f.call(t, storageWriterAction, dry)
	require.Equal(t, "archive_scope_conflict", missingPins["status"])
	require.Equal(t, false, row()["enrollment"].(map[string]any)["enrolled"])
	f.vault.data[storageBoxWriterVaultPath][key] = pins
	f.fake.subs = f.fake.subs[:len(f.fake.subs)-1]
	_, gone, _ := f.call(t, storageWriterAction, dry)
	require.Equal(t, "archive_account_missing", gone["status"])
	require.Len(t, f.fake.posts, 1)
	require.Equal(t, 1, f.box.Installed())
}

func TestArchivePlanRefusesOverlappingAccess(t *testing.T) {
	for _, home := range []string{"/", "labspace-archives", "/labspace-archives/existing/"} {
		t.Run(home, func(t *testing.T) {
			f := newWriterFixture(t, hetznerFixtureWriteToken)
			f.fake.subs[0]["home_directory"] = home
			code, plan, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs(archiveStream, nil)})
			require.Equal(t, http.StatusOK, code)
			require.Equal(t, "archive_scope_conflict", plan["status"])
			args := writerArgs(archiveStream, map[string]string{"expect_plan": "refused"})
			code, resp, _ := f.call(t, storageWriterAction, operatorOperationRequest{Reason: "check isolation", Args: args})
			require.Equal(t, http.StatusConflict, code)
			require.Equal(t, "archive_scope_conflict", resp["status"])
			require.Empty(t, f.fake.posts)
			require.Empty(t, f.vaultProp("storage_box_labspace_archives_password"))
		})
	}
}

func TestArchiveResumeRequiresAnIsolatedAccount(t *testing.T) {
	for _, change := range []string{"foreign home", "external", "no SSH", "missing permissions", "Samba", "WebDAV", "read only"} {
		t.Run(change, func(t *testing.T) {
			f := newWriterFixture(t, hetznerFixtureWriteToken)
			sub := f.fake.subs[0]
			sub["home_directory"] = archiveStream
			sub["labels"] = map[string]any{"managed-by": "enclii", "enclii.dev/stream": archiveStream}
			flags := map[string]any{"ssh_enabled": true, "readonly": false}
			sub["access_settings"] = flags
			switch change {
			case "foreign home":
				sub["home_directory"] = "cluster-state"
			case "external":
				flags["reachable_externally"] = true
			case "no SSH":
				flags["ssh_enabled"] = false
			case "missing permissions":
				delete(flags, "readonly")
			case "Samba":
				flags["samba_enabled"] = true
			case "WebDAV":
				flags["webdav_enabled"] = true
			case "read only":
				flags["readonly"] = true
			}
			code, plan, _ := f.call(t, storageWriterAction, operatorOperationRequest{DryRun: true, Args: writerArgs(archiveStream, nil)})
			require.Equal(t, http.StatusOK, code)
			require.Equal(t, "archive_scope_conflict", plan["status"])
			args := writerArgs(archiveStream, map[string]string{"expect_plan": "refused"})
			code, resp, _ := f.call(t, storageWriterAction, operatorOperationRequest{Reason: "check isolation", Args: args})
			require.Equal(t, http.StatusConflict, code)
			require.Equal(t, "archive_scope_conflict", resp["status"])
			require.Empty(t, f.fake.posts)
		})
	}
}
