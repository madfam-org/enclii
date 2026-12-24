package k8s

import (
	"bytes"
	"crypto/sha256"
	"sort"

	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// LabelProjectNamespace marks a namespace with its owning project's id, so
// per-project NetworkPolicies can select same-project namespaces instead of
// the flat data-access class (2026-08-17 tenant-isolation audit).
const LabelProjectNamespace = "enclii.dev/project"

// =============================================================================
// Client Core (Creation, Configuration, Deployment Operations)
// =============================================================================

type Client struct {
	Clientset     *kubernetes.Clientset
	KubeClient    kubernetes.Interface
	DynamicClient dynamic.Interface
	config        *rest.Config
}

func NewClient(kubeconfig string, kubecontext string) (*Client, error) {
	var config *rest.Config
	var err error

	if kubeconfig != "" {
		// Load from kubeconfig file
		config, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
		if err != nil {
			return nil, fmt.Errorf("failed to load kubeconfig: %w", err)
		}
	} else {
		// Try in-cluster config
		config, err = rest.InClusterConfig()
		if err != nil {
			return nil, fmt.Errorf("failed to load in-cluster config: %w", err)
		}
	}

	// Default client-go limiter is 5 QPS / burst 10, which throttles
	// dashboard fan-outs (88 services × 2 concurrent pollers from
	// /v1/observability/health) into multi-second queues. The throttle
	// queue is shared across every handler that grabs this clientset
	// (~40 of them), so a single fan-out starves namespace listings and
	// deployment lookups elsewhere on the request path.
	//
	// 50/100 matches operator-grade defaults — the apiserver handles it
	// trivially. If apiserver_request_total / inflight_requests start
	// climbing in degraded-control-plane scenarios, dial these back via
	// follow-up tuning rather than reverting; the previous defaults are
	// always available as a regression baseline.
	config.QPS = 50
	config.Burst = 100

	// Create clientset
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create kubernetes client: %w", err)
	}

	// Create dynamic client for CRD operations
	dynClient, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create dynamic kubernetes client: %w", err)
	}

	return &Client{
		Clientset:     clientset,
		KubeClient:    clientset,
		DynamicClient: dynClient,
		config:        config,
	}, nil
}

// IsValid checks if the client is properly initialized and safe to use.
func (c *Client) IsValid() bool {
	return c != nil && c.kubeClient() != nil && c.config != nil
}

func (c *Client) kubeClient() kubernetes.Interface {
	if c == nil {
		return nil
	}
	if c.KubeClient != nil {
		return c.KubeClient
	}
	return c.Clientset
}

// Kube returns the typed Kubernetes client as an interface, preferring the
// injectable KubeClient (a fake in tests) over the concrete Clientset. Callers
// in other packages should use this instead of the exported Clientset field
// when they want their reconcile paths to be unit-testable with a fake client.
func (c *Client) Kube() kubernetes.Interface {
	return c.kubeClient()
}

// Config returns the Kubernetes REST config for creating additional clients
func (c *Client) Config() *rest.Config {
	return c.config
}

// =============================================================================
// Deployment Specification and Core Operations
// =============================================================================

type DeploymentSpec struct {
	Name        string
	Namespace   string
	ImageURI    string
	Port        int32
	Replicas    int32
	HealthPath  string
	Environment map[string]string
	Labels      map[string]string
}

func (c *Client) DeployService(ctx context.Context, spec *DeploymentSpec) error {
	// Ensure namespace exists
	if err := c.EnsureNamespace(ctx, spec.Namespace); err != nil {
		return fmt.Errorf("failed to ensure namespace: %w", err)
	}

	// Create or update deployment
	if err := c.createOrUpdateDeployment(ctx, spec); err != nil {
		return fmt.Errorf("failed to create/update deployment: %w", err)
	}

	// Create or update service
	if err := c.createOrUpdateService(ctx, spec); err != nil {
		return fmt.Errorf("failed to create/update service: %w", err)
	}

	return nil
}

// EnsureNamespace creates a K8s namespace (or ensures required labels on an existing one).
// Labels applied:
//   - enclii.dev/type=application — grants Janua SSO ingress via janua-api-ingress policy
//   - enclii.dev/data-access=true — grants PostgreSQL, Redis, PgBouncer access via data-network-policies
//   - enclii.dev/verify-signatures=true — Kyverno image signature enforcement
//
// These labels power label-based NetworkPolicies so new namespaces auto-gain
// access to shared platform services without editing any policy files.
func (c *Client) EnsureNamespace(ctx context.Context, namespace string) error {
	existing, err := c.Clientset.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		// Namespace doesn't exist, create it
		ns := &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: namespace,
				Labels: map[string]string{
					"managed-by":                   "enclii",
					"enclii.dev/type":              "application",
					"enclii.dev/verify-signatures": "true",
					"enclii.dev/data-access":       "true",
				},
			},
		}
		_, err = c.Clientset.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("failed to create namespace %s: %w", namespace, err)
		}
		// Apply default-deny NetworkPolicy to new namespaces
		if npErr := c.ensureDefaultDenyPolicy(ctx, namespace); npErr != nil {
			// Log but don't fail namespace creation
			fmt.Printf("warning: failed to create default-deny NetworkPolicy in %s: %v\n", namespace, npErr)
		}
		return nil
	}

	// Namespace exists — ensure required labels are present
	needsUpdate := false
	if existing.Labels == nil {
		existing.Labels = make(map[string]string)
	}
	requiredLabels := map[string]string{
		"managed-by":                   "enclii",
		"enclii.dev/type":              "application",
		"enclii.dev/verify-signatures": "true",
		"enclii.dev/data-access":       "true",
	}
	for k, v := range requiredLabels {
		if existing.Labels[k] != v {
			existing.Labels[k] = v
			needsUpdate = true
		}
	}
	if needsUpdate {
		_, err = c.Clientset.CoreV1().Namespaces().Update(ctx, existing, metav1.UpdateOptions{})
		if err != nil {
			return fmt.Errorf("failed to update namespace labels for %s: %w", namespace, err)
		}
	}

	// Ensure default-deny policy exists even on existing namespaces
	_ = c.ensureDefaultDenyPolicy(ctx, namespace)

	return nil
}

// DefaultDenyPolicyName is the NetworkPolicy Enclii creates and owns in every
// project namespace.
const DefaultDenyPolicyName = "default-deny"

// ensureDefaultDenyPolicy creates a default-deny NetworkPolicy that blocks all
// ingress and egress traffic except DNS. Service-specific allow rules are added
// by the reconciler when services are deployed.
func (c *Client) ensureDefaultDenyPolicy(ctx context.Context, namespace string) error {
	npClient := c.Clientset.NetworkingV1().NetworkPolicies(namespace)
	const policyName = DefaultDenyPolicyName

	_, err := npClient.Get(ctx, policyName, metav1.GetOptions{})
	if err == nil {
		return nil // Already exists
	}
	if !k8serrors.IsNotFound(err) {
		return fmt.Errorf("check existing NetworkPolicy: %w", err)
	}

	dnsPort53 := intstr.FromInt(53)
	protocolUDP := corev1.ProtocolUDP
	protocolTCP := corev1.ProtocolTCP

	policy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      policyName,
			Namespace: namespace,
			Labels: map[string]string{
				"enclii.dev/managed-by": "onboarding-api",
			},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{}, // Selects all pods
			PolicyTypes: []networkingv1.PolicyType{
				networkingv1.PolicyTypeIngress,
				networkingv1.PolicyTypeEgress,
			},
			Egress: []networkingv1.NetworkPolicyEgressRule{
				{
					Ports: []networkingv1.NetworkPolicyPort{
						{Port: &dnsPort53, Protocol: &protocolUDP},
						{Port: &dnsPort53, Protocol: &protocolTCP},
					},
				},
			},
		},
	}

	_, err = npClient.Create(ctx, policy, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("create default-deny NetworkPolicy in %s: %w", namespace, err)
	}
	return nil
}

// EnsureDataAccessIngressPolicy creates an ingress-allow NetworkPolicy that lets
// pods in any namespace labeled `enclii.dev/data-access: true` reach the given
// data-store pods on `port`. Without it, the default-deny policy applied to every
// addon namespace blocks consuming services from ever connecting — which stranded
// the first per-addon Postgres (eido-db) behind a silent ConnectionRefused for
// hours. This mirrors the shared `data/postgres-ingress` policy but scoped to a
// single addon's pods.
//
// podSelectorLabels selects the data-store pods (e.g. {"cnpg.io/cluster": name}).
// Idempotent: a no-op if the policy already exists.
func (c *Client) EnsureDataAccessIngressPolicy(
	ctx context.Context, namespace, policyName string, podSelectorLabels map[string]string, port int32,
) error {
	npClient := c.Clientset.NetworkingV1().NetworkPolicies(namespace)

	if _, err := npClient.Get(ctx, policyName, metav1.GetOptions{}); err == nil {
		return nil // Already exists
	} else if !k8serrors.IsNotFound(err) {
		return fmt.Errorf("check existing NetworkPolicy %s: %w", policyName, err)
	}

	policy := buildDataAccessIngressPolicy(namespace, policyName, podSelectorLabels, port)
	if _, err := npClient.Create(ctx, policy, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("create data-access ingress NetworkPolicy %s in %s: %w", policyName, namespace, err)
	}
	return nil
}

// LabelProjectOnNamespace stamps the owning project's id on a namespace so
// per-project NetworkPolicies can select "same project" instead of the flat
// data-access class. Idempotent; only patches when the label is missing or
// wrong. This is the key the 2026-08-17 audit found absent — without it, a
// tenant DB's ingress could only be scoped to ALL data-access namespaces.
func (c *Client) LabelProjectOnNamespace(ctx context.Context, namespace, projectID string) error {
	ns, err := c.kubeClient().CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read namespace %s: %w", namespace, err)
	}
	if ns.Labels[LabelProjectNamespace] == projectID {
		return nil
	}
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	ns.Labels[LabelProjectNamespace] = projectID
	if _, err := c.kubeClient().CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("label project on namespace %s: %w", namespace, err)
	}
	return nil
}

// EnsureProjectScopedIngressPolicy is the tenant-isolating replacement for
// EnsureDataAccessIngressPolicy: it admits ingress to the addon's pods ONLY
// from namespaces carrying the SAME project label, not from every namespace in
// the data-access class. This is what keeps one tenant's clinical Postgres
// unreachable at L3/L4 from another tenant's workloads — the CRITICAL finding
// of the 2026-08-17 audit. Credential separation remains the second layer; this
// restores the first.
func (c *Client) EnsureProjectScopedIngressPolicy(
	ctx context.Context, namespace, policyName, projectID string, podSelectorLabels map[string]string, port int32,
) error {
	npClient := c.kubeClient().NetworkingV1().NetworkPolicies(namespace)
	desired := buildProjectScopedIngressPolicy(namespace, policyName, projectID, podSelectorLabels, port)

	existing, err := npClient.Get(ctx, policyName, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		if _, err := npClient.Create(ctx, desired, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create project-scoped ingress NetworkPolicy %s in %s: %w", policyName, namespace, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("check existing NetworkPolicy %s: %w", policyName, err)
	}
	// Upgrade an older flat data-access policy in place to the scoped shape.
	existing.Spec = desired.Spec
	if _, err := npClient.Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update project-scoped ingress NetworkPolicy %s in %s: %w", policyName, namespace, err)
	}
	return nil
}

// buildProjectScopedIngressPolicy: same shape as the data-access variant but
// the From namespaceSelector keys on the project label, so only same-project
// namespaces may reach the selected pods on the port.
// EnsureAddonNamespaceResourceGuards applies a LimitRange and a ResourceQuota
// to an addon namespace. The 2026-08-17 audit found these ran ONLY on the
// service-reconciler path (enclii-* namespaces) and never on addon namespaces
// (project-*), so a Postgres cluster provisioned with empty CPU/Memory (the
// legacy or shared-discovered plan) became an UNBOUNDED BestEffort DB pod that
// could starve its node. The LimitRange's DefaultRequest is the load-bearing
// piece: it guarantees every container in the namespace gets requests even
// when the manifest omits them, so nothing lands as BestEffort. The quota is a
// namespace ceiling so one addon cannot consume the cluster.
//
// Idempotent. Non-fatal to the caller: a DB without a quota is worse than one
// with, but a quota failure must not fail provisioning (the caller logs it).
func (c *Client) EnsureAddonNamespaceResourceGuards(ctx context.Context, namespace string) error {
	if err := c.ensureAddonLimitRange(ctx, namespace); err != nil {
		return err
	}
	return c.ensureAddonResourceQuota(ctx, namespace)
}

func (c *Client) ensureAddonLimitRange(ctx context.Context, namespace string) error {
	lrClient := c.kubeClient().CoreV1().LimitRanges(namespace)
	desired := &corev1.LimitRange{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "enclii-addon-default",
			Namespace: namespace,
			Labels:    map[string]string{"enclii.dev/managed-by": "onboarding-api"},
		},
		Spec: corev1.LimitRangeSpec{
			Limits: []corev1.LimitRangeItem{{
				Type: corev1.LimitTypeContainer,
				// Higher floor than the service default: a database container's
				// floor is memory, and 128Mi would OOM a real Postgres. This is
				// the floor applied when a manifest omits requests, not a cap on
				// what a sized plan may ask for.
				DefaultRequest: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("100m"),
					corev1.ResourceMemory: resource.MustParse("256Mi"),
				},
				Default: corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("1"),
					corev1.ResourceMemory: resource.MustParse("1Gi"),
				},
			}},
		},
	}
	existing, err := lrClient.Get(ctx, desired.Name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		if _, err := lrClient.Create(ctx, desired, metav1.CreateOptions{}); err != nil && !k8serrors.IsAlreadyExists(err) {
			return fmt.Errorf("create addon LimitRange in %s: %w", namespace, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("get addon LimitRange in %s: %w", namespace, err)
	}
	desired.ResourceVersion = existing.ResourceVersion
	if _, err := lrClient.Update(ctx, desired, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update addon LimitRange in %s: %w", namespace, err)
	}
	return nil
}

func (c *Client) ensureAddonResourceQuota(ctx context.Context, namespace string) error {
	quotaClient := c.kubeClient().CoreV1().ResourceQuotas(namespace)
	desired := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "enclii-addon-default",
			Namespace: namespace,
			Labels:    map[string]string{"enclii.dev/managed-by": "onboarding-api"},
		},
		Spec: corev1.ResourceQuotaSpec{
			// Generous enough for an HA Postgres (3 instances) plus sidecars,
			// bounded so one addon namespace cannot swallow the node. Operators
			// raise it per-namespace for a large plan, as they do for service
			// namespaces today.
			Hard: corev1.ResourceList{
				corev1.ResourceRequestsCPU:    resource.MustParse("6"),
				corev1.ResourceRequestsMemory: resource.MustParse("12Gi"),
				corev1.ResourceLimitsCPU:      resource.MustParse("12"),
				corev1.ResourceLimitsMemory:   resource.MustParse("24Gi"),
			},
		},
	}
	existing, err := quotaClient.Get(ctx, desired.Name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		if _, err := quotaClient.Create(ctx, desired, metav1.CreateOptions{}); err != nil && !k8serrors.IsAlreadyExists(err) {
			return fmt.Errorf("create addon ResourceQuota in %s: %w", namespace, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("get addon ResourceQuota in %s: %w", namespace, err)
	}
	desired.ResourceVersion = existing.ResourceVersion
	if _, err := quotaClient.Update(ctx, desired, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update addon ResourceQuota in %s: %w", namespace, err)
	}
	return nil
}

func buildProjectScopedIngressPolicy(
	namespace, policyName, projectID string, podSelectorLabels map[string]string, port int32,
) *networkingv1.NetworkPolicy {
	pol := buildDataAccessIngressPolicy(namespace, policyName, podSelectorLabels, port)
	pol.Spec.Ingress[0].From[0].NamespaceSelector = &metav1.LabelSelector{
		MatchLabels: map[string]string{LabelProjectNamespace: projectID},
	}
	return pol
}

// buildDataAccessIngressPolicy constructs the allow-ingress NetworkPolicy that
// EnsureDataAccessIngressPolicy applies. Split out as a pure function so its
// shape (pod selector, data-access namespace selector, port) is unit-testable
// without a cluster or fake clientset.
func buildDataAccessIngressPolicy(
	namespace, policyName string, podSelectorLabels map[string]string, port int32,
) *networkingv1.NetworkPolicy {
	p := intstr.FromInt(int(port))
	protocolTCP := corev1.ProtocolTCP
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      policyName,
			Namespace: namespace,
			Labels: map[string]string{
				"enclii.dev/managed-by": "onboarding-api",
			},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: podSelectorLabels},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{
				{
					From: []networkingv1.NetworkPolicyPeer{
						{
							NamespaceSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"enclii.dev/data-access": "true"},
							},
						},
					},
					Ports: []networkingv1.NetworkPolicyPort{
						{Port: &p, Protocol: &protocolTCP},
					},
				},
			},
		},
	}
}

// DryRunApply validates a manifest against the cluster using server-side dry-run.
// Returns nil if the manifest would be accepted, or an error with admission violation details.
func (c *Client) DryRunApply(ctx context.Context, namespace string, obj map[string]interface{}) error {
	gvk, ok := obj["apiVersion"].(string)
	if !ok {
		return fmt.Errorf("manifest missing apiVersion")
	}
	kind, ok := obj["kind"].(string)
	if !ok {
		return fmt.Errorf("manifest missing kind")
	}

	// Build GVR from apiVersion and kind.
	gvr, namespaced, err := resolveGVRWithScope(c, gvk, kind)
	if err != nil {
		return fmt.Errorf("resolve resource for %s/%s: %w", gvk, kind, err)
	}

	// Convert to unstructured
	unstructuredObj := &unstructured.Unstructured{Object: obj}
	if namespaced && namespace != "" && unstructuredObj.GetNamespace() == "" {
		unstructuredObj.SetNamespace(namespace)
	}
	if unstructuredObj.GetName() == "" {
		return fmt.Errorf("manifest missing metadata.name")
	}

	// Server-side dry-run
	var resource dynamic.ResourceInterface
	if namespaced && namespace != "" {
		resource = c.DynamicClient.Resource(gvr).Namespace(namespace)
	} else {
		resource = c.DynamicClient.Resource(gvr)
	}

	force := true
	payload, err := json.Marshal(unstructuredObj.Object)
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	_, err = resource.Patch(ctx, unstructuredObj.GetName(), k8stypes.ApplyPatchType, payload, metav1.PatchOptions{
		DryRun:       []string{metav1.DryRunAll},
		Force:        &force,
		FieldManager: "enclii-preflight",
	})
	return err
}

// ApplyUnstructured creates or updates an unstructured resource (CRD).
func (c *Client) ApplyUnstructured(ctx context.Context, namespace string, unstructuredObj *unstructured.Unstructured) error {
	gvk := unstructuredObj.GroupVersionKind()

	// Build GVR from GroupVersionKind
	gvr, err := resolveGVR(c, gvk.GroupVersion().String(), gvk.Kind)
	if err != nil {
		return fmt.Errorf("resolve resource for %s/%s: %w", gvk.GroupVersion().String(), gvk.Kind, err)
	}

	if namespace != "" && unstructuredObj.GetNamespace() == "" {
		unstructuredObj.SetNamespace(namespace)
	}

	var resource dynamic.ResourceInterface
	if namespace != "" {
		resource = c.DynamicClient.Resource(gvr).Namespace(namespace)
	} else {
		resource = c.DynamicClient.Resource(gvr)
	}

	existing, err := resource.Get(ctx, unstructuredObj.GetName(), metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			_, err = resource.Create(ctx, unstructuredObj, metav1.CreateOptions{})
			return err
		}
		return fmt.Errorf("failed to get existing resource: %w", err)
	}

	unstructuredObj.SetResourceVersion(existing.GetResourceVersion())
	_, err = resource.Update(ctx, unstructuredObj, metav1.UpdateOptions{})
	return err
}

func (c *Client) createOrUpdateDeployment(ctx context.Context, spec *DeploymentSpec) error {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      spec.Name,
			Namespace: spec.Namespace,
			Labels:    spec.Labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &spec.Replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app": spec.Name,
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": spec.Name,
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  spec.Name,
							Image: spec.ImageURI,
							Ports: []corev1.ContainerPort{
								{
									ContainerPort: spec.Port,
									Protocol:      corev1.ProtocolTCP,
								},
							},
							Env: c.buildEnvVars(spec.Environment),
							ReadinessProbe: &corev1.Probe{
								ProbeHandler: corev1.ProbeHandler{
									HTTPGet: &corev1.HTTPGetAction{
										Path: spec.HealthPath,
										Port: intstr.FromInt(int(spec.Port)),
									},
								},
								InitialDelaySeconds: 5,
								PeriodSeconds:       10,
								TimeoutSeconds:      5,
								FailureThreshold:    3,
							},
							LivenessProbe: &corev1.Probe{
								ProbeHandler: corev1.ProbeHandler{
									HTTPGet: &corev1.HTTPGetAction{
										Path: spec.HealthPath,
										Port: intstr.FromInt(int(spec.Port)),
									},
								},
								InitialDelaySeconds: 30,
								PeriodSeconds:       30,
								TimeoutSeconds:      5,
								FailureThreshold:    3,
							},
						},
					},
				},
			},
		},
	}

	// Try to update first, if not found, create
	_, err := c.Clientset.AppsV1().Deployments(spec.Namespace).Update(ctx, deployment, metav1.UpdateOptions{})
	if err != nil {
		_, err = c.Clientset.AppsV1().Deployments(spec.Namespace).Create(ctx, deployment, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("failed to create deployment: %w", err)
		}
	}

	return nil
}

func (c *Client) createOrUpdateService(ctx context.Context, spec *DeploymentSpec) error {
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      spec.Name,
			Namespace: spec.Namespace,
			Labels:    spec.Labels,
		},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{
				"app": spec.Name,
			},
			Ports: []corev1.ServicePort{
				{
					Port:       spec.Port,
					TargetPort: intstr.FromInt(int(spec.Port)),
					Protocol:   corev1.ProtocolTCP,
				},
			},
			Type: corev1.ServiceTypeClusterIP,
		},
	}

	// Try to update first, if not found, create
	_, err := c.Clientset.CoreV1().Services(spec.Namespace).Update(ctx, service, metav1.UpdateOptions{})
	if err != nil {
		_, err = c.Clientset.CoreV1().Services(spec.Namespace).Create(ctx, service, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("failed to create service: %w", err)
		}
	}

	return nil
}

func (c *Client) buildEnvVars(env map[string]string) []corev1.EnvVar {
	var envVars []corev1.EnvVar
	for key, value := range env {
		envVars = append(envVars, corev1.EnvVar{
			Name:  key,
			Value: value,
		})
	}
	return envVars
}

// =============================================================================
// Deployment Status and Rollback
// =============================================================================

func (c *Client) GetDeploymentStatus(ctx context.Context, name, namespace string) (*types.Deployment, error) {
	deployment, err := c.Clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment: %w", err)
	}

	status := types.DeploymentStatusPending
	health := types.HealthStatusUnknown

	if deployment.Status.ReadyReplicas == *deployment.Spec.Replicas {
		status = types.DeploymentStatusRunning
		health = types.HealthStatusHealthy
	} else if deployment.Status.ReadyReplicas > 0 {
		status = types.DeploymentStatusRunning
		health = types.HealthStatusUnhealthy
	}

	return &types.Deployment{
		Status:   status,
		Health:   health,
		Replicas: int(deployment.Status.ReadyReplicas),
	}, nil
}

func (c *Client) RollbackDeployment(ctx context.Context, name, namespace string) error {
	// Get deployment
	deployment, err := c.Clientset.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("failed to get deployment: %w", err)
	}

	// Find the previous image from ReplicaSet history
	previousImage, err := c.getPreviousImage(ctx, name, namespace, deployment)
	if err != nil {
		return fmt.Errorf("failed to find previous image: %w", err)
	}

	if previousImage == "" {
		return fmt.Errorf("no previous revision found to rollback to")
	}

	// Update the deployment with the previous image
	if len(deployment.Spec.Template.Spec.Containers) == 0 {
		return fmt.Errorf("deployment has no containers")
	}

	currentImage := deployment.Spec.Template.Spec.Containers[0].Image
	if currentImage == previousImage {
		return fmt.Errorf("already at previous revision (image: %s)", currentImage)
	}

	deployment.Spec.Template.Spec.Containers[0].Image = previousImage

	// Add rollback annotation for audit trail
	if deployment.Spec.Template.Annotations == nil {
		deployment.Spec.Template.Annotations = make(map[string]string)
	}
	deployment.Spec.Template.Annotations["enclii.dev/rollback-from"] = currentImage
	deployment.Spec.Template.Annotations["enclii.dev/rollback-at"] = metav1.Now().Format(time.RFC3339)

	_, err = c.Clientset.AppsV1().Deployments(namespace).Update(ctx, deployment, metav1.UpdateOptions{})
	if err != nil {
		return fmt.Errorf("failed to rollback deployment: %w", err)
	}

	return nil
}

// ApplyNetworkPolicies parses multi-document YAML containing NetworkPolicy
// resources and applies each to the cluster via create-or-update. Returns the
// number of policies applied and any error. This replaces the previous pattern
// of committing NetworkPolicy YAML to git for ArgoCD sync.
func (c *Client) ApplyNetworkPolicies(ctx context.Context, namespace string, yamlBytes []byte) (int, error) {
	npClient := c.Clientset.NetworkingV1().NetworkPolicies(namespace)
	applied := 0

	// Split multi-document YAML
	docs := splitYAMLDocuments(yamlBytes)
	for _, doc := range docs {
		if len(doc) == 0 {
			continue
		}

		var np networkingv1.NetworkPolicy
		if err := yamlDecodeNetworkPolicy(doc, &np); err != nil {
			// Skip non-NetworkPolicy documents (comments, empty docs)
			continue
		}
		if np.Kind != "NetworkPolicy" && np.Kind != "" {
			continue
		}
		if np.Name == "" {
			continue
		}

		// Override namespace to match the target
		np.Namespace = namespace

		existing, err := npClient.Get(ctx, np.Name, metav1.GetOptions{})
		if err != nil {
			if !k8serrors.IsNotFound(err) {
				return applied, fmt.Errorf("check existing NetworkPolicy %s: %w", np.Name, err)
			}
			// Create new
			if _, err := npClient.Create(ctx, &np, metav1.CreateOptions{}); err != nil {
				return applied, fmt.Errorf("create NetworkPolicy %s: %w", np.Name, err)
			}
		} else {
			// Update existing — preserve resourceVersion
			np.ResourceVersion = existing.ResourceVersion
			if _, err := npClient.Update(ctx, &np, metav1.UpdateOptions{}); err != nil {
				return applied, fmt.Errorf("update NetworkPolicy %s: %w", np.Name, err)
			}
		}
		applied++
	}

	return applied, nil
}

// splitYAMLDocuments splits a multi-document YAML byte slice on "---" separators.
func splitYAMLDocuments(data []byte) [][]byte {
	var docs [][]byte
	lines := strings.Split(string(data), "\n")
	var current []string
	for _, line := range lines {
		if strings.TrimSpace(line) == "---" {
			if len(current) > 0 {
				docs = append(docs, []byte(strings.Join(current, "\n")))
				current = nil
			}
			continue
		}
		current = append(current, line)
	}
	if len(current) > 0 {
		docs = append(docs, []byte(strings.Join(current, "\n")))
	}
	return docs
}

// yamlDecodeNetworkPolicy decodes YAML bytes into a NetworkPolicy, skipping
// comment-only or empty documents gracefully.
func yamlDecodeNetworkPolicy(data []byte, np *networkingv1.NetworkPolicy) error {
	jsonData, err := sigsyaml.YAMLToJSON(data)
	if err != nil {
		return err
	}
	// Skip empty/null JSON documents
	s := strings.TrimSpace(string(jsonData))
	if s == "" || s == "null" || s == "{}" {
		return fmt.Errorf("empty document")
	}
	return json.Unmarshal(jsonData, np)
}

// resolveGVR maps an apiVersion + kind to a GroupVersionResource using the discovery API.
func resolveGVR(c *Client, apiVersion, kind string) (schema.GroupVersionResource, error) {
	gvr, _, err := resolveGVRWithScope(c, apiVersion, kind)
	return gvr, err
}

func resolveGVRWithScope(c *Client, apiVersion, kind string) (schema.GroupVersionResource, bool, error) {
	gv, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return schema.GroupVersionResource{}, false, fmt.Errorf("parse apiVersion %q: %w", apiVersion, err)
	}

	resources, err := c.Clientset.Discovery().ServerResourcesForGroupVersion(apiVersion)
	if err != nil {
		return schema.GroupVersionResource{}, false, fmt.Errorf("discover resources for %s: %w", apiVersion, err)
	}

	for _, r := range resources.APIResources {
		if r.Kind == kind && !strings.Contains(r.Name, "/") {
			return schema.GroupVersionResource{
				Group:    gv.Group,
				Version:  gv.Version,
				Resource: r.Name,
			}, r.Namespaced, nil
		}
	}

	return schema.GroupVersionResource{}, false, fmt.Errorf("no resource found for %s/%s", apiVersion, kind)
}

// getPreviousImage finds the image from the previous ReplicaSet revision
func (c *Client) getPreviousImage(ctx context.Context, deploymentName, namespace string, deployment *appsv1.Deployment) (string, error) {
	// List all ReplicaSets owned by this deployment
	rsList, err := c.Clientset.AppsV1().ReplicaSets(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("app=%s", deploymentName),
	})
	if err != nil {
		return "", fmt.Errorf("failed to list replica sets: %w", err)
	}

	if len(rsList.Items) < 2 {
		return "", fmt.Errorf("no previous revision available (only %d replica set(s) found)", len(rsList.Items))
	}

	// Find the current revision number
	currentRevision := deployment.Annotations["deployment.kubernetes.io/revision"]

	// Find the previous revision's ReplicaSet
	var previousRS *appsv1.ReplicaSet
	var previousRevision int64

	for i := range rsList.Items {
		rs := &rsList.Items[i]

		// Skip ReplicaSets not owned by this deployment
		isOwned := false
		for _, ownerRef := range rs.OwnerReferences {
			if ownerRef.UID == deployment.UID {
				isOwned = true
				break
			}
		}
		if !isOwned {
			continue
		}

		rsRevision := rs.Annotations["deployment.kubernetes.io/revision"]
		if rsRevision == currentRevision {
			continue // Skip current revision
		}

		// Parse revision number
		var rev int64
		_, _ = fmt.Sscanf(rsRevision, "%d", &rev)

		// Keep track of the highest revision that's not current
		if rev > previousRevision {
			previousRevision = rev
			previousRS = rs
		}
	}

	if previousRS == nil {
		return "", fmt.Errorf("could not find previous replica set")
	}

	// Get the image from the previous ReplicaSet
	if len(previousRS.Spec.Template.Spec.Containers) == 0 {
		return "", fmt.Errorf("previous replica set has no containers")
	}

	return previousRS.Spec.Template.Spec.Containers[0].Image, nil
}

// EnsureSecretCopiedFrom replicates a Secret from a source namespace into a
// target namespace, for machinery that must exist wherever an addon lands —
// today: the object-store credentials CNPG's barman needs to write backups.
//
// COPY, NOT REFERENCE, because Kubernetes Secrets are namespace-scoped and
// CNPG resolves s3Credentials in the CLUSTER'S namespace. The copy is
// re-synced on every call (provisioning re-runs are the natural refresh
// tick), so a rotated source credential propagates on the next reconcile
// rather than never.
// SecretCopyOwner ties a copied Secret to the lifecycle of the resource that
// needs it, so it is garbage-collected instead of lingering in a tenant
// namespace after that resource is gone.
type SecretCopyOwner struct {
	APIVersion string
	Kind       string
	Name       string
	UID        k8stypes.UID
}

// EnsureSecretCopiedFrom replicates a Secret into a target namespace, OWNED by
// `owner` (an OwnerReference) so Kubernetes garbage-collects the copy when the
// owner is deleted, and IMMUTABLE so a tenant workload with write access cannot
// silently swap the credential under the machinery that consumes it.
//
// SECURITY (why owner+immutable are not optional): the security audit of
// 2026-08-17 found the earlier copy-without-owner shipped a SHARED credential
// into every tenant namespace and left it there after the cluster was deleted —
// indefinite residual exposure of a bucket-wide key. The OwnerReference bounds
// the lifetime; immutability bounds the tamper surface. The remaining leg —
// making the credential itself per-tenant/least-privilege so reading it in one
// namespace does not expose every tenant's backups — is an operator concern
// documented in ADDON_BACKUPS.md (scope the R2 token to the bucket, and prefer
// a per-prefix token as the object store gains per-tenant paths).
//
// An owner in a DIFFERENT namespace than the target is rejected: cross-namespace
// owner references are invalid in Kubernetes and would make the copy
// un-GC-able, which is the exact bug this signature exists to prevent.
func (c *Client) EnsureSecretCopiedFrom(
	ctx context.Context, sourceNamespace, name, targetNamespace string, owner SecretCopyOwner,
) error {
	src, err := c.kubeClient().CoreV1().Secrets(sourceNamespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read source secret %s/%s: %w", sourceNamespace, name, err)
	}

	immutable := true
	ownerRefs := []metav1.OwnerReference{{
		APIVersion: owner.APIVersion,
		Kind:       owner.Kind,
		Name:       owner.Name,
		UID:        owner.UID,
	}}
	desired := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       targetNamespace,
			OwnerReferences: ownerRefs,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "enclii",
				"enclii.madfam.io/copied-from": sourceNamespace,
			},
		},
		Type:      src.Type,
		Data:      src.Data,
		Immutable: &immutable,
	}

	existing, err := c.kubeClient().CoreV1().Secrets(targetNamespace).Get(ctx, name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		_, createErr := c.kubeClient().CoreV1().Secrets(targetNamespace).Create(ctx, desired, metav1.CreateOptions{})
		if createErr != nil {
			return fmt.Errorf("create secret %s/%s: %w", targetNamespace, name, createErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("check existing secret %s/%s: %w", targetNamespace, name, err)
	}

	// An immutable Secret's Data cannot be updated in place. If the source
	// credential rotated (Data differs) or the existing copy predates
	// owner/immutability, replace it: delete + recreate under the new
	// invariants. CNPG does NOT re-read it on its own: its instance manager
	// reloads the credential only when its Cluster changes, so the addon backup
	// sweep annotates the Cluster after a replace (backupCredentialAnnotation in
	// internal/addons). The OwnerReference means a missed delete still gets
	// GC'd with the cluster.
	needsReplace := !bytes.Equal(secretDataDigest(existing.Data), secretDataDigest(desired.Data)) ||
		existing.Immutable == nil || len(existing.OwnerReferences) == 0
	if !needsReplace {
		return nil
	}
	if err := c.kubeClient().CoreV1().Secrets(targetNamespace).Delete(ctx, name, metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("replace (delete) secret %s/%s: %w", targetNamespace, name, err)
	}
	if _, err := c.kubeClient().CoreV1().Secrets(targetNamespace).Create(ctx, desired, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("replace (create) secret %s/%s: %w", targetNamespace, name, err)
	}
	return nil
}

// secretDataDigest gives a stable comparison of Secret Data independent of map
// ordering, without logging any value.
func secretDataDigest(data map[string][]byte) []byte {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write(data[k])
		h.Write([]byte{0})
	}
	return h.Sum(nil)
}

// LabelNamespace stamps a single label on a namespace, idempotently. Split
// from LabelProjectOnNamespace (which owns the project key specifically) so a
// caller can mark a namespace for a policy class — e.g. "this namespace holds
// a managed database whose metrics port monitoring may reach" — without
// duplicating the read/compare/patch dance.
//
// Fail-closed by design: a namespace that never gets the label is simply not
// selected by the policy that reads it. Nothing is opened by accident.
func (c *Client) LabelNamespace(ctx context.Context, namespace, key, value string) error {
	ns, err := c.kubeClient().CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("read namespace %s: %w", namespace, err)
	}
	if ns.Labels[key] == value {
		return nil
	}
	if ns.Labels == nil {
		ns.Labels = map[string]string{}
	}
	ns.Labels[key] = value
	if _, err := c.kubeClient().CoreV1().Namespaces().Update(ctx, ns, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("label %s on namespace %s: %w", key, namespace, err)
	}
	return nil
}

// EnsureNetworkPolicy creates or updates a fully-built NetworkPolicy.
//
// The Ensure* helpers above each build one fixed shape; this one takes the
// object so callers with several distinct shapes (the per-addon metrics
// scrape rules) do not each reimplement create-or-update. Update rather than
// skip-if-exists on purpose: a policy whose shape changed in code must
// converge, which is how the flat data-access ingress policies were upgraded
// in place to the project-scoped shape.
func (c *Client) EnsureNetworkPolicy(ctx context.Context, desired *networkingv1.NetworkPolicy) error {
	if desired == nil {
		return fmt.Errorf("nil NetworkPolicy")
	}
	npClient := c.kubeClient().NetworkingV1().NetworkPolicies(desired.Namespace)

	existing, err := npClient.Get(ctx, desired.Name, metav1.GetOptions{})
	if k8serrors.IsNotFound(err) {
		if _, cErr := npClient.Create(ctx, desired, metav1.CreateOptions{}); cErr != nil && !k8serrors.IsAlreadyExists(cErr) {
			return fmt.Errorf("create NetworkPolicy %s in %s: %w", desired.Name, desired.Namespace, cErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("get NetworkPolicy %s in %s: %w", desired.Name, desired.Namespace, err)
	}
	updated := desired.DeepCopy()
	updated.ResourceVersion = existing.ResourceVersion
	if _, err := npClient.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update NetworkPolicy %s in %s: %w", desired.Name, desired.Namespace, err)
	}
	return nil
}
