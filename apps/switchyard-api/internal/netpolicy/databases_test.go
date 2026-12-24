package netpolicy

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
)

func shopSpec() NetworkSpec {
	return NetworkSpec{
		Services: []ServiceSpec{
			{Name: "shop", Label: "app.kubernetes.io/name", Port: 8080, Ingress: []string{"cloudflare-tunnel"}, Egress: []string{"https"}},
			{Name: "shop-jobs", Label: "app.kubernetes.io/name"},
			{Name: "shop-web", Label: "app.kubernetes.io/name", Port: 3000, Ingress: []string{"cloudflare-tunnel"}},
		},
		Databases: []DatabaseSpec{{Name: "shop-db", Clients: []string{"shop", "shop-jobs"}, Backups: true}},
	}
}

// allowed lists all a pod may reach (egress) or be reached by (ingress) under
// every generated policy together, which is what the cluster enforces.
func allowed(t *testing.T, spec NetworkSpec, labels map[string]string, dir networkingv1.PolicyType) []string {
	t.Helper()
	var policies []networkingv1.NetworkPolicy
	for _, policy := range decodePolicies(t, spec) {
		policies = append(policies, policy)
	}
	isolated, access := effectiveAccess(policies, labels, dir)
	if !isolated {
		t.Fatalf("no %s policy selects %v", dir, labels)
	}
	out := make([]string, 0, len(access))
	for _, a := range access {
		out = append(out, a.String())
	}
	sort.Strings(out)
	return out
}

func assertAllowed(t *testing.T, what string, got, want []string) {
	t.Helper()
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %s\nwant %s", what, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
}

func TestDatabase_ExactlyTheAccessItNeeds(t *testing.T) {
	database := map[string]string{CNPGClusterLabel: "shop-db"}

	assertAllowed(t, "into the database", allowed(t, shopSpec(), database, networkingv1.PolicyTypeIngress), []string{
		"TCP/5432 ↔ pods{app.kubernetes.io/name=shop}",
		"TCP/5432 ↔ pods{app.kubernetes.io/name=shop-jobs}",
		"TCP/5432 ↔ pods{cnpg.io/cluster=shop-db}",
		"TCP/8000 ↔ pods{cnpg.io/cluster=shop-db}",
		"TCP/8000 ↔ namespaces{kubernetes.io/metadata.name=cnpg-system} pods{app.kubernetes.io/name=cloudnative-pg}",
		"TCP/9187 ↔ namespaces{kubernetes.io/metadata.name=monitoring}",
	})
	assertAllowed(t, "out of the database", allowed(t, shopSpec(), database, networkingv1.PolicyTypeEgress), []string{
		"UDP/53 ↔ anywhere",
		"TCP/53 ↔ anywhere",
		"TCP/5432 ↔ pods{cnpg.io/cluster=shop-db}",
		"TCP/8000 ↔ pods{cnpg.io/cluster=shop-db}",
		"TCP/443 ↔ cidr 10.0.0.0/8",
		"TCP/6443 ↔ cidr 10.0.0.0/8",
		"TCP/6443 ↔ anywhere",
		"TCP/443 ↔ cidr 0.0.0.0/0 except 10.0.0.0/8,172.16.0.0/12,192.168.0.0/16",
	})
}

func TestDatabase_OnlyItsClientsReachIt(t *testing.T) {
	name := func(value string) map[string]string { return map[string]string{"app.kubernetes.io/name": value} }

	assertAllowed(t, "shop", allowed(t, shopSpec(), name("shop"), networkingv1.PolicyTypeEgress), []string{
		"UDP/53 ↔ anywhere", "TCP/53 ↔ anywhere", "TCP/443 ↔ anywhere",
		"TCP/5432 ↔ pods{cnpg.io/cluster=shop-db}",
	})
	// A client that declares no egress of its own still finds its database.
	assertAllowed(t, "shop-jobs", allowed(t, shopSpec(), name("shop-jobs"), networkingv1.PolicyTypeEgress), []string{
		"UDP/53 ↔ anywhere", "TCP/53 ↔ anywhere",
		"TCP/5432 ↔ pods{cnpg.io/cluster=shop-db}",
	})
	assertAllowed(t, "shop-web", allowed(t, shopSpec(), name("shop-web"), networkingv1.PolicyTypeEgress), []string{})
}

func TestDatabase_BackupsAreOptIn(t *testing.T) {
	spec := shopSpec()
	spec.Databases[0].Backups = false
	policies := decodePolicies(t, spec)
	if _, ok := policies["shop-db-backup-egress"]; ok {
		t.Fatal("a database that declares no backups must not get HTTPS to public addresses")
	}
	if _, ok := decodePolicies(t, shopSpec())["shop-db-backup-egress"]; !ok {
		t.Fatal("a database that declares backups must reach its object store")
	}
}

// Two databases in one project stay apart.
func TestDatabase_ClientsOfOneDoNotReachTheOther(t *testing.T) {
	spec := shopSpec()
	spec.Databases = []DatabaseSpec{
		{Name: "shop-db", Clients: []string{"shop"}},
		{Name: "jobs-db", Clients: []string{"shop-jobs"}},
	}
	for client, want := range map[string]string{"shop": "shop-db", "shop-jobs": "jobs-db"} {
		var reached []string
		for _, a := range allowed(t, spec, map[string]string{"app.kubernetes.io/name": client}, networkingv1.PolicyTypeEgress) {
			if strings.HasPrefix(a, "TCP/5432") {
				reached = append(reached, a)
			}
		}
		assertAllowed(t, client, reached, []string{"TCP/5432 ↔ pods{cnpg.io/cluster=" + want + "}"})
	}
}

func TestDatabase_GeneratedLabelsAndTheApplyPath(t *testing.T) {
	out, err := GeneratePolicies("shop", "shop", shopSpec())
	if err != nil {
		t.Fatal(err)
	}
	// ParsePolicies is what the narrowing guard reads; it must see them all.
	policies, err := ParsePolicies(out)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, policy := range policies {
		if !strings.HasPrefix(policy.Name, "shop-db-") {
			continue
		}
		found++
		want := map[string]string{
			"app.kubernetes.io/managed-by": "enclii",
			"app.kubernetes.io/component":  "network-policy",
			"enclii.dev/generated":         "true",
			"enclii.dev/project":           "shop",
		}
		if !reflect.DeepEqual(policy.Labels, want) || policy.Namespace != "shop" {
			t.Errorf("%s: labels %v in %q", policy.Name, policy.Labels, policy.Namespace)
		}
	}
	if found != 6 {
		t.Errorf("found %d policies of the database, want 6", found)
	}
}

// A project without databases gets byte for byte what it got before.
func TestDatabase_NothingChangesForOtherProjects(t *testing.T) {
	spec := shopSpec()
	spec.Databases = nil
	out, err := GeneratePolicies("shop", "shop", spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), CNPGClusterLabel) || strings.Contains(string(out), "database") {
		t.Fatalf("a project that declares no database got rules for one:\n%s", out)
	}
	if _, ok := decodePolicies(t, spec)["shop-jobs-egress"]; ok {
		t.Fatal("a service with no egress and no database must get no egress policy")
	}
}

func TestDatabase_RefusesWhatItCannotResolve(t *testing.T) {
	for name, tc := range map[string]struct {
		databases []DatabaseSpec
		want      string
	}{
		"no name":            {[]DatabaseSpec{{Clients: []string{"shop"}}}, "is not a Cluster name"},
		"a name with yaml":   {[]DatabaseSpec{{Name: "db\n  labels", Clients: []string{"shop"}}}, "is not a Cluster name"},
		"a name too long":    {[]DatabaseSpec{{Name: strings.Repeat("a", 51), Clients: []string{"shop"}}}, "is not a Cluster name"},
		"declared twice":     {[]DatabaseSpec{{Name: "db", Clients: []string{"shop"}}, {Name: "db", Clients: []string{"shop"}}}, "declared twice"},
		"no clients":         {[]DatabaseSpec{{Name: "db"}}, "has no clients"},
		"an unknown client":  {[]DatabaseSpec{{Name: "db", Clients: []string{"shpo"}}}, "is not in network.services"},
		"a repeated client":  {[]DatabaseSpec{{Name: "db", Clients: []string{"shop", "shop"}}}, "is listed twice"},
		"a client by spaces": {[]DatabaseSpec{{Name: "db", Clients: []string{" shop"}}}, "is not in network.services"},
	} {
		t.Run(name, func(t *testing.T) {
			spec := shopSpec()
			spec.Databases = tc.databases
			out, err := GeneratePolicies("shop", "shop", spec)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one that says %q", err, tc.want)
			}
			if out != nil {
				t.Fatal("a refused declaration must generate nothing, not a part")
			}
		})
	}
}
