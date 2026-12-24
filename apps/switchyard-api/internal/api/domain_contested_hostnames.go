package api

import (
	"fmt"
	"strings"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
)

// contestedHostname is a hostname that Service documents of one manifest
// declare for different services.
type contestedHostname struct {
	Hostname string
	Services []string
}

// Reason says why the hostname was left out, and what to change.
func (c contestedHostname) Reason() string {
	return fmt.Sprintf("declared by more than one service (%s), so it was provisioned for none of them; declare it under one",
		strings.Join(c.Services, ", "))
}

// withholdContestedHostnames sets aside every hostname that more than one
// service of the manifest declares, and returns the documents without them.
//
// Each service's hostnames are provisioned in a pass of their own, at the same
// time as the others', and a hostname routes to one service. Which one a
// contested hostname ended up on was whichever pass wrote last: it could
// change from one push to the next with nothing in the manifest changing. The
// manifest does not say which is meant, so none is chosen, and a route the
// hostname already has is left as it is.
//
// The input is not modified. A document that declares nothing contested is
// returned as it came.
func withholdContestedHostnames(documents []*manifest.EncliiYAML) (kept []*manifest.EncliiYAML, contested []contestedHostname) {
	claims := map[string]*contestedHostname{}
	var order []string
	for _, doc := range manifest.ServiceDocuments(documents) {
		service := strings.TrimSpace(doc.Metadata.Name)
		if service == "" {
			continue // names no service, so it claims nothing for one
		}
		for _, domain := range doc.Spec.Domains {
			host := canonicalDomain(domain.Name)
			if host == "" {
				continue
			}
			claim, seen := claims[host]
			if !seen {
				claim = &contestedHostname{Hostname: host}
				claims[host] = claim
				order = append(order, host)
			}
			if !namesService(claim.Services, service) {
				claim.Services = append(claim.Services, service)
			}
		}
	}
	for _, host := range order {
		if len(claims[host].Services) > 1 {
			contested = append(contested, *claims[host])
		} else {
			delete(claims, host)
		}
	}
	if len(contested) == 0 {
		return documents, nil
	}

	kept = make([]*manifest.EncliiYAML, 0, len(documents))
	for _, doc := range documents {
		if !doc.IsService() {
			kept = append(kept, doc)
			continue
		}
		narrowed := *doc
		narrowed.Spec.Domains = nil
		for _, domain := range doc.Spec.Domains {
			if _, disputed := claims[canonicalDomain(domain.Name)]; !disputed {
				narrowed.Spec.Domains = append(narrowed.Spec.Domains, domain)
			}
		}
		kept = append(kept, &narrowed)
	}
	return kept, contested
}

func namesService(services []string, name string) bool {
	for _, service := range services {
		if normalizeServiceKey(service) == normalizeServiceKey(name) {
			return true
		}
	}
	return false
}
