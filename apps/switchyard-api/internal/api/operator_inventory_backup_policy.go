package api

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

const (
	policyRehearsalKey = "enclii.dev/backup-policy-rehearsal"
	policyService      = "backup-policy-echo"
	databaseSelector   = "app=postgres,app.kubernetes.io/name=postgres,app.kubernetes.io/component=database,app.kubernetes.io/part-of=enclii"
)

type backupPolicyInventory struct {
	ObservedAt       string          `json:"observed_at"`
	Present          map[string]bool `json:"present"`
	Pods             int             `json:"pods"`
	Slices           int             `json:"endpoint_slices"`
	AllAbsent        bool            `json:"all_absent"`
	DatabaseFamilies []string        `json:"database_families"`
	Colocated        bool            `json:"colocated"`
	ListenerMatches  bool            `json:"listener_matches"`
}

// Count terminating objects and orphans even after loss of a controller or label.
func fixtureDependent(m metav1.PartialObjectMetadata, slice bool) bool {
	if strings.HasPrefix(m.Name, "backup-policy-") {
		return true
	}
	if slice && m.Labels[discovery.LabelServiceName] == policyService {
		return true
	}
	if _, ok := m.Labels[policyRehearsalKey]; ok {
		return true
	}
	for _, o := range m.OwnerReferences {
		if (slice && o.Kind == "Service" && o.Name == policyService) || (!slice && o.Kind == "Job" && strings.HasPrefix(o.Name, "backup-policy-")) {
			return true
		}
	}
	return false
}

func readBackupPolicy(ctx context.Context, c kubernetes.Interface) (backupPolicyInventory, error) {
	var empty backupPolicyInventory
	state := backupPolicyInventory{Present: map[string]bool{}, DatabaseFamilies: []string{}}
	owners := map[string]types.UID{}
	dependents := map[types.UID]string{}
	for _, t := range []struct {
		client              rest.Interface
		resource, name, key string
	}{
		{c.BatchV1().RESTClient(), "jobs", "backup-policy-echo-job", "echo_job"},
		{c.BatchV1().RESTClient(), "jobs", "backup-policy-allowed-job", "allowed_job"},
		{c.BatchV1().RESTClient(), "jobs", "backup-policy-control-job", "control_job"},
		{c.CoreV1().RESTClient(), "configmaps", "backup-policy-rehearsal", "config_map"},
		{c.CoreV1().RESTClient(), "services", policyService, "service"},
		{c.NetworkingV1().RESTClient(), "networkpolicies", "backup-policy-echo-isolation", "echo_policy"},
		{c.NetworkingV1().RESTClient(), "networkpolicies", "backup-policy-allowed-isolation", "allowed_policy"},
		{c.NetworkingV1().RESTClient(), "networkpolicies", "backup-policy-control-isolation", "control_policy"},
		{c.CoreV1().RESTClient(), "pods", "", ""},
		{c.DiscoveryV1().RESTClient(), "endpointslices", "", ""},
	} {
		items, err := fixedBackupMetadata(ctx, t.client, t.resource, t.name)
		if err != nil {
			return empty, err
		}
		if t.name != "" {
			state.Present[t.key] = len(items) > 0
			if len(items) == 1 && items[0].DeletionTimestamp == nil {
				owners[t.name] = items[0].UID
			}
			continue
		}
		slice := t.resource == "endpointslices"
		for _, m := range items {
			if fixtureDependent(m, slice) {
				dependents[m.UID] = m.Name
				if slice {
					state.Slices++
				} else {
					state.Pods++
				}
			}
		}
	}
	state.AllAbsent = state.Pods == 0 && state.Slices == 0
	for _, present := range state.Present {
		state.AllAbsent = state.AllAbsent && !present
	}
	// Status is used only in memory. Never return addresses, names or specs.
	db, err := c.CoreV1().Pods("data").List(ctx, metav1.ListOptions{LabelSelector: databaseSelector})
	if err != nil {
		return empty, err
	}
	if !completePolicyList(db.ListMeta) {
		return empty, errors.New("incomplete database observation")
	}
	if len(db.Items) == 1 && readyPolicyPod(&db.Items[0]) {
		ips := policyAddresses(&db.Items[0])
		for _, family := range []string{"IPv4", "IPv6"} {
			if _, ok := ips[family]; ok {
				state.DatabaseFamilies = append(state.DatabaseFamilies, family)
			}
		}
		if len(ips) > 0 && state.Pods > 0 && len(owners) == 8 {
			clients, err := c.CoreV1().Pods("data").List(ctx, metav1.ListOptions{LabelSelector: policyRehearsalKey})
			if err != nil {
				return empty, err
			}
			slices, err := c.DiscoveryV1().EndpointSlices("data").List(ctx, metav1.ListOptions{LabelSelector: discovery.LabelServiceName + "=" + policyService})
			if err != nil {
				return empty, err
			}
			if !completePolicyList(clients.ListMeta) || !completePolicyList(slices.ListMeta) {
				return empty, errors.New("incomplete fixture observation")
			}
			// Counts alone cannot distinguish a replacement during the read.
			stable := len(dependents) == state.Pods+state.Slices
			for _, p := range clients.Items {
				stable = stable && p.Name != "" && dependents[p.UID] == p.Name
				delete(dependents, p.UID)
			}
			for _, s := range slices.Items {
				stable = stable && s.Name != "" && dependents[s.UID] == s.Name
				delete(dependents, s.UID)
			}
			if stable && len(dependents) == 0 && len(clients.Items) == state.Pods && len(slices.Items) == state.Slices {
				state.Colocated, state.ListenerMatches = policyPlacement(&db.Items[0], clients.Items, slices.Items, owners)
			}
		}
	}
	state.ObservedAt = time.Now().UTC().Format(time.RFC3339)
	return state, nil
}

func completePolicyList(m metav1.ListMeta) bool {
	return m.ResourceVersion != "" && m.Continue == "" && (m.RemainingItemCount == nil || *m.RemainingItemCount == 0)
}

func readyPolicyPod(p *core.Pod) bool {
	if p.Namespace != "data" || p.UID == "" || p.DeletionTimestamp != nil || p.Status.Phase != core.PodRunning || p.Spec.NodeName == "" {
		return false
	}
	for _, c := range p.Status.Conditions {
		if c.Type == core.PodReady {
			return c.Status == core.ConditionTrue
		}
	}
	return false
}

func policyAddresses(p *core.Pod) map[string]string {
	out := map[string]string{}
	for _, v := range p.Status.PodIPs {
		a, err := netip.ParseAddr(v.IP)
		if err != nil || a.Is4In6() || !a.IsGlobalUnicast() || a.Zone() != "" {
			return nil
		}
		k := "IPv6"
		if a.Is4() {
			k = "IPv4"
		}
		if _, ok := out[k]; ok {
			return nil
		}
		out[k] = a.String()
	}
	return out
}

// A listener-only stage can be verified before either client runs.
func policyPlacement(db *core.Pod, pods []core.Pod, slices []discovery.EndpointSlice, owners map[string]types.UID) (bool, bool) {
	families := policyAddresses(db)
	byRole := map[string]*core.Pod{}
	for i := range pods {
		p := &pods[i]
		role := p.Labels[policyRehearsalKey]
		o := metav1.GetControllerOf(p)
		if role != "allowed" && role != "control" && role != "echo" {
			return false, false
		}
		if !readyPolicyPod(p) || byRole[role] != nil || p.Spec.NodeName != db.Spec.NodeName || o == nil || o.Kind != "Job" || o.Name != "backup-policy-"+role+"-job" || o.UID == "" || o.UID != owners[o.Name] {
			return false, false
		}
		ips := policyAddresses(p)
		if len(ips) == 0 || len(ips) != len(families) {
			return false, false
		}
		for k := range families {
			if ips[k] == "" {
				return false, false
			}
		}
		byRole[role] = p
	}
	echo := byRole["echo"]
	if echo == nil {
		return false, false
	}
	together := len(byRole) == 3
	want := policyAddresses(echo)
	for i := range slices {
		s := &slices[i]
		o := metav1.GetControllerOf(s)
		if s.Namespace != "data" || s.DeletionTimestamp != nil || o == nil || o.Kind != "Service" || o.Name != policyService || o.UID == "" || o.UID != owners[policyService] || s.Labels[discovery.LabelServiceName] != policyService || len(s.Endpoints) != 1 || len(s.Ports) != 1 {
			return together, false
		}
		e := s.Endpoints[0]
		port := s.Ports[0]
		family := string(s.AddressType)
		if port.Protocol == nil || *port.Protocol != core.ProtocolTCP || port.Port == nil || *port.Port != 18080 || e.TargetRef == nil || e.TargetRef.Kind != "Pod" || e.TargetRef.Namespace != "data" || e.TargetRef.UID != echo.UID || e.TargetRef.Name != echo.Name || e.Conditions.Ready == nil || !*e.Conditions.Ready || e.Conditions.Terminating != nil && *e.Conditions.Terminating || len(e.Addresses) != 1 || want[family] == "" || want[family] != e.Addresses[0] {
			return together, false
		}
		delete(want, family)
	}
	return together, len(want) == 0
}
