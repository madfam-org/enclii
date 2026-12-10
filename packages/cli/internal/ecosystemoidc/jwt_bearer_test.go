package ecosystemoidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	acceptancePlatform = "crea-sim-aceptacion"
	fixtureOrg         = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	fixtureClientUUID  = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	fixturePrincipal   = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
)

// newKeyJWK makes a fresh P-256 key and returns its PUBLIC JWK as JSON plus
// the private scalar, which only the refusal tests use.
func newKeyJWK(t *testing.T) (public map[string]string, d string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	raw, err := key.PublicKey.ECDH()
	require.NoError(t, err)
	point := raw.Bytes() // 0x04 || X || Y
	encode := base64.RawURLEncoding.EncodeToString
	private, err := key.ECDH()
	require.NoError(t, err)
	return map[string]string{"kty": "EC", "crv": "P-256", "x": encode(point[1:33]), "y": encode(point[33:])}, encode(private.Bytes())
}

func parsedKey(t *testing.T) PublicJWK {
	t.Helper()
	public, _ := newKeyJWK(t)
	raw, _ := json.Marshal(public)
	key, err := ParsePublicJWK(raw)
	require.NoError(t, err)
	return key
}

func acceptanceRegistry(t *testing.T) *Registry {
	t.Helper()
	reg, err := LoadRegistry("")
	require.NoError(t, err)
	scoped, err := reg.WithOrganization(acceptancePlatform, fixtureOrg)
	require.NoError(t, err)
	return scoped
}

// keyJanua implements only the routes this flow may call and records every
// mutation, so a test can prove what a plan did not do.
type keyJanua struct {
	mu        sync.Mutex
	client    *remoteOAuthClient
	kids      []string
	bound     bool
	principal string
	mutations []string
	bodies    []string
	// knobs
	createSecret  bool
	putStatus     int
	foreignOrg    bool
	swapPrincipal bool
}

func (f *keyJanua) serve(t *testing.T) *JanuaClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("X-Internal-API-Key") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodGet {
			f.mutations = append(f.mutations, r.Method+" "+r.URL.Path)
			f.bodies = append(f.bodies, string(body))
		}
		binding := "/api/v1/oauth/clients/" + fixtureClientUUID + "/jwt-bearer"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/oauth/clients/admin/all":
			clients := []remoteOAuthClient{}
			if f.client != nil {
				clients = append(clients, *f.client)
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"clients": clients, "total": len(clients)})
		case r.Method == http.MethodGet && f.client != nil && r.URL.Path == "/api/v1/oauth/clients/"+fixtureClientUUID:
			_ = json.NewEncoder(w).Encode(f.client)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/oauth/clients":
			var in map[string]interface{}
			_ = json.Unmarshal(body, &in)
			org := in["organization_id"].(string)
			if f.foreignOrg {
				org = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
			}
			f.client = &remoteOAuthClient{ID: fixtureClientUUID, ClientID: "jnc_fixture_acceptance", Name: in["name"].(string), Audience: pointer(in["audience"].(string)), OrganizationID: &org, RedirectURIs: []string{}, AllowedScopes: []string{"openid"}, GrantTypes: []string{JWTBearerGrant}, IsConfidential: true, IsActive: true}
			out := *f.client
			if f.createSecret {
				out.ClientSecret = pointer("unexpected")
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(out)
		case f.client != nil && r.URL.Path == binding && r.Method == http.MethodGet:
			if !f.bound {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(f.bindingBody(false))
		case f.client != nil && r.URL.Path == binding && r.Method == http.MethodPut:
			if f.putStatus != 0 {
				w.WriteHeader(f.putStatus)
				return
			}
			var in struct {
				Keys []PublicJWK `json:"keys"`
			}
			_ = json.Unmarshal(body, &in)
			f.kids = nil
			for _, key := range in.Keys {
				f.kids = append(f.kids, key.Kid)
			}
			created := !f.bound
			if created {
				f.principal = fixturePrincipal
				w.WriteHeader(http.StatusCreated)
			} else if f.swapPrincipal {
				f.principal = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
			}
			f.bound = true
			_ = json.NewEncoder(w).Encode(f.bindingBody(created))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return &JanuaClient{BaseURL: server.URL, AdminToken: "fixture", HTTP: server.Client()}
}

func (f *keyJanua) bindingBody(created bool) map[string]interface{} {
	keys := []map[string]string{}
	for _, kid := range f.kids {
		keys = append(keys, map[string]string{"kid": kid, "alg": "ES256"})
	}
	return map[string]interface{}{"id": f.client.ID, "client_id": f.client.ClientID, "organization_id": *f.client.OrganizationID, "principal_sub": f.principal, "principal_created": created, "keys": keys, "token_lifetime_seconds": 900}
}

func TestAcceptanceIdentityIsTheOneJWTBearerProfile(t *testing.T) {
	reg, err := LoadRegistry("")
	require.NoError(t, err)
	p, ok := reg.Platforms[acceptancePlatform]
	require.True(t, ok)
	require.True(t, p.jwtBearer())
	require.True(t, reg.IsJWTBearer(acceptancePlatform))
	require.False(t, reg.IsJWTBearer("crea-sim"))
	require.Equal(t, "crea-sim", p.JanuaClient.Audience, "the simulator's kernels accept this audience and no other")
	require.Equal(t, []string{"openid"}, p.JanuaClient.AllowedScopes)
	require.Equal(t, []string{JWTBearerGrant}, p.JanuaClient.GrantTypes)
	require.True(t, p.JanuaClient.confidential())
	require.Empty(t, p.JanuaClient.RedirectURIs)
	require.Empty(t, p.JanuaClient.ClientID)
	require.Empty(t, p.JanuaClient.OrganizationID, "organization ids stay out of the public registry")
	require.Empty(t, p.IntakeTarget)
	require.Empty(t, p.SessionIntakeTarget)
	require.Empty(t, p.IntakeKeyMap)
	require.Nil(t, p.LocalDelivery)
	for id := range reg.Platforms {
		require.Equal(t, id == acceptancePlatform, reg.IsJWTBearer(id), id)
	}
}

func TestJWTBearerContractRefusesEveryOtherShape(t *testing.T) {
	good := JanuaClientSpec{Name: "x", ClientKey: "x", Audience: "x", AllowedScopes: []string{"openid"}, GrantTypes: []string{JWTBearerGrant}}
	require.NoError(t, validateClientSpec(good))
	no := false
	for name, change := range map[string]func(*JanuaClientSpec){
		"mixed with client_credentials": func(s *JanuaClientSpec) { s.GrantTypes = []string{JWTBearerGrant, "client_credentials"} },
		"mixed with refresh":            func(s *JanuaClientSpec) { s.GrantTypes = []string{JWTBearerGrant, "refresh_token"} },
		"public":                        func(s *JanuaClientSpec) { s.IsConfidential = &no },
		"callback":                      func(s *JanuaClientSpec) { s.RedirectURIs = []string{"https://x.example/cb"} },
		"more scopes":                   func(s *JanuaClientSpec) { s.AllowedScopes = []string{"openid", "profile"} },
		"admin scope":                   func(s *JanuaClientSpec) { s.AllowedScopes = []string{"admin"} },
		"pinned id":                     func(s *JanuaClientSpec) { s.ClientID = "jnc_pinned_identity" },
	} {
		spec := good
		change(&spec)
		require.Error(t, validateClientSpec(spec), name)
	}
	for name, platform := range map[string]Platform{
		"intake target":  {JanuaClient: good, IntakeTarget: "x/oidc"},
		"session target": {JanuaClient: good, SessionIntakeTarget: "x/session"},
		"key map":        {JanuaClient: good, IntakeKeyMap: map[string]string{"a": "client_id"}},
		"keychain":       {JanuaClient: good, LocalDelivery: &LocalDelivery{MacOSKeychain: "x"}},
	} {
		require.Error(t, validatePlatform(platform), name)
	}
	require.NoError(t, validatePlatform(Platform{JanuaClient: good}))
}

func TestOrdinaryProvisionRefusesAJWTBearerPlatform(t *testing.T) {
	reg := acceptanceRegistry(t)
	for _, dry := range []bool{true, false} {
		_, err := ValidateProvision(reg, ProvisionOptions{PlatformID: acceptancePlatform, Reason: "x", DryRun: dry})
		require.ErrorContains(t, err, "provision oidc jwt-bearer")
	}
}

func TestRemoteKindConversionIsRefusedBothWays(t *testing.T) {
	spec := acceptanceRegistry(t).Platforms[acceptancePlatform].JanuaClient
	remote := remoteOAuthClient{ID: fixtureClientUUID, ClientID: "jnc_fixture_acceptance", Name: spec.Name, Audience: pointer("crea-sim"), OrganizationID: pointer(fixtureOrg), organizationPresent: true, AllowedScopes: []string{"openid"}, GrantTypes: []string{JWTBearerGrant}, IsConfidential: true, IsActive: true}
	require.NoError(t, validateRemoteClient(remote, spec))
	machine := remote
	machine.GrantTypes = []string{"client_credentials"}
	require.Error(t, validateRemoteIdentity(machine, spec))
	asMachine := machineSpec()
	keyHolder := machineRemote()
	keyHolder.organizationPresent = true
	keyHolder.GrantTypes = []string{JWTBearerGrant}
	require.Error(t, validateRemoteIdentity(keyHolder, asMachine))
}

func TestParsePublicJWK(t *testing.T) {
	public, d := newKeyJWK(t)
	raw, _ := json.Marshal(public)
	key, err := ParsePublicJWK(raw)
	require.NoError(t, err)
	require.Regexp(t, `^[A-Za-z0-9_-]{43}$`, key.Kid)

	// RFC 7638: SHA-256 over the required members in lexicographic order, no
	// whitespace. Recomputed here through encoding/json on an ordered struct.
	ordered, _ := json.Marshal(struct {
		Crv string `json:"crv"`
		Kty string `json:"kty"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}{"P-256", "EC", public["x"], public["y"]})
	sum := sha256.Sum256(ordered)
	require.Equal(t, base64.RawURLEncoding.EncodeToString(sum[:]), key.Kid)

	with := func(extra map[string]interface{}) []byte {
		merged := map[string]interface{}{}
		for k, v := range public {
			merged[k] = v
		}
		for k, v := range extra {
			if v == nil {
				delete(merged, k)
			} else {
				merged[k] = v
			}
		}
		out, _ := json.Marshal(merged)
		return out
	}
	accepted, err := ParsePublicJWK(with(map[string]interface{}{"kid": key.Kid, "use": "sig", "alg": "ES256"}))
	require.NoError(t, err)
	require.Equal(t, key, accepted)

	for name, data := range map[string][]byte{
		"private key":      with(map[string]interface{}{"d": d}),
		"wrong kid":        with(map[string]interface{}{"kid": "not-the-thumbprint"}),
		"other curve":      with(map[string]interface{}{"crv": "P-384"}),
		"rsa":              []byte(`{"kty":"RSA","n":"AQAB","e":"AQAB"}`),
		"symmetric":        []byte(`{"kty":"oct","k":"AAAA"}`),
		"unknown member":   with(map[string]interface{}{"x5c": []string{"AAAA"}}),
		"encryption use":   with(map[string]interface{}{"use": "enc"}),
		"other alg":        with(map[string]interface{}{"alg": "ES384"}),
		"point off curve":  with(map[string]interface{}{"y": public["x"]}),
		"short coordinate": with(map[string]interface{}{"x": "AAAA"}),
		"missing y":        with(map[string]interface{}{"y": nil}),
		"array":            []byte(`[` + string(raw) + `]`),
		"jwks wrapper":     []byte(`{"keys":[` + string(raw) + `]}`),
		"empty":            {},
		"duplicate member": []byte(`{"kty":"EC","kty":"EC","crv":"P-256","x":"` + public["x"] + `","y":"` + public["y"] + `"}`),
		"too large":        []byte(`{"kty":"EC","crv":"P-256","x":"` + strings.Repeat("A", 5000) + `"}`),
	} {
		_, err := ParsePublicJWK(data)
		require.Error(t, err, name)
		require.NotContains(t, err.Error(), d, name)
		require.NotContains(t, err.Error(), public["x"], name)
	}
}

func TestReadPublicJWKFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, value interface{}) string {
		raw, _ := json.Marshal(value)
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, append(raw, '\n'), 0o600))
		return path
	}
	first, d := newKeyJWK(t)
	second, _ := newKeyJWK(t)
	a, b := write("a.jwk", first), write("b.jwk", second)

	keys, err := ReadPublicJWKFiles([]string{a, b})
	require.NoError(t, err)
	require.Len(t, keys, 2)

	_, err = ReadPublicJWKFiles(nil)
	require.Error(t, err)
	_, err = ReadPublicJWKFiles([]string{a, a})
	require.ErrorContains(t, err, "twice")
	_, err = ReadPublicJWKFiles([]string{a, b, a})
	require.Error(t, err)
	_, err = ReadPublicJWKFiles([]string{filepath.Join(dir, "missing.jwk")})
	require.Error(t, err)
	_, err = ReadPublicJWKFiles([]string{dir})
	require.Error(t, err)
	private := map[string]string{"d": d}
	for k, v := range first {
		private[k] = v
	}
	_, err = ReadPublicJWKFiles([]string{write("private.jwk", private)})
	require.ErrorContains(t, err, "private key material")
	require.NotContains(t, err.Error(), d)
}

func TestJWTBearerPlanWritesNothingAndPinsWhatItSaw(t *testing.T) {
	fake := &keyJanua{}
	janua := fake.serve(t)
	reg, key := acceptanceRegistry(t), parsedKey(t)

	plan, err := janua.ProvisionJWTBearer(context.Background(), reg, acceptancePlatform, []PublicJWK{key}, "", false, "")
	require.NoError(t, err)
	require.Empty(t, fake.mutations)
	require.False(t, plan.Applied)
	require.True(t, plan.Changed)
	require.False(t, plan.ClientExists)
	require.Empty(t, plan.ClientID)
	require.Empty(t, plan.PrincipalSub)
	require.Equal(t, []string{key.Kid}, plan.KeyIDsAfter)
	require.Regexp(t, `^[a-f0-9]{64}$`, plan.PlanSHA256)

	again, err := janua.ProvisionJWTBearer(context.Background(), reg, acceptancePlatform, []PublicJWK{key}, plan.PlanSHA256, false, "")
	require.NoError(t, err)
	require.Equal(t, plan.PlanSHA256, again.PlanSHA256)

	// Another key, another organization: another plan.
	other, err := janua.ProvisionJWTBearer(context.Background(), reg, acceptancePlatform, []PublicJWK{parsedKey(t)}, "", false, "")
	require.NoError(t, err)
	require.NotEqual(t, plan.PlanSHA256, other.PlanSHA256)
	base, _ := LoadRegistry("")
	elsewhere, err := base.WithOrganization(acceptancePlatform, "dddddddd-dddd-4ddd-8ddd-dddddddddddd")
	require.NoError(t, err)
	moved, err := janua.ProvisionJWTBearer(context.Background(), elsewhere, acceptancePlatform, []PublicJWK{key}, "", false, "")
	require.NoError(t, err)
	require.NotEqual(t, plan.PlanSHA256, moved.PlanSHA256)
	require.Empty(t, fake.mutations)
}

func TestJWTBearerApplyCreatesBindsAndReadsBack(t *testing.T) {
	fake := &keyJanua{}
	janua := fake.serve(t)
	reg, key := acceptanceRegistry(t), parsedKey(t)
	ctx := context.Background()

	plan, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, "", false, "")
	require.NoError(t, err)
	done, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, plan.PlanSHA256, true, "acceptance identity")
	require.NoError(t, err)
	require.True(t, done.Applied)
	require.True(t, done.ClientCreated)
	require.True(t, done.PrincipalCreated)
	require.Equal(t, "jnc_fixture_acceptance", done.ClientID)
	require.Equal(t, fixturePrincipal, done.PrincipalSub)
	require.Equal(t, 900, done.TokenLifetimeSeconds)
	require.Equal(t, []string{"POST /api/v1/oauth/clients", "PUT /api/v1/oauth/clients/" + fixtureClientUUID + "/jwt-bearer"}, fake.mutations)

	var created map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(fake.bodies[0]), &created))
	require.Equal(t, fixtureOrg, created["organization_id"])
	require.Equal(t, []interface{}{JWTBearerGrant}, created["grant_types"])
	require.Equal(t, true, created["is_confidential"])
	require.NotContains(t, created, "redirect_uris")
	require.NotContains(t, created, "client_id")
	require.JSONEq(t, `{"keys":[{"kty":"EC","crv":"P-256","x":"`+key.X+`","y":"`+key.Y+`","kid":"`+key.Kid+`"}]}`, fake.bodies[1])

	// The printed result carries identifiers only.
	printed, _ := json.Marshal(done)
	require.NotContains(t, strings.ToLower(string(printed)), "secret")
	require.NotContains(t, string(printed), fixtureOrg)
	require.NotContains(t, string(printed), key.X)

	// Converged: the next plan needs no change, and an apply of it writes nothing.
	settled, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, "", false, "")
	require.NoError(t, err)
	require.False(t, settled.Changed)
	require.Equal(t, done.ClientID, settled.ClientID)
	require.Equal(t, done.PrincipalSub, settled.PrincipalSub)
	_, err = janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, settled.PlanSHA256, true, "again")
	require.NoError(t, err)
	require.Len(t, fake.mutations, 2)

	// The plan that created it is stale now.
	_, err = janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, plan.PlanSHA256, true, "stale")
	require.ErrorContains(t, err, "plan changed")
	require.Len(t, fake.mutations, 2)
}

func TestJWTBearerRotationOverlapsThenDropsTheOldKey(t *testing.T) {
	fake := &keyJanua{}
	janua := fake.serve(t)
	reg, old, next := acceptanceRegistry(t), parsedKey(t), parsedKey(t)
	ctx := context.Background()
	apply := func(keys ...PublicJWK) JWTBearerPlan {
		t.Helper()
		plan, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, keys, "", false, "")
		require.NoError(t, err)
		done, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, keys, plan.PlanSHA256, true, "rotate")
		require.NoError(t, err)
		return done
	}
	first := apply(old)
	both := apply(old, next)
	require.Equal(t, []string{old.Kid}, both.KeyIDsBefore)
	require.ElementsMatch(t, []string{old.Kid, next.Kid}, both.KeyIDsAfter)
	require.False(t, both.ClientCreated)
	require.False(t, both.PrincipalCreated)
	last := apply(next)
	require.Equal(t, []string{next.Kid}, last.KeyIDsAfter)
	require.Equal(t, first.PrincipalSub, last.PrincipalSub, "rotation never changes the account")
	require.Equal(t, []string{next.Kid}, fake.kids)
}

func TestJWTBearerApplyRefusalsAndHeldOutcomes(t *testing.T) {
	ctx := context.Background()
	reg, key := acceptanceRegistry(t), parsedKey(t)
	planFor := func(janua *JanuaClient) string {
		t.Helper()
		plan, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, "", false, "")
		require.NoError(t, err)
		return plan.PlanSHA256
	}

	t.Run("apply needs the fingerprint and a reason", func(t *testing.T) {
		fake := &keyJanua{}
		janua := fake.serve(t)
		_, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, "", true, "x")
		require.ErrorContains(t, err, "expect-plan-sha256")
		_, err = janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, "nope", false, "")
		require.Error(t, err)
		_, err = janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, planFor(janua), true, " ")
		require.ErrorContains(t, err, "--reason")
		_, err = janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, planFor(janua), true, "two\nlines")
		require.ErrorContains(t, err, "--reason")
		require.Empty(t, fake.mutations)
	})
	t.Run("needs an organization, a reviewed platform, keys and an admin session", func(t *testing.T) {
		fake := &keyJanua{}
		janua := fake.serve(t)
		base, _ := LoadRegistry("")
		_, err := janua.ProvisionJWTBearer(ctx, base, acceptancePlatform, []PublicJWK{key}, "", false, "")
		require.ErrorContains(t, err, "--organization-id")
		_, err = janua.ProvisionJWTBearer(ctx, reg, "crea-sim", []PublicJWK{key}, "", false, "")
		require.ErrorContains(t, err, "not a reviewed jwt-bearer client")
		_, err = janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, nil, "", false, "")
		require.Error(t, err)
		_, err = janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key, parsedKey(t), parsedKey(t)}, "", false, "")
		require.Error(t, err)
		_, err = janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{{Kty: "EC", Crv: "P-256", X: key.X, Y: key.Y, Kid: "forged"}}, "", false, "")
		require.Error(t, err)
		anonymous := *janua
		anonymous.AdminToken = ""
		anonymous.InternalAPIKey = "internal"
		_, err = anonymous.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, "", false, "")
		require.ErrorContains(t, err, "platform-admin session")
		require.Empty(t, fake.mutations)
	})
	t.Run("a create that returns a secret is held and never bound", func(t *testing.T) {
		fake := &keyJanua{createSecret: true}
		janua := fake.serve(t)
		_, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, planFor(janua), true, "x")
		var held *HeldRegistrationError
		require.ErrorAs(t, err, &held)
		require.Equal(t, []string{"POST /api/v1/oauth/clients"}, fake.mutations)
		require.NotContains(t, err.Error(), "unexpected\"")
	})
	t.Run("a create bound to another organization is held", func(t *testing.T) {
		fake := &keyJanua{foreignOrg: true}
		janua := fake.serve(t)
		_, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, planFor(janua), true, "x")
		var held *HeldRegistrationError
		require.ErrorAs(t, err, &held)
		require.Len(t, fake.mutations, 1)
	})
	t.Run("an existing client that differs is refused, never patched", func(t *testing.T) {
		org := fixtureOrg
		for name, change := range map[string]func(*remoteOAuthClient){
			"machine grant":      func(c *remoteOAuthClient) { c.GrantTypes = []string{"client_credentials"} },
			"other organization": func(c *remoteOAuthClient) { c.OrganizationID = pointer("dddddddd-dddd-4ddd-8ddd-dddddddddddd") },
			"other audience":     func(c *remoteOAuthClient) { c.Audience = pointer("crea-sim-mcp") },
			"more scopes":        func(c *remoteOAuthClient) { c.AllowedScopes = []string{"openid", "profile"} },
			"inactive":           func(c *remoteOAuthClient) { c.IsActive = false },
			"public":             func(c *remoteOAuthClient) { c.IsConfidential = false },
			"callbacks":          func(c *remoteOAuthClient) { c.RedirectURIs = []string{"https://x.example/cb"} },
		} {
			existing := remoteOAuthClient{ID: fixtureClientUUID, ClientID: "jnc_fixture_acceptance", Name: acceptancePlatform, Audience: pointer("crea-sim"), OrganizationID: &org, RedirectURIs: []string{}, AllowedScopes: []string{"openid"}, GrantTypes: []string{JWTBearerGrant}, IsConfidential: true, IsActive: true}
			change(&existing)
			fake := &keyJanua{client: &existing}
			_, err := fake.serve(t).ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, "", false, "")
			require.Error(t, err, name)
			require.Empty(t, fake.mutations, name)
		}
	})
	t.Run("a refused or uncertain key binding is reported, not retried", func(t *testing.T) {
		for status, want := range map[int]string{http.StatusForbidden: "refused", http.StatusServiceUnavailable: "HELD"} {
			fake := &keyJanua{putStatus: status}
			janua := fake.serve(t)
			_, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, planFor(janua), true, "x")
			require.ErrorContains(t, err, want)
			require.Len(t, fake.mutations, 2)
		}
	})
	t.Run("a key update that changes the account is held", func(t *testing.T) {
		fake := &keyJanua{}
		janua := fake.serve(t)
		_, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{key}, planFor(janua), true, "x")
		require.NoError(t, err)
		fake.swapPrincipal = true
		next := parsedKey(t)
		plan, err := janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{next}, "", false, "")
		require.NoError(t, err)
		_, err = janua.ProvisionJWTBearer(ctx, reg, acceptancePlatform, []PublicJWK{next}, plan.PlanSHA256, true, "x")
		require.ErrorContains(t, err, "HELD")
	})
}
