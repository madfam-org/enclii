package ecosystemoidc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ScopeHolder is the allowlisted public metadata of one Janua client that
// holds the audited scope, plus whether the embedded registry declares it.
type ScopeHolder struct {
	ID             string   `json:"id"`
	ClientID       string   `json:"client_id"`
	Name           string   `json:"name"`
	Audience       *string  `json:"audience"`
	OrganizationID *string  `json:"organization_id"`
	GrantTypes     []string `json:"grant_types"`
	IsConfidential bool     `json:"is_confidential"`
	IsActive       bool     `json:"is_active"`
	Declared       bool     `json:"declared"`
	Platform       string   `json:"platform,omitempty"`
	Reason         string   `json:"reason,omitempty"`
}

// ScopeHoldersReport answers "which Janua clients carry this scope, and does
// the registry declare each of them". Listed is the read-proof: how many
// clients the inventory returned in total.
type ScopeHoldersReport struct {
	Scope      string        `json:"scope"`
	Listed     int           `json:"listed"`
	Holders    int           `json:"holders"`
	Declared   int           `json:"declared"`
	Undeclared int           `json:"undeclared"`
	Clients    []ScopeHolder `json:"clients"`
}

// ValidateAuditScope accepts exactly the scope tokens the registry validator
// accepts for allowed_scopes (one namespace:action token, or a reserved
// standalone OIDC scope). Whitespace, commas and lists are refused.
func ValidateAuditScope(scope string) error {
	if !boundedText(scope, 128) || strings.ContainsAny(scope, " \t,") {
		return fmt.Errorf("--scope must be one OAuth scope token")
	}
	switch scope {
	case "openid", "profile", "email", "offline_access", "api", "admin":
		return nil
	}
	if !scopeShape.MatchString(scope) {
		return fmt.Errorf("--scope must be one OAuth scope token")
	}
	return nil
}

// ScopeHolders pages Janua's full admin inventory with the managed admin
// session and reports every client whose allowed_scopes contains scope
// exactly, detail-read for its organization. It issues admin GETs only (the
// metadata-only transport refuses anything else, the internal API key and any
// credential-bearing response). Any unreadable page, a page-limit overrun or
// an empty inventory is an error with no partial report: "read nothing" must
// never look like "found nothing".
func (c *JanuaClient) ScopeHolders(ctx context.Context, reg *Registry, scope string) (ScopeHoldersReport, error) {
	if err := ValidateAuditScope(scope); err != nil {
		return ScopeHoldersReport{}, err
	}
	if reg == nil || len(reg.Platforms) == 0 {
		return ScopeHoldersReport{}, fmt.Errorf("embedded OIDC registry unavailable")
	}
	if strings.TrimSpace(c.AdminToken) == "" {
		return ScopeHoldersReport{}, fmt.Errorf("scope audit requires a managed Janua admin session")
	}
	reader := *c
	reader.InternalAPIKey = ""
	reader.metadataOnly = true

	listed := 0
	var holding []remoteOAuthClient
	walk, err := reader.eachInventoryClient(ctx, func(item remoteOAuthClient) error {
		listed++
		if slices.Contains(item.AllowedScopes, scope) {
			holding = append(holding, item)
		}
		return nil
	})
	if errors.Is(err, errInventoryPageLimit) {
		return ScopeHoldersReport{}, fmt.Errorf("scope audit refused: Janua client inventory exceeded page limit; no partial result")
	}
	if err != nil {
		return ScopeHoldersReport{}, fmt.Errorf("scope audit refused: Janua client inventory unreadable; no partial result")
	}
	if listed == 0 {
		return ScopeHoldersReport{}, fmt.Errorf("scope audit refused: Janua inventory listed=0; an empty inventory is never a clean audit")
	}
	// Prove the read was complete: every page reported the same total and the
	// walk visited exactly that many clients. Janua pages by offset, so a
	// client created or deleted between pages can shift a row past the walk.
	if !walk.TotalPresent || walk.TotalChanged || listed != walk.Total {
		return ScopeHoldersReport{}, fmt.Errorf("scope audit refused: Janua inventory read incomplete or changed during the read (listed=%d, reported total=%d); no partial result, run it again", listed, walk.Total)
	}

	report := ScopeHoldersReport{Scope: scope, Listed: listed, Clients: []ScopeHolder{}}
	for _, selected := range holding {
		actual, err := reader.detailClient(ctx, selected)
		if err != nil {
			return ScopeHoldersReport{}, fmt.Errorf("scope audit refused: Janua client detail unreadable; no partial result")
		}
		if !canonicalOrganization(actual.ID) || !returnedClientShape.MatchString(actual.ClientID) || !slices.Contains(actual.AllowedScopes, scope) {
			return ScopeHoldersReport{}, fmt.Errorf("scope audit refused: Janua client detail differs from its inventory row; no partial result")
		}
		holder := ScopeHolder{
			ID: actual.ID, ClientID: actual.ClientID, Name: actual.Name, Audience: actual.Audience,
			OrganizationID: actual.OrganizationID, GrantTypes: actual.GrantTypes,
			IsConfidential: actual.IsConfidential, IsActive: actual.IsActive,
		}
		holder.Platform = declaringPlatform(reg, scope, *actual)
		report.Clients = append(report.Clients, holder)
	}
	// A registry platform declares ONE client. When more than one live client
	// matches the same platform, none of them is counted as declared.
	matches := map[string]int{}
	for _, h := range report.Clients {
		if h.Platform != "" {
			matches[h.Platform]++
		}
	}
	for i := range report.Clients {
		if p := report.Clients[i].Platform; p != "" && matches[p] > 1 {
			report.Clients[i].Platform = ""
			report.Clients[i].Reason = fmt.Sprintf("more than one live client matches platform %s", p)
		}
		report.Clients[i].Declared = report.Clients[i].Platform != ""
		if report.Clients[i].Declared {
			report.Declared++
		} else {
			report.Undeclared++
		}
	}
	report.Holders = len(report.Clients)
	return report, nil
}

// declaringPlatform returns the registry platform that declares scope and
// describes this live client, or "". A pinned platform matches only by its
// pinned client_id; an unpinned one only by exact name. Either way the
// audience, organization, confidentiality, grant types, exact scope set and
// redirect URIs must match too, so a lookalike row, or the right row holding
// more than it declares, is never counted as declared.
func declaringPlatform(reg *Registry, scope string, actual remoteOAuthClient) string {
	for _, id := range reg.PlatformIDs() {
		spec := reg.Platforms[id].JanuaClient
		if !slices.Contains(spec.AllowedScopes, scope) {
			continue
		}
		if spec.ClientID != "" {
			if actual.ClientID != spec.ClientID {
				continue
			}
		} else if actual.Name != spec.Name {
			continue
		}
		if actual.Audience == nil || *actual.Audience != spec.Audience {
			continue
		}
		if (spec.OrganizationID == "") != (actual.OrganizationID == nil) ||
			(actual.OrganizationID != nil && *actual.OrganizationID != spec.OrganizationID) {
			continue
		}
		if actual.IsConfidential != spec.confidential() || !sameStrings(actual.GrantTypes, spec.GrantTypes) ||
			!sameStrings(actual.AllowedScopes, spec.AllowedScopes) || !sameStrings(actual.RedirectURIs, spec.RedirectURIs) {
			continue
		}
		return id
	}
	return ""
}

// FormatScopeHoldersHuman renders one line per holder and a summary line.
func FormatScopeHoldersHuman(r ScopeHoldersReport) string {
	var b strings.Builder
	for _, h := range r.Clients {
		platform := h.Platform
		if platform == "" {
			platform = "-"
		}
		fmt.Fprintf(&b, "holder declared=%t platform=%s id=%s client_id=%s name=%q audience=%s organization_id=%s grant_types=%s confidential=%t active=%t\n",
			h.Declared, platform, h.ID, h.ClientID, h.Name, optional(h.Audience), optional(h.OrganizationID),
			strings.Join(h.GrantTypes, ","), h.IsConfidential, h.IsActive)
		if h.Reason != "" {
			fmt.Fprintf(&b, "  reason=%q\n", h.Reason)
		}
	}
	fmt.Fprintf(&b, "scope=%s listed=%d holders=%d declared=%d undeclared=%d\n", r.Scope, r.Listed, r.Holders, r.Declared, r.Undeclared)
	return b.String()
}

func optional(s *string) string {
	if s == nil {
		return "-"
	}
	return *s
}
