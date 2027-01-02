# Secret Intake (chat-safe credential handoff)

**Last Updated:** 2026-12-27

Isolated training and API-only Janua staging targets are documented in
[Isolated training custody](ISOLATED_TRAINING_CUSTODY.md). These declarations
require separate live provisioning and readiness receipts.

> **Boundary checkpoint (2026-09-05, platform on-call):** Public-safe runbook —
> target ids, Vault paths and key NAMES are routing contracts, never values. No
> secret value appears here, and none is retrievable through the intake API by
> design. Private operational detail (the 2026-09-03 break-glass fallback that
> motivated the earlier targets, the messaging-migration decision that motivated
> the 2026-09-05 Courier targets, and the per-app secret custody notes) lives in
> `internal-devops` — the decision is
> `decisions/2026-09-05-third-party-messaging-via-angelia-courier.md` there. No
> recipient id, chat id or channel id appears here or anywhere in this repo.
> Policy: `docs/PUBLIC_REPO_BOUNDARY.md` (repo-boundary contract).
>
> **Boundary checkpoint (2026-09-24, platform on-call):** The creator-census
> section adds target ids, key NAMES, a public redirect URI and a Janua client
> NAME only. No client id, secret or session value appears here; the client id
> is read from the operator's own `provision oidc` output.
>
> **Boundary checkpoint (2026-10-01, platform on-call):** The family-history
> section adds target ids, key NAMES, a public redirect URI and a Janua client
> NAME only. No client id, secret, session value or allowlist entry appears
> here; the allowlist holds personal data and lives only in Vault.
>
> **Boundary checkpoint (2026-10-03, platform on-call):** The digital-twins
> machine-edges section adds target ids, key NAMES, Vault paths, planned
> ExternalSecret names, Janua client NAMES, audiences, scopes and one
> organization slug only. No client id or secret appears here; the provisioner
> files both straight into Vault and prints only non-secret fields.
>
> **Boundary checkpoint (2026-10-05, platform on-call):** The Alertmanager SMTP
> section adds a target id, a key NAME, a Vault path, Kubernetes object names
> and file paths only. The SMTP password is typed at the masked prompt and
> appears nowhere here.
>
> **Boundary checkpoint (2026-10-11, platform on-call):** The Cotiza web
> session section adds a target id, a key NAME, a Vault path and Kubernetes
> object names only. The value is minted inside Switchyard and appears nowhere.
>
> **Boundary checkpoint (2026-11-15, platform on-call):** The phynd-crm
> lead-intake section adds a shared group id, target ids, key NAMES, Vault
> paths and Kubernetes object names only. The value is minted inside
> Switchyard and appears nowhere.

> **Boundary checkpoint (2026-12-01, platform on-call):** The Karafiel PAC
> test-mode key section adds a target id, a key NAME and a Vault path only. The
> value is typed at the masked prompt and appears nowhere here.
>
> **Boundary checkpoint (2026-12-05, platform on-call):** The Selva provider
> credit grants section adds a target id, a key NAME, a Vault path and
> Kubernetes object names only. No grant, amount, date or provider account
> detail appears here; the declaration lives only in Vault.

> **Boundary checkpoint (2026-12-27, platform on-call)**
> The ForgeSight pilot documents field names, the routing contract and approval
> steps only. Keep all values in managed custody and any private approval
> records in internal-devops under the [repository boundary](../PUBLIC_REPO_BOUNDARY.md).

Operators supply production credentials through Enclii without pasting values into
agent chat or git. Switchyard merges keys into Vault once; agents poll `intake_id`
status only.

**Post-rebuild (2026-06-16):** Vault writer live. Dhanam Phase 0 **MITIGATED** —
see [recovery session](https://github.com/madfam-org/internal-devops/blob/main/runbooks/2026-06-16-dhanam-secrets-recovery-session.md).
Use `export KUBECONFIG=~/.kube/config-hetzner`.
Public API: `https://api.enclii.dev`. Private record: [vault rebuild complete](https://github.com/madfam-org/internal-devops/blob/main/runbooks/2026-06-16-vault-rebootstrap-complete.md).

Policy (private): [internal-devops secret intake decision](https://github.com/madfam-org/internal-devops/blob/main/decisions/2026-06-15-secret-intake-protocol.md)

Custody split (Dhanam vs Resend): [platform comms decision](https://github.com/madfam-org/internal-devops/blob/main/decisions/2026-06-16-platform-comms-and-dhanam-secret-custody.md)

Full provider matrix: [ecosystem provider custody model](https://github.com/madfam-org/internal-devops/blob/main/decisions/2026-06-16-ecosystem-provider-custody-model.md)

## Prerequisites

1. Switchyard Vault writer enabled on `switchyard-api`:
   - `ENCLII_SECRET_ROTATION_ENABLED=true`
   - `ENCLII_VAULT_TOKEN` from `vault-credentials` in `enclii` namespace
2. Operator Janua admin session (`enclii login`) or `ENCLII_TOKEN`

Provision `vault-credentials` (never commit token values):

```bash
VAULT_TOKEN_FILE=/path/to/vault-admin.token \
  ./scripts/provision-switchyard-vault-writer.sh
```

Template: `infra/k8s/production/vault-credentials.secret.template.yaml`

## Registry targets

Canonical routing: `apps/switchyard-api/internal/secretsintake/registry.yaml`

| Target ID | Vault path | Keys |
|-----------|------------|------|
| `ceq/vast-api-key` | `secret/ceq` | `VAST_API_KEY` |
| `ceq/janua-client-secret` | `secret/ceq` | `JANUA_CLIENT_SECRET` |
| `dhanam/stripe-mx-live` | `secret/dhanam` | `STRIPE_SECRET_KEY`, `STRIPE_WEBHOOK_SECRET` |
| `dhanam/oidc-janua` | `secret/dhanam` | `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_ISSUER` |
| `dhanam/session-auth` | `secret/dhanam` | `SESSION_SECRET`, `NEXTAUTH_SECRET` |
| `dhanam/app-infra` | `secret/dhanam` | `R2_*`, `CLOUDFLARE_API_TOKEN`, PostHog, Sentry |
| `dhanam/banxico` | `secret/dhanam` | `banxico_api_token` (ExternalSecret `dhanam-secrets-extended`) |
| `dhanam/karafiel-callback-secret` | `secret/dhanam` | `karafiel_dhanam_signing_secret` (generated; see [Dhanam ↔ Karafiel webhook keys](#dhanam--karafiel-webhook-keys-2026-10-14)) |
| `karafiel/dhanam-webhook-secret` | `secret/karafiel` | `dhanam_karafiel_signing_secret` (generated; same section) |
| `karafiel/pac-test-key` | `secret/karafiel` | `pac_api_key_test`: the invoicing provider's **test-mode** key, operator-supplied at the masked prompt, generation disabled, projected by no ExternalSecret (see [Karafiel PAC test-mode key](#karafiel-pac-test-mode-key-2026-12-01)) |
| `dhanam/billing-webhook-secret` | `secret/dhanam` | `billing_webhook_secret` (generated; see [Remediation wave](#remediation-wave-phynd-crm-edge-crawler-caller-keys-dhanam-metering-key-2026-11-09)) |
| `dhanam/referral-webhook-secret` | `secret/dhanam/referral` | `referral_webhook_secret` (generated; same section) |
| `dhanam/brand-fetcher-token` | `secret/dhanam` | `brand_fetcher_token`, supplied-only (see [Dhanam brand fetcher](#dhanam-brand-fetcher-2026-12-12)) |
| `dhanam/brand-fetcher-token-sha256` | `secret/dhanam` | `brand_fetcher_token_sha256`, supplied-only, the sha256 of the token above (same section) |
| `dhanam/brand-fetcher-extra-refused-cidrs` | `secret/dhanam` | `brand_fetcher_extra_refused_cidrs`, supplied-only, node identity from the private record (same section) |
| `madfam-crawler/api-key-<caller>` | `secret/madfam-crawler` | `api_key_<caller>` for forgesight, fortuna, tulana, rondelio, avala, tezca (generated; same section) |
| `nauta/phynd-crm-oauth` | `secret/nauta` | `phynd_crm_oauth_client_id`, `phynd_crm_oauth_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform nauta-phynd-crm`; same section) |
| `nauta/erp-notification-producers` | `secret/nauta` | `published_plinth_producers`, supplied-only Panal binding map |
| `karafiel/nauta-panal-pilot` | `secret/karafiel` | `nauta_panal_pilot`, supplied-only taxpayer and recipient binding |
| `karafiel/nauta-panal-client` | `secret/karafiel` | `nauta_panal_client_id`, `nauta_panal_client_secret`, one Janua pair (`enclii secrets provision oidc --platform karafiel-nauta-panal`; see [Panal enrollment data](#panal-enrollment-data)) |
| `dhanam/nauta-panal-pilot` | `secret/dhanam` | `nauta_payment_alert_pilot`, supplied-only space, organization and recipient binding |
| `dhanam/nauta-panal-client` | `secret/dhanam` | `nauta_payment_alert_client_id`, `nauta_payment_alert_client_secret`, one Janua pair (`--platform dhanam-nauta-panal`; same section) |
| `tezca/dhanam-webhook-secret` | `secret/tezca` | `dhanam_tezca_signing_secret` (generated; see [Dhanam → Tezca purchase notices key](#dhanam--tezca-purchase-notices-key-2027-01-02)) |
| `avala/api-runtime` | `secret/avala` | `redis_url` ([shared Redis URL](#shared-redis-url-submitted-by-a-script-2026-12-23)) |
| `avala/nauta-panal-pilot` | `secret/avala` | `nauta_panal_pilot`, supplied-only organization, client and recipient binding |
| `avala/nauta-panal-client` | `secret/avala` | `nauta_panal_client_id`, `nauta_panal_client_secret`, one Janua pair (`--platform avala-nauta-panal`; same section) |
| `avala/tezca-webhook-secret` | `secret/avala` | `tezca_webhook_secret` (generated; see [Tezca → Avala webhook key](#tezca--avala-webhook-key-2027-01-02)) |
| `phynd-crm/lead-intake` | `secret/phynd-crm` | `lead_intake_secret` (shared group `phynd-crm/lead-intake-hmac`: one generated value for the four rows; see [phynd-crm lead-intake key](#phynd-crm-lead-intake-key-2026-11-15)) |
| `kalya/phynd-crm-lead-intake` | `secret/kalya` | `phynd_crm_lead_intake_secret` (same group and section) |
| `madfam-site/phynd-crm-lead-intake` | `secret/madfam-site` | `phynd_crm_lead_intake_secret` (same group and section) |
| `digifab-quoting/phynd-crm-lead-intake` | `secret/digifab-quoting` | `phynd_crm_lead_intake_secret` (same group and section) |
| `platform/comms-resend-api-key` | `secret/comms` | `resend-api-key` → `resend_api_key` in Vault |

After `platform/comms-resend-api-key` intake, fan-out to all consumers:

```bash
./scripts/force-sync-comms-fanout.sh
```

ESO sources: `enclii-secrets`, `janua-secrets`, `madfam-site-secrets`, `phynd-crm-secrets` (and staging) read `secret/comms.resend_api_key`.
| `enclii/internal-api-key` | `secret/enclii` | `INTERNAL_API_KEY` |
| `enclii/waybill-internal-api-key` | `secret/enclii` | `waybill_internal_api_key` (`--generate`; see [Waybill service key](#waybill-service-key-2026-11-03)) |
| `enclii/addon-db-backups` | `secret/enclii` | `addon_backup_access_key_id`, `addon_backup_secret_access_key`: **provisioned, never submitted.** `enclii ops addons backup-credential` ensures the bucket, mints a token scoped to it and writes both keys; no human holds the value (see [ADDON_BACKUPS.md](ADDON_BACKUPS.md#provisioning-the-credential-one-time-no-human-holds-it)). A hand submit is break-glass only. |
| `enclii/cloudflare-analytics-read` | `secret/enclii` | `cloudflare_analytics_read_token_id`, `cloudflare_analytics_read_token`: **provisioned, never submitted.** `enclii ops secrets provision-cloudflare-analytics` mints a read-only token (only Account Analytics Read), proves it can read and writes both keys; no human holds the value (see [ops.md](../cli/commands/ops.md#ops-secrets-provision-cloudflare-analytics)). No ExternalSecret: Switchyard reads it from Vault for `enclii providers cloudflare r2`. A hand submit is break-glass only. |
| `coupler/janua-service-token` | `secret/coupler` | `JANUA_SERVICE_TOKEN` |
| `janua/internal-api-key` | `secret/janua` | `internal_api_key` |
| `<client-portal>/internal-api-key` | `secret/<client-portal>` | `internal_api_key` |
| `<client-portal>/kalya-feeds` | `secret/<client-portal>` | `kalya_occupancy_feed_url`, `kalya_capacity_feed_url` |
| `symbiosis-hcm/<portal>-absence-feed` | `secret/symbiosis-hcm` | `<portal>_absence_feed_url`, `<portal>_absence_feed_key` |
| `symbiosis-hcm/karafiel-client` | `secret/symbiosis-hcm` | `karafiel_service_client_id`, `karafiel_service_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform symbiosis-hcm-karafiel`) |
| `symbiosis-hcm/dhanam-writer-client` | `secret/symbiosis-hcm` | `dhanam_writer_client_id`, `dhanam_writer_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform symbiosis-hcm-dhanam-writer`) |
| `symbiosis-hcm/nauta-labor-hours-client` | `secret/symbiosis-hcm` | `nauta_labor_hours_client_id`, `nauta_labor_hours_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform symbiosis-hcm-nauta-labor-hours`; see [COGS writer and reader edges](#cogs-writer-and-reader-edges-hcm--nauta-hcm--dhanam-pravara--dhanam-2026-11-08)) |
| `symbiosis-hcm/dhanam-cost-events-client` | `secret/symbiosis-hcm` | `dhanam_cost_events_client_id`, `dhanam_cost_events_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform symbiosis-hcm-dhanam-cost-events`; same section) |
| `pravara-mes/dhanam-cost-events-client` | `secret/pravara-mes` | `pravara_cost_events_client_id`, `pravara_cost_events_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform pravara-dhanam-cost-events`; same section) |
| `karafiel/dhanam-cost-events-client` | `secret/karafiel` | `dhanam_cost_events_client_id`, `dhanam_cost_events_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform karafiel-dhanam-cost-events`) |
| `selva/<platform>-cogs-client` (six: `converge-dash`, `dhanam`, `enclii`, `karafiel`, `nauta`, `pravara`) | `secret/selva` | `<platform>_cogs_client_id`, `<platform>_cogs_client_secret` (`converge-dash` → `converge_dash_…`): **provisioned, never submitted** (`enclii secrets provision oidc --platform selva-<platform>-cogs`; see [COGS MCP consumer clients](#cogs-mcp-consumer-clients-2026-11-06)) |
| `ops-agents/<platform>-cogs-client` (the same six, plus `selva`) | `secret/ops-agents` | the same keys (`selva` → `selva_cogs_client_id`, `selva_cogs_client_secret`): **provisioned, never submitted** (`enclii secrets provision oidc --platform ops-agents-<platform>-cogs`; same section) |
| `ops-agents/kalya-premises-client` | `secret/ops-agents` | `kalya_premises_client_id`, `kalya_premises_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform ops-agents-kalya-premises`; see [Physical-census readers](#physical-census-readers-2026-12-19)) |
| `ops-agents/ceq-brand-kits-client` | `secret/ops-agents` | `ceq_brand_kits_client_id`, `ceq_brand_kits_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform ops-agents-ceq-brand-kits`; see [CEQ brand kits sync client](#ceq-brand-kits-sync-client-2026-12-24)) |
| `karafiel/dhanam-bank-ledger-client` | `secret/karafiel` | `dhanam_bank_ledger_client_id`, `dhanam_bank_ledger_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform karafiel-dhanam-bank-ledger`; see [Karafiel bank-ledger reader and Selva cost events](#karafiel-bank-ledger-reader-and-selva-cost-events-2026-11-11)) |
| `karafiel/dhanam-scheduled-payments-client` | `secret/karafiel` | `dhanam_scheduled_payments_client_id`, `dhanam_scheduled_payments_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform karafiel-dhanam-scheduled-payments`; same section) |
| `forgesight/brand-pilot` | `secret/forgesight-brand-pilot` | [Owner-approved pilot](#forgesight-brand-pilot) with four masked inputs and a single create-only write |
| `forgesight/dhanam-brands-client` | `secret/forgesight-dhanam-brands` | `dhanam_brands_client_id`, `dhanam_brands_client_secret` via [dedicated Janua provisioning](#forgesight-brand-directory-client) |
| `karafiel/dhanam-brands-client` | `secret/karafiel` | `dhanam_brands_client_id`, `dhanam_brands_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform karafiel-dhanam-brands`; scope `dhanam-brands:read`, RFC 0083 lane L3; ExternalSecret `karafiel-dhanam-brands`, api only, optional) |
| `selva/dhanam-cost-events-client` | `secret/selva` | `dhanam_cost_events_client_id`, `dhanam_cost_events_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform selva-dhanam-cost-events`; same section) |
| `tulana/dhanam-cogs-client` | `secret/tulana` | `dhanam_cogs_client_id`, `dhanam_cogs_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform tulana-dhanam-cogs`; see [Tulana → Dhanam COGS MCP reader](#tulana--dhanam-cogs-mcp-reader-2026-11-17)) |
| `nauta/<platform>-cogs-client` (three: `dhanam`, `karafiel`, `converge-dash`) | `secret/nauta` | `<platform>_cogs_client_id`, `<platform>_cogs_client_secret` (`converge-dash` → `converge_dash_cogs_*`): **provisioned, never submitted** (`enclii secrets provision oidc --platform nauta-<platform>-cogs`; see [Nauta → COGS MCP readers for MADFAM's Lean Canvas](#nauta--cogs-mcp-readers-for-madfams-lean-canvas-2026-12-07)) |
| `nauta/converge-dash-estate-client` | `secret/nauta` | `converge_dash_estate_client_id`, `converge_dash_estate_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform nauta-converge-dash-estate`, only after Janua reserves `converge-dash-estate:read`; see [Nauta → converge-dash estate census reader](#nauta--converge-dash-estate-census-reader-2026-12-15)) |
| `nauta/international-bank-details` | `secret/nauta` | `international_bank_details`, supplied only, no projection. See [Nauta international receiving instructions](#nauta-international-receiving-instructions). |
| `nauta/kalya-feed-tokens` | `secret/nauta` | `kalya_feed_tokens` |
| `nauta/symbiosis-hcm-token` | `secret/nauta` | `symbiosis_hcm_token` |
| `angelia/courier-producer-keys` | `secret/angelia` | `courier_producer_key_alarms`, `courier_producer_key_enclii_ops`, `courier_producer_key_tulana`, `courier_producer_key_madfam_site` |
| `angelia/courier-channel-tokens` | `secret/angelia` | `courier_telegram_bot_token`, `courier_slack_bot_token` |
| `angelia/courier-alertmanager` | `secret/angelia` | `courier_alertmanager_secret` |
| `angelia/courier-database-url` | `secret/angelia` | `courier_database_url` |
| `angelia/courier-webhook-signing-keys` | `secret/angelia` | `courier_webhook_signing_key_alarms`, `courier_webhook_signing_key_enclii_ops`, `courier_webhook_signing_key_tulana`, `courier_webhook_signing_key_madfam_site` |
| `creator-census/web-oidc` | `secret/creator-census` | `janua_client_secret` |
| `creator-census/web-session` | `secret/creator-census` | `session_secret` |
| `family-history/api-access` | `secret/family-history` | `fh_early_access_allowlist` |
| `family-history/web-oidc` | `secret/family-history` | `auth_janua_client_id`, `auth_janua_client_secret` |
| `family-history/web-session` | `secret/family-history` | `fh_session_secret` |
| `telesia/oidc-janua` | `secret/telesia` | `janua_client_id`, `janua_client_secret` |
| `telesia/web-session` | `secret/telesia` | `auth_secret` (create only with `--generate`, 48 bytes) |
| `pravara-mes/yantra4d-step-reader` | `secret/pravara-mes` | `yantra4d_step_reader_client_id`, `yantra4d_step_reader_client_secret` |
| `pravara-mes/asset-shells-publisher-madfam-ecosystem` | `secret/pravara-mes` | `asset_shells_publisher_madfam_ecosystem_client_id`, `asset_shells_publisher_madfam_ecosystem_client_secret` |
| `pravara-mes/fabrication-prep-client` | `secret/pravara-mes` | `fabrication_prep_client_id`, `fabrication_prep_client_secret` |
| `yantra4d/asset-shells-publisher` | `secret/yantra4d` | `asset_shells_publisher_client_id`, `asset_shells_publisher_client_secret` |
| `fashion-cabinet/asset-shells-publisher` | `secret/fashion-cabinet` | `asset_shells_publisher_client_id`, `asset_shells_publisher_client_secret` |
| `forj/pravara-intake` | `secret/forj` | `pravara_intake_client_id`, `pravara_intake_client_secret` |
| `forj/web-oidc` | `secret/forj` | `janua_client_id`, `janua_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform forj-web`; see [Forj web Janua login client](#forj-web-janua-login-client-2026-11-16)) |
| `fortuna/github-app` | `secret/fortuna-github-app` | `github_app_id`, `github_app_installation_id`, `github_app_private_key_b64` (the PEM, base64 on one line): operator-supplied with `--stdin` or `--value-file`, generation disabled, delivered by ExternalSecret `fortuna-github-app` |
| `telemetry-umami/runtime` | `secret/telemetry-gate` | `umami_app_secret`, `umami_postgres_password`: both with `--generate`, delivered by ExternalSecret `telemetry-umami-secrets` (the gate's own keys on that path belong to `telemetry-gate/runtime`) |
| `telemetry-umami/access` | `secret/telemetry-gate` | `umami_app_db_password`, `umami_admin_password`: both with `--generate`, delivered by ExternalSecret `telemetry-umami-access-secrets`. Its own target on purpose: submitting to `telemetry-umami/runtime` again would regenerate Umami's Postgres password |
| `telemetry-umami/oidc-janua` | `secret/telemetry-gate` | `umami_signin_client_id`, `umami_signin_client_secret`: **provisioned, never submitted** (`enclii secrets provision oidc --platform telemetry-umami`), delivered by ExternalSecret `telemetry-umami-signin-secrets` |
| `telemetry-umami/signin-session` | `secret/telemetry-gate` | `umami_signin_cookie_secret`: with `--generate`, delivered by the same ExternalSecret. A new value signs everybody out |
| `telemetry-umami/totals` | `secret/telemetry-gate` | `umami_totals_db_password`, `gate_totals_db_password`: both with `--generate`, delivered by ExternalSecret `telemetry-visit-totals-secrets`. The two database roles of the stored totals of public visits |
| `telemetry-gate/backup` | `secret/telemetry-gate` | `gate_backup_db_password`: with `--generate`, delivered by ExternalSecret `telemetry-backup-secrets`. The database role that reads the gate's store for its nightly copy; the bucket's credential comes from `enclii buckets create`, not from here |
| `digifab-quoting/pravara-intake` | `secret/digifab-quoting` | `pravara_intake_client_id`, `pravara_intake_client_secret` |
| `digifab-quoting/web-oidc` | `secret/digifab-quoting` | `janua_client_id`, `janua_client_secret` |
| `digifab-quoting/web-session` | `secret/digifab-quoting` | `nextauth_secret` |
| `zavlo/cfdi-emitter` | `secret/zavlo` | `zavlo_cfdi_emitter_client_id`, `zavlo_cfdi_emitter_client_secret` |
| `zavlo/api-runtime` | `secret/zavlo` | `redis_url` |
| `zavlo/email` | `secret/zavlo` | `resend_api_key` |
| `zavlo/blockchain` | `secret/zavlo` | `wallet_private_key`, `polygon_rpc_url`, `contract_address` |
| `zavlo/billing` | `secret/zavlo` | `dhanam_webhook_secret`, `federation_api_token` |
| `zavlo/karafiel-hmac` | `secret/zavlo` | `zavlo_karafiel_hmac_secret` |
| `routecraft/billing-relay` | `secret/routecraft` | `billing_relay_client_id`, `billing_relay_client_secret` |
| `voxa/selva-client` | `secret/voxa` | `selva_client_id`, `selva_client_secret` |
| `voxa/web-session` | `secret/voxa` | `auth_secret` |
| `voxa-staging/web-session` | `secret/voxa-staging` | `auth_secret` |
| `voxa/api-runtime` | `secret/voxa` | `redis_url` |
| `voxa-staging/api-runtime` | `secret/voxa-staging` | `redis_url` |
| `monitoring/alertmanager-smtp` | `secret/monitoring` | `alertmanager_smtp_password` |
| `selva/yantra4d-client` | `secret/selva` | `yantra4d_client_id`, `yantra4d_client_secret` |
| `selva/pravara-mes-client` | `secret/selva` | `pravara_mes_client_id`, `pravara_mes_client_secret` |
| `selva/provider-grants` | `secret/selva` | `provider_grants_json`: one JSON document, operator-supplied, generation disabled, delivered by ExternalSecret `selva-provider-grants` (see [Selva provider credit grants](#selva-provider-credit-grants-2026-12-05)) |

**Angelia OWNS all five Courier targets** (verifier-owns): Angelia verifies every
one of these credentials, so `secret/angelia` is their single writable home, and
producers read their own `courier_producer_key_<producer>` cross-path through
their own ExternalSecret rather than holding a second copy that drifts on
rotation. Same shape as the `symbiosis-hcm` note below. `courier_alertmanager_secret` is
read cross-path by this repo's Alertmanager in the `monitoring` namespace
(`infra/k8s/production/monitoring/alertmanager-courier-secret.externalsecret.yaml`).
Until the targets are populated every Courier route answers `503
not_provisioned` and Alertmanager's `email_configs` carry alerts on their own.
As of 2026-10-05 they are populated: the Courier ExternalSecrets report
`SecretSynced=True` and Alertmanager's webhook delivers critical alerts through
Courier. Every Courier webhook in `alertmanager.yaml` carries `max_alerts`,
because Courier refuses a body over 1 MiB with 413 and loses the whole batch.

`angelia/courier-webhook-signing-keys` (R23, ruled 2026-09-05) is the arming step
for Courier's `webhook` channel — customer-supplied HTTPS targets, signed
HMAC-SHA256 per producer. The property **suffix is the pairing mechanism**:
`courier_webhook_signing_key_<suffix>` pairs with the same producer's
`courier_producer_key_<suffix>`, and angelia assembles the set by prefix into
`COURIER_WEBHOOK_SIGNING_KEYS`. A producer with no signing key still
authenticates and is refused `503 not_provisioned` on that channel alone. **Run
this target only after O21** (one real page delivered through Courier) — R23 is
sequenced behind it, and running it earlier arms a channel nothing has verified.

`angelia/courier-database-url` (2026-09-23) is Courier Part A, the durable
ledger. It carries a connection string with the angelia role's password, so
submit it with `--value-file` and never with `--generate`. The value is inert
until angelia-api runs with `COURIER_LEDGER=postgres`. With that env set and the
value absent, the api refuses to start. Apply angelia's ledger migrations
0001–0004 before setting the env (angelia `docs/runbooks/courier-provisioning.md`,
Step 0).

### creator-census web (2026-09-24)

The census web (`cc-app.madfam.io`) signs in through Janua with a confidential
client. Its Deployment mounts Secret `creator-census-web` (`optional: true`) for
`JANUA_CLIENT_SECRET` and `SESSION_SECRET` and refuses sign-in until both exist.
`JANUA_CLIENT_ID` is plain Deployment config, not a secret.

The two secrets are **two targets on one path and one ExternalSecret**. The CLI
prompts for every key of a target that is not in `--generate`, so one target
holding both keys would make `--generate session_secret` ask for the Janua
client secret, which no human holds. Each property has exactly one write route:

| Property in `secret/creator-census` | Written by | Census env var |
|---|---|---|
| `janua_client_secret` | `enclii secrets provision oidc --platform creator-census-web` | `JANUA_CLIENT_SECRET` |
| `session_secret` | `enclii secrets intake submit creator-census/web-session --generate session_secret` | `SESSION_SECRET` |

The intake API lowercases every key before the Vault merge, so the census
ExternalSecret must reference the **lowercase** `property:` names above. An
upper-case `property:` syncs zero keys (ESO is all-or-nothing per
ExternalSecret).

Owner sequence, after the registry change is deployed and the Vault policy
re-applied (`ASSERT_PATH=creator-census bash
scripts/apply-switchyard-vault-policy-remote.sh`):

```bash
export ENCLII_API_ENDPOINT=https://api.enclii.dev
enclii login   # admin@madfam.io
# Until a CLI release embeds creator-census-web, pass the registry from a main checkout:
enclii secrets provision oidc --platform creator-census-web \
  --registry config/ecosystem-oidc-provision.yaml \
  --reason "creator-census web sign-in" --dry-run
enclii secrets provision oidc --platform creator-census-web \
  --registry config/ecosystem-oidc-provision.yaml \
  --reason "creator-census web sign-in"
# prints: ✓ creator-census-web client_id=jnc_… created=true intake=int_…
enclii secrets intake submit creator-census/web-session \
  --generate session_secret --reason "creator-census web session secret"
enclii secrets intake status int_<id>
```

Janua generates the client id (`jnc_` plus a random suffix) on the first run.
Nothing derives it from `client_key`. Copy it from the `client_id=` field of the
provision output into the census Deployment's `JANUA_CLIENT_ID`. Then pin it as
`janua_client.client_id` in `config/ecosystem-oidc-provision.yaml` (both copies)
so that later runs reconcile the client and never create a second one.
`external_secret_refreshed: false` is expected on both intakes until the census
repo creates the `creator-census-web` ExternalSecret. ESO syncs the ExternalSecret
when it is created, so create it only after both properties are in Vault.

### family-history (2026-10-01)

family-history is a public product: the web (`fh-app.madfam.io`, landing
`fh.madfam.io`) signs in through Janua with the confidential client
`family-history-web`, and the API validates bearers for audience
`family-history-api`. Its three Vault properties share one path,
`secret/family-history`, and reach two ExternalSecrets in the `family-history`
namespace. The database URLs are not in Vault. Like creator-census, they come
from the onboarding project Secret `family-history-secrets`.

| Property in `secret/family-history` | Target | Written by | ExternalSecret | Env var |
|---|---|---|---|---|
| `fh_early_access_allowlist` | `family-history/api-access` | operator, masked prompt | `family-history-api` | `FH_EARLY_ACCESS_ALLOWLIST` |
| `auth_janua_client_id` | `family-history/web-oidc` | `enclii secrets provision oidc --platform family-history-web` | `family-history-web` | `AUTH_JANUA_CLIENT_ID` |
| `auth_janua_client_secret` | `family-history/web-oidc` | `enclii secrets provision oidc --platform family-history-web` | `family-history-web` | `AUTH_JANUA_CLIENT_SECRET` |
| `fh_session_secret` | `family-history/web-session` | `enclii secrets intake submit family-history/web-session --generate fh_session_secret` | `family-history-web` | `FH_SESSION_SECRET` |

Unlike creator-census, the provisioner files the client **id** as well as the
secret (nauta-style), so the id never sits in the public repository. The
allowlist is a comma-separated list of Janua subjects or emails. It must not be
empty: an empty value fails closed and nobody gets in. The production client
has no localhost redirect URI; local development registers its own client.

Owner sequence, after the registry change is deployed and the Vault policy
re-applied (`ASSERT_PATH=family-history bash
scripts/apply-switchyard-vault-policy-remote.sh`):

```bash
export ENCLII_API_ENDPOINT=https://api.enclii.dev
# Creating a Janua client needs a Janua admin session (`--profile admin`); since
# ADR-003 the intake needs the platform_admin operator: add `--intake-profile default`
# (docs/cli/commands/secrets.md#enclii-secrets-provision-oidc).
# Until a CLI release embeds family-history-web, pass the registry from a main checkout:
enclii --profile admin secrets provision oidc --platform family-history-web \
  --registry config/ecosystem-oidc-provision.yaml \
  --reason "family-history web sign-in" --dry-run
enclii --profile admin secrets provision oidc --platform family-history-web \
  --registry config/ecosystem-oidc-provision.yaml \
  --reason "family-history web sign-in"
# prints: ✓ family-history-web client_id=jnc_… created=true intake=int_…
enclii secrets intake submit family-history/web-session \
  --generate fh_session_secret --reason "family-history web session secret"
enclii secrets intake submit family-history/api-access \
  --reason "family-history early-access allowlist"   # masked prompt
enclii secrets intake status int_<id>
```

Then pin the printed `jnc_…` id as `janua_client.client_id` for
`family-history-web` in `config/ecosystem-oidc-provision.yaml` (both copies) so
later runs reconcile the client instead of creating a second one. ESO syncs
each ExternalSecret all-or-nothing, so `family-history-web` stays NotReady until
both `web-oidc` and `web-session` are written, and `family-history-api` until
`api-access` is.

### Digital-twins machine edges (2026-10-03)

Nine Janua `client_credentials` clients, one per machine edge. No human types,
sees or stores either value: `enclii secrets provision oidc` creates or rotates
each client through the operator's Janua platform-admin session and files the
id/secret pair straight into the consumer's Vault path. All are confidential,
`client_credentials` only, with no redirect URIs. The three org-bound clients are
bound to the MADFAM Ecosystem organization (slug `madfam-ecosystem`), which Janua
names `<template>.<org slug>`.

| Platform id | Janua client | Audience | Scopes | Target | ExternalSecret (planned) |
|---|---|---|---|---|---|
| `pravara-yantra4d-step-reader` | `pravara-yantra4d-step-reader` | `yantra4d-api` | `yantra4d:render` | `pravara-mes/yantra4d-step-reader` | `pravara-service-clients` |
| `pravara-fabrication-prep` | `pravara-fabrication-prep` | `fabrication-prep-api` | `fabrication-prep:slice` | `pravara-mes/fabrication-prep-client` | `pravara-service-clients` |
| `pravara-asset-shells-publisher-madfam-ecosystem` | `pravara-asset-shells-publisher.madfam-ecosystem` | `asset-shells-api` | `asset-shells:publish-instances`, `asset-shells:read` | `pravara-mes/asset-shells-publisher-madfam-ecosystem` | `pravara-service-clients` |
| `yantra4d-asset-shells-publisher` | `yantra4d-asset-shells-publisher` | `asset-shells-api` | `asset-shells:publish-types` | `yantra4d/asset-shells-publisher` | `yantra4d-service-clients` |
| `fashion-cabinet-asset-shells-publisher` | `fashion-cabinet-asset-shells-publisher` | `asset-shells-api` | `asset-shells:publish-types` | `fashion-cabinet/asset-shells-publisher` | `fashion-cabinet-service-clients` |
| `forj-pravara-intake-madfam-ecosystem` | `forj-pravara-intake.madfam-ecosystem` | `pravara-api` | `pravara-mes:jobs` | `forj/pravara-intake` | `forj-service-clients` |
| `cotiza-pravara-intake-madfam-ecosystem` | `cotiza-pravara-intake.madfam-ecosystem` | `pravara-api` | `pravara-mes:jobs` | `digifab-quoting/pravara-intake` | `digifab-quoting-service-clients` |
| `zavlo-cfdi-emitter` | `zavlo-cfdi-emitter` | `karafiel-api` | `cfdi:issue` | `zavlo/cfdi-emitter` | `zavlo-service-clients` |
| `routecraft-billing-relay` | `routecraft-billing-relay` | `dhanam-api` | `billing:events` | `routecraft/billing-relay` | `routecraft-service-clients` |

Each consumer reads its pair from a **dedicated** `<app>-service-clients` Secret
owned by its own ExternalSecret, never from a hand-maintained Secret: an Owner
ExternalSecret over an existing Secret deletes every key it does not produce.
The consumer repositories add those ExternalSecrets. Until one exists, intake
still merges the pair into Vault and reports `external_secret_refreshed: false`;
that is expected, and ESO reads the pair on its first sync.

An existing client is matched by name and its secret is **rotated**, because a
stored secret is never retrievable. `--grace-hours 0` retires the previous secret
at once (see [`--grace-hours`](../cli/commands/secrets.md#enclii-secrets-provision-oidc));
use it only when no live consumer depends on that secret.
`pravara-fabrication-prep` needs Janua to reserve audience `fabrication-prep-api`
and scope `fabrication-prep:slice` first; until then Janua refuses its creation and
the loop stops at it.

Owner sequence, after the registry change is deployed (switchyard-api digest bump)
and from an up-to-date checkout:

```bash
cd ~/labspace/enclii && git pull --ff-only
cd ~/labspace/enclii && ASSERT_PATH=pravara-mes bash scripts/apply-switchyard-vault-policy-remote.sh < ~/.config/madfam/vault-admin.token
# expect: APPLIED_OK_asserted_path_present
make -C ~/labspace/enclii install-cli CLI_INSTALL_DIR=$HOME/.local/bin
enclii login --profile admin   # only if the admin session expired
for p in pravara-yantra4d-step-reader yantra4d-asset-shells-publisher fashion-cabinet-asset-shells-publisher zavlo-cfdi-emitter routecraft-billing-relay forj-pravara-intake-madfam-ecosystem cotiza-pravara-intake-madfam-ecosystem pravara-asset-shells-publisher-madfam-ecosystem pravara-fabrication-prep; do enclii secrets provision oidc --profile admin --platform "$p" --grace-hours 0 --json --reason "digital-twins machine edges" || break; done
```

The JSON carries no secret: `janua_client_id`, `created`, `rotated_secret`,
`grace_period_hours`, `old_secrets_expire_at`, `intake_id` and the key names. Then
pin each printed `jnc_…` id as `janua_client.client_id` in
`config/ecosystem-oidc-provision.yaml` (both copies) so later runs reconcile the
pinned client.

`symbiosis-hcm` is the **producer** of the absence feed; the client portal cross-reads
the feed key and consumes it as `HCM_FEED_API_KEY`. One copy at the
producer's path, read by both — not two copies that drift on rotation.

### Voxa → Selva inference edge (2026-10-04)

One more Janua `client_credentials` client, same mechanics as the digital-twins
edges above: `voxa-selva` (Janua client `voxa-selva`, audience `selva-office`,
scope `selva:infer`, org-bound to `madfam-ecosystem`), filed at
`voxa/selva-client` → `secret/voxa` and delivered by a planned, dedicated
`voxa-service-clients` ExternalSecret in the `voxa` namespace that maps
`selva_client_id` / `selva_client_secret` to `SELVA_CLIENT_ID` /
`SELVA_CLIENT_SECRET`. Voxa's API ignores the pair until `SELVA_ENABLED=true`,
and every request it sends is `X-Sensitivity: restricted`, so Selva must have
its local model backend before turning it on is useful.

Owner sequence, after the registry change is deployed (switchyard-api digest
bump) and from an up-to-date checkout:

```bash
cd ~/labspace/enclii && git pull --ff-only
cd ~/labspace/enclii && ASSERT_PATH=voxa bash scripts/apply-switchyard-vault-policy-remote.sh < ~/.config/madfam/vault-admin.token
# expect: APPLIED_OK_asserted_path_present
make -C ~/labspace/enclii install-cli CLI_INSTALL_DIR=$HOME/.local/bin
enclii login --profile admin   # only if the admin session expired
enclii secrets provision oidc --profile admin --platform voxa-selva --json --reason "voxa word suggestions through selva (restricted)"
```

Then pin the printed `jnc_…` id as `janua_client.client_id` for `voxa-selva` in
both registry copies.

### Symbiosis-HCM → Karafiel edge (2026-11-02)

One Janua `client_credentials` client for HCM's API and Celery worker calling
Karafiel: `symbiosis-hcm-karafiel` (Janua client `symbiosis-hcm-karafiel`,
audience `karafiel-api`, scopes `legal:contractor-draft`,
`legal:employment-draft` and `fiscal:invoice`, platform-admin with no
organization, like `zavlo-cfdi-emitter`). HCM asks Janua for ONE scope per
token, so a contract-draft token never carries `fiscal:invoice`. The pair is
filed at `symbiosis-hcm/karafiel-client` → `secret/symbiosis-hcm` and delivered
by HCM's dedicated `hcm-service-clients` ExternalSecret (symbiosis-hcm
`infra/k8s/production/externalsecret-service-clients.yaml`), never by the
hand-made `hcm-secrets`. That ExternalSecret maps the two lowercase properties
to `KARAFIEL_SERVICE_CLIENT_ID`/`_SECRET`, `KARAFIEL_CONTRACTOR_DRAFT_CLIENT_ID`/
`_SECRET` and `KARAFIEL_EMPLOYMENT_CLIENT_ID`/`_SECRET`. HCM ignores the pair
until `KARAFIEL_CONTRACTOR_DRAFTS` / `KARAFIEL_EMPLOYMENT_CONTRACTS_ENABLED`
are on.

Janua must reserve `legal:contractor-draft` and `legal:employment-draft` for
platform admins (its RESERVED_SCOPES) before this client is registered; until
then a non-platform org admin could register a client holding the same scopes.

Owner sequence, after the Janua reservation is deployed and this registry
change is deployed (switchyard-api digest bump), from an up-to-date checkout.
`secret/symbiosis-hcm` is already in the switchyard Vault policy:

```bash
cd ~/labspace/enclii && git pull --ff-only
make -C ~/labspace/enclii install-cli CLI_INSTALL_DIR=$HOME/.local/bin
enclii login --profile admin   # only if the admin session expired
enclii --profile admin secrets provision oidc --platform symbiosis-hcm-karafiel --intake-profile default --json --reason "symbiosis-hcm to karafiel machine edge: contract drafts and CFDI"
```

Then pin the printed `jnc_…` id as `janua_client.client_id` for
`symbiosis-hcm-karafiel` in both registry copies.

#### Adding `fiscal:csf-intake` to the existing client (2026-11-11)

HCM's Mi ficha forwards a contractor's constancia de situación fiscal to
Karafiel's `POST /api/v1/fiscal/csf/extract/`, which Karafiel gates on
`fiscal:csf-intake` (already reserved in Janua). The registry now declares that
fourth scope on the same pinned client. `provision oidc` applies a reviewed
**widening** of a machine client: when the only difference from the live client
is scopes the registry added, it PATCHes `allowed_scopes` and nothing else. Any
other machine drift (a live scope the registry does not declare, audience,
grants, organization, callbacks, inactive) is still refused unpatched. The
secret of an existing client cannot be read back, so the run also rotates it;
`--grace-hours` keeps the current secret valid while HCM's pods pick up the new
one:

```bash
cd ~/labspace/enclii && git pull --ff-only
make -C ~/labspace/enclii install-cli CLI_INSTALL_DIR=$HOME/.local/bin
enclii --profile admin secrets provision oidc --platform symbiosis-hcm-karafiel --intake-profile default --rotate-secret --grace-hours 24 --json --reason "HCM reads contractor CSFs via Karafiel"
```

HCM's API and worker carry `reloader.stakater.com/match`, so they restart on
their own when `hcm-service-clients` refreshes (every 15 min) and read the new
secret well inside the grace window. Until this runs, HCM's
upload answers with its own «lectura automática aún no disponible» message;
nothing else on the edge changes.

### Symbiosis-HCM → Dhanam scheduled-payments writer (2026-11-02)

`symbiosis-hcm-dhanam-writer` (audience `dhanam-api`, scope
`dhanam-scheduled-payments:write`, org-bound to `madfam-ecosystem` because
Dhanam's writer strategy refuses a token without `org_id`), filed at
`symbiosis-hcm/dhanam-writer-client` → `secret/symbiosis-hcm` and delivered by
HCM's dedicated `hcm-dhanam-writer` ExternalSecret as `DHANAM_WRITER_CLIENT_ID`
/ `DHANAM_WRITER_CLIENT_SECRET`. The token alone authorizes nothing: Dhanam's
`ScheduledPaymentWriterGrant` (Dhanam `apps/api/scripts/provision-scheduled-payment-writer-grant.ts`)
binds this client id and organization to one business space.

The scope has ONE colon because Janua registers only `namespace:action`.
Dhanam (`WRITER_SCOPE`) and HCM (`prestadores/dhanam_plan.py` `ALCANCE`) must
use this exact string before the client is provisioned.

```bash
enclii --profile admin secrets provision oidc --platform symbiosis-hcm-dhanam-writer --intake-profile default --json --reason "symbiosis-hcm to dhanam scheduled-payments writer"
```

Then pin the printed `jnc_…` id in both registry copies and use it as the
grant's `clientId`.

### COGS writer and reader edges: HCM → Nauta, HCM → Dhanam, Pravara → Dhanam (2026-11-08)

Three RFC 0050 machine edges, each the shape of
[Karafiel → Dhanam cost events](#karafiel--dhanam-cost-events-2026-11-05):
confidential, `client_credentials` only, no redirect URIs, org-bound to
`madfam-ecosystem` (`1a6233ef-185f-43ee-9181-e2591fbb2643`), exactly one scope,
and each pair delivered by the consumer's own **dedicated, planned**
ExternalSecret (ESO is all-or-nothing per ExternalSecret).

| Platform id | Audience | Scope | Target → Vault path | ExternalSecret (planned) | Consumer env |
|---|---|---|---|---|---|
| `symbiosis-hcm-nauta-labor-hours` | `nauta-api` | `nauta-labor-hours:read` | `symbiosis-hcm/nauta-labor-hours-client` → `secret/symbiosis-hcm` | `hcm-nauta-labor-hours` (namespace `symbiosis-hcm`) | `NAUTA_LABOR_HOURS_CLIENT_ID` / `_SECRET` |
| `symbiosis-hcm-dhanam-cost-events` | `dhanam-api` | `dhanam-cost-events:write` | `symbiosis-hcm/dhanam-cost-events-client` → `secret/symbiosis-hcm` | `hcm-dhanam-cost-events` (namespace `symbiosis-hcm`) | `DHANAM_COST_EVENTS_CLIENT_ID` / `_SECRET` |
| `pravara-dhanam-cost-events` | `dhanam-api` | `dhanam-cost-events:write` | `pravara-mes/dhanam-cost-events-client` → `secret/pravara-mes` | `pravara-dhanam-cost-events` (namespace `pravara-mes`) | `PRAVARA_COST_EVENTS_CLIENT_ID` / `_SECRET` |

- **HCM → Nauta** (symbiosis-hcm#232, Nauta route from nauta#359): HCM's
  labor close reads `GET /api/internal/labor-hours?month=`. Only this client
  may hold `nauta-labor-hours:read`, because every row names the Janua
  subject who logged the time. Nauta admits an org-bound token only when its
  `org_id` is `NAUTA_MADFAM_JANUA_ORG_ID`, which production does not set
  today, and nauta's cockpit staff check (`grantsStaffAccess`) reads the same
  variable, so setting it also admits people whose token carries that
  `org_id`. The owner sets it once for this edge and Nauta's COGS MCP clients
  (enclii#946).
- **HCM → Dhanam** (symbiosis-hcm#232): monthly labor `cost.event.v1` per
  engagement, source `symbiosis-hcm`, with `allocates` (Dhanam contract v1.1,
  dhanam#944). Not `symbiosis-hcm-dhanam-writer`, which holds the
  scheduled-payments scope and grant.
- **Pravara → Dhanam** (pravara-mes#71): quantity-only `consumption` events,
  source `pravara`. Not `pravara-service-clients`, so the phygital tools'
  Secret never waits on this pair.

The Dhanam tokens alone authorize nothing: a reviewed `CostEventWriterGrant`
(Dhanam `apps/api/scripts/provision-cost-event-writer-grant.ts`) binds each
client id and organization to one business space and one source
(`symbiosis-hcm`, `pravara`).

**Before the first run, in order:**

1. This registry is deployed: merging it redeploys switchyard-api with the new
   intake targets. The Vault policy needs no change (`secret/symbiosis-hcm`
   and `secret/pravara-mes` are already writable).
2. For `symbiosis-hcm-nauta-labor-hours` only: the Janua image that reserves
   `nauta-labor-hours:read` in `apps/api/app/core/reserved_oauth_boundaries.py`
   (and lists the edge in `test_ecosystem_machine_edges_reserved.py`) is
   promoted. Janua already reserves `dhanam-cost-events:write`; the two
   Dhanam edges still belong in that test.
3. For the two Dhanam edges: Dhanam contract v1.1 (dhanam#944) is deployed,
   since v1.0 refuses source `symbiosis-hcm` and HCM's `allocates`.

```bash
enclii --profile admin secrets provision oidc --platform symbiosis-hcm-nauta-labor-hours --intake-profile default --json --reason "symbiosis-hcm to nauta labor hours (RFC 0050 C10)"
enclii --profile admin secrets provision oidc --platform symbiosis-hcm-dhanam-cost-events --intake-profile default --json --reason "symbiosis-hcm to dhanam cost events (RFC 0050 C10)"
enclii --profile admin secrets provision oidc --platform pravara-dhanam-cost-events --intake-profile default --json --reason "pravara to dhanam cost events (RFC 0050 C12)"
```

Until a CLI release embeds these entries, add `--registry "$REG"` with a copy
from `origin/main` (`git show origin/main:config/ecosystem-oidc-provision.yaml > "$REG"`).
Then pin each printed `jnc_…` id in both registry copies and use the two
Dhanam ids as the grants' `clientId`. Until each consumer repo adds its
ExternalSecret, intake reports `external_secret_refreshed=false` and the pair
sits in Vault unread. Each consumer ignores the pair until its switch is on:
`HCM_LABOR_EVENTS_ENABLED`, `PRAVARA_COST_EVENTS_ENABLED` (owner-only).

### Karafiel bank-ledger reader and Selva cost events (2026-11-11)

Three more Dhanam machine edges, each the shape of
[Karafiel → Dhanam cost events](#karafiel--dhanam-cost-events-2026-11-05):
confidential, `client_credentials` only, no redirect URIs, org-bound to
`madfam-ecosystem` (`1a6233ef-185f-43ee-9181-e2591fbb2643`), audience
`dhanam-api`, exactly one scope, and a dedicated ExternalSecret in the
consumer's namespace.

| Platform id | Scope | Target → Vault path | ExternalSecret | Consumer env |
|---|---|---|---|---|
| `karafiel-dhanam-bank-ledger` | `dhanam-bank-ledger:read` | `karafiel/dhanam-bank-ledger-client` → `secret/karafiel` | `karafiel-dhanam-bank-ledger` (namespace `karafiel`, worker only, optional) | `DHANAM_BANK_LEDGER_CLIENT_ID` / `_SECRET` |
| `karafiel-dhanam-scheduled-payments` | `dhanam-scheduled-payments:write` | `karafiel/dhanam-scheduled-payments-client` → `secret/karafiel` | `karafiel-dhanam-scheduled-payments` (namespace `karafiel`, planned) | consumer not written yet (RFC 0055 Phase 1.5) |
| `selva-dhanam-cost-events` | `dhanam-cost-events:write` | `selva/dhanam-cost-events-client` → `secret/selva` | `selva-dhanam-cost-events` (namespace `selva`, parked until provisioned) | `SELVA_DHANAM_COST_EVENTS_CLIENT_ID` / `_SECRET` |

- **Karafiel bank ledger** (karafiel#383, dhanam#969): Karafiel's bank mirror
  reads one business space's bank movements from
  `GET /v1/bank-ledger/spaces/:spaceId/transactions`. Read only. Dhanam's
  `BankLedgerReaderGrant` (`provision-bank-ledger-reader-grant`) binds the
  client id and organization to ONE live business space; any other space is
  403. Only this client may hold `dhanam-bank-ledger:read`.
- **Karafiel scheduled payments** (RFC 0055 Phase 1.5, ruling O4): Karafiel
  pushes tax obligations into Dhanam as planned payments through the existing
  scheduled-payments writer route, like `symbiosis-hcm-dhanam-writer`. A
  `ScheduledPaymentWriterGrant` (`provision-scheduled-payment-writer-grant`)
  binds it to one space and the source system `karafiel`. Janua already
  reserves the scope. The Karafiel pusher and its ExternalSecret come later.
- **Selva cost events** (selva-office#363): daily inference `cost.event.v1`,
  source `selva`, `basis: estimate`. A `CostEventWriterGrant` binds it to one
  space and the source `selva`. Not a widening of any Selva read client.

**Before provisioning, in order:**

1. This registry is deployed: merging it redeploys switchyard-api with the
   two intake targets. The Vault policy needs no change (`secret/karafiel`
   and `secret/selva` are already writable).
2. For `karafiel-dhanam-bank-ledger`: the Janua image that reserves
   `dhanam-bank-ledger:read` (`DHANAM_SCOPES` in
   `apps/api/app/core/reserved_oauth_boundaries.py`) is promoted. Janua
   already reserves `dhanam-cost-events:write`.

```bash
enclii --profile admin secrets provision oidc --platform karafiel-dhanam-bank-ledger --intake-profile default --json --reason "karafiel bank mirror reads the company bank ledger (SAT catch-up)"
enclii --profile admin secrets provision oidc --platform selva-dhanam-cost-events --intake-profile default --json --reason "selva inference usage to dhanam cost events (RFC 0050 C13)"
enclii --profile admin secrets provision oidc --platform karafiel-dhanam-scheduled-payments --intake-profile default --json --reason "karafiel tax obligations to dhanam scheduled payments (RFC 0055 O4)"
```

Until a CLI release embeds these entries, add `--registry "$REG"` with a copy
from `origin/main`, as above. Pin each printed `jnc_…` id in both registry
copies and use it as the Dhanam grant's `clientId`. Until the consumer merges
its ExternalSecret, intake reports `external_secret_refreshed=false` and the
pair sits in Vault unread.

### Karafiel → Dhanam cost events (2026-11-05)

`karafiel-dhanam-cost-events` (audience `dhanam-api`, scope
`dhanam-cost-events:write`, org-bound to `madfam-ecosystem` because Dhanam's
cost-events strategy refuses a token without `org_id`), filed at
`karafiel/dhanam-cost-events-client` → `secret/karafiel` and delivered by
Karafiel's dedicated `karafiel-dhanam-cost-events` ExternalSecret as
`DHANAM_COST_EVENTS_CLIENT_ID` / `DHANAM_COST_EVENTS_CLIENT_SECRET`. The token
alone authorizes nothing: Dhanam's `CostEventWriterGrant` (Dhanam
`apps/api/scripts/provision-cost-event-writer-grant.ts`) binds this client id
and organization to one business space and the source `karafiel`.

Provision after the Janua image that reserves `dhanam-cost-events:write` is
promoted:

```bash
enclii --profile admin secrets provision oidc --platform karafiel-dhanam-cost-events --intake-profile default --json --reason "karafiel to dhanam cost events (RFC 0050 phase 1)"
```

Then pin the printed `jnc_…` id in both registry copies and use it as the
grant's `clientId`.

### COGS MCP consumer clients (2026-11-06)

RFC 0051 ruling M3: the first consumers of each platform's native COGS MCP
(`POST /mcp` on the platform's API host, read only, off until the owner flips
its switch) are Selva's agent fleet and the ops agents, one Janua machine
client each per platform, plus an ops-agents client for Selva's own MCP
(selva-office#362; a `selva-selva-cogs` client for Selva's fleet awaits an
owner ruling). All thirteen are confidential, `client_credentials`
only, org-bound to `madfam-ecosystem`
(`1a6233ef-185f-43ee-9181-e2591fbb2643`), and hold exactly one scope (the ops
agents' Dhanam client one more, see
[Physical-census readers](#physical-census-readers-2026-12-19)) on the
platform's existing API audience (Janua refuses `client_credentials` for a
protected resource, `invalid_target`).

| Platform id | Audience | Scope | Target → Vault path | ExternalSecret |
|---|---|---|---|---|
| `selva-dhanam-cogs` | `dhanam-api` | `dhanam-cogs:read` | `selva/dhanam-cogs-client` → `secret/selva` | `selva-dhanam-cogs-client` (planned, selva-office) |
| `ops-agents-dhanam-cogs` | `dhanam-api` | `dhanam-cogs:read`, `dhanam:equipment-read` | `ops-agents/dhanam-cogs-client` → `secret/ops-agents` | none: the ops agents' macOS Keychain (owner ruling 2026-11-22) |
| `selva-karafiel-cogs` | `karafiel-api` | `karafiel-cogs:read` | `selva/karafiel-cogs-client` → `secret/selva` | `selva-karafiel-cogs-client` (planned, selva-office) |
| `ops-agents-karafiel-cogs` | `karafiel-api` | `karafiel-cogs:read` | `ops-agents/karafiel-cogs-client` → `secret/ops-agents` | none: the ops agents' macOS Keychain (owner ruling 2026-11-22) |
| `selva-converge-dash-cogs` | `converge-dash` | `converge-dash-cogs:read` | `selva/converge-dash-cogs-client` → `secret/selva` | `selva-converge-dash-cogs-client` (planned, selva-office) |
| `ops-agents-converge-dash-cogs` | `converge-dash` | `converge-dash-cogs:read` | `ops-agents/converge-dash-cogs-client` → `secret/ops-agents` | none (owner decision) |
| `selva-pravara-cogs` | `pravara-api` | `pravara-cogs:read` | `selva/pravara-cogs-client` → `secret/selva` | `selva-pravara-cogs-client` (planned, selva-office) |
| `ops-agents-pravara-cogs` | `pravara-api` | `pravara-cogs:read` | `ops-agents/pravara-cogs-client` → `secret/ops-agents` | none: the ops agents' macOS Keychain (owner ruling 2026-11-23) |
| `selva-nauta-cogs` | `nauta-api` | `nauta-cogs:read` | `selva/nauta-cogs-client` → `secret/selva` | `selva-nauta-cogs-client` (planned, selva-office) |
| `ops-agents-nauta-cogs` | `nauta-api` | `nauta-cogs:read` | `ops-agents/nauta-cogs-client` → `secret/ops-agents` | none (owner decision) |
| `selva-enclii-cogs` | `janua.dev` | `enclii-cogs:read` | `selva/enclii-cogs-client` → `secret/selva` | `selva-enclii-cogs-client` (planned, selva-office) |
| `ops-agents-enclii-cogs` | `janua.dev` | `enclii-cogs:read` | `ops-agents/enclii-cogs-client` → `secret/ops-agents` | none (owner decision) |
| `ops-agents-selva-cogs` | `selva-office` | `selva-cogs:read` | `ops-agents/selva-cogs-client` → `secret/ops-agents` | none (owner decision) |

`janua.dev` is switchyard-api's production `ENCLII_JANUA_AUDIENCE`, Janua's
global default audience, so for Enclii the org allow-list and the exact scope
isolate the MCP, not the audience (enclii#945, «Audience caveat»).

**Before the first run, in order:**

1. This registry is deployed: merging it redeploys switchyard-api with the
   new intake targets.
2. The Janua image that reserves the seven scopes (`dhanam-cogs:read`,
   `karafiel-cogs:read`, `converge-dash-cogs:read`, `pravara-cogs:read`,
   `nauta-cogs:read`, `enclii-cogs:read`, `selva-cogs:read`) in
   `apps/api/app/core/reserved_oauth_boundaries.py`, and lists these thirteen
   edges in `tests/unit/core/test_ecosystem_machine_edges_reserved.py`, is
   promoted. Until then any organization admin may register a client
   carrying them. Met since 2026-11-11: janua#781 reserves the seven and
   lists the thirteen edges, and production carries it from hotfix row 1
   (janua#789); on 2026-11-22 production's row 15 (janua#859) still ships
   `reserved_oauth_boundaries.py` with all seven.
3. The platform's MCP is deployed with its switch off.
4. For the `ops-agents-*` clients: the Vault policy is re-applied so
   Switchyard may write `secret/ops-agents`
   (`ASSERT_PATH=ops-agents bash scripts/apply-switchyard-vault-policy-remote.sh`).
   Without it the run reconciles the Janua client, rotates its secret and
   then 403s on the Vault merge. The path has been in the policy file since
   enclii#967 ([PhyndCRM native MCP reader](#phyndcrm-native-mcp-reader-2026-11-14));
   one re-apply serves both, and re-applying is harmless.

**Provision** one platform at a time, as its wave is enabled. Until a CLI
release embeds these entries, pass the registry from `origin/main`:

```bash
export ENCLII_API_ENDPOINT=https://api.enclii.dev
REG="$(mktemp)" && git -C <enclii checkout> fetch -q origin && git -C <enclii checkout> show origin/main:config/ecosystem-oidc-provision.yaml > "$REG"
enclii --profile admin secrets provision oidc --platform selva-dhanam-cogs --registry "$REG" --intake-profile default --json --reason "selva agent fleet to dhanam cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform ops-agents-dhanam-cogs --keychain --registry "$REG" --intake-profile default --json --reason "ops agents to dhanam cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform selva-karafiel-cogs --registry "$REG" --intake-profile default --json --reason "selva agent fleet to karafiel cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform ops-agents-karafiel-cogs --keychain --registry "$REG" --intake-profile default --json --reason "ops agents to karafiel cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform selva-converge-dash-cogs --registry "$REG" --intake-profile default --json --reason "selva agent fleet to converge-dash cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform ops-agents-converge-dash-cogs --registry "$REG" --intake-profile default --json --reason "ops agents to converge-dash cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform selva-pravara-cogs --registry "$REG" --intake-profile default --json --reason "selva agent fleet to pravara cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform ops-agents-pravara-cogs --registry "$REG" --intake-profile default --json --reason "ops agents to pravara cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform selva-nauta-cogs --registry "$REG" --intake-profile default --json --reason "selva agent fleet to nauta cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform ops-agents-nauta-cogs --registry "$REG" --intake-profile default --json --reason "ops agents to nauta cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform selva-enclii-cogs --registry "$REG" --intake-profile default --json --reason "selva agent fleet to enclii cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform ops-agents-enclii-cogs --registry "$REG" --intake-profile default --json --reason "ops agents to enclii cogs mcp (RFC 0051 M3)"
enclii --profile admin secrets provision oidc --platform ops-agents-selva-cogs --registry "$REG" --intake-profile default --json --reason "ops agents to selva cogs mcp (RFC 0051 M3)"
```

Each run prints `client_id=jnc_… created=true intake=int_…`. **Pin** each
printed id as `janua_client.client_id` of its platform in both registry copies
(`config/ecosystem-oidc-provision.yaml` and
`packages/cli/internal/ecosystemoidc/data/ecosystem-oidc-provision.yaml`), so
later runs reconcile the client instead of creating a twin, and use the same
id in the platform binding below.

**`--keychain` (the ops agents' reviewed pairs only).** Owner ruling
2026-11-22: the Karafiel and Dhanam pairs also go to the ops agents' macOS login
Keychain; owner ruling 2026-11-23 (wave 2) adds `ops-agents-converge-dash-cogs`,
`ops-agents-pravara-cogs`, `ops-agents-nauta-cogs` and
`ops-agents-phynd-crm-pipeline`. The conditional Enclii extension uses
`ops-agents-enclii-cogs` and the fixed `madfam-ops-agents-enclii-cogs` service.
This binding covers credential delivery. Enclii MCP activation still requires
reviewed client evidence and the separate [Waybill caller and enforcement
sequence](#waybill-service-key-2026-11-03). Each profile declares its
`local_delivery.macos_keychain` service. Run `enclii secrets provision oidc
--keychain` on that workstation in its logged-in user session. For Wave 2 the
CLI verifies the fixed company
reader, audience, read scope and intake mapping before it reaches Janua. The
CLI writes, reads back and deletes a throwaway item
(`<service>-preflight`) to prove the login Keychain is unlocked and writable;
a locked Keychain (for example from an SSH session: "User interaction is not
allowed") refuses the run with nothing changed. After the Vault intake succeeds, the CLI files
`client_id` and `client_secret` as generic passwords under the entry's fixed
`local_delivery.macos_keychain` service through `/usr/bin/security` on stdin, reads
each one back to compare, and adds `keychain_items` (names only) to the
result. No value is printed or passed as an argument. The flag is refused with
`--all`, with `--dry-run`, off macOS, and for any platform whose entry does not
declare `local_delivery.macos_keychain`; the registry itself refuses that
field on any other platform.

**If the Keychain write fails**, the command exits non-zero and says the Vault
intake succeeded (Vault holds the complete new pair) and what each Keychain
item holds now: `new value`, `different value` (for example an older one),
`absent` or `unknown`. With `--json` the result still prints, with
`keychain_state`. For Wave 2, keep the intake receipt for owner-managed
Keychain recovery. The earlier Karafiel and Dhanam pairs have this legacy
owner-run recovery procedure:

```bash
bash scripts/deliver-ops-agents-keychain.sh ops-agents-karafiel-cogs ops-agents-dhanam-cogs < ~/.config/madfam/vault-admin.token
```

It reads only those platforms' keys from `secret/ops-agents`, writes the same
Keychain items, reads them back, and prints item names and lengths only. Where
the token goes is fixed (it refuses `SSH_HOST`, `KCTL`, `VAULT_NS`, `VAULT_POD`
or `VAULT_ADDR` set to anything else) and printed before the token is read. The
same script restores the items on a new or wiped workstation. The other way
out, re-running the provision with `--rotate-secret --keychain`, rotates the
client secret.

**Bind, then switch on** (per platform, owner-run; agents never flip a
switch, M6, except where the owner amends it: on 2026-11-22 he let the agents
set `KARAFIEL_MCP_ENABLED` and `DHANAM_MCP_ENABLED` to `true` once the
ops-agents bindings exist, internal-devops
`decisions/2026-11-22-ops-agents-ecosystem-mcp-access.md`):

| Platform | Binding per client, after provisioning | Switch |
|---|---|---|
| Dhanam (dhanam#942) | `DHANAM_MCP_READ_CLIENTS` on dhanam-api gains `<client_id>@1a6233ef-185f-43ee-9181-e2591fbb2643` (comma-separated `client@org` list; blank or malformed binds no reader) | `DHANAM_MCP_ENABLED=true` |
| Karafiel (karafiel#356) | `SERVICE_CLIENT_RFC_BINDINGS` (JSON object) gains `"<client_id>": "<MADFAM's RFC>"`; the cost tools answer only when that RFC is `CFDI_EMISOR_RFC`. Before the bindings cutover the legacy pin applies | `KARAFIEL_MCP_ENABLED: "true"` (`infra/k8s/production/cfdi-config.yaml`) |
| converge-dash (converge-dash#42) | none: audience and scope are the whole gate | `DASH_MCP_ENABLED=true` (`api-deployment.yaml`) |
| Pravara MES (pravara-mes#69) | none: the tenant is the token's `tenant_id` (madfam-ecosystem), under RLS | `PRAVARA_MCP_ENABLED=true` |
| Nauta (nauta#360, nauta#400) | `NAUTA_MCP_READ_CLIENTS` includes each approved `<client_id>@<organization_id>` pair as a comma-separated list. The cockpit staff organization setting is independent. | `NAUTA_MCP_ENABLED=true` |
| Enclii (enclii#945) | `ENCLII_MCP_READ_CLIENTS` on switchyard-api includes `<client_id>@1a6233ef-185f-43ee-9181-e2591fbb2643` for each approved exact client. Review MCP and Waybill service-key readiness first. | `ENCLII_MCP_ENABLED=true` |
| Selva (selva-office#362) | none: the MCP requires `selva-cogs:read` and an `org_id` claim, and reads only the token's org (madfam-ecosystem) | `SELVA_MCP_ENABLED=true` |

**Delivery.** Selva's pairs are read by one dedicated ExternalSecret per pair
(`selva-<platform>-cogs-client`, namespace `selva`), because ESO syncs each
ExternalSecret all-or-nothing and the platforms arrive wave by wave. Those
ExternalSecrets, and the fleet's MCP client that uses the pairs, are a
selva-office change that does not exist yet; until it lands the intake reports
`external_secret_refreshed=false` and the pair sits in Vault unread. The ops
agents' pairs sit at `secret/ops-agents` with no ExternalSecret, because no
ops-agent runtime runs in the cluster. Owner ruling 2026-11-22: the ops agents
run on a macOS workstation, and the `ops-agents-karafiel-cogs` and
`ops-agents-dhanam-cogs` pairs go from `secret/ops-agents` to its login
Keychain, never through chat, a repository or a log: `--keychain` at
provision time, `scripts/deliver-ops-agents-keychain.sh` to recover. The other ops-agents
pairs wait for their own ruling.

### Voxa web session and API runtime (2026-10-04)

`voxa-secrets` is Voxa's onboarding Secret (written by `enclii onboard`, not by
ESO), so intake cannot reach it. Voxa's two remaining runtime secrets therefore
get dedicated, planned ExternalSecrets of their own in the voxa repo, one write
route per property. Production lands at `secret/voxa` (namespace `voxa`) and
staging at `secret/voxa-staging` (namespace `voxa-staging`); the values are
never shared between the two.

| Property | Targets | Written by | ExternalSecret | Env var |
|---|---|---|---|---|
| `auth_secret` | `voxa/web-session`, `voxa-staging/web-session` | `enclii secrets intake submit <target> --generate auth_secret` | `voxa-web-session` | `AUTH_SECRET` |
| `redis_url` | `voxa/api-runtime`, `voxa-staging/api-runtime` | operator, masked prompt | `voxa-api-runtime` | `REDIS_URL` |

`auth_secret` is Auth.js's own session secret (ruling R42), never the Janua
client secret. It is minted server-side (32 bytes, never returned), and
rotating it signs every user out. `redis_url` is the shared platform Redis with
its password and Voxa's own DB index: take the first free index ≥ 10 with
`redis-cli INFO keyspace` on the host (the telesia recipe), a different one for
staging than for production, and compose the URL on the host. It is typed at
the masked prompt; it is never generated and never pasted into chat. Until the
voxa repo ships each ExternalSecret, intake reports
`external_secret_refreshed: false`, which is expected: ESO reads the property on
its first sync.

Owner sequence, after the registry change is deployed (switchyard-api digest
bump) and from an up-to-date checkout:

```bash
cd ~/labspace/enclii && ASSERT_PATH=voxa-staging bash scripts/apply-switchyard-vault-policy-remote.sh < ~/.config/madfam/vault-admin.token
# expect: APPLIED_OK_asserted_path_present
enclii secrets intake submit voxa/web-session --generate auth_secret --reason "voxa web session secret (Auth.js AUTH_SECRET)"
enclii secrets intake submit voxa-staging/web-session --generate auth_secret --reason "voxa staging web session secret (Auth.js AUTH_SECRET)"
# Only when cross-pod co-editing is turned on; each prompts (masked) for the URL composed on the host:
enclii secrets intake submit voxa/api-runtime --reason "voxa co-editing redis (own DB index)"
enclii secrets intake submit voxa-staging/api-runtime --reason "voxa staging co-editing redis (own DB index)"
enclii secrets intake status int_<id>
```

### Shared Redis URL, submitted by a script (2026-12-23)

`scripts/submit-shared-redis-url.sh` files `redis_url` for any
`<app>/api-runtime` target (`avala`, `voxa`, `voxa-staging`, `zavlo`). It
composes the URL on the cluster host and pipes it into
`enclii secrets intake submit --stdin`: nobody types, sees or pastes it.

```bash
scripts/submit-shared-redis-url.sh avala/api-runtime --check   # read-only: which database number it would take
scripts/submit-shared-redis-url.sh avala/api-runtime           # submits it
```

- An app that already has a database number keeps it, so the same command
  refreshes the URL after the password changes. A new app takes the highest free
  number, 15 down to 1. A number counts as used when Redis holds keys in it or
  when a Secret in the cluster names it.
- It stops before submitting when Enclii does not know the target, Redis does not
  accept the password, or no number is free.
- It signs in with the `admin` CLI profile (`ENCLII_PROFILE` changes it).

Avala, in order: this target is deployed (switchyard-api digest bump), the script
runs, and only then the avala repo's `avala-api-runtime` ExternalSecret merges.
Before that merge, intake reports `external_secret_refreshed: false`, which is
expected.

### Cotiza web NextAuth secret (2026-10-11)

`cotiza.studio/api/auth/session` answered 500 `NO_SECRET`: the web pod had no
NextAuth secret. `digifab-quoting-secrets` is projected by this repo's
kubernetes-store ExternalSecret from `ecosystem-service-auth`, so intake cannot
reach it, and the value gets a dedicated ExternalSecret in the digifab-quoting
repo with one write route.

| Property in `secret/digifab-quoting` | Target | Written by | ExternalSecret | Env var |
|---|---|---|---|---|
| `nextauth_secret` | `digifab-quoting/web-session` | `enclii secrets intake submit digifab-quoting/web-session --generate nextauth_secret` | `digifab-quoting-web-session` | `NEXTAUTH_SECRET` |

It is minted server-side (32 bytes, never returned), never typed and never the
Janua client secret; rotating it signs every user out. The digifab-quoting
ExternalSecret has sync-wave -1, so ArgoCD waits for it before the Deployments
roll: merge it only after the intake has run, or it holds the whole
digifab-quoting sync.

Owner sequence, after the registry change is deployed (switchyard-api digest
bump) and from an up-to-date checkout:

```bash
cd ~/labspace/enclii && ASSERT_PATH=digifab-quoting bash scripts/apply-switchyard-vault-policy-remote.sh < ~/.config/madfam/vault-admin.token
# expect: APPLIED_OK_asserted_path_present
enclii secrets intake submit digifab-quoting/web-session --generate nextauth_secret --reason "cotiza web NextAuth secret"
enclii secrets intake status int_<id>
```

Until the digifab-quoting ExternalSecret exists, intake reports
`external_secret_refreshed: false`, which is expected: ESO reads the property on
its first sync.

### Cotiza web Janua login client (2026-10-13)

The Cotiza web app (`cotiza.studio`) signs in through NextAuth's Janua provider,
which reads `JANUA_CLIENT_ID` and `JANUA_CLIENT_SECRET`. Neither is in
`digifab-quoting-secrets`, and the ecosystem registry had no login client for
Cotiza. The platform `cotiza-web` declares the confidential client
`digifab-quoting-web` (audience `digifab-api`, which the Cotiza API accepts by
default; one callback, `https://cotiza.studio/api/auth/callback/janua`), and the
provisioner files the id and the secret into a dedicated ExternalSecret.

| Property in `secret/digifab-quoting` | Target | Written by | ExternalSecret | Env var |
|---|---|---|---|---|
| `janua_client_id` | `digifab-quoting/web-oidc` | `enclii secrets provision oidc --platform cotiza-web` | `digifab-quoting-web-oidc` | `JANUA_CLIENT_ID` |
| `janua_client_secret` | `digifab-quoting/web-oidc` | `enclii secrets provision oidc --platform cotiza-web` | `digifab-quoting-web-oidc` | `JANUA_CLIENT_SECRET` |

`NEXTAUTH_SECRET` stays on its own target and ExternalSecret
(`digifab-quoting/web-session`, above), so an unprovisioned client never holds
the session secret's sync. If Janua already has a row named
`digifab-quoting-web`, the run adopts it by name and reconciles its callback,
scopes and grants; its stored secret is not retrievable, so the run then needs
`--rotate-secret`.

Owner sequence, after the registry change is deployed (switchyard-api digest
bump). The Vault policy already covers `secret/digifab-quoting`:

```bash
export ENCLII_API_ENDPOINT=https://api.enclii.dev
# Creating or adopting a Janua client needs a Janua admin session (`--profile admin`).
# Until a CLI release embeds cotiza-web, pass the registry from a main checkout:
enclii --profile admin secrets provision oidc --platform cotiza-web \
  --registry config/ecosystem-oidc-provision.yaml \
  --reason "cotiza web sign-in" --dry-run
enclii --profile admin secrets provision oidc --platform cotiza-web \
  --registry config/ecosystem-oidc-provision.yaml \
  --reason "cotiza web sign-in"
# prints: ✓ cotiza-web client_id=jnc_… created=true intake=int_…
# "exists without retrievable secret": re-run with --rotate-secret --grace-hours 0
enclii secrets intake status int_<id>
```

Then pin the printed `jnc_…` id as `janua_client.client_id` for `cotiza-web`
(both copies) so later runs reconcile instead of creating a second client.
Until the digifab-quoting ExternalSecret exists, intake reports
`external_secret_refreshed: false`, which is expected.

### Forj web Janua login client (2026-11-16)

Forj (`forj.design`) signs in through its own Next.js route handlers,
`/auth/login` and `/auth/callback` (authorization code + PKCE S256, client
secret sent server-side), which read `JANUA_CLIENT_ID` and
`JANUA_CLIENT_SECRET` at runtime. No Janua client existed for them. The
platform `forj-web` declares the confidential client `forj-web` (audience
`forj`, which forj's API verifies; one callback,
`https://forj.design/auth/callback`), and the provisioner files the id and the
secret into a dedicated ExternalSecret.

| Property in `secret/forj` | Target | Written by | ExternalSecret | Env var |
|---|---|---|---|---|
| `janua_client_id` | `forj/web-oidc` | `enclii secrets provision oidc --platform forj-web` | `forj-web-oidc` | `JANUA_CLIENT_ID` |
| `janua_client_secret` | `forj/web-oidc` | `enclii secrets provision oidc --platform forj-web` | `forj-web-oidc` | `JANUA_CLIENT_SECRET` |

Not `forj-secrets` (the onboarding Secret, out of the intake's reach) and not
`forj-service-clients` (the Pravara intake pair), so an unprovisioned client
holds no other Secret's sync. The Vault writer policy already covers
`secret/forj`.

Owner sequence, after the registry change is deployed (the merge rebuilds
switchyard-api and pins its digest in `infra/k8s/production`) and the CLI
carries the platform (`make -C ~/labspace/enclii install-cli` from an
up-to-date `main`, or `--registry config/ecosystem-oidc-provision.yaml`):

```bash
export ENCLII_API_ENDPOINT=https://api.enclii.dev
# Creating a Janua client that lists madfam:silent_auth needs a Janua platform
# admin (`--profile admin`); the Vault intake needs the platform_admin operator.
enclii --profile admin secrets provision oidc --platform forj-web \
  --intake-profile default --reason "forj web sign-in" --dry-run
enclii --profile admin secrets provision oidc --platform forj-web \
  --intake-profile default --reason "forj web sign-in"
# prints: ✓ forj-web client_id=jnc_… created=true intake=int_…
enclii secrets intake status int_<id>
```

Then pin the printed `jnc_…` id as `janua_client.client_id` for `forj-web`
(both copies) so later runs reconcile instead of creating a second client.
Until forj's `forj-web-oidc` ExternalSecret exists, intake reports
`external_secret_refreshed: false`, which is expected. The web reads both
values at container start: restart `forj-web` once after the Secret first
syncs, and after any `--rotate-secret`.

### Alertmanager SMTP credential (2026-10-05)

Alertmanager's email fallback authenticates to the Gmail smarthost with
`smtp_auth_password_file` (`infra/k8s/production/monitoring/alertmanager.yaml`).
Until 2026-10-05 that file came from `alertmanager-smtp-secret`, a Secret
created by hand with `kubectl create secret` and mounted with `subPath`, so it
had no writer of record and a new password reached no peer until a restart.
On 2026-10-05 one peer had failed 942 of 948 email notifications and
`AlertmanagerEmailDeliveryFailing` had fired since 2026-10-03. Because
`CourierReceiverDown` routes to email only, a real Courier failure reached
nobody. The owner decided (internal-devops owner action 24, option A) to route
the credential through intake.

| Property in `secret/monitoring` | Target | Written by | ExternalSecret → Secret | File in the peers |
|---|---|---|---|---|
| `alertmanager_smtp_password` | `monitoring/alertmanager-smtp` | owner, masked prompt | `alertmanager-smtp` → `alertmanager-smtp` (key `smtp-password`) | `/etc/alertmanager/smtp/smtp-password` |

- **One copy.** `alertmanager_smtp_password` is the property the git-only
  `monitoring-secrets` ExternalSecret has always read; the new
  `alertmanager-smtp` ExternalSecret (synced by the `monitoring` Argo app)
  reads the same one. The submit merges this one property into
  `secret/monitoring`; the Grafana properties there are left as they are.
- **Never `--generate` it.** It is a Gmail app password, minted by Google for
  the sending account. A generated value is a password Gmail refuses (`535`).
  The API does not refuse `--generate` on this target, so the rule lives here
  and in the registry description.
- **No restart.** The Secret is a directory mount (`optional: true`), and
  Alertmanager v0.26.0 reads the password file on every send, so a submitted
  or rotated password is used within about a kubelet sync period. Nothing
  reloads or restarts.
- **Before the first submit** the ExternalSecret reports `SecretSyncedError`,
  the directory is empty, and every email fails with `could not read
  /etc/alertmanager/smtp/smtp-password`. Courier still pages
  `AlertmanagerEmailDeliveryFailing`.

Owner sequence, after the change is deployed (switchyard-api digest bump for
the registry, and the `monitoring` Argo sync that rolls the Alertmanager
peers), from an up-to-date checkout:

```bash
cd ~/labspace/enclii && git pull --ff-only
cd ~/labspace/enclii && ASSERT_PATH=monitoring bash scripts/apply-switchyard-vault-policy-remote.sh < ~/.config/madfam/vault-admin.token
# expect: APPLIED_OK_asserted_path_present
```

Mint a **new** app password for the sending account (Google Account →
Security → App passwords) and revoke the old one. Never paste it into chat.
Type the 16 characters at the masked prompt, without the spaces Google shows
between groups: Alertmanager sends the file's bytes as they are.

```bash
enclii secrets intake submit monitoring/alertmanager-smtp --reason "alertmanager smtp via intake (owner action 24, option A)"
# prompts (masked): Enter value for alertmanager_smtp_password
enclii secrets intake status int_<id>
# expect: external_secret_refreshed: true
```

Then verify read-only: `alertmanager_notifications_failed_total{integration="email"}`
stops rising on every peer, and `AlertmanagerEmailDeliveryFailing` resolves
(its window is `increase(...[15m]) > 0` for 10m, so allow about 15 minutes after
the first good send). Only after that, delete the retired hand-made Secret
`alertmanager-smtp-secret` in `monitoring`. Enclii has no command that deletes
an arbitrary namespace Secret, so this one step is break-glass `kubectl` over
the authorized tunnel. The legacy `alertmanager` Deployment in
`alertmanager.yaml` still names that Secret, but it is held at `replicas: 0` and
runs nothing.

Rotation is the same `intake submit` with a new app password. Never recreate
`alertmanager-smtp-secret`.

### Grafana admin credential (2026-10-17)

Grafana's built-in admin password came from `grafana-credentials`, a Secret
created by hand with `kubectl create secret`
(`infra/k8s/production/monitoring/grafana-credentials.yaml.template`). It had no
writer of record and no rotation path. It now goes through intake.

**Status: LIVE since 2026-10-18 (times UTC).** #779 merged 2026-10-17 23:32;
#804 let the rollout land at 02:16; the first submit synced the
ExternalSecret at 02:26, and after the restart the pod logged
`stored admin password set from Secret grafana-admin`, `/api/health` answered
200 and anonymous `/api/org`, `/api/admin/settings` and `/api/users` answered
401. The `monitoring` Argo app was Healthy again at 02:34.

| Property in `secret/monitoring` | Target | Written by | ExternalSecret → Secret | Read by |
|---|---|---|---|---|
| `grafana_admin_password` | `monitoring/grafana-admin` | Switchyard (`--generate`) or the owner at the masked prompt | `grafana-admin` → `grafana-admin` (key `admin-password`) | the `admin-password-sync` init container of `deployment/grafana` |

- **One copy.** `grafana_admin_password` is the property the git-only
  `monitoring-secrets` ExternalSecret has always named. That ExternalSecret is
  still not deployed, on purpose: ESO syncs all of its keys or none, so it would
  sit in `SecretSyncedError` until `grafana_smtp_password` existed too, and
  nothing mounts its Secret. The dedicated `grafana-admin` ExternalSecret
  (synced by the `monitoring` Argo app) reads the same property.
- **Why an init container.** Grafana reads `GF_SECURITY_ADMIN_PASSWORD` only
  when it creates its database, and the database persists on the
  `grafana-data` PVC. A new Secret value alone would never change the password
  anyone logs in with. At every pod start, `admin-password-sync` sets the
  stored admin password (user id 1) from `/etc/grafana-admin/admin-password`
  with `grafana-cli admin reset-admin-password --password-from-stdin`. The
  Secret is therefore authoritative: a password changed in the Grafana UI is
  reset at the next pod start.
- **Before the first submit** the ExternalSecret reports `SecretSyncedError`, the
  optional Secret volume is empty, and the init container exits 0 without
  touching the database. Grafana keeps the password it has.
- **Rollouts stop the old pod first.** `grafana-data` is ReadWriteOnce, so a
  new pod on another node cannot start while the old one holds it. The
  Deployment keeps `RollingUpdate` with `maxSurge: 0` and `maxUnavailable: 1`
  (#804): with one replica the old pod stops, the volume detaches, and the new
  pod attaches it, at the cost of a few minutes of Grafana downtime per
  rollout (about 4 minutes on 2026-10-18). Do **not** switch it to
  `type: Recreate`: the `monitoring` app applies server-side, the live object
  keeps its defaulted `rollingUpdate` block, and the API refuses the pair, so
  the sync never lands (#799). `tests/scripts/test_deployment_strategy_switch.py`
  fails on that edit.
- **If a submitted password fails to apply**, the init container exits non-zero.
  Because the old pod is already gone (above), Grafana is **down** until the
  value is fixed and the pod restarted; Argo shows the rollout stalled. Read
  the reason with
  `enclii ops pods logs <pod> -n monitoring --container admin-password-sync`.
- **`--generate` or typed.** Nothing outside Grafana holds this password, so
  `--generate grafana_admin_password` mints it (32 bytes, 43 base64url
  characters) and no operator handles it. The catch: a generated password is
  known only to Vault, so a person who needs the local admin login reads it
  from Vault break-glass. If the local admin is your daily Grafana login until
  Janua SSO is wired, type a password from your password manager at the masked
  prompt instead.

Owner sequence, after the change is deployed (switchyard-api digest bump for
the registry and the restart allowlist, and the `monitoring` Argo sync that
rolls Grafana once with the init container), from an up-to-date checkout. The
policy apply is the same one Alertmanager SMTP needed; re-running it is
harmless:

```bash
cd ~/labspace/enclii && git pull --ff-only
cd ~/labspace/enclii && ASSERT_PATH=monitoring bash scripts/apply-switchyard-vault-policy-remote.sh < ~/.config/madfam/vault-admin.token
# expect: APPLIED_OK_asserted_path_present
```

```bash
enclii secrets intake submit monitoring/grafana-admin --generate grafana_admin_password --reason "grafana admin credential via intake"
enclii secrets intake status int_<id>
# expect: external_secret_refreshed: true
enclii ops secrets external -n monitoring
# expect: grafana-admin Ready
enclii ops pods restart deployment/grafana -n monitoring
enclii ops pods restart deployment/grafana -n monitoring --expect-uid <reviewed-uid> \
  --apply --reason "apply the intake-submitted Grafana admin password"
```

`--expect-uid` on `ops pods restart` needs a CLI built from `main` at or after
#754 (2026-10-14); the last tagged release, `v1.0.0-alpha.14` (2026-10-01),
rejects the flag. With an older CLI, run the same apply without it (see
[ops pods restart](../cli/commands/ops.md#ops-pods-restart)).

Then verify read-only: `enclii ops pods logs <new-grafana-pod> -n monitoring --container admin-password-sync`
prints `stored admin password set from Secret grafana-admin`, and the pod is
Ready. After that, `grafana-credentials` is only read for Grafana's first-run
bootstrap of an empty database; retiring it is a follow-up change.

Rotation is the same `intake submit` followed by the same restart.

### Synthetic buyer identity (2026-10-14)

The scheduled `dhanam.essentials.pricing-to-boundary` check verifies Dhanam's
public pricing and registration in pre-session mode. The staging checkout
schedule is disabled. This procedure applies only to an approved restart of
the staging checkout journey, after its payment receipt has an approved
staging destination.

The staging S-Gate 1 buyer signs in as this dedicated identity and buys
Dhanam Essentials with Stripe test mode. Dhanam holds the Stripe keys. Its
synthetic-cancel endpoint cancels the identity's test subscription between
runs. The pre-session check uses its own journey ID and supplies no
checkout, webhook or entitlement evidence for S-Gate 1.

| Property in `secret/synthetics` | Target | Written by | ExternalSecret → Secret | Env in the runner |
|---|---|---|---|---|
| `dhanam_staging_synth_email` | `synthetics/dhanam-staging-checkout` | owner, masked prompt | `journeys-dhanam-staging-synthetic` → same name | `DHANAM_STAGING_SYNTH_EMAIL` |
| `dhanam_staging_synth_password` | same | same | same | `DHANAM_STAGING_SYNTH_PASSWORD` |

- **The identity.** A Janua account used for nothing else, with no MFA, that
  Dhanam staging accepts (staging trusts the same issuer as production). Its
  password is the one set on the account, so never `--generate` it.
- **Dhanam staging side.** The cancel endpoint answers 404 until Dhanam staging
  sets `SYNTHETIC_CANCEL_ENABLED=true` and lists this identity's Janua user id
  in `SYNTHETIC_ACCOUNT_IDS` (dhanam staging overlay; dhanam's own docs).
- **Order.** This target ships on its own, before the CronJob (enclii#751),
  so the identity is in Vault before the CronJob appears. Were the CronJob
  first, the ExternalSecret would report `SecretSyncedError`, its pods would
  fail with `CreateContainerConfigError`, and `SyntheticJourneysNotRunning`
  would fire 45 minutes after the CronJob appears.

Owner sequence, after the change is deployed (switchyard-api digest bump for
the registry), from an up-to-date checkout:

```bash
cd ~/labspace/enclii && git pull --ff-only
cd ~/labspace/enclii && ASSERT_PATH=synthetics bash scripts/apply-switchyard-vault-policy-remote.sh < ~/.config/madfam/vault-admin.token
# expect: APPLIED_OK_asserted_path_present
enclii secrets intake submit synthetics/dhanam-staging-checkout --reason "S-Gate 1 synthetic buyer identity (staging, Stripe test mode)"
# prompts (masked): dhanam_staging_synth_email, dhanam_staging_synth_password
enclii secrets intake status int_<id>
# expect: external_secret_refreshed: false until the CronJob change (and its
# ExternalSecret) is deployed; ESO then syncs the stored values on its own
```

Rotation is the same `intake submit` with the new values (both: the prompt
asks for every key of the target).

### Selva → Yantra4D edge (2026-10-08)

One more Janua `client_credentials` client, same mechanics as the digital-twins
edges above: `selva-yantra4d` (Janua client `selva-yantra4d`, audience
`yantra4d-api`, scope `yantra4d:render`, platform-admin: no organization, since
Yantra4D reads no tenant from machine tokens), filed at `selva/yantra4d-client`
→ `secret/selva` and delivered by the dedicated `selva-service-clients`
ExternalSecret in the `selva` namespace (selva-office
`infra/k8s/production/service-clients-external-secret.yaml`), which maps
`yantra4d_client_id` / `yantra4d_client_secret` to `SELVA_YANTRA4D_CLIENT_ID` /
`SELVA_YANTRA4D_CLIENT_SECRET` for the workers. The workers mint one-hour tokens
from the pair at `JANUA_ISSUER_URL` + `/api/v1/oauth/token` and reuse each until
60 seconds before it expires; with no pair they fall back to a static token and
fail closed without one. The staging overlay deletes the ExternalSecret, so the
production pair never reaches `selva-staging`.

Owner sequence, after the registry change is deployed (switchyard-api digest
bump) and from an up-to-date checkout:

```bash
cd ~/labspace/enclii && git pull --ff-only
cd ~/labspace/enclii && ASSERT_PATH=selva bash scripts/apply-switchyard-vault-policy-remote.sh < ~/.config/madfam/vault-admin.token
# expect: APPLIED_OK_asserted_path_present
make -C ~/labspace/enclii install-cli CLI_INSTALL_DIR=$HOME/.local/bin
enclii login --profile admin   # only if the admin session expired
enclii secrets provision oidc --profile admin --platform selva-yantra4d --dry-run --json --reason "selva phygital tools to yantra4d (yantra4d:render)"
enclii secrets provision oidc --profile admin --platform selva-yantra4d --json --reason "selva phygital tools to yantra4d (yantra4d:render)"
```

Then pin the printed `jnc_…` id as `janua_client.client_id` for `selva-yantra4d`
in both registry copies. Until selva-office ships `selva-service-clients`,
intake reports `external_secret_refreshed: false`, which is expected. Re-running
the provision command rotates the secret; the workers' Reloader annotation rolls
them onto the new value.

### Tezca → Avala webhook key (2027-01-02)

Tezca tells Avala when a federal law it follows is reformed. It signs each
message with one key that Avala's API verifies (`X-Tezca-Signature`). The key is
minted where it is verified, and Tezca reads the same Vault property through an
ExternalSecret of its own, so nobody copies or sees a value.

| Target | Property | Verifier ExternalSecret (force-synced) | Sender copy |
|---|---|---|---|
| `avala/tezca-webhook-secret` | `secret/avala` `tezca_webhook_secret` | `avala-tezca-webhook` (avala api) | `tezca-webhook-secrets` (namespace tezca) |

`secret/avala` is already in the `switchyard-secret-writer` policy, so no policy
re-apply is needed. Once the registry change is deployed (switchyard-api digest
bump):

```bash
enclii secrets intake submit avala/tezca-webhook-secret --generate tezca_webhook_secret --reason "key for tezca webhooks to avala"
```

**Mint first, project after.** An ExternalSecret whose property does not exist
reports an error, so both are merged once the key is in Vault. Until then intake
reports `external_secret_refreshed: false`, which is expected.

Nothing is sent or accepted yet at that point. Tezca also has to store the key
in its subscription (`subscribe_webhook`, a one-off job of `tezca-api` that
never prints it), and Avala's API has to restart, since it reads the key when it
starts. A rotation is the same three steps, and between them Avala refuses
Tezca's messages.

### Dhanam → Tezca purchase notices key (2027-01-02)

When someone buys a Tezca plan, Dhanam tells Tezca, which then raises the
buyer's API keys. Dhanam signs each notice with one key that only these two
hold (`X-Dhanam-Signature`). The key is minted where it is verified, and Dhanam
reads the same Vault property through an ExternalSecret of its own, so nobody
copies or sees a value.

| Target | Property | Verifier ExternalSecret (force-synced) | Signer copy |
|---|---|---|---|
| `tezca/dhanam-webhook-secret` | `secret/tezca` `dhanam_tezca_signing_secret` | `tezca-dhanam-signing` (tezca api) | `dhanam-tezca-signing` (namespace dhanam) |

`secret/tezca` is new in the `switchyard-secret-writer` policy. **Apply the
policy first**, or the intake answers 403 on the Vault merge. Once the registry
change is deployed (switchyard-api digest bump), from an up-to-date checkout:

```bash
ASSERT_PATH=tezca bash scripts/apply-switchyard-vault-policy-remote.sh < ~/.config/madfam/vault-admin.token
```

```bash
enclii secrets intake submit tezca/dhanam-webhook-secret --generate dhanam_tezca_signing_secret --reason "key for dhanam purchase notices to tezca"
```

**Mint first, project after.** An ExternalSecret whose property does not exist
reports an error, so the two are merged once the key is in Vault. Until then
intake reports `external_secret_refreshed: false`, which is expected.

Both ExternalSecrets live in the repository of the product that reads them,
where Argo CD syncs them. The key does not go into
`infra/k8s/base/external-secrets/vault-secrets/tezca-secrets.yaml`: Argo CD does
not sync that file, and one missing property would stop every other secret of
Tezca's API from refreshing.

Tezca's API answers 500 while it has no key, and it reads the key when it
starts. Minting it sells nothing: Dhanam sends nothing until its own settings
name Tezca. After a rotation Tezca refuses the notices until both APIs have
restarted.

### Dhanam ↔ Karafiel webhook keys (2026-10-14)

Owner ruling: the webhooks between Dhanam and Karafiel use one dedicated HMAC
key per direction, sent with a signed timestamp (`X-Dhanam-Timestamp` +
`X-Dhanam-Signature-V2`) and a 5-minute replay window. Each key is minted where
it is verified; the signer reads the same Vault property through its own
read-only ExternalSecret, so nobody copies a value.

| Direction | Target | Property | Verifier ExternalSecret (force-synced) | Signer copy |
|---|---|---|---|---|
| Dhanam → Karafiel | `karafiel/dhanam-webhook-secret` | `secret/karafiel` `dhanam_karafiel_signing_secret` | `karafiel-dhanam-signing` (karafiel api) | `dhanam-secrets-karafiel-signing` (dhanam api) |
| Karafiel → Dhanam | `dhanam/karafiel-callback-secret` | `secret/dhanam` `karafiel_dhanam_signing_secret` | `dhanam-secrets-karafiel-callback` (dhanam api) | `karafiel-dhanam-callback-signing` (karafiel worker) |

Both Vault paths are already in the `switchyard-secret-writer` policy, so no
policy re-apply is needed. Owner sequence, after the registry change is
deployed (switchyard-api digest bump) and from an up-to-date checkout:

```bash
cd ~/labspace/enclii && git pull --ff-only
make -C ~/labspace/enclii install-cli CLI_INSTALL_DIR=$HOME/.local/bin
enclii secrets intake submit karafiel/dhanam-webhook-secret --generate dhanam_karafiel_signing_secret --reason "dhanam to karafiel webhook key"
enclii secrets intake submit dhanam/karafiel-callback-secret --generate karafiel_dhanam_signing_secret --reason "karafiel to dhanam callback key"
enclii secrets intake status int_<id>
```

Both values are minted server-side (32 bytes, never returned). Until the dhanam
and karafiel ExternalSecrets exist, intake reports
`external_secret_refreshed: false`, which is expected. The signer copies follow
on their 15-minute refresh; the sync order does not matter, because both
verifiers keep accepting the previous signature until their cutover flag is
turned off in the dhanam and karafiel repos. Do not rotate either key after
that flip without a deploy window: both sides read the new value only when
their pods restart.

### Physical-census readers (2026-12-19)

internal-devops RFC 0105 PHC-8 (owner ruling 2026-12-19): the ops agents read
totals and dates of three physical classes, never a row. Pravara's count tool
needs nothing new (`ops-agents-pravara-cogs`). The other two:

| Platform | Audience | Scope | Target | Reader |
|---|---|---|---|---|
| `ops-agents-dhanam-cogs` (existing) | `dhanam-api` | adds `dhanam:equipment-read` | unchanged | the ops agents' macOS Keychain |
| `ops-agents-kalya-premises` (new) | `kalya` | `kalya:premises_read` | `ops-agents/kalya-premises-client` → `secret/ops-agents` `kalya_premises_client_id` / `_secret` | the ops agents' macOS Keychain |

Both scopes sit in namespaces Janua reserves whole (`dhanam:`, `kalya:`), so only
a platform admin can put them on a client. Pravara's tool answers to the scope
`pravara-cogs:read`, so `selva-pravara-cogs` reads it too.

**Run on 2026-12-20, on the owner's word:** both commands below, and Pravara's pair
delivered to the same Keychain (`--platform ops-agents-pravara-cogs --keychain
--rotate-secret`). Each platform's count tool then answered a signed-in call. The
Kalya client's id is pinned, so a later run accepts only that client. Keep
`kalya:premises_read` its only scope.

The scopes come from the registry the CLI reads, not from the deployed API, so
pass the one on `origin/main` until a CLI release embeds it. A registry from
before enclii#1117 no longer matches the Dhanam client, and the run is refused. A
CLI built before enclii#1117 refuses the current registry, because it does not
know Kalya's Keychain entry. Run one platform at a time: the pairs share one
Vault object.

```bash
REG="$(mktemp)" && git -C <enclii checkout> fetch -q origin && git -C <enclii checkout> show origin/main:config/ecosystem-oidc-provision.yaml > "$REG"
```

```bash
enclii --profile admin secrets provision oidc --platform ops-agents-dhanam-cogs --keychain --rotate-secret --registry "$REG" --intake-profile default --json --reason "ops agents read the equipment totals (RFC 0105 PHC-8)"
```

The first run reported `allowed_scopes` as reconciled. A later run renews the
secret and reports no reconciled field.

```bash
enclii --profile admin secrets provision oidc --platform ops-agents-kalya-premises --keychain --registry "$REG" --intake-profile default --json --reason "ops agents read the premises totals (RFC 0105 PHC-8)"
```

This was the first run; it printed the `jnc_…` id now pinned in both registry
copies. Run again as written, it stops because the client already exists. To
renew the pair, add `--rotate-secret`.

### CEQ brand kits sync client (2026-12-24)

internal-devops RFC 0110, DL-4 (phase L3): a machine keeps MADFAM's own brand
kits in CEQ in step with the brand register. **Declared, not provisioned.** It is
the first ops-agents client that writes; every other one reads.

| Platform | Audience | Scope | Target | Reader |
|---|---|---|---|---|
| `ops-agents-ceq-brand-kits` (new) | `ceq-api` | `ceq:brand-kit-sync` | `ops-agents/ceq-brand-kits-client` → `secret/ops-agents` `ceq_brand_kits_client_id` / `_secret` | the ops agents' macOS Keychain (`madfam-ops-agents-ceq-brand-kits`) |

The scope opens one route, `POST /v1/brand-kits/sync` (ceq#119), which writes only
to the tenant CEQ's own configuration names and refuses a token of any other
organisation. It has one colon because Janua reserves the `ceq:` namespace whole
in the shape `<namespace>:<role>`, so only a platform admin can put it on a
client. Keep it this client's only scope.

**Order.** Provision only once ceq#119 is live. The client then writes nothing
until CEQ sets `BRAND_KIT_SYNC_ENABLED=true`, lists the new `jnc_…` id in
`BRAND_KIT_SYNC_CLIENT_IDS` and names MADFAM's organisation
(`1a6233ef-185f-43ee-9181-e2591fbb2643`) in `BRAND_KIT_SYNC_TENANT_ORG_ID`.

A CLI built before this entry refuses the registry that holds it
(«local_delivery is reserved for reviewed ops-agents clients»), so install one
from `origin/main` first, from a checkout of this repository on `main`:

```bash
make install-cli CLI_INSTALL_DIR=$HOME/.local/bin
```

```bash
enclii --profile admin secrets provision oidc --platform ops-agents-ceq-brand-kits --keychain --intake-profile default --json --reason "ops agents keep madfam's brand kits in ceq in step with the register (rfc 0110 dl-4)"
```

The first run prints the new `jnc_…` id: pin it in both registry copies and use
the same id in `BRAND_KIT_SYNC_CLIENT_IDS`. The sender is internal-devops
`scripts/sync-brand-kits-to-ceq.py`, which reads the pair from that Keychain
entry with `--keychain`.

### PhyndCRM native MCP reader (2026-11-14)

One `client_credentials` client for PhyndCRM's read-only `POST /mcp`
(phynd-crm#131; RFC 0051 M3; owner ruling V2: the ops agents only, Selva gets no
client until it has a concrete need). Audience `phynd-crm`, scope `phynd-crm-pipeline:read`, org-bound to
`madfam-ecosystem`. Same layout as the COGS MCP consumers (enclii#946).

| Platform | Target | Property | ExternalSecret | Reader |
|---|---|---|---|---|
| `ops-agents-phynd-crm-pipeline` | `ops-agents/phynd-crm-pipeline-client` | `secret/ops-agents` `phynd_crm_pipeline_client_id` / `_secret` | none | none in the cluster; the pair is held in Vault until the owner decides how the ops agents receive it |

Until a reader exists, intake reports `external_secret_refreshed: false`, which
is expected.

**Before the first run, in order:**

1. The Janua image that reserves `phynd-crm-pipeline:read` (janua#799,
   `reserved_oauth_boundaries.py`) is promoted. Before that, Janua refuses the
   scope.
2. This registry is deployed (the merge rebuilds switchyard-api and pins its
   digest in `infra/k8s/production`), and the CLI carries the platform
   (`make -C ~/labspace/enclii install-cli` from an up-to-date `main`, or
   `--registry config/ecosystem-oidc-provision.yaml`).
3. `secret/ops-agents` is a new path
   in the writer policy. Re-apply it first, or the run rotates the Janua secret
   and then 403s on the Vault merge:

   ```bash
   ASSERT_PATH=ops-agents scripts/apply-switchyard-vault-policy-remote.sh
   ```

```bash
enclii --profile admin secrets provision oidc --platform ops-agents-phynd-crm-pipeline --intake-profile default --json --reason "ops agents read the CRM pipeline over MCP"
```

Each first run creates the client and prints its `jnc_…` id. Pin it in both
registry copies, then list it in phynd-crm's `PHYND_CRM_MCP_READ_CLIENTS`
(`<jnc_id>@1a6233ef-185f-43ee-9181-e2591fbb2643`). A provisioned client reads
nothing until it is listed there and `PHYND_CRM_MCP_ENABLED` is `true`; both
are the owner's switches on the phynd-crm web deployment (phynd-crm
`docs/NATIVE_MCP.md`).

### Tulana → Dhanam COGS MCP reader (2026-11-17)

One `client_credentials` client for Tulana's API to read Dhanam's native COGS
MCP (`POST /mcp` on Dhanam's API, tool `cogs_sku_floors`), the measured cost
per offer for Tulana's internal catalogue (tulana#151, dhanam#1002). Read only:
one edge, one client, one scope. Confidential, no redirect URIs, org-bound to
`madfam-ecosystem` (`1a6233ef-185f-43ee-9181-e2591fbb2643`). Never widen it
into a writer: `dhanam-cogs:read` never reaches `cogs_submit_cost_events`.

| Platform id | Audience | Scope | Target → Vault path | ExternalSecret | Consumer env |
|---|---|---|---|---|---|
| `tulana-dhanam-cogs` | `dhanam-api` | `dhanam-cogs:read`, `dhanam-brands:read`, `dhanam-brands:propose` (since 2026-12-12) | `tulana/dhanam-cogs-client` → `secret/tulana` | `tulana-dhanam-cogs-client` (namespace `tulana`, parked outside tulana's kustomization until provisioned) | `DHANAM_COGS_CLIENT_ID` / `_SECRET`, ignored until `TULANA_LEDGER_COSTS_ENABLED=true` |

The pair has its own ExternalSecret, not `tulana-secrets`: ESO syncs each
ExternalSecret all-or-nothing, so an unprovisioned pair never freezes tulana's
other secrets. Until tulana applies it, intake reports
`external_secret_refreshed=false`, which is expected.

**Before the first run, in order:**

1. This registry is deployed: merging it redeploys switchyard-api with the
   new intake target. The Vault policy needs no change (`secret/tulana` is
   already writable).
2. The Janua image that reserves `dhanam-cogs:read`
   (`apps/api/app/core/reserved_oauth_boundaries.py`) is promoted, and lists
   `tulana-dhanam-cogs` among the machine edges in
   `tests/unit/core/test_ecosystem_machine_edges_reserved.py`.
3. Dhanam's MCP is deployed with its switch off.

```bash
enclii --profile admin secrets provision oidc --platform tulana-dhanam-cogs --intake-profile default --json --reason "tulana internal catalogue reads dhanam cogs sku floors"
```

Until a CLI release embeds this entry, pass the registry from `origin/main`:
`REG="$(mktemp)" && git -C <enclii checkout> fetch -q origin && git -C <enclii checkout> show origin/main:config/ecosystem-oidc-provision.yaml > "$REG"`,
then add `--registry "$REG"`. The first run creates the client and prints its
`jnc_…` id. Pin it in both registry copies, then (owner-run):

1. `DHANAM_MCP_READ_CLIENTS` on dhanam-api gains
   `<client_id>@1a6233ef-185f-43ee-9181-e2591fbb2643`; a provisioned client
   reads nothing until it is listed there and `DHANAM_MCP_ENABLED=true`.
2. tulana adds `dhanam-cogs-external-secret.yaml` to its kustomization and
   confirms the ExternalSecret reports `SecretSynced`.
3. tulana sets `TULANA_LEDGER_COSTS_ENABLED` to `"true"`.

**Brand scopes (2026-12-12, RFC 0083 L1c).** The same client also holds
`dhanam-brands:read` (`POST /v1/brands/resolve`, `GET /v1/brands/shared-hosts`)
and `dhanam-brands:propose` (`POST /v1/brands/candidates`, which stores only a
company's own domain and display name), so Tulana can resolve companies
against Dhanam's brand directory and propose the ones it does not find. Still
never a COGS writer. Re-run the provision command above only after the Janua
image that reserves both brand scopes is promoted; the reconcile updates the
existing client's scopes in place.

### Nauta → COGS MCP readers for MADFAM's Lean Canvas (2026-12-07)

Three `client_credentials` clients for Nauta's API (nauta-web) to read
MADFAM's own figures from three native COGS MCPs (`POST /mcp` on each API) for
the revenue and cost boxes of MADFAM's Lean Canvas on `erp.madfam.io`
(RFC 0081 phase C2). Nauta shows these figures only on MADFAM's own workspace,
and there only to the members LC-6 admits (RFC 0081 §3.7). Read only: one
client per scope, each exactly its platform's `<platform>-cogs:read`.
Confidential, no redirect URIs, org-bound to `madfam-ecosystem`
(`1a6233ef-185f-43ee-9181-e2591fbb2643`).

| Platform id | Audience | Scope | Target → Vault path | ExternalSecret (namespace `nauta`, planned) | Serving-side admission |
|---|---|---|---|---|---|
| `nauta-dhanam-cogs` | `dhanam-api` | `dhanam-cogs:read` | `nauta/dhanam-cogs-client` → `secret/nauta` | `nauta-dhanam-cogs` | `<client_id>@<org_id>` in `DHANAM_MCP_READ_CLIENTS` on dhanam-api |
| `nauta-karafiel-cogs` | `karafiel-api` | `karafiel-cogs:read` | `nauta/karafiel-cogs-client` → `secret/nauta` | `nauta-karafiel-cogs` | legacy `LEGAL_SERVICE_RFC` pin until the `SERVICE_CLIENT_RFC_BINDINGS` cutover, then this client's binding to MADFAM's RFC |
| `nauta-converge-dash-cogs` | `converge-dash` | `converge-dash-cogs:read` | `nauta/converge-dash-cogs-client` → `secret/nauta` | `nauta-converge-dash-cogs` | audience + scope only (no client list), behind `DASH_MCP_ENABLED` |

Each pair has its own ExternalSecret, never `nauta-web-secrets`: ESO syncs
each ExternalSecret all-or-nothing, so an unprovisioned pair never takes down
the web pod's other keys. Until nauta applies them, intake reports
`external_secret_refreshed=false`, which is expected.

**Before the first run:** this registry is deployed (merging it redeploys
switchyard-api with the new intake targets; `secret/nauta` is already
writable), and each serving MCP is deployed. The three scopes are already
reserved in Janua (`COGS_READ_SCOPES` in
`apps/api/app/core/reserved_oauth_boundaries.py`).

```bash
enclii --profile admin secrets provision oidc --platform nauta-dhanam-cogs --intake-profile default --reason "nauta reads madfam dhanam cogs figures for its own lean canvas (rfc 0081 c2)"
```

```bash
enclii --profile admin secrets provision oidc --platform nauta-karafiel-cogs --intake-profile default --reason "nauta reads madfam karafiel cogs figures for its own lean canvas (rfc 0081 c2)"
```

```bash
enclii --profile admin secrets provision oidc --platform nauta-converge-dash-cogs --intake-profile default --reason "nauta reads madfam converge-dash figures for its own lean canvas (rfc 0081 c2)"
```

Until a CLI release embeds these entries, run a CLI built from `origin/main`
(`go build -o <dir>/enclii ./cmd/enclii` in `packages/cli`). Passing
`--registry` to an older CLI is not enough: its validator refuses newer
entries of the same file (on 2026-12-07 a 2026-11-24 build stopped at
`ops-agents-converge-dash-cogs`: «local_delivery is reserved for reviewed
ops-agents clients»), before any Janua or Vault change.

**Provisioned 2026-12-07** (all three intakes `ready`) and pinned in both
registry copies: `nauta-dhanam-cogs` = `jnc_dxqTGnZOniHzjLfeH9PqV0v5uQc7lQ-i`,
`nauta-karafiel-cogs` = `jnc_gjTMvQ6ctk8hEfJQfAOYMPtX_CyGY2xf`,
`nauta-converge-dash-cogs` = `jnc_yZEzeyl7Ago_qGuUBYHReaAf7S4aOUt-`. Then:

1. Dhanam: `DHANAM_MCP_READ_CLIENTS` on dhanam-api gains
   `jnc_dxqTGnZOniHzjLfeH9PqV0v5uQc7lQ-i@1a6233ef-185f-43ee-9181-e2591fbb2643`.
2. Karafiel: once `SERVICE_CLIENT_RFC_BINDINGS` is set, it binds the
   `nauta-karafiel-cogs` client id to MADFAM's RFC; until then the legacy pin
   applies.
3. converge-dash: nothing to list; `DASH_MCP_ENABLED` must be `true`.
4. nauta adds the three ExternalSecrets, each as an optional `envFrom` on the
   web Deployment, and confirms each reports `SecretSynced`.

### Nauta → converge-dash estate census reader (2026-12-15)

One `client_credentials` client for Nauta's web app to read converge-dash's
estate census (`GET /api/v1/estate/census` and `/api/v1/estate/census/:repo`,
contract `estate.census.v1`) for the «Patrimonio de código» view on
`erp.madfam.io` (RFC 0094 phase P4). Nauta reads the census only from
Converge (ruling PC-6). The census names every madfam-org repository, private
and client ones included, so Nauta shows it only on MADFAM's own workspace,
to MADFAM staff (RFC 0094 §5, PC-8). Read only: exactly
`converge-dash-estate:read`, never `converge-dash-cogs:read`. Confidential, no
redirect URIs, org-bound to `madfam-ecosystem`
(`1a6233ef-185f-43ee-9181-e2591fbb2643`).

| Platform id | Audience | Scope | Target → Vault path | ExternalSecret (namespace `nauta`, planned) | Serving-side admission |
|---|---|---|---|---|---|
| `nauta-converge-dash-estate` | `converge-dash` | `converge-dash-estate:read` | `nauta/converge-dash-estate-client` → `secret/nauta` | `nauta-converge-dash-estate` | audience + scope only (no client list, converge-dash#55 `decideEstateAccess`), behind `CONVERGE_ESTATE_ENABLED` |

Like the COGS readers above, the pair has its own ExternalSecret, never
`nauta-web-secrets`, and intake reports `external_secret_refreshed=false`
until nauta applies it.

**Before the first run, in order:**

1. Janua reserves `converge-dash-estate:read` and deploys. Today Janua
   reserves the audience `converge-dash` but not this scope: its namespace
   `converge-dash-estate` is not in `RESERVED_SCOPE_NAMESPACES` and the scope
   is in no reserved set (`apps/api/app/core/reserved_oauth_boundaries.py`).
   Janua's doctrine reserves and deploys a new machine scope before any client
   carrying it is provisioned.
2. This registry is deployed (merging it redeploys switchyard-api with the new
   intake target; `secret/nauta` is already writable).

```bash
enclii --profile admin secrets provision oidc --platform nauta-converge-dash-estate --intake-profile default --reason "nauta reads the madfam estate census from converge-dash (rfc 0094 p4)"
```

Until a CLI release embeds this entry, run a CLI built from `origin/main`, as
in the section above. The first run creates the client and prints its `jnc_…`
id. Then:

1. Pin the id in both registry copies and in
   `registry_nauta_converge_dash_estate_test.go`.
2. converge-dash: nothing to list; `CONVERGE_ESTATE_ENABLED` must be `true`.
3. nauta adds the ExternalSecret `nauta-converge-dash-estate` as an optional
   `envFrom` on the web Deployment and confirms it reports `SecretSynced`.

### Remediation wave: phynd-crm edge, crawler caller keys, Dhanam metering key (2026-11-09)

Three verifier-owned credentials. Each is minted or filed where it is
verified, and every reader takes the same Vault property cross-path through
its own ExternalSecret.

| Mechanism | Target | Property | Verifier ExternalSecret (force-synced) | Readers |
|---|---|---|---|---|
| nauta → phynd-crm machine edge (`nauta-phynd-crm`, audience `phynd-crm`, scope `phynd-crm-engagements:read`, org-bound to `madfam-ecosystem`) | `nauta/phynd-crm-oauth` | `secret/nauta` `phynd_crm_oauth_client_id` / `_secret` | `nauta-phynd-crm-oauth` (nauta) | nauta only; phynd-crm verifies the Janua token, not this pair |
| madfam-crawler per-caller keys | `madfam-crawler/api-key-<caller>` | `secret/madfam-crawler` `api_key_<caller>` | `madfam-crawler-caller-key-<caller>` (crawler-api, `CALLER_KEY_<CALLER>`) | each caller's own ExternalSecret |
| Dhanam credit-metering key (DHC-07) | `dhanam/billing-webhook-secret` | `secret/dhanam` `billing_webhook_secret` | `dhanam-billing-webhook` (dhanam api, `BILLING_WEBHOOK_SECRET_NEXT` first) | `karafiel-dhanam-credit-signing` (karafiel, `DHANAM_CREDIT_WEBHOOK_SECRET`) |
| Dhanam referral reward key (added 2026-11-10) | `dhanam/referral-webhook-secret` | `secret/dhanam/referral` `referral_webhook_secret` | `dhanam-referral-webhook` (dhanam api, `REFERRAL_WEBHOOK_SECRET`; until it is set the guard falls back to the metering key) | none wired yet |

Every verifier-side and reader-side ExternalSecret above is **spec only** in its
own repo until its property exists, so until then intake reports
`external_secret_refreshed: false`, which is expected.

**Before the first run, in order:**

1. This registry is deployed: the merge rebuilds switchyard-api and pins its
   digest in `infra/k8s/production`.
2. The operator re-applies the writer policy for the new path:
   `ASSERT_PATH=madfam-crawler scripts/apply-switchyard-vault-policy-remote.sh`.
   `secret/nauta` and `secret/dhanam` are already writable.
3. For `nauta-phynd-crm` only: the Janua image that reserves `phynd-crm` and
   `phynd-crm-engagements:read` (`reserved_oauth_boundaries.py`) is promoted.
   The provision run also needs a CLI whose embedded OIDC registry carries
   the edge (`make -C ~/labspace/enclii install-cli` from an up-to-date `main`),
   or `--registry config/ecosystem-oidc-provision.yaml`.

```bash
enclii --profile admin secrets provision oidc --platform nauta-phynd-crm --intake-profile default --json --reason "nauta to phynd-crm CRM reads"
enclii secrets intake submit madfam-crawler/api-key-forgesight --generate api_key_forgesight --reason "madfam-crawler per-caller key"
# … the same for fortuna, tulana, rondelio, avala, tezca, one caller at a time
enclii secrets intake submit dhanam/billing-webhook-secret --generate billing_webhook_secret --reason "DHC-07 credit metering key"
enclii secrets intake submit dhanam/referral-webhook-secret --generate referral_webhook_secret --reason "Dhanam referral reward key"
```

Pin the printed `jnc_…` id of `nauta-phynd-crm` in both registry copies. Run
each Dhanam submit **once**: a re-run rotates the key, and Dhanam and Karafiel
read the new value only when their pods restart. The referral key lives on its
own sub-path `secret/dhanam/referral`, which the existing
`secret/data/dhanam/*` policy block already covers. Submit it before Dhanam
wires `REFERRAL_WEBHOOK_SECRET`; the moment that variable is set, a sender
still signing with the metering key is rejected, so the sender must switch
first. The caller-side moves (wire
each ExternalSecret, restart, retire the legacy `API_KEYS` entry) are in
madfam-crawler `docs/CALLER_KEYS.md`.

### Dhanam brand fetcher (2026-12-12)

RFC 0083 L1b (provider logos). Dhanam's `dhanam-brand-fetcher` job presents a
bearer token to Dhanam's internal brand-fetcher routes; the API keeps only the
token's sha256. Intake cannot store a value together with its hash, so both
are supplied from one local step and filed to two targets. A third target
holds the cluster's own public ranges, which the job refuses on top of its
built-in list. All three are supplied-only (`--generate` is refused).

| Target | Property | ExternalSecret (force-synced) | Reader |
|---|---|---|---|
| `dhanam/brand-fetcher-token` | `secret/dhanam` `brand_fetcher_token` | `dhanam-brand-fetcher-secrets` | the fetcher job, `BRAND_FETCHER_TOKEN` |
| `dhanam/brand-fetcher-token-sha256` | `secret/dhanam` `brand_fetcher_token_sha256` | `dhanam-secrets-brand-fetcher` (merges into `dhanam-secrets`) | dhanam api, `BRAND_FETCHER_TOKEN_SHA256` |
| `dhanam/brand-fetcher-extra-refused-cidrs` | `secret/dhanam` `brand_fetcher_extra_refused_cidrs` | `dhanam-brand-fetcher-secrets` | the fetcher job, `BRAND_FETCHER_EXTRA_REFUSED_CIDRS` |

Both ExternalSecrets are spec only in the dhanam repo until these properties
exist, so the first submits report `external_secret_refreshed: false`, which
is expected. The exact commands (token and hash made in one `umask 077` temp
directory and never printed; the ranges file built from the private node
record) are in the dhanam repo, `infra/k8s/brands/README.md` steps 2 and 3.
`secret/dhanam` is already writable. A new token means submitting BOTH token
targets again from one new local step; the API and the job read the new
values only when their pods restart.

### ForgeSight brand directory client

The confidential `forgesight-dhanam-brands` client uses only `client_credentials`
for `dhanam-api` and is bound to the MADFAM organisation. The reserved scope
`dhanam-brands:read` covers company lookups and the shared-host list.
`dhanam-brands:propose` permits candidate submissions that can create entries in
the global directory. An organisation claim alone cannot restrict that directory.

1. Review `enclii secrets provision oidc --platform forgesight-dhanam-brands --dry-run`
   with a CLI and Switchyard build that include this registration. A dry run
   validates the local plan only.
2. An authorised owner must apply and verify the writer policy separately before
   provisioning. The intake reads and merges a single KV v2 document at
   `secret/data/forgesight-dhanam-brands`. It needs read, create and update there.
   Keep the shared application document, child paths and metadata outside this grant.
3. Use only the reviewed Enclii Janua provisioner for this client. Keep both values
   in managed custody. Do not manually submit, generate or copy them to a workstation.
   Review the issued public client identifier separately before pinning it.
4. Keep projection and both consumers off until the dedicated reader has been
   verified, both properties exist, and the consumer maps them from this exact
   document to `forgesight-dhanam-brands-credentials` in namespace `forgesight`.
   Consumer changes and activation require their own owner review.
5. Before any directory call, require the exact machine subject on an allowlist
   and its explicit mapping to the MADFAM organisation. Before showing marks,
   verify MADFAM staff membership on every request and deny unknown, other-tenant,
   non-staff, anonymous and machine viewers. Keep the job and embeds off if any
   check, scoped source approval or required terms review is outstanding.

### ForgeSight brand pilot

This target creates custody only. Keep marks and directory jobs off. An
authorised owner must independently approve one MADFAM organisation mapping,
one current human staff member, one eligible existing supplier owned by that
ForgeSight organisation and the expected Janua machine binding. Check the
exact source identity and eligibility in the authoritative private systems.
Names, email domains and administrative roles cannot establish these
relationships. Check the independently reviewed public client pin against the
active Janua organisation assignment and approved brand scopes. Derive the
expected binding from that review. Never copy it from the credential target or
from a running workload. Intake checks the format and agreement between the
two Janua organisation fields. Only the owner can attest that the client is
active and approved.

| Masked operator field and eventual environment key | KV v2 property | Required input |
|---|---|---|
| `FORGESIGHT_BRANDS_ORG_MAP` | `forgesight_brands_org_map` | Janua organisation UUID, a colon, then ForgeSight organisation UUID |
| `FORGESIGHT_BRANDS_VENDOR_IDS` | `forgesight_brands_vendor_ids` | One approved local supplier UUID |
| `FORGESIGHT_BRANDS_STAFF_IDS` | `forgesight_brands_staff_ids` | One approved human Janua subject UUID |
| `FORGESIGHT_BRANDS_MACHINE_BINDING` | `forgesight_brands_machine_binding` | Approved public client identifier, a colon, then the same Janua organisation UUID as in the first field |

1. Confirm every serving Switchyard replica advertises
   `forgesight/brand-pilot` as initialization-only with all four keys and
   generation disabled. The owner must separately approve and verify a
   create-only grant on `secret/data/forgesight-brand-pilot`. The writer needs
   no read, update, list, metadata or child access on this path.
2. Use the existing managed Enclii intake with its hidden terminal prompts.
   Use only the fixed reason `ForgeSight brand pilot initialization`. Enter
   all four fields in one submission. Use canonical lowercase, hyphenated,
   nonzero UUIDs without spaces or lists. Keep the case of the client
   identifier. It must have the reviewed pin format, `jnc_` followed by 8 to
   56 ASCII letters, digits, underscores or hyphens. Never put identifiers in
   arguments, files, tickets, chat, logs or examples. Keep machine credentials
   in the separate directory client target. No generation, activation flags or
   extra fields.
3. Expect one conditional create (CAS zero), version 1, status `initialized`,
   four key names and no refresh request. Any existing document, conflict,
   refused write or uncertain receipt requires owner inspection. Do not retry,
   merge, delete or rotate. Generic CLI readiness wording refers only to
   intake.
4. The planned ExternalSecret `forgesight-brand-pilot` in namespace
   `forgesight` must map each property explicitly from
   `secret/forgesight-brand-pilot`. Reader policy, projection, migration,
   terms, tenant and staff isolation, supplier eligibility, live verification
   and activation each remain separate gates. Project the approved binding,
   organisation mapping and supplier ID to both consumers. Keep staff
   membership confined to the API. Verify the dedicated machine client and its
   approved organisation before any request. If the pilot changes or
   eligibility lapses, switch marks and jobs off first and require a reviewed
   replacement.

### phynd-crm lead-intake key (2026-11-15)

Three services sign the lead events they send to phynd-crm's
`POST /api/webhooks/lead-intake` with one shared HMAC key, and phynd-crm
verifies it. All four must hold the **same** value; a mismatch makes every
delivery from that sender fail verification.

| Role | Target | Property | ExternalSecret (namespace) | Env var | Restart |
|---|---|---|---|---|---|
| verifier | `phynd-crm/lead-intake` | `secret/phynd-crm` `lead_intake_secret` | `phynd-crm-lead-intake` (`phynd-crm`) | `PHYND_CRM_LEAD_INTAKE_SECRET` | `deployment/phynd-crm-web` |
| sender (Kalya) | `kalya/phynd-crm-lead-intake` | `secret/kalya` `phynd_crm_lead_intake_secret` | `kalya-phynd-crm-lead-intake` (`kalya`) | `PHYND_CRM_LEAD_INTAKE_SECRET` | `deployment/kalya-web` |
| sender (madfam-site) | `madfam-site/phynd-crm-lead-intake` | `secret/madfam-site` `phynd_crm_lead_intake_secret` | `madfam-site-phynd-crm-lead-intake` (`madfam-site`) | `PHYND_CRM_LEAD_INTAKE_SECRET` | `deployment/madfam-web` |
| sender (Cotiza) | `digifab-quoting/phynd-crm-lead-intake` | `secret/digifab-quoting` `phynd_crm_lead_intake_secret` | `digifab-quoting-phynd-crm-lead-intake` (`digifab-quoting`) | `PHYNDCRM_LEAD_INTAKE_SECRET` | `deployment/digifab-quoting-api` |

No person holds the value. The four targets form the shared group
`phynd-crm/lead-intake-hmac`: one command makes Switchyard mint 32 random bytes
(hex, 64 characters) and write them to all four, verifier first, each with a
Vault compare-and-set. A member refuses a single-target `submit`, generated or
supplied, so the copies cannot drift. Each target has its own ExternalSecret, so
a property not yet in Vault never parks a Secret a running service already
reads. All four paths are already in the writer policy; no policy re-apply is
needed.

**Order.** The command does not need the ExternalSecrets to exist: it writes
Vault first and treats a missing ExternalSecret as "not refreshed"
(`external_secret_refreshed: false`), which is not an error. So: (1) merge and
deploy this registry change (switchyard-api digest bump) and a CLI built from
it; (2) run the command; (3) merge each service's ExternalSecret manifest,
which syncs on creation because the property already exists; (4) restart.

```bash
make -C ~/labspace/enclii install-cli CLI_INSTALL_DIR=$HOME/.local/bin
enclii secrets intake group phynd-crm/lead-intake-hmac --reason "phynd-crm lead-intake HMAC key"
# prints each member: written | unchanged | failed | not_attempted; exit 0 only when all four hold the value
enclii secrets intake status int_<id>
```

- **A member failed** (exit nonzero, `status: partial`): fix the cause and
  re-run the same command. It keeps the value already written and completes
  the rest. Re-running a complete group writes nothing.
- **Rotation** is explicit: add `--rotate`. It writes a new value to all four.
  If a rotation is interrupted, the members hold different values; a plain run
  then refuses (409, nothing written) and only `--rotate` converges them.
  Deliveries signed with the old value fail between the verifier's restart and
  each sender's.

**Restart every service after its Secret syncs:** each reads the key from its
environment at container start, so a running pod keeps the old value (or none).
Check `enclii ops secrets external -n <namespace>` until the ExternalSecret is
Ready, then restart phynd-crm first and the senders after it (deployments in
the table). `enclii ops pods restart` reaches only namespaces in
`ENCLII_OPS_RESTART_NAMESPACES`; today that covers `digifab-quoting` and not
`phynd-crm`, `kalya` or `madfam-site`, so restart those through their own
redeploy until the allowlist gains them (an Enclii adapter gap):

```bash
enclii ops pods restart deployment/digifab-quoting-api -n digifab-quoting
enclii ops pods restart deployment/digifab-quoting-api -n digifab-quoting --expect-uid <reviewed-uid> \
  --apply --reason "pick up the phynd-crm lead-intake key"
```

Add targets via PR to the registry — do not hardcode paths in runbooks. A new
`vault_path` also needs its block in `scripts/provision-switchyard-vault-writer.sh`;
`scripts/check-intake-policy-parity.sh` fails CI if you forget, because the
failure otherwise surfaces days later as an opaque `500: failed to write to Vault`.

Merging the policy block is only half of it: the running Vault changes when an
operator re-applies the policy with
`POLICY_ONLY=1 scripts/provision-switchyard-vault-writer.sh` (Vault admin token,
in-cluster against `vault-0`). A path in git but not re-applied 403s exactly like
a path that was never added. See
[Vault Operations](./VAULT_OPERATIONS.md#switchyard-vault-writer-secret-intake--vault-backfill).

Not every policy path is written only by intake. `secret/kalya` has intake
targets (`kalya/internal-api-key`, `kalya/phynd-crm-lead-intake`), and
`enclii secrets provision kalya-feed` also reads
`secret/kalya:internal_api_key` to authorize minting the feed token before
writing the client portal's Vault path and `secret/nauta`. The parity check scans
switchyard-api Go sources too, so a provisioner's Vault literal cannot drift out
of the policy either.

### Waybill service key (2026-11-03)

Every caller presents this key to Waybill on `/internal` and `/api/v1`. Waybill
verifies it, so `secret/enclii:waybill_internal_api_key` is the only copy and
each consumer reads it through its own ExternalSecret:

| Reader | ExternalSecret → Secret (key) | Env var |
|---|---|---|
| waybill | `enclii/waybill-internal-api-key` → `enclii-secrets` (`waybill-internal-api-key`, Merge) | `INTERNAL_API_KEY` |
| switchyard-api | same | `ENCLII_WAYBILL_INTERNAL_API_KEY` |
| Roundhouse worker | same | `WAYBILL_API_KEY` |
| Weighbridge | `monitoring/weighbridge-waybill-key` (`WAYBILL_INTERNAL_API_KEY`) | `WEIGHBRIDGE_WAYBILL_API_KEY` |

Release the intake registry first. The candidate ExternalSecret YAML stays
outside the production Kustomization. Read the live registry to confirm that
it lists the target, and confirm that the projection is still absent. Do not
submit while the projection is held.

After the owner approves custody, review the projection's inclusion as a
separate GitOps change. If the Vault property already exists, its first
successful reconcile can update the shared target Secret. Verify whether the
projection now exists and review its redacted status before authorizing any
generation. An authorized Enclii platform administrator with platform
operator authority submits the first key once the owner approves that step.
Confirm that every Switchyard replica is running the initialization-only
release and that intake target discovery returns `initialization_only: true`
for this target. Use the matching CLI. Keep the redacted intake receipt and
poll its status on uncertainty. An expired receipt does not authorize a retry.

The CLI sends only the target, reason and `waybill_initialize: true` to the
existing intake endpoint. An older replica rejects this request because both
generic inputs are absent. An upgraded replica rejects supplied values and
generic generation for this target. The decision to authorize first use
remains with the owner. The server checks the dedicated ExternalSecret binding
before attempting one conditional Vault initialization. A missing or changed
projection blocks the preflight. An existing property or concurrent change
returns a conflict. An uncertain outcome requires a custody review. Rotation
is outside this operation.

The receipt reports `initialized` for a successful Vault write. A true
`external_secret_refreshed` indicates that the version-checked refresh request
was accepted. A false result requires an independent status check. Neither
result proves delivery. Never resubmit to request a refresh.

```bash
enclii secrets intake submit enclii/waybill-internal-api-key \
  --generate waybill_internal_api_key \
  --reason "waybill service key"
```

Intake requests reconciliation of the dedicated `enclii` ExternalSecret.
Wait for its redacted status to show `Ready=True` and `SecretSynced` before
releasing the caller changes. Updating the shared `enclii-secrets` Secret can
trigger Reloader for existing consumers.

Let the regular caller releases start Switchyard and the Roundhouse worker
with the key present. After Weighbridge switches to the same Vault property,
wait for its ExternalSecret to reconcile and its pod to start with the
projection. Confirm both through Enclii. This sequence needs no manual restart
or namespace-wide refresh.

Enable Waybill enforcement only after all three callers have loaded the key
and their usage and metering checks pass.

### Money Moves corporate status

The `money-moves-karafiel` machine client has one scope,
`karafiel:money-moves-read`, on `karafiel-api`. Its organization binding and
Karafiel's separate client binding are both required. Browser sign-in and
consent to read individual accounts use separate public clients.

Check scope holders before provisioning. From the reviewed Enclii checkout,
inspect the local plan. This command makes no changes.

```sh
enclii --profile admin secrets provision oidc --platform money-moves-karafiel \
  --registry config/ecosystem-oidc-provision.yaml --dry-run \
  --reason "Review corporate status client"
```

The writer needs the exact Money Moves KV path in live Vault. A green
policy parity check proves the checked-in policy only. A Vault operator must
apply the reviewed writer policy in policy-only mode and confirm the live
path with `ASSERT_PATH=money-moves` per the Vault operations guide. Stop
before issuing a client if that confirmation is missing. No writer token
rotation is required.

After Switchyard serves the target and the operator has approved the plan,
run a separate live provision with the same reviewed registry and the approved
audit reason. Omitting `--dry-run` applies the change. Janua issues the pair. Enclii
files it at `money-moves/karafiel-client` in `secret/money-moves` with keys
`karafiel_client_id` and `karafiel_client_secret`. The dedicated
`money-moves-karafiel` ExternalSecret projects only these keys. Keep both
read switches off until the public client ID is pinned, the tenant binding
is reviewed and Enclii confirms the projection. On an uncertain creation
outcome, inspect the public metadata before any retry.

## Server-side generation

For a shared internal key that **no human needs to read** — a smoke-gate key, a
service-to-service token — do not generate it yourself and paste it. Ask
Switchyard to mint it:

```bash
enclii secrets intake submit <client-portal>/internal-api-key \
  --generate internal_api_key \
  --reason "client portal smoke gate bootstrap"
```

The value is drawn from `crypto/rand` inside Switchyard (32 bytes, unpadded
base64url), merged into Vault on the same path as a supplied value, and **never
returned by any endpoint** — not by submit, not by status, not in logs. The
intake record names the key in `keys_generated` and the ESO annotation records
`enclii.dev/secret-intake-source: generated`; the value exists only in Vault.

For generic generated keys, rotation is a re-run of the same command, with no
scrollback, clipboard, or password manager to clean up. The
[typed Janua staging profiles](ISOLATED_TRAINING_CUSTODY.md#typed-janua-staging-initialization)
are initialization-only, generate complete matched groups in their consumer
formats, and refuse existing custody atomically instead of rotating it.

Mix generated and supplied keys on one target when only some values are secrets
nobody should see:

```bash
enclii secrets intake submit symbiosis-hcm/<portal>-absence-feed \
  --generate <portal>_absence_feed_key \
  --reason "HCM absence feed bootstrap"
# prompts (masked) for <portal>_absence_feed_url only
```

One value that several targets must hold identically (one service verifies a
key, others sign with it) is a **shared group**: `enclii secrets intake group
<group>` mints it once and writes it to every member; see the
[CLI reference](../cli/commands/secrets.md#group-one-value-for-several-targets)
and [phynd-crm lead-intake key](#phynd-crm-lead-intake-key-2026-11-15).

A key cannot be both generated and supplied — that is a `400`, not a silent
preference for one of them. `--generate` rejects any key the target does not
declare. Entropy defaults to 32 bytes and can be raised per target with a
`generate: {bytes: N}` block in the registry (16–128).
Targets with `generate: {disabled: true}` accept supplied values only; they
refuse `--generate`. A fixed `generate.profile` selects typed initialization
instead of generic unpadded base64url and cannot override the entropy policy.

### Panal enrollment data

The Panal targets accept only reviewed supplied values. Nauta's binding
is an array of `{clientId,moduleSlug,januaOrganizationId}` records. Client IDs
and organization/module pairs must be unique. The supported modules are
Karafiel, Dhanam, and Avala. An empty array removes all publisher bindings.

Each app has two targets, a pilot and a client pair, written separately:

| App | Pilot target (one key) | Client target (one complete pair) |
|-----|------------------------|-----------------------------------|
| Karafiel | `karafiel/nauta-panal-pilot` | `karafiel/nauta-panal-client` |
| Avala | `avala/nauta-panal-pilot` | `avala/nauta-panal-client` |
| Dhanam | `dhanam/nauta-panal-pilot` | `dhanam/nauta-panal-client` |

The Karafiel pilot records `{rfc,janua_organization_id,client_id,recipients}`
for one reviewed taxpayer and up to ten distinct subjects. Dhanam records an
exact space, organization and reviewed user/subject pairs. Avala records an
exact organization, client ID and reviewed subjects. A pilot target refuses the
pair and any extra key; a client target refuses a pilot, a half pair, a
malformed id or secret and any extra key. Intake checks structure. The app
owners verify that tenant, client and recipients correspond to current grants.

Avala and Dhanam keep one ExternalSecret for both halves (`avala-nauta-panal`,
`dhanam-nauta-panal`): the two writes land in the same Vault path, because
intake MERGES properties into the path (`MergeSecretData`), and the consumer
reads all three properties from it. Because the halves are separate writes,
intake cannot compare Avala's pilot `client_id` with the filed pair; Avala's
publisher refuses to run when they differ. Wire or sync a consumer's
ExternalSecret only after both halves are present: an ExternalSecret whose
Vault property is missing syncs zero keys and goes Degraded.

The publisher requires a confidential Janua `client_credentials` client with
audience `nauta-api`, the exact `nauta-plinth-alerts:publish` grant, and the
approved organization in its authorization record. The existing OIDC schema
supports a reviewed fixed `organization_id`. The `--organization-id` override
is for ordinary authorization-code profiles. The intake targets do not create
OAuth clients or establish their organization, audience, or grant.

The client pairs are minted by the provisioner, never typed: the OIDC registry
declares `karafiel-nauta-panal`, `avala-nauta-panal` and `dhanam-nauta-panal`
(org-bound to madfam-ecosystem, scope `nauta-plinth-alerts:publish` only). The
scope is reserved in Janua, so the admin session must be a Janua platform
admin. Order of operations (full commands in
[`enclii secrets provision oidc`](../cli/commands/secrets.md#panal-publisher-clients)):

1. `enclii --profile admin secrets provision oidc scope-holders --scope nauta-plinth-alerts:publish --json`
   must exit `0` (no undeclared holder) before anything is registered.
2. Per platform, one at a time: `--dry-run`, then the run with
   `--intake-profile default`, then the audit again (the new client must be
   counted as `declared`).
3. Pin each printed `jnc_…` id in both registry copies in a follow-up PR.
4. Submit the owner-attested pilot bindings and Nauta's
   `nauta/erp-notification-producers` through the intake separately; wire each
   consumer ExternalSecret only after both halves are in Vault.

### After intake: ESO → reloader

Vault is written; the running pods are not. The rest of the chain is:

1. **Switchyard** annotates the target's ExternalSecret with `force-sync`, so
   External Secrets Operator re-reads Vault. Check `external_secret_refreshed`
   in the intake status — `false` means the annotation was skipped (no
   `external_secret` in the registry, or the name does not resolve) and ESO will
   only pick the value up on its own refresh interval.
2. **ESO** projects the Vault properties into the Kubernetes Secret. Remember it
   is all-or-nothing per ExternalSecret: one `property:` it cannot find syncs
   **zero** keys.
3. **Reloader** restarts the workloads that mount the Secret, so the new value
   reaches the process environment.

Until step 3 lands, the pods still hold the previous value.

## Operator flow

**One-shot (recommended):**

```bash
VAULT_TOKEN_FILE=/path/to/vault-admin.token \
VAST_API_KEY_FILE=/path/to/vast.api.key \
  ./scripts/finish-line-secret-intake.sh
```

Or step-by-step:

```bash
export ENCLII_API_ENDPOINT=https://api.enclii.dev
enclii login   # admin@madfam.io — single Janua SSO session
enclii secrets provision oidc --platform dhanam --reason "post-rebuild oidc"
# Optional: auto-generates session-auth + intakes OIDC trio to Vault
enclii secrets intake status int_<id>
```

Manual per-key intake (when a provider secret is not Janua-derived):

```bash
enclii secrets intake targets
enclii secrets intake submit ceq/vast-api-key --reason "orchestrator bootstrap"
# masked prompt, or --value-file / --stdin (KEY=VALUE lines)
enclii secrets intake status int_<id>
```

Tell agents only the `intake_id` — never the secret value.

## API (admin role)

| Method | Path | Notes |
|--------|------|-------|
| `GET` | `/v1/secrets/intake/targets` | Public-safe target and shared-group metadata |
| `POST` | `/v1/secrets/intake` | Write-only; body has values once, or `generate: ["key"]` for server-side minting |
| `POST` | `/v1/secrets/intake/groups` | `{"group","reason","rotate"}`: one generated value to every member of a shared group; 200 complete, 207 partial, 409 members out of step |
| `GET` | `/v1/secrets/intake/:id` | Status/metadata only |

Errors: `503 vault_writer_disabled` (no `vault-credentials`), `404 unknown_target`,
`400 invalid_values`, `400 invalid_generate` (key not declared by the target, or
listed both in `values` and `generate`).

## Agent flow

1. Request operator run intake for a registry target.
2. Poll `enclii secrets intake status <id>` or `GET /v1/secrets/intake/:id`.
3. Run downstream ops (ESO sync, bootstrap scripts) — never request the value.

## Related

- [Secrets Management](../infrastructure/SECRETS_MANAGEMENT.md)
- [Vault Operations](./VAULT_OPERATIONS.md)
- [CLI: secrets intake](../cli/commands/secrets.md#enclii-secrets-intake)
- Private bridge gaps: `internal-devops/runbooks/2026-06-15-vault-bridge-gaps.md`

## Nauta international receiving instructions

For Nauta P-2, the owner supplies the approved instructions at an interactive
masked prompt, after verifying this target is available. Use a generic reason.

```bash
enclii secrets intake submit nauta/international-bank-details --reason "Nauta P-2 custody"
```

Enter one line of JSON following Nauta’s `packages/services/src/bank-details.ts`
international schema. Intake also rejects duplicate fields and inputs above
32 KiB. Do not put details into command arguments, reasons, logs, tickets or
source control. The checks validate structure only. The owner verifies the
receiving account and routing independently.

An accepted receipt means custody only. Retain its ID privately. Generation is
disabled. This target requests no ExternalSecret refresh. Showing instructions
in the portal or worker needs a separate approved Nauta projection. Do not
enable notices or switch a client on the strength of this receipt.

## Karafiel PAC test-mode key (2026-12-01)

Target `karafiel/pac-test-key` writes one property, `pac_api_key_test`, into
`secret/karafiel`. It is the invoicing provider's **test-mode** key: the
provider uses one address for live and test, and the key alone decides, so a
test-mode key cannot issue a real invoice.

- **Supplied, never generated.** The provider issues the key; `--generate` is
  refused for this target.
- **Not projected.** No ExternalSecret reads this property, so no pod holds it.
  The only reader is Karafiel's out-of-cluster test-stamp probe (karafiel
  `docs/runbooks/pac-test-stamp.md`), which takes the key on standard input and
  refuses to run with anything but a test-mode key.
- **The live key is not an intake target** and this entry must not be copied to
  make it one (pinned by `TestKarafielPacTestKeyTarget`).

```bash
enclii secrets intake submit karafiel/pac-test-key --reason "PAC test-mode key for the test-stamp probe"
```

The command asks for the value at a masked prompt. The intake write is a merge:
the other `secret/karafiel` properties are untouched.

## Selva provider credit grants (2026-12-05)

Target `selva/provider-grants` writes one property, `provider_grants_json`, into
`secret/selva`. It holds the grant declarations for Selva's metered inference
providers as one JSON document: amounts and dates, no key material. The
document's format is Selva's contract (selva-office
`docs/PROVIDER_CREDIT_GRANTS.md`); Enclii carries it without reading it.

- **Supplied, never generated.** The operator declares the grants; `--generate`
  is refused for this target (pinned by `TestSelvaProviderGrantsTarget`).
- **Its own ExternalSecret.** `selva-provider-grants` (namespace `selva`,
  selva-office `infra/k8s/production/provider-grants-external-secret.yaml`)
  reads this property and nothing else. Intake asks it to refresh right after
  the write; `external_secret_refreshed` in the intake status says whether
  that request landed. If it did not, the document arrives at the
  ExternalSecret's next scheduled sync.
- **The document is replaced whole.** The intake write is a merge on the path,
  so the other `secret/selva` properties are untouched, but the property takes
  exactly what was submitted. Submit every grant that should stay declared,
  not only the new one.
- **Intake sets the property; it does not remove it.** An empty value is
  refused. Removing the property (Selva's fail-closed switch) is not an intake
  operation.

```bash
enclii secrets intake submit selva/provider-grants --value-file <FILE> --reason "<why>"
```

`<FILE>` holds a single line, `provider_grants_json=` followed by the whole
document on that same line: the file is read as `KEY=VALUE` lines, so a
document spread over several lines is refused. Keep the file outside any
repository. The reason is recorded on the intake and as an annotation on the
ExternalSecret; write it without amounts.
