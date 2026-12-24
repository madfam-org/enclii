package netpolicy

import (
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// The policies one CloudNativePG cluster needs in a default-deny namespace.
//
// They have two users: the addon provisioner, for the clusters Enclii creates,
// and GeneratePolicies, for the clusters a project declares in
// `network.databases`. One definition, so both kinds of cluster get the same
// access and a correction reaches both.

const (
	// CNPGClusterLabel is on every pod of a cluster: instances, and initdb,
	// join and recovery Jobs.
	CNPGClusterLabel = "cnpg.io/cluster"

	// CNPGOperatorNamespace is where the CloudNativePG operator runs.
	CNPGOperatorNamespace = "cnpg-system"

	// CNPGInstanceStatusPort is the instance manager's status endpoint. The
	// operator polls it on every reconcile and stops before any other step
	// (hibernation, failover, pod recreation) when it cannot reach it.
	CNPGInstanceStatusPort = 8000

	// MonitoringNamespace is where both Prometheus instances run.
	MonitoringNamespace = "monitoring"

	// DatabaseMetricsPort is where CNPG instance pods publish metrics.
	DatabaseMetricsPort int32 = 9187

	postgresPort  = 5432
	namespaceName = "kubernetes.io/metadata.name"
)

func clusterPolicy(namespace, name string, podSelector map[string]string, spec networkingv1.NetworkPolicySpec) *networkingv1.NetworkPolicy {
	spec.PodSelector = metav1.LabelSelector{MatchLabels: podSelector}
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    map[string]string{"enclii.dev/managed-by": "onboarding-api"},
		},
		Spec: spec,
	}
}

func tcpPorts(numbers ...int) []networkingv1.NetworkPolicyPort {
	tcp := corev1.ProtocolTCP
	ports := make([]networkingv1.NetworkPolicyPort, 0, len(numbers))
	for _, number := range numbers {
		port := intstr.FromInt(number)
		ports = append(ports, networkingv1.NetworkPolicyPort{Protocol: &tcp, Port: &port})
	}
	return ports
}

// CNPGControlPlaneEgress lets one CNPG cluster's pods (instances and
// initdb/join Jobs) reach the Kubernetes API, which their instance manager
// watches. The namespace's default-deny admits at most DNS egress, so without
// this rule a pod reaches the API only when kube-proxy happens to pick an
// API-server endpoint on its own node (node-local traffic skips pod egress
// filtering). On a node that hosts no endpoint every attempt is refused at
// once: a new instance scheduled there crash-looped on "connection refused"
// to the cluster's API Service while the same initdb passed on a node that
// does host one. Same ports the service namespaces already allow
// (reconciler/networking.go); nothing else is opened.
func CNPGControlPlaneEgress(namespace, cluster string) *networkingv1.NetworkPolicy {
	return clusterPolicy(namespace, cluster+"-control-plane", map[string]string{CNPGClusterLabel: cluster}, networkingv1.NetworkPolicySpec{
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
		Egress: []networkingv1.NetworkPolicyEgressRule{
			// In-cluster API service (10.43.0.1:443) and private node addresses.
			{
				To:    []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}},
				Ports: tcpPorts(443, 6443),
			},
			// k3s servers that serve the API on a node's external address.
			{Ports: tcpPorts(6443)},
		},
	})
}

// CNPGOperatorIngress lets the CNPG operator reach one cluster's instance
// manager. The namespace's default-deny refuses all ingress, so without this
// rule the operator reaches an instance only when both share a node (node-local
// traffic skips pod ingress filtering). Everywhere else the Cluster sits in
// «Instance Status Extraction Error: HTTP communication issue»: the database
// still serves, but the operator cannot manage it, and a cnpg.io/hibernation
// annotation is never acted on (crea-sim kernel01g, 2026-10-24: the instance
// pod was deleted and recreated within seconds). Same rule the janua-staging
// database policy already carries. Only the operator's pods, only the status
// port; 5432 stays with the policy that names the database's clients.
func CNPGOperatorIngress(namespace, cluster string) *networkingv1.NetworkPolicy {
	return clusterPolicy(namespace, cluster+"-operator-ingress", map[string]string{CNPGClusterLabel: cluster}, networkingv1.NetworkPolicySpec{
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		Ingress: []networkingv1.NetworkPolicyIngressRule{{
			From: []networkingv1.NetworkPolicyPeer{{
				NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{namespaceName: CNPGOperatorNamespace}},
				PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "cloudnative-pg"}},
			}},
			Ports: tcpPorts(CNPGInstanceStatusPort),
		}},
	})
}

// CNPGBackupEgress lets one CNPG cluster's pods reach the object store: TCP 443
// to public addresses. The namespace's default-deny admits at most DNS and the
// control-plane policy opens 443 to 10.0.0.0/8 only, so without this rule
// barman-cloud cannot connect and WAL archiving fails.
//
// Trade-off, stated: the object store is Cloudflare R2, served from anycast
// ranges with no stable narrow CIDR, and NetworkPolicy has no FQDN peer. So
// the rule opens HTTPS to every non-private address for this cluster's pods,
// the same shape service namespaces already get (reconciler/namespace.go). It
// is written only for a cluster whose backups are wired or declared.
func CNPGBackupEgress(namespace, cluster string) *networkingv1.NetworkPolicy {
	return clusterPolicy(namespace, cluster+"-backup-egress", map[string]string{CNPGClusterLabel: cluster}, networkingv1.NetworkPolicySpec{
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
		Egress: []networkingv1.NetworkPolicyEgressRule{{
			To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{
				CIDR:   "0.0.0.0/0",
				Except: []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"},
			}}},
			Ports: tcpPorts(443),
		}},
	})
}

// MetricsScrapeIngress admits the monitoring namespace to the metrics port of
// the selected pods, and nothing else.
//
// ONE SELECTOR SHAPE per `from:` item: k3s's netpol controller renders a
// combined namespaceSelector+podSelector peer as deny-everything (angelia PR
// #9, 2026-08-26; the same warning is written on alertmanager-egress in
// infra/k8s/production/monitoring/network-policies.yaml). A namespace-wide
// allow on one port is the shape that works.
func MetricsScrapeIngress(namespace, policyName string, podSelector map[string]string) *networkingv1.NetworkPolicy {
	return clusterPolicy(namespace, policyName, podSelector, networkingv1.NetworkPolicySpec{
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		Ingress: []networkingv1.NetworkPolicyIngressRule{{
			From: []networkingv1.NetworkPolicyPeer{{
				NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{namespaceName: MonitoringNamespace}},
			}},
			Ports: tcpPorts(int(DatabaseMetricsPort)),
		}},
	})
}
