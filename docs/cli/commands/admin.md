# enclii admin

Platform operator commands (admin-console parity).

## Synopsis

```bash
enclii admin <subcommand> [flags]
```

## Description

The `admin` subtree exposes operator-only commands that mirror the **admin-console** web portal at `admin.enclii.dev`. **These subcommands require the `platform_admin` rank (ADR-003), not the `admin` role.** The rank is held by principals an operator has named in the API's `ENCLII_PLATFORM_ADMIN_EMAILS` allow-list; it cannot be granted by a role claim or an API-token scope. A tenant administrator is scoped to its own tenant and is refused here with `403 Forbidden`.

**Tenant zero (RFC 0102 IR-3).** These routes, `/v1/ops/*` and `/v1/providers/*` also answer to tenant zero: the platform rank **and** membership of the team the API names in `ENCLII_TENANT_ZERO_TEAM`. The guard enforces where `ENCLII_TENANT_ZERO_ENFORCE=true` (production) and is report-only elsewhere. A refusal from it is explained as `answers to tenant zero only`, with the missing half as its reason. See [Tenant zero](#tenant-zero).

Subcommands are read-only by default; mutations require `--force` so they cannot be executed by accident in CI scripts that pass through every flag. Read subcommands accept `--json` for stable machine-readable output.

The tree:

| Group | Purpose |
|-------|---------|
| `fleet` | Manage bare-metal hosts (inventory, firmware, partition, power) |
| `topology` | Show fleet/cluster topology graph |
| `clusters` | Manage Kubernetes clusters registered with the platform |
| `drift` | Inspect and resolve cluster drift events |
| `propagation` | Manage cross-cluster propagation policies |
| `governance` | Manage governed resources and their policies |
| `costs` | Inspect platform-level cost allocations and summaries |
| `vclusters` | Manage virtual clusters (storage/infrastructure tab) |
| `tenants` | Master-admin "acting as <tenant>" sessions (white-glove) |
| `tenant-zero` | Whether you are tenant zero, and the dry run of who loses Dispatch's surfaces (RFC 0102 IR-3) |
| `ga-verify` | GA Wave 0 verification (security and schema checks) |
| `provision` | Provision operator-managed infrastructure (`provision secrets`) |
| `status` | Operate the public status page source of truth (`status regenerate`) |

## Fleet

### `admin fleet list`

```bash
enclii admin fleet list [--json]
```

### `admin fleet get`

```bash
enclii admin fleet get <id>
```

### `admin fleet register`

```bash
enclii admin fleet register --hostname <h> --region <r> [--role worker|control] --force
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--hostname` | string | | Host DNS name (required) |
| `--region` | string | | Region/zone (required) |
| `--role` | string | | Role tag (`worker`\|`control`) |
| `--force` | bool | `false` | Confirm registration |

### `admin fleet firmware`

```bash
enclii admin fleet firmware <id> --version <v> --force
```

### `admin fleet partition`

```bash
enclii admin fleet partition <id> --layout <name> --force
```

### `admin fleet wipe`

**Irreversible.** Wipes all data on a host. When `--force` is omitted, the CLI prompts for confirmation **twice** — once for `[y/N]` and once for typed `yes` — to make accidental triggering effectively impossible. Passing `--force` skips both prompts.

```bash
enclii admin fleet wipe <id> [--force]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--force` | bool | `false` | Skip both interactive confirmations |

### `admin fleet power`

```bash
enclii admin fleet power <id> --state on|off|reboot --force
```

## Topology

### `admin topology`

Show the fleet/cluster topology graph as JSON.

```bash
enclii admin topology
```

## Clusters

### `admin clusters list` / `get` / `register` / `update` / `deregister`

```bash
enclii admin clusters list [--json]
enclii admin clusters get <id>
enclii admin clusters register --name <n> --kubeconfig-file <path> --force
enclii admin clusters update <id> --name <n> --force
enclii admin clusters deregister <id> [--force]
```

`register` reads the kubeconfig from the local filesystem and uploads it; the file must be readable by the calling user. `deregister` prompts before deletion unless `--force` is supplied.

## Drift

### `admin drift list` / `get` / `resolve`

```bash
enclii admin drift list [--status open|resolved] [--json]
enclii admin drift get <id>
enclii admin drift resolve <id> --reason <text> --force
```

The list maps `open` to `resolved=false` and `resolved` to `resolved=true`. It verifies resolution status locally and displays the resource type and name together. Omit the filter for all events. An unfiltered row without status evidence is unknown. A filtered read fails if the answer cannot be established. The list omits raw drift details.

`resolve` requires a free-text `--reason` for the audit trail.

## Propagation

### `admin propagation list` / `get` / `create` / `delete`

```bash
enclii admin propagation list [--json]
enclii admin propagation get <id>
enclii admin propagation create \
  --name <n> \
  --source-cluster <id> \
  --target-clusters <id1,id2> \
  --resource-kind <Kind> \
  --force
enclii admin propagation delete <id> [--force]
```

`--target-clusters` is a comma-separated list of cluster IDs.

## Governance

### `admin governance list-resources` / `get-resource` / `create-resource` / `update-policy` / `delete-resource`

```bash
enclii admin governance list-resources [--json]
enclii admin governance get-resource <id>
enclii admin governance create-resource --kind <k> --name <n> --owner <o> --force
enclii admin governance update-policy <id> --policy-file <path> --force
enclii admin governance delete-resource <id> [--force]
```

`--policy-file` is read from the local filesystem and uploaded as the new policy body.

## Costs

### `admin costs allocations` / `summary` / `allocate`

```bash
enclii admin costs allocations [--from <ts>] [--to <ts>] [--json]
enclii admin costs summary [--from <ts>] [--to <ts>] [--json]
enclii admin costs allocate --resource <id> --tenant <id> --amount-cents <n> --force
```

`--amount-cents` accepts amounts in minor currency units (e.g. `1250` for $12.50).

## VClusters

### `admin vclusters list` / `get` / `provision` / `teardown` / `kubeconfig`

```bash
enclii admin vclusters list [--json]
enclii admin vclusters get <id>
enclii admin vclusters provision --name <n> --node <node_id> --force
enclii admin vclusters teardown <id> [--force]
enclii admin vclusters kubeconfig <id> [--out <path>]
```

`kubeconfig` writes raw YAML to stdout, or to `--out <path>` (mode `0600`).

## Tenant zero

### `admin tenant-zero whoami`

```bash
enclii admin tenant-zero whoami [--json]
```

Whether the current credential is tenant zero, whether the API enforces it,
and, when it is not, the reason (`no_platform_rank`, `not_a_tenant_zero_member`,
`tenant_zero_not_configured`, `membership_lookup_failed`). Any signed-in
principal may ask about itself (`GET /v1/tenant-zero/caller`).

### `admin tenant-zero dry-run`

```bash
enclii admin tenant-zero dry-run [--json]
```

Read-only (`GET /v1/admin/tenant-zero/dry-run`). Lists every principal that
reaches `/v1/admin/*`, `/v1/ops/*` or `/v1/providers/*` today, every Janua
service account and every member of the tenant-zero team, with the live API
tokens each one owns, and marks what each loses once enforcement is on. It also
lists the refusals the guard made or would have made, as seen by the API pod
that answered. Procedure:
[`TENANT_ZERO_DISPATCH_ROLLOUT.md`](../../runbooks/TENANT_ZERO_DISPATCH_ROLLOUT.md).

## Examples

### Fleet inventory in JSON

```bash
enclii admin fleet list --json
```

### Open drift events

```bash
enclii admin drift list --status open
```

**Output:**
```
ID        RESOURCE                     SEVERITY  DETECTED              STATUS
drft_a3b  cluster-1/ns-prod/svc-api    high      2026-05-02T08:14:00Z  open
drft_c4d  cluster-2/ns-data/sts-pg     medium    2026-05-02T07:02:11Z  open
```

### Cost summary for January

```bash
enclii admin costs summary --from 2026-01-01 --to 2026-01-31
```

### Fetch a vCluster kubeconfig to disk

```bash
enclii admin vclusters kubeconfig vc_a3b4c5 --out /tmp/vc-kubeconfig.yaml
```

**Output:**
```
Kubeconfig written to /tmp/vc-kubeconfig.yaml
```

### Wipe a host (double confirmation if `--force` is omitted)

```bash
enclii admin fleet wipe host-7
# Wipe host host-7? This destroys all data. [y/N]: y
# Type 'yes' again to confirm wipe: yes
# Wipe initiated.
```

### `admin ga-verify`

```bash
enclii admin ga-verify [--json]
enclii admin ga-verify --stability
```

Runs GA Wave 0 checks: public health, dashboard stats auth gate,
DB schema/migration 030, Longhorn CPU settings dry-run, detached volume prune
plan, and `node-maintenance` CronJob presence. With `--stability`, adds Wave 1
read-only checks (Argo drift, Vault readiness, policy violations). Requires admin API token.

### `admin provision secrets`

```bash
enclii admin provision secrets --namespace <ns> --secrets-file <file> [--secret-name <name>] [--json] [--force]
```

Creates or updates a Kubernetes Secret through Enclii's audited provisioning API. The input file uses `KEY=VALUE` lines; values are sent to the API and are not printed by the CLI.

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--namespace` | string | | Kubernetes namespace |
| `--secret-name` | string | `<namespace>-credentials` | Kubernetes Secret name |
| `--secrets-file` | string | | Path to a `KEY=VALUE` env file |
| `--json` | bool | `false` | Emit machine-readable JSON |
| `--force` | bool | `false` | Skip the confirmation prompt |

### `admin status regenerate`

```bash
enclii admin status regenerate --force
```

Regenerates the public status page configmaps from the Enclii source of truth: core platform services plus every onboarded project's `enclii.yaml` `status.entries[]`, except the ones a project turned off with `status.enabled: false`. The Switchyard API commits any resulting diff to the Enclii repository for ArgoCD reconciliation. `--force` confirms the regeneration.

## Tenants (master-admin acting-as)

These commands mirror the scope switcher in the web app. They let an
operator holding the `platform_admin` rank list every tenant on the platform, open
an "acting as <tenant>" session for a bounded window (default 4h, hard
cap 24h), inspect the active session, and end it. Sessions are recorded
in the `admin_acting_sessions` table and surfaced on `/audit` via
`audit_logs.acting_on_behalf_of_team_id`.

### `admin tenants list`

```bash
enclii admin tenants list [--json]
```

Lists every tenant with its slug, name, and project count.

### `admin tenants active`

```bash
enclii admin tenants active [--json]
```

Returns the calling admin's currently open acting-as session, if any.
Always exits `0` — "no active session" is not an error.

### `admin tenants enter`

```bash
enclii admin tenants enter <slug> [--reason "<text>"] [--duration-seconds <n>] [--json]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--reason` | string | — | Operator-supplied reason recorded in the audit log |
| `--duration-seconds` | int | 14400 (4h) | Session length in seconds. Server-side cap is 24h |
| `--json` | bool | `false` | Emit machine-readable JSON |

Opens an acting-as session for the named tenant. Sets the
`ax_acting_as` cookie when invoked from a browser; for the CLI the
session is bound to your Bearer token's identity.

### `admin tenants exit`

```bash
enclii admin tenants exit [--json]
```

Closes every open acting-as session for the calling admin and clears
the cookie.

## Notes

- The whole subtree assumes the `platform_admin` rank; without it, every call fails fast with `403`.
- Mutating commands intentionally require `--force` even in interactive use, so a single command line shows the operator's full intent. `wipe` and `deregister`-class commands additionally prompt without `--force`.
- For day-to-day non-admin work, prefer the consumer commands: [`enclii projects`](./projects.md), [`enclii teams`](./teams.md), [`enclii deployments`](./deployments.md).

## Exit Codes

| Code | Meaning |
|------|---------|
| `0` | Operation successful |
| `1` | Any other error: invalid arguments or flags, API errors (including `403 Forbidden` for non-admin callers), or an expired/invalid API token |
| `10` | Validation error (missing required flag, missing `--force`, invalid `--state`) |

## See Also

- [`enclii audit`](./audit.md) - Audit log of admin actions
- [`enclii activity`](./activity.md) - Lifecycle event stream
- [`enclii observe`](./observe.md) - Service observability
