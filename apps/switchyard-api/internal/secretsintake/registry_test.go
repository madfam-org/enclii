package secretsintake

import (
	"encoding/base64"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadRegistry(t *testing.T) {
	reg, err := LoadRegistry()
	require.NoError(t, err)
	assert.Len(t, reg, 204)
	assert.Contains(t, reg, "ceq/vast-api-key")
	assert.Contains(t, reg, "karafiel/web-oidc-janua")
	adminSession := reg["karafiel/admin-session"]
	assert.Equal(t, "secret/karafiel", adminSession.VaultPath)
	assert.Equal(t, "karafiel-admin-session", adminSession.ExternalSecret)
	assert.Equal(t, []string{"admin_session_secret"}, adminSession.Keys)
	tgt := reg["ceq/vast-api-key"]
	assert.Equal(t, "secret/ceq", tgt.VaultPath)
	assert.Equal(t, "ceq-orchestrator-secrets", tgt.ExternalSecret)
}

func TestMoneyMovesKarafielIntake(t *testing.T) {
	target, err := GetTarget("money-moves/karafiel-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/money-moves", target.VaultPath)
	assert.Equal(t, "money-moves", target.Namespace)
	assert.Equal(t, "money-moves-karafiel", target.ExternalSecret)
	assert.Equal(t, []string{"karafiel_client_id", "karafiel_client_secret"}, target.Keys)
	require.NotNil(t, target.Generate)
	assert.True(t, target.Generate.Disabled, "only Janua issues the pair")
	assert.Contains(t, target.Description, "--platform money-moves-karafiel")
	assert.Contains(t, target.Description, "karafiel:money-moves-read")
}

func TestGetTarget(t *testing.T) {
	tgt, err := GetTarget("enclii/internal-api-key")
	require.NoError(t, err)
	assert.Equal(t, "secret/enclii", tgt.VaultPath)
	assert.Equal(t, "enclii-internal-api-key", tgt.ExternalSecret)

	_, err = GetTarget("unknown/target")
	require.Error(t, err)
}

func TestListTargetsSorted(t *testing.T) {
	list, err := ListTargets()
	require.NoError(t, err)
	require.Len(t, list, 204)
	for i := 1; i < len(list); i++ {
		assert.Less(t, list[i-1].ID, list[i].ID, "targets should be sorted by id")
	}
	ids := make([]string, len(list))
	for i, t := range list {
		ids[i] = t.ID
	}
	assert.Equal(t, []string{
		"angelia/courier-alertmanager",
		"angelia/courier-channel-tokens",
		"angelia/courier-database-url",
		"angelia/courier-producer-keys",
		"angelia/courier-webhook-signing-keys",
		"avala/api-runtime",
		"avala/nauta-panal-client",
		"avala/nauta-panal-pilot",
		"avala/oidc-janua",
		"avala/tezca-webhook-secret",
		"ceq/cpu-worker-oauth",
		"ceq/janua-client-secret",
		"ceq/vast-api-key",
		"converge-dash/dhanam-token",
		"converge-dash/enclii-token",
		"converge-dash/github-app",
		"converge-dash/internal-read",
		"converge-dash/phynd-crm-token",
		"converge-dash/selva-client",
		"converge-dash/session",
		"converge-dash/web-oidc",
		"coupler/janua-service-token",
		"crea-map/internal-api-key",
		"crea-map/janua-mail-client",
		"crea-map/kalya-feeds",
		"crea-map/mcp-pseudonym-key",
		"crea-map/padlet-api-key",
		"crea-map/rls-por-caso",
		"crea-map/selva-api-key",
		"crea-map/web-oidc",
		"crea-portal/session",
		"crea-portal/ui-oidc",
		"crea/porkbun-registrar",
		"creator-census/web-oidc",
		"creator-census/web-session",
		"creator-census/youtube-key",
		"curata/oidc-janua",
		"cv/hcm-client",
		"cv/web-oidc",
		"cv/web-session",
		"data/pgbouncer-auth",
		"dhanam/app-infra",
		"dhanam/banxico",
		"dhanam/billing-webhook-secret",
		"dhanam/brand-fetcher-extra-refused-cidrs",
		"dhanam/brand-fetcher-token",
		"dhanam/brand-fetcher-token-sha256",
		"dhanam/convergence",
		"dhanam/karafiel-callback-secret",
		"dhanam/nauta-panal-client",
		"dhanam/nauta-panal-pilot",
		"dhanam/oidc-janua",
		"dhanam/referral-webhook-secret",
		"dhanam/session-auth",
		"dhanam/stripe-mx-live",
		"digifab-quoting/phynd-crm-lead-intake",
		"digifab-quoting/pravara-intake",
		"digifab-quoting/web-oidc",
		"digifab-quoting/web-session",
		"enclii/addon-db-backups",
		"enclii/cloudflare-analytics-read",
		"enclii/hetzner-storage-read",
		"enclii/hetzner-storage-write",
		"enclii/internal-api-key",
		"enclii/waybill-internal-api-key",
		"family-history/api-access",
		"family-history/web-oidc",
		"family-history/web-session",
		"fashion-cabinet/asset-shells-publisher",
		"forgesight/brand-pilot",
		"forgesight/dhanam-brands-client",
		"forj/pravara-intake",
		"forj/web-oidc",
		"fortuna/github-app",
		"fulcra/web-oidc",
		"fulcra/web-session",
		"janua/internal-api-key",
		"kalya/internal-api-key",
		"kalya/phynd-crm-lead-intake",
		"karafiel-staging/admin-oidc",
		"karafiel-staging/admin-session",
		"karafiel-staging/core",
		"karafiel-staging/web-oidc",
		"karafiel/admin-oidc-janua",
		"karafiel/admin-session",
		"karafiel/dhanam-bank-ledger-client",
		"karafiel/dhanam-brands-client",
		"karafiel/dhanam-cost-events-client",
		"karafiel/dhanam-scheduled-payments-client",
		"karafiel/dhanam-webhook-secret",
		"karafiel/hcm-signing-bindings",
		"karafiel/nauta-panal-client",
		"karafiel/nauta-panal-pilot",
		"karafiel/pac-test-key",
		"karafiel/web-oidc-janua",
		"lexidrop/oidc-janua",
		"lexidrop/selva-inference",
		"madfam-crawler/api-key-avala",
		"madfam-crawler/api-key-forgesight",
		"madfam-crawler/api-key-fortuna",
		"madfam-crawler/api-key-rondelio",
		"madfam-crawler/api-key-tezca",
		"madfam-crawler/api-key-tulana",
		"madfam-site/phynd-crm-lead-intake",
		"money-moves/karafiel-client",
		"monitoring/alertmanager-smtp",
		"monitoring/grafana-admin",
		"nauta/converge-dash-cogs-client",
		"nauta/converge-dash-estate-client",
		"nauta/dhanam-cogs-client",
		"nauta/erp-notification-producers",
		"nauta/internal-probe-key",
		"nauta/international-bank-details",
		"nauta/kalya-feed-tokens",
		"nauta/karafiel-cogs-client",
		"nauta/oidc-janua",
		"nauta/oidc-janua-portal",
		"nauta/phynd-crm-oauth",
		"nauta/symbiosis-hcm-oauth",
		"nauta/symbiosis-hcm-token",
		"nuit-one/web-oidc",
		"ops-agents/ceq-brand-kits-client",
		"ops-agents/converge-dash-cogs-client",
		"ops-agents/dhanam-cogs-client",
		"ops-agents/enclii-cogs-client",
		"ops-agents/kalya-premises-client",
		"ops-agents/karafiel-cogs-client",
		"ops-agents/nauta-cogs-client",
		"ops-agents/phynd-crm-pipeline-client",
		"ops-agents/pravara-cogs-client",
		"ops-agents/selva-cogs-client",
		"phynd-crm/convergence",
		"phynd-crm/default-task-owner",
		"phynd-crm/lead-intake",
		"phynd-crm/oidc-janua",
		"phynd-crm/staff-bootstrap",
		"platform/comms-resend-api-key",
		"polygloss/oidc-janua",
		"pravara-mes/asset-shells-publisher-madfam-ecosystem",
		"pravara-mes/dhanam-cost-events-client",
		"pravara-mes/fabrication-prep-client",
		"pravara-mes/yantra4d-step-reader",
		"routecraft/billing-relay",
		"selva/converge-dash-cogs-client",
		"selva/dhanam-cogs-client",
		"selva/dhanam-cost-events-client",
		"selva/enclii-cogs-client",
		"selva/karafiel-cogs-client",
		"selva/nauta-cogs-client",
		"selva/pravara-cogs-client",
		"selva/pravara-mes-client",
		"selva/provider-grants",
		"selva/yantra4d-client",
		"symbiosis-hcm/dhanam-cost-events-client",
		"symbiosis-hcm/dhanam-writer-client",
		"symbiosis-hcm/karafiel-client",
		"symbiosis-hcm/map-absence-feed",
		"symbiosis-hcm/nauta-labor-hours-client",
		"symbiosis-hcm/signing-bindings",
		"synthetics/dhanam-staging-checkout",
		"telemetry-gate/backup",
		"telemetry-gate/runtime",
		"telemetry-umami/access",
		"telemetry-umami/oidc-janua",
		"telemetry-umami/runtime",
		"telemetry-umami/signin-session",
		"telemetry-umami/totals",
		"telesia/oidc-janua",
		"telesia/runtime",
		"telesia/web-session",
		"tezca/dhanam-webhook-secret",
		"tulana/commercial-ga-evidence-token",
		"tulana/dhanam-cogs-client",
		"tulana/django-secret-key",
		"tulana/product-offer-ga-evidence-token",
		"tulana/selva-webhook-secret",
		"voxa-staging/api-runtime",
		"voxa-staging/web-session",
		"voxa/api-runtime",
		"voxa/selva-client",
		"voxa/web-session",
		"yantra4d/asset-shells-publisher",
		"zavlo/api-runtime",
		"zavlo/billing",
		"zavlo/blockchain",
		"zavlo/cfdi-emitter",
		"zavlo/email",
		"zavlo/karafiel-hmac",
	}, legacyTargetIDs(ids))
}

// zavlo on Enclii (2026-10-21): zavlo-api projects one ExternalSecret per
// target, all from secret/zavlo in namespace zavlo. Pin the routing so a
// rename is a test failure and not a silent write to the wrong Secret.
func TestZavloEncliiTargets(t *testing.T) {
	cases := []struct {
		id             string
		externalSecret string
		keys           []string
	}{
		{"zavlo/api-runtime", "zavlo-api-runtime", []string{"redis_url"}},
		{"zavlo/email", "zavlo-api-email", []string{"resend_api_key"}},
		{"zavlo/blockchain", "zavlo-api-blockchain", []string{"wallet_private_key", "polygon_rpc_url", "contract_address"}},
		{"zavlo/billing", "zavlo-api-billing", []string{"dhanam_webhook_secret", "federation_api_token"}},
		{"zavlo/karafiel-hmac", "zavlo-api-karafiel", []string{"zavlo_karafiel_hmac_secret"}},
		{"zavlo/cfdi-emitter", "zavlo-service-clients", []string{"zavlo_cfdi_emitter_client_id", "zavlo_cfdi_emitter_client_secret"}},
	}
	seen := map[string]string{}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/zavlo", tgt.VaultPath)
			assert.Equal(t, "zavlo", tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret)
			assert.Equal(t, tc.keys, tgt.Keys)
		})
		for _, k := range tc.keys {
			prev, dup := seen[k]
			assert.False(t, dup, "key %s is written by both %s and %s", k, prev, tc.id)
			seen[k] = tc.id
		}
	}
}

// The 2026-09-03 batch: the operator had to break-glass `vault kv patch` for
// these because no target existed. Pin their routing so a rename is a test
// failure and not a silent write to the wrong Vault path.
func TestSeptember2026Targets(t *testing.T) {
	cases := []struct {
		id        string
		vaultPath string
		keys      []string
	}{
		{"crea-map/internal-api-key", "secret/crea-map", []string{"internal_api_key"}},
		{"crea-map/kalya-feeds", "secret/crea-map", []string{"kalya_occupancy_feed_url", "kalya_capacity_feed_url"}},
		{"crea-map/janua-mail-client", "secret/crea-map", []string{"janua_mail_client_id", "janua_mail_client_secret"}},
		{"symbiosis-hcm/map-absence-feed", "secret/symbiosis-hcm", []string{"map_absence_feed_url", "map_absence_feed_key"}},
		{"nauta/kalya-feed-tokens", "secret/nauta", []string{"kalya_feed_tokens"}},
		{"nauta/symbiosis-hcm-token", "secret/nauta", []string{"symbiosis_hcm_token"}},
		{"janua/internal-api-key", "secret/janua", []string{"internal_api_key"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, tc.vaultPath, tgt.VaultPath)
			assert.Equal(t, tc.keys, tgt.Keys)
			assert.NotEmpty(t, tgt.Label)
			assert.NotEmpty(t, tgt.Namespace)
		})
	}
}

// The nauta→Symbiosis-HCM OAuth machine edge (2026-09-08). Its id+secret pair
// is filed by `enclii secrets provision oidc --platform nauta-symbiosis-hcm`.
// Distinct from nauta/symbiosis-hcm-token (a static bearer) by BOTH its keys
// and its ExternalSecret: it projects through nauta-hcm-oauth — nauta #264's
// DEDICATED, isolated ExternalSecret — not nauta-web-secrets, so a not-yet-
// provisioned client degrades only the RH slice. It shares secret/nauta with
// every other nauta target; the intake write is a merge, so it lands alongside
// them without clobbering. Lowercase properties to match the ExternalSecret's
// `property:` fields (ESO is all-or-nothing per ExternalSecret).
func TestNautaSymbiosisHCMOAuthTarget(t *testing.T) {
	tgt, err := GetTarget("nauta/symbiosis-hcm-oauth")
	require.NoError(t, err)
	assert.Equal(t, "secret/nauta", tgt.VaultPath)
	assert.Equal(t, "nauta", tgt.Namespace)
	assert.Equal(t, "nauta-hcm-oauth", tgt.ExternalSecret,
		"must be the dedicated isolated ExternalSecret, not nauta-web-secrets")
	assert.Equal(t, []string{
		"symbiosis_hcm_oauth_client_id",
		"symbiosis_hcm_oauth_client_secret",
	}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k,
			"key %q must be lowercase to match nauta's ExternalSecret property", k)
	}
}

// The entitlement fail-open probe key (nauta #297). Shares secret/nauta with
// every other nauta target — the intake write is a merge, so it lands alongside
// them without clobbering. Deliberately NOT janua_internal_api_key: the probe
// must not carry a credential to the identity provider to ask whether that
// credential is missing. Pinned here so a rename is a test failure and not a
// silent write to a path nothing reads. The key is lowercase to match the
// `property:` field nauta's ExternalSecret will reference (ESO is all-or-nothing
// per ExternalSecret). No generate policy is declared, so it inherits the
// default entropy — which is what makes `--generate nauta_internal_probe_key`
// mint a value the operator never handles.
func TestNautaInternalProbeKeyTarget(t *testing.T) {
	tgt, err := GetTarget("nauta/internal-probe-key")
	require.NoError(t, err)
	assert.Equal(t, "secret/nauta", tgt.VaultPath)
	assert.Equal(t, "nauta", tgt.Namespace)
	assert.Equal(t, "nauta-web-secrets", tgt.ExternalSecret)
	assert.Equal(t, []string{"nauta_internal_probe_key"}, tgt.Keys)
	assert.NotEmpty(t, tgt.Label)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k,
			"key %q must be lowercase to match nauta's ExternalSecret property", k)
	}
	// No custom generate policy: --generate must still work at the default.
	assert.Nil(t, tgt.Generate)
	assert.Equal(t, DefaultGenerateBytes, tgt.GenerateBytes())
}

// The crea-map #303 batch: the Selva AI-gateway bearer and the RLS-por-caso
// switch (K23). BOTH are operator-supplied value-intake — never generated: the
// Selva bearer is minted on the Selva side and the RLS switch is a plain on/off
// string. They share secret/crea-map and crea-map-secrets with the other
// crea-map targets; the intake write is a merge, so they land alongside them
// without clobbering. Lowercase properties to match crea-map's ExternalSecret
// `property:` fields (ESO is all-or-nothing per ExternalSecret). Pinned so a
// rename is a test failure, not a silent write to a path nothing reads.
func TestCreaMap303Targets(t *testing.T) {
	cases := []struct {
		id   string
		keys []string
	}{
		{"crea-map/selva-api-key", []string{"selva_api_key"}},
		{"crea-map/rls-por-caso", []string{"rls_por_caso"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/crea-map", tgt.VaultPath)
			assert.Equal(t, "crea-map", tgt.Namespace)
			assert.Equal(t, "crea-map-secrets", tgt.ExternalSecret)
			assert.Equal(t, tc.keys, tgt.Keys)
			assert.NotEmpty(t, tgt.Label)
			for _, k := range tgt.Keys {
				assert.Equal(t, strings.ToLower(k), k,
					"key %q must be lowercase to match crea-map's ExternalSecret property", k)
			}
			// Value-intake, not generatable: no generate policy declared.
			assert.Nil(t, tgt.Generate)
		})
	}
}

// The crea-map Padlet API key (2026-12-08). Supplied-only: the centre's paid
// Padlet account mints it, so --generate must be refused. Unlike the #303
// batch it names its own ExternalSecret, crea-map-padlet: crea-map-secrets is
// written by the provisioning API from request values and no ExternalSecret
// owns it, so naming it here would leave the Vault property unread and the
// intake force-sync aimed at an object that does not exist. Pinned so a rename
// is a test failure, not a silent write to a path nothing reads.
func TestCreaMapPadletApiKeyTarget(t *testing.T) {
	tgt, err := GetTarget("crea-map/padlet-api-key")
	require.NoError(t, err)
	assert.Equal(t, "secret/crea-map", tgt.VaultPath)
	assert.Equal(t, "crea-map", tgt.Namespace)
	assert.Equal(t, "crea-map-padlet", tgt.ExternalSecret)
	assert.Equal(t, []string{"padlet_api_key"}, tgt.Keys)
	assert.NotEmpty(t, tgt.Label)
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "the Padlet key is minted by Padlet, never by Switchyard")
	assert.Empty(t, tgt.Generate.Profile)
	assert.Empty(t, tgt.Generate.Group)
}

// The MAP MCP pseudonym key (crea-map #866, 2026-10-07): the HMAC key behind
// the MCP's U-/I- pseudonyms. Value-intake, NEVER generated: crea-map-secrets
// is hand-maintained (no active ExternalSecret), so the operator provisions the
// SAME value into the pod Secret, and a server-minted value would never leave
// Vault. It shares secret/crea-map and the crea-map-secrets name with the other
// crea-map targets; the intake write is a merge. Lowercase property for the
// future ExternalSecret (ESO is all-or-nothing per ExternalSecret). Pinned so a
// rename is a test failure, not a silent write to a path nothing reads.
func TestCreaMapMcpPseudonymKeyTarget(t *testing.T) {
	tgt, err := GetTarget("crea-map/mcp-pseudonym-key")
	require.NoError(t, err)
	assert.Equal(t, "secret/crea-map", tgt.VaultPath)
	assert.Equal(t, "crea-map", tgt.Namespace)
	assert.Equal(t, "crea-map-secrets", tgt.ExternalSecret)
	assert.Equal(t, []string{"map_mcp_pseudonym_key"}, tgt.Keys)
	assert.NotEmpty(t, tgt.Label)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k,
			"key %q must be lowercase to match crea-map's ExternalSecret property", k)
	}
	// Value-intake, not generatable: no generate policy declared.
	assert.Nil(t, tgt.Generate)
}

// The 2026-09-05 Courier batch (+ the 2026-09-23 ledger URL). Angelia OWNS these targets: it verifies
// every one of the credentials, so secret/angelia is the single writable home
// and every consumer reads that copy cross-path. Pinning the routing here makes
// a rename a test failure rather than a silent write to the wrong Vault path —
// and a wrong path is invisible until a page fails to reach a person.
func TestCourierTargets(t *testing.T) {
	cases := []struct {
		id   string
		keys []string
	}{
		{"angelia/courier-producer-keys", []string{
			"courier_producer_key_alarms",
			"courier_producer_key_enclii_ops",
			"courier_producer_key_tulana",
			"courier_producer_key_madfam_site",
		}},
		{"angelia/courier-channel-tokens", []string{
			"courier_telegram_bot_token",
			"courier_slack_bot_token",
		}},
		{"angelia/courier-alertmanager", []string{
			"courier_alertmanager_secret",
		}},
		// Courier Part A (2026-09-23): the durable ledger's connection string.
		// angelia-courier-secrets projects it as DATABASE_URL; a wrong property
		// name here is an api that refuses to start once COURIER_LEDGER=postgres.
		{"angelia/courier-database-url", []string{
			"courier_database_url",
		}},
		// R23 (2026-09-05): the webhook channel's signing keys. One per producer,
		// suffix-paired with the producer key above — pinned side by side so a
		// renamed producer breaks here, not as a 503 on a customer's receiver.
		{"angelia/courier-webhook-signing-keys", []string{
			"courier_webhook_signing_key_alarms",
			"courier_webhook_signing_key_enclii_ops",
			"courier_webhook_signing_key_tulana",
			"courier_webhook_signing_key_madfam_site",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/angelia", tgt.VaultPath)
			assert.Equal(t, "angelia", tgt.Namespace)
			assert.Equal(t, "angelia-courier-secrets", tgt.ExternalSecret)
			assert.Equal(t, tc.keys, tgt.Keys)
			assert.NotEmpty(t, tgt.Label)
		})
	}
}

// Telesia (2026-09-12; web-session 2026-10-31). All three targets write to ONE Vault path — the intake write
// is a merge — and every property is lowercase because telesia's ExternalSecrets
// reference lowercase `property:` fields and ESO is all-or-nothing per
// ExternalSecret. Pinning the routing here makes a rename a test failure instead
// of a silent write to a path nothing reads.
func TestTelesiaTargets(t *testing.T) {
	cases := []struct {
		id             string
		externalSecret string
		keys           []string
	}{
		{"telesia/oidc-janua", "telesia-web-secrets", []string{
			"janua_client_id",
			"janua_client_secret",
		}},
		{"telesia/runtime", "telesia-api-secrets", []string{
			"database_url",
			"direct_database_url",
			"redis_url",
		}},
		{"telesia/web-session", "telesia-web-secrets", []string{
			"auth_secret",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/telesia", tgt.VaultPath)
			assert.Equal(t, "telesia", tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret)
			assert.Equal(t, tc.keys, tgt.Keys)
			assert.NotEmpty(t, tgt.Label)
			for _, k := range tgt.Keys {
				assert.Equal(t, strings.ToLower(k), k,
					"key %q must be lowercase to match telesia's ExternalSecret property", k)
			}
		})
	}
}

// telesia/web-session is minted server-side with --generate: 48 bytes, matching
// telesia's own runbook and above the 32-character floor its env schema enforces.
func TestTelesiaWebSessionGenerates(t *testing.T) {
	tgt, err := GetTarget("telesia/web-session")
	require.NoError(t, err)
	assert.Equal(t, 48, tgt.GenerateBytes())
	require.NotNil(t, tgt.Generate)
	assert.False(t, tgt.Generate.Disabled, "auth_secret must be mintable with --generate")
}

// Optional scheduling credentials must never share the database/login projection.
func TestKalyaProvisioningCustody(t *testing.T) {
	key, err := GetTarget("kalya/internal-api-key")
	require.NoError(t, err)
	assert.Equal(t, "secret/kalya", key.VaultPath)
	assert.Equal(t, "kalya", key.Namespace)
	assert.Equal(t, "kalya-internal-api-key", key.ExternalSecret)
	assert.Equal(t, []string{"internal_api_key"}, key.Keys)
	assert.Equal(t, 32, key.GenerateBytes())

	feed, err := GetTarget("nauta/kalya-feed-tokens")
	require.NoError(t, err)
	assert.Equal(t, "nauta-kalya-feeds", feed.ExternalSecret)
	assert.Equal(t, "secret/nauta", feed.VaultPath)
	assert.Equal(t, []string{"kalya_feed_tokens"}, feed.Keys)
}

// creator-census web: the Janua client secret and the session secret share one
// Vault path and one ExternalSecret but are separate targets, so the session
// key can be minted with --generate without prompting for the client secret.
func TestCreatorCensusWebTargets(t *testing.T) {
	cases := []struct {
		id  string
		key string
	}{
		{"creator-census/web-oidc", "janua_client_secret"},
		{"creator-census/web-session", "session_secret"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/creator-census", tgt.VaultPath)
			assert.Equal(t, "creator-census", tgt.Namespace)
			assert.Equal(t, "creator-census-web", tgt.ExternalSecret)
			assert.Equal(t, []string{tc.key}, tgt.Keys,
				"one key per target: a second key would be prompted for during --generate")
			assert.NotEmpty(t, tgt.Label)
			assert.Equal(t, DefaultGenerateBytes, tgt.GenerateBytes())
		})
	}
}

// creator-census YouTube key: its own target (typed, never generated) on the census path,
// projected by the ExternalSecret the collection CronJobs mount. The key is lowercase because
// Vault stores lowercase and the census ExternalSecret maps `property: youtube_api_key`.
func TestCreatorCensusYouTubeKeyTarget(t *testing.T) {
	tgt, err := GetTarget("creator-census/youtube-key")
	require.NoError(t, err)
	assert.Equal(t, "secret/creator-census", tgt.VaultPath)
	assert.Equal(t, "creator-census", tgt.Namespace)
	assert.Equal(t, "creator-census-config", tgt.ExternalSecret)
	assert.Equal(t, []string{"youtube_api_key"}, tgt.Keys)
	assert.NotEmpty(t, tgt.Label)
}

// family-history: three targets on one Vault path, each written by exactly one
// route — the provisioner (web-oidc, client id AND secret), --generate
// (web-session) and the masked prompt (api-access). The keys are lowercase and
// must match the family-history ExternalSecrets byte for byte: ESO syncs all of
// an ExternalSecret's keys or none.
func TestFamilyHistoryTargets(t *testing.T) {
	cases := []struct {
		id             string
		externalSecret string
		keys           []string
	}{
		{"family-history/api-access", "family-history-api", []string{"fh_early_access_allowlist"}},
		{"family-history/web-oidc", "family-history-web", []string{"auth_janua_client_id", "auth_janua_client_secret"}},
		{"family-history/web-session", "family-history-web", []string{"fh_session_secret"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/family-history", tgt.VaultPath)
			assert.Equal(t, "family-history", tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret)
			assert.Equal(t, tc.keys, tgt.Keys)
			for _, k := range tgt.Keys {
				assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			}
			assert.NotEmpty(t, tgt.Label)
			// FH_SESSION_SECRET must carry at least 32 bytes.
			assert.GreaterOrEqual(t, tgt.GenerateBytes(), 32)
		})
	}
}

// Digital-twins machine edges (2026-10-03): nine client_credentials pairs, each
// written only by `enclii secrets provision oidc`. Every consumer reads them
// from a DEDICATED `<app>-service-clients` ExternalSecret, never from a
// hand-maintained Secret: an Owner ExternalSecret over an existing Secret
// deletes the keys it does not produce. Keys are lowercase, as Vault stores
// them, and come in id/secret pairs.
func TestDigitalTwinsMachineEdgeTargets(t *testing.T) {
	cases := []struct {
		id, vaultPath, namespace, externalSecret string
		keys                                     []string
	}{
		{"pravara-mes/yantra4d-step-reader", "secret/pravara-mes", "pravara-mes", "pravara-service-clients",
			[]string{"yantra4d_step_reader_client_id", "yantra4d_step_reader_client_secret"}},
		{"pravara-mes/asset-shells-publisher-madfam-ecosystem", "secret/pravara-mes", "pravara-mes", "pravara-service-clients",
			[]string{"asset_shells_publisher_madfam_ecosystem_client_id", "asset_shells_publisher_madfam_ecosystem_client_secret"}},
		{"pravara-mes/fabrication-prep-client", "secret/pravara-mes", "pravara-mes", "pravara-service-clients",
			[]string{"fabrication_prep_client_id", "fabrication_prep_client_secret"}},
		{"yantra4d/asset-shells-publisher", "secret/yantra4d", "yantra4d", "yantra4d-service-clients",
			[]string{"asset_shells_publisher_client_id", "asset_shells_publisher_client_secret"}},
		{"fashion-cabinet/asset-shells-publisher", "secret/fashion-cabinet", "fashion-cabinet", "fashion-cabinet-service-clients",
			[]string{"asset_shells_publisher_client_id", "asset_shells_publisher_client_secret"}},
		{"forj/pravara-intake", "secret/forj", "forj", "forj-service-clients",
			[]string{"pravara_intake_client_id", "pravara_intake_client_secret"}},
		{"digifab-quoting/pravara-intake", "secret/digifab-quoting", "digifab-quoting", "digifab-quoting-service-clients",
			[]string{"pravara_intake_client_id", "pravara_intake_client_secret"}},
		{"zavlo/cfdi-emitter", "secret/zavlo", "zavlo", "zavlo-service-clients",
			[]string{"zavlo_cfdi_emitter_client_id", "zavlo_cfdi_emitter_client_secret"}},
		{"routecraft/billing-relay", "secret/routecraft", "routecraft", "routecraft-service-clients",
			[]string{"billing_relay_client_id", "billing_relay_client_secret"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, tc.vaultPath, tgt.VaultPath)
			assert.Equal(t, tc.namespace, tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret)
			assert.True(t, strings.HasSuffix(tgt.ExternalSecret, "-service-clients"),
				"a dedicated ExternalSecret, never a consumer's existing Secret")
			assert.Equal(t, tc.keys, tgt.Keys)
			for _, k := range tgt.Keys {
				assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			}
			assert.NotEmpty(t, tgt.Label)
			assert.NotEmpty(t, tgt.Description)
		})
	}
}

// Voxa's API → Selva inference gateway edge (ecosystem-oidc platform
// voxa-selva). Same shape as the digital-twins edges: written only by the OIDC
// provisioner, delivered by a dedicated `voxa-service-clients` ExternalSecret
// (never the hand-made voxa-secrets Secret), lowercase id/secret pair.
func TestVoxaSelvaClientTarget(t *testing.T) {
	tgt, err := GetTarget("voxa/selva-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/voxa", tgt.VaultPath)
	assert.Equal(t, "voxa", tgt.Namespace)
	assert.Equal(t, "voxa-service-clients", tgt.ExternalSecret)
	assert.Equal(t, []string{"selva_client_id", "selva_client_secret"}, tgt.Keys)
	assert.NotEmpty(t, tgt.Label)
	assert.NotEmpty(t, tgt.Description)
}

// Selva's phygital tools → Yantra4D edge (ecosystem-oidc platform
// selva-yantra4d). Same shape as the other machine edges: written only by the
// OIDC provisioner into Selva's own path, delivered by the dedicated
// selva-service-clients ExternalSecret (never a hand-maintained Secret), and a
// lowercase id/secret pair that the ExternalSecret maps byte for byte.
// Selva's phygital tools → Pravara-MES read edge (ecosystem-oidc platform
// selva-pravara-mes-madfam-ecosystem): same delivery as the Yantra4D pair, at
// Selva's own path, through the same selva-service-clients ExternalSecret.
func TestSelvaPravaraMesClientTarget(t *testing.T) {
	tgt, err := GetTarget("selva/pravara-mes-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/selva", tgt.VaultPath)
	assert.Equal(t, "selva", tgt.Namespace)
	assert.Equal(t, "selva-service-clients", tgt.ExternalSecret)
	assert.Equal(t, []string{"pravara_mes_client_id", "pravara_mes_client_secret"}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; the ExternalSecret maps these properties verbatim")
	}
	assert.NotEmpty(t, tgt.Label)
	assert.NotEmpty(t, tgt.Description)
	assert.Nil(t, tgt.Generate, "the provisioner writes Janua's pair; nothing is generated here")
}

func TestSelvaYantra4dClientTarget(t *testing.T) {
	tgt, err := GetTarget("selva/yantra4d-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/selva", tgt.VaultPath)
	assert.Equal(t, "selva", tgt.Namespace)
	assert.Equal(t, "selva-service-clients", tgt.ExternalSecret)
	assert.Equal(t, []string{"yantra4d_client_id", "yantra4d_client_secret"}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; the ExternalSecret maps these properties verbatim")
	}
	assert.NotEmpty(t, tgt.Label)
	assert.NotEmpty(t, tgt.Description)
	assert.Nil(t, tgt.Generate, "the provisioner writes Janua's pair; nothing is generated here")
}

// avala-api's Redis URL (2026-12-23). Pinned end to end because each link fails
// silently: a wrong Vault path is a write nothing reads, and a wrong
// ExternalSecret name means intake never force-syncs the Secret the pod reads.
// It never routes to avala-secrets, which no ExternalSecret writes.
// Generation stays off: a random value is not a Redis URL.
func TestAvalaAPIRuntimeTarget(t *testing.T) {
	tgt, err := GetTarget("avala/api-runtime")
	require.NoError(t, err)
	assert.Equal(t, "secret/avala", tgt.VaultPath)
	assert.Equal(t, "avala", tgt.Namespace)
	assert.Equal(t, "avala-api-runtime", tgt.ExternalSecret)
	assert.Equal(t, []string{"redis_url"}, tgt.Keys)
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled)
	assert.NotEmpty(t, tgt.Label)
	assert.NotEmpty(t, tgt.Description)
}

// Voxa web session and API runtime (2026-10-04), production and staging.
// voxa-secrets is the onboarding Secret, not an ESO target, so each value gets
// a DEDICATED planned ExternalSecret and exactly one write route: web-session
// only through --generate auth_secret (Auth.js AUTH_SECRET, ruling R42: never
// the Janua client secret), api-runtime only at the masked prompt (a REDIS_URL
// composed on the host with Voxa's own DB index). Staging lands at its own
// Vault path and namespace, never production's.
func TestVoxaWebSessionAndAPIRuntimeTargets(t *testing.T) {
	cases := []struct {
		id             string
		vaultPath      string
		namespace      string
		externalSecret string
		keys           []string
	}{
		{"voxa/web-session", "secret/voxa", "voxa", "voxa-web-session", []string{"auth_secret"}},
		{"voxa-staging/web-session", "secret/voxa-staging", "voxa-staging", "voxa-web-session", []string{"auth_secret"}},
		{"voxa/api-runtime", "secret/voxa", "voxa", "voxa-api-runtime", []string{"redis_url"}},
		{"voxa-staging/api-runtime", "secret/voxa-staging", "voxa-staging", "voxa-api-runtime", []string{"redis_url"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, tc.vaultPath, tgt.VaultPath)
			assert.Equal(t, tc.namespace, tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret)
			assert.Equal(t, tc.keys, tgt.Keys)
			for _, k := range tgt.Keys {
				assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			}
			assert.NotEqual(t, "voxa-secrets", tgt.ExternalSecret, "voxa-secrets is the onboarding Secret; intake cannot reach it")
			assert.NotEmpty(t, tgt.Label)
			assert.NotEmpty(t, tgt.Description)
			// AUTH_SECRET must carry at least 32 bytes when minted with --generate.
			assert.GreaterOrEqual(t, tgt.GenerateBytes(), 32)
		})
	}
}

// cv (2026-10-22): the cv web (cv-app.madfam.io) signs in through Janua with
// Auth.js. Both targets land at secret/cv in namespace cv through ONE planned
// ExternalSecret, cv-web-auth, never the onboarding Secret cv-secrets (intake
// cannot reach it). One write route per property: web-oidc only through
// `enclii secrets provision oidc --platform cv-app`, web-session only through
// --generate auth_secret (Auth.js AUTH_SECRET, ruling R42: never the Janua
// client secret). Pinned so a rename is a test failure, not a write to a
// property cv-web-auth does not map.
func TestCvWebAuthTargets(t *testing.T) {
	cases := []struct {
		id   string
		keys []string
	}{
		{"cv/web-oidc", []string{"auth_janua_client_id", "auth_janua_client_secret"}},
		{"cv/web-session", []string{"auth_secret"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/cv", tgt.VaultPath)
			assert.Equal(t, "cv", tgt.Namespace)
			assert.Equal(t, "cv-web-auth", tgt.ExternalSecret)
			assert.NotEqual(t, "cv-secrets", tgt.ExternalSecret, "cv-secrets is the onboarding Secret; intake cannot reach it")
			assert.Equal(t, tc.keys, tgt.Keys)
			for _, k := range tgt.Keys {
				assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			}
			assert.NotEmpty(t, tgt.Label)
			assert.NotEmpty(t, tgt.Description)
			// AUTH_SECRET must carry at least 32 bytes when minted with --generate.
			assert.GreaterOrEqual(t, tgt.GenerateBytes(), 32)
		})
	}
}

// cv → Symbiosis-HCM market benchmarks (2026-10-22): the client_credentials
// pair of ecosystem-oidc platform cv-hcm-benchmarks lands at secret/cv through
// its OWN ExternalSecret, cv-hcm-client, never cv-web-auth (all-or-nothing, it
// must not wait on this pair) nor the onboarding Secret cv-secrets. Written only
// by the OIDC provisioner, so the target generates nothing.
func TestCvHCMClientTarget(t *testing.T) {
	tgt, err := GetTarget("cv/hcm-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/cv", tgt.VaultPath)
	assert.Equal(t, "cv", tgt.Namespace)
	assert.Equal(t, "cv-hcm-client", tgt.ExternalSecret)
	assert.NotEqual(t, "cv-web-auth", tgt.ExternalSecret)
	assert.NotEqual(t, "cv-secrets", tgt.ExternalSecret)
	assert.Equal(t, []string{"hcm_client_id", "hcm_client_secret"}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase")
	}
	assert.NotEmpty(t, tgt.Label)
	assert.NotEmpty(t, tgt.Description)
}

// tulana (2026-10-05): four keys tulana generates for itself at secret/tulana,
// each projected by the ExternalSecret tulana-secrets. One key per target, so
// `--generate <key>` mints it without prompting for any other key. Pinned so a
// rename is a test failure and not a silent write to a property tulana-secrets
// does not map: the ExternalSecret maps these exact lowercase properties, and
// ESO syncs all of an ExternalSecret's keys or none.
func TestTulanaTargets(t *testing.T) {
	cases := []struct {
		id  string
		key string
	}{
		{"tulana/commercial-ga-evidence-token", "tulana_commercial_ga_evidence_token"},
		{"tulana/django-secret-key", "django_secret_key"},
		{"tulana/product-offer-ga-evidence-token", "tulana_product_offer_ga_evidence_token"},
		{"tulana/selva-webhook-secret", "tulana_selva_webhook_secret"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/tulana", tgt.VaultPath)
			assert.Equal(t, "tulana", tgt.Namespace)
			assert.Equal(t, "tulana-secrets", tgt.ExternalSecret)
			assert.Equal(t, []string{tc.key}, tgt.Keys,
				"one key per target: a second key would be prompted for during --generate")
			assert.Equal(t, strings.ToLower(tc.key), tc.key,
				"Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			assert.NotEmpty(t, tgt.Label)
			assert.NotEmpty(t, tgt.Description)
			assert.GreaterOrEqual(t, tgt.GenerateBytes(), DefaultGenerateBytes)
		})
	}
}

// Django's deploy check (security.W009) flags a SECRET_KEY shorter than 50
// characters. Intake mints unpadded base64url, so the default 32 bytes would
// give 43 characters; the target asks for 48 bytes, which encode to 64.
func TestTulanaDjangoSecretKeyLength(t *testing.T) {
	tgt, err := GetTarget("tulana/django-secret-key")
	require.NoError(t, err)
	require.NotNil(t, tgt.Generate)
	assert.Equal(t, 48, tgt.GenerateBytes())
	assert.GreaterOrEqual(t, base64.RawURLEncoding.EncodedLen(tgt.GenerateBytes()), 50)
}

// converge-dash (2026-10-05): the two values converge-dash generates and checks
// itself, at secret/converge-dash, projected by converge-dash-secrets. One key
// per target, lowercase, as converge-dash-secrets maps them. The web requires a
// session secret of at least 32 characters and the API a read token of at
// least 24; the default 32 bytes encode to 43 characters.
func TestConvergeDashTargets(t *testing.T) {
	cases := []struct {
		id  string
		key string
	}{
		{"converge-dash/internal-read", "dash_internal_read_token"},
		{"converge-dash/session", "dash_session_secret"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/converge-dash", tgt.VaultPath)
			assert.Equal(t, "converge-dash", tgt.Namespace)
			assert.Equal(t, "converge-dash-secrets", tgt.ExternalSecret)
			assert.Equal(t, []string{tc.key}, tgt.Keys,
				"one key per target: a second key would be prompted for during --generate")
			assert.Equal(t, strings.ToLower(tc.key), tc.key,
				"Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			assert.NotEmpty(t, tgt.Label)
			assert.NotEmpty(t, tgt.Description)
			assert.GreaterOrEqual(t, base64.RawURLEncoding.EncodedLen(tgt.GenerateBytes()), 32)
		})
	}
}

// phynd-crm convergence API bearer (2026-11-04, phynd-crm#123): one value held
// on both sides, phynd-crm verifying and converge-dash presenting it. Pinned end
// to end because each link fails silently: a wrong Vault path is a write nothing
// reads, a wrong property is an ExternalSecret that syncs zero keys, and a wrong
// ExternalSecret name means intake never force-syncs the Secret the pod reads.
// Both stay supplied-only: a server-minted value would differ on each side.
func TestPhyndCRMConvergenceTokenTargets(t *testing.T) {
	cases := []struct {
		id, vaultPath, namespace, externalSecret, key string
	}{
		{"phynd-crm/convergence", "secret/phynd-crm", "phynd-crm", "phynd-crm-convergence-secrets", "convergence_api_token"},
		{"converge-dash/phynd-crm-token", "secret/converge-dash", "converge-dash", "converge-dash-secrets", "phynd_crm_api_token"},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, tc.vaultPath, tgt.VaultPath)
			assert.Equal(t, tc.namespace, tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret)
			assert.Equal(t, []string{tc.key}, tgt.Keys)
			assert.Equal(t, strings.ToLower(tc.key), tc.key,
				"Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			require.NotNil(t, tgt.Generate)
			assert.True(t, tgt.Generate.Disabled,
				"the value must be identical on both sides; a generated value would differ per target")
			assert.NotEmpty(t, tgt.Label)
			assert.NotEmpty(t, tgt.Description)
		})
	}
}

// Alertmanager's SMTP password (2026-10-05, owner decision: route it through
// intake). Pinned end to end because every link fails silently: a wrong Vault
// path is a write nothing reads, a wrong property name is an ExternalSecret
// that syncs zero keys, and a wrong ExternalSecret name means intake never
// force-syncs the Secret Alertmanager mounts. The values here must match
// infra/k8s/production/monitoring/alertmanager-smtp.externalsecret.yaml, which
// tests/scripts/test_alertmanager_secret_mounts.py checks from the manifest
// side. The key is the property monitoring-secrets already reads, so the
// estate keeps one copy of this credential.
func TestMonitoringAlertmanagerSMTPTarget(t *testing.T) {
	tgt, err := GetTarget("monitoring/alertmanager-smtp")
	require.NoError(t, err)
	assert.Equal(t, "secret/monitoring", tgt.VaultPath)
	assert.Equal(t, "monitoring", tgt.Namespace)
	assert.Equal(t, "alertmanager-smtp", tgt.ExternalSecret,
		"the dedicated ExternalSecret Alertmanager mounts, never the git-only monitoring-secrets")
	assert.NotEqual(t, "alertmanager-smtp-secret", tgt.ExternalSecret,
		"alertmanager-smtp-secret is the retired hand-made Secret; ESO must not adopt it")
	assert.Equal(t, []string{"alertmanager_smtp_password"}, tgt.Keys,
		"one key: the prompt must ask for the app password and nothing else")
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
	}
	assert.NotEmpty(t, tgt.Label)
	assert.NotEmpty(t, tgt.Description)
	// Value-intake, not generatable: a Gmail app password is minted by Google.
	// No generate policy is declared; the description and the runbook say
	// never to pass --generate (the API does not refuse it, see SECRET_INTAKE.md).
	assert.Nil(t, tgt.Generate)
	assert.Contains(t, tgt.Description, "never generated")
}

// Addon database backups (2026-10-26). Every link fails silently, so it is
// pinned end to end: a wrong Vault path is a write nothing reads, a wrong
// property is an ExternalSecret that syncs zero keys, and a wrong
// ExternalSecret reads a property nobody writes. The ExternalSecret
// (enclii-db-backup-credentials) is not force-synced; it refreshes every 15m.
// tests/scripts/test_addon_backup_wiring.py checks the manifest side.
func TestEncliiAddonDBBackupsTarget(t *testing.T) {
	tgt, err := GetTarget("enclii/addon-db-backups")
	require.NoError(t, err)
	assert.Equal(t, "secret/enclii", tgt.VaultPath, "an existing writer-policy path; the merge keeps the other enclii properties")
	assert.Equal(t, "enclii", tgt.Namespace)
	assert.Empty(t, tgt.ExternalSecret, "no force-sync target: the ExternalSecret picks the write up on its refresh")
	assert.Equal(t, []string{"addon_backup_access_key_id", "addon_backup_secret_access_key"}, tgt.Keys)
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "an R2 token is minted by Cloudflare, never generated")
	assert.Contains(t, tgt.Description, "never generated")
	assert.Contains(t, tgt.Description, "bucket only")
	assert.Contains(t, tgt.Description, "enclii ops addons backup-credential", "the provisioned path, not a human, supplies it")
}

// Read-only Cloudflare analytics token (RFC 0049 D5, built 2026-12-05). The
// mint operation and the R2 reader share this path and these two key names,
// in this order: the id first (the non-secret revocation handle), the value
// second. Nothing projects it, so there is no ExternalSecret to force-sync.
func TestEncliiCloudflareAnalyticsReadTarget(t *testing.T) {
	tgt, err := GetTarget("enclii/cloudflare-analytics-read")
	require.NoError(t, err)
	assert.Equal(t, "secret/enclii", tgt.VaultPath, "an existing writer-policy path; the merge keeps the other enclii properties")
	assert.Equal(t, "enclii", tgt.Namespace)
	assert.Empty(t, tgt.ExternalSecret, "Switchyard reads it from Vault at request time; nothing is projected")
	assert.Equal(t, []string{"cloudflare_analytics_read_token_id", "cloudflare_analytics_read_token"}, tgt.Keys)
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "a Cloudflare token is minted by Cloudflare, never generated")
	assert.Contains(t, tgt.Description, "only Account Analytics Read")
	assert.Contains(t, tgt.Description, "enclii ops secrets provision-cloudflare-analytics", "the provisioned path, not a human, supplies it")
}

// Waybill service key (2026-11-03). Waybill verifies it and every caller reads
// the same property: the enclii ExternalSecret (force-synced by the submit,
// merged into enclii-secrets) and monitoring/weighbridge-waybill-key. A rename
// of the key or the ExternalSecret here is a silent 401 for every caller.
func TestEncliiWaybillInternalAPIKeyTarget(t *testing.T) {
	tgt, err := GetTarget("enclii/waybill-internal-api-key")
	require.NoError(t, err)
	assert.Equal(t, "secret/enclii", tgt.VaultPath, "an existing writer-policy path; the merge keeps the other enclii properties")
	assert.Equal(t, "enclii", tgt.Namespace)
	assert.Equal(t, "waybill-internal-api-key", tgt.ExternalSecret)
	assert.Equal(t, []string{"waybill_internal_api_key"}, tgt.Keys, "lowercase: the intake API lowercases keys before the Vault merge")
	assert.Nil(t, tgt.Generate, "no human needs the value: --generate must stay available")
	assert.Equal(t, DefaultGenerateBytes, tgt.GenerateBytes())
	assert.Contains(t, tgt.Description, "--generate waybill_internal_api_key")
}

// S-Gate 1 synthetic buyer (2026-10-14). The journeys CronJob reads exactly
// these two properties through journeys-dhanam-staging-synthetic
// (infra/k8s/production/synthetics/journeys-identity.externalsecret.yaml); ESO syncs all of an
// ExternalSecret's keys or none, so a rename here is a silent outage there.
func TestSyntheticsDhanamStagingCheckoutTarget(t *testing.T) {
	tgt, err := GetTarget("synthetics/dhanam-staging-checkout")
	require.NoError(t, err)
	assert.Equal(t, "secret/synthetics", tgt.VaultPath)
	assert.Equal(t, "synthetics", tgt.Namespace)
	assert.Equal(t, "journeys-dhanam-staging-synthetic", tgt.ExternalSecret)
	assert.Equal(t, []string{
		"dhanam_staging_synth_email",
		"dhanam_staging_synth_password",
	}, tgt.Keys, "email and password only: the runner holds no Stripe key (only Dhanam does)")
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
	}
	assert.NotEmpty(t, tgt.Label)
	// Value-intake: the password is the account's and the key is minted by Stripe.
	assert.Nil(t, tgt.Generate)
	assert.Contains(t, tgt.Description, "never generated")
	for _, k := range tgt.Keys {
		assert.NotContains(t, strings.ToLower(k), "stripe", "only Dhanam holds Stripe keys (2026-04-25 rule)")
	}
}

// Cotiza web NextAuth secret (2026-10-11). digifab-quoting-secrets is projected
// by enclii's kubernetes-store ExternalSecret, so the intake cannot reach it:
// the value gets a dedicated ExternalSecret and exactly one write route,
// --generate nextauth_secret. Pinned so a rename is a test failure, not a write
// to a property digifab-quoting-web-session does not map (ESO syncs all of an
// ExternalSecret's keys or none).
func TestDigifabQuotingWebSessionTarget(t *testing.T) {
	tgt, err := GetTarget("digifab-quoting/web-session")
	require.NoError(t, err)
	assert.Equal(t, "secret/digifab-quoting", tgt.VaultPath)
	assert.Equal(t, "digifab-quoting", tgt.Namespace)
	assert.Equal(t, "digifab-quoting-web-session", tgt.ExternalSecret)
	assert.NotEqual(t, "digifab-quoting-secrets", tgt.ExternalSecret,
		"digifab-quoting-secrets is projected from ecosystem-service-auth; intake cannot reach it")
	assert.Equal(t, []string{"nextauth_secret"}, tgt.Keys,
		"one key, so --generate mints it without prompting for anything else")
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
	}
	assert.NotEmpty(t, tgt.Label)
	assert.NotEmpty(t, tgt.Description)
	// NEXTAUTH_SECRET must carry at least 32 bytes when minted with --generate.
	assert.GreaterOrEqual(t, tgt.GenerateBytes(), 32)
}

// Cotiza web Janua login client (2026-10-13). Written only by
// `enclii secrets provision oidc --platform cotiza-web`, into a DEDICATED
// ExternalSecret: never digifab-quoting-secrets (projected from
// ecosystem-service-auth, out of the intake's reach) and never
// digifab-quoting-web-session (an unprovisioned client would hold the NextAuth
// secret's sync, since ESO syncs all of an ExternalSecret's keys or none).
// Lowercase, byte for byte what digifab-quoting-web-oidc maps.
func TestDigifabQuotingWebOIDCTarget(t *testing.T) {
	tgt, err := GetTarget("digifab-quoting/web-oidc")
	require.NoError(t, err)
	assert.Equal(t, "secret/digifab-quoting", tgt.VaultPath)
	assert.Equal(t, "digifab-quoting", tgt.Namespace)
	assert.Equal(t, "digifab-quoting-web-oidc", tgt.ExternalSecret)
	assert.NotEqual(t, "digifab-quoting-secrets", tgt.ExternalSecret,
		"digifab-quoting-secrets is projected from ecosystem-service-auth; intake cannot reach it")
	assert.NotEqual(t, "digifab-quoting-web-session", tgt.ExternalSecret,
		"the Janua pair must not gate the NextAuth secret's ExternalSecret")
	assert.Equal(t, []string{"janua_client_id", "janua_client_secret"}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
	}
	assert.NotEmpty(t, tgt.Label)
	assert.Contains(t, tgt.Description, "--platform cotiza-web")
}

// Forj web Janua login client (2026-11-16). Written only by
// `enclii secrets provision oidc --platform forj-web`, into a DEDICATED
// ExternalSecret: never forj-secrets (the onboarding Secret; intake cannot
// reach it) and never forj-service-clients (the Pravara intake pair; ESO syncs
// all of an ExternalSecret's keys or none, so an unprovisioned login client
// would hold it). Lowercase, byte for byte what forj-web-oidc maps.
func TestForjWebOIDCTarget(t *testing.T) {
	tgt, err := GetTarget("forj/web-oidc")
	require.NoError(t, err)
	assert.Equal(t, "secret/forj", tgt.VaultPath)
	assert.Equal(t, "forj", tgt.Namespace)
	assert.Equal(t, "forj-web-oidc", tgt.ExternalSecret)
	assert.NotEqual(t, "forj-secrets", tgt.ExternalSecret,
		"forj-secrets is the onboarding Secret; intake cannot reach it")
	assert.NotEqual(t, "forj-service-clients", tgt.ExternalSecret,
		"the login pair must not gate the Pravara intake pair's ExternalSecret")
	assert.Equal(t, []string{"janua_client_id", "janua_client_secret"}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
	}
	assert.NotEmpty(t, tgt.Label)
	assert.Contains(t, tgt.Description, "--platform forj-web")
}

// Dhanam <-> Karafiel webhook signing keys (owner ruling 2026-10-14): one
// dedicated HMAC key per direction, minted where it is verified and read by the
// signer through its own read-only ExternalSecret. Pinned end to end because
// every link fails silently: a wrong Vault path or property is a key the four
// ExternalSecrets (two in each repo) never sync, and a wrong ExternalSecret
// name means intake never force-syncs the verifier. The two keys must never
// share a property, or one direction could forge the other.
func TestDhanamKarafielWebhookSigningTargets(t *testing.T) {
	cases := []struct {
		id, vaultPath, namespace, externalSecret, key, signerCopy string
	}{
		{
			id:             "karafiel/dhanam-webhook-secret",
			vaultPath:      "secret/karafiel",
			namespace:      "karafiel",
			externalSecret: "karafiel-dhanam-signing",
			key:            "dhanam_karafiel_signing_secret",
			signerCopy:     "dhanam-secrets-karafiel-signing",
		},
		{
			id:             "dhanam/karafiel-callback-secret",
			vaultPath:      "secret/dhanam",
			namespace:      "dhanam",
			externalSecret: "dhanam-secrets-karafiel-callback",
			key:            "karafiel_dhanam_signing_secret",
			signerCopy:     "karafiel-dhanam-callback-signing",
		},
	}
	seen := map[string]string{}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, tc.vaultPath, tgt.VaultPath, "minted where it is verified")
			assert.Equal(t, tc.namespace, tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret,
				"intake force-syncs the verifier's dedicated ExternalSecret")
			assert.NotEqual(t, tc.namespace+"-secrets", tgt.ExternalSecret,
				"never the service's main ExternalSecret: one missing property would freeze it")
			assert.Equal(t, []string{tc.key}, tgt.Keys,
				"one key per target: a second key would be prompted for during --generate")
			assert.Equal(t, strings.ToLower(tc.key), tc.key,
				"Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			assert.Contains(t, tgt.Description, "--generate "+tc.key,
				"server-minted, never typed")
			assert.Contains(t, tgt.Description, tc.signerCopy,
				"the description names the signer's read-only copy")
			assert.NotEmpty(t, tgt.Label)
			assert.GreaterOrEqual(t, tgt.GenerateBytes(), DefaultGenerateBytes)
			seen[tc.key] = tgt.VaultPath + "#" + tc.key
		})
	}
	assert.Len(t, seen, 2, "each direction has its own property")
}

// RFC 0083 L1b (2026-12-12): the Dhanam brand fetcher's bearer, its hash and
// the cluster's own public ranges. Pinned end to end because each link fails
// silently: a wrong property is a key the ExternalSecret never syncs (the
// fetcher's then stops on config_error, the API's fetcher routes stay 404),
// and a wrong ExternalSecret name means intake never force-syncs it. All three
// are supplied-only: the hash must be computed from the very token filed, which
// a server-minted value would not allow without reading it back.
func TestDhanamBrandFetcherTargets(t *testing.T) {
	cases := []struct {
		id, externalSecret, key string
	}{
		{"dhanam/brand-fetcher-token", "dhanam-brand-fetcher-secrets", "brand_fetcher_token"},
		{"dhanam/brand-fetcher-token-sha256", "dhanam-secrets-brand-fetcher", "brand_fetcher_token_sha256"},
		{"dhanam/brand-fetcher-extra-refused-cidrs", "dhanam-brand-fetcher-secrets", "brand_fetcher_extra_refused_cidrs"},
	}
	seen := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, "secret/dhanam", tgt.VaultPath)
			assert.Equal(t, "dhanam", tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret,
				"intake force-syncs the ExternalSecret that projects this property")
			assert.NotEqual(t, "dhanam-secrets", tgt.ExternalSecret,
				"never the main ExternalSecret: one missing property would freeze it")
			assert.Equal(t, []string{tc.key}, tgt.Keys, "one key per target")
			assert.Equal(t, strings.ToLower(tc.key), tc.key,
				"Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			require.NotNil(t, tgt.Generate)
			assert.True(t, tgt.Generate.Disabled, "supplied-only")
			assert.Contains(t, tgt.Description, "Supplied-only")
			assert.NotEmpty(t, tgt.Label)
		})
		assert.False(t, seen[tc.key], "each target has its own property")
		seen[tc.key] = true
	}
	// The API keeps only the hash: the token and its hash never share an
	// ExternalSecret, so the API's Secret cannot carry the fetcher's bearer.
	token, err := GetTarget("dhanam/brand-fetcher-token")
	require.NoError(t, err)
	hash, err := GetTarget("dhanam/brand-fetcher-token-sha256")
	require.NoError(t, err)
	assert.NotEqual(t, token.ExternalSecret, hash.ExternalSecret)
}

// Keep the historical inventory exact while the new isolated targets have their
// own explicit routing assertions. No old target may be silently removed.
func legacyTargetIDs(ids []string) []string {
	var legacy []string
	for _, id := range ids {
		if !strings.HasPrefix(id, "crea-sim/") && !strings.HasPrefix(id, "janua-staging/") {
			legacy = append(legacy, id)
		}
	}
	return legacy
}

// SSO wave 1 (2026-10-27): the web Janua clients that joined the ecosystem
// OIDC registry. Pinned end to end because each link fails silently: a wrong
// Vault path is a write nothing reads, a wrong property is an ExternalSecret
// that syncs zero keys, and a wrong ExternalSecret name means intake never
// force-syncs the Secret the pod reads. Generation stays off: a random value
// in these keys would not be a Janua credential.
func TestSSOWave1WebOIDCTargets(t *testing.T) {
	cases := []struct {
		id, vaultPath, namespace, externalSecret, platform string
		keys                                               []string
	}{
		{"converge-dash/web-oidc", "secret/converge-dash", "converge-dash", "converge-dash-secrets", "converge-dash-web",
			[]string{"dash_web_janua_client_id", "dash_web_janua_client_secret"}},
		{"crea-map/web-oidc", "secret/crea-map", "crea-map", "crea-map-secrets", "crea-map",
			[]string{"janua_client_secret"}},
		{"karafiel/admin-oidc-janua", "secret/karafiel", "karafiel", "karafiel-admin-auth", "karafiel-admin",
			[]string{"oidc_client_id", "janua_secret_key"}},
		{"avala/oidc-janua", "secret/avala", "avala", "avala-janua-oidc", "avala",
			[]string{"janua_client_id", "janua_client_secret"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tgt, err := GetTarget(tc.id)
			require.NoError(t, err)
			assert.Equal(t, tc.vaultPath, tgt.VaultPath)
			assert.Equal(t, tc.namespace, tgt.Namespace)
			assert.Equal(t, tc.externalSecret, tgt.ExternalSecret)
			assert.Equal(t, tc.keys, tgt.Keys)
			for _, k := range tgt.Keys {
				assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an upper-case key would never match the ExternalSecret property")
			}
			require.NotNil(t, tgt.Generate)
			assert.True(t, tgt.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
			assert.NotEmpty(t, tgt.Label)
			assert.Contains(t, tgt.Description, "--platform "+tc.platform)
		})
	}
	// The tenant and operator Karafiel clients never share a Vault property.
	web, err := GetTarget("karafiel/web-oidc-janua")
	require.NoError(t, err)
	admin, err := GetTarget("karafiel/admin-oidc-janua")
	require.NoError(t, err)
	for _, k := range admin.Keys {
		assert.NotContains(t, web.Keys, k)
	}
}

// symbiosis-hcm → Karafiel machine edge (2026-11-02). Pinned end to end
// because each link fails silently: a wrong Vault path is a write nothing
// reads, a wrong property is an ExternalSecret that syncs zero keys, and a
// wrong ExternalSecret name means intake force-syncs a Secret no pod reads.
// It must NEVER route to hcm-secrets: that Secret carries DATABASE_URL and is
// mounted optional: false, so a machine-client pair must not share its fate.
func TestSymbiosisHCMKarafielClientTarget(t *testing.T) {
	tgt, err := GetTarget("symbiosis-hcm/karafiel-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/symbiosis-hcm", tgt.VaultPath)
	assert.Equal(t, "symbiosis-hcm", tgt.Namespace)
	assert.Equal(t, "hcm-service-clients", tgt.ExternalSecret,
		"must be HCM's dedicated service-clients ExternalSecret, never hcm-secrets")
	assert.Equal(t, []string{"karafiel_service_client_id", "karafiel_service_client_secret"}, tgt.Keys)
	for _, k := range tgt.Keys {
		assert.Equal(t, strings.ToLower(k), k,
			"key %q must be lowercase to match HCM's ExternalSecret property", k)
	}
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
	assert.NotEmpty(t, tgt.Label)
	assert.Contains(t, tgt.Description, "--platform symbiosis-hcm-karafiel")

	// Shares secret/symbiosis-hcm with the absence feed (a merge): no key overlap.
	feed, err := GetTarget("symbiosis-hcm/map-absence-feed")
	require.NoError(t, err)
	for _, k := range tgt.Keys {
		assert.NotContains(t, feed.Keys, k)
	}
}

// symbiosis-hcm → Dhanam scheduled-payments writer (2026-11-02). Its own
// ExternalSecret, hcm-dhanam-writer, so an unprovisioned Dhanam pair never
// holds the Karafiel pair's Secret (ESO is all-or-nothing per object).
func TestSymbiosisHCMDhanamWriterClientTarget(t *testing.T) {
	tgt, err := GetTarget("symbiosis-hcm/dhanam-writer-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/symbiosis-hcm", tgt.VaultPath)
	assert.Equal(t, "symbiosis-hcm", tgt.Namespace)
	assert.Equal(t, "hcm-dhanam-writer", tgt.ExternalSecret)
	assert.Equal(t, []string{"dhanam_writer_client_id", "dhanam_writer_client_secret"}, tgt.Keys)
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
	assert.Contains(t, tgt.Description, "--platform symbiosis-hcm-dhanam-writer")

	karafiel, err := GetTarget("symbiosis-hcm/karafiel-client")
	require.NoError(t, err)
	assert.NotEqual(t, karafiel.ExternalSecret, tgt.ExternalSecret,
		"each edge has its own ExternalSecret")
	for _, k := range tgt.Keys {
		assert.NotContains(t, karafiel.Keys, k)
	}
}

// Karafiel → Dhanam cost events (2026-11-05, RFC 0050 Phase 1). Its own
// ExternalSecret, so the unprovisioned pair never holds another Karafiel Secret.
func TestKarafielDhanamCostEventsClientTarget(t *testing.T) {
	tgt, err := GetTarget("karafiel/dhanam-cost-events-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/karafiel", tgt.VaultPath)
	assert.Equal(t, "karafiel", tgt.Namespace)
	assert.Equal(t, "karafiel-dhanam-cost-events", tgt.ExternalSecret)
	assert.Equal(t, []string{"dhanam_cost_events_client_id", "dhanam_cost_events_client_secret"}, tgt.Keys)
	require.NotNil(t, tgt.Generate)
	assert.True(t, tgt.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
	assert.Contains(t, tgt.Description, "--platform karafiel-dhanam-cost-events")

	// Every target on secret/karafiel, sorted: a new one must be added here, and
	// no two share an ExternalSecret or a key.
	reg, err := LoadRegistry()
	require.NoError(t, err)
	var onKarafiel []string
	seenKeys := map[string]string{}
	for name, other := range reg {
		if other.VaultPath != "secret/karafiel" {
			continue
		}
		onKarafiel = append(onKarafiel, name)
		for _, k := range other.Keys {
			prev, dup := seenKeys[k]
			assert.False(t, dup, "key %s on both %s and %s", k, prev, name)
			seenKeys[k] = name
		}
	}
	sort.Strings(onKarafiel)
	assert.Equal(t, []string{
		"karafiel/admin-oidc-janua",
		"karafiel/admin-session",
		"karafiel/dhanam-bank-ledger-client",
		"karafiel/dhanam-brands-client",
		"karafiel/dhanam-cost-events-client",
		"karafiel/dhanam-scheduled-payments-client",
		"karafiel/dhanam-webhook-secret",
		"karafiel/hcm-signing-bindings",
		"karafiel/nauta-panal-client",
		"karafiel/nauta-panal-pilot",
		"karafiel/pac-test-key",
		"karafiel/web-oidc-janua",
	}, onKarafiel)
	for _, name := range onKarafiel {
		if name == "karafiel/dhanam-cost-events-client" {
			continue
		}
		other, err := GetTarget(name)
		require.NoError(t, err)
		assert.NotEqual(t, other.ExternalSecret, tgt.ExternalSecret, "%s shares the ExternalSecret", name)
	}
}

// COGS MCP consumers (2026-11-06, RFC 0051 ruling M3): one Janua machine client
// per platform for Selva's agent fleet and one for the ops agents. Pinned end
// to end because each link fails silently: a wrong Vault path is a write
// nothing reads, a wrong key is an ExternalSecret that syncs nothing, and a
// shared ExternalSecret would hold every platform's Secret until the last pair
// is provisioned.
func TestCogsMCPConsumerClientTargets(t *testing.T) {
	platforms := []string{"converge-dash", "dhanam", "enclii", "karafiel", "nauta", "pravara"}
	for _, platform := range platforms {
		key := strings.ReplaceAll(platform, "-", "_")
		keys := []string{key + "_cogs_client_id", key + "_cogs_client_secret"}

		selva, err := GetTarget("selva/" + platform + "-cogs-client")
		require.NoError(t, err, platform)
		assert.Equal(t, "secret/selva", selva.VaultPath, platform)
		assert.Equal(t, "selva", selva.Namespace, platform)
		assert.Equal(t, "selva-"+platform+"-cogs-client", selva.ExternalSecret, platform)
		assert.Equal(t, keys, selva.Keys, platform)
		assert.Contains(t, selva.Description, "--platform selva-"+platform+"-cogs`", platform)

		ops, err := GetTarget("ops-agents/" + platform + "-cogs-client")
		require.NoError(t, err, platform)
		assert.Equal(t, "secret/ops-agents", ops.VaultPath, platform)
		assert.Empty(t, ops.Namespace, "%s: no ops-agent runtime reads Vault yet; the owner decides the consumer", platform)
		assert.Empty(t, ops.ExternalSecret, "%s: no ops-agent ExternalSecret exists to refresh", platform)
		assert.Equal(t, keys, ops.Keys, platform)
		assert.Contains(t, ops.Description, "--platform ops-agents-"+platform+"-cogs`", platform)

		for _, tgt := range []Target{selva, ops} {
			assert.NotEmpty(t, tgt.Label, tgt.ID)
			assert.Contains(t, tgt.Description, platform+"-cogs:read", tgt.ID)
			require.NotNil(t, tgt.Generate, tgt.ID)
			assert.True(t, tgt.Generate.Disabled, "%s: a Janua credential is minted by Janua, never generated", tgt.ID)
			for _, k := range tgt.Keys {
				assert.Equal(t, strings.ToLower(k), k, "Vault stores lowercase; an ExternalSecret maps these properties verbatim")
			}
		}
	}

	// Selva's own MCP (selva-office#362): the ops agents only. Selva's fleet
	// reading its own ledger (selva/selva-cogs-client) is an open owner
	// question, so that target must not exist.
	selvaOps, err := GetTarget("ops-agents/selva-cogs-client")
	require.NoError(t, err)
	assert.Equal(t, "secret/ops-agents", selvaOps.VaultPath)
	assert.Empty(t, selvaOps.Namespace)
	assert.Empty(t, selvaOps.ExternalSecret)
	assert.Equal(t, []string{"selva_cogs_client_id", "selva_cogs_client_secret"}, selvaOps.Keys)
	assert.Contains(t, selvaOps.Description, "selva-cogs:read")
	assert.Contains(t, selvaOps.Description, "--platform ops-agents-selva-cogs`")
	assert.NotEmpty(t, selvaOps.Label)
	require.NotNil(t, selvaOps.Generate)
	assert.True(t, selvaOps.Generate.Disabled, "a Janua credential is minted by Janua, never generated")
	_, err = GetTarget("selva/selva-cogs-client")
	assert.Error(t, err, "selva-selva-cogs awaits an owner ruling")

	// Every target on secret/selva and on secret/ops-agents, sorted: a new one
	// must be added here, and on one path no two share an ExternalSecret or a key.
	reg, err := LoadRegistry()
	require.NoError(t, err)
	onPath := map[string][]string{}
	seenKeys := map[string]string{}
	externalSecrets := map[string]string{}
	for name, tgt := range reg {
		if tgt.VaultPath != "secret/selva" && tgt.VaultPath != "secret/ops-agents" {
			continue
		}
		onPath[tgt.VaultPath] = append(onPath[tgt.VaultPath], name)
		for _, k := range tgt.Keys {
			prev, dup := seenKeys[tgt.VaultPath+":"+k]
			assert.False(t, dup, "key %s on both %s and %s", k, prev, name)
			seenKeys[tgt.VaultPath+":"+k] = name
		}
		if strings.HasSuffix(name, "-cogs-client") && tgt.ExternalSecret != "" {
			prev, dup := externalSecrets[tgt.ExternalSecret]
			assert.False(t, dup, "ExternalSecret %s on both %s and %s", tgt.ExternalSecret, prev, name)
			externalSecrets[tgt.ExternalSecret] = name
		}
	}
	for path := range onPath {
		sort.Strings(onPath[path])
	}
	assert.Equal(t, []string{
		"selva/converge-dash-cogs-client",
		"selva/dhanam-cogs-client",
		"selva/dhanam-cost-events-client",
		"selva/enclii-cogs-client",
		"selva/karafiel-cogs-client",
		"selva/nauta-cogs-client",
		"selva/pravara-cogs-client",
		"selva/pravara-mes-client",
		"selva/provider-grants",
		"selva/yantra4d-client",
	}, onPath["secret/selva"])
	assert.Equal(t, []string{
		"ops-agents/ceq-brand-kits-client",
		"ops-agents/converge-dash-cogs-client",
		"ops-agents/dhanam-cogs-client",
		"ops-agents/enclii-cogs-client",
		"ops-agents/kalya-premises-client",
		"ops-agents/karafiel-cogs-client",
		"ops-agents/nauta-cogs-client",
		"ops-agents/phynd-crm-pipeline-client",
		"ops-agents/pravara-cogs-client",
		"ops-agents/selva-cogs-client",
	}, onPath["secret/ops-agents"])
	for _, name := range onPath["secret/selva"] {
		if strings.HasSuffix(name, "-cogs-client") {
			assert.NotEqual(t, "selva-service-clients", reg[name].ExternalSecret,
				"%s: a COGS pair must not join the phygital tools' ExternalSecret", name)
		}
	}
}
