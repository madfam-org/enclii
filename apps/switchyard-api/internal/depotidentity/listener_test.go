package depotidentity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

var fixture = Binding{AddonID: "18a765a1-1ce0-42e3-a01d-af8b328c5bbe", ClientID: "jnc_test_fixture", TenantID: "6a832d53-6f2a-442c-ba41-cca1e7beec8b"}

const issuer = "https://identity.example.test"

func TestConfigRequiresIndependentBindings(t *testing.T) {
	image := "ghcr.io/madfam-org/enclii/switchyard-api@sha256:" + strings.Repeat("a", 64)
	bs, err := json.Marshal([]Binding{fixture})
	require.NoError(t, err)
	cfg, err := ParseConfig(string(bs), image, issuer)
	require.NoError(t, err)
	require.Equal(t, fixture, cfg.Bindings[fixture.AddonID])
	c, err := ParseConfig("", "", "")
	require.NoError(t, err)
	require.Empty(t, c.Bindings)
	for _, bad := range []string{"null", "[]", string(bs) + " {}", strings.Replace(string(bs), "client_id", "other", 1), strings.Replace(string(bs), fixture.TenantID, "", 1)} {
		_, err := ParseConfig(bad, image, issuer)
		require.Error(t, err)
	}
	for _, bad := range []string{"http://identity.example.test", issuer + "/custom?client=1"} {
		_, err := ParseConfig(string(bs), image, bad)
		require.Error(t, err)
	}
	_, err = ParseConfig(string(bs), "untrusted/latest", issuer)
	require.Error(t, err)
	other := fixture
	other.AddonID = fixture.TenantID
	bs, err = json.Marshal([]Binding{fixture, other})
	require.NoError(t, err)
	_, err = ParseConfig(string(bs), image, issuer)
	require.Error(t, err)
}
func TestDataAPIDistinguishesProofAndAdmission(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	published := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "fixture", Use: "sig", Algorithm: "RS256"}}}
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reads.Add(1)
		require.NoError(t, json.NewEncoder(w).Encode(published))
	}))
	defer srv.Close()
	keys := &keySet{url: srv.URL, client: srv.Client()}
	var forwarded string
	driver := handoff(fixture, issuer, keys, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}), nil)
	base := func() jwt.MapClaims {
		return jwt.MapClaims{"iss": issuer, "aud": fixture.Audience(), "sub": "613a50e7-c96b-4062-85b9-98177804b562", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "scope": "openid data-api", "type": "access", "role": "authenticated", "tenant_id": fixture.TenantID, "client_id": fixture.ClientID}
	}
	sign := func(claims jwt.MapClaims, kid string) string {
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		tok.Header["kid"] = kid
		s, err := tok.SignedString(key)
		require.NoError(t, err)
		return s
	}
	request := func(raw string) int {
		r := httptest.NewRequest("GET", "/records", nil)
		if raw != "" {
			r.Header.Set("Authorization", "Bearer "+raw)
		}
		w := httptest.NewRecorder()
		driver.ServeHTTP(w, r)
		return w.Code
	}
	require.Equal(t, 403, request(sign(base(), "fixture")))
	for claim, value := range map[string]any{"type": "refresh", "role": "service_role", "iss": "https://other.example.test", "aud": []string{fixture.Audience(), "shared"}, "client_id": "other", "tenant_id": "other", "sub": "service-account:fixture", "scope": "data-api-other", "actor_type": "service_account", "token_use": "client_credentials", "is_service_account": true, "exp": nil, "iat": nil} {
		c := base()
		c[claim] = value
		require.Equal(t, 401, request(sign(c, "fixture")), claim)
	}
	for _, name := range []string{"role", "scope", "aud", "sub", "type", "tenant_id", "client_id"} {
		c := base()
		delete(c, name)
		require.Equal(t, 401, request(sign(c, "fixture")), name)
	}
	require.Equal(t, 401, request(sign(base(), "other")))
	require.Equal(t, int32(1), reads.Load())
	require.Empty(t, forwarded)
	require.Equal(t, 204, request(""))
	machine, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"role": "authenticated"}).SignedString([]byte("fixture-only-machine-signing-material"))
	require.NoError(t, err)
	require.Equal(t, 204, request(machine))
	require.Equal(t, "Bearer "+machine, forwarded)
	srv.Close()
	keys.until = time.Time{}
	_, err = keys.verify(context.Background(), sign(base(), "fixture"), issuer, fixture)
	require.Error(t, err)
}
