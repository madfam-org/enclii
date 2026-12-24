package api

import (
	"context"
	"errors"
	"net/http"
	"reflect"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastageretire"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
)

// proveHeldAppProjectAdmission runs before the first possible native write.
// Exact policy and binding reads identify the approved guard. The API must
// then reject both fixed negative probes under that guard and admit the
// reviewed object in server dry-run under the same client used for CREATE.
func (n januaInertNative) proveHeldAppProjectAdmission(ctx context.Context, target dynamic.ResourceInterface, object januastage.Object) error {
	if object.APIVersion != "argoproj.io/v1alpha1" || object.Kind != "AppProject" ||
		object.Namespace != "argocd" || object.Name != januastage.Application || object.Body == nil {
		return januastage.ErrRefused
	}

	if err := n.observeHeldAppProjectAdmission(ctx); err != nil {
		return err
	}

	dryRun := metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}, FieldManager: januastage.Manager, FieldValidation: metav1.FieldValidationStrict}
	wrongName := object.Body.DeepCopy()
	wrongName.SetName("janua-staging-unapproved")
	wrongSpec := object.Body.DeepCopy()
	if err := unstructured.SetNestedField(wrongSpec.Object, "Invalid held AppProject admission probe", "spec", "description"); err != nil {
		return januastage.ErrRefused
	}
	for _, probe := range []*unstructured.Unstructured{wrongName, wrongSpec} {
		_, err := target.Create(ctx, probe, dryRun)
		if !heldAppProjectAdmissionDenied(err) {
			return januastage.ErrRefused
		}
	}
	observed, err := target.Create(ctx, object.Body.DeepCopy(), dryRun)
	if err != nil || !januastage.ProjectionMatches(object, observed) {
		return januastage.ErrRefused
	}
	return nil
}

// observeHeldAppProjectAdmission reads the exact installed guard. A plan
// reports this observation. Apply repeats it before preparation and creation.
func (n januaInertNative) observeHeldAppProjectAdmission(ctx context.Context) error {
	if observed := n.readHeldAppProjectAdmission(ctx); !observed.PolicyRead || !observed.BindingRead {
		return januastage.ErrRefused
	}
	return nil
}

// readHeldAppProjectAdmission reports each part of the guard separately. A
// part is read only when present, not deleting and equal to the reviewed spec.
func (n januaInertNative) readHeldAppProjectAdmission(ctx context.Context) januastageretire.AdmissionEvidence {
	var observed januastageretire.AdmissionEvidence
	admission := n.h.k8sClient.Kube().AdmissionregistrationV1()
	wantPolicy, wantBinding := januastage.HeldAppProjectAdmission()
	policy, err := admission.ValidatingAdmissionPolicies().Get(ctx, wantPolicy.Name, metav1.GetOptions{})
	if err == nil && policy.UID != "" && policy.DeletionTimestamp == nil &&
		policy.Generation != 0 && policy.Status.ObservedGeneration == policy.Generation &&
		policy.Status.TypeChecking != nil && len(policy.Status.TypeChecking.ExpressionWarnings) == 0 &&
		reflect.DeepEqual(policy.Spec, wantPolicy.Spec) {
		observed.PolicyRead, observed.PolicyUID, observed.PolicyGeneration = true, string(policy.UID), policy.Generation
	}
	binding, err := admission.ValidatingAdmissionPolicyBindings().Get(ctx, wantBinding.Name, metav1.GetOptions{})
	if err == nil && binding.UID != "" && binding.DeletionTimestamp == nil && reflect.DeepEqual(binding.Spec, wantBinding.Spec) {
		observed.BindingRead, observed.BindingUID, observed.BindingGeneration = true, string(binding.UID), binding.Generation
	}
	return observed
}

func heldAppProjectAdmissionDenied(err error) bool {
	var status *apierrors.StatusError
	if !errors.As(err, &status) || status.ErrStatus.Code != http.StatusUnprocessableEntity ||
		status.ErrStatus.Reason != metav1.StatusReasonInvalid || status.ErrStatus.Details == nil {
		return false
	}
	want := januastage.HeldAppProjectAdmissionDenial()
	for _, cause := range status.ErrStatus.Details.Causes {
		if cause.Message == want {
			return true
		}
	}
	return false
}
