package ecosystemoidc

import (
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// A jwt-bearer client (RFC 7523) is the one registry kind with no secret. One
// machine holds a P-256 private key; Janua holds the public half and one
// technical account bound to the client, and exchanges a signed assertion for
// a short-lived token of that account. Nothing here resolves, rotates or
// intakes a credential, and nothing here ever reads a private key: the only
// key material this file accepts is a PUBLIC JWK, and a file that carries
// anything else is refused before any network call.
//
// The run is a plan by default. Apply needs the plan's fingerprint, which pins
// the declaration, the organization, the key ids and everything observed in
// Janua, so what is applied is exactly what was reviewed.

// PublicJWK is a public EC P-256 signature key as Janua stores it.
type PublicJWK struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	Kid string `json:"kid"`
}

const (
	maxPublicJWKBytes = 4096
	// MaxJWTBearerKeys is two so a rotation can overlap; Janua refuses more.
	MaxJWTBearerKeys = 2
)

var (
	thumbprintShape = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	planHashShape   = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// ParsePublicJWK accepts exactly one public P-256 key. A private member, an
// unknown member, another curve, a point off the curve, or a kid that is not
// the key's own RFC 7638 thumbprint is refused. The message never echoes the
// file's content.
func ParsePublicJWK(data []byte) (PublicJWK, error) {
	refuse := func(why string) (PublicJWK, error) {
		return PublicJWK{}, fmt.Errorf("public JWK refused: %s", why)
	}
	if len(data) == 0 || len(data) > maxPublicJWKBytes {
		return refuse("empty or larger than 4096 bytes")
	}
	var members map[string]json.RawMessage
	if err := decodeProviderJSON(data, &members); err != nil {
		return refuse("not a single JSON object")
	}
	text := map[string]string{}
	for name, raw := range members {
		switch name {
		case "kty", "crv", "x", "y", "kid", "use", "alg":
			var value string
			if err := json.Unmarshal(raw, &value); err != nil || value == "" {
				return refuse("member " + name + " is not a string")
			}
			text[name] = value
		case "d", "p", "q", "dp", "dq", "qi", "k":
			return refuse("it carries private key material; only the public key is ever registered")
		default:
			return refuse("unsupported member")
		}
	}
	if text["kty"] != "EC" || text["crv"] != "P-256" {
		return refuse("only EC P-256 keys are accepted")
	}
	if use, ok := text["use"]; ok && use != "sig" {
		return refuse("not a signature key")
	}
	if alg, ok := text["alg"]; ok && alg != "ES256" {
		return refuse("not an ES256 key")
	}
	x, errX := base64.RawURLEncoding.DecodeString(text["x"])
	y, errY := base64.RawURLEncoding.DecodeString(text["y"])
	if errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
		return refuse("the public point is not a P-256 point")
	}
	if _, err := ecdh.P256().NewPublicKey(append(append([]byte{4}, x...), y...)); err != nil {
		return refuse("the public point is not on the P-256 curve")
	}
	key := PublicJWK{Kty: "EC", Crv: "P-256", X: text["x"], Y: text["y"]}
	key.Kid = key.thumbprint()
	if kid, ok := text["kid"]; ok && kid != key.Kid {
		return refuse("kid is not the key's RFC 7638 thumbprint")
	}
	return key, nil
}

// thumbprint is the RFC 7638 SHA-256 thumbprint: the required members in
// lexicographic order, no whitespace.
func (k PublicJWK) thumbprint() string {
	canonical := `{"crv":"` + k.Crv + `","kty":"` + k.Kty + `","x":"` + k.X + `","y":"` + k.Y + `"}`
	sum := sha256.Sum256([]byte(canonical))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// ReadPublicJWKFiles reads 1 or 2 distinct public keys.
func ReadPublicJWKFiles(paths []string) ([]PublicJWK, error) {
	if len(paths) == 0 || len(paths) > MaxJWTBearerKeys {
		return nil, fmt.Errorf("--public-jwk takes 1 key, or 2 while rotating")
	}
	seen := map[string]bool{}
	keys := make([]PublicJWK, 0, len(paths))
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxPublicJWKBytes {
			return nil, fmt.Errorf("--public-jwk: not a readable regular file of at most 4096 bytes")
		}
		// Read through a filesystem rooted at the file's own directory: the
		// name handed to it is a base name, never a path to walk.
		data, err := fs.ReadFile(os.DirFS(filepath.Dir(path)), filepath.Base(path))
		if err != nil {
			return nil, fmt.Errorf("--public-jwk: not a readable regular file of at most 4096 bytes")
		}
		key, err := ParsePublicJWK([]byte(strings.TrimSpace(string(data))))
		if err != nil {
			return nil, err
		}
		if seen[key.Kid] {
			return nil, fmt.Errorf("--public-jwk: the same key was given twice")
		}
		seen[key.Kid] = true
		keys = append(keys, key)
	}
	return keys, nil
}

// jwtBearerBinding is Janua's answer about a client's principal and key ids.
type jwtBearerBinding struct {
	ID             string `json:"id"`
	ClientID       string `json:"client_id"`
	OrganizationID string `json:"organization_id"`
	PrincipalSub   string `json:"principal_sub"`
	Created        bool   `json:"principal_created"`
	Keys           []struct {
		Kid string `json:"kid"`
		Alg string `json:"alg"`
	} `json:"keys"`
	TokenLifetimeSeconds int `json:"token_lifetime_seconds"`
}

func (b jwtBearerBinding) kids() []string {
	out := make([]string, 0, len(b.Keys))
	for _, key := range b.Keys {
		out = append(out, key.Kid)
	}
	sortStrings(out)
	return out
}

func validateBinding(b jwtBearerBinding, client remoteOAuthClient, spec JanuaClientSpec) error {
	if b.ID != client.ID || b.ClientID != client.ClientID || b.OrganizationID != spec.OrganizationID || !canonicalOrganization(b.PrincipalSub) || len(b.Keys) > MaxJWTBearerKeys {
		return fmt.Errorf("janua jwt-bearer binding differs from the selected client or organization")
	}
	for _, key := range b.Keys {
		if !thumbprintShape.MatchString(key.Kid) || key.Alg != "ES256" {
			return fmt.Errorf("janua jwt-bearer binding returned an unexpected key")
		}
	}
	return nil
}

// JWTBearerPlan is safe to print and to keep: identifiers and key ids only.
// There is no secret in this flow to leave out.
type JWTBearerPlan struct {
	PlatformID string `json:"platform_id"`
	// PlanSHA256 pins the declaration, the organization, the requested key
	// ids and everything observed in Janua. Apply must be given it back.
	PlanSHA256 string `json:"plan_sha256"`
	Applied    bool   `json:"applied"`
	Changed    bool   `json:"change_needed"`
	Audience   string `json:"audience"`
	// ClientID is Janua's public client id (jnc_...). Empty in a plan for a
	// client that does not exist yet.
	ClientID string `json:"client_id"`
	// PrincipalSub is the `sub` of every token the client receives. Empty in
	// a plan until the binding exists.
	PrincipalSub     string   `json:"principal_sub"`
	ClientExists     bool     `json:"client_exists"`
	BindingExists    bool     `json:"binding_exists"`
	ClientCreated    bool     `json:"client_created"`
	PrincipalCreated bool     `json:"principal_created"`
	KeyIDsBefore     []string `json:"key_ids_before"`
	KeyIDsAfter      []string `json:"key_ids_after"`
	// TokenLifetimeSeconds is Janua's own report, set once a binding exists.
	TokenLifetimeSeconds int    `json:"token_lifetime_seconds,omitempty"`
	Reason               string `json:"reason,omitempty"`
}

type jwtBearerObserved struct {
	client  *remoteOAuthClient
	binding *jwtBearerBinding
}

func jwtBearerFingerprint(platformID string, spec JanuaClientSpec, wanted []string, seen jwtBearerObserved) string {
	facts := map[string]interface{}{
		"platform": platformID, "name": spec.Name, "logical": spec.ClientKey, "audience": spec.Audience,
		"organization": spec.OrganizationID, "scopes": spec.AllowedScopes, "grants": spec.GrantTypes,
		"keys_wanted": wanted, "client": nil, "binding": nil,
	}
	if seen.client != nil {
		facts["client"] = map[string]interface{}{"id": seen.client.ID, "client_id": seen.client.ClientID}
	}
	if seen.binding != nil {
		facts["binding"] = map[string]interface{}{"principal": seen.binding.PrincipalSub, "keys": seen.binding.kids()}
	}
	raw, _ := json.Marshal(facts) // Go sorts map keys; the slices are already ordered.
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (c *JanuaClient) jwtBearerBindingPath(internalUUID string) string {
	return "/api/v1/oauth/clients/" + url.PathEscape(internalUUID) + "/jwt-bearer"
}

// observeJWTBearer reads the client and its binding with GETs only.
func (c *JanuaClient) observeJWTBearer(ctx context.Context, spec JanuaClientSpec) (jwtBearerObserved, error) {
	reader := *c
	reader.InternalAPIKey = ""
	reader.metadataOnly = true
	existing, err := reader.findExisting(ctx, spec)
	if err != nil {
		return jwtBearerObserved{}, fmt.Errorf("jwt-bearer inspection unavailable; no changes made")
	}
	if existing == nil {
		return jwtBearerObserved{}, nil
	}
	// No reconciliation for this kind: a row that differs from the reviewed
	// declaration is refused, never patched.
	if err := validateRemoteClient(*existing, spec); err != nil {
		return jwtBearerObserved{}, fmt.Errorf("existing Janua client differs from the jwt-bearer declaration or organization; no changes made")
	}
	var binding jwtBearerBinding
	status, err := reader.doJSON(ctx, http.MethodGet, c.jwtBearerBindingPath(existing.ID), nil, &binding, false)
	if status == http.StatusNotFound {
		return jwtBearerObserved{client: existing}, nil
	}
	if err != nil || status != http.StatusOK {
		return jwtBearerObserved{}, fmt.Errorf("jwt-bearer binding unreadable; no changes made")
	}
	if err := validateBinding(binding, *existing, spec); err != nil {
		return jwtBearerObserved{}, err
	}
	return jwtBearerObserved{client: existing, binding: &binding}, nil
}

// ProvisionJWTBearer plans, and with apply performs, the registration of one
// reviewed jwt-bearer client: the client row, its technical principal (created
// by Janua on the first binding, with its single membership in the client's
// organization) and its public keys. The given keys become the complete key
// set, so a key left out is revoked by the run.
//
// It needs a Janua platform-admin session and uses no internal key. It makes
// at most one POST (create) and one PUT (keys). An uncertain outcome is held:
// no retry, no undo; read the next plan first.
func (c *JanuaClient) ProvisionJWTBearer(ctx context.Context, reg *Registry, platformID string, keys []PublicJWK, expected string, apply bool, reason string) (JWTBearerPlan, error) {
	if reg == nil {
		return JWTBearerPlan{}, fmt.Errorf("missing OIDC registry")
	}
	platform, ok := reg.Platforms[platformID]
	if !ok || !platform.jwtBearer() {
		return JWTBearerPlan{}, fmt.Errorf("platform %q is not a reviewed jwt-bearer client", platformID)
	}
	if err := validatePlatform(platform); err != nil {
		return JWTBearerPlan{}, err
	}
	spec := platform.JanuaClient
	if !canonicalOrganization(spec.OrganizationID) {
		return JWTBearerPlan{}, fmt.Errorf("a jwt-bearer client needs --organization-id: its tokens speak for one account in one organization")
	}
	if len(keys) == 0 || len(keys) > MaxJWTBearerKeys {
		return JWTBearerPlan{}, fmt.Errorf("1 public key is required, or 2 while rotating")
	}
	if strings.TrimSpace(c.AdminToken) == "" {
		return JWTBearerPlan{}, fmt.Errorf("jwt-bearer provisioning requires a managed Janua platform-admin session")
	}
	if (expected != "" && !planHashShape.MatchString(expected)) || (apply && expected == "") {
		return JWTBearerPlan{}, fmt.Errorf("apply requires --expect-plan-sha256 from the reviewed fresh plan")
	}
	reason = strings.TrimSpace(reason)
	if apply && (len(reason) == 0 || len(reason) > 200 || strings.IndexFunc(reason, unicode.IsControl) >= 0) {
		return JWTBearerPlan{}, fmt.Errorf("apply requires a bounded single-line --reason")
	}
	wanted := make([]string, 0, len(keys))
	for _, key := range keys {
		if key.Kty != "EC" || key.Crv != "P-256" || key.Kid != key.thumbprint() || !thumbprintShape.MatchString(key.Kid) {
			return JWTBearerPlan{}, fmt.Errorf("public key was not produced by ParsePublicJWK")
		}
		wanted = append(wanted, key.Kid)
	}
	sortStrings(wanted)

	seen, err := c.observeJWTBearer(ctx, spec)
	if err != nil {
		return JWTBearerPlan{}, err
	}
	plan := JWTBearerPlan{
		PlatformID: platformID, Audience: spec.Audience, KeyIDsBefore: []string{}, KeyIDsAfter: wanted,
		ClientExists: seen.client != nil, BindingExists: seen.binding != nil,
		PlanSHA256: jwtBearerFingerprint(platformID, spec, wanted, seen),
	}
	if seen.client != nil {
		plan.ClientID = seen.client.ClientID
	}
	if seen.binding != nil {
		plan.PrincipalSub = seen.binding.PrincipalSub
		plan.KeyIDsBefore = seen.binding.kids()
		plan.TokenLifetimeSeconds = seen.binding.TokenLifetimeSeconds
	}
	plan.Changed = seen.client == nil || seen.binding == nil || !sameStrings(plan.KeyIDsBefore, wanted)
	if expected != "" && expected != plan.PlanSHA256 {
		return JWTBearerPlan{}, fmt.Errorf("jwt-bearer plan changed since it was reviewed; no changes made")
	}
	if !apply || !plan.Changed {
		return plan, nil
	}

	client := seen.client
	if client == nil {
		body := map[string]interface{}{
			"name": spec.Name, "description": spec.Description, "audience": spec.Audience,
			"client_key":     spec.ClientKey, // pragma: allowlist secret -- logical registration key; not a credential
			"allowed_scopes": spec.AllowedScopes, "grant_types": spec.GrantTypes, "is_confidential": true,
			"organization_id": spec.OrganizationID,
		}
		var created remoteOAuthClient
		status, err := c.doJSON(ctx, http.MethodPost, "/api/v1/oauth/clients", body, &created, false)
		if err != nil {
			if status == 0 || status >= 500 || (status >= 200 && status < 300) {
				return JWTBearerPlan{}, c.heldCreate(ctx, spec)
			}
			return JWTBearerPlan{}, fmt.Errorf("janua jwt-bearer registration: %w", err)
		}
		// Janua mints no secret for this grant. One in the response means the
		// server is not the reviewed one: stop, and keep nothing of it.
		if status != http.StatusCreated || created.ClientSecret != nil || validateRemoteClient(created, spec) != nil { // pragma: allowlist secret -- nil-only guard on a decoded response; no credential literal.
			return JWTBearerPlan{}, &HeldRegistrationError{Discovery: "jwt-bearer registration returned an unexpected contract"}
		}
		client = &created
		plan.ClientCreated = true
		plan.ClientID = created.ClientID
	}

	held := fmt.Errorf("jwt-bearer key binding HELD for client %s; read a fresh plan before any retry; no automatic rollback", client.ClientID)
	var bound jwtBearerBinding
	status, err := c.doJSON(ctx, http.MethodPut, c.jwtBearerBindingPath(client.ID), map[string]interface{}{"keys": keys}, &bound, false)
	if err != nil {
		if status >= 400 && status < 500 {
			return JWTBearerPlan{}, fmt.Errorf("janua refused the jwt-bearer key binding for client %s: %w", client.ClientID, err)
		}
		return JWTBearerPlan{}, held
	}
	if (status != http.StatusOK && status != http.StatusCreated) || validateBinding(bound, *client, spec) != nil || !sameStrings(bound.kids(), wanted) {
		return JWTBearerPlan{}, held
	}
	if seen.binding != nil && (status != http.StatusOK || bound.PrincipalSub != seen.binding.PrincipalSub) {
		// An existing binding keeps its principal: a changed one is not a key update.
		return JWTBearerPlan{}, held
	}
	// Read back what Janua now holds; the PUT response alone is not the proof.
	after, err := c.observeJWTBearer(ctx, spec)
	if err != nil || after.client == nil || after.binding == nil || after.client.ID != client.ID || after.binding.PrincipalSub != bound.PrincipalSub || !sameStrings(after.binding.kids(), wanted) {
		return JWTBearerPlan{}, held
	}
	plan.Applied = true
	plan.Reason = reason
	plan.PrincipalSub = after.binding.PrincipalSub
	plan.PrincipalCreated = seen.binding == nil
	plan.TokenLifetimeSeconds = after.binding.TokenLifetimeSeconds
	return plan, nil
}
