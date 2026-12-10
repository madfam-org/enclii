package ecosystemoidc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

type clientKind uint8

const (
	humanClient clientKind = iota + 1
	machineClient
	// jwtBearerClient has no shared credential. It signs RFC 7523 assertions with a
	// private key that never leaves its machine, and Janua holds the public
	// half. See jwt_bearer.go.
	jwtBearerClient
)

// GrantRFC7523 is the RFC 7523 jwt-bearer grant. In Janua it is a reserved grant type:
// only a platform admin registers a client that names it.
const GrantRFC7523 = "urn:ietf:params:oauth:grant-type:jwt-bearer"

var scopeShape = regexp.MustCompile(`^[a-z][a-z0-9._-]*:[a-z][a-z0-9_-]*$`)
var pinnedClientShape = regexp.MustCompile(`^jnc_[A-Za-z0-9_-]{8,56}$`)
var returnedClientShape = regexp.MustCompile(`^jnc_[A-Za-z0-9_-]+$`)

func boundedText(s string, max int) bool {
	return s != "" && len(s) <= max && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n")
}
func canonicalOrganization(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id.String() == s && id != uuid.Nil
}
func distinct(values []string, maxItems, maxBytes int) bool {
	if len(values) > maxItems {
		return false
	}
	seen := make(map[string]bool, len(values))
	for _, s := range values {
		if !boundedText(s, maxBytes) || seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}
func (s JanuaClientSpec) kind() (clientKind, error) {
	if !distinct(s.GrantTypes, 2, 64) {
		return 0, fmt.Errorf("invalid or duplicate OAuth grants")
	}
	if sameStrings(s.GrantTypes, []string{"client_credentials"}) {
		return machineClient, nil
	}
	if sameStrings(s.GrantTypes, []string{"authorization_code"}) || sameStrings(s.GrantTypes, []string{"authorization_code", "refresh_token"}) {
		return humanClient, nil
	}
	if sameStrings(s.GrantTypes, []string{GrantRFC7523}) {
		return jwtBearerClient, nil
	}
	return 0, fmt.Errorf("OAuth grants must declare an ordinary code client, a machine client or a jwt-bearer client, never a mix")
}
func validateClientSpec(s JanuaClientSpec) error {
	kind, err := s.kind()
	if err != nil {
		return err
	}
	if !boundedText(s.Name, 255) || strings.ContainsAny(s.Name, "/\\") || !boundedText(s.Audience, 255) || (s.ClientKey != "" && !boundedText(s.ClientKey, 255)) {
		return fmt.Errorf("invalid OAuth client identity or audience")
	}
	if len(s.Description) > 1000 || len(s.WebsiteURL) > 500 || !utf8.ValidString(s.Description) || !utf8.ValidString(s.WebsiteURL) {
		return fmt.Errorf("client metadata exceeds supported schema")
	}
	if s.ClientID != "" && !pinnedClientShape.MatchString(s.ClientID) {
		return fmt.Errorf("invalid pinned Janua client identity")
	}
	if s.OrganizationID != "" && !canonicalOrganization(s.OrganizationID) {
		return fmt.Errorf("organization must be a canonical nonzero UUID")
	}
	if !distinct(s.RedirectURIs, 64, 2048) || !distinct(s.AllowedScopes, 128, 128) || len(s.AllowedScopes) == 0 {
		return fmt.Errorf("invalid or duplicate callback/scopes")
	}
	for _, scope := range s.AllowedScopes {
		switch scope {
		case "openid", "profile", "email", "offline_access", "api", "admin":
		default:
			if !scopeShape.MatchString(scope) {
				return fmt.Errorf("invalid OAuth scope shape")
			}
		}
	}
	if kind == machineClient {
		if !s.confidential() || len(s.RedirectURIs) != 0 {
			return fmt.Errorf("machine clients must be confidential with no callbacks")
		}
	} else if kind == jwtBearerClient {
		// The shape Janua re-checks at every token request.
		if !s.confidential() || len(s.RedirectURIs) != 0 || !sameStrings(s.AllowedScopes, []string{"openid"}) || s.ClientID != "" || s.WebsiteURL != "" {
			return fmt.Errorf("jwt-bearer clients must be confidential with no callbacks, no pin and exactly the openid scope")
		}
	} else {
		if len(s.RedirectURIs) == 0 {
			return fmt.Errorf("ordinary code clients require callbacks")
		}
		for _, callback := range s.RedirectURIs {
			u, err := url.Parse(callback)
			if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
				return fmt.Errorf("invalid OAuth callback")
			}
		}
	}
	return nil
}
func validatePlatform(p Platform) error {
	if err := validateClientSpec(p.JanuaClient); err != nil {
		return err
	}
	if p.jwtBearer() {
		// Nothing about this client is secret, and its organization is given at
		// provision time, never declared in this public registry.
		if p.IntakeTarget != "" || p.SessionIntakeTarget != "" || len(p.IntakeKeyMap) != 0 || p.LocalDelivery != nil {
			return fmt.Errorf("jwt-bearer client has nothing to deliver; it takes no intake target, key map or local delivery")
		}
		return nil
	}
	if !p.publicLogin() && !boundedText(p.IntakeTarget, 255) {
		return fmt.Errorf("confidential client requires an intake target")
	}
	if p.IntakeTarget != "" && !boundedText(p.IntakeTarget, 255) {
		return fmt.Errorf("invalid intake target")
	}
	for key, source := range p.IntakeKeyMap {
		if !boundedText(key, 255) || !boundedText(source, 2048) {
			return fmt.Errorf("invalid intake key map")
		}
	}
	if len(p.IntakeKeyMap) > 0 {
		if _, err := canonicalIntakeKeyNames(mapKeys(p.IntakeKeyMap)); err != nil {
			return err
		}
	}

	return nil
}

// WithOrganization changes ONLY tenant scope in an embedded reviewed profile.
// The CLI rejects mutable registry/all combinations before calling this method.
// A UUID declaration is not proof of membership or permission to create it.
func (r *Registry) WithOrganization(platformID, organization string) (*Registry, error) {
	if !canonicalOrganization(organization) {
		return nil, fmt.Errorf("--organization-id must be a canonical nonzero UUID")
	}
	p, ok := r.Platforms[platformID]
	if !ok {
		return nil, fmt.Errorf("unknown platform")
	}
	kind, err := p.JanuaClient.kind()
	if err != nil || (kind != humanClient && kind != jwtBearerClient) {
		return nil, fmt.Errorf("organization override requires an ordinary reviewed code profile or a jwt-bearer profile")
	}
	if p.JanuaClient.OrganizationID != "" && p.JanuaClient.OrganizationID != organization {
		return nil, fmt.Errorf("reviewed profile already belongs to a different organization")
	}
	p.JanuaClient.OrganizationID = organization
	if err := validatePlatform(p); err != nil {
		return nil, err
	}
	result := &Registry{Issuer: r.Issuer, Platforms: make(map[string]Platform, len(r.Platforms))}
	for key, value := range r.Platforms {
		result.Platforms[key] = value
	}
	result.Platforms[platformID] = p
	return result, nil
}

func validateRemoteIdentity(r remoteOAuthClient, s JanuaClientSpec) error {
	id, err := uuid.Parse(r.ID)
	if err != nil || id == uuid.Nil || id.String() != r.ID || !returnedClientShape.MatchString(r.ClientID) || len(r.ClientID) > 64 || !r.IsActive || r.Name != s.Name || !r.organizationPresent || r.IsConfidential != s.confidential() {
		return fmt.Errorf("janua client identity, active state or confidentiality differs from declaration")
	}
	if s.ClientID != "" && r.ClientID != s.ClientID {
		return fmt.Errorf("janua client differs from pinned identity")
	}
	if (s.OrganizationID == "" && r.OrganizationID != nil) || (s.OrganizationID != "" && (r.OrganizationID == nil || *r.OrganizationID != s.OrganizationID)) {
		return fmt.Errorf("janua client organization differs; refusing adoption or rebinding")
	}
	actualKind, err := (JanuaClientSpec{GrantTypes: r.GrantTypes}).kind()
	expectedKind, _ := s.kind()
	if err != nil || actualKind != expectedKind {
		return fmt.Errorf("janua client grant kind differs; refusing human/machine conversion")
	}
	return nil
}
func validateRemoteClient(r remoteOAuthClient, s JanuaClientSpec) error {
	if !s.confidential() && r.ClientSecret != nil {
		return fmt.Errorf("public client returned an unexpected credential")
	}
	if err := validateRemoteIdentity(r, s); err != nil {
		return err
	}
	if r.Audience == nil || *r.Audience != s.Audience || !sameStrings(r.RedirectURIs, s.RedirectURIs) || !sameStrings(r.AllowedScopes, s.AllowedScopes) || !sameStrings(r.GrantTypes, s.GrantTypes) {
		return fmt.Errorf("janua returned callback, audience, scope or grants differ from declaration")
	}
	return nil
}

// Native admin lists omit organization_id; only detail responses attest it.
func (r *remoteOAuthClient) UnmarshalJSON(data []byte) error {
	type plain remoteOAuthClient
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return fmt.Errorf("invalid Janua client response")
	}
	for _, key := range []string{"id", "client_id", "name", "audience", "redirect_uris", "allowed_scopes", "grant_types", "is_confidential", "is_active"} {
		value, ok := keys[key]
		if !ok || (key != "audience" && bytes.Equal(bytes.TrimSpace(value), []byte("null"))) {
			return fmt.Errorf("partial Janua client response")
		}
	}
	var value plain
	if err := json.Unmarshal(data, &value); err != nil {
		return fmt.Errorf("invalid Janua client response types")
	}
	*r = remoteOAuthClient(value)
	_, r.organizationPresent = keys["organization_id"]
	return nil
}

// Bounded transport calls this before typed decoding. Reject duplicate keys,
// invalid UTF-8 and trailing JSON, without returning response content.
func decodeProviderJSON(data []byte, out interface{}) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("invalid provider JSON")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 32 {
			return fmt.Errorf("provider JSON is too deep")
		}
		token, err := d.Token()
		if err != nil {
			return fmt.Errorf("invalid provider JSON")
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return fmt.Errorf("invalid provider JSON")
				}
				name, ok := key.(string)
				if !ok || seen[name] {
					return fmt.Errorf("duplicate provider JSON field")
				}
				seen[name] = true
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
		case '[':
			for d.More() {
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("invalid provider JSON")
		}
		if _, err = d.Token(); err != nil {
			return fmt.Errorf("invalid provider JSON")
		}
		return nil
	}
	if err := walk(0); err != nil {
		return err
	}
	if d.More() {
		return fmt.Errorf("trailing provider JSON")
	}
	if _, err := d.Token(); err == nil {
		return fmt.Errorf("trailing provider JSON")
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("invalid provider response types")
	}
	return nil
}

const opsAgentsCompanyOrg = "1a6233ef-185f-43ee-9181-e2591fbb2643"

type localDeliveryContract struct {
	service  string
	audience string
	scope    string
}

// localDeliveryPlatforms names the fixed workstation destinations from the
// November 22 and 23 owner rulings. The Wave 2 entries additionally pin the
// Janua audience and scope before the existing intake and Keychain sequence.
var localDeliveryPlatforms = map[string]localDeliveryContract{
	"ops-agents-dhanam-cogs":        {service: "madfam-ops-agents-dhanam-cogs"},
	"ops-agents-karafiel-cogs":      {service: "madfam-ops-agents-karafiel-cogs"},
	"ops-agents-converge-dash-cogs": {service: "madfam-ops-agents-converge-dash-cogs", audience: "converge-dash", scope: "converge-dash-cogs:read"},
	"ops-agents-pravara-cogs":       {service: "madfam-ops-agents-pravara-cogs", audience: "pravara-api", scope: "pravara-cogs:read"},
	"ops-agents-nauta-cogs":         {service: "madfam-ops-agents-nauta-cogs", audience: "nauta-api", scope: "nauta-cogs:read"},
	"ops-agents-enclii-cogs":        {service: "madfam-ops-agents-enclii-cogs", audience: "janua.dev", scope: "enclii-cogs:read"},
	"ops-agents-phynd-crm-pipeline": {service: "madfam-ops-agents-phynd-crm-pipeline", audience: "phynd-crm", scope: "phynd-crm-pipeline:read"},
}

// validateLocalDelivery refuses local_delivery anywhere but a reviewed
// platform, with any service but its reviewed one, or on a client that is not
// a confidential machine client delivered through Vault intake.
func validateLocalDelivery(id string, p Platform) error {
	if p.LocalDelivery == nil {
		return nil
	}
	want, ok := localDeliveryPlatforms[id]
	if !ok {
		return fmt.Errorf("platform %q: local_delivery is reserved for reviewed ops-agents clients", id)
	}
	if p.LocalDelivery.MacOSKeychain != want.service {
		return fmt.Errorf("platform %q: local_delivery.macos_keychain must be %q", id, want.service)
	}
	client := p.JanuaClient
	kind, err := client.kind()
	if err != nil || kind != machineClient || !client.confidential() || !boundedText(p.IntakeTarget, 255) || p.SessionIntakeTarget != "" {
		return fmt.Errorf("platform %q: local_delivery needs a confidential machine client with one Vault intake target", id)
	}
	if want.scope == "" {
		return nil
	}
	identityMatches := client.Name == id && client.ClientKey == id // pragma: allowlist secret -- registry key is the public profile name
	if !identityMatches || client.OrganizationID != opsAgentsCompanyOrg || client.Audience != want.audience ||
		!sameStrings(client.AllowedScopes, []string{want.scope}) || len(client.RedirectURIs) != 0 {
		return fmt.Errorf("platform %q: local_delivery needs the reviewed MADFAM machine identity, audience and single read scope", id)
	}
	slug := strings.TrimPrefix(id, "ops-agents-")
	keyPrefix := strings.ReplaceAll(slug, "-", "_")
	if p.IntakeTarget != "ops-agents/"+slug+"-client" || len(p.IntakeKeyMap) != 2 ||
		p.IntakeKeyMap[keyPrefix+"_client_id"] != "client_id" || p.IntakeKeyMap[keyPrefix+"_client_secret"] != "client_secret" {
		return fmt.Errorf("platform %q: local_delivery needs the reviewed ops-agents intake target and credential accounts", id)
	}
	return nil
}
