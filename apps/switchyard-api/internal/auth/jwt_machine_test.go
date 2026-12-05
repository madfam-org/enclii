package auth

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func machineFixture(t *testing.T) (*JWTManager, *rsa.PrivateKey) {
	t.Helper()
	manager, err := NewJWTManager(15*time.Minute, time.Hour, nil, nil)
	require.NoError(t, err)
	manager.externalJWKSURL = fixtureIssuer + "/jwks"
	manager.externalIssuer = fixtureIssuer
	manager.externalAudience = "enclii-api"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	manager.externalJWKSCache = &jwksCache{keys: map[string]*rsa.PublicKey{"fixture": &key.PublicKey}, expiresAt: time.Now().Add(time.Hour)}
	return manager, key
}

func signMachine(t *testing.T, key *rsa.PrivateKey, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = "fixture"
	raw, err := token.SignedString(key)
	require.NoError(t, err)
	return raw
}

func machineClaims(overrides map[string]any) jwt.MapClaims {
	claims := jwt.MapClaims{
		"iss": fixtureIssuer, "sub": "service-account:jnc_fixture", "aud": "enclii-api",
		"exp": time.Now().Add(time.Hour).Unix(), "client_id": "jnc_fixture",
		"token_use": "client_credentials", "actor_type": "service_account", "type": "access",
		"scope": "enclii-cogs:read other:read", "tenant_id": "org-1", "org_id": "org-1",
	}
	for k, v := range overrides {
		if v == nil {
			delete(claims, k)
			continue
		}
		claims[k] = v
	}
	return claims
}

func TestValidateExternalMachineClaimsReadsTheMachineShape(t *testing.T) {
	manager, key := machineFixture(t)
	claims, err := manager.ValidateExternalMachineClaims(signMachine(t, key, machineClaims(nil)))
	require.NoError(t, err)
	assert.True(t, claims.IsMachine())
	assert.Equal(t, "jnc_fixture", claims.ClientID)
	assert.Equal(t, "org-1", claims.OrgID)
	assert.True(t, claims.HasScope("enclii-cogs:read"))
	assert.False(t, claims.HasScope("enclii-cogs"))
	assert.True(t, manager.ExternalMachineValidationConfigured())
	assert.True(t, (&OIDCManager{jwtManager: manager}).ExternalMachineValidationConfigured())

	viaOIDC, err := (&OIDCManager{jwtManager: manager}).ValidateExternalMachineClaims(signMachine(t, key, machineClaims(nil)))
	require.NoError(t, err)
	assert.Equal(t, "jnc_fixture", viaOIDC.ClientID)
}

func TestValidateExternalMachineClaimsRefusesInvalidBearer(t *testing.T) {
	manager, key := machineFixture(t)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	for name, raw := range map[string]string{
		"wrong audience":         signMachine(t, key, machineClaims(map[string]any{"aud": "pravara-api"})),
		"wrong issuer":           signMachine(t, key, machineClaims(map[string]any{"iss": "https://elsewhere.example.org"})),
		"missing expiry":         signMachine(t, key, machineClaims(map[string]any{"exp": nil})),
		"invalid scope encoding": signMachine(t, key, machineClaims(map[string]any{"scope": []string{"enclii-cogs:read"}})),
		"expired":                signMachine(t, key, machineClaims(map[string]any{"exp": time.Now().Add(-time.Minute).Unix()})),
		"foreign key":            signMachine(t, other, machineClaims(nil)),
		"not a jwt":              "enclii_not-a-jwt",
	} {
		_, err := manager.ValidateExternalMachineClaims(raw)
		assert.Error(t, err, name)
	}

	manager.externalAudience = ""
	_, err = manager.ValidateExternalMachineClaims(signMachine(t, key, machineClaims(nil)))
	assert.ErrorContains(t, err, "issuer and audience")
	_, err = (&OIDCManager{}).ValidateExternalMachineClaims("x")
	assert.Error(t, err)
}

func TestMachineClaimsRequireAllCanonicalIdentityMarkers(t *testing.T) {
	manager, key := machineFixture(t)
	for name, override := range map[string]map[string]any{
		"missing access type": {"type": nil},
		"missing client":      {"client_id": nil},
		"missing actor":       {"actor_type": nil},
		"missing token use":   {"token_use": nil},
		"different subject":   {"sub": "service-account:jnc_other"},
		"human subject":       {"sub": "5f0c3c1e-0000-4000-8000-000000000001"},
	} {
		t.Run(name, func(t *testing.T) {
			claims, err := manager.ValidateExternalMachineClaims(signMachine(t, key, machineClaims(override)))
			require.NoError(t, err)
			assert.False(t, claims.IsMachine())
		})
	}
}

func TestMachineBearerRequiresTheExactSigningKeyID(t *testing.T) {
	manager, key := machineFixture(t)
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "temporary test failure", http.StatusServiceUnavailable)
	}))
	defer jwks.Close()
	manager.externalJWKSURL = jwks.URL

	for _, kid := range []string{"", "unlisted"} {
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, machineClaims(nil))
		token.Header["kid"] = kid
		raw, err := token.SignedString(key)
		require.NoError(t, err)
		_, err = manager.ValidateExternalMachineClaims(raw)
		assert.Error(t, err)
	}
}
