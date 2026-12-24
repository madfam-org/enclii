package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fortuna's GitHub App (2026-12-23). Pinned end to end because each link fails
// silently: a wrong Vault path is a write nothing reads, and a wrong key is an
// ExternalSecret that syncs nothing.
func TestFortunaGitHubAppTarget(t *testing.T) {
	reg, err := LoadRegistry()
	require.NoError(t, err)

	tgt, err := GetTarget("fortuna/github-app")
	require.NoError(t, err)
	assert.Equal(t, "secret/fortuna-github-app", tgt.VaultPath)
	assert.Equal(t, "fortuna", tgt.Namespace)
	assert.Equal(t, "fortuna-github-app", tgt.ExternalSecret)
	assert.Equal(t, []string{"github_app_id", "github_app_installation_id", "github_app_private_key_b64"}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Fortuna's ExternalSecrets map lowercase properties verbatim")
	}
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "GitHub issues these values; a random value is not an App credential")
	assert.NotEmpty(t, tgt.Label)
	assert.Contains(t, tgt.Description, "--stdin", "the masked prompt truncates a key this long on macOS")

	// The write is a read-merge-write, so a shared path would let the intake
	// writer read whatever else lives there.
	for name, other := range reg {
		assert.NotEqual(t, "secret/fortuna", other.VaultPath, "%s reaches Fortuna's main secret path", name)
		if name == "fortuna/github-app" {
			continue
		}
		assert.NotEqual(t, tgt.VaultPath, other.VaultPath, "shares the Vault path of %s", name)
		assert.NotEqual(t, tgt.ExternalSecret, other.ExternalSecret, "shares the ExternalSecret of %s", name)
	}
}
