package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/checks"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
	"github.com/stretchr/testify/require"
	admissionv1 "k8s.io/api/admissionregistration/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	kubetesting "k8s.io/client-go/testing"
)

func TestJanuaAppProjectCreateRequiresExactActiveAdmission(t *testing.T) {
	var files []checks.ManifestFile
	for _, name := range []string{"api.yaml", "service.yaml", "secrets.yaml", "redis.yaml", "kustomization.yaml"} {
		body, err := os.ReadFile(filepath.Join("..", "januastage", "testdata", "v1", name))
		require.NoError(t, err)
		files = append(files, checks.ManifestFile{Path: name, Content: string(body)})
	}
	intent := types.NewJanuaStagingIntent()
	intent.ID, intent.ProjectID, intent.EnvironmentID, intent.RepositoryRegistrationID = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	intent.PlanSHA256 = strings.Repeat("a", 64)
	recorded := true
	intent.Recorded, intent.RecordedAt = &recorded, "2026-11-03T02:00:00Z"
	plan, err := januastage.BuildPlan(uuid.New(), intent, strings.Repeat("b", 40), "local-namespace", "local-baseline", files)
	require.NoError(t, err)
	object := plan.Objects[0]
	require.Equal(t, "AppProject", object.Kind, "the project must be guarded before the first native write")

	exactDenial := &apierrors.StatusError{ErrStatus: metav1.Status{
		Code: http.StatusUnprocessableEntity, Reason: metav1.StatusReasonInvalid,
		Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{{Message: januastage.HeldAppProjectAdmissionDenial()}}},
	}}
	unrelatedDenial := &apierrors.StatusError{ErrStatus: *exactDenial.ErrStatus.DeepCopy()}
	unrelatedDenial.ErrStatus.Details.Causes[0].Message = "other policy or evaluator refused"

	for _, tc := range []struct {
		name               string
		controls           func(p *admissionv1.ValidatingAdmissionPolicy, b *admissionv1.ValidatingAdmissionPolicyBinding) []runtime.Object
		admissionFailure   string
		readDenied         bool
		wantDry, wantWrite int
	}{
		{name: "missing native policy", controls: func(_ *admissionv1.ValidatingAdmissionPolicy, b *admissionv1.ValidatingAdmissionPolicyBinding) []runtime.Object {
			return []runtime.Object{b}
		}},
		{name: "missing native binding", controls: func(p *admissionv1.ValidatingAdmissionPolicy, _ *admissionv1.ValidatingAdmissionPolicyBinding) []runtime.Object {
			return []runtime.Object{p}
		}},
		{name: "unreadable native binding", readDenied: true},
		{name: "stale policy status", controls: func(p *admissionv1.ValidatingAdmissionPolicy, b *admissionv1.ValidatingAdmissionPolicyBinding) []runtime.Object {
			p.Status.ObservedGeneration--
			return []runtime.Object{p, b}
		}},
		{name: "evaluator warning", controls: func(p *admissionv1.ValidatingAdmissionPolicy, b *admissionv1.ValidatingAdmissionPolicyBinding) []runtime.Object {
			p.Status.TypeChecking.ExpressionWarnings = []admissionv1.ExpressionWarning{{Warning: "unknown type"}}
			return []runtime.Object{p, b}
		}},
		{name: "failure policy ignore", controls: func(p *admissionv1.ValidatingAdmissionPolicy, b *admissionv1.ValidatingAdmissionPolicyBinding) []runtime.Object {
			*p.Spec.FailurePolicy = admissionv1.Ignore
			return []runtime.Object{p, b}
		}},
		{name: "binding permits invalid creates", controls: func(p *admissionv1.ValidatingAdmissionPolicy, b *admissionv1.ValidatingAdmissionPolicyBinding) []runtime.Object {
			b.Spec.ValidationActions = []admissionv1.ValidationAction{admissionv1.Warn}
			return []runtime.Object{p, b}
		}},
		{name: "altered admitted shape", controls: func(p *admissionv1.ValidatingAdmissionPolicy, b *admissionv1.ValidatingAdmissionPolicyBinding) []runtime.Object {
			p.Spec.Validations[0].Expression = "true"
			return []runtime.Object{p, b}
		}},
		{name: "admission bypass permits negative dry-run", admissionFailure: "allowed-negative", wantDry: 1},
		{name: "other denial does not prove the guard", admissionFailure: "unrelated-denial", wantDry: 1},
		{name: "exact control denied", admissionFailure: "denied-positive", wantDry: 3},
		{name: "exact control mutated", admissionFailure: "mutated-positive", wantDry: 3},
		{name: "exact native policy and both controls", wantDry: 3, wantWrite: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy, binding := januastage.HeldAppProjectAdmission()
			policy.UID, policy.Generation, policy.Status.ObservedGeneration = "policy-fixture", 2, 2
			policy.Status.TypeChecking = &admissionv1.TypeChecking{}
			binding.UID = "binding-fixture"
			controls := []runtime.Object{policy, binding}
			if tc.controls != nil {
				controls = tc.controls(policy, binding)
			}
			kube := kubefake.NewSimpleClientset(controls...)
			if tc.readDenied {
				kube.PrependReactor("get", "validatingadmissionpolicybindings", func(a kubetesting.Action) (bool, runtime.Object, error) {
					return true, nil, apierrors.NewForbidden(a.GetResource().GroupResource(), binding.Name, januastage.ErrRefused)
				})
			}
			dynamic := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
			dryCalls, writeCalls := 0, 0
			dynamic.PrependReactor("create", "appprojects", func(a kubetesting.Action) (bool, runtime.Object, error) {
				action := a.(kubetesting.CreateActionImpl)
				body := action.GetObject().(*unstructured.Unstructured).DeepCopy()
				opts := action.GetCreateOptions()
				require.Equal(t, "argocd", action.GetNamespace())
				require.Equal(t, metav1.FieldValidationStrict, opts.FieldValidation)
				require.Equal(t, januastage.Manager, opts.FieldManager)
				if len(opts.DryRun) == 0 {
					writeCalls++
					require.Equal(t, object.Body, body)
					body.SetUID("server-create-uid")
					return true, body, nil
				}
				dryCalls++
				require.Equal(t, []string{metav1.DryRunAll}, opts.DryRun)
				switch dryCalls {
				case 1:
					require.Equal(t, "janua-staging-unapproved", body.GetName())
				case 2:
					require.Equal(t, object.Name, body.GetName())
					require.NotEqual(t, object.Body.Object["spec"], body.Object["spec"])
				case 3:
					require.Equal(t, object.Body, body)
				default:
					t.Fatalf("unexpected dry request %d", dryCalls)
				}
				if dryCalls < 3 {
					switch tc.admissionFailure {
					case "allowed-negative":
						return true, body, nil
					case "unrelated-denial":
						return true, nil, unrelatedDenial
					default:
						return true, nil, exactDenial
					}
				}
				if tc.admissionFailure == "denied-positive" {
					return true, nil, exactDenial
				}
				if tc.admissionFailure == "mutated-positive" {
					unstructured.RemoveNestedField(body.Object, "spec", "namespaceResourceBlacklist")
				}
				body.SetUID("non-durable-dry-run-uid")
				return true, body, nil
			})
			native := januaInertNative{h: &Handler{k8sClient: &k8s.Client{KubeClient: kube, DynamicClient: dynamic}}}
			require.Equal(t, gin.H{
				"schema":                          "enclii-janua-inert-materialization-plan-v1",
				"dry_run":                         true,
				"plan":                            plan,
				"held_appproject_admission_ready": tc.controls == nil && !tc.readDenied,
			}, native.dryRunReceipt(t.Context(), plan))
			require.Empty(t, dynamic.Actions(), "the operator dry run may not create admission probes")
			require.NotEmpty(t, kube.Actions())
			for _, action := range kube.Actions() {
				require.Equal(t, "get", action.GetVerb())
				require.Equal(t, januastage.HeldAppProjectAdmissionName, action.(kubetesting.GetAction).GetName())
			}
			kube.ClearActions()

			created, err := native.Create(t.Context(), object)
			if tc.wantWrite > 0 {
				require.NoError(t, err)
				require.EqualValues(t, "server-create-uid", created.GetUID())
			} else {
				require.ErrorIs(t, err, januastage.ErrRefused)
				require.Nil(t, created)
			}
			require.Equal(t, tc.wantDry, dryCalls)
			require.Equal(t, tc.wantWrite, writeCalls)
			require.NotEmpty(t, kube.Actions())
			for _, action := range kube.Actions() {
				require.Equal(t, "get", action.GetVerb())
				require.Equal(t, januastage.HeldAppProjectAdmissionName, action.(kubetesting.GetAction).GetName())
			}
		})
	}
}
