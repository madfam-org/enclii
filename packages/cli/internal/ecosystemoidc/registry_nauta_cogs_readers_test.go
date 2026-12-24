package ecosystemoidc

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nauta-{dhanam,karafiel,converge-dash}-cogs (2026-12-07, RFC 0081 phase C2):
// Nauta's API reads MADFAM's own figures from three native COGS MCPs for
// MADFAM's Lean Canvas, shown only on MADFAM's own workspace (§3.7, LC-6).
// Read only: one client per scope, org-bound to madfam-ecosystem, exactly the
// platform's <platform>-cogs:read on its existing API audience,
// client_credentials only, pinned to the ids the first provision printed (2026-12-07).
func TestLoadRegistry_nautaCogsReaderMachineEdges(t *testing.T) {
	reg, err := LoadRegistry("")
	require.NoError(t, err)

	cases := []struct {
		platform, target, audience, scope, keyPrefix, clientID string
	}{
		{"nauta-dhanam-cogs", "nauta/dhanam-cogs-client", "dhanam-api", "dhanam-cogs:read", "dhanam_cogs", "jnc_dxqTGnZOniHzjLfeH9PqV0v5uQc7lQ-i"},
		{"nauta-karafiel-cogs", "nauta/karafiel-cogs-client", "karafiel-api", "karafiel-cogs:read", "karafiel_cogs", "jnc_gjTMvQ6ctk8hEfJQfAOYMPtX_CyGY2xf"},
		{"nauta-converge-dash-cogs", "nauta/converge-dash-cogs-client", "converge-dash", "converge-dash-cogs:read", "converge_dash_cogs", "jnc_yZEzeyl7Ago_qGuUBYHReaAf7S4aOUt-"},
	}
	for _, tc := range cases {
		t.Run(tc.platform, func(t *testing.T) {
			p, ok := reg.Platforms[tc.platform]
			require.True(t, ok, "platform %s missing", tc.platform)
			assert.Equal(t, tc.target, p.IntakeTarget)
			assert.Empty(t, p.SessionIntakeTarget, "a machine edge has no session secret")
			assert.Nil(t, p.LocalDelivery, "delivered to the cluster only, never a Keychain")
			idKey, secretKey := tc.keyPrefix+"_client_id", tc.keyPrefix+"_client_secret"
			require.Equal(t, map[string]string{
				idKey:     "client_id",
				secretKey: "client_secret",
			}, p.IntakeKeyMap)

			jc := p.JanuaClient
			assert.Equal(t, tc.platform, jc.Name)
			assert.Equal(t, tc.platform, jc.ClientKey)
			assert.Equal(t, tc.clientID, jc.ClientID, "pinned after the first provision; later runs reconcile by id")
			assert.Equal(t, tc.audience, jc.Audience, "the platform's existing API audience")
			assert.Equal(t, "1a6233ef-185f-43ee-9181-e2591fbb2643", jc.OrganizationID,
				"org-bound to madfam-ecosystem, like the Selva/ops readers")
			assert.Equal(t, []string{tc.scope}, jc.AllowedScopes, "one read scope; never widened")
			assert.Regexp(t, `^[a-z][a-z0-9._-]*:[a-z][a-z0-9_-]*$`, jc.AllowedScopes[0],
				"Janua registers only namespace:action scopes")
			assert.Equal(t, []string{"client_credentials"}, jc.GrantTypes)
			assert.Empty(t, jc.RedirectURIs, "a client_credentials client has no browser leg")
			require.NotNil(t, jc.IsConfidential)
			assert.True(t, jc.confidential())
			assert.Contains(t, jc.Description, "scope "+tc.scope+" only")
			assert.Contains(t, jc.Description, "Read only")
			assert.Contains(t, jc.Description, "only on MADFAM's own workspace")
			kind, err := jc.kind()
			require.NoError(t, err)
			assert.Equal(t, machineClient, kind)
			require.NoError(t, validatePlatform(p))

			assert.Equal(t, map[string]string{
				idKey:     "jnc_fixture",
				secretKey: "fixture-secret",
			}, buildIntakeValues(reg.Issuer, "jnc_fixture", "fixture-secret", p))
		})
	}

	// Every nauta-* holder of a COGS MCP read scope, sorted: a new one must
	// change this test.
	var readers []string
	for name, p := range reg.Platforms {
		if !strings.HasPrefix(name, "nauta-") {
			continue
		}
		for _, scope := range p.JanuaClient.AllowedScopes {
			assert.False(t, strings.HasSuffix(scope, "-cogs:write"), "%s holds a COGS write scope", name)
			if strings.HasSuffix(scope, "-cogs:read") {
				readers = append(readers, name)
			}
		}
	}
	sort.Strings(readers)
	assert.Equal(t, []string{
		"nauta-converge-dash-cogs",
		"nauta-dhanam-cogs",
		"nauta-karafiel-cogs",
	}, readers)
}
