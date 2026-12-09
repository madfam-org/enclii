package addons

import (
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/depotidentity"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

// The existing Service and ingress policy keep targeting :3000. Only the
// listener is reachable there. PostgREST's probes traverse the same listener.
func attachDepotListener(dep *appsv1.Deployment, b depotidentity.Binding, cfg depotidentity.Config) {
	pod := &dep.Spec.Template.Spec
	postgrest := &pod.Containers[0]
	postgrest.Ports = nil
	postgrest.Env = append(postgrest.Env,
		corev1.EnvVar{Name: "PGRST_SERVER_HOST", Value: "127.0.0.1"},
		corev1.EnvVar{Name: "PGRST_SERVER_PORT", Value: "3001"},
	)
	pod.AutomountServiceAccountToken = boolPtr(false)
	pod.Containers = append(pod.Containers, corev1.Container{
		Name:    "depot-identity",
		Image:   cfg.Image,
		Command: []string{"/app/switchyard-api", "depot-identity"},
		Ports:   []corev1.ContainerPort{{ContainerPort: PostgRESTPort, Protocol: corev1.ProtocolTCP}},
		Env: []corev1.EnvVar{
			{Name: "DEPOT_ADDON_ID", Value: b.AddonID},
			{Name: "DEPOT_CLIENT_ID", Value: b.ClientID},
			{Name: "DEPOT_TENANT_ID", Value: b.TenantID},
			{Name: "DEPOT_ISSUER", Value: cfg.Issuer},
		},
		Resources: postgrest.Resources,
		SecurityContext: &corev1.SecurityContext{
			ReadOnlyRootFilesystem:   boolPtr(true),
			AllowPrivilegeEscalation: boolPtr(false),
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
	})
}
