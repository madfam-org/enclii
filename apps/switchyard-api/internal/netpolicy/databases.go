package netpolicy

import (
	"bytes"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	sigsyaml "sigs.k8s.io/yaml"
)

// cnpgClusterNameMax is CloudNativePG's own limit for a Cluster's name.
const cnpgClusterNameMax = 50

// DatabaseSpec declares a CloudNativePG cluster that a project runs in its own
// namespace, from its own manifests.
//
// Such a cluster needs access that `network.services` and `network.custom`
// cannot express, and that a project may not write itself (no NetworkPolicy in
// project manifests): the operator and monitoring come in from other
// namespaces, and the instances go out to the Kubernetes API and to the store
// of their backups. All of it follows from the cluster's name, so the project
// declares only what Enclii cannot know: who its clients are, and whether it
// sends backups out.
type DatabaseSpec struct {
	Name    string   // name of the Cluster in the project's namespace
	Clients []string // names in network.services that may open connections
	Backups bool     // the cluster archives to an object store over HTTPS
}

// resolveDatabases checks the declared databases and returns the services with
// each one's databases attached. Nothing is guessed: a name nobody declared is
// an error, because a policy for the wrong pods is an outage or an opening.
func resolveDatabases(spec NetworkSpec) ([]ServiceSpec, error) {
	services := append([]ServiceSpec(nil), spec.Services...)
	byName := map[string]int{}
	for i, svc := range services {
		if _, repeated := byName[svc.Name]; !repeated {
			byName[svc.Name] = i
		}
	}
	seen := map[string]bool{}
	for _, db := range spec.Databases {
		if problems := validation.IsDNS1123Label(db.Name); len(problems) > 0 || len(db.Name) > cnpgClusterNameMax {
			return nil, fmt.Errorf("network.databases: %q is not a Cluster name (lowercase letters, digits and hyphens, at most %d characters)", db.Name, cnpgClusterNameMax)
		}
		if seen[db.Name] {
			return nil, fmt.Errorf("network.databases: %q is declared twice", db.Name)
		}
		seen[db.Name] = true
		if len(db.Clients) == 0 {
			return nil, fmt.Errorf("network.databases: %q has no clients, so nothing could connect to it", db.Name)
		}
		client := map[string]bool{}
		for _, name := range db.Clients {
			i, ok := byName[name]
			if !ok {
				return nil, fmt.Errorf("network.databases: client %q of %q is not in network.services", name, db.Name)
			}
			if client[name] {
				return nil, fmt.Errorf("network.databases: client %q of %q is listed twice", name, db.Name)
			}
			client[name] = true
			services[i].databases = append(services[i].databases, db.Name)
		}
	}
	return services, nil
}

// databasePolicies are the policies of one declared cluster.
func databasePolicies(namespace string, db DatabaseSpec, services []ServiceSpec) []*networkingv1.NetworkPolicy {
	self := map[string]string{CNPGClusterLabel: db.Name}
	itself := networkingv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{MatchLabels: self}}

	var clients []networkingv1.NetworkPolicyPeer
	for _, name := range db.Clients {
		for _, svc := range services {
			if svc.Name == name {
				clients = append(clients, networkingv1.NetworkPolicyPeer{PodSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{svc.effectiveLabel(): svc.Name},
				}})
				break
			}
		}
	}

	udp, tcp, dns := corev1.ProtocolUDP, corev1.ProtocolTCP, intstr.FromInt(53)
	policies := []*networkingv1.NetworkPolicy{
		clusterPolicy(namespace, db.Name+"-database-ingress", self, networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress: []networkingv1.NetworkPolicyIngressRule{
				{From: clients, Ports: tcpPorts(postgresPort)},
				// Instances replicate from each other, and the primary asks the
				// others on the status port whether it is isolated.
				{From: []networkingv1.NetworkPolicyPeer{itself}, Ports: tcpPorts(postgresPort, CNPGInstanceStatusPort)},
			},
		}),
		clusterPolicy(namespace, db.Name+"-database-egress", self, networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{
				{Ports: []networkingv1.NetworkPolicyPort{{Protocol: &udp, Port: &dns}, {Protocol: &tcp, Port: &dns}}},
				{To: []networkingv1.NetworkPolicyPeer{itself}, Ports: tcpPorts(postgresPort, CNPGInstanceStatusPort)},
			},
		}),
		CNPGControlPlaneEgress(namespace, db.Name),
		CNPGOperatorIngress(namespace, db.Name),
		MetricsScrapeIngress(namespace, db.Name+"-metrics-ingress", self),
	}
	if db.Backups {
		policies = append(policies, CNPGBackupEgress(namespace, db.Name))
	}
	return policies
}

// renderPolicy writes one typed policy as a YAML document with the labels every
// generated policy carries.
func renderPolicy(buf *bytes.Buffer, policy *networkingv1.NetworkPolicy, labels map[string]string) error {
	plain := make(map[string]string, len(labels))
	for key, value := range labels {
		plain[key] = strings.Trim(value, `"`) // the templates quote by hand
	}
	out, err := sigsyaml.Marshal(map[string]interface{}{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]interface{}{"name": policy.Name, "namespace": policy.Namespace, "labels": plain},
		"spec":       policy.Spec,
	})
	if err != nil {
		return err
	}
	buf.Write(out)
	return nil
}
