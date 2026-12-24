package addons

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

func memAddon() *types.DatabaseAddon {
	a := cpuAddon()
	a.Config = types.DatabaseAddonConfig{CPU: "100m", Memory: "256Mi"}
	return a
}

// memCluster is a fixture standard-0 Cluster: 100m CPU and memory request ==
// limit. An empty value omits the key.
func memCluster(request, limit, phase string, mutate ...func(*unstructured.Unstructured)) *unstructured.Unstructured {
	u := cpuCluster("100m", "100m", phase)
	unstructured.RemoveNestedField(u.Object, "spec", "resources", "requests", "memory")
	unstructured.RemoveNestedField(u.Object, "spec", "resources", "limits", "memory")
	if request != "" {
		_ = unstructured.SetNestedField(u.Object, request, "spec", "resources", "requests", "memory")
	}
	if limit != "" {
		_ = unstructured.SetNestedField(u.Object, limit, "spec", "resources", "limits", "memory")
	}
	for _, m := range mutate {
		m(u)
	}
	return u
}

func TestPlanPostgresMemoryIsReadOnlyAndProposesRequestEqualToLimit(t *testing.T) {
	ctx := context.Background()
	dyn := cpuClient(memCluster("256Mi", "256Mi", cnpgHealthyPhase))
	plan, err := PlanPostgresMemory(ctx, dyn, memAddon(), "512Mi")
	require.NoError(t, err)
	require.Empty(t, plan.Blocked)
	require.False(t, plan.Done())
	require.Equal(t, "256Mi", plan.CurrentRequest)
	require.Equal(t, "256Mi", plan.CurrentLimit)
	require.Equal(t, "512Mi", plan.DesiredMemory)
	require.Equal(t, "256Mi", plan.DeclaredMemory, "the addon row's memory is reported, not changed")
	require.Contains(t, plan.Restart, "single instance")
	require.Len(t, plan.PlanHash, 64)
	again, err := PlanPostgresMemory(ctx, dyn, memAddon(), "512Mi")
	require.NoError(t, err)
	require.Equal(t, plan.PlanHash, again.PlanHash)
	other, err := PlanPostgresMemory(ctx, dyn, memAddon(), "1Gi")
	require.NoError(t, err)
	require.NotEqual(t, plan.PlanHash, other.PlanHash, "the hash covers the requested memory")
	require.Empty(t, writesIn(dyn.Actions()), "the plan only reads")
}

func TestApplyPostgresMemoryChangesTheMemoryAndNothingElse(t *testing.T) {
	ctx := context.Background()
	before := memCluster("256Mi", "256Mi", cnpgHealthyPhase)
	dyn := cpuClient(before.DeepCopy())
	plan, err := PlanPostgresMemory(ctx, dyn, memAddon(), "512Mi")
	require.NoError(t, err)

	res, err := ApplyPostgresMemory(ctx, dyn, memAddon(), "512Mi", plan.PlanHash)
	require.NoError(t, err)
	require.True(t, res.Patched)
	require.Equal(t, []string{"update clusters"}, writesIn(dyn.Actions()))

	after, err := dyn.Resource(cnpgGVR).Namespace(cpuNS).Get(ctx, "pg-fixture", metav1.GetOptions{})
	require.NoError(t, err)
	want := before.DeepCopy()
	require.NoError(t, unstructured.SetNestedField(want.Object, "512Mi", "spec", "resources", "requests", "memory"))
	require.NoError(t, unstructured.SetNestedField(want.Object, "512Mi", "spec", "resources", "limits", "memory"))
	require.Equal(t, want.Object["spec"], after.Object["spec"], "only memory moved; CPU and the rest are as they were")
	require.Equal(t, want.GetLabels(), after.GetLabels())

	// The exact retry finds the Cluster done and writes nothing.
	writes := len(writesIn(dyn.Actions()))
	again, err := ApplyPostgresMemory(ctx, dyn, memAddon(), "512Mi", plan.PlanHash)
	require.NoError(t, err)
	require.False(t, again.Patched)
	require.True(t, again.Plan.Done())
	require.Equal(t, "none: the Cluster already carries the desired memory", again.Plan.Restart)
	require.Len(t, writesIn(dyn.Actions()), writes)
}

func TestPostgresMemoryEquivalentQuantityIsAlreadyDone(t *testing.T) {
	dyn := cpuClient(memCluster("1Gi", "1Gi", "Waiting for the instances to become active"))
	plan, err := PlanPostgresMemory(context.Background(), dyn, memAddon(), "1024Mi")
	require.NoError(t, err)
	require.Empty(t, plan.Blocked, "converged but still rolling: done, not blocked")
	require.True(t, plan.Done())
	res, err := ApplyPostgresMemory(context.Background(), dyn, memAddon(), "1024Mi", "")
	require.NoError(t, err)
	require.False(t, res.Patched)
	require.Empty(t, writesIn(dyn.Actions()))
}

func TestPostgresMemorySetsTheLimitWhenOnlyARequestWasSet(t *testing.T) {
	ctx := context.Background()
	dyn := cpuClient(memCluster("256Mi", "", cnpgHealthyPhase))
	plan, err := PlanPostgresMemory(ctx, dyn, memAddon(), "512Mi")
	require.NoError(t, err)
	require.Empty(t, plan.Blocked)
	_, err = ApplyPostgresMemory(ctx, dyn, memAddon(), "512Mi", plan.PlanHash)
	require.NoError(t, err)
	after, err := dyn.Resource(cnpgGVR).Namespace(cpuNS).Get(ctx, "pg-fixture", metav1.GetOptions{})
	require.NoError(t, err)
	limit, _, _ := unstructured.NestedString(after.Object, "spec", "resources", "limits", "memory")
	require.Equal(t, "512Mi", limit)
}

func TestPostgresMemoryRefusesWhatItMustNotChange(t *testing.T) {
	foreign := func(u *unstructured.Unstructured) {
		u.SetLabels(map[string]string{LabelManagedBy: LabelManagedValue, LabelAddonID: uuid.NewString()})
	}
	for name, tc := range map[string]struct {
		cluster *unstructured.Unstructured
		desired string
		reason  string
	}{
		"another addon's cluster": {memCluster("256Mi", "256Mi", cnpgHealthyPhase, foreign), "512Mi", "not ours"},
		"not a quantity":          {memCluster("256Mi", "256Mi", cnpgHealthyPhase), "lots", "not a positive quantity"},
		"zero":                    {memCluster("256Mi", "256Mi", cnpgHealthyPhase), "0", "not a positive quantity"},
		"above the largest plan":  {memCluster("256Mi", "256Mi", cnpgHealthyPhase), "4Gi", "plan change"},
		"lowering":                {memCluster("1Gi", "1Gi", cnpgHealthyPhase), "512Mi", "only raises"},
		"below the limit":         {memCluster("256Mi", "1Gi", cnpgHealthyPhase), "512Mi", "only raises"},
		"invalid live value":      {memCluster("lots", "lots", cnpgHealthyPhase), "512Mi", "not a valid quantity"},
		"operator not managing":   {memCluster("256Mi", "256Mi", "Instance Status Extraction Error: HTTP communication issue"), "512Mi", "not managing cleanly"},
	} {
		dyn := cpuClient(tc.cluster)
		plan, err := PlanPostgresMemory(context.Background(), dyn, memAddon(), tc.desired)
		require.NoError(t, err, name)
		require.Contains(t, plan.Blocked, tc.reason, name)
		require.False(t, plan.Done(), name)
		require.Equal(t, "none: the apply is refused", plan.Restart, name)
		res, err := ApplyPostgresMemory(context.Background(), dyn, memAddon(), tc.desired, plan.PlanHash)
		require.ErrorIs(t, err, ErrMemoryBlocked, name)
		require.Nil(t, res, name)
		require.Empty(t, writesIn(dyn.Actions()), name+": a blocked apply writes nothing")
	}
	// The largest plan's memory itself is allowed.
	plan, err := PlanPostgresMemory(context.Background(), cpuClient(memCluster("256Mi", "256Mi", cnpgHealthyPhase)), memAddon(), MaxPostgresMemory)
	require.NoError(t, err)
	require.Empty(t, plan.Blocked)
}

func TestApplyPostgresMemoryRefusesAStaleOrMissingPlan(t *testing.T) {
	ctx := context.Background()
	dyn := cpuClient(memCluster("256Mi", "256Mi", cnpgHealthyPhase))
	plan, err := PlanPostgresMemory(ctx, dyn, memAddon(), "512Mi")
	require.NoError(t, err)
	for _, expected := range []string{"", "deadbeef"} {
		_, err := ApplyPostgresMemory(ctx, dyn, memAddon(), "512Mi", expected)
		require.ErrorIs(t, err, ErrMemoryPlanChanged, expected)
	}
	// A different value than the reviewed one is a different plan.
	_, err = ApplyPostgresMemory(ctx, dyn, memAddon(), "1Gi", plan.PlanHash)
	require.ErrorIs(t, err, ErrMemoryPlanChanged)
	// Someone edits the Cluster after the review: the hash moves.
	live, err := dyn.Resource(cnpgGVR).Namespace(cpuNS).Get(ctx, "pg-fixture", metav1.GetOptions{})
	require.NoError(t, err)
	live.SetResourceVersion("78")
	_, err = dyn.Resource(cnpgGVR).Namespace(cpuNS).Update(ctx, live, metav1.UpdateOptions{})
	require.NoError(t, err)
	_, err = ApplyPostgresMemory(ctx, dyn, memAddon(), "512Mi", plan.PlanHash)
	require.ErrorIs(t, err, ErrMemoryPlanChanged)
	require.Equal(t, []string{"update clusters"}, writesIn(dyn.Actions()), "only the fixture's own edit wrote")
}

func TestPlanPostgresMemoryRefusesWhatIsNotAProvisionedPostgres(t *testing.T) {
	dyn := cpuClient(memCluster("256Mi", "256Mi", cnpgHealthyPhase))
	for _, addon := range []*types.DatabaseAddon{
		nil,
		{Type: types.DatabaseAddonTypeRedis, K8sNamespace: cpuNS, K8sResourceName: "x"},
		{Type: types.DatabaseAddonTypePostgres, K8sNamespace: cpuNS},
	} {
		_, err := PlanPostgresMemory(context.Background(), dyn, addon, "512Mi")
		require.ErrorIs(t, err, ErrMemoryUnsupported)
	}
	_, err := PlanPostgresMemory(context.Background(), nil, memAddon(), "512Mi")
	require.Error(t, err)
}
