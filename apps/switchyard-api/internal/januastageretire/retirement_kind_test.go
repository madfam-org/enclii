//go:build janua_retirement_lab

package januastageretire

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/januastage"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

var (
	labNamespaces = schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}
	labPolicies   = schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies"}
)

type labCluster struct {
	dynamic.Interface
	parents  map[Coordinate]types.UID
	children map[types.UID]drillTarget
}

// This proof only runs in the integration job's throwaway cluster. Never
// consult a default context, accept an address argument, use a credential
// plugin, follow a proxy or reuse a namespace. The job destroys the cluster.
func newLabCluster(t *testing.T) *labCluster {
	t.Helper()
	require.Equal(t, "true", os.Getenv("GITHUB_ACTIONS"))
	require.Equal(t, "github-hosted", os.Getenv("ENCLII_LAB_RUNNER"))
	raw, err := exec.CommandContext(t.Context(), "kind", "get", "kubeconfig", "--name", "enclii-test").Output()
	require.NoError(t, err)
	config, err := clientcmd.Load(raw)
	require.True(t, err == nil && config.CurrentContext == "kind-enclii-test")
	current := config.Contexts[config.CurrentContext]
	require.True(t, current != nil)
	cluster, auth := config.Clusters[current.Cluster], config.AuthInfos[current.AuthInfo]
	require.True(t, cluster != nil && auth != nil && !cluster.InsecureSkipTLSVerify && cluster.ProxyURL == "" && auth.Exec == nil && auth.AuthProvider == nil)
	endpoint, err := url.Parse(cluster.Server)
	require.True(t, err == nil && endpoint.Scheme == "https" && endpoint.Hostname() == "127.0.0.1" && endpoint.Port() != "" && endpoint.User == nil && endpoint.Path == "" && endpoint.RawQuery == "")
	require.True(t, len(cluster.CertificateAuthorityData) > 0 && len(auth.ClientCertificateData) > 0 && len(auth.ClientKeyData) > 0)
	cfg := &rest.Config{Host: endpoint.String(), Timeout: 5 * time.Second, QPS: 60, Burst: 80,
		Proxy:           func(*http.Request) (*url.URL, error) { return nil, nil },
		TLSClientConfig: rest.TLSClientConfig{CAData: cluster.CertificateAuthorityData, CertData: auth.ClientCertificateData, KeyData: auth.ClientKeyData}}
	transport, err := rest.HTTPClientFor(cfg)
	require.NoError(t, err)
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client, err := dynamic.NewForConfigAndClient(cfg, transport)
	require.NoError(t, err)
	nodes, err := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "nodes"}).List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Len(t, nodes.Items, 1)
	require.Equal(t, "enclii-test-control-plane", nodes.Items[0].GetName())
	return &labCluster{client, map[Coordinate]types.UID{}, map[types.UID]drillTarget{}}
}

func (l *labCluster) Get(ctx context.Context, g schema.GroupVersionResource, ns, name string) (*unstructured.Unstructured, error) {
	return l.Resource(g).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
}
func (l *labCluster) List(ctx context.Context, g schema.GroupVersionResource, ns string) (*unstructured.UnstructuredList, error) {
	return l.Resource(g).Namespace(ns).List(ctx, metav1.ListOptions{})
}

func (l *labCluster) seed(t *testing.T, d *drillFixture) {
	t.Helper()
	ctx := t.Context()
	marker := uuid.NewString()
	for _, name := range []string{"argocd", januastage.Namespace} {
		namespace, err := l.Resource(labNamespaces).Create(ctx, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name, "labels": map[string]any{"enclii.dev/fixture": marker}},
		}}, metav1.CreateOptions{})
		require.NoError(t, err)
		if name == januastage.Namespace {
			d.plan.NamespaceUID = string(namespace.GetUID())
		}
	}
	policy, err := l.Resource(labPolicies).Namespace(januastage.Namespace).Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy",
		"metadata": map[string]any{"name": "lab-deny", "labels": map[string]any{"enclii.dev/fixture": marker}},
		"spec":     map[string]any{"podSelector": map[string]any{}, "policyTypes": []any{"Ingress", "Egress"}},
	}}, metav1.CreateOptions{})
	require.NoError(t, err)
	d.plan.BaselineUID = string(policy.GetUID())
	d.plan.SHA256 = ""
	d.plan.SHA256 = januastage.Digest(d.plan)
	d.in.Namespace.UID = d.plan.NamespaceUID
	d.in.Namespace.BaselineUID = d.plan.BaselineUID
	d.in.Operation = d.load(t)
	// Argo is deliberately absent. Two schema-preserving CRDs exercise native
	// storage and deletion, with no GitOps controller to run a reconciliation.
	definitions := l.Resource(schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"})
	for _, c := range []Coordinate{Order()[0], Order()[5]} {
		name := c.Resource.Resource + "." + c.Resource.Group
		_, err := definitions.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": map[string]any{"name": name},
			"spec": map[string]any{"group": c.Resource.Group, "scope": "Namespaced",
				"names": map[string]any{"plural": c.Resource.Resource, "kind": c.Kind},
				"versions": []any{map[string]any{"name": c.Resource.Version, "served": true, "storage": true,
					"schema": map[string]any{"openAPIV3Schema": map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}}}}},
		}}, metav1.CreateOptions{})
		require.NoError(t, err)
		require.NoError(t, wait.PollUntilContextTimeout(ctx, 200*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
			_, err := l.List(ctx, c.Resource, c.Namespace)
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			return err == nil, err
		}))
	}
	for _, c := range Order() {
		body := plannedObject(d.plan, c).Body.DeepCopy()
		if c.Resource == DeploymentsResource {
			replicas, present, err := unstructured.NestedInt64(body.Object, "spec", "replicas")
			require.True(t, err == nil && present && replicas == 0)
		}
		object, err := l.Resource(c.Resource).Namespace(c.Namespace).Create(ctx, body, metav1.CreateOptions{})
		require.NoError(t, err)
		l.parents[c] = object.GetUID()
	}
	d.flow.reader = l
	// Wait for the two Service and two Deployment controllers to settle.
	var previous string
	var preview Result
	err = wait.PollUntilContextTimeout(ctx, time.Second, time.Minute, true, func(ctx context.Context) (bool, error) {
		preview = Preflight(ctx, d.in, l)
		children, err := drillChildren(readAll(ctx, l))
		if !preview.Ready || err != nil {
			previous = ""
			return false, nil
		}
		if previous != preview.Fingerprint {
			previous = preview.Fingerprint
			return false, nil
		}
		for i, child := range children {
			c := Coordinate{child.GetKind(), child.GetNamespace(), child.GetName(), childResource(Order()[i])}
			l.children[child.GetUID()] = drillObject(c, child)
		}
		return true, nil
	})
	if err != nil {
		for _, row := range preview.Rows {
			t.Logf("%s %s %v", row.Kind, row.Observation, row.Blockers)
		}
		t.Fatal("native preflight did not stabilize with four idle children")
	}
	require.Len(t, l.children, 4)
}

// Exercise the API server's UID and resourceVersion checks against an
// object created above. Both invalid attempts must leave its UID intact.
func (l *labCluster) proveConflict(t *testing.T) {
	c := Order()[0]
	ctx := t.Context()
	parent, err := l.Get(ctx, c.Resource, c.Namespace, c.Name)
	require.NoError(t, err)
	require.Equal(t, l.parents[c], parent.GetUID())
	wrong := types.UID(uuid.NewString())
	version := "0"
	uid, rv := parent.GetUID(), parent.GetResourceVersion()
	orphan := metav1.DeletePropagationOrphan
	for _, pre := range []metav1.Preconditions{{UID: &wrong, ResourceVersion: &rv}, {UID: &uid, ResourceVersion: &version}} {
		err := l.Resource(c.Resource).Namespace(c.Namespace).Delete(ctx, c.Name, metav1.DeleteOptions{Preconditions: &pre, PropagationPolicy: &orphan})
		require.True(t, apierrors.IsConflict(err), "expected precondition conflict, got %v", err)
		still, err := l.Get(ctx, c.Resource, c.Namespace, c.Name)
		require.NoError(t, err)
		require.Equal(t, uid, still.GetUID())
		require.Nil(t, still.GetDeletionTimestamp())
	}
}

func (l *labCluster) childReview(target drillTarget) bool {
	old, ok := l.children[target.UID]
	return ok && old.Coordinate == target.Coordinate && old.Version != target.Version && target.Version != ""
}

func (l *labCluster) remove(ctx context.Context, target drillTarget, opts metav1.DeleteOptions) error {
	pre := opts.Preconditions
	if (l.parents[target.Coordinate] != target.UID && !l.childReview(target)) ||
		pre == nil || pre.UID == nil || pre.ResourceVersion == nil || *pre.UID != target.UID || *pre.ResourceVersion != target.Version ||
		target.UID == "" || target.Version == "" || opts.PropagationPolicy == nil || *opts.PropagationPolicy != metav1.DeletePropagationOrphan {
		return errDrillHold
	}
	return l.Resource(target.Resource).Namespace(target.Namespace).Delete(ctx, target.Name, opts)
}

func (l *labCluster) absent(ctx context.Context, target drillTarget) error {
	return wait.PollUntilContextTimeout(ctx, 150*time.Millisecond, 20*time.Second, true, func(ctx context.Context) (bool, error) {
		live, err := l.Get(ctx, target.Resource, target.Namespace, target.Name)
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		if err != nil || live.GetUID() != target.UID {
			return false, errDrillHold
		}
		return false, nil
	})
}

func TestRetirementKind(t *testing.T) {
	l := newLabCluster(t)
	d := newDrill(t)
	l.seed(t, d)
	l.proveConflict(t)
	j := labSeed(t, labPostgres(t), d)
	load := d.flow.evidence
	before, err := l.Get(t.Context(), labPolicies, januastage.Namespace, "lab-deny")
	require.NoError(t, err)
	d.flow.evidence = func() Input {
		in := load()
		ns, err := l.Get(t.Context(), labNamespaces, "", januastage.Namespace)
		in.Namespace.Owned = err == nil && string(ns.GetUID()) == d.plan.NamespaceUID && ns.GetDeletionTimestamp() == nil
		policy, err := l.Get(t.Context(), labPolicies, januastage.Namespace, "lab-deny")
		in.Namespace.BaselineExact = err == nil && string(policy.GetUID()) == d.plan.BaselineUID && reflect.DeepEqual(before, policy)
		return in
	}
	d.flow.remove = l.remove
	d.flow.waitAbsent = l.absent
	d.flow.reviewChild = l.childReview
	require.NoError(t, d.flow.run(t.Context(), d.approval))
	j.verify(t, d, true)
	observed := 0
	for _, event := range j.mirror.events {
		if event.Event == "observed_absent" {
			observed++
		}
	}
	t.Logf("6 parents absent, %d children observed absent, %d independently confirmed child deletes, %d receipts", observed, 4-observed, j.seq)
}
