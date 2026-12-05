package januastage

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// HeldAppProjectAdmissionName identifies both parts of the separately managed
// native admission guard. Switchyard only observes them; it cannot install them.
const HeldAppProjectAdmissionName = "enclii-janua-held-appproject-create"

const heldAppProjectAdmissionMessage = "Switchyard can create only the exact held Janua AppProject"

const switchyardServiceAccount = "system:serviceaccount:enclii:switchyard-api"

// HeldAppProjectAdmission is the reviewable contract against which Switchyard
// verifies the installed policy and binding. It is not a GitOps resource.
func HeldAppProjectAdmission() (*admissionv1.ValidatingAdmissionPolicy, *admissionv1.ValidatingAdmissionPolicyBinding) {
	fail, exact, scope := admissionv1.Fail, admissionv1.Exact, admissionv1.NamespacedScope
	reason := metav1.StatusReasonInvalid
	policy := &admissionv1.ValidatingAdmissionPolicy{
		TypeMeta:   metav1.TypeMeta{APIVersion: admissionv1.SchemeGroupVersion.String(), Kind: "ValidatingAdmissionPolicy"},
		ObjectMeta: metav1.ObjectMeta{Name: HeldAppProjectAdmissionName},
		Spec: admissionv1.ValidatingAdmissionPolicySpec{
			FailurePolicy: &fail,
			MatchConstraints: &admissionv1.MatchResources{
				MatchPolicy: &exact, NamespaceSelector: &metav1.LabelSelector{}, ObjectSelector: &metav1.LabelSelector{},
				ResourceRules: []admissionv1.NamedRuleWithOperations{{
					RuleWithOperations: admissionv1.RuleWithOperations{
						Operations: []admissionv1.OperationType{admissionv1.Create},
						Rule: admissionv1.Rule{APIGroups: []string{"argoproj.io"}, APIVersions: []string{"*"},
							Resources: []string{"appprojects"}, Scope: &scope},
					},
				}},
			},
			MatchConditions: []admissionv1.MatchCondition{{
				Name: "switchyard", Expression: fmt.Sprintf("request.userInfo.username == %q", switchyardServiceAccount),
			}},
			Validations: []admissionv1.Validation{{
				Expression: fmt.Sprintf(`
request.namespace == "argocd" &&
request.resource.version == "v1alpha1" &&
object.metadata.namespace == "argocd" &&
object.metadata.name == %q &&
(!has(object.metadata.generateName) || object.metadata.generateName == "") &&
(!has(object.metadata.ownerReferences) || size(object.metadata.ownerReferences) == 0) &&
(!has(object.metadata.finalizers) || size(object.metadata.finalizers) == 0) &&
has(object.metadata.labels) &&
size(object.metadata.labels) == 3 &&
"enclii.dev/managed-by" in object.metadata.labels &&
object.metadata.labels["enclii.dev/managed-by"] == %q &&
"enclii.dev/project" in object.metadata.labels &&
object.metadata.labels["enclii.dev/project"] != "00000000-0000-0000-0000-000000000000" &&
object.metadata.labels["enclii.dev/project"].matches("^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$") &&
"enclii.dev/inert-operation" in object.metadata.labels &&
object.metadata.labels["enclii.dev/inert-operation"] != "00000000-0000-0000-0000-000000000000" &&
object.metadata.labels["enclii.dev/inert-operation"].matches("^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$") &&
has(object.metadata.annotations) &&
size(object.metadata.annotations) == 2 &&
"enclii.dev/reconcile" in object.metadata.annotations &&
object.metadata.annotations["enclii.dev/reconcile"] == "disabled" &&
"enclii.dev/source-sha256" in object.metadata.annotations &&
object.metadata.annotations["enclii.dev/source-sha256"].matches("^[a-f0-9]{64}$") &&
dyn(object.spec) == %s`, Application, Manager, heldAppProjectCELSpec()),
				Message: heldAppProjectAdmissionMessage,
				Reason:  &reason,
			}},
		},
	}
	binding := &admissionv1.ValidatingAdmissionPolicyBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: admissionv1.SchemeGroupVersion.String(), Kind: "ValidatingAdmissionPolicyBinding"},
		ObjectMeta: metav1.ObjectMeta{Name: HeldAppProjectAdmissionName},
		Spec: admissionv1.ValidatingAdmissionPolicyBindingSpec{
			PolicyName:        HeldAppProjectAdmissionName,
			ValidationActions: []admissionv1.ValidationAction{admissionv1.Deny},
		},
	}
	return policy, binding
}

// HeldAppProjectAdmissionDenial is the precise admission cause expected for the
// fixed disallowed dry-run. Forbidden RBAC and evaluator failures are distinct.
func HeldAppProjectAdmissionDenial() string {
	return fmt.Sprintf("ValidatingAdmissionPolicy '%s' with binding '%s' denied request: %s",
		HeldAppProjectAdmissionName, HeldAppProjectAdmissionName, heldAppProjectAdmissionMessage)
}

// Dynamic map values preserve the heterogeneous types of the closed Argo spec.
func heldAppProjectCELSpec() string {
	spec := nativeArgoProject().Object["spec"].(map[string]any)
	fields := make([]string, 0, len(spec))
	for _, key := range slices.Sorted(maps.Keys(spec)) {
		encoded, _ := json.Marshal(spec[key])
		fields = append(fields, fmt.Sprintf("%q: dyn(%s)", key, encoded))
	}
	return "{" + strings.Join(fields, ", ") + "}"
}
