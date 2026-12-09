package addons

import (
	"context"
	"crypto/sha256"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

const (
	depotBindingAnnotation    = "enclii.dev/depot-identity-binding"
	depotWithdrawalAnnotation = "enclii.dev/depot-member-withdrawal"
	depotReleaseAnnotation    = "enclii.dev/depot-member-release"
)

func (p *DataAPIProvisioner) depotAnnotations(addonID string) (binding, release string) {
	b, ok := p.depotIdentity.Bindings[addonID]
	if !ok {
		return "", ""
	}
	// Keep the trust boundary distinct from rotating verifier material.
	binding = fmt.Sprintf("%x", sha256.Sum256([]byte(b.AddonID+"\n"+b.TenantID+"\n"+b.ClientID+"\n"+p.depotIdentity.Issuer)))
	release = fmt.Sprintf("%x", sha256.Sum256([]byte(p.depotIdentity.Image+"\n"+p.DepotKeyFingerprint()+"\n"+depotMemberGuardSQL)))
	return binding, release
}

func (p *DataAPIProvisioner) markDepotBinding(dep *appsv1.Deployment, addon *types.DatabaseAddon) {
	template := &dep.Spec.Template
	if template.Annotations == nil {
		template.Annotations = map[string]string{}
	}
	template.Annotations[depotBindingAnnotation], template.Annotations[depotReleaseAnnotation] = p.depotAnnotations(addon.ID.String())
}

type depotChange int

const (
	depotNoChange depotChange = iota
	depotRemove
	depotInstall
)

func (p *DataAPIProvisioner) readyDepotChange(dep *appsv1.Deployment) depotChange {
	binding, release := p.depotAnnotations(dep.Labels[LabelAddonID])
	seen := dep.Spec.Template.Annotations
	var gateway, memberBackend bool
	for _, c := range dep.Spec.Template.Spec.Containers {
		gateway = gateway || c.Name == "depot-identity"
		memberBackend = memberBackend || c.Name == "depot-member-postgrest"
	}
	wasBound := gateway || memberBackend || seen[depotBindingAnnotation] != ""
	if wasBound && (binding == "" || seen[depotBindingAnnotation] != binding || otherContainerMountsDepotSocket(&dep.Spec.Template.Spec)) {
		// Withdraw the previous trust boundary even if the new issuer is unreachable.
		return depotRemove
	}
	if binding != "" && seen[depotWithdrawalAnnotation] == "true" {
		status := dep.Status
		if dep.Spec.Replicas == nil || status.ObservedGeneration < dep.Generation ||
			status.UpdatedReplicas != *dep.Spec.Replicas || status.AvailableReplicas != *dep.Spec.Replicas || status.Replicas != *dep.Spec.Replicas {
			return depotNoChange
		}
	}
	if binding != "" && p.DepotKeyFingerprint() != "" && (!gateway || !memberBackend || seen[depotReleaseAnnotation] != release) {
		return depotInstall
	}
	return depotNoChange
}

// ChangedDepotDeployments returns only managed data APIs whose binding has
// changed, including previously enrolled addons removed from the configuration.
func (p *DataAPIProvisioner) ChangedDepotDeployments(ctx context.Context) ([]*appsv1.Deployment, error) {
	selector := labels.Set{LabelManagedBy: LabelManagedValue, "enclii.dev/kind": "data-api"}.AsSelector().String()
	deps, err := p.k8sClient.Kube().AppsV1().Deployments(metav1.NamespaceAll).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, err
	}
	var changed []*appsv1.Deployment
	for i := range deps.Items {
		if p.readyDepotChange(&deps.Items[i]) != depotNoChange {
			changed = append(changed, &deps.Items[i])
		}
	}
	return changed, nil
}

// ReconcileReadyDepot updates the existing workload using the observed resource
// version. A deleted or replaced Deployment must pass the identity checks again.
func (p *DataAPIProvisioner) ReconcileReadyDepot(ctx context.Context, dep *appsv1.Deployment, addon *types.DatabaseAddon, api *types.DataAPI) error {
	if api.Status != types.DataAPIStatusReady || addon.Status != types.DatabaseAddonStatusReady ||
		api.AddonID != addon.ID || api.ProjectID != addon.ProjectID ||
		dep.Name != DataAPIResourceName(addon) || dep.Namespace != addon.K8sNamespace ||
		dep.Labels[LabelAddonID] != addon.ID.String() || dep.Labels[LabelProjectID] != addon.ProjectID.String() ||
		dep.Labels[LabelManagedBy] != LabelManagedValue || dep.Labels["enclii.dev/kind"] != "data-api" {
		return fmt.Errorf("data API deployment does not match the ready addon")
	}
	change := p.readyDepotChange(dep)
	if change == depotNoChange {
		return nil
	}
	dbConnectionRef := dep.Name + dataAPIDBSecretSuffix
	desired := p.buildMachineDeployment(addon, dep.Name, dbConnectionRef, api.JWTSecretName)
	if change == depotInstall {
		if err := p.EnsureDepotMemberGuard(ctx, addon, api); err != nil {
			return err
		}
		desired = p.buildDeployment(addon, dep.Name, dbConnectionRef, api.JWTSecretName)
	}

	updated := dep.DeepCopy()
	template := &updated.Spec.Template
	containers := append([]corev1.Container(nil), desired.Spec.Template.Spec.Containers...)
	for _, c := range template.Spec.Containers {
		switch c.Name {
		case "postgrest", "depot-identity", "depot-member-postgrest":
		default:
			containers = append(containers, c)
		}
	}
	volumes, err := reconcileSocketVolumes(&template.Spec, desired.Spec.Template.Spec.Volumes, change == depotInstall)
	if err != nil {
		return err
	}
	template.Spec.Volumes = volumes
	template.Spec.Containers = containers
	template.Spec.AutomountServiceAccountToken = boolPtr(false)
	if change == depotInstall {
		delete(template.Annotations, depotWithdrawalAnnotation)
		p.markDepotBinding(updated, addon)
	} else {
		if template.Annotations == nil {
			template.Annotations = map[string]string{}
		}
		template.Annotations[depotWithdrawalAnnotation] = "true"
		delete(template.Annotations, depotBindingAnnotation)
		delete(template.Annotations, depotReleaseAnnotation)
	}
	// Use the supported single-replica strategy. Rebinding is a separate
	// operation after the withdrawal generation has become available.
	zero, one := intstr.FromInt32(0), intstr.FromInt32(1)
	updated.Spec.Strategy = appsv1.DeploymentStrategy{Type: appsv1.RollingUpdateDeploymentStrategyType,
		RollingUpdate: &appsv1.RollingUpdateDeployment{MaxSurge: &zero, MaxUnavailable: &one},
	}
	_, err = p.k8sClient.Kube().AppsV1().Deployments(dep.Namespace).Update(ctx, updated, metav1.UpdateOptions{})
	return err
}
