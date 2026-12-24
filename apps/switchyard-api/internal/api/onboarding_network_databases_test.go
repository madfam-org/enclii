package api

import (
	"strings"
	"testing"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/netpolicy"
)

// `network.databases` survives the whole way from enclii.yaml to the policies:
// parsed from any document, merged, converted and generated.
func TestNetworkDatabasesReachTheGeneratedPolicies(t *testing.T) {
	docs, err := manifest.ParseEncliiYAMLDocuments([]byte(`apiVersion: enclii.dev/v1
kind: Service
metadata: {name: shop, project: shop}
spec:
  network:
    services:
      - {name: shop, label: app.kubernetes.io/name, port: 8080, ingress: [cloudflare-tunnel]}
---
apiVersion: enclii.dev/v1
kind: Service
metadata: {name: shop-jobs, project: shop}
spec:
  network:
    services:
      - {name: shop-jobs, label: app.kubernetes.io/name}
    databases:
      - {name: shop-db, clients: [shop, shop-jobs], backups: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	merged := manifest.MergedNetwork(append(docs, docs[1])) // a document repeated during a migration
	if len(merged.Databases) != 1 {
		t.Fatalf("merged databases = %+v, want one", merged.Databases)
	}
	out, err := netpolicy.GeneratePolicies("shop", "shop", convertNetworkSpec(merged))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"shop-db-database-ingress", "shop-db-database-egress", "shop-db-control-plane",
		"shop-db-operator-ingress", "shop-db-metrics-ingress", "shop-db-backup-egress",
		"shop-egress", "shop-jobs-egress",
	} {
		if !strings.Contains(string(out), "name: "+name+"\n") {
			t.Errorf("%s was not generated", name)
		}
	}
}
