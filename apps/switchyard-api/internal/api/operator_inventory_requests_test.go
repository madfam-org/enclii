package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func inventoryRequestList(cpu, memory string) corev1.ResourceList {
	return corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse(cpu),
		corev1.ResourceMemory: resource.MustParse(memory),
	}
}

func TestInventoryEffectiveRequestsInitSidecarAndOverhead(t *testing.T) {
	always := corev1.ContainerRestartPolicyAlways
	pod := &corev1.Pod{Spec: corev1.PodSpec{
		Containers: []corev1.Container{
			{Name: "app", Resources: corev1.ResourceRequirements{Requests: inventoryRequestList("200m", "256Mi")}},
			{Name: "proxy", Resources: corev1.ResourceRequirements{Requests: inventoryRequestList("100m", "64Mi")}},
		},
		InitContainers: []corev1.Container{
			{Name: "first", Resources: corev1.ResourceRequirements{Requests: inventoryRequestList("520m", "50Mi")}},
			{Name: "sidecar", RestartPolicy: &always, Resources: corev1.ResourceRequirements{Requests: inventoryRequestList("100m", "32Mi")}},
			{Name: "prepare", Resources: corev1.ResourceRequirements{Requests: inventoryRequestList("500m", "128Mi")}},
		},
		Overhead: inventoryRequestList("15m", "8Mi"),
	}}
	// CPU peaks during prepare with the sidecar. Memory peaks during the app phase.
	require.Equal(t, &inventoryPodRequests{CPU: 615, Memory: 360 << 20}, inventoryEffectiveRequests(pod))

	// A per-pod CPU budget replaces only the CPU calculation, before overhead.
	pod.Spec.Resources = &corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}}
	require.Equal(t, &inventoryPodRequests{CPU: 1015, Memory: 360 << 20}, inventoryEffectiveRequests(pod))
}

func TestInventoryEffectiveRequestsResize(t *testing.T) {
	pod := &corev1.Pod{
		Spec: corev1.PodSpec{Containers: []corev1.Container{
			{Name: "app", Resources: corev1.ResourceRequirements{Requests: inventoryRequestList("300m", "64Mi")}},
		}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "app", AllocatedResources: inventoryRequestList("400m", "80Mi"),
			Resources: &corev1.ResourceRequirements{Requests: inventoryRequestList("200m", "128Mi")},
		}}},
	}
	require.Equal(t, &inventoryPodRequests{CPU: 400, Memory: 128 << 20}, inventoryEffectiveRequests(pod))
	pod.Spec.Resources = &corev1.ResourceRequirements{Requests: inventoryRequestList("1", "256Mi")}
	pod.Status.AllocatedResources = inventoryRequestList("900m", "384Mi")
	pod.Status.Resources = &corev1.ResourceRequirements{Requests: inventoryRequestList("800m", "320Mi")}
	require.Equal(t, &inventoryPodRequests{CPU: 1000, Memory: 384 << 20}, inventoryEffectiveRequests(pod))
	pod.Status.Conditions = []corev1.PodCondition{{
		Type: corev1.PodResizePending, Status: corev1.ConditionTrue, Reason: corev1.PodReasonInfeasible,
	}}
	require.Equal(t, &inventoryPodRequests{CPU: 900, Memory: 384 << 20}, inventoryEffectiveRequests(pod))
}

func TestInventoryEffectiveRequestsAllocatedClaim(t *testing.T) {
	memory := resource.MustParse("32Mi")
	pod := &corev1.Pod{
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}},
		Status: corev1.PodStatus{NodeAllocatableResourceClaimStatuses: []corev1.NodeAllocatableResourceClaimStatus{{
			ResourceClaimName: "device",
			Containers:        []string{"app"},
			Mapping:           []corev1.NodeAllocatableMappedResources{{Name: corev1.ResourceMemory, Quantity: &memory}},
		}}},
	}
	require.Equal(t, &inventoryPodRequests{Memory: 32 << 20}, inventoryEffectiveRequests(pod))
}

func TestInventoryEffectiveRequestsBounds(t *testing.T) {
	pod := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "worker"}}}}
	pod.Spec.Containers[0].Resources.Requests = inventoryRequestList("10000000000000000", "0")
	require.Nil(t, inventoryEffectiveRequests(pod))
	pod.Spec.Containers[0].Resources.Requests = inventoryRequestList("0", "10000000000000000000")
	require.Nil(t, inventoryEffectiveRequests(pod))
}

func TestInventoryTopologyRequestFieldsAndLegacyTotals(t *testing.T) {
	h, kube, _ := inventoryFixture()
	ctx := context.Background()
	_, err := kube.CoreV1().Nodes().Create(ctx, &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node-b"},
		Spec:       corev1.NodeSpec{Unschedulable: true},
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	pods := kube.CoreV1().Pods("tenant-a")
	running, err := pods.Get(ctx, "pod-a", metav1.GetOptions{})
	require.NoError(t, err)
	running.Spec.Overhead = inventoryRequestList("10m", "1Mi")
	_, err = pods.Update(ctx, running, metav1.UpdateOptions{})
	require.NoError(t, err)
	for _, p := range []corev1.Pod{
		{ObjectMeta: metav1.ObjectMeta{Name: "best-effort"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "worker"}}}},
		{ObjectMeta: metav1.ObjectMeta{Name: "incomplete"}},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "pending"},
			Spec: corev1.PodSpec{NodeName: "node-a", Containers: []corev1.Container{{
				Name: "app", Resources: corev1.ResourceRequirements{Requests: inventoryRequestList("110m", "16Mi")},
			}}},
			Status: corev1.PodStatus{Phase: corev1.PodPending},
		},
	} {
		_, err = pods.Create(ctx, &p, metav1.CreateOptions{})
		require.NoError(t, err)
	}
	kube.ClearActions()
	got, err := h.readInventoryTopology(ctx)
	require.NoError(t, err)
	var reads []string
	for _, action := range kube.Actions() {
		require.Equal(t, "list", action.GetVerb())
		reads = append(reads, action.GetResource().Resource)
	}
	require.ElementsMatch(t, []string{"nodes", "namespaces", "pods", "services", "deployments", "endpointslices"}, reads)
	require.Equal(t, inventoryUsed{CPU: 250, Memory: 128 << 20, Pods: 1}, got.Nodes[0].Used)
	require.Equal(t, int64(250), got.Totals.CPUUsed)
	require.Equal(t, int64(128<<20), got.Totals.MemoryUsed)

	encoded, err := json.Marshal(got)
	require.NoError(t, err)
	var wire struct {
		Nodes []struct {
			Unschedulable *bool `json:"unschedulable"`
		}
		Pods []struct {
			Name     string          `json:"name"`
			Requests json.RawMessage `json:"effective_requests"`
		}
	}
	require.NoError(t, json.Unmarshal(encoded, &wire))
	require.Len(t, wire.Nodes, 2)
	for i, want := range []bool{false, true} {
		require.NotNil(t, wire.Nodes[i].Unschedulable)
		require.Equal(t, want, *wire.Nodes[i].Unschedulable)
	}
	want := map[string]string{
		"pod-a":       `{"cpu_millicores":260,"memory_bytes":135266304}`,
		"pending":     `{"cpu_millicores":110,"memory_bytes":16777216}`,
		"completed":   `{"cpu_millicores":8000,"memory_bytes":0}`,
		"best-effort": `{"cpu_millicores":0,"memory_bytes":0}`,
		"incomplete":  `null`,
	}
	require.Len(t, wire.Pods, len(want))
	for _, pod := range wire.Pods {
		require.JSONEq(t, want[pod.Name], string(pod.Requests), pod.Name)
	}
}
