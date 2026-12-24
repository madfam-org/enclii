package secretsintake

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CEQ's brand kits of tenant zero (internal-devops RFC 0110 DL-4): the ops agents'
// pair is held in Vault for their Keychain, with no reader in the cluster. It is
// the only ops-agents pair whose scope writes, so the description must say so.
func TestCeqBrandKitsSyncClientTarget(t *testing.T) {
	tgt, err := GetTarget("ops-agents/ceq-brand-kits-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/ops-agents", tgt.VaultPath)
	assert.Empty(t, tgt.Namespace)
	assert.Empty(t, tgt.ExternalSecret)
	assert.Equal(t, []string{"ceq_brand_kits_client_id", "ceq_brand_kits_client_secret"}, tgt.Keys)
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
	assert.Contains(t, tgt.Description, "--platform ops-agents-ceq-brand-kits`")
	assert.Contains(t, tgt.Description, "scope ceq:brand-kit-sync,")
	assert.Contains(t, tgt.Description, "a write to tenant zero only")
}
