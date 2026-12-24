package secretsintake

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Kalya's premises totals (2026-12-19, internal-devops RFC 0105 PHC-8): the ops
// agents' pair is held in Vault for their Keychain, with no reader in the cluster.
func TestKalyaPremisesReaderClientTarget(t *testing.T) {
	tgt, err := GetTarget("ops-agents/kalya-premises-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/ops-agents", tgt.VaultPath)
	assert.Empty(t, tgt.Namespace)
	assert.Empty(t, tgt.ExternalSecret)
	assert.Equal(t, []string{"kalya_premises_client_id", "kalya_premises_client_secret"}, tgt.Keys)
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
	assert.Contains(t, tgt.Description, "--platform ops-agents-kalya-premises`")
	assert.Contains(t, tgt.Description, "scope kalya:premises_read,")
}
