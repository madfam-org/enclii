package secretsintake

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsolatedTrainingCustodyRoutes(t *testing.T) {
	cases := []struct {
		id, path, namespace, external string
		keys                          []string
	}{
		{"crea-sim/ui-oidc", "secret/crea-sim-gateway", "crea-sim", "crea-sim-gateway", []string{"crea_sim_janua_ui_id", "crea_sim_janua_ui_secret"}},
		{"crea-sim/mcp-oidc", "secret/crea-sim-gateway", "crea-sim", "crea-sim-gateway", []string{"crea_sim_janua_mcp_id", "crea_sim_janua_mcp_secret"}},
		{"crea-sim/selva-oidc", "secret/crea-sim-selva", "crea-sim", "crea-sim-selva", []string{"crea_sim_selva_id", "crea_sim_selva_secret"}},
		{"crea-sim/gateway-runtime", "secret/crea-sim-gateway", "crea-sim", "crea-sim-gateway", []string{"crea_sim_ctm_org_id", "crea_sim_database_namespace", "crea_sim_portal_database_url", "crea_sim_session_key", "sim01_context_key", "sim01_control_key", "sim02_context_key", "sim02_control_key", "sim03_context_key", "sim03_control_key"}},
		{"crea-sim/capture-runtime", "secret/crea-sim-captura", "crea-sim", "crea-sim-captura", []string{"crea_sim_database_namespace", "crea_sim_portal_database_url", "sim01_mail_key", "sim02_mail_key", "sim03_mail_key"}},
		{"crea-sim/kernel01-runtime", "secret/crea-sim-map01", "crea-sim", "crea-sim-map01", []string{"database_url", "map_simulation_context_key", "map_simulation_control_key", "map_simulation_mail_key", "map_simulation_mcp_client_id", "map_mcp_pseudonym_key"}},
		{"crea-sim/kernel02-runtime", "secret/crea-sim-map01", "crea-sim", "crea-sim-map02", []string{"map02_database_url", "map02_context_key", "map02_control_key", "map02_mail_key", "map02_mcp_pseudonym_key"}},
		{"crea-sim/kernel03-runtime", "secret/crea-sim-map01", "crea-sim", "crea-sim-map03", []string{"map03_database_url", "map03_context_key", "map03_control_key", "map03_mail_key", "map03_mcp_pseudonym_key"}},
		{"crea-sim/gateway-ca", "secret/crea-sim-gateway", "crea-sim", "crea-sim-gateway-ca", []string{"database_ca_pem"}},
		{"crea-sim/capture-ca", "secret/crea-sim-captura", "crea-sim", "crea-sim-captura-ca", []string{"database_ca_pem"}},
		{"crea-sim/kernel01-ca", "secret/crea-sim-map01", "crea-sim", "crea-sim-map01-ca", []string{"database_ca_pem"}},
		{"crea-sim/kernel02-ca", "secret/crea-sim-map01", "crea-sim", "crea-sim-map02-ca", []string{"map02_database_ca_pem"}},
		{"crea-sim/kernel03-ca", "secret/crea-sim-map01", "crea-sim", "crea-sim-map03-ca", []string{"map03_database_ca_pem"}},
		{"crea-sim/kernel01-telemetry", "secret/crea-sim-map01", "crea-sim", "crea-sim-map01", []string{"telemetry_gate_token", "telemetry_hmac_key"}},
		{"janua-staging/runtime-crypto", "secret/janua-staging", "janua-staging", "janua-staging-secrets", []string{"jwt_private_key", "jwt_public_key", "jwt_secret_key", "secret_key", "field_encryption_key"}},
		{"janua-staging/database", "secret/janua-staging", "janua-staging", "janua-staging-secrets", []string{"database_url"}},
		{"janua-staging/database-ca", "secret/janua-staging", "janua-staging", "janua-staging-ca", []string{"database_ca"}},
		{"janua-staging/redis", "secret/janua-staging", "janua-staging", "janua-staging-redis", []string{"redis_password", "redis_url"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			target, err := GetTarget(tc.id)
			require.NoError(t, err)
			require.Equal(t, tc.path, target.VaultPath)
			require.Equal(t, tc.namespace, target.Namespace)
			require.Equal(t, tc.external, target.ExternalSecret)
			require.Equal(t, tc.keys, target.Keys)
			for _, key := range target.Keys {
				require.Equal(t, strings.ToLower(key), key)
				require.NotContains(t, key, "owner")
				require.NotContains(t, key, "migrator")
				require.NotContains(t, key, "smtp")
				require.NotContains(t, key, "resend")
			}
		})
	}
}

// Kernels 02 and 03 share kernel 01's Vault path, so isolation between kernels
// rests on their keys: no property may be filed by two targets on that path,
// and each kernel's targets carry only its own prefix.
func TestTrainingKernelsSharePathWithDisjointKeys(t *testing.T) {
	registry, err := LoadRegistry()
	require.NoError(t, err)
	owner := map[string]string{}
	kernels := 0
	for id, target := range registry {
		if target.VaultPath != "secret/crea-sim-map01" {
			continue
		}
		kernels++
		require.True(t, strings.HasPrefix(id, "crea-sim/kernel0"), "only kernel targets file into the kernel path: %s", id)
		prefix := ""
		switch {
		case strings.HasPrefix(id, "crea-sim/kernel02-"):
			prefix = "map02_"
		case strings.HasPrefix(id, "crea-sim/kernel03-"):
			prefix = "map03_"
		}
		for _, key := range target.Keys {
			previous, taken := owner[key]
			require.False(t, taken, "%s files %s, already filed by %s", id, key, previous)
			owner[key] = id
			if prefix != "" {
				require.True(t, strings.HasPrefix(key, prefix), "%s files %s outside its own prefix", id, key)
			} else {
				require.False(t, strings.HasPrefix(key, "map02_") || strings.HasPrefix(key, "map03_"), "kernel 01 files %s", key)
			}
		}
	}
	require.Equal(t, 7, kernels, "three runtime, three CA and kernel 01's telemetry targets")
	require.Equal(t, "crea-sim/kernel01-runtime", owner["map_simulation_mcp_client_id"], "the public MCP client id is filed once, by kernel 01")
}

// RFC 0057, owner ruling 2026-11-12: the training kernel's telemetry custody
// lives on the kernel's own path. No training target files into the production
// gate's path, and the gate's target no longer accepts a training key.
func TestKernelTelemetryStaysInTrainingCustody(t *testing.T) {
	registry, err := LoadRegistry()
	require.NoError(t, err)
	for id, target := range registry {
		if strings.HasPrefix(id, "crea-sim/") {
			require.NotEqual(t, "secret/telemetry-gate", target.VaultPath, id)
			require.Equal(t, "crea-sim", target.Namespace, id)
		}
	}
	telemetry, err := GetTarget("crea-sim/kernel01-telemetry")
	require.NoError(t, err)
	require.Nil(t, telemetry.Generate, "generic generation: both consumers take a string of at least 32 characters")
	gate, err := GetTarget("telemetry-gate/runtime")
	require.NoError(t, err)
	require.Equal(t, []string{"crea_map_token", "postgres_password"}, gate.Keys)
}

// RFC 0057 T1 (2026-11-26): Umami's staging check shares the gate's Vault path
// and namespace but not its keys or its ExternalSecret, so neither pod maps the
// other's values. Generic generation: APP_SECRET and the Postgres password each
// take a hex string of at least 32 characters (the password sits inside a URL).
func TestTelemetryUmamiTargetKeepsItsOwnKeys(t *testing.T) {
	umami, err := GetTarget("telemetry-umami/runtime")
	require.NoError(t, err)
	require.Equal(t, "secret/telemetry-gate", umami.VaultPath)
	require.Equal(t, "telemetry", umami.Namespace)
	require.Equal(t, "telemetry-umami-secrets", umami.ExternalSecret)
	require.Equal(t, []string{"umami_app_secret", "umami_postgres_password"}, umami.Keys)
	require.Nil(t, umami.Generate)
	gate, err := GetTarget("telemetry-gate/runtime")
	require.NoError(t, err)
	require.NotEqual(t, gate.ExternalSecret, umami.ExternalSecret)
	for _, k := range umami.Keys {
		require.NotContains(t, gate.Keys, k)
	}
}

// RFC 0057 (2026-12-24): the passwords of Umami's database role and of its
// first account have their own target. It must not share keys with the runtime
// target: a submit prompts for every key of a target that is not in --generate,
// and a regenerated Postgres password would cut Umami off from its database.
func TestTelemetryUmamiAccessIsItsOwnTarget(t *testing.T) {
	access, err := GetTarget("telemetry-umami/access")
	require.NoError(t, err)
	require.Equal(t, "secret/telemetry-gate", access.VaultPath)
	require.Equal(t, "telemetry", access.Namespace)
	require.Equal(t, "telemetry-umami-access-secrets", access.ExternalSecret)
	require.Equal(t, []string{"umami_app_db_password", "umami_admin_password"}, access.Keys)
	require.Nil(t, access.Generate)
	for _, id := range []string{"telemetry-umami/runtime", "telemetry-gate/runtime"} {
		other, err := GetTarget(id)
		require.NoError(t, err)
		require.NotEqual(t, other.ExternalSecret, access.ExternalSecret)
		for _, k := range access.Keys {
			require.NotContains(t, other.Keys, k)
		}
	}
}

// RFC 0104 INV-53 (2026-12-24): the two database roles of the stored totals
// have their own target, so that generating their passwords never asks for,
// or regenerates, a key of another telemetry target.
func TestTelemetryUmamiTotalsIsItsOwnTarget(t *testing.T) {
	totals, err := GetTarget("telemetry-umami/totals")
	require.NoError(t, err)
	require.Equal(t, "secret/telemetry-gate", totals.VaultPath)
	require.Equal(t, "telemetry", totals.Namespace)
	require.Equal(t, "telemetry-visit-totals-secrets", totals.ExternalSecret)
	require.Equal(t, []string{"umami_totals_db_password", "gate_totals_db_password"}, totals.Keys)
	require.Nil(t, totals.Generate)
	for _, id := range []string{
		"telemetry-umami/runtime", "telemetry-umami/access", "telemetry-umami/oidc-janua",
		"telemetry-umami/signin-session", "telemetry-gate/runtime",
	} {
		other, err := GetTarget(id)
		require.NoError(t, err)
		require.NotEqual(t, other.ExternalSecret, totals.ExternalSecret)
		for _, k := range totals.Keys {
			require.NotContains(t, other.Keys, k)
		}
	}
}

// The gate's nightly copy reads the store as a role of its own. Its password
// has its own target and its own ExternalSecret, so generating it never asks
// for, or regenerates, a key of another telemetry target.
func TestTelemetryGateBackupIsItsOwnTarget(t *testing.T) {
	backup, err := GetTarget("telemetry-gate/backup")
	require.NoError(t, err)
	require.Equal(t, "secret/telemetry-gate", backup.VaultPath)
	require.Equal(t, "telemetry", backup.Namespace)
	require.Equal(t, "telemetry-backup-secrets", backup.ExternalSecret)
	require.Equal(t, []string{"gate_backup_db_password"}, backup.Keys)
	require.Nil(t, backup.Generate)
	for _, id := range []string{
		"telemetry-umami/runtime", "telemetry-umami/access", "telemetry-umami/oidc-janua",
		"telemetry-umami/signin-session", "telemetry-umami/totals", "telemetry-gate/runtime",
	} {
		other, err := GetTarget(id)
		require.NoError(t, err)
		require.NotEqual(t, other.ExternalSecret, backup.ExternalSecret)
		for _, k := range backup.Keys {
			require.NotContains(t, other.Keys, k)
		}
	}
}

// RFC 0104 INV-46 (2026-12-24): the staff sign-in's client pair is filed by the
// OIDC provisioner and its cookie key by --generate, so each has its own target
// and neither run asks for the other's values. One ExternalSecret reads both.
func TestTelemetryUmamiSigninTargets(t *testing.T) {
	client, err := GetTarget("telemetry-umami/oidc-janua")
	require.NoError(t, err)
	require.Equal(t, []string{"umami_signin_client_id", "umami_signin_client_secret"}, client.Keys)
	session, err := GetTarget("telemetry-umami/signin-session")
	require.NoError(t, err)
	require.Equal(t, []string{"umami_signin_cookie_secret"}, session.Keys)
	signin := append(append([]string{}, client.Keys...), session.Keys...)
	for _, target := range []Target{client, session} {
		require.Equal(t, "secret/telemetry-gate", target.VaultPath)
		require.Equal(t, "telemetry", target.Namespace)
		require.Equal(t, "telemetry-umami-signin-secrets", target.ExternalSecret)
		require.Nil(t, target.Generate)
	}
	for _, id := range []string{"telemetry-umami/runtime", "telemetry-umami/access", "telemetry-gate/runtime"} {
		other, err := GetTarget(id)
		require.NoError(t, err)
		require.NotEqual(t, other.ExternalSecret, client.ExternalSecret)
		for _, k := range signin {
			require.NotContains(t, other.Keys, k)
		}
	}
}
