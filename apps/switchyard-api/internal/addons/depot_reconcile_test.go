package addons

import (
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/depotidentity"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

func TestReadyDepotBindingLifecycle(t *testing.T) {
	ctx := context.Background()
	addon := testDataAPIAddon()
	api := testDataAPIRow(addon)
	api.Status = types.DataAPIStatusReady
	p, bootstraps := newTestProvisioner(appSecret(addon))
	name := DataAPIResourceName(addon)
	dep := p.buildMachineDeployment(addon, name, name+dataAPIDBSecretSuffix, api.JWTSecretName)
	dep.Spec.Template.Annotations = map[string]string{"example.org/retained": "yes"}
	dep.Spec.Template.Spec.Containers = append(dep.Spec.Template.Spec.Containers, corev1.Container{Name: "metrics"})
	deps := p.k8sClient.Kube().AppsV1().Deployments(addon.K8sNamespace)
	_, err := deps.Create(ctx, dep, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	candidates := func(want int) []*appsv1.Deployment {
		t.Helper()
		list, err := p.ChangedDepotDeployments(ctx)
		if err != nil || len(list) != want {
			t.Fatalf("changed deployments = %d, want %d, err = %v", len(list), want, err)
		}
		return list
	}
	refresh := func() *appsv1.Deployment {
		t.Helper()
		if err := p.ReconcileReadyDepot(ctx, candidates(1)[0], addon, api); err != nil {
			t.Fatal(err)
		}
		live, err := deps.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if live.Spec.Template.Annotations["example.org/retained"] != "yes" || live.Spec.Strategy.Type != appsv1.RollingUpdateDeploymentStrategyType || live.Spec.Strategy.RollingUpdate.MaxSurge.IntValue() != 0 || live.Spec.Strategy.RollingUpdate.MaxUnavailable.IntValue() != 1 {
			t.Fatal("lost pod metadata or overlapping rollout strategy")
		}
		containers := live.Spec.Template.Spec.Containers
		if containers[len(containers)-1].Name != "metrics" {
			t.Fatal("lost unrelated sidecar")
		}
		return live
	}
	candidates(0)
	id := addon.ID.String()
	binding := depotidentity.Binding{AddonID: id, ClientID: "jnc_fixtureclient", TenantID: addon.ProjectID.String()}
	p.depotIdentity = depotidentity.Config{Issuer: "https://identity.example.org", Image: "listener-test", Bindings: map[string]depotidentity.Binding{id: binding}}
	candidates(0)
	p.depotKeys = "first-public-keys"
	wrong := candidates(1)[0].DeepCopy()
	wrong.Labels[LabelProjectID] = "different-project"
	if p.ReconcileReadyDepot(ctx, wrong, addon, api) == nil || len(*bootstraps) != 0 {
		t.Fatal("cross-project deployment reached guard installation")
	}
	live := refresh()
	if len(live.Spec.Template.Spec.Containers) != 4 || live.Spec.Template.Annotations[depotBindingAnnotation] == "" {
		t.Fatal("missing bound containers or annotation")
	}
	if len(*bootstraps) != 1 || !strings.HasSuffix((*bootstraps)[0], depotMemberGuardSQL) {
		t.Fatal("expected only the member guard to be installed")
	}
	candidates(0)
	p.depotKeys = ""
	candidates(0)
	p.depotKeys = "rotated-public-keys"
	rotated := refresh()
	if rotated.Spec.Template.Annotations[depotReleaseAnnotation] == live.Spec.Template.Annotations[depotReleaseAnnotation] {
		t.Fatal("rotation did not update the release")
	}
	candidates(0)
	p.depotKeys = ""
	binding.TenantID = "another-tenant"
	p.depotIdentity.Bindings[id] = binding
	live = refresh()
	if len(live.Spec.Template.Spec.Containers) != 2 || len(*bootstraps) != 2 {
		t.Fatal("replacement must withdraw the old binding before installing the new one")
	}
	candidates(0)
	p.depotKeys = "rotated-public-keys"
	candidates(0)
	live.Status = appsv1.DeploymentStatus{ObservedGeneration: live.Generation, UpdatedReplicas: 1, AvailableReplicas: 1, Replicas: 1}
	if _, err := deps.UpdateStatus(ctx, live, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	refresh()
	delete(p.depotIdentity.Bindings, id)
	live = refresh()
	if live.Spec.Template.Annotations[depotBindingAnnotation] != "" || len(live.Spec.Template.Spec.Containers) != 2 || len(*bootstraps) != 3 {
		t.Fatal("removal must restore the machine-only workload without touching the database")
	}
	candidates(0)
}

func TestDepotSocketIsExclusiveAndWithdrawalPreservesInjectedMounts(t *testing.T) {
	volume := corev1.Volume{Name: depotSocketVolume}
	mount := []corev1.VolumeMount{{Name: depotSocketVolume, MountPath: "/fixture"}}
	pod := corev1.PodSpec{Volumes: []corev1.Volume{volume}, Containers: []corev1.Container{{Name: "depot-member-postgrest", VolumeMounts: mount}, {Name: "metrics", VolumeMounts: mount}}}
	if _, err := reconcileSocketVolumes(&pod, []corev1.Volume{volume}, true); err == nil {
		t.Fatal("member admission requires an exclusive socket")
	}
	if got, err := reconcileSocketVolumes(&pod, nil, false); err != nil || len(got) != 1 {
		t.Fatal("withdrawal must work when another container needs the volume")
	}
	pod.Containers = nil
	if _, err := reconcileSocketVolumes(&pod, []corev1.Volume{volume}, true); err == nil {
		t.Fatal("must not replace an unrelated claim on the reserved volume")
	}
}
