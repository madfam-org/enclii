package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFulcraIndependentTargets(t *testing.T) {
	reg, err := LoadRegistry()
	require.NoError(t, err)
	require.NotEmpty(t, reg)
	login, session := reg["fulcra/web-oidc"], reg["fulcra/web-session"]
	require.Equal(t, []string{"auth_janua_client_id", "auth_janua_client_secret"}, login.Keys)
	require.Equal(t, []string{"fulcra_session_secret"}, session.Keys)
	require.Equal(t, &GeneratePolicy{Disabled: true}, login.Generate)
	require.Equal(t, &GeneratePolicy{Bytes: 32}, session.Generate)
	require.Equal(t, 32, session.GenerateBytes())
	require.Equal(t, "fulcra-web-oidc", login.ExternalSecret)
	require.Equal(t, "fulcra-web-session", session.ExternalSecret)
	require.Equal(t, "secret/fulcra-web-oidc", login.VaultPath)
	require.Equal(t, "secret/fulcra-web-session", session.VaultPath)
	for _, item := range []Target{login, session} {
		require.Equal(t, "fulcra", item.Namespace)
		require.NotEmpty(t, item.Label)
		require.NotEmpty(t, item.Description)
		require.NotEqual(t, "fulcra-secrets", item.ExternalSecret)
		require.NoError(t, validateGenerationPolicy(item))
	}
	for id, other := range reg {
		if id == login.ID || id == session.ID {
			continue
		}
		require.False(t, strings.HasPrefix(id, "fulcra/"))
		require.NotEqual(t, login.VaultPath, other.VaultPath)
		require.NotEqual(t, session.VaultPath, other.VaultPath)
		require.NotEqual(t, login.ExternalSecret, other.ExternalSecret)
		require.NotEqual(t, session.ExternalSecret, other.ExternalSecret)
	}
}
