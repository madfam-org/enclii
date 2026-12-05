package januastage

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	admissionv1 "k8s.io/api/admissionregistration/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubeyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

func TestHeldAppProjectAdmissionManifest(t *testing.T) {
	const overlay = "../../../../infra/k8s/cross-namespace-rbac/"
	const manifest = "janua-appproject-admission.yaml"
	const reader = "switchyard-janua-appproject-admission-reader"
	const group = "admissionregistration.k8s.io"

	kustomization, err := os.ReadFile(overlay + "kustomization.yaml")
	require.NoError(t, err)
	var config struct {
		Resources []string `json:"resources"`
	}
	require.NoError(t, yaml.Unmarshal(kustomization, &config))
	require.Contains(t, config.Resources, manifest)

	body, err := os.ReadFile(overlay + manifest)
	require.NoError(t, err)
	decoder := kubeyaml.NewYAMLOrJSONDecoder(bytes.NewReader(body), 4096)
	var policy admissionv1.ValidatingAdmissionPolicy
	var binding admissionv1.ValidatingAdmissionPolicyBinding
	var role rbacv1.ClusterRole
	var roleBinding rbacv1.ClusterRoleBinding
	for _, target := range []any{&policy, &binding, &role, &roleBinding} {
		require.NoError(t, decoder.Decode(target))
	}
	var unexpected metav1.TypeMeta
	require.ErrorIs(t, decoder.Decode(&unexpected), io.EOF)

	wantPolicy, wantBinding := HeldAppProjectAdmission()
	require.Equal(t, *wantPolicy, policy)
	require.Equal(t, *wantBinding, binding)
	require.Equal(t, rbacv1.ClusterRole{
		TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "ClusterRole"},
		ObjectMeta: metav1.ObjectMeta{Name: reader},
		Rules: []rbacv1.PolicyRule{{
			APIGroups:     []string{group},
			Resources:     []string{"validatingadmissionpolicies", "validatingadmissionpolicybindings"},
			ResourceNames: []string{HeldAppProjectAdmissionName},
			Verbs:         []string{"get"},
		}},
	}, role)
	require.Equal(t, rbacv1.ClusterRoleBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "ClusterRoleBinding"},
		ObjectMeta: metav1.ObjectMeta{Name: reader},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: reader},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "switchyard-api", Namespace: "enclii"}},
	}, roleBinding)
}
