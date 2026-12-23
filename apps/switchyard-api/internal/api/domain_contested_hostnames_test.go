package api

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// Two services of one manifest declaring a hostname used to race for it.
func TestPushProvisionsAContestedHostnameForNoService(t *testing.T) {
	web := &types.Service{ID: uuid.New(), Name: "web"}
	api := &types.Service{ID: uuid.New(), Name: "api"}
	production := func(host string) manifest.EncliiYAMLDomain {
		return manifest.EncliiYAMLDomain{Name: host, Environment: "production"}
	}
	documents := []*manifest.EncliiYAML{
		serviceManifest("web", production("app.example.com"), production("shared.example.com")),
		serviceManifest("api", production("Shared.example.com"), production("api.example.com")),
	}

	bindings, skipped := pushDomainBindings(context.Background(), []*types.Service{web, api}, documents)

	got := map[string][]string{}
	for _, binding := range bindings {
		got[binding.Service.Name] = binding.Hostnames()
	}
	if want := map[string][]string{"web": {"app.example.com"}, "api": {"api.example.com"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("bound = %v, want %v", got, want)
	}
	want := "shared.example.com: declared by more than one service (web, api), so it was provisioned for none of them; declare it under one"
	if len(skipped) != 1 || skipped[0] != want {
		t.Errorf("skipped = %q, want [%q]", skipped, want)
	}
	if len(documents[0].Spec.Domains) != 2 || len(documents[1].Spec.Domains) != 2 {
		t.Error("the parsed manifest was modified")
	}
}

func TestWithholdContestedHostnamesLeavesAnUncontestedManifestAlone(t *testing.T) {
	domain := manifest.EncliiYAMLDomain{Name: "app.example.com", Environment: "production"}
	for name, documents := range map[string][]*manifest.EncliiYAML{
		"different hostnames":              {serviceManifest("web", domain), serviceManifest("api", manifest.EncliiYAMLDomain{Name: "api.example.com"})},
		"one service in two documents":     {serviceManifest("web", domain), serviceManifest("Web", domain)},
		"entries that carry no hostname":   {serviceManifest("web", manifest.EncliiYAMLDomain{}), serviceManifest("api", manifest.EncliiYAMLDomain{})},
		"a document that names no service": {serviceManifest("web", domain), serviceManifest("", domain)},
	} {
		t.Run(name, func(t *testing.T) {
			kept, contested := withholdContestedHostnames(documents)
			if len(contested) != 0 || !reflect.DeepEqual(kept, documents) {
				t.Errorf("kept = %v contested = %v, want the documents as they came", kept, contested)
			}
		})
	}
}

// Onboarding lists the contested hostname, fails the step, and never asks the
// registry about it.
func TestOnboardingFailsTheStepForAContestedHostname(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()
	project := &types.Project{ID: uuid.New(), Name: "fixture-app", Slug: "fixture-app"}
	domain := manifest.EncliiYAMLDomain{Name: "shared.example.com", Environment: "production"}

	var steps []stepResult
	lines := h.provisionDomainsFromManifest(context.Background(), &steps, project, "fixture-app", "example/fixture-app",
		[]*manifest.EncliiYAML{serviceManifest("web", domain), serviceManifest("api", domain)})

	const reason = "declared by more than one service (web, api), so it was provisioned for none of them; declare it under one"
	if step := onlyStep(t, steps, "domain_provisioning"); step.Status != "failed" || step.Critical || step.Detail != "shared.example.com: "+reason {
		t.Errorf("step = %+v, want a failed, non-critical step naming the hostname", step)
	}
	if want := "shared.example.com (not provisioned: " + reason + ")"; len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %q, want [%q]", lines, want)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}
