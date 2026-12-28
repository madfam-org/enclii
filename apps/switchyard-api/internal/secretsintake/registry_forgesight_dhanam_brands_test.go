package secretsintake

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestForgeSightDhanamBrandsTarget(t *testing.T) {
	const id = "forgesight/dhanam-brands-client"
	target, err := GetTarget(id)
	require.NoError(t, err)
	assert.Equal(t, "secret/forgesight-dhanam-brands", target.VaultPath)
	assert.Equal(t, "forgesight", target.Namespace)
	assert.Equal(t, "forgesight-dhanam-brands-credentials", target.ExternalSecret)
	assert.Equal(t, []string{"dhanam_brands_client_id", "dhanam_brands_client_secret"}, target.Keys)
	assert.Equal(t, &GeneratePolicy{Disabled: true}, target.Generate)
	assert.Contains(t, target.Description, "--platform forgesight-dhanam-brands")
	reg, err := LoadRegistry()
	require.NoError(t, err)
	for name, other := range reg {
		if name == id {
			continue
		}
		assert.NotEqual(t, target.VaultPath, other.VaultPath, name)
		if other.Namespace == target.Namespace {
			assert.NotEqual(t, target.ExternalSecret, other.ExternalSecret, name)
		}
	}
}

// The intake writer reads the current document before it posts a merge.
// It has no reason to see the application's other credentials or descendants.
func TestForgeSightDhanamBrandsWriterPolicy(t *testing.T) {
	raw, err := os.ReadFile("../../../../scripts/provision-switchyard-vault-writer.sh")
	require.NoError(t, err)
	_, body, ok := strings.Cut(string(raw), "cat >\"$POLICY_HCL\" <<'EOF'\n")
	require.True(t, ok)
	body, _, ok = strings.Cut(body, "\nEOF\n")
	require.True(t, ok)
	rules := regexp.MustCompile(`(?m)^[ \t]*path\s+"[^"]*forgesight[^"]*"\s*\{[^}]*\}`).FindAllString(body, -1)
	require.Len(t, rules, 2)
	assert.Equal(t, strings.Fields(`path "secret/data/forgesight-dhanam-brands" {
        capabilities = ["create", "update", "read"]
    }`), strings.Fields(rules[0]))
	// A separate one-time pilot has no read, patch or update permission.
	assert.Equal(t, strings.Fields(`path "secret/data/forgesight-brand-pilot" {
        capabilities = ["create"]
    }`), strings.Fields(rules[1]))
}
