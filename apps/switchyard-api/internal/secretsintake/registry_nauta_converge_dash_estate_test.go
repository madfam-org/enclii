package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Nauta → converge-dash estate census reader (2026-12-15, RFC 0094 phase P4).
// Pinned end to end because each link fails silently: a wrong Vault path is a
// write nothing reads, a wrong key is an ExternalSecret that syncs nothing, and
// joining nauta-web-secrets would take down the web pod's other keys until the
// pair exists (ESO is all-or-nothing per ExternalSecret). The enumeration of
// every target on secret/nauta lives in TestNautaCogsReaderTargets.
func TestNautaConvergeDashEstateReaderTarget(t *testing.T) {
	const target = "nauta/converge-dash-estate-client"
	keys := []string{"converge_dash_estate_client_id", "converge_dash_estate_client_secret"}

	tgt, err := GetTarget(target)
	require.NoError(t, err)
	assert.Equal(t, "secret/nauta", tgt.VaultPath)
	assert.Equal(t, "nauta", tgt.Namespace)
	assert.Equal(t, "nauta-converge-dash-estate", tgt.ExternalSecret)
	assert.NotEqual(t, "nauta-web-secrets", tgt.ExternalSecret,
		"a Janua pair must not join the web pod's main ExternalSecret")
	assert.Equal(t, keys, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "nauta's ExternalSecrets map lowercase properties verbatim")
	}
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
	assert.NotEmpty(t, tgt.Label)
	assert.Contains(t, tgt.Description, "--platform nauta-converge-dash-estate`")
	assert.Contains(t, tgt.Description, "converge-dash-estate:read")
	assert.Contains(t, tgt.Description, "estate.census.v1")
	assert.NotContains(t, tgt.Description, ":write", "a read-only client")
	assert.NotContains(t, tgt.Description, "-cogs:read", "the estate reader never holds a COGS scope")

	// No other target on secret/nauta shares a key or this ExternalSecret.
	reg, err := LoadRegistry()
	require.NoError(t, err)
	for name, other := range reg {
		if other.VaultPath != "secret/nauta" || name == target {
			continue
		}
		assert.NotEqual(t, tgt.ExternalSecret, other.ExternalSecret, "shares the ExternalSecret of %s", name)
		for _, k := range other.Keys {
			assert.NotContains(t, keys, k, "shares key %s with %s", k, name)
		}
	}
}
