package api

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// A manifest that writes `domain:` where a Service document reads `name:`. One
// document gets every item wrong, the other declares one hostname correctly.
const unnamedDomainsManifest = `
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme-web
  project: acme
spec:
  domains:
    - domain: acme.example.test
    - domain: www.acme.example.test
---
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: acme-api
  project: acme
spec:
  domains:
    - name: api.acme.example.test
    - domain: ws.acme.example.test
`

func parsedManifest(t *testing.T, content string) []*manifest.EncliiYAML {
	t.Helper()
	documents, err := manifest.ParseEncliiYAMLDocuments([]byte(content))
	require.NoError(t, err)
	return documents
}

// Without a `status:` block the rows come from the domains. An item with no
// hostname used to become a row with no name and the URL `https://`.
func TestStatusEntriesSkipDomainItemsWithoutAHostname(t *testing.T) {
	documents := parsedManifest(t, unnamedDomainsManifest)

	require.Empty(t, statusEntriesForDocument(documents[0], "example-org/acme"))

	entries := statusEntriesForDocument(documents[1], "example-org/acme")
	require.Len(t, entries, 1)
	require.Equal(t, "api.acme.example.test", entries[0].Name)
	require.Equal(t, "https://api.acme.example.test", entries[0].URL)
}

// The same rule in the reader that writes the onboarding snapshot, for a
// `status:` block that is on and lists no entries.
func TestOnboardingSnapshotSkipsDomainItemsWithoutAHostname(t *testing.T) {
	h, _, cleanup := newSQLMockHandler(t)
	defer cleanup()

	content := strings.ReplaceAll(unnamedDomainsManifest, "spec:\n", "spec:\n  status:\n    enabled: true\n")
	documents := parsedManifest(t, content)

	entries, err := h.registerStatusEntries(context.Background(), "acme", documents[0])
	require.NoError(t, err)
	require.Empty(t, entries)

	entries, err = h.registerStatusEntries(context.Background(), "acme", documents[1])
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "api.acme.example.test", entries[0].Name)
}

// Every item is wrong: the step names each one, and no lookup or record is made
// for the hostnames they carry (the SQL mock expects no query at all).
func TestOnboardingFailsAStepForDomainItemsWithoutAHostname(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	project := &types.Project{ID: uuid.New(), Name: "acme", Slug: "acme"}
	documents := parsedManifest(t, strings.Replace(unnamedDomainsManifest,
		"- name: api.acme", "- domain: api.acme", 1))

	var steps []stepResult
	lines := h.provisionDomainsFromManifest(context.Background(), &steps, project, "acme", "example-org/acme", documents)

	step := onlyStep(t, steps, "manifest_domains")
	require.Equal(t, "failed", step.Status)
	require.False(t, step.Critical)
	require.Contains(t, step.Detail, "4 domain item(s)")
	require.Contains(t, step.Detail, "Service/acme-web: spec.domains[0] has no `name`: it says `domain: acme.example.test`")
	require.Contains(t, step.Detail, "Service/acme-api: spec.domains[1] has no `name`: it says `domain: ws.acme.example.test`")
	require.Equal(t, "partial", computeOnboardStatus(steps))
	require.Empty(t, lines)
	require.NoError(t, mock.ExpectationsWereMet())
}

// One item is wrong in a single-document manifest: the correct hostname goes
// through as before, under its own step.
func TestOnboardingStillProvisionsTheNamedDomains(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	project := &types.Project{ID: uuid.New(), Name: "acme", Slug: "acme"}
	const host = "api.acme.example.test"
	expectProjectServices(mock, project.ID, map[uuid.UUID]string{uuid.New(): "acme-api"})
	expectDomainRecordExists(mock, host, false)
	expectNoEnvironment(mock, project.ID, "staging")

	documents := parsedManifest(t, strings.Replace(unnamedDomainsManifest,
		"- name: "+host, "- name: "+host+"\n      environment: staging", 1))[1:]

	var steps []stepResult
	lines := h.provisionDomainsFromManifest(context.Background(), &steps, project, "acme", "example-org/acme", documents)

	require.Len(t, steps, 2)
	require.Equal(t, "manifest_domains", steps[0].Name)
	require.Contains(t, steps[0].Detail, "1 domain item(s)")
	require.Equal(t, "domain_provisioning", steps[1].Name)
	require.Contains(t, steps[1].Detail, "1 of 1 declared hostname(s)")
	require.Len(t, lines, 1)
	require.Contains(t, lines[0], host)
	require.NoError(t, mock.ExpectationsWereMet())
}

// A push routes the hostname that is declared and nothing else.
func TestPushBindsOnlyTheNamedDomains(t *testing.T) {
	services := []*types.Service{
		{ID: uuid.New(), Name: "acme-web"},
		{ID: uuid.New(), Name: "acme-api"},
	}

	bindings, _ := pushDomainBindings(context.Background(), services, parsedManifest(t, unnamedDomainsManifest))

	require.Len(t, bindings, 1)
	require.Equal(t, "acme-api", bindings[0].Service.Name)
	require.Equal(t, []string{"api.acme.example.test"}, bindings[0].Hostnames())
}

// The reconcile plan carries the item as a skip under the hostname it was
// given, so a run scoped to that hostname says why nothing happened.
func TestReconcilePlanExplainsADomainItemWithoutAHostname(t *testing.T) {
	document := parsedManifest(t, unnamedDomainsManifest)[1]
	registry := &fakeDomainRegistry{registered: map[string]bool{}}

	plan := planDeclaredDomains(context.Background(), registry, "acme-api", document)

	require.Equal(t, declaredDomainCreate, planEntryFor(t, plan, "api.acme.example.test").Action)
	entry := planEntryFor(t, plan, "ws.acme.example.test")
	require.Equal(t, declaredDomainSkip, entry.Action)
	require.Contains(t, entry.Reason, "write `name: ws.acme.example.test`")
	require.Equal(t, 1, registry.calls, "only the declared hostname is looked up")

	scoped := filterPlanToHostname(plan, "ws.acme.example.test")
	require.Len(t, scoped.Entries, 1)
	require.False(t, scoped.Mutating())
}
