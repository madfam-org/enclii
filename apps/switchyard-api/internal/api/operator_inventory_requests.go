package api

import (
	"math"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	resourcehelper "k8s.io/component-helpers/resource"
)

type inventoryPodRequests struct {
	CPU    int64 `json:"cpu_millicores"`
	Memory int64 `json:"memory_bytes"`
}

// Resolve every pod independently of binding and phase. Consumers can count
// assigned nonterminal pods separately from demand still waiting for placement.
// The legacy node.used figures continue to sum running app containers only.
func inventoryEffectiveRequests(pod *corev1.Pod) *inventoryPodRequests {
	if len(pod.Spec.Containers) == 0 {
		return nil // An incomplete spec is different from a BestEffort pod.
	}

	// Kubernetes computes the per-resource peak across init stages and
	// concurrent sidecars, applies pod-level requests and includes overhead.
	// Use observed resize and claim status from the existing pod list.
	reqs := resourcehelper.PodRequests(pod, resourcehelper.PodResourcesOptions{
		UseStatusResources: true,
		InPlacePodLevelResourcesVerticalScalingEnabled: pod.Status.Resources != nil,
		UseDRANodeAllocatableResourceClaimStatus:       len(pod.Status.NodeAllocatableResourceClaimStatuses) > 0,
	})
	cpu, memory := reqs.Cpu(), reqs.Memory()
	// Quantity.MilliValue and Value can silently overflow int64.
	if cpu.Sign() < 0 || memory.Sign() < 0 ||
		cpu.Cmp(*resource.NewMilliQuantity(math.MaxInt64, resource.DecimalSI)) > 0 ||
		memory.CmpInt64(math.MaxInt64) > 0 {
		return nil
	}
	return &inventoryPodRequests{CPU: cpu.MilliValue(), Memory: memory.Value()}
}
