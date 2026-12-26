package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestPolicyExceptionReadVersions(t *testing.T) {
	v2 := schema.GroupVersionResource{Group: "kyverno.io", Version: "v2", Resource: "policyexceptions"}
	beta := v2
	beta.Version = "v2beta1"
	noAPI := &apierrors.StatusError{ErrStatus: metav1.Status{
		Code: http.StatusNotFound, Reason: metav1.StatusReasonNotFound,
		Message: "the server could not find the requested resource",
	}}
	const name = "test-exception"
	for _, tc := range []struct {
		name, target   string
		v2err, betaErr error
		versions       []string
		want           string
	}{
		{"stable list", "", nil, nil, []string{"v2"}, "succeeded"},
		{"stable get", name, nil, nil, []string{"v2"}, "succeeded"},
		{"legacy list", "", noAPI, nil, []string{"v2", "v2beta1"}, "succeeded"},
		{"legacy get", name, noAPI, nil, []string{"v2", "v2beta1"}, "succeeded"},
		{"missing object", name, apierrors.NewNotFound(v2.GroupResource(), name), nil, []string{"v2"}, "failed"},
		{"denied", "", apierrors.NewForbidden(v2.GroupResource(), "", nil), nil, []string{"v2"}, "failed"},
		{"timeout", name, context.DeadlineExceeded, nil, []string{"v2"}, "failed"},
		{"neither served", "", noAPI, noAPI, []string{"v2", "v2beta1"}, "failed"},
		{"legacy denied", name, noAPI, apierrors.NewForbidden(beta.GroupResource(), name, nil), []string{"v2", "v2beta1"}, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
				v2: "PolicyExceptionList", beta: "PolicyExceptionList",
			})
			client.PrependReactor("*", "policyexceptions", func(a ktesting.Action) (bool, runtime.Object, error) {
				var err error
				switch a.GetResource() {
				case v2:
					err = tc.v2err
				case beta:
					err = tc.betaErr
				default:
					t.Fatal("unexpected policy exception API")
				}
				if err != nil {
					return true, nil, err
				}
				item := unstructured.Unstructured{Object: map[string]any{
					"apiVersion": a.GetResource().GroupVersion().String(), "kind": "PolicyException",
					"metadata": map[string]any{"namespace": "test-scope", "name": name},
					"spec":     map[string]any{"private": "not-returned"},
				}}
				if a.GetVerb() == "list" {
					return true, &unstructured.UnstructuredList{Items: []unstructured.Unstructured{item}}, nil
				}
				return true, &item, nil
			})
			h := &Handler{k8sClient: &k8sclient.Client{DynamicClient: client}}
			resp := h.handleOpsReadOperation(context.Background(), "policy", "exceptions", "ops.policy.exceptions", operatorOperationRequest{
				DryRun: true, Scope: map[string]string{"namespace": "test-scope"}, Args: map[string]string{"target": tc.target},
			})
			require.Equal(t, tc.want, resp.Status)
			require.Len(t, client.Actions(), len(tc.versions))
			for i, action := range client.Actions() {
				require.Equal(t, tc.versions[i], action.GetResource().Version)
				require.Equal(t, "test-scope", action.GetNamespace())
				if tc.target == "" {
					require.Equal(t, "list", action.GetVerb())
				} else {
					require.Equal(t, "get", action.GetVerb())
					require.Equal(t, tc.target, action.(ktesting.GetAction).GetName())
				}
			}
			if tc.want == "succeeded" {
				body, err := json.Marshal(resp.Data)
				require.NoError(t, err)
				require.Contains(t, string(body), name)
				require.NotContains(t, string(body), "not-returned")
			} else {
				require.Nil(t, resp.Data)
			}
		})
	}
}
