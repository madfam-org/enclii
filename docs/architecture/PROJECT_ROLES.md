# Per-project roles

Status: implemented, **report-only by default** (`ENCLII_PROJECT_ROLE_ENFORCE`
unset). Code: `apps/switchyard-api/internal/auth/project_role.go` (model),
`apps/switchyard-api/internal/api/access_project_role.go` (gate). Related:
[ADR-003](ADR_003_TENANT_ADMIN_SCOPE.md), which decides whether a caller
*reaches* a project; this document decides what it may *do* there.

## Before

What a caller could do to a project was decided by its global role only
(`users.role`, or an API token's scopes):

- a `project_access` row only answered "may this caller see the project"; its
  `role` column was never read, so a developer granted `viewer` could deploy;
- a tenant administrator reached every project of its team, and its
  `team_members.role` was never read, so a team `member` could delete one.

## Model

One ladder, the same three names the route gates already use:

| Project role | May |
|---|---|
| `viewer` | read: status, logs, history, lists |
| `developer` (operator) | deploy, rollback, canary, env vars, domains, bindings, jobs, webhooks |
| `admin` | delete project, service, addon, function, webhook…; exec, restart, scale, migrate; reparent the project |

A caller's role on a project is the highest of:

| Source | Mapping |
|---|---|
| every unexpired `project_access` row on the project, any environment | `admin`/`owner` → admin, `developer`/`operator` → developer, anything else → viewer |
| its row in `team_members` for the team that owns the project | `owner`/`admin` → admin, `member` → developer, `viewer`/other → viewer |

A route that needs role R needs it twice: globally, unchanged (`RequireRole`),
and on the project the request resolves to. The project check only narrows;
it never lets a caller do anything its global role did not already allow, and
it does not change reach. No migration: existing rows are read as they are.

Routes declare their level with `h.requireRole(types.RoleX)`. Reads declare
nothing and need `viewer`, which every caller that reaches the project has, so
they cost no extra query. `project_role_route_coverage_test.go` derives the
route table from the source and fails when a tenant-owned route that changes
state declares no level (exceptions are listed there with a reason).

A request that touches two projects (an addon binding, a service dependency,
a deployment group) needs the role on both.

## Who is not subject to it

Platform admins (`users.is_platform_admin`), a platform admin acting as a
tenant, and any admin while `ENCLII_TENANT_SCOPE_ENFORCE=false` pass exactly as
before. A later change brings platform admins under a mutation guard of their
own.

## The flag

| `ENCLII_PROJECT_ROLE_ENFORCE` | Behaviour |
|---|---|
| unset (default), `false`, anything else | log-only: the request proceeds; a WARN `project role below route requirement` records `mode`, `user_id`, `project_id`, `required_role`, `project_role`, `role_source`, `method`, `route` |
| `true`, `1`, `yes`, `on`, `enforce` | refuse with 403 `PROJECT_ROLE_REQUIRED` (details: `project`, `project_id`, `required_role`, `project_role`) |

A role lookup that fails is logged; under enforcement it answers 500
"authorization unavailable" (fail closed), under log-only it lets the request
through.

Turning it on: run log-only, read the WARN lines, grant the roles that are
genuinely needed (`project_access` or team role), and set the variable to
`true` once a week of logs is clean. Rolling back: unset it.

## Platform rank on `/ops` and `/providers`

Every `/v1/ops/*` and `/v1/providers/*` route (Cloudflare DNS, tunnels and
zone settings; Porkbun; Resend) now requires the platform rank, enforced
immediately and not switched off by either flag. They address shared
infrastructure no tenant owns; before, the global `admin` role (a tenant
administrator, post-ADR-003) was enough for the provider tree and the older
ops verbs.

## Clients

The CLI prints the API's sentence for a `PROJECT_ROLE_REQUIRED` refusal and
explains `/ops` and `/providers` refusals as a platform-rank requirement. The
web UI shows the same sentence instead of a generic "Access denied".
