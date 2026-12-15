package ecosystemoidc

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nauta-converge-dash-estate (2026-12-15, RFC 0094 phase P4): Nauta's web app
// reads converge-dash's estate census (estate.census.v1, GET
// /api/v1/estate/census[/:repo]) for the «Patrimonio de código» view on
// erp.madfam.io, shown only on MADFAM's own workspace to MADFAM staff (§5,
// PC-8). Read only: org-bound to madfam-ecosystem, exactly
// converge-dash-estate:read on converge-dash's existing API audience,
// client_credentials only, never a COGS scope, not pinned until the first
// provision prints its id.
func TestLoadRegistry_nautaConvergeDashEstateReaderMachineEdge(t *testing.T) {
	reg, err := LoadRegistry("")
	require.NoError(t, err)

	const platform = "nauta-converge-dash-estate"
	p, ok := reg.Platforms[platform]
	require.True(t, ok, "platform %s missing", platform)
	assert.Equal(t, "nauta/converge-dash-estate-client", p.IntakeTarget)
	assert.Empty(t, p.SessionIntakeTarget, "a machine edge has no session secret")
	assert.Nil(t, p.LocalDelivery, "delivered to the cluster only, never a Keychain")
	require.Equal(t, map[string]string{
		"converge_dash_estate_client_id":     "client_id",
		"converge_dash_estate_client_secret": "client_secret",
	}, p.IntakeKeyMap)

	jc := p.JanuaClient
	assert.Equal(t, platform, jc.Name)
	assert.Equal(t, platform, jc.ClientKey)
	assert.Empty(t, jc.ClientID, "not pinned until the first provision prints it")
	assert.Equal(t, "converge-dash", jc.Audience, "converge-dash's existing API audience (its JANUA_AUDIENCE)")
	assert.Equal(t, "1a6233ef-185f-43ee-9181-e2591fbb2643", jc.OrganizationID,
		"org-bound to madfam-ecosystem, like the other Nauta readers")
	assert.Equal(t, []string{"converge-dash-estate:read"}, jc.AllowedScopes, "one read scope; never widened")
	assert.Regexp(t, `^[a-z][a-z0-9._-]*:[a-z][a-z0-9_-]*$`, jc.AllowedScopes[0],
		"Janua registers only namespace:action scopes")
	assert.Equal(t, []string{"client_credentials"}, jc.GrantTypes)
	assert.Empty(t, jc.RedirectURIs, "a client_credentials client has no browser leg")
	require.NotNil(t, jc.IsConfidential)
	assert.True(t, jc.confidential())
	assert.Contains(t, jc.Description, "scope converge-dash-estate:read only")
	assert.Contains(t, jc.Description, "never converge-dash-cogs:read")
	assert.Contains(t, jc.Description, "Read only")
	assert.Contains(t, jc.Description, "only on MADFAM's own workspace")
	assert.Contains(t, jc.Description, "estate.census.v1")
	kind, err := jc.kind()
	require.NoError(t, err)
	assert.Equal(t, machineClient, kind)
	require.NoError(t, validatePlatform(p))

	assert.Equal(t, map[string]string{
		"converge_dash_estate_client_id":     "jnc_fixture",
		"converge_dash_estate_client_secret": "fixture-secret",
	}, buildIntakeValues(reg.Issuer, "jnc_fixture", "fixture-secret", p))

	// Every holder of converge-dash-estate:read, sorted: a new one must change
	// this test. No holder carries any other scope.
	var holders []string
	for name, other := range reg.Platforms {
		for _, scope := range other.JanuaClient.AllowedScopes {
			if strings.HasPrefix(scope, "converge-dash-estate:") {
				holders = append(holders, name)
				assert.Equal(t, []string{"converge-dash-estate:read"}, other.JanuaClient.AllowedScopes,
					"%s: the estate census is read only and travels alone", name)
				break
			}
		}
	}
	sort.Strings(holders)
	assert.Equal(t, []string{platform}, holders)
}
