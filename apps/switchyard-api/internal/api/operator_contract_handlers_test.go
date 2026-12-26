package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/lockbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestOperatorCapabilitiesIncludeCoreSurfaces(t *testing.T) {
	require.True(t, operationSupported("apps", "status", opsCapabilities))
	require.True(t, operationSupported("apps", "retire", opsCapabilities))
	require.True(t, operationSupported("apps", "sync-sweep", opsCapabilities))
	require.True(t, operationSupported("secrets", "sync-sweep", opsCapabilities))
	require.True(t, operationSupported("secrets", "vault-backfill", opsCapabilities))
	// Registered like the other provisioners, so `enclii ops capabilities`
	// advertises them and the dispatch cannot 404 on a wired adapter.
	require.True(t, operationSupported("secrets", "provision-kalya-feed", opsCapabilities))
	require.True(t, operationSupported("domains", "reconcile", opsCapabilities))
	require.True(t, operationSupported("jobs", "trigger", opsCapabilities))
	require.True(t, operationSupported("storage", "repair-plan", opsCapabilities))
	require.True(t, operationSupported("storage", "settings-apply", opsCapabilities))
	require.True(t, operationSupported("storage", "storageclass-apply", opsCapabilities))
	require.True(t, operationSupported("policy", "cosign-enable", opsCapabilities))
	require.True(t, operationSupported("quote-flow", "verify", opsCapabilities))
	require.True(t, operationSupported("github", "runs", providerCapabilities))
	require.True(t, operationSupported("cloudflare", "dns-apply", providerCapabilities))
	require.True(t, operationSupported("cloudflare", "tunnels-apply", providerCapabilities))
	require.False(t, operationSupported("porkbun", "charge-card", providerCapabilities))
}

func TestOperatorCapabilitiesAdvertiseReadAdapterStatus(t *testing.T) {
	for _, capability := range opsCapabilities {
		if capability.Name == "inventory" || capability.Name == "logging" {
			require.Equal(t, "implemented", capability.Status)
			continue
		}
		assert.Equal(t, "partial", capability.Status, "ops %s should expose read adapters plus apply contracts", capability.Name)
	}
	assertCapabilityStatus(t, providerCapabilities, "github", "partial")
	assertCapabilityStatus(t, providerCapabilities, "cloudflare", "partial")
	assertCapabilityStatus(t, providerCapabilities, "porkbun", "partial")
	assertCapabilityStatus(t, providerCapabilities, "hetzner", "partial")
}

func TestHandleOpsOperationDryRunReturnsPlan(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.apps.sync",
		DryRun:    true,
		Args:      map[string]string{"target": "monitoring"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/apps/sync", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "ops.apps.sync", resp.Operation)
	assert.Equal(t, "planned", resp.Status)
	assert.True(t, resp.DryRun)
	assert.NotEmpty(t, resp.Steps)
}

func TestHandleOpsApplyBlocksUntilAdapterIsWired(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.apps.sync",
		DryRun:    false,
		Reason:    "recover drift after reviewed manifest update",
		Args:      map[string]string{"target": "monitoring"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/apps/sync", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNotImplemented, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "adapter_required", resp.Status)
	assert.False(t, resp.DryRun)
}

func TestHandleOpsAppsSyncApplyUsesDynamicAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "argoproj.io/v1alpha1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":      "monitoring",
				"namespace": "argocd",
			},
			"status": map[string]any{
				"sync":   map[string]any{"status": "OutOfSync", "revision": "abc123"},
				"health": map[string]any{"status": "Healthy"},
			},
		},
	}
	dynClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), app)
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dynClient}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation:      "ops.apps.sync",
		DryRun:         false,
		Reason:         "recover reviewed GitOps drift",
		IdempotencyKey: "sync-monitoring-1",
		Scope:          map[string]string{"namespace": "argocd"},
		Args:           map[string]string{"target": "monitoring"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/apps/sync", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusAccepted, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "submitted", resp.Status)
	assert.False(t, resp.DryRun)

	updated, err := dynClient.Resource(argoApplicationGVR).Namespace("argocd").Get(context.Background(), "monitoring", metav1.GetOptions{})
	require.NoError(t, err)
	operation, found, err := unstructured.NestedMap(updated.Object, "operation")
	require.NoError(t, err)
	require.True(t, found)
	syncSpec, ok := operation["sync"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, syncSpec["prune"])
	assert.Equal(t, []any{"PruneLast=true"}, syncSpec["syncOptions"])

	annotations := updated.GetAnnotations()
	assert.Equal(t, "ops.apps.sync", annotations["enclii.dev/last-ops-operation"])
	assert.Equal(t, "sync-monitoring-1", annotations["enclii.dev/last-ops-idempotency-key"])
	assert.Equal(t, "recover reviewed GitOps drift", annotations["enclii.dev/last-ops-reason"])
}

func TestHandleOpsAppsRetireApplyDeletesApplicationWithOrphanPropagation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "argoproj.io/v1alpha1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":      "legacy-crm",
				"namespace": "argocd",
			},
			"status": map[string]any{
				"sync":   map[string]any{"status": "OutOfSync", "revision": "abc123"},
				"health": map[string]any{"status": "Degraded"},
			},
		},
	}
	dynClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), app)
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dynClient}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation:      "ops.apps.retire",
		DryRun:         false,
		Reason:         "retire reviewed legacy Argo application after successor onboarding",
		IdempotencyKey: "retire-legacy-crm-1",
		Scope:          map[string]string{"namespace": "argocd"},
		Args:           map[string]string{"target": "legacy-crm"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/apps/retire", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusAccepted, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "submitted", resp.Status)
	assert.Equal(t, "ops.apps.retire", resp.Operation)
	assert.Equal(t, "Orphan", resp.Data.(map[string]any)["propagation"])

	_, err = dynClient.Resource(argoApplicationGVR).Namespace("argocd").Get(context.Background(), "legacy-crm", metav1.GetOptions{})
	require.True(t, k8serrors.IsNotFound(err))
}

func TestHandleOpsJobsListTimeZones(t *testing.T) {
	gin.SetMode(gin.TestMode)
	utc, regional, suspended := "Etc/UTC", "America/Mexico_City", true
	last := metav1.NewTime(time.Date(2026, time.July, 6, 1, 0, 0, 0, time.UTC))
	job := func(name string, zone *string) *batchv1.CronJob {
		return &batchv1.CronJob{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "test"},
			Spec:       batchv1.CronJobSpec{Schedule: "0 2 * * *", TimeZone: zone},
		}
	}
	local := job("local", nil)
	local.Status.LastScheduleTime = &last
	local.Status.Active = []corev1.ObjectReference{{Name: "active-job"}}
	regionalJob := job("regional", &regional)
	regionalJob.Spec.Suspend = &suspended
	client := k8sfake.NewSimpleClientset(job("utc", &utc), regionalJob, local)
	handler := &Handler{k8sClient: &k8sclient.Client{KubeClient: client}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	for _, tc := range []struct {
		target string
		verb   string
		names  []string
		zones  []any
	}{
		{"", "list", []string{"local", "regional", "utc"}, []any{nil, regional, utc}},
		{"regional", "get", []string{"regional"}, []any{regional}},
		{"local", "get", []string{"local"}, []any{nil}},
	} {
		t.Run(tc.verb+"_"+tc.target, func(t *testing.T) {
			client.ClearActions()
			body, err := json.Marshal(operatorOperationRequest{
				Operation: "ops.jobs.list", DryRun: true,
				Scope: map[string]string{"namespace": "test"},
				Args:  map[string]string{"target": tc.target},
			})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/v1/ops/jobs/list", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
			var reply struct {
				Data struct{ CronJobs []map[string]any }
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &reply))
			require.Len(t, reply.Data.CronJobs, len(tc.names))
			for i, row := range reply.Data.CronJobs {
				assert.Equal(t, tc.names[i], row["name"])
				assert.Equal(t, "0 2 * * *", row["schedule"])
				require.Contains(t, row, "timeZone")
				assert.Equal(t, tc.zones[i], row["timeZone"])
				assert.Equal(t, tc.names[i] == "regional", row["suspended"])
				if tc.names[i] == "local" {
					assert.Equal(t, "2026-07-06T01:00:00Z", row["lastScheduleTime"])
					assert.Equal(t, []any{"active-job"}, row["active"])
					assert.NotContains(t, row, "lastSuccessfulTime")
				}
			}
			actions := client.Actions()
			require.Len(t, actions, 1)
			assert.Equal(t, tc.verb, actions[0].GetVerb())
			assert.Equal(t, "test", actions[0].GetNamespace())
			assert.Equal(t, "cronjobs", actions[0].GetResource().Resource)
		})
	}
}

func TestHandleOpsJobsTriggerApplyUsesCronJobTemplate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	suspend := true
	cronJob := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "forgesight-mexico-wave-seed",
			Namespace: "forgesight",
		},
		Spec: batchv1.CronJobSpec{
			Schedule: "15 1 * * *",
			Suspend:  &suspend,
			JobTemplate: batchv1.JobTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"app": "forgesight-mexico-wave-seed"},
				},
				Spec: batchv1.JobSpec{
					Template: corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{
							RestartPolicy: corev1.RestartPolicyNever,
							Containers: []corev1.Container{
								{
									Name:    "seed",
									Image:   "ghcr.io/madfam-org/forgesight/pipeline:latest",
									Command: []string{"python", "scripts/run_mexico_wave.py"},
									Args:    []string{"--seed-only"},
									Env: []corev1.EnvVar{
										{Name: "ENVIRONMENT", Value: "production"},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	clientset := k8sfake.NewSimpleClientset(cronJob)
	handler := &Handler{k8sClient: &k8sclient.Client{KubeClient: clientset}}
	installEmptyTriggerHoldStore(t, handler, "forgesight", "forgesight-mexico-wave-seed")
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.jobs.trigger",
		DryRun:    false,
		Reason:    "populate verified ForgeSight market data",
		Scope:     map[string]string{"namespace": "forgesight"},
		Args:      map[string]string{"target": "forgesight-mexico-wave-seed"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/jobs/trigger", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusAccepted, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "submitted", resp.Status)
	assert.False(t, resp.DryRun)
	assert.NotEmpty(t, resp.Warnings)

	jobs, err := clientset.BatchV1().Jobs("forgesight").List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, jobs.Items, 1)
	job := jobs.Items[0]
	assert.Equal(t, "forgesight-mexico-wave-seed", job.Labels["enclii.dev/source-cronjob"])
	assert.Equal(t, "populate verified ForgeSight market data", job.Annotations["enclii.dev/last-ops-reason"])
	// No ownerReference means no CronJob history pruning: the run must expire.
	require.NotNil(t, job.Spec.TTLSecondsAfterFinished)
	assert.Equal(t, int32(7*24*60*60), *job.Spec.TTLSecondsAfterFinished)
	require.Len(t, job.Spec.Template.Spec.Containers, 1)
	container := job.Spec.Template.Spec.Containers[0]
	assert.Equal(t, "ghcr.io/madfam-org/forgesight/pipeline:latest", container.Image)
	assert.Equal(t, []string{"python", "scripts/run_mexico_wave.py"}, container.Command)
	assert.Equal(t, []string{"--seed-only"}, container.Args)
	assert.Equal(t, "production", container.Env[0].Value)
}

func TestHandleOpsJobsTriggerDryRunReportsApplyReady(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{k8sClient: &k8sclient.Client{KubeClient: k8sfake.NewSimpleClientset()}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.jobs.trigger",
		DryRun:    true,
		Scope:     map[string]string{"namespace": "forgesight"},
		Args:      map[string]string{"target": "forgesight-market-capture"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/jobs/trigger", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "ready_to_apply", resp.Status)
	assert.Equal(t, "ops.jobs.trigger", resp.Operation)
	assert.Empty(t, resp.Warnings)
	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "create one-off Job from the live CronJob template", data["mutation"])
	assert.Equal(t, true, data["apply"])
}

func TestHandleOpsPodsDiagnoseReportsContainerWaitingReason(t *testing.T) {
	gin.SetMode(gin.TestMode)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "forgesight-app-abc123",
			Namespace: "forgesight",
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodPending,
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:         "app",
				Image:        "ghcr.io/madfam-org/forgesight/app@sha256:test",
				Ready:        false,
				RestartCount: 0,
				State: corev1.ContainerState{
					Waiting: &corev1.ContainerStateWaiting{
						Reason:  "CreateContainerConfigError",
						Message: `secret "forgesight-secrets" not found`,
					},
				},
			}},
		},
	}
	clientset := k8sfake.NewSimpleClientset(pod)
	handler := &Handler{k8sClient: &k8sclient.Client{KubeClient: clientset}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.pods.diagnose",
		DryRun:    true,
		Scope:     map[string]string{"namespace": "forgesight"},
		Args:      map[string]string{"target": "forgesight-app"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/pods/diagnose", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "succeeded", resp.Status)
	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	pods, ok := data["pods"].([]any)
	require.True(t, ok)
	require.Len(t, pods, 1)
	podData, ok := pods[0].(map[string]any)
	require.True(t, ok)
	containers, ok := podData["containers"].([]any)
	require.True(t, ok)
	require.Len(t, containers, 1)
	container, ok := containers[0].(map[string]any)
	require.True(t, ok)
	state, ok := container["state"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "waiting", state["state"])
	assert.Equal(t, "CreateContainerConfigError", state["reason"])
	assert.Equal(t, `secret "forgesight-secrets" not found`, state["message"])
}

func TestHandleOpsSecretsExternalReportsOnlyProjectionCounts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	externalSecret := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "external-secrets.io/v1beta1",
		"kind":       "ExternalSecret",
		"metadata":   map[string]any{"name": "example-projection", "namespace": "example"},
		"spec": map[string]any{
			"data": []any{map[string]any{
				"secretKey": "fixture-output-key",
				"remoteRef": map[string]any{"key": "fixture-provider-path", "property": "fixture-provider-property"},
			}},
			"dataFrom": []any{
				map[string]any{"extract": map[string]any{"key": "fixture-first-bundle"}},
				map[string]any{"extract": map[string]any{"key": "fixture-second-bundle"}},
			},
			"target": map[string]any{"template": map[string]any{"data": map[string]any{"entry": "fixture-template"}}},
		},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}},
	}}
	dynClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), externalSecret)
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dynClient}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)
	body := `{"operation":"ops.secrets.external","dry_run":true,"scope":{"namespace":"example"},"args":{"target":"example-projection"}}`
	req := httptest.NewRequest(http.MethodPost, "/v1/ops/secrets/external", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "fixture-")
	var response struct {
		Data struct {
			Resources []struct {
				ProjectionCounts map[string]int `json:"projectionCounts"`
			} `json:"resources"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.Len(t, response.Data.Resources, 1)
	assert.Equal(t, map[string]int{"data": 1, "dataFrom": 2}, response.Data.Resources[0].ProjectionCounts)
	assert.Contains(t, rec.Body.String(), `"type":"Ready"`)
	actions := dynClient.Actions()
	require.Len(t, actions, 1)
	assert.Equal(t, "get", actions[0].GetVerb())
	assert.Equal(t, "externalsecrets", actions[0].GetResource().Resource)
}

func TestHandleOpsSecretsRefreshApplyAnnotatesExternalSecret(t *testing.T) {
	gin.SetMode(gin.TestMode)
	externalSecret := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "external-secrets.io/v1beta1",
			"kind":       "ExternalSecret",
			"metadata": map[string]any{
				"name":      "forgesight-secrets",
				"namespace": "forgesight",
			},
			"status": map[string]any{
				"conditions": []any{
					map[string]any{
						"type":    "Ready",
						"status":  "False",
						"reason":  "SecretSyncedError",
						"message": "could not get secret data from provider",
					},
				},
			},
		},
	}
	dynClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), externalSecret)
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dynClient}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation:      "ops.secrets.refresh",
		DryRun:         false,
		Reason:         "retry ExternalSecret reconciliation after provider data update",
		IdempotencyKey: "refresh-forgesight-secrets-1",
		Scope:          map[string]string{"namespace": "forgesight"},
		Args:           map[string]string{"target": "forgesight-secrets"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/secrets/refresh", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusAccepted, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "submitted", resp.Status)
	assert.Equal(t, "ops.secrets.refresh", resp.Operation)
	assert.Contains(t, resp.Next[0], "ops.secrets.external")

	updated, err := dynClient.Resource(externalSecretGVR).Namespace("forgesight").Get(context.Background(), "forgesight-secrets", metav1.GetOptions{})
	require.NoError(t, err)
	annotations := updated.GetAnnotations()
	assert.NotEmpty(t, annotations["force-sync"])
	assert.Equal(t, "ops.secrets.refresh", annotations["enclii.dev/last-ops-operation"])
	assert.Equal(t, "refresh-forgesight-secrets-1", annotations["enclii.dev/last-ops-idempotency-key"])
	assert.Equal(t, "retry ExternalSecret reconciliation after provider data update", annotations["enclii.dev/last-ops-reason"])
}

func TestHandleOpsSecretsRotateDryRunReportsApplyReady(t *testing.T) {
	gin.SetMode(gin.TestMode)
	externalSecret := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "external-secrets.io/v1beta1",
			"kind":       "ExternalSecret",
			"metadata": map[string]any{
				"name":      "janua-jwt-signing-key",
				"namespace": "janua",
			},
		},
	}
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: fake.NewSimpleDynamicClient(runtime.NewScheme(), externalSecret)}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.secrets.rotate",
		DryRun:    true,
		Scope:     map[string]string{"namespace": "janua"},
		Args:      map[string]string{"target": "janua-jwt-signing-key"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/secrets/rotate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "ready_to_apply", resp.Status)
	assert.Equal(t, "ops.secrets.rotate", resp.Operation)
	assert.Empty(t, resp.Warnings)
	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, data["apply"])
	assert.Contains(t, data["mutation"], "rotation cutover annotations")
}

func TestHandleOpsSecretsRotateApplyAnnotatesExternalSecret(t *testing.T) {
	gin.SetMode(gin.TestMode)
	externalSecret := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "external-secrets.io/v1beta1",
			"kind":       "ExternalSecret",
			"metadata": map[string]any{
				"name":      "janua-jwt-signing-key",
				"namespace": "janua",
			},
			"status": map[string]any{
				"conditions": []any{
					map[string]any{
						"type":   "Ready",
						"status": "True",
						"reason": "SecretSynced",
					},
				},
			},
		},
	}
	dynClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), externalSecret)
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dynClient}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation:      "ops.secrets.rotate",
		DryRun:         false,
		Reason:         "rotate jwt signing key after new provider version was staged",
		IdempotencyKey: "rotate-janua-jwt-1",
		Scope:          map[string]string{"namespace": "janua"},
		Args: map[string]string{
			"target":           "janua-jwt-signing-key",
			"provider_version": "2026-06-02T00:00Z",
		},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/secrets/rotate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusAccepted, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "submitted", resp.Status)
	assert.Equal(t, "ops.secrets.rotate", resp.Operation)
	assert.Contains(t, resp.Next[0], "ops.secrets.external")

	updated, err := dynClient.Resource(externalSecretGVR).Namespace("janua").Get(context.Background(), "janua-jwt-signing-key", metav1.GetOptions{})
	require.NoError(t, err)
	annotations := updated.GetAnnotations()
	assert.NotEmpty(t, annotations["force-sync"])
	assert.Equal(t, "ops.secrets.rotate", annotations["enclii.dev/last-ops-operation"])
	assert.Equal(t, "rotate-janua-jwt-1", annotations["enclii.dev/last-ops-idempotency-key"])
	assert.Equal(t, "rotate jwt signing key after new provider version was staged", annotations["enclii.dev/last-ops-reason"])
	assert.Equal(t, "eso-cutover", annotations["enclii.dev/rotation-mode"])
	assert.Equal(t, "cutover-requested", annotations["enclii.dev/rotation-phase"])
	assert.Equal(t, "2026-06-02T00:00Z", annotations["enclii.dev/rotation-provider-version"])
	assert.Equal(t, "pending-verification", annotations["enclii.dev/rotation-old-value-revoked"])
}

func TestHandleOpsSecretsVaultBackfillApplyMergesVaultAndRefreshesExternalSecret(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sourceSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "enclii-secrets",
			Namespace: "enclii",
		},
		Data: map[string][]byte{
			"DATABASE_URL":     []byte("postgres://existing-db"),
			"internal-api-key": []byte("new-internal-key"),
		},
	}
	externalSecret := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "external-secrets.io/v1beta1",
			"kind":       "ExternalSecret",
			"metadata": map[string]any{
				"name":      "enclii-internal-api-key",
				"namespace": "enclii",
			},
		},
	}
	var sawVaultWrite bool
	vaultServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/secret/data/enclii", r.URL.Path)
		assert.Equal(t, "test-vault-token", r.Header.Get("X-Vault-Token"))
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":{"data":{"existing_key":"keep"},"metadata":{"version":4}}}`))
		case http.MethodPost:
			sawVaultWrite = true
			var payload map[string]map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			data := payload["data"]
			assert.Equal(t, "keep", data["existing_key"])
			assert.Equal(t, "postgres://existing-db", data["database_url"])
			assert.Equal(t, "new-internal-key", data["internal_api_key"])
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":{"version":5}}`))
		default:
			t.Fatalf("unexpected Vault method %s", r.Method)
		}
	}))
	defer vaultServer.Close()

	dynClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), externalSecret)
	handler := &Handler{
		k8sClient: &k8sclient.Client{
			KubeClient:    k8sfake.NewSimpleClientset(sourceSecret),
			DynamicClient: dynClient,
		},
		vaultClient: lockbox.NewVaultClient(&lockbox.VaultConfig{
			Address: vaultServer.URL,
			Token:   "test-vault-token",
			Enabled: true,
		}),
	}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation:      "ops.secrets.vault-backfill",
		DryRun:         false,
		Reason:         "replace bridge secret with Vault source",
		IdempotencyKey: "vault-backfill-enclii-1",
		Scope:          map[string]string{"namespace": "enclii"},
		Args: map[string]string{
			"target":          "enclii-secrets",
			"vault_path":      "secret/enclii",
			"external_secret": "enclii-internal-api-key",
		},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/secrets/vault-backfill", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusAccepted, rec.Code)
	assert.NotContains(t, rec.Body.String(), "new-internal-key")
	assert.NotContains(t, rec.Body.String(), "postgres://existing-db")
	assert.True(t, sawVaultWrite)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "submitted", resp.Status)
	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "secret/enclii", data["vaultPath"])
	assert.Equal(t, float64(2), data["keyCount"])
	assert.Equal(t, float64(5), data["vaultVersion"])
	assert.Equal(t, true, data["externalSecretRefreshed"])

	updated, err := dynClient.Resource(externalSecretGVR).Namespace("enclii").Get(context.Background(), "enclii-internal-api-key", metav1.GetOptions{})
	require.NoError(t, err)
	annotations := updated.GetAnnotations()
	assert.NotEmpty(t, annotations["force-sync"])
	assert.Equal(t, "ops.secrets.vault-backfill", annotations["enclii.dev/last-ops-operation"])
	assert.Equal(t, "replace bridge secret with Vault source", annotations["enclii.dev/last-ops-reason"])
	assert.Equal(t, "vault-backfill-enclii-1", annotations["enclii.dev/last-ops-idempotency-key"])
	assert.Equal(t, "completed", annotations["enclii.dev/vault-backfill"])
	assert.Equal(t, "enclii-secrets", annotations["enclii.dev/vault-backfill-source"])
}

func TestOperatorLogInt64ArgBoundsAndValidation(t *testing.T) {
	value, err := operatorLogInt64Arg(map[string]string{"limitBytes": "999999999"}, "limitBytes", 262144, 1048576)
	require.NoError(t, err)
	assert.Equal(t, int64(1048576), value)

	value, err = operatorLogInt64Arg(map[string]string{}, "tailLines", 400, 5000)
	require.NoError(t, err)
	assert.Equal(t, int64(400), value)

	_, err = operatorLogInt64Arg(map[string]string{"tailLines": "-1"}, "tailLines", 400, 5000)
	require.Error(t, err)
}

func TestHandleOpsAppsStatusUsesDynamicAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "argoproj.io/v1alpha1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":      "monitoring",
				"namespace": "argocd",
			},
			"status": map[string]any{
				"sync":   map[string]any{"status": "Synced"},
				"health": map[string]any{"status": "Healthy"},
			},
		},
	}
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: fake.NewSimpleDynamicClient(runtime.NewScheme(), app)}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.apps.status",
		DryRun:    true,
		Scope:     map[string]string{"namespace": "argocd"},
		Args:      map[string]string{"target": "monitoring"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/apps/status", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "succeeded", resp.Status)
	assert.Equal(t, "ops.apps.status", resp.Operation)
	assert.NotNil(t, resp.Data)
	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(1), data["count"])
}

func TestHandleOpsAppsDiffUsesArgoDriftAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "argoproj.io/v1alpha1",
			"kind":       "Application",
			"metadata": map[string]any{
				"name":      "monitoring",
				"namespace": "argocd",
			},
			"status": map[string]any{
				"sync":   map[string]any{"status": "OutOfSync", "revision": "abc123"},
				"health": map[string]any{"status": "Degraded"},
				"resources": []any{
					map[string]any{
						"group":     "apps",
						"kind":      "Deployment",
						"namespace": "enclii",
						"name":      "switchyard-api",
						"status":    "OutOfSync",
						"health":    map[string]any{"status": "Degraded"},
					},
					map[string]any{
						"kind":      "Service",
						"namespace": "enclii",
						"name":      "switchyard-api",
						"status":    "Synced",
					},
				},
				"conditions": []any{
					map[string]any{"type": "ComparisonError", "message": "live state differs"},
				},
			},
		},
	}
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: fake.NewSimpleDynamicClient(runtime.NewScheme(), app)}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.apps.diff",
		DryRun:    true,
		Scope:     map[string]string{"namespace": "argocd"},
		Args:      map[string]string{"target": "monitoring"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/apps/diff", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "succeeded", resp.Status)
	assert.Equal(t, "ops.apps.diff", resp.Operation)

	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(1), data["count"])
	assert.Equal(t, float64(1), data["driftedCount"])
	assert.Equal(t, float64(1), data["driftedResources"])

	applications, ok := data["applications"].([]any)
	require.True(t, ok)
	require.Len(t, applications, 1)
	summary, ok := applications[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "OutOfSync", summary["syncStatus"])
	assert.Equal(t, "Degraded", summary["healthStatus"])
	assert.Equal(t, true, summary["drifted"])
	assert.Equal(t, float64(1), summary["driftedResources"])

	resources, ok := summary["resources"].([]any)
	require.True(t, ok)
	require.Len(t, resources, 2)
	driftedResource, ok := resources[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "Deployment", driftedResource["kind"])
	assert.Equal(t, true, driftedResource["drifted"])

	conditions, ok := summary["conditions"].([]any)
	require.True(t, ok)
	require.Len(t, conditions, 1)
	condition, ok := conditions[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "ComparisonError", condition["type"])
}

func TestHandleOpsAppsDiffReportsUnavailableWithoutDynamicClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{k8sClient: &k8sclient.Client{}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.apps.diff",
		DryRun:    true,
		Scope:     map[string]string{"namespace": "argocd"},
		Args:      map[string]string{"target": "monitoring"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/apps/diff", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "adapter_unconfigured", resp.Status)
	require.NotEmpty(t, resp.Warnings)
	assert.Contains(t, resp.Warnings[0], "dynamic client")
}

func TestHandleProviderOperationApplyRequiresReason(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	router := gin.New()
	router.POST("/v1/providers/:provider/:action", handler.HandleProviderOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "providers.github.rerun",
		DryRun:    false,
		Args:      map[string]string{"target": "25430873929"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/providers/github/rerun", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "reason is required")
}

func TestHandleProviderCloudflareTunnelsApplyDryRunRequiresProject(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	router := gin.New()
	router.POST("/v1/providers/:provider/:action", handler.HandleProviderOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "providers.cloudflare.tunnels-apply",
		DryRun:    true,
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/providers/cloudflare/tunnels-apply", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "invalid_request", resp.Status)
	assert.Equal(t, "providers.cloudflare.tunnels-apply", resp.Operation)
}

func TestHandleProviderCloudflareTunnelsApplyDryRunReportsUnconfiguredAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	router := gin.New()
	router.POST("/v1/providers/:provider/:action", handler.HandleProviderOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "providers.cloudflare.tunnels-apply",
		DryRun:    true,
		Scope:     map[string]string{"project": "example"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/providers/cloudflare/tunnels-apply", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "adapter_unconfigured", resp.Status)
	assert.Equal(t, "providers.cloudflare.tunnels-apply", resp.Operation)
	require.NotEmpty(t, resp.Warnings)
	assert.Contains(t, resp.Warnings[0], "tunnel routes service")
}

func TestHandleProviderCloudflareDNSApplyDryRunReportsUnconfiguredAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	router := gin.New()
	router.POST("/v1/providers/:provider/:action", handler.HandleProviderOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "providers.cloudflare.dns-apply",
		DryRun:    true,
		Args:      map[string]string{"target": "crm.phynd.app"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/providers/cloudflare/dns-apply", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "adapter_unconfigured", resp.Status)
	assert.Equal(t, "providers.cloudflare.dns-apply", resp.Operation)
	require.NotEmpty(t, resp.Warnings)
	assert.Contains(t, resp.Warnings[0], "cloudflare domain sync service")
}

func TestHandleProviderCloudflareDNSApplyReportsUnconfiguredAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	router := gin.New()
	router.POST("/v1/providers/:provider/:action", handler.HandleProviderOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "providers.cloudflare.dns-apply",
		DryRun:    false,
		Reason:    "provision PhyndCRM app host through Enclii",
		Args:      map[string]string{"target": "crm.phynd.app"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/providers/cloudflare/dns-apply", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "adapter_unconfigured", resp.Status)
	assert.Equal(t, "providers.cloudflare.dns-apply", resp.Operation)
	require.NotEmpty(t, resp.Warnings)
	assert.Contains(t, resp.Warnings[0], "cloudflare domain sync service")
}

func TestHandleOpsQuoteFlowVerifyReportsAuthAndMarketBlockers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	readyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"status": "ok"}))
	}))
	defer readyServer.Close()
	pricingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"status": "ok"}))
	}))
	defer pricingServer.Close()

	handler := &Handler{config: &config.Config{}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.quote-flow.verify",
		DryRun:    true,
		Scope:     map[string]string{"project": "tablaco"},
		Args: map[string]string{
			"agent":                   "selva",
			"require_market_verified": "true",
			"selva_worker_url":        readyServer.URL + "/health",
			"yantra_project_url":      readyServer.URL + "/projects/tablaco",
			"cotiza_import_url":       readyServer.URL + "/import/health",
			"forgesight_pricing_url":  pricingServer.URL + "/health",
		},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/quote-flow/verify", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "blocked_by_auth", resp.Status)
	assert.Equal(t, "ops.quote-flow.verify", resp.Operation)

	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "tablaco", data["project"])
	assert.Equal(t, "selva", data["agent"])
	checks, ok := data["checks"].([]any)
	require.True(t, ok)
	assertQuoteFlowCheckStatus(t, checks, "selva_worker_auth", "blocked_auth")
	assertQuoteFlowCheckStatus(t, checks, "forgesight_pricing_health", "market_data_unavailable")
}

func TestHandleProviderGitHubReadReportsUnconfiguredAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &Handler{}
	router := gin.New()
	router.POST("/v1/providers/:provider/:action", handler.HandleProviderOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "providers.github.runs",
		DryRun:    true,
		Args:      map[string]string{"target": "madfam-org/enclii"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/providers/github/runs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "adapter_unconfigured", resp.Status)
	assert.Contains(t, resp.Warnings[0], "github token")
}

func TestHandleProviderGitHubPackagesUsesRESTAdapter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldBaseURL := githubReadAPIBaseURL
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer gh-test-token", r.Header.Get("Authorization"))
		assert.Equal(t, "application/vnd.github+json", r.Header.Get("Accept"))
		switch r.URL.Path {
		case "/orgs/madfam-org/packages/container/switchyard-api", "/users/madfam-org/packages/container/switchyard-api":
			http.NotFound(w, r)
		case "/orgs/madfam-org/packages/container/enclii":
			require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"id":           42,
				"name":         "enclii",
				"package_type": "container",
				"visibility":   "public",
				"html_url":     "https://github.com/orgs/madfam-org/packages/container/package/enclii",
				"created_at":   "2026-05-01T00:00:00Z",
				"updated_at":   "2026-05-02T00:00:00Z",
				"owner":        map[string]any{"login": "madfam-org", "type": "Organization"},
				"repository":   map[string]any{"full_name": "madfam-org/enclii", "visibility": "public", "private": false},
			}))
		case "/orgs/madfam-org/packages/container/enclii/versions":
			assert.Equal(t, "20", r.URL.Query().Get("per_page"))
			require.NoError(t, json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":         101,
					"name":       "sha256:abc123",
					"created_at": "2026-05-02T00:00:00Z",
					"updated_at": "2026-05-03T00:00:00Z",
					"metadata":   map[string]any{"container": map[string]any{"tags": []any{"latest", "sha-abc123"}}},
				},
			}))
		default:
			t.Errorf("unexpected github path %s", r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	githubReadAPIBaseURL = server.URL
	defer func() { githubReadAPIBaseURL = oldBaseURL }()

	handler := &Handler{config: &config.Config{GitHubToken: "gh-test-token"}}
	router := gin.New()
	router.POST("/v1/providers/:provider/:action", handler.HandleProviderOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "providers.github.packages",
		DryRun:    true,
		Args:      map[string]string{"target": "madfam-org/enclii", "package": "switchyard-api"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/providers/github/packages", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "succeeded", resp.Status)
	assert.Equal(t, "providers.github.packages", resp.Operation)

	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "madfam-org/enclii", data["repository"])
	assert.Equal(t, "ghcr.io", data["registry"])
	assert.Equal(t, float64(1), data["count"])
	assert.Equal(t, float64(1), data["missingCount"])

	candidates, ok := data["candidates"].([]any)
	require.True(t, ok)
	require.Len(t, candidates, 2)
	assert.Equal(t, "switchyard-api", candidates[0])
	assert.Equal(t, "enclii", candidates[1])

	packages, ok := data["packages"].([]any)
	require.True(t, ok)
	require.Len(t, packages, 1)
	pkg, ok := packages[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "enclii", pkg["candidate"])
	assert.Equal(t, "org", pkg["scope"])
	assert.Equal(t, float64(1), pkg["versionCount"])

	metadata, ok := pkg["metadata"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "public", metadata["visibility"])
	assert.Equal(t, "enclii", metadata["name"])

	versions, ok := pkg["versions"].([]any)
	require.True(t, ok)
	require.Len(t, versions, 1)
	version, ok := versions[0].(map[string]any)
	require.True(t, ok)
	tags, ok := version["tags"].([]any)
	require.True(t, ok)
	assert.ElementsMatch(t, []any{"latest", "sha-abc123"}, tags)
}

func assertCapabilityStatus(t *testing.T, capabilities []operatorCapability, name, status string) {
	t.Helper()
	for _, capability := range capabilities {
		if capability.Name == name {
			assert.Equal(t, status, capability.Status)
			return
		}
	}
	t.Fatalf("capability %s not found", name)
}

func assertQuoteFlowCheckStatus(t *testing.T, checks []any, name, status string) {
	t.Helper()
	for _, raw := range checks {
		check, ok := raw.(map[string]any)
		require.True(t, ok)
		if check["name"] == name {
			assert.Equal(t, status, check["status"])
			return
		}
	}
	t.Fatalf("quote-flow check %s not found", name)
}

func TestHandleOpsStorageSettingsApplyDryRunReportsChanges(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setting := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "longhorn.io/v1beta1",
			"kind":       "Setting",
			"metadata": map[string]any{
				"name":      "guaranteed-engine-manager-cpu",
				"namespace": "longhorn-system",
			},
			"value": "12",
		},
	}
	dynClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), setting)
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dynClient}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.storage.settings-apply",
		DryRun:    true,
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/storage/settings-apply", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "ready_to_apply", resp.Status)
	assert.True(t, resp.DryRun)
}

// An apply without the reviewed plan_hash is the pre-2026-10-26 request shape
// (delete every detached volume). It is refused and deletes nothing; the
// eligible path is covered in operator_storage_prune_handlers_test.go.
func TestHandleOpsStoragePruneDetachedApplyWithoutPlanDeletesNothing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	detached := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "longhorn.io/v1beta2",
			"kind":       "Volume",
			"metadata": map[string]any{
				"name":      "orphan-pvc-abc",
				"namespace": "longhorn-system",
			},
			"status": map[string]any{"state": "detached"},
		},
	}
	dynClient := fake.NewSimpleDynamicClient(runtime.NewScheme(), detached)
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: dynClient}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.storage.prune-detached",
		DryRun:    false,
		Reason:    "Commercial GA O-4 orphan cleanup",
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/storage/prune-detached", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	_, err = dynClient.Resource(longhornVolumeGVR).Namespace("longhorn-system").Get(context.Background(), "orphan-pvc-abc", metav1.GetOptions{})
	require.NoError(t, err)
}

func TestHandleOpsAppsSyncSweepDryRunListsDriftedApps(t *testing.T) {
	gin.SetMode(gin.TestMode)
	synced := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "argoproj.io/v1alpha1",
			"kind":       "Application",
			"metadata":   map[string]any{"name": "enclii-infrastructure", "namespace": "argocd"},
			"status": map[string]any{
				"sync":   map[string]any{"status": "Synced"},
				"health": map[string]any{"status": "Healthy"},
			},
		},
	}
	drifted := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "argoproj.io/v1alpha1",
			"kind":       "Application",
			"metadata":   map[string]any{"name": "monitoring", "namespace": "argocd"},
			"status": map[string]any{
				"sync":   map[string]any{"status": "OutOfSync", "revision": "abc123"},
				"health": map[string]any{"status": "Healthy"},
			},
		},
	}
	excluded := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "argoproj.io/v1alpha1",
			"kind":       "Application",
			"metadata":   map[string]any{"name": "network-policies", "namespace": "argocd"},
			"status": map[string]any{
				"sync":   map[string]any{"status": "OutOfSync"},
				"health": map[string]any{"status": "Healthy"},
			},
		},
	}
	handler := &Handler{k8sClient: &k8sclient.Client{DynamicClient: fake.NewSimpleDynamicClient(runtime.NewScheme(), synced, drifted, excluded)}}
	router := gin.New()
	router.POST("/v1/ops/:domain/:action", handler.HandleOpsOperation)

	body, err := json.Marshal(operatorOperationRequest{
		Operation: "ops.apps.sync-sweep",
		DryRun:    true,
		Scope:     map[string]string{"namespace": "argocd"},
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/v1/ops/apps/sync-sweep", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var resp operatorOperationResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "ready_to_apply", resp.Status)
	data, ok := resp.Data.(map[string]any)
	require.True(t, ok)
	targets, ok := data["targets"].([]any)
	require.True(t, ok)
	require.Len(t, targets, 1)
	target, ok := targets[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "monitoring", target["name"])
}
