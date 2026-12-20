package secretsintake

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Nauta → COGS MCP readers for MADFAM's own Lean Canvas (2026-12-07, RFC 0081
// phase C2). Pinned end to end because each link fails silently: a wrong Vault
// path is a write nothing reads, a wrong key is an ExternalSecret that syncs
// nothing, and joining nauta-web-secrets would take down the web pod's other
// keys until the pair exists (ESO is all-or-nothing per ExternalSecret).
func TestNautaCogsReaderTargets(t *testing.T) {
	cases := []struct {
		target, platform, externalSecret, scope string
		keys                                    []string
	}{
		{"nauta/dhanam-cogs-client", "nauta-dhanam-cogs", "nauta-dhanam-cogs", "dhanam-cogs:read",
			[]string{"dhanam_cogs_client_id", "dhanam_cogs_client_secret"}},
		{"nauta/karafiel-cogs-client", "nauta-karafiel-cogs", "nauta-karafiel-cogs", "karafiel-cogs:read",
			[]string{"karafiel_cogs_client_id", "karafiel_cogs_client_secret"}},
		{"nauta/converge-dash-cogs-client", "nauta-converge-dash-cogs", "nauta-converge-dash-cogs", "converge-dash-cogs:read",
			[]string{"converge_dash_cogs_client_id", "converge_dash_cogs_client_secret"}},
	}

	reg, err := LoadRegistry()
	require.NoError(t, err)

	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			tgt, err := GetTarget(tc.target)
			require.NoError(t, err)
			assert.Equal(t, "secret/nauta", tgt.VaultPath)
			assert.Equal(t, "nauta", tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret)
			assert.NotEqual(t, "nauta-web-secrets", tgt.ExternalSecret,
				"a Janua pair must not join the web pod's main ExternalSecret")
			assert.Equal(t, tc.keys, tgt.Keys)
			for _, k := range tgt.Keys {
				assert.Equal(t, strings.ToLower(k), k, "nauta's ExternalSecrets map lowercase properties verbatim")
			}
			require.NotNil(t, tgt.Generate)
			assert.True(t, tgt.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
			assert.NotEmpty(t, tgt.Label)
			assert.Contains(t, tgt.Description, "--platform "+tc.platform+"`")
			assert.Contains(t, tgt.Description, tc.scope)
			assert.NotContains(t, tgt.Description, ":write", "a read-only client")

			// No other target on secret/nauta shares a key or this ExternalSecret.
			for name, other := range reg {
				if other.VaultPath != "secret/nauta" || name == tc.target {
					continue
				}
				assert.NotEqual(t, tgt.ExternalSecret, other.ExternalSecret, "shares the ExternalSecret of %s", name)
				for _, k := range other.Keys {
					assert.NotContains(t, tc.keys, k, "shares key %s with %s", k, name)
				}
			}
		})
	}

	// Every target on secret/nauta, sorted: a new one must be added here.
	var onNauta []string
	for name, other := range reg {
		if other.VaultPath == "secret/nauta" {
			onNauta = append(onNauta, name)
		}
	}
	sort.Strings(onNauta)
	assert.Equal(t, []string{
		"nauta/converge-dash-cogs-client",
		"nauta/converge-dash-estate-client",
		"nauta/dhanam-cogs-client",
		"nauta/dhanam-webhook-secret",
		"nauta/erp-notification-producers",
		"nauta/internal-probe-key",
		"nauta/international-bank-details",
		"nauta/kalya-feed-tokens",
		"nauta/karafiel-cogs-client",
		"nauta/oidc-janua",
		"nauta/oidc-janua-portal",
		"nauta/phynd-crm-oauth",
		"nauta/symbiosis-hcm-oauth",
		"nauta/symbiosis-hcm-token",
	}, onNauta)
}
