package addons

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
)

// ---------------------------------------------------------------------------
// Existing clusters: ops.addons.memory
//
// A managed-Postgres instance runs its base backups (barman-cloud-backup) in
// the postgres container itself, so the backup shares the database's memory
// limit. On a standard-0 addon (256Mi) an idle instance already uses most of
// it, and the nightly backup is OOMKilled: the Backup fails with «instance
// manager was restarted during backup» and nothing is ever written to the
// object store, while WAL archiving keeps working (one production addon,
// 2026-11-12 to 2026-12-17: 41 failed Backups in a row).
//
// Enclii has no plan change (addon.plan.changed has no producer), and no
// sweep rewrites resources, because a CNPG resources change restarts the
// instance. So raising the memory of one Cluster is an operator action, one
// Cluster per apply, at a time the operator chooses:
//
//   - the plan reads the live Cluster and proposes requests.memory ==
//     limits.memory == the operator's value. Memory keeps request == limit,
//     as at provisioning, so the kubelet never ranks an addon for eviction;
//   - it only raises: a value below the current memory is blocked, because
//     lowering a live database's memory is how it gets OOMKilled;
//   - the apply carries the reviewed plan hash (which covers the value) and
//     the Cluster's resourceVersion, so a Cluster changed since the plan, or
//     a different value, is refused.
//
// It writes the Cluster only. The addon row keeps its plan and its declared
// config.memory (reported as declared_memory), so usage metering is unchanged
// until a plan change exists to move both together.
// ---------------------------------------------------------------------------

// MaxPostgresMemory is the most this operation sets: the memory of the
// largest plan (standard-2). More than that is a different plan, not a fix.
const MaxPostgresMemory = "2Gi"

var (
	// ErrMemoryUnsupported: not a provisioned managed-Postgres addon.
	ErrMemoryUnsupported = errors.New("the memory change applies only to a provisioned managed-Postgres addon")
	// ErrMemoryPlanChanged: the live Cluster (or the requested value) no
	// longer hashes to the reviewed plan; take a new dry-run.
	ErrMemoryPlanChanged = errors.New("the cluster or the requested memory changed since the reviewed plan; obtain a new dry-run")
	// ErrMemoryBlocked: the plan refuses this cluster; nothing changed.
	ErrMemoryBlocked = errors.New("the memory change is blocked for this cluster; nothing was changed")
)

// MemoryPlan is the deterministic plan for one Cluster. PlanHash covers every
// field, the requested memory included.
type MemoryPlan struct {
	AddonID               string `json:"addon_id"`
	Namespace             string `json:"namespace"`
	Cluster               string `json:"cluster"`
	ClusterUID            string `json:"cluster_uid"`
	ResourceVersion       string `json:"resource_version"`
	Phase                 string `json:"phase"`
	Instances             int64  `json:"instances"`
	PrimaryUpdateStrategy string `json:"primary_update_strategy"`
	Hibernated            bool   `json:"hibernated"`
	// DeclaredMemory is the addon row's config.memory (the plan's memory, or
	// an operator override recorded at creation). The apply does not change it.
	DeclaredMemory string `json:"declared_memory"`
	CurrentRequest string `json:"current_memory_request"`
	CurrentLimit   string `json:"current_memory_limit"`
	DesiredMemory  string `json:"desired_memory"`
	// Restart says what CNPG will do when the apply lands.
	Restart string `json:"restart"`
	// Blocked explains why the apply is refused (empty when it is not).
	Blocked  string `json:"blocked,omitempty"`
	PlanHash string `json:"plan_hash"`
}

// MemoryResult reports what the apply changed.
type MemoryResult struct {
	Plan    MemoryPlan `json:"plan"`
	Patched bool       `json:"patched"`
}

// Done reports whether the live Cluster already requests and is limited to
// the desired memory.
func (p MemoryPlan) Done() bool {
	return p.Blocked == "" && p.DesiredMemory != "" &&
		sameQuantity(p.CurrentRequest, p.DesiredMemory) && sameQuantity(p.CurrentLimit, p.DesiredMemory)
}

// PlanPostgresMemory reads the Cluster. It writes nothing. desired is the
// memory the operator asks for (request and limit), e.g. "512Mi".
func PlanPostgresMemory(ctx context.Context, dyn dynamic.Interface, addon *types.DatabaseAddon, desired string) (*MemoryPlan, error) {
	if addon == nil || addon.Type != types.DatabaseAddonTypePostgres || addon.K8sNamespace == "" || addon.K8sResourceName == "" {
		return nil, ErrMemoryUnsupported
	}
	if dyn == nil {
		return nil, fmt.Errorf("kubernetes client is unavailable")
	}
	ns, name := addon.K8sNamespace, addon.K8sResourceName
	cluster, err := dyn.Resource(cnpgGVR).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read CNPG cluster %s/%s: %w", ns, name, err)
	}
	plan := &MemoryPlan{
		AddonID: addon.ID.String(), Namespace: ns, Cluster: name,
		ClusterUID: string(cluster.GetUID()), ResourceVersion: cluster.GetResourceVersion(),
		Hibernated:     cluster.GetAnnotations()[CNPGHibernationAnnotation] == "on",
		DeclaredMemory: addon.Config.Memory,
	}
	plan.Phase, _, _ = unstructured.NestedString(cluster.Object, "status", "phase")
	plan.Instances, _, _ = unstructured.NestedInt64(cluster.Object, "spec", "instances")
	plan.PrimaryUpdateStrategy, _, _ = unstructured.NestedString(cluster.Object, "spec", "primaryUpdateStrategy")
	plan.CurrentRequest, _, _ = unstructured.NestedString(cluster.Object, "spec", "resources", "requests", "memory")
	plan.CurrentLimit, _, _ = unstructured.NestedString(cluster.Object, "spec", "resources", "limits", "memory")

	want, wantErr := resource.ParseQuantity(desired)
	if wantErr == nil {
		plan.DesiredMemory = want.String()
	} else {
		plan.DesiredMemory = desired
	}
	switch {
	case !managedForAddon(cluster, addon):
		plan.Blocked = "the Cluster does not carry Enclii's labels for this addon; it is not ours to change"
	case wantErr != nil || want.Sign() <= 0:
		plan.Blocked = fmt.Sprintf("the requested memory %q is not a positive quantity", desired)
	case want.Cmp(resource.MustParse(MaxPostgresMemory)) > 0:
		plan.Blocked = fmt.Sprintf("the requested memory %s is above %s, the largest plan's memory; that is a plan change, not this operation", plan.DesiredMemory, MaxPostgresMemory)
	case !validMemory(plan.CurrentRequest) || !validMemory(plan.CurrentLimit):
		plan.Blocked = fmt.Sprintf("the Cluster's memory (request %q, limit %q) is not a valid quantity", plan.CurrentRequest, plan.CurrentLimit)
	case below(want, plan.CurrentRequest) || below(want, plan.CurrentLimit):
		plan.Blocked = fmt.Sprintf("the requested memory %s is below the Cluster's current memory (request %q, limit %q): this operation only raises, because lowering a live database's memory is how it gets OOMKilled", plan.DesiredMemory, plan.CurrentRequest, plan.CurrentLimit)
	case !plan.Done() && !plan.Hibernated && plan.Phase != cnpgHealthyPhase:
		// Only a change needs a healthy cluster: one already at the desired
		// memory is done even while CNPG is still rolling it.
		plan.Blocked = fmt.Sprintf("CNPG reports «%s», not «%s»: a resources change would start a rolling update on a cluster the operator is not managing cleanly. Plan again once it is healthy", plan.Phase, cnpgHealthyPhase)
	}
	plan.Restart = resourcesRestart(plan.Blocked != "", plan.Done(), plan.Hibernated, plan.PrimaryUpdateStrategy, plan.Instances, "memory")
	plan.PlanHash = memoryPlanHash(*plan)
	return plan, nil
}

func memoryPlanHash(p MemoryPlan) string {
	p.PlanHash = ""
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ApplyPostgresMemory re-plans with the same desired value, refuses a blocked
// cluster or one whose live plan no longer hashes to expectedPlan, then writes
// spec.resources.{requests,limits}.memory with an Update that carries the
// reviewed resourceVersion. A plan that is already Done returns without
// writing, so an exact retry is safe.
func ApplyPostgresMemory(ctx context.Context, dyn dynamic.Interface, addon *types.DatabaseAddon, desired, expectedPlan string) (*MemoryResult, error) {
	plan, err := PlanPostgresMemory(ctx, dyn, addon, desired)
	if err != nil {
		return nil, err
	}
	result := &MemoryResult{Plan: *plan}
	if plan.Blocked != "" {
		return nil, fmt.Errorf("%w: %s", ErrMemoryBlocked, plan.Blocked)
	}
	if plan.Done() {
		return result, nil
	}
	if expectedPlan == "" || expectedPlan != plan.PlanHash {
		return nil, ErrMemoryPlanChanged
	}
	cluster, err := dyn.Resource(cnpgGVR).Namespace(plan.Namespace).Get(ctx, plan.Cluster, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("re-read CNPG cluster: %w", err)
	}
	if string(cluster.GetUID()) != plan.ClusterUID || cluster.GetResourceVersion() != plan.ResourceVersion {
		return nil, ErrMemoryPlanChanged
	}
	if err := unstructured.SetNestedField(cluster.Object, plan.DesiredMemory, "spec", "resources", "requests", "memory"); err != nil {
		return nil, fmt.Errorf("set memory request: %w", err)
	}
	if err := unstructured.SetNestedField(cluster.Object, plan.DesiredMemory, "spec", "resources", "limits", "memory"); err != nil {
		return nil, fmt.Errorf("set memory limit: %w", err)
	}
	if _, err := dyn.Resource(cnpgGVR).Namespace(plan.Namespace).Update(ctx, cluster, metav1.UpdateOptions{FieldManager: "enclii-addon-memory"}); err != nil {
		return nil, fmt.Errorf("update CNPG cluster (nothing changed): %w", err)
	}
	result.Patched = true
	return result, nil
}

// validMemory accepts an unset value (the namespace default applies) or a
// valid quantity.
func validMemory(value string) bool {
	return value == "" || validQuantity(value)
}

// below reports whether want is smaller than a set current value.
func below(want resource.Quantity, current string) bool {
	if current == "" {
		return false
	}
	q, err := resource.ParseQuantity(current)
	return err == nil && want.Cmp(q) < 0
}
