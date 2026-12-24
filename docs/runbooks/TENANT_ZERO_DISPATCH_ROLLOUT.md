# Runbook: moving all of Dispatch to tenant zero (RFC 0102 IR-3)

> **Boundary checkpoint (2026-12-16, platform on-call):** Public-safe runbook.
> It covers the guard's behaviour, its settings and the steps to verify it.
> Every operator identity and token value is left as a `<placeholder>`. Who
> the dry run names, and what was decided about each, belongs to
> `internal-devops` (RFC 0102). Policy: `docs/PUBLIC_REPO_BOUNDARY.md`.

Decision: internal-devops RFC 0102, owner ruling **IR-3** (accepted
2026-12-16): every server surface Dispatch (`apps/admin-console`,
admin.enclii.dev) uses answers to tenant zero only. Tenant zero is ruling
IR-2: the platform rank (ADR-003) **and** membership of the team whose slug is
in `ENCLII_TENANT_ZERO_TEAM` (`madfam-infra` in production).

This change **removes access**. Before it, the platform rank or the legacy
`admin` role reaches these surfaces. After it, only tenant zero does. It ships
in three stages, like the
[ADR-003 rollout](TENANT_SCOPE_ENFORCEMENT_ROLLOUT.md), and the code deploy is
only the first.

| Stage | State | What changes for callers |
| --- | --- | --- |
| 1 | code deployed, `ENCLII_TENANT_ZERO_ENFORCE` unset | nothing. The API logs each caller it would refuse |
| 2 | the owner runs the dry run and settles every row | nothing |
| 3 | the owner sets `ENCLII_TENANT_ZERO_ENFORCE=true` on the API and on Dispatch | the table below |

**Status (2026-12-18):** all three stages are done. Stage 1 merged in #1095.
Stage 2's dry run (2026-12-17) reported no principal and no API token losing
reach. Stage 3 merged in #1109: the production manifests set
`ENCLII_TENANT_ZERO_ENFORCE=true` on the API and on Dispatch.

## What the guard covers

| Surface | Route's own check (kept) | Added at stage 3 |
| --- | --- | --- |
| `/v1/admin/*` platform routes | `admin` role, then the platform rank | tenant zero |
| `/v1/ops/*` | `admin` role, or the platform rank for the listed actions | tenant zero |
| `/v1/providers/*` (not the estate reads below) | `admin` role, or the platform rank for cloudflare `r2`, `redirect-apply` and `route-delete` | tenant zero |
| `/v1/providers/hetzner/*` and the Cloudflare estate reads `/v1/providers/cloudflare/{tunnel,r2-bucket,access}` | tenant zero, always enforced (hetzner since #1093, the Cloudflare reads since #1096) | unchanged |
| Dispatch's pages and its API routes that call Kubernetes directly (Argo CD, network policies, Longhorn volumes) | email domain and role from the Janua token | tenant zero, asked of the API |

Not covered: `POST /v1/admin/projects/:slug/reconcile-services`. It is the one
tenant-visible admin route (a tenant administrator repairing its own project),
not a Dispatch surface, and stays on its tenant guard.

The guard runs **after** each route's own check, so it never admits a caller
that check refused. A refusal is `403` with a `reason`:

| `reason` | Meaning |
| --- | --- |
| `not_a_tenant_zero_member` | holds the platform rank, is not in the tenant-zero team |
| `no_platform_rank` | does not hold the platform rank |
| `tenant_zero_not_configured` | `ENCLII_TENANT_ZERO_TEAM` is unset or malformed: nobody passes |
| `membership_lookup_failed` | the membership query failed. Refused rather than guessed |
| `no_authenticated_principal` | no user behind the request |
| `tenant_zero_unverified` | Dispatch only: it could not get an answer from the API |

## Settings

| Variable | Where | Default | Meaning |
| --- | --- | --- | --- |
| `ENCLII_TENANT_ZERO_TEAM` | switchyard-api | unset (nobody is tenant zero) | Team slug of tenant zero |
| `ENCLII_TENANT_ZERO_ENFORCE` | switchyard-api | off (report-only) | `true` refuses non-tenant-zero callers on the surfaces above |
| `ENCLII_TENANT_ZERO_ENFORCE` | dispatch | off | `true` makes Dispatch refuse when the API cannot answer, and stops its proxies falling back to the `SWITCHYARD_API_KEY` service token |

Only an explicit `true` (or `1`, `yes`, `on`) turns enforcement on.

Dispatch asks `GET /v1/tenant-zero/caller?surface=dispatch` with the caller's
own token, and caches each answer for 30 seconds. It refuses a caller
the API says is not tenant zero when **either** side enforces, so turning on
the API alone already closes Dispatch to known non-members. Dispatch's own
switch adds the fail-closed half for when the API cannot answer.

## Stage 1: deploy (behaviour unchanged)

Merge and deploy as normal; nothing is set. Each pod logs, at WARN, the first
time each principal meets a surface it would be refused on:

```
tenant-zero gate (RFC 0102 IR-3) is report-only: this caller would be refused once ENCLII_TENANT_ZERO_ENFORCE=true
```

with `surface`, `reason`, `route`, `user_id`, `auth_type` and `api_token_id`.
Dispatch logs `[DISPATCH SECURITY] tenant zero (RFC 0102 IR-3) is report-only`
for the same callers.

## Stage 2: run the dry run

The report is read-only and does not depend on the switch. In report-only
mode it reaches anyone with the platform rank, so the owner (or an agent
acting as the owner's admin profile) runs it:

```bash
enclii admin tenant-zero whoami
enclii admin tenant-zero dry-run            # or --json
```

It answers from two sources:

- **Computed reach.** Every active principal that can reach the surfaces
  today: the `admin` role, the platform rank, or an address on
  `ENCLII_PLATFORM_ADMIN_EMAILS` / `ENCLII_ADMIN_EMAILS`. Also every Janua
  service account (a principal created from a `client_credentials` token)
  and every member of the tenant-zero team. Each comes with the live API
  tokens it owns, and each row says what it reaches today and what it loses.
- **Observed refusals.** What the guard refused, or would have refused,
  since the pod that answered started. This includes Dispatch's own gate
  (surface `dispatch`), which the computed half cannot see because Dispatch
  admits on Janua token claims the API does not store. The record is per
  pod and bounded. The WARN log line is the record across replicas and
  restarts.

Leave stage 1 running long enough for the agents and automation that call
`enclii ops` and `enclii providers` to run at least once. A daily job that has
not run yet does not appear among the observed refusals.

Read first:

- `tenant_zero_configured` must be true. `tenant_zero_operators` must be at
  least 1: the owner's own account.
- `caller_is_tenant_zero` must be true for whoever will flip the switch.
- `principals_losing_reach` and `api_tokens_losing_reach`.

Then, for every row with a non-empty `loses`, decide one of:

1. **It operates the estate.** Add it to the tenant-zero team (and, for a
   person, make sure the address is on `ENCLII_PLATFORM_ADMIN_EMAILS`).
2. **It should lose access.** Accept the loss. For API tokens, revoke the ones
   nobody needs.
3. **It is automation.** A Janua service account cannot be tenant zero: the
   platform rank is granted by email address. Automation that must keep
   reaching these surfaces uses an API token minted by a tenant-zero
   operator, which acts as that operator.

Dispatch's `SWITCHYARD_API_KEY` (`dispatch-secrets/switchyard-api-key`) is an
API token too, minted by `scripts/create-dispatch-api-token.sh` under whoever
ran it. It appears under its owner. Once Dispatch enforces, the proxies stop
using it, so it can be revoked after stage 3.

Re-run until every remaining `loses` row is one you intend. Record the
decisions in RFC 0102, not here.

## Stage 3: flip the switch

One PR, owner-approved, that sets `ENCLII_TENANT_ZERO_ENFORCE` to `"true"` in:

- `infra/k8s/components/environment/production.env` and
  `infra/k8s/production/environment-patch.yaml` (switchyard-api; refresh the
  golden snapshot with `scripts/update-golden.sh`);
- `apps/admin-console/k8s/deployment.yaml` (Dispatch; its golden is
  `tests/golden/k8s/apps/admin-console-deployment.yaml.golden`).

The same PR removes the «Enforce the tenant-zero guard on every Dispatch
surface» row from `ROADMAP.md`.

### Verify

```bash
# As tenant zero: still reaches everything.
enclii admin tenant-zero whoami                     # Tenant zero: yes, Enforced: yes
enclii admin fleet list >/dev/null && echo ok

# As a principal with the platform rank outside the team (or any refused row
# from the dry run): refused on all three surfaces.
curl -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $NOT_TENANT_ZERO_TOKEN" \
  "$ENCLII_API/v1/admin/fleet"                       # expect 403
curl -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $NOT_TENANT_ZERO_TOKEN" \
  "$ENCLII_API/v1/ops/capabilities"                  # expect 403
curl -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $NOT_TENANT_ZERO_TOKEN" \
  "$ENCLII_API/v1/providers/capabilities"            # expect 403
```

In Dispatch, the same principal lands on `/access-denied?reason=<code>`, which
names the missing half. Its `/api/argocd/applications` answers `403`.

Then re-run the dry run: `enforcement_active` is true, and the observed
refusals now carry `"enforced": true`.

## Rollback

Unset `ENCLII_TENANT_ZERO_ENFORCE` (or set it to `false`) in the same files.
The surfaces return to the platform rank and the `admin` role, and the guard
goes back to reporting. The hetzner provider stays on tenant zero either way.

## Related

- `apps/switchyard-api/internal/api/tenant_zero.go`: who tenant zero is.
- `apps/switchyard-api/internal/api/tenant_zero_staged.go`: the staged guard
  and `GET /v1/tenant-zero/caller`.
- `apps/switchyard-api/internal/api/tenant_zero_dry_run.go`: the report.
- `apps/admin-console/lib/tenant-zero.ts`: Dispatch's gate and its decision
  table.
- [`docs/cli/commands/admin.md`](../cli/commands/admin.md#tenant-zero): the
  CLI commands.
