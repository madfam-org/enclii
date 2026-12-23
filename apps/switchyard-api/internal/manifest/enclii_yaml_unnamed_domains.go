package manifest

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// UnnamedDomain is a `domains` item that declares no hostname.
//
// The two manifest kinds spell the hostname differently: a Service document
// reads `name:`, a Project document reads `host:` under spec.services[]. An
// item written with any other key (`domain:` is the usual one) decoded to a
// domain with an empty name and no error. Everything downstream then treated
// "" as a hostname: the status config gained a row with no name and the URL
// `https://`, which the page drops, and onboarding reported a failure that
// named nothing.
//
// The parser sets such an item aside here, so Spec.Domains only ever holds
// hostnames, and callers report it with Problem.
//
// The hostname found under the other key is kept to say what was written. It
// is NOT provisioned: a manifest whose hostnames were never read may describe
// hosts that are served through another route today, and starting to manage
// their DNS and tunnel routes is a decision for whoever owns the manifest.
type UnnamedDomain struct {
	// Field locates the item, e.g. `spec.domains[0]`.
	Field string
	// ExpectedKey is the key this kind of document reads the hostname from.
	ExpectedKey string
	// WrittenKey and WrittenHost are the key the item used instead and its
	// value. Both are empty when the item carries no hostname at all.
	WrittenKey  string
	WrittenHost string
}

// Problem says what is wrong with the item and how to write it.
func (u UnnamedDomain) Problem() string {
	if u.WrittenHost == "" {
		return fmt.Sprintf("%s has no `%s`, so it declares no hostname", u.Field, u.ExpectedKey)
	}
	return fmt.Sprintf("%s has no `%s`: it says `%s: %s`, which Enclii does not read here; write `%s: %s`",
		u.Field, u.ExpectedKey, u.WrittenKey, u.WrittenHost, u.ExpectedKey, u.WrittenHost)
}

// UnnamedDomainProblems lists every item without a hostname across a
// manifest's documents, each prefixed with the document that declares it.
func UnnamedDomainProblems(documents []*EncliiYAML) []string {
	var problems []string
	for _, doc := range documents {
		if doc == nil {
			continue
		}
		for _, item := range doc.Spec.UnnamedDomains {
			problems = append(problems, DocumentNames([]*EncliiYAML{doc})[0]+": "+item.Problem())
		}
	}
	return problems
}

// setAsideUnnamedDomains moves the items without a hostname out of
// Spec.Domains and into Spec.UnnamedDomains. It runs after hostnames are
// canonicalised, so a name made of spaces counts as missing.
func setAsideUnnamedDomains(config *EncliiYAML, spec *yaml.Node) {
	config.Spec.UnnamedDomains = findUnnamedDomains(config.Kind, spec)

	var named []EncliiYAMLDomain
	for _, domain := range config.Spec.Domains {
		if domain.Name != "" {
			named = append(named, domain)
		}
	}
	config.Spec.Domains = named
}

// findUnnamedDomains reads the document's nodes rather than its decoded form,
// because the decoded form has already lost the keys it did not know. The
// document has decoded successfully by now, so a part that does not fit these
// shapes is something the schema ignores, and it is ignored here too.
func findUnnamedDomains(kind string, spec *yaml.Node) []UnnamedDomain {
	if kind != KindProject {
		var service struct {
			Domains []yaml.Node `yaml:"domains"`
		}
		_ = spec.Decode(&service)
		return unnamedDomainItems("spec.domains", "name", service.Domains)
	}

	var project struct {
		Services []yaml.Node `yaml:"services"`
	}
	_ = spec.Decode(&project)

	var unnamed []UnnamedDomain
	for i := range project.Services {
		var service struct {
			Domains []yaml.Node `yaml:"domains"`
		}
		_ = project.Services[i].Decode(&service)
		unnamed = append(unnamed, unnamedDomainItems(
			fmt.Sprintf("spec.services[%d].domains", i), "host", service.Domains)...)
	}
	return unnamed
}

func unnamedDomainItems(field, expectedKey string, items []yaml.Node) []UnnamedDomain {
	var unnamed []UnnamedDomain
	for i := range items {
		var keys struct {
			Name   yaml.Node `yaml:"name"`
			Host   yaml.Node `yaml:"host"`
			Domain yaml.Node `yaml:"domain"`
		}
		_ = items[i].Decode(&keys)
		written := map[string]string{
			"name":   hostnameIn(&keys.Name),
			"host":   hostnameIn(&keys.Host),
			"domain": hostnameIn(&keys.Domain),
		}
		if written[expectedKey] != "" {
			continue
		}

		item := UnnamedDomain{Field: fmt.Sprintf("%s[%d]", field, i), ExpectedKey: expectedKey}
		for _, key := range []string{"domain", "host", "name"} {
			if written[key] != "" {
				item.WrittenKey, item.WrittenHost = key, written[key]
				break
			}
		}
		unnamed = append(unnamed, item)
	}
	return unnamed
}

// hostnameIn returns a scalar's value in canonical form, or "" for a missing,
// null or non-scalar node.
func hostnameIn(node *yaml.Node) string {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	if node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
		return ""
	}
	return CanonicalHostname(node.Value)
}
