package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Karafiel PAC test-mode key: operator-supplied, never generated (the
// provider issues it), merged into secret/karafiel beside the other
// properties, and projected by NO ExternalSecret so no pod ever holds it.
// Pinned so a rename is a test failure, not a silent write to a property the
// test-stamp probe does not read, and so nobody turns the live key into an
// intake target by copying this entry.
func TestKarafielPacTestKeyTarget(t *testing.T) {
	tgt, err := GetTarget("karafiel/pac-test-key")
	require.NoError(t, err)
	assert.Equal(t, "secret/karafiel", tgt.VaultPath)
	assert.Equal(t, "karafiel", tgt.Namespace)
	assert.Empty(t, tgt.ExternalSecret, "the test-mode key must not be projected into any pod")
	assert.Equal(t, []string{"pac_api_key_test"}, tgt.Keys)
	assert.NotEmpty(t, tgt.Label)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k)
	}
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "a provider-issued key is supplied, never generated")

	targets, err := ListTargets()
	require.NoError(t, err)
	for _, other := range targets {
		for _, k := range other.Keys {
			assert.NotEqual(t, "pac_api_key", k,
				"target %q must not make the live PAC key an intake target", other.ID)
		}
	}
}
