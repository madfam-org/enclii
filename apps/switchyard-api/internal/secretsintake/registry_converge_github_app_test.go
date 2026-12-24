package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// converge-dash's read-only GitHub App (2026-12-15, internal-devops RFC 0094
// P2, PC-5 and PC-36). Pinned end to end because each link fails silently: a
// wrong Vault path is a write nothing reads, a wrong key is an ExternalSecret
// that syncs nothing, and joining converge-dash-secrets would hold that
// all-or-nothing sync until the App's three values exist.
func TestConvergeGitHubAppTarget(t *testing.T) {
	reg, err := LoadRegistry()
	require.NoError(t, err)

	tgt, err := GetTarget("converge-dash/github-app")
	require.NoError(t, err)
	assert.Equal(t, "secret/converge-dash", tgt.VaultPath)
	assert.Equal(t, "converge-dash", tgt.Namespace)
	assert.Equal(t, "converge-dash-github-app", tgt.ExternalSecret)
	assert.NotEqual(t, "converge-dash-secrets", tgt.ExternalSecret,
		"the App's values must not join converge-dash's main ExternalSecret")
	assert.Equal(t, []string{"github_app_id", "github_app_installation_id", "github_app_private_key_b64"}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "converge-dash's ExternalSecrets map lowercase properties verbatim")
	}
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "GitHub issues these values; a random value is not an App credential")
	assert.NotEmpty(t, tgt.Label)
	assert.Contains(t, tgt.Description, "read-only")
	assert.Contains(t, tgt.Description, "--stdin", "the masked prompt truncates a key this long on macOS")
	assert.NotContains(t, strings.ToLower(tgt.Description), "write", "a read-only App")

	// No other target on secret/converge-dash shares a key or this ExternalSecret.
	for name, other := range reg {
		if other.VaultPath != "secret/converge-dash" || name == "converge-dash/github-app" {
			continue
		}
		assert.NotEqual(t, tgt.ExternalSecret, other.ExternalSecret, "shares the ExternalSecret of %s", name)
		for _, k := range other.Keys {
			assert.NotContains(t, tgt.Keys, k, "shares key %s with %s", k, name)
		}
	}
}
