package api

import (
	"context"
	"fmt"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/netpolicy"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// The NetworkPolicy rule of the preflight.
//
// A project may ship its own NetworkPolicies: the network section of
// enclii.yaml cannot express every rule a project needs (a database operator
// in another namespace, the Kubernetes API, an address range), and Kubernetes
// adds policies up, so two policies with different names never fight. Two
// owners of one name do: Argo CD restores the project's version and onboarding
// writes its own. So the rule refuses a project policy only when Enclii writes
// that same name, or when it targets another namespace.

const (
	policySourceNamespace = "the deny rule it creates in every project namespace"
	policySourceGenerated = "generated from the network section of enclii.yaml"
)

// encliiPolicyNames maps every NetworkPolicy name onboarding writes in the
// namespace to where it comes from. The names are read from the generated
// policies, never rebuilt here, so the rule cannot drift from the generator.
func encliiPolicyNames(namespace, projectName string, network *manifest.EncliiYAMLNetwork) (map[string]string, error) {
	names := map[string]string{k8s.DefaultDenyPolicyName: policySourceNamespace}
	if network == nil {
		return names, nil // The network_policies step does not run.
	}
	generated, err := netpolicy.GeneratePolicies(namespace, projectName, convertNetworkSpec(network))
	if err != nil {
		return nil, err
	}
	policies, err := netpolicy.ParsePolicies(generated)
	if err != nil {
		return nil, err
	}
	for i := range policies {
		names[policies[i].Name] = policySourceGenerated
	}
	return names, nil
}

// checkProjectNetworkPolicies applies the rule to the manifests. enclii.yaml
// is read at the same ref onboarding reads it.
func (h *Handler) checkProjectNetworkPolicies(ctx context.Context, repoFullName, projectName, namespace string, objects []admissionObject) []types.PreflightIssue {
	var policies []admissionObject
	for _, item := range objects {
		if kind, _ := item.Object["kind"].(string); kind == "NetworkPolicy" {
			policies = append(policies, item)
		}
	}
	if len(policies) == 0 {
		return nil
	}

	var names map[string]string
	documents, err := manifest.ReadDocuments(ctx, h.config.GitHubToken, repoFullName, "HEAD")
	if err == nil {
		names, err = encliiPolicyNames(namespace, projectName, manifest.MergedNetwork(documents))
	}
	if err != nil {
		// Unknown is not "no clash".
		return []types.PreflightIssue{{File: "enclii.yaml", Kind: "unknown", Name: "unknown",
			Message: fmt.Sprintf("could not tell which NetworkPolicies Enclii writes, so a clash with the project's own cannot be ruled out: %v", err)}}
	}
	return networkPolicyClashes(policies, names, namespace)
}

func networkPolicyClashes(policies []admissionObject, encliiNames map[string]string, namespace string) []types.PreflightIssue {
	var violations []types.PreflightIssue
	for _, item := range policies {
		metadata, _ := item.Object["metadata"].(map[string]interface{})
		name, _ := metadata["name"].(string)
		target, _ := metadata["namespace"].(string)

		var message string
		if target != "" && target != namespace {
			message = fmt.Sprintf("NetworkPolicy targets namespace %q; a project may only ship policies for its own namespace, %q.", target, namespace)
		} else if source, clash := encliiNames[name]; clash {
			message = fmt.Sprintf("Enclii writes a NetworkPolicy with this name itself (%s). With two owners, Argo CD restores this version and onboarding writes the other. Rename this resource or remove it.", source)
		} else {
			continue
		}
		violations = append(violations, types.PreflightIssue{File: item.File, Kind: "NetworkPolicy", Name: name, Message: message})
	}
	return violations
}
