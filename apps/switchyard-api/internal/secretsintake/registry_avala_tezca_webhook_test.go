package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The key Tezca signs its webhooks to Avala with (RFC 0115, 2027-01-02). Pinned
// end to end because each link fails silently: a wrong property is a key that
// neither ExternalSecret syncs, and Avala then refuses every message, as it
// does while it has no key at all.
func TestAvalaTezcaWebhookSecretTarget(t *testing.T) {
	const key = "tezca_webhook_secret"
	tgt, err := GetTarget("avala/tezca-webhook-secret")
	require.NoError(t, err)
	assert.Equal(t, "secret/avala", tgt.VaultPath, "minted where it is verified")
	assert.Equal(t, "avala", tgt.Namespace)
	assert.Equal(t, "avala-tezca-webhook", tgt.ExternalSecret,
		"its own ExternalSecret: a missing property must not hold another Secret of the API")
	assert.Equal(t, []string{key}, tgt.Keys,
		"one key per target: a second one would be prompted for during --generate")
	assert.Equal(t, strings.ToLower(key), key)
	assert.Contains(t, tgt.Description, "--generate "+key, "server-minted, never typed")
	assert.Contains(t, tgt.Description, "tezca-webhook-secrets", "the sender's read-only copy")

	// Tezca keeps the key in a column of 64 characters, and refuses fewer than
	// 32. The value is n bytes as unpadded base64url.
	length := (tgt.GenerateBytes()*8 + 5) / 6
	assert.GreaterOrEqual(t, length, 32)
	assert.LessOrEqual(t, length, 64)

	reg, err := LoadRegistry()
	require.NoError(t, err)
	for id, other := range reg {
		if id != tgt.ID && other.VaultPath == tgt.VaultPath {
			assert.NotContains(t, other.Keys, key, "%s also writes it", id)
			assert.NotEqual(t, tgt.ExternalSecret, other.ExternalSecret, id)
		}
	}
}
