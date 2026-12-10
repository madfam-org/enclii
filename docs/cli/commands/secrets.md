# enclii secrets

Last Updated: 2026-11-22

Manage service secrets and environment variables.

## Synopsis

```bash
enclii secrets <subcommand> [flags]
```

**Aliases:** `secret`, `env`

## Description

The `secrets` command manages secrets and environment variables for your services, plus operator-only surfaces (`intake`, `sync`, `rotate`, `vault-backfill`) for Vault/ESO operations. Secrets are encrypted at rest and masked in API responses. Regular environment variables are visible but can be promoted to secrets with the `--secret` flag.

The command reads `service.yaml` (or a custom spec file via `--file`) to resolve the target project and service for per-service commands. Operator subcommands (`intake`, `sync`, `rotate`, `vault-backfill`) call Switchyard directly.

## Subcommands

| Subcommand | Scope | Description |
|------------|-------|-------------|
| `set`, `list`, `get`, `delete` | Per-service | Service env vars via `service.yaml` |
| `intake` | Platform | Chat-safe Vault intake ([details below](#enclii-secrets-intake)) |
| `provision oidc` | Platform | Auto-provision Janua OIDC + Vault intake ([details below](#enclii-secrets-provision-oidc)) |
| `provision oidc jwt-bearer` | Platform | Plan or apply a jwt-bearer client and its public key; no secret, no intake ([details below](#jwt-bearer-a-client-with-no-secret)) |
| `provision kalya-feed` | Platform | Server-side kalya standing-feed credential ([details below](#enclii-secrets-provision-kalya-feed)) |
| `sync`, `rotate`, `vault-backfill` | Platform | Audited ESO/Vault ops via Switchyard |

### `set`

Set one or more secrets or environment variables.

```bash
enclii secrets set KEY=VALUE [KEY2=VALUE2 ...] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--secret`, `-s` | bool | `false` | Mark as secret (encrypted at rest, masked in responses) |
| `--env`, `-e` | string | | Target environment (default: all environments) |
| `--file`, `-f` | string | `service.yaml` | Path to service.yaml specification file |

### `list`

List all secrets and environment variables for a service.

```bash
enclii secrets list [flags]
```

**Aliases:** `ls`

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--env`, `-e` | string | | Filter by environment |
| `--file`, `-f` | string | `service.yaml` | Path to service.yaml specification file |
| `--all`, `-a` | bool | `false` | Show all metadata (environment, last updated) |
| `--json` | bool | `false` | Emit machine-readable JSON instead of a table |
| `--reveal` | bool | `false` | Reveal secret values via the audit-logged reveal endpoint (one call per secret) |

### `get`

Get a specific secret or environment variable by key.

```bash
enclii secrets get KEY [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--file`, `-f` | string | `service.yaml` | Path to service.yaml specification file |
| `--reveal` | bool | `false` | Reveal secret value (logged for audit) |

### `delete`

Delete one or more secrets or environment variables.

```bash
enclii secrets delete KEY [KEY2 ...] [flags]
```

**Aliases:** `rm`, `remove`

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--file`, `-f` | string | `service.yaml` | Path to service.yaml specification file |
| `--force` | bool | `false` | Skip confirmation prompt |

## Examples

### Set a Secret

```bash
enclii secrets set API_KEY=sk-live-abc123 --secret
```

**Output:**
```
Set API_KEY (secret)
Run 'enclii deploy' to apply changes to your running service
```

### Set a Regular Environment Variable

```bash
enclii secrets set DEBUG=true LOG_LEVEL=info
```

**Output:**
```
Set 2 variables
Run 'enclii deploy' to apply changes to your running service
```

### Set a Secret for a Specific Environment

```bash
enclii secrets set DATABASE_URL=postgres://user:pass@db:5432/mydb --secret --env production
```

### List All Variables

```bash
enclii secrets list
```

**Output:**
```
KEY            VALUE                    SECRET
API_KEY        ****                     [locked]
DEBUG          true
LOG_LEVEL      info
DATABASE_URL   ****                     [locked]
```

### List with Full Metadata

```bash
enclii secrets list --all --env production
```

**Output:**
```
KEY            VALUE   SECRET   ENVIRONMENT   UPDATED
API_KEY        ****    [locked] production    2026-03-15 09:30
DATABASE_URL   ****    [locked] production    2026-03-14 14:22
```

### Get a Specific Variable

```bash
enclii secrets get API_KEY
```

**Output:**
```
API_KEY=****
Use --reveal to see the actual value
```

### Reveal a Secret Value

```bash
enclii secrets get API_KEY --reveal
```

**Output:**
```
API_KEY=sk-live-abc123
Secret revealed - this action has been logged
```

### Delete a Variable

```bash
enclii secrets delete API_KEY
```

**Output:**
```
About to delete: API_KEY
Continue? [y/N]: y
Deleted API_KEY
Run 'enclii deploy' to apply changes to your running service
```

### Delete Multiple Variables Without Confirmation

```bash
enclii secrets delete API_KEY DATABASE_URL --force
```

### Use a Custom Spec File

```bash
enclii secrets list --file ./deploy/enclii.yaml
```

## Security

- Secrets are encrypted at rest in the control plane database.
- Secret values are masked (`****`) in all API responses and CLI output by default.
- Revealing a secret value via `--reveal` is recorded in the audit log.
- Secrets are injected into containers as environment variables at deploy time.
- Never commit secrets to version control. Use `enclii secrets set --secret` instead.

## Exit Codes

| Code | Meaning |
|------|---------|
| `0` | Operation successful |
| `1` | Any error: invalid arguments or flags (for example a malformed `KEY=VALUE`), a missing spec file, API errors (including `403 Forbidden`), or an expired/invalid API token |
| `2` | `provision oidc scope-holders` only: the audit completed and found at least one Janua client holding the scope that the registry does not declare; review it before registering anything |

## See Also

- [`enclii deploy`](./deploy.md) - Deploy to apply secret changes
- [`enclii ps`](./ps.md) - Check service status
- [`enclii onboard`](./onboard.md) - Onboard a service with initial secrets
- [Service Spec Reference](../../reference/service-spec.md) - Service configuration format

## `enclii secrets sync`

Refresh an ExternalSecret through Enclii's audited operator layer instead of using routine `kubectl` annotations.

```bash
enclii secrets sync forgesight-secrets --namespace forgesight
enclii secrets sync forgesight-secrets --namespace forgesight --apply --reason "provider path populated"
```

Without `--apply`, the command requests a dry-run plan. With `--apply`, `--reason` is required.

`secrets sync` is the same operation as `enclii ops secrets sync` (and
`ops secrets refresh`). It merge-patches only the ExternalSecret's annotations
(`force-sync` and `enclii.dev/*` audit keys); it never reads or writes a secret
value and never changes the ExternalSecret `spec`. So it re-reads Vault for the
keys the **live** object already maps, but it does not deploy a merged manifest
change under `infra/k8s/base/external-secrets/vault-secrets/` — those files are
not synced by ArgoCD. Adding a key there needs a live patch first; see
[Procedure: changing a git-only ExternalSecret](../../infrastructure/EXTERNAL_SECRETS.md#procedure-changing-a-git-only-externalsecret-until-539).
Pods that take the Secret as env vars pick up new values only after they
restart: roll the consumer with `enclii ops pods restart deployment/<name>`
([ops.md](./ops.md#ops-pods-restart)).

`sync`, `rotate`, and `vault-backfill` share the operation-contract flags: `--apply`, `--reason`, `--idempotency-key` (retry key for safe repeats), `--json`, `--namespace`/`-n`, `--project`, and `--service`. `rotate` adds `--provider-version`; `vault-backfill` adds `--vault-path` and `--external-secret`.

## `enclii secrets rotate`

Request an ExternalSecret rotation cutover through the Enclii operation contract.

```bash
enclii secrets rotate npm-madfam-token --namespace npm-registry
enclii secrets rotate janua-jwt-signing-key --namespace janua --apply --reason "new provider version staged" --provider-version 2026-06-02T00:00Z
enclii secrets rotate janua-jwt-signing-key --project janua --json
```

Without `--apply`, the command requests a dry-run plan. With `--apply`, `--reason` is required. The server patches rotation metadata and `force-sync` after the backing provider value/version has already been staged; it does not write secret values or revoke old provider values.

## `enclii secrets vault-backfill`

Backfill a Vault KV v2 path from an existing Kubernetes Secret through Enclii's audited operator layer.

```bash
enclii secrets vault-backfill enclii-secrets --namespace enclii --vault-path secret/enclii
enclii secrets vault-backfill enclii-secrets --namespace enclii --vault-path secret/enclii --external-secret enclii-internal-api-key --apply --reason "replace bridge secret with Vault source"
```

Without `--apply`, the command requests a dry-run plan. With `--apply`, `--reason` is required. The server reads the source Kubernetes Secret, normalizes keys to lower snake case, merges them into Vault, and optionally force-syncs the named ExternalSecret. Secret values are never printed.

## `enclii secrets intake`

Chat-safe credential handoff into Vault — values never appear in agent transcripts or CLI stdout.

```bash
enclii secrets intake targets
enclii secrets intake training-capabilities --json
enclii secrets intake coupler-key-presence --json
enclii secrets intake submit ceq/vast-api-key --reason "orchestrator bootstrap"
enclii secrets intake submit ceq/vast-api-key --value-file ~/.config/madfam/vast.key --reason "orchestrator bootstrap"
enclii secrets intake submit <client-portal>/internal-api-key --generate internal_api_key --reason "client portal smoke gate"
enclii secrets intake group phynd-crm/lead-intake-hmac --reason "lead-intake HMAC key"
enclii secrets intake status int_1234567890
```

| Subcommand | Description |
|------------|-------------|
| `targets` | List registered intake targets (Vault path, keys, namespace) |
| `training-capabilities` | Observe current writer authorization on ten fixed training custody paths; metadata only |
| `coupler-key-presence` | Report the presence of the Zoom webhook and Nauta ingestion keys in the current Coupler Vault version |
| `submit TARGET` | Send secret value(s) once; masked prompt, `--value-file`, `--stdin`, or `--generate` |
| `group GROUP` | Write one server-generated value to every member of a shared group ([below](#group-one-value-for-several-targets)); `--rotate` replaces it |
| `status INTAKE_ID` | Poll metadata only — safe for agents (no values returned) |

**`submit` flags**

| Flag | Description |
|------|-------------|
| `--reason` | Required audit reason |
| `--value-file` | Read `KEY=VALUE` lines from a file |
| `--stdin` | Read `KEY=VALUE` lines from stdin |
| `--generate KEY[,KEY…]` | Switchyard mints these keys with `crypto/rand`; the value is never returned |
| `--json` | JSON output |

`--reason` is required on submit. After submit, tell your agent the `intake_id` only — never paste the secret into chat.

### `training-capabilities` (read-only authorization evidence)

Requires an existing platform-operator login. The command uses the active managed
CLI configuration; an explicit API token takes precedence and is never retried
with a different identity. It sends one fixed GET, with no path selector, query,
body, redirect or automatic retry. Only bounded, validated metadata is rendered;
raw proxy responses and errors are withheld. `--json` prints a closed
receipt including all ten reviewed paths, capability enums, UTC
observation time and derived status. No values, cookies or credential files are
copied.

Only `verified_required_capabilities` exits successfully. Complete missing or
excess-authority evidence, and validated `unverified`/`unavailable` receipts, are
printed for inspection and exit nonzero. Malformed, extra or incomplete metadata
is refused without printing it. This proves the current scoped writer's path
authorization only; it grants no permission to mint credentials and proves no
delivery, ownership, admission or runtime readiness. See the
[training custody capability contract](../../runbooks/TRAINING_CUSTODY_CAPABILITIES.md).

### `coupler-key-presence` (read-only custody evidence)

Requires a platform operator and a separately authorized `read` capability for
exactly `secret/subkeys/coupler` on the configured Vault client. The command
accepts no target, query or body. Switchyard requests the current KV v2 subkey
names at depth one and returns only the Vault version and two presence flags.
A missing, denied or unverifiable response exits nonzero.
The command reports a fixed diagnostic when Vault denies the read, returns 404,
or returns metadata that fails validation. A Vault 404 leaves both record
existence and route availability unverified. Diagnostic output contains no Vault
response body or key values.

This shows key membership only. Populated values, credential identity or
equality, and ESO and workload readiness require separate evidence.

### `--generate` (server-side minting)

For shared internal keys nobody should ever read, skip generating and pasting a
value: name the key and Switchyard mints it.

```bash
enclii secrets intake submit <client-portal>/internal-api-key \
  --generate internal_api_key --reason "client portal smoke gate bootstrap"
```

- 32 bytes of `crypto/rand`, unpadded base64url (URL- and env-var-safe).
- Merged into Vault exactly like a supplied value; **never** returned by submit
  or status, and never logged. `keys_generated` in the response names the key.
- Other keys of the same target are still prompted (or read from
  `--value-file` / `--stdin`) — a key listed in `--generate` is skipped at the
  prompt.
- A key cannot be both supplied and generated, and a key the target does not
  declare is rejected before anything is written.
- Per-target entropy is tunable in the registry with `generate: {bytes: N}` (16–128).

For generic keys, rotation is a re-run of the same command with no scrollback or
clipboard to clean up. Fixed
[Janua staging profiles](../../runbooks/ISOLATED_TRAINING_CUSTODY.md#typed-janua-staging-initialization)
are initialization-only: list every declared key in `--generate` to create a
matched RSA/Fernet or Redis group, with no supplied values. An existing group
or concurrent Vault change refuses with 409 and no retry. Database/CA targets
are supplied-only and reject generation. No arbitrary generator, destination,
production key reuse or rotation option is exposed.

### `group` (one value for several targets)

Some services must hold the **same** key, such as an HMAC key one service
verifies and others sign with. Intake writes one Vault path per target, so the
registry declares a shared group (`groups:` in the registry) whose member
targets each name it (`generate: {group: <id>}`):

```bash
enclii secrets intake group phynd-crm/lead-intake-hmac --reason "lead-intake HMAC key"
enclii secrets intake group phynd-crm/lead-intake-hmac --rotate --reason "rotate lead-intake HMAC key"
```

- Switchyard mints the value (`crypto/rand`, 32 bytes by default, hex-encoded)
  and writes it to every member, in registry order, each with a Vault
  compare-and-set. It is never returned, printed or logged; the response lists
  each member's result (`written`, `unchanged`, `failed`, `not_attempted`).
- **Without `--rotate` a run never changes a held value.** If the members
  already hold one, it is copied to any member that lacks it; if none holds
  one, a new value is minted. Re-running a complete group writes nothing.
- **A failed member stops the run** (HTTP 207, `status: partial`, exit
  nonzero) and names the member. Re-run the same command: it completes the
  group with the value already written. After an interrupted `--rotate`, the
  members hold different values; a plain run then refuses with 409 and writes
  nothing, and `--rotate` converges them on one new value.
- A member target refuses `submit`, generated or supplied, before any prompt or
  file read: only its group writes it.
- Restart every member service after a write: each reads the value at start.

Requires Switchyard Vault writer enabled (`ENCLII_SECRET_ROTATION_ENABLED` + `vault-credentials` secret). Until then, submit returns `503 vault_writer_disabled`.

Canonical routing: `enclii/apps/switchyard-api/internal/secretsintake/registry.yaml`. Policy: [internal-devops secret intake decision](https://github.com/madfam-org/internal-devops/blob/main/decisions/2026-06-15-secret-intake-protocol.md).

## `enclii secrets provision oidc`

Auto-provision Janua OIDC clients and intake credentials into Vault from a single
`admin@madfam.io` Janua SSO session. Registry:
`config/ecosystem-oidc-provision.yaml`, kept byte-identical to the copy the CLI embeds
(`packages/cli/internal/ecosystemoidc/data/ecosystem-oidc-provision.yaml`) by a Go test —
edit both in the same commit.

```bash
export ENCLII_API_ENDPOINT=https://api.enclii.dev
enclii login
enclii secrets provision oidc --platform dhanam --reason "post-rebuild oidc"
enclii secrets provision oidc --all --dry-run --reason "ecosystem sweep"
```

| Flag | Description |
|------|-------------|
| `--platform` | Platform key from registry (`dhanam`, `phynd-crm`, `ceq`, …) |
| `--all` | Provision every platform in the registry |
| `--dry-run` | Local plan only: validates the declaration and lists the keys an intake would write. It never contacts Janua or Vault, so it does not show what a run would change in Janua (use `inspect`) |
| `--reason` | Required audit reason (same as intake) |
| `--registry` | Legacy mutable registry YAML input; preflight validated, not evidence of an approved training tenant |
| `--organization-id` | Canonical UUID from supported organization creation/readback; one embedded `--platform` only, never `--all` or `--registry` |
| `--rotate-secret` | Rotate the Janua client secret when an existing client has no retrievable secret (default `false`; deliberate rotation only) |
| `--json` | JSON output (no secret values) |
| `--grace-hours` | Grace period, `0`–`168` hours, for the previous secrets when a secret is rotated. Unset keeps Janua's default (24 h) |
| `--intake-profile` | Stored login that submits the Vault intake (the `platform_admin` operator under ADR-003). The active profile keeps the Janua calls. Unset uses the active profile |
| `--keychain` | macOS only, one `--platform` whose registry entry declares `local_delivery.macos_keychain`, never with `--dry-run`. Before Janua is touched, proves the login Keychain takes a write (a throwaway item, written, read back and deleted). After the Vault intake succeeds, also files `client_id` and `client_secret` in the login Keychain under that service (through `/usr/bin/security` on stdin, values of at most 1024 characters, read back to verify) and lists the item names as `keychain_items`. A failed Keychain write exits non-zero, says Vault holds the complete pair and what each Keychain item holds (`keychain_state` in `--json`); see the [SECRET_INTAKE runbook](../../runbooks/SECRET_INTAKE.md#cogs-mcp-consumer-clients-2026-11-06) for the recovery |

**Two identities since ADR-003 (2026-10-17).** The Vault intake routes accept only
the `platform_admin` operator, so a tenant administrator such as `admin@madfam.io`
gets `403 platform_admin rank required`. Keep `--profile admin` for the Janua calls
and name the operator's login with `--intake-profile`:

```bash
enclii --profile admin secrets provision oidc --platform cv-app \
  --intake-profile default --reason "cv-app sign-in"
```

Before any Janua change the run lists the intake targets as that login, so a
refused login or an unknown target stops it with Janua untouched. A run that
created a client and then lost its intake (the CLI before this check) leaves a
confidential client whose one-time secret was never stored: re-run with
`--rotate-secret --grace-hours 0`.

For Dhanam, also auto-submits `dhanam/session-auth` (generated `SESSION_SECRET` /
`NEXTAUTH_SECRET`) when configured in the registry. After provision, force-sync
Dhanam ExternalSecrets — see [SECRET_INTAKE runbook](../../runbooks/SECRET_INTAKE.md).

**Canonical registry and first-party silent SSO (2026-10-27).** The registry is
the one declaration of every MADFAM product client (owner decision D5). Each
confidential first-party browser client lists Janua's `madfam:silent_auth` scope
(owner decision D2), which lets it use `prompt=none` against the shared Janua
session and skip the consent screen. Public clients cannot: Janua issues
silently only to confidential clients. What a run does to an existing client:

- The admin path PATCHes `redirect_uris`, `allowed_scopes`, `grant_types` and
  `audience` **wholesale** to the declaration. A scope granted in Janua but not
  listed in the registry is removed. Read the live row first:
  `enclii --profile admin secrets provision oidc inspect --platform <id> --json`
  (see [read-only commands](#read-only-inspect-and-scope-holders)).
- `madfam:silent_auth` is a reserved scope. Adding it, and every later edit or
  rotation of a client that holds it, needs a Janua platform-admin session.
- On an existing **confidential** client without `--rotate-secret`, the PATCH
  lands and the run then exits non-zero ("exists without retrievable secret");
  no secret is rotated and nothing is written to Vault. With `--rotate-secret`
  the secret is rotated and filed through intake, so the consumer must be
  reading that Vault path before you rotate. Never combine `--all` with
  `--rotate-secret`.
- A pinned `client_id` makes a name or confidentiality mismatch fail closed
  before any PATCH. An unpinned entry is matched by name; if no row has that
  name, the run creates one.
- Leave `JANUA_INTERNAL_API_KEY` unset: with it set the run takes Janua's
  internal `/register` path instead of the admin path described here.

**Ordinary organization-bound clients.** Grants determine the kind: an ordinary
client uses `authorization_code` (optionally `refresh_token`); a machine uses only
`client_credentials`. Organization scope is independent, never a human membership
or application-role grant. All chosen declarations are preflight-validated before
any registration. Mixed grants, invalid callbacks/scopes/identity or malformed tenant
UUIDs are refused locally. No MADFAM simulator profile is introduced here.

An operator may add only organization scope to one embedded reviewed ordinary
profile, after supported organization creation/readback and approval. The name,
audience, callbacks, grants, scopes and custody target remain the embedded contract:

```bash
enclii secrets provision oidc --platform crea-sim --organization-id <ORG_UUID> \
  --dry-run --reason "review dedicated training organization"
```

The override refuses `--all`, mutable `--registry` input and machine profiles.
Existing unbound or differently bound clients remain held: Janua717 register/PATCH
cannot rebind them, and this command never adopts or replaces them. A separate
reviewed lifecycle decision is required. The internal registration request omits
legacy logical `client_key` because Janua aliases that field to audience; exact
name/audience, registry keys and the admin wire remain intact.

**Unknown outcomes.** A lost, malformed or ambiguous create is `HELD`. One exact
read-only discovery may describe what exists; it cannot recover the one-time secret
or prove custody. There is no automatic POST retry, rename, replacement, rotation,
intake or adoption. A known fresh confidential create missing its secret is held
as well. Existing credentials require deliberate rotation, never default recovery.
A retained intake ID is read back through the supported status API and checked
against exact target, the server’s **uppercase trimmed** reported key names and a
positive Vault version. Vault property normalization is separate; duplicate keys,
normalization collisions and foreign/noncanonical reports are refused. Both primary
and session receipt IDs are retained on a later status refusal. Intake/refresh is not ESO
Ready, hosted login, organization membership or a role grant. An unavailable or
mismatched status preserves that ID and fails held; an unknown submit invents no ID.
Keep operator receipts privately under the canonical
[internal custody contract](https://github.com/madfam-org/internal-devops/blob/main/decisions/2026-06-15-secret-intake-protocol.md);
public docs contain no tenant UUID or credential.

**Public login clients.** An ordinary registry entry with `is_confidential: false`,
with or without `organization_id`, is a browser/device app that signs in with authorization_code +
PKCE and holds no secret (`yantra4d-studio` is the first). For these the provisioner
registers or reconciles the Janua client and prints its `client_id`, and that is the
whole job: no secret is resolved or rotated, and `intake_target` is optional (set one
only when a consumer wants the id delivered through Vault/ESO as well). The consumer
pins the `jnc_…` id in its own `janua.client.yaml` and reads it at build time.

**Reconcile on the admin path.** When the existing client is found by name (or by its
pinned id), `redirect_uris`, `allowed_scopes`, `grant_types` and `audience` are
PATCHed to match the registry and reported as `reconciled=…`. A confidentiality flip,
a pinned-id/name mismatch, different or missing organization, human/machine conversion
or an inactive client is refused rather than reconciled. The native admin inventory
does not contain organization scope: the exact selected internal UUID is detail-read
before changes, and the persisted post-PATCH contract is verified before custody.

**Rotation grace (`--grace-hours`).** An existing confidential client's secret is
never retrievable; only an explicit `--rotate-secret` requests its rotation (`POST
/api/v1/oauth/clients/{uuid}/rotate`) and files the new one. By default Janua keeps the
previous secrets valid for its default grace (24 h), which lets live consumers pick up
the new value first. `--grace-hours N` sends `{"grace_period_hours": N}` instead.
`--grace-hours 0` retires the previous secret immediately; use it only when no live
consumer depends on it. Values outside `0`–`168` are refused before any request. On a
rotation the output adds `grace_period_hours` and `old_secrets_expire_at` (JSON) or
`rotated=true grace_hours=… old_secrets_expire_at=…` (human line); a dry run shows
`planned_grace_period_hours`. A create never rotates and a public login client never
holds a secret, so the flag has no effect on either. If Janua does not confirm the
requested grace, the new secret is still filed and the command exits non-zero.

```bash
enclii secrets provision oidc --profile admin --platform zavlo-cfdi-emitter \
  --rotate-secret --grace-hours 0 --json --reason "digital-twins machine edges"
```

### Read-only: `inspect` and `scope-holders`

Both use the managed admin session (`--profile admin`) and issue Janua admin GETs
only. They never use `JANUA_INTERNAL_API_KEY`, never register, reconcile, rotate
or intake, accept no registry override, and refuse any response that carries a
credential field.

`inspect --platform <id> [--json]` reads one registry client's live row
(identity, audience, organization, callbacks, scopes, grants, state).

`scope-holders --scope <scope> [--json]` answers "which Janua clients already
carry this scope, and does the registry declare them". It pages Janua's full
admin inventory (the same 20-page cap as the provisioner's discovery; running
past it is an error, never a partial list), detail-reads every client whose
`allowed_scopes` contains the scope exactly, and marks a holder `declared` only
when an embedded registry platform declares the scope and matches the client by
its pinned `client_id`, or (unpinned) by exact name, with the same audience,
organization, confidentiality, grant types, exact scope set and redirect URIs.
A platform declares one client: when more than one live client matches the same
platform, none of them is declared and each carries a `reason`. The read must be
provably complete: every inventory page must report the same `total` and the
walk must visit exactly that many clients, or the command fails and says to run
it again.

```text
holder declared=true platform=karafiel-nauta-panal id=… client_id=jnc_… name="Karafiel → Nauta Panal (publisher)" audience=nauta-api organization_id=… grant_types=client_credentials confidential=true active=true
scope=nauta-plinth-alerts:publish listed=… holders=1 declared=1 undeclared=0
```

`--json` prints `{"scope", "listed", "holders", "declared", "undeclared",
"clients": [{"id", "client_id", "name", "audience", "organization_id",
"grant_types", "is_confidential", "is_active", "declared", "platform",
"reason"}]}` (`platform` only when declared, `reason` only when a duplicate
match made a holder undeclared). `listed` is the read proof: `listed=0` is an
error, because an empty inventory can never be a clean audit. Exit `0` when no
holder is undeclared, `2` when any holder is undeclared, `1` on any error (an
unreadable page, a non-200 status, malformed JSON, a credential-bearing
response or the page limit), with no partial output.

### Panal publisher clients

Karafiel, Avala and Dhanam publish per-recipient count snapshots to Nauta's ERP
tray ("Panal") with a Janua `client_credentials` token: audience `nauta-api`,
scope `nauta-plinth-alerts:publish`, org-bound to the madfam-ecosystem
organization. The registry declares one client each: `karafiel-nauta-panal`,
`avala-nauta-panal` and `dhanam-nauta-panal`. The scope is **reserved** in
Janua: registering, editing or rotating a client that carries it needs a Janua
platform-admin session. Order of operations:

1. Audit the scope. It must exit `0` before anything is registered:

   ```bash
   enclii --profile admin secrets provision oidc scope-holders --scope nauta-plinth-alerts:publish --json
   ```

2. One platform at a time: a dry run, then the run that creates the client and
   files the pair through `<app>/nauta-panal-client`, then the audit again
   (the new client must be counted as `declared`):

   ```bash
   enclii --profile admin secrets provision oidc --platform karafiel-nauta-panal --dry-run --reason "Panal publisher client for Karafiel"
   ```

   Review the plan, then, as a separate step:

   ```bash
   enclii --profile admin secrets provision oidc --platform karafiel-nauta-panal --intake-profile default --reason "Panal publisher client for Karafiel"
   ```

   ```bash
   enclii --profile admin secrets provision oidc scope-holders --scope nauta-plinth-alerts:publish --json
   ```

   ```bash
   enclii --profile admin secrets provision oidc --platform avala-nauta-panal --dry-run --reason "Panal publisher client for Avala"
   ```

   Review the plan, then, as a separate step:

   ```bash
   enclii --profile admin secrets provision oidc --platform avala-nauta-panal --intake-profile default --reason "Panal publisher client for Avala"
   ```

   ```bash
   enclii --profile admin secrets provision oidc scope-holders --scope nauta-plinth-alerts:publish --json
   ```

   ```bash
   enclii --profile admin secrets provision oidc --platform dhanam-nauta-panal --dry-run --reason "Panal publisher client for Dhanam"
   ```

   Review the plan, then, as a separate step:

   ```bash
   enclii --profile admin secrets provision oidc --platform dhanam-nauta-panal --intake-profile default --reason "Panal publisher client for Dhanam"
   ```

   ```bash
   enclii --profile admin secrets provision oidc scope-holders --scope nauta-plinth-alerts:publish --json
   ```

3. Pin each printed `jnc_…` id as `client_id` in both registry copies, in a
   follow-up PR. (Done for all three on 2026-12-06.)
4. The pilot bindings (`karafiel/nauta-panal-pilot`, `avala/nauta-panal-pilot`,
   `dhanam/nauta-panal-pilot`) and Nauta's `nauta/erp-notification-producers`
   are owner-attested values, submitted through the intake separately. Wire a
   consumer's ExternalSecret only after both halves are in Vault: an
   ExternalSecret whose Vault property is missing goes Degraded. Avala's pilot
   names its publisher `client_id`; the intake cannot compare it with the
   separately filed pair, and Avala's publisher refuses to run when the two
   differ.

Rebuild CLI after pulling: `cd packages/cli && go build -o ~/.local/bin/enclii ./cmd/enclii/`

### `jwt-bearer`: a client with no secret

`enclii secrets provision oidc jwt-bearer` registers the one registry kind that
holds no secret: an RFC 7523 jwt-bearer client. One machine keeps a P-256
private key; the command sends Janua only the **public** key, registers the
reviewed client for the organization given on the command line, and has Janua
create the client's one technical account (a `member` of that organization and
of no other). The machine then exchanges signed assertions for short-lived
tokens of that account. Nothing is intaken into Vault, and the ordinary
`provision oidc` run (and `--all`) leaves this kind alone.

| Flag | Meaning |
|---|---|
| `--platform <id>` | Registry id of the reviewed jwt-bearer client |
| `--organization-id <uuid>` | The organization the client and its account belong to. Never stored in the registry |
| `--public-jwk <file>` | A file holding one public EC P-256 JWK. Repeat once more only while rotating. A file with private key material is refused before any network call |
| `--apply` | Create the client if absent and set its key set, then read both back |
| `--expect-plan-sha256 <hex>` | `plan_sha256` of the reviewed fresh plan; required with `--apply` |
| `--reason <text>` | Single-line audit reason; required with `--apply` |

Without `--apply` the command only reads Janua and prints a plan. The plan's
`plan_sha256` pins the declaration, the organization, the key ids and what was
observed in Janua (whether the client and its binding exist, their ids and
registered key ids). `--apply` recomputes it and writes nothing if it differs.

The output is always JSON and never holds a secret (there is none):
`platform_id`, `plan_sha256`, `applied`, `change_needed`, `audience`,
`client_id` (Janua's `jnc_…` id), `principal_sub` (the `sub` of every token the
client receives), `client_exists`, `binding_exists`, `client_created`,
`principal_created`, `key_ids_before`, `key_ids_after`,
`token_lifetime_seconds`, `reason`.

The keys given are the client's **complete** key set: a registered key that is
not given again is revoked by the run. To rotate, apply with both public keys,
switch the machine to the new key, then apply with the new key alone.

It needs a Janua platform-admin session and never uses the internal API key:
in Janua the grant type is reserved to platform admins. An existing client
that differs from the declaration (grants, organization, audience, scopes,
active state) is refused, never patched. It makes at most one create and one
key update; an uncertain outcome is reported as held, with no retry and no
undo, and the next step is a fresh plan. Janua has no atomic If-Match, so the
fingerprint is a fresh-read precondition: do not edit the client elsewhere
during the run.

It depends on Janua's jwt-bearer grant (madfam-org/janua#902). Against a Janua
without it, a plan still works and an apply is refused at the create.

## `enclii secrets provision kalya-feed`

Alias of [`enclii ops secrets provision-kalya-feed`](./ops.md#ops-secrets-provision-kalya-feed): mints a kalya standing-feed token server-side and files it into its consumers' Vault paths. The token is never returned or printed.

```bash
enclii secrets provision kalya-feed --tenant <slug> --consumers <client-portal>,nauta
enclii secrets provision kalya-feed --tenant <slug> --consumers <client-portal>,nauta \
  --apply --reason "wire the tenant's standing feed"
```

It takes `--tenant` (required), `--consumers`, `--rotate`, `--kalya-origin`, and the shared operation-contract flags (`--apply`, `--reason`, `--idempotency-key`, `--json`, `--namespace`, `--project`, `--service`).
