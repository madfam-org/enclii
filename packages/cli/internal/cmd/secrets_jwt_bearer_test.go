package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const jwtBearerOrg = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

// A syntactically valid public P-256 JWK (RFC 7515 Appendix A.3's key).
const fixturePublicJWK = `{"kty":"EC","crv":"P-256","x":"f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU","y":"x_FEzRu9m36HLN_tue659LNpXW6pCyStikYjKIWI5a0"}`

func jwkFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.jwk")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// Every case runs against a server that fails the test on any request
// (provisionOIDC), so each refusal is proven to happen before the network.
func TestJWTBearerRefusalsStayLocal(t *testing.T) {
	public := jwkFile(t, fixturePublicJWK)
	// The same key with a private member: refused, and never sent anywhere.
	private := jwkFile(t, `{"kty":"EC","crv":"P-256","x":"f83OJ3D2xF1Bg8vub9tLe1gHMzV76e8Tus9uPHvRVEU","y":"x_FEzRu9m36HLN_tue659LNpXW6pCyStikYjKIWI5a0","d":"AAAA"}`)
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no platform":         {[]string{"jwt-bearer", "--organization-id", jwtBearerOrg, "--public-jwk", public}, "--platform is required"},
		"ordinary platform":   {[]string{"jwt-bearer", "--platform", "crea-sim", "--organization-id", jwtBearerOrg, "--public-jwk", public}, "not a reviewed jwt-bearer client"},
		"unknown platform":    {[]string{"jwt-bearer", "--platform", "nobody", "--organization-id", jwtBearerOrg, "--public-jwk", public}, "not a reviewed jwt-bearer client"},
		"no organization":     {[]string{"jwt-bearer", "--platform", "crea-sim-aceptacion", "--public-jwk", public}, "--organization-id"},
		"bad organization":    {[]string{"jwt-bearer", "--platform", "crea-sim-aceptacion", "--organization-id", "training", "--public-jwk", public}, "--organization-id"},
		"no key":              {[]string{"jwt-bearer", "--platform", "crea-sim-aceptacion", "--organization-id", jwtBearerOrg}, "--public-jwk"},
		"private key file":    {[]string{"jwt-bearer", "--platform", "crea-sim-aceptacion", "--organization-id", jwtBearerOrg, "--public-jwk", private}, "private key material"},
		"three keys":          {[]string{"jwt-bearer", "--platform", "crea-sim-aceptacion", "--organization-id", jwtBearerOrg, "--public-jwk", public, "--public-jwk", public, "--public-jwk", public}, "--public-jwk"},
		"apply without plan":  {[]string{"jwt-bearer", "--platform", "crea-sim-aceptacion", "--organization-id", jwtBearerOrg, "--public-jwk", public, "--apply", "--reason", "x"}, "--expect-plan-sha256"},
		"positional argument": {[]string{"jwt-bearer", "crea-sim-aceptacion"}, "unknown command"},
	} {
		err := provisionOIDC(t, tc.args...)
		require.Error(t, err, name)
		require.Contains(t, err.Error(), tc.want, name)
	}
}

func TestOrdinaryProvisionAndSweepLeaveTheJWTBearerClientAlone(t *testing.T) {
	// Named directly, the ordinary run refuses it and points at the right command.
	err := provisionOIDC(t, "--platform", "crea-sim-aceptacion", "--dry-run", "--reason", "x")
	require.ErrorContains(t, err, "provision oidc jwt-bearer")
	err = provisionOIDC(t, "--platform", "crea-sim-aceptacion", "--organization-id", jwtBearerOrg, "--reason", "x")
	require.ErrorContains(t, err, "provision oidc jwt-bearer")
	// The sweep skips it instead of failing on it: a dry run of everything
	// else still plans, without a network call.
	require.NoError(t, provisionOIDC(t, "--all", "--dry-run", "--reason", "sweep plan"))
}
