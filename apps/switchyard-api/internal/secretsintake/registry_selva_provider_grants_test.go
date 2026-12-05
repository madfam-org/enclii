package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Selva's provider credit grants: one operator-declared JSON document in one
// property of secret/selva, delivered by its own ExternalSecret. Pinned end to
// end against selva-office infra/k8s/production/provider-grants-external-secret.yaml
// because each link fails silently: a wrong Vault path or property is a write
// that ExternalSecret never reads, a wrong ExternalSecret name or namespace
// means intake never refreshes the Secret the pods mount, and a target that
// could be generated would replace the declaration with random bytes.
func TestSelvaProviderGrantsTarget(t *testing.T) {
	tgt, err := GetTarget("selva/provider-grants")
	require.NoError(t, err)
	assert.Equal(t, "secret/selva", tgt.VaultPath)
	assert.Equal(t, "selva", tgt.Namespace)
	assert.Equal(t, "selva-provider-grants", tgt.ExternalSecret)
	assert.Equal(t, []string{"provider_grants_json"}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; the ExternalSecret reads this property verbatim")
	}
	assert.NotEmpty(t, tgt.Label)
	assert.NotEmpty(t, tgt.Description)

	require.NotNil(t, tgt.Generate, "a declaration is supplied by the operator")
	assert.True(t, tgt.Generate.Disabled, "a grant declaration is typed by the operator, never generated")
	assert.Empty(t, tgt.Generate.Profile)
	assert.Empty(t, tgt.Generate.Group)
	assert.Zero(t, tgt.Generate.Bytes)

	// Its ExternalSecret reads this one property: no other target may refresh
	// it, and no other target on secret/selva may write the property.
	reg, err := LoadRegistry()
	require.NoError(t, err)
	for name, other := range reg {
		if name == tgt.ID {
			continue
		}
		if other.Namespace == tgt.Namespace {
			assert.NotEqual(t, tgt.ExternalSecret, other.ExternalSecret, "%s shares the grants ExternalSecret", name)
		}
		if other.VaultPath != tgt.VaultPath {
			continue
		}
		for _, k := range other.Keys {
			assert.NotEqual(t, "provider_grants_json", strings.ToLower(k), "%s also writes the grants property", name)
		}
	}
}
