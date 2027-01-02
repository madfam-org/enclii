package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The key Dhanam signs its purchase notices to Tezca with (RFC 0116,
// 2027-01-02). Pinned end to end because a wrong link fails late: the person
// has paid, and Tezca refuses the notice that raises their keys.
func TestTezcaDhanamWebhookSecretTarget(t *testing.T) {
	const key = "dhanam_tezca_signing_secret"
	tgt, err := GetTarget("tezca/dhanam-webhook-secret")
	require.NoError(t, err)
	assert.Equal(t, "secret/tezca", tgt.VaultPath, "minted where it is verified")
	assert.Equal(t, "tezca", tgt.Namespace)
	assert.Equal(t, "tezca-dhanam-signing", tgt.ExternalSecret,
		"its own ExternalSecret: a missing property must not hold tezca-secrets")
	assert.Equal(t, []string{key}, tgt.Keys,
		"one key per target: a second one would be prompted for during --generate")
	assert.Equal(t, strings.ToLower(key), key)
	assert.Contains(t, tgt.Description, "--generate "+key, "server-minted, never typed")
	assert.Contains(t, tgt.Description, "dhanam-tezca-signing", "the signer's read-only copy")
	assert.GreaterOrEqual(t, tgt.GenerateBytes(), 32)

	reg, err := LoadRegistry()
	require.NoError(t, err)
	for id, other := range reg {
		if id != tgt.ID {
			assert.NotContains(t, other.Keys, key, "%s also writes it", id)
		}
	}
}
