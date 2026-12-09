package addons

import (
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/depotidentity"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

const depotSocketVolume = "depot-member-socket"

// The existing Service and ingress policy keep targeting :3000. Only the
// listener is reachable there. PostgREST's probes traverse the same listener.
func attachDepotListener(dep *appsv1.Deployment, b depotidentity.Binding, cfg depotidentity.Config, publicJWKS, configName string) {
	pod := &dep.Spec.Template.Spec
	postgrest := &pod.Containers[0]
	postgrest.Ports = nil
	postgrest.Env = append(postgrest.Env,
		corev1.EnvVar{Name: "PGRST_SERVER_HOST", Value: "127.0.0.1"},
		corev1.EnvVar{Name: "PGRST_SERVER_PORT", Value: "3001"},
	)
	schemas := corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: configName}, Key: "PGRST_DB_SCHEMAS"}}
	pod.AutomountServiceAccountToken = boolPtr(false)
	pod.Volumes = append(pod.Volumes, corev1.Volume{Name: depotSocketVolume, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{Medium: corev1.StorageMediumMemory}}})
	uid := int64(65532)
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
			{Name: "DEPOT_SCHEMAS", ValueFrom: &schemas},
		},
		Resources:    postgrest.Resources,
		VolumeMounts: []corev1.VolumeMount{{Name: depotSocketVolume, MountPath: depotidentity.MemberSocketDir, ReadOnly: true}},
		SecurityContext: &corev1.SecurityContext{
			ReadOnlyRootFilesystem: boolPtr(true),
			RunAsUser:              &uid, RunAsGroup: &uid,
			AllowPrivilegeEscalation: boolPtr(false),
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
	})
	// The user listener verifies the original Janua signature independently.
	// It shares only the existing NOINHERIT database connection; it has no
	// machine key, anonymous role, exposed port or tenant-overridable config.
	dbURI := pod.Containers[0].Env[0]
	reader := corev1.Container{
		Name: "depot-member-postgrest", Image: PostgRESTImage,
		Env: []corev1.EnvVar{
			dbURI,
			{Name: "PGRST_DB_SCHEMAS", ValueFrom: &schemas},
			{Name: "PGRST_DB_CONFIG", Value: "false"},
			{Name: "PGRST_DB_PRE_REQUEST", Value: "enclii_depot_guard.member_read"},
			{Name: "PGRST_DB_POOL", Value: "1"},
			{Name: "PGRST_DB_MAX_ROWS", Value: "100"},
			{Name: "PGRST_JWT_AUD", Value: b.Audience()},
			{Name: "PGRST_JWT_SECRET", Value: publicJWKS},
			{Name: "PGRST_SERVER_UNIX_SOCKET", Value: depotidentity.MemberSocket},
			{Name: "PGRST_SERVER_UNIX_SOCKET_MODE", Value: "600"},
		},
		Resources:       postgrest.Resources,
		SecurityContext: pod.Containers[1].SecurityContext.DeepCopy(),
		VolumeMounts:    []corev1.VolumeMount{{Name: depotSocketVolume, MountPath: depotidentity.MemberSocketDir}},
	}
	pod.Containers = append(pod.Containers, reader)
}
