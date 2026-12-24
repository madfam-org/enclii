package secretsintake

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The two Hetzner Storage Box tokens (2026-12-16). Pinned because switchyard
// reads each by this exact path and single key at request time
// (internal/api/operator_provider_hetzner_storage.go), and because neither may
// ever be generated: a random value is not a Hetzner Console token, and Hetzner
// has no API that mints one.
func TestHetznerStorageTokenTargets(t *testing.T) {
	for id, key := range map[string]string{
		"enclii/hetzner-storage-read":  "hetzner_storage_read_token",
		"enclii/hetzner-storage-write": "hetzner_storage_write_token",
	} {
		t.Run(id, func(t *testing.T) {
			tgt, err := GetTarget(id)
			require.NoError(t, err)
			assert.Equal(t, "secret/enclii", tgt.VaultPath)
			assert.Equal(t, "enclii", tgt.Namespace)
			assert.Empty(t, tgt.ExternalSecret, "read from Vault at request time, projected nowhere")
			assert.Equal(t, []string{key}, tgt.Keys)
			require.NotNil(t, tgt.Generate)
			assert.True(t, tgt.Generate.Disabled, "a generated value is not a Hetzner token")
			assert.Contains(t, tgt.Description, "Created once in the Hetzner Console")
		})
	}
}
