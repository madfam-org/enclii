---
title: providers
description: Audited MADFAM provider workflows for GitHub, Cloudflare, Porkbun, Hetzner, and Resend
---

# `enclii providers`

`enclii providers` is the contract-first replacement layer for direct `gh`,
Cloudflare, Porkbun, Hetzner, and Resend tooling in MADFAM operations.

Mutating commands are dry-run by default. Use `--apply --reason "..."` only
when the corresponding provider adapter is wired and the audit reason is clear.

:::note `--tenant` needs CLI `v1.0.0-alpha.9` or later

`--tenant` and `providers porkbun ping` landed in
[#527](https://github.com/madfam-org/enclii/pull/527) and first shipped in
**`v1.0.0-alpha.9`**. On `v1.0.0-alpha.8` and older the flag is rejected as
unknown and `ping` does not exist. Check with `enclii version 2>&1` and upgrade
from the [releases page](https://github.com/madfam-org/enclii/releases).

:::

Read-only commands call live Switchyard adapters when configured. Current first
coverage includes GitHub workflow runs, repository Actions secrets, GHCR package
metadata/versions, branch protection, Cloudflare DNS, Cloudflare tunnel status,
Cloudflare DNS apply for zones Enclii controls, tunnel route inventory, Porkbun
domain inventory, Porkbun DNS reads, Porkbun DNS create fallback, Porkbun
renewal reads, Porkbun credential/ping checks, Porkbun auto-renew apply, and
Porkbun nameserver apply (against MADFAM's registrar account or, with
`--tenant`/`--project`, a client's own), and R2 usage reads (operations by
call type, hourly shape, storage; see [Cloudflare R2 usage](#cloudflare-r2-usage)).
Hetzner Storage Box reads and two Storage Box operations (a manual snapshot,
delete protection) are wired for tenant zero only; see
[Hetzner Storage Boxes](#hetzner-storage-boxes). So are the Cloudflare estate
reads of tunnels, R2 buckets and Access applications; see
[Cloudflare estate pages](#cloudflare-estate-pages). The other Hetzner surfaces
remain contract surfaces until their adapters are wired; missing coverage
returns `adapter_unconfigured`.

## Commands

| Command | Purpose |
|---------|---------|
| `enclii providers capabilities` | List server-supported provider capabilities |
| `enclii providers github runs|rerun|cancel|secrets|packages|protection` | GitHub Actions, repo secrets, GHCR, branch protection |
| `enclii providers cloudflare credentials|zones|zone-add-apply|zone-settings-apply|web-analytics-apply|dns|dns-apply|redirects|redirect-apply|tunnels|tunnel|tunnels-apply|route-delete|access|r2|r2-bucket|hostnames` | Credential readiness, zones, Web Analytics injection, DNS, edge redirects, tunnels, Access, R2, custom hostnames. `tunnel`, `r2-bucket` and `access` are tenant zero only |
| `enclii providers porkbun credentials|ping|domains|dns|dns-apply|renewals|nameservers|nameservers-apply|auto-renew-apply` | Domain inventory, DNS create fallback, renewal state, auto-renew, registrar delegation — per registrar account |
| `enclii providers hetzner nodes|lb|vswitch|storage|storage-snapshot-apply|storage-protection-apply|storage-snapshot-plan-apply|storage-writer-apply|firewall` | Tenant zero only. Storage Boxes (read, manual snapshot, delete protection, automatic snapshot plan, a subaccount and writer per backup stream); Robot/Cloud nodes, DR LB, vSwitch and firewall are contract-only |
| `enclii providers resend credentials|domains|domain|domain-add-apply|domain-dns-apply|domain-verify-apply|emails|send-test-apply` | Resend transactional email: API key and sender readiness, domain inventory and DNS records, register a domain, apply its DNS records via Cloudflare, trigger verification, recent sends, test send |

## Examples

```bash
enclii providers capabilities
enclii providers github runs madfam-org/digifab-quoting --json
enclii providers github packages madfam-org/enclii --json
enclii providers cloudflare zones --json
enclii providers cloudflare zone-add-apply kalya.app --apply --reason "create Cloudflare zone for newly acquired apex"
enclii providers cloudflare zone-settings-apply kalya.app --apply --reason "apply Enclii HTTPS posture to kalya.app"
enclii providers cloudflare web-analytics-apply example.com --injection off
enclii providers cloudflare dns cotiza.studio
enclii providers cloudflare dns-apply app.example.com --project example --service web --apply --reason "point app host at Enclii tunnel"
enclii providers cloudflare tunnels --json
enclii providers cloudflare tunnel --json
enclii providers cloudflare tunnel <tunnel-uuid> --json
enclii providers cloudflare r2-bucket <bucket> --json
enclii providers cloudflare access <app-id> --json
enclii providers cloudflare r2 my-bucket --json
enclii providers cloudflare r2 my-bucket --days 30 --prefixes backupstore/,pgbackrest/ --json
enclii providers cloudflare tunnels-apply --project example
enclii providers cloudflare tunnels-apply app.example.com --project example
enclii providers porkbun dns-apply crm.phynd.app --domain phynd.app --type CNAME --content c9fac286-497b-4aac-9288-f784a1ea561c.cfargotunnel.com --apply --reason "restore PhyndCRM app host through Enclii"
enclii providers porkbun nameservers-apply phynd.app --nameservers ns1.cloudflare.com,ns2.cloudflare.com --apply --reason "delegate phynd.app to Enclii-managed Cloudflare"
enclii providers porkbun ping --tenant <slug>
enclii providers porkbun domains --tenant <slug>
enclii providers porkbun nameservers-apply <client-domain> --tenant <slug> --nameservers <NS1>,<NS2> --apply --reason "delegate the client apex to its Enclii-managed Cloudflare zone"
enclii providers github rerun 25430873929 --apply --reason "re-run after GHCR token scope fix"
enclii providers resend send-test-apply enclii.dev --to ops@example.com
enclii providers resend send-test-apply enclii.dev --to ops@example.com --apply --reason "confirm enclii.dev sends after DNS verify"
```

## Required Mutation Flags

| Flag | Description |
|------|-------------|
| `--apply` | Execute instead of returning a dry-run plan |
| `--reason` | Audit reason; required with `--apply` |
| `--idempotency-key` | Optional retry key for safely repeating an operation |
| `--project`, `--service` | Enclii scope selectors passed to the operation contract |
| `--namespace`, `-n` | Kubernetes or provider namespace scope |
| `--tenant` | Ecosystem tenant scope; selects per-tenant provider credentials |
| `--json` | Emit machine-readable JSON |

Command-specific flags: `porkbun dns-apply` takes `--domain`, `--name` (both derived from the target when omitted), `--type` (default `CNAME`), `--content` (default: the Enclii tunnel CNAME), and `--ttl`; `porkbun auto-renew-apply` requires `--auto-renew on|off`; `porkbun nameservers-apply` takes `--nameservers`; `resend send-test-apply` requires `--to <email>`, a single bare recipient address (such as `ops@example.com`) that the CLI validates before calling the API and sends as `args.to`. The positional target is the sender domain: the test is sent from that domain's tenant default sender (for example `noreply@<client-domain>` for `<client-domain>`), or from the server's configured sender when the domain belongs to no tenant with one, and the dry-run's `from` is what `--apply` sends. Without a Resend API key or email service the operation answers `adapter_unconfigured` (HTTP `503` on `--apply`) instead of attempting the send. `--to` first shipped in `v1.0.0-alpha.12`; older CLIs reject it as unknown.

## Remaining Adapter Work

- GitHub `rerun` and `cancel` remain contract-only.
- GitHub `packages` now reads GHCR package metadata and recent versions; write
  operations for package visibility/deletion are intentionally out of scope.
- Cloudflare `zones` reads the account's zone inventory. `zone-add-apply`
  creates the zone for an apex domain, and `zone-settings-apply` applies
  Enclii's HTTPS posture to it. For a newly acquired apex the order is
  `zone-add-apply` -> registrar delegation (`providers porkbun
  nameservers-apply`) -> `zone-settings-apply` -> `dns-apply`.
- Cloudflare `dns-apply` creates, updates, or no-ops DNS records when the target
  zone is visible to the configured Enclii Cloudflare account. It blocks with
  `blocked_by_dns_authority` when the apex zone still needs registrar
  delegation/import. For `TXT`/`MX`/`NS`/`SRV`, a record's identity **includes
  its content**, so several records can coexist at one name: an apply whose
  content differs from what is already there ADDS a record rather than
  overwriting one ([#530](https://github.com/madfam-org/enclii/issues/530),
  fixed in [#536](https://github.com/madfam-org/enclii/pull/536)). See
  [Cloudflare DNS apply](#cloudflare-dns-apply).
- Cloudflare `tunnels-apply` reconciles junction hostnames to the in-cluster
  service URL of each junction's service **and environment**; use instead of
  `junctions add` when live tunnel routes drift. It refuses repoints: an UPDATE
  that changes the target service or namespace of a hostname whose live
  backend is serving is labelled `REPOINT (blocked)`, as is any move between
  production and another environment's namespace, and the summary leads with
  `REFUSED`. While any row is blocked the apply writes nothing (HTTP 409).
  `--allow-repoint <hostname>` (repeatable) permits one intended move;
  `--expect-plan <fingerprint>` makes the apply refuse unless the plan is the
  one the dry run showed. Fix wrong bindings with
  [`ops junctions rebind`](ops.md#ops-junctions-rebind). Follow the
  [operator procedure](#cloudflare-tunnels-apply-operator-procedure). Background:
  [junction route reconciliation runbook](../../runbooks/ENCLII_JUNCTION_ROUTE_RECONCILIATION_2026-05-16.md#repoint-guard-and-environment-aware-backends-2026-10-01).
- Cloudflare `tunnel`, `r2-bucket` and `access` are read-only estate reads
  (tenant zero only); see [Cloudflare estate pages](#cloudflare-estate-pages).
  No plan-guarded write to a bucket or an Access application exists yet.
- Cloudflare `hostnames` currently reads DNS-shaped state; full SaaS custom
  hostname inventory is a follow-up.
- Porkbun `dns-apply` currently supports idempotent create/no-op semantics and
  blocks on existing records with different content until explicit update/delete
  support is added.
- Porkbun `nameservers-apply` supports registrar delegation updates through the
  Porkbun credentials of whichever registrar account the operation is scoped to.
- Porkbun credentials are per Porkbun **account**. Domains a client holds in the
  client's own Porkbun login are unreachable with the estate's global key —
  Porkbun answers `INVALID_DOMAIN`, which reads like a typo. Scope such
  operations with `--tenant <id>` or `--project <slug>`; see
  [Porkbun per-tenant credentials](/infrastructure/porkbun-tenant-credentials).
- Porkbun domain `renew` is deliberately not wired: it spends account credit and
  requires the caller to pass the exact current price, so it stays a dashboard
  action. `auto-renew-apply` covers the case that actually causes outages.
- Hetzner nodes, load balancers, vSwitch and firewall are declared but not yet
  backed by clients. Storage Boxes are.

## Cloudflare tunnels-apply: operator procedure

`--allow-repoint`, `--expect-plan` and `ops junctions rebind` ship in CLI
`v1.0.0-alpha.14` and later (released 2026-10-02); older CLIs reject the flags
as unknown. Check with `enclii version` before you start.

The dry run and the apply are **two separate steps with a review between
them**. Never run them back to back, and never paste them as one block.

1. **Dry run.** `enclii providers cloudflare tunnels-apply --project <slug>`
   (or one `<hostname>` with `--project <slug>`). It writes nothing.
2. **Review every row.** Read each `LABEL HOSTNAME LIVE DESIRED ENVIRONMENT`
   line, and each row's `reason` and `environment_source`. Every `UPDATE` and
   `CREATE` must be a change you intend. A summary that starts with
   `REFUSED:` means at least one row is blocked, and the apply will write
   nothing until it is resolved; fix the data, not the route.
3. **Apply the reviewed plan, bound to it.** When the plan is clean, its
   `Next` line is the apply for exactly that plan, carrying
   `--expect-plan <fingerprint>`. The server re-plans and refuses, writing
   nothing, if the plan changed since your dry run. Pass
   `--allow-repoint <hostname>` only for a move you reviewed, one hostname at
   a time.
4. **Rebind junctions first when a project's hostnames are served by more than
   one service or environment** (for example web, API and admin services, or
   production and staging). Preview each change with
   `enclii ops junctions rebind <hostname> --project <slug> --to-service <svc> --environment <env>`
   (a dry run; `live_matches: true` means the live route already serves that
   binding), apply it with `--apply --reason`, and then start again at step 1.
   A rebind changes data only; the route follows through the next reviewed
   `tunnels-apply`.

```bash
# Step 1: dry run. Read every row before going further.
enclii providers cloudflare tunnels-apply --project example

# Step 3, a separate decision taken after the review: the Next line of a
# clean plan, pinned to the plan you reviewed.
enclii providers cloudflare tunnels-apply --project example \
  --expect-plan <fingerprint-from-the-dry-run> --apply --reason "<why>"
```

## Cloudflare DNS apply

Apply or dry-run Cloudflare DNS through Enclii instead of provider UI/API calls.

```bash
enclii providers cloudflare dns-apply app.example.com --type CNAME --content <TUNNEL_CNAME>
enclii providers cloudflare dns-apply app.example.com --type CNAME --proxied true --apply --reason "route customer domain through Enclii"
```

Without `--apply`, the command requests a dry-run plan. With `--apply`, `--reason` is required.

### Several records of one type at one name

A name can hold more than one `TXT`, `MX`, `NS`, or `SRV` record, and usually
should: an apex `TXT` name carries an SPF record *plus* every provider's
verification token, and mail providers ship an `MX` pair. For those four types
a record's identity is **name + type + content**, so:

| Live state at that name+type | Plan |
| --- | --- |
| nothing | `create` |
| same content, same proxied/priority | `noop` |
| different content | `create` — the existing records are untouched |
| different content, with `--replace` | `update` — overwrites one existing record |

The dry-run plan is what the apply executes; both read the live set once and
decide from the same function. The response names every record already at that
name (`existingRecordsAtName`) so an add shows what it is joining and a
`--replace` shows what it is choosing between.

`CNAME` (and `A`/`AAAA`) keep single-record semantics: a `dns-apply` against a
name that already has one is an `update` of that record, which is what
repointing a host means.

```bash
# Proton verification TXT and SPF TXT coexist at the apex — no --replace, no dashboard.
enclii providers cloudflare dns-apply example.com --type TXT \
  --content 'protonmail-verification=<token>' --apply --reason "Proton domain ownership"
enclii providers cloudflare dns-apply example.com --type TXT \
  --content 'v=spf1 include:_spf.protonmail.ch ~all' --apply --reason "Proton SPF"
```

`--replace` is the deliberate, auditable way to overwrite a record's value — a
rotated verification token, say. It overwrites exactly one record and warns
about both the value it destroys and the records at that name it leaves alone.
Like `--allow-pending-zone`, it accepts only a literal `true`.

:::warning Fixed in #536 — read this if you are following an older runbook

Before [#536](https://github.com/madfam-org/enclii/pull/536), a record was keyed
by name + type only, so a second `TXT` or `MX` at one name was applied as a
destructive `update` of the first: the dry-run said `create`, the apply said
`updated`, and the earlier record was gone
([#530](https://github.com/madfam-org/enclii/issues/530) — on 2026-09-07 an SPF
TXT destroyed a live Proton ownership TXT). Any runbook step that says "add the
second TXT/MX in the Cloudflare dashboard as break-glass" is obsolete; use
`dns-apply`.

:::

### MX priority

`--priority` is a first-class flag. The pre-#536 form — the preference typed
into `--content` as `"10 host"` — still works and is split back out server-side,
so existing runbooks keep working; `--priority` wins when both are given. The
response reports which was used (`priority_source: argument | content`).

```bash
# The standard provider MX pair, both through Enclii.
enclii providers cloudflare dns-apply example.com --type MX --priority 10 \
  --content mail.protonmail.ch --apply --reason "primary MX"
enclii providers cloudflare dns-apply example.com --type MX --priority 20 \
  --content mailsec.protonmail.ch --apply --reason "backup MX"

# Equivalent, back-compat form.
enclii providers cloudflare dns-apply example.com --type MX \
  --content '10 mail.protonmail.ch' --apply --reason "primary MX"
```

An `MX`/`SRV` create with no priority at all defaults to `10` and says so
(`priority_defaulted: true`). A priority that is not a number in `0..65535` is
refused as `invalid_request` rather than silently defaulted. Priority `0` is a
legal preference and is preserved.

Before #536, an MX apply reached Cloudflare with no `priority` field at all —
Cloudflare rejects that with HTTP 400, and every provider error below the
handler was rendered as `502`, so the apply failed deterministically with no
message. That is fixed; see below for how errors read now.

### Reading a failure

`dns-apply` no longer answers `502` for a record Cloudflare refused:

| Status | Meaning |
| --- | --- |
| `400 invalid_request` | an argument was malformed (e.g. a non-numeric `--priority`) |
| `422 provider_apply_failed` | Cloudflare rejected the record; the summary and warnings carry Cloudflare's own message |
| `409 provider_apply_failed` | a record with that content already exists at that name |
| `424 blocked_by_dns_authority` | the zone is not delegated/visible, or the token cannot see it |
| `502 provider_read_failed` / `provider_apply_failed` | the provider was genuinely unreachable or answered something unparseable — a `502` still does not say whether the write landed, so re-read the zone before retrying |

Worked example (Proton Mail, plus coexistence with Resend), the verified brand-host
onboarding sequence, and the post-NS-switch resolver caveat:
[Domain and email DNS onboarding](/runbooks/DOMAIN_AND_EMAIL_DNS_ONBOARDING).

## Cloudflare zone settings apply

Run after the zone goes **active** (a `pending` zone has no settings to read).
Applies Enclii's HTTPS posture as a set — `always_use_https=on`,
`automatic_https_rewrites=on`, `min_tls_version=1.2` — because they are only
meaningful together.

```bash
enclii providers cloudflare zone-settings-apply example.com --apply --reason "apply Enclii HTTPS posture"
curl -sSI http://example.com/ | head -1   # expect: HTTP/1.1 301 Moved Permanently
```

`zone_absent` in the dry-run means the zone was never created — run
`zone-add-apply` first. A setting reported `not-editable` is a zone-plan
limitation, not a failure.

## Cloudflare Web Analytics injection

Cloudflare enables Web Analytics on proxied zones by default and injects its
beacon (`static.cloudflareinsights.com/beacon.min.js`) into the HTML a browser
receives. A site whose Content-Security-Policy allows only its own scripts
blocks it: every page logs a CSP error and nothing is measured.

Two fields decide it, and `web-analytics-apply` sets both, in this order:

1. The zone setting `rum` (`on`, `off` or `manual`), the switch the edge
   follows.
2. The `auto_install` field of the account's Web Analytics site for the zone,
   the mode the dashboard lists ("Automatic setup" or "JS Snippet
   installation").

Setting only the second does not stop the injection: on 2026-12-19 (UTC) a zone
kept the beacon for 28 minutes with `auto_install` false and `rum` still `on`.

```bash
enclii providers cloudflare web-analytics-apply example.com --injection off
enclii providers cloudflare web-analytics-apply example.com --injection off --apply --reason "CSP blocks the injected beacon"
curl -s -A 'Mozilla/5.0' https://example.com/ | grep -c cloudflareinsights   # expect 0 (allow a few minutes)
```

The injection only reaches browser-like requests, so check with a browser user
agent. `--injection on` turns both back on. The target must be the zone's apex,
because both fields cover the whole zone. If the zone switch does not move,
the apply stops before the site and reports a failure; after the site write it
reads `rum` again, because Cloudflare couples the two. `manual` (a
hand-installed snippet) counts as off. Cloudflare's API lists it without
defining it, but its docs map that mode to a snippet installed by hand, and
`rum` reads it after being switched off while the site is in snippet mode; a
zone in that state served no beacon. The browser-UA check stays the proof.
Turning injection on from `manual` is named in the dry run. A value outside
`on`, `off` and `manual` is a read failure. The operation does not
create or delete Web Analytics sites. Cloudflare does not document whether the
site update keeps fields it is not sent: the apply warns if the site's
measuring flag changed, and the EU exclusion, which the API cannot read, is
worth checking in the dashboard after turning injection back on. A zone with
no Web Analytics site gets only its `rum` switched (`on` answers
`site_absent`). The operation needs platform rank, as it writes an
account-level site for any zone in the account.

The token needs **Zone Settings: Edit** (for `rum`) and **Account Settings:
Read** and **Edit** (for the site; Cloudflare accepts only Read for listing
sites). A dry run that answers `provider_read_failed` with a refused token
names the permission to add.

## Cloudflare redirects

`redirects` lists what a zone already redirects: its Redirect Rules, in order,
and any Page Rule with a Forwarding URL action. The target is any hostname in
the zone.

```bash
enclii providers cloudflare redirects example.com --json
```

`redirect-apply` creates or replaces the Redirect Rule for one host. It is a dry
run until `--apply --reason` is given, and the apply executes the plan the dry
run printed. It needs the platform operator rank, for the dry run too; the
`redirects` read keeps the admin role guard of its neighbours.

```bash
enclii providers cloudflare redirect-apply old.example.com --to https://new.example.com
enclii providers cloudflare redirect-apply old.example.com --to https://new.example.com --apply --reason "host moved to new.example.com"
curl -sSI "https://old.example.com/some/path?x=1" | grep -i '^HTTP/\|^location'
```

`--include-subdomains` extends the match to every name under the host, which is
the form an alias domain needs. `--status` is `301` (default) or `302`.
`--preserve-path` and `--preserve-query` default to on. `--allow-pending-zone`
stores the rule in a zone that is not delegated yet. `--replace` overwrites the
rule this operation wrote for the host. `--allow-live-records` permits a rule
that captures DNS records which are not placeholders.

The plan names what the rule would capture: the hostnames Enclii services
declare under its match (`declaredHostnames`) and the zone's A, AAAA and CNAME
records it matches (`capturedRecords`, each marked `placeholder` or not). A
placeholder is an A or AAAA record in a documentation range (`192.0.2.0/24`,
`198.51.100.0/24`, `203.0.113.0/24`, `2001:db8::/32`) or the discard prefix
`100::/64`. The destination must be `https`, name a hostname (no port, no IP
address), and sit in a zone the provider credential can see.

| Status | Meaning |
|---|---|
| `noop` | the same redirect already exists; `served_by` says whether a Redirect Rule or a Page Rule answers |
| `ready_to_apply` | the plan is a `create` (appended at the listed `position`) or, with `--replace`, an `update` in place |
| `409 declared_service_hostname` | the host, a declared wildcard over it, or with `--include-subdomains` a name under it, is a hostname an Enclii service declares; no flag overrides this |
| `409 live_records_captured` | the rule would capture an A, AAAA or CNAME record that is not a placeholder; `--allow-live-records` permits it |
| `409 destination_not_allowed` | the destination is not `https`, carries a port, is an IP address, or is in no zone the credential can see |
| `409 replace_required` | a different Redirect Rule in one of the two forms this operation writes already answers for the host; `--replace` overwrites it |
| `409 rule_not_managed_by_enclii` | one other rule names the host but is not in a form this operation writes (several hosts, a path condition, a hand-written subdomain match); `--replace` does not apply, change it by hand |
| `409 ambiguous_existing_rules` | several rules name the host; reduce them to one by hand |
| `409 shadowed_by_existing_rule` | an earlier rule for a parent domain's subdomains already matches the host, so an appended rule would never answer |
| `409 blocked_by_page_rule` | a Page Rule forwards the host somewhere else, or carries the query string when `--preserve-query=false` was asked, and a Redirect Rule would take it over |
| `409 redirect_ruleset_exists` | the zone was read as having no Redirect Rules, the provider refused to create the ruleset, and a second read shows one exists now; nothing was written, read again. A refusal for any other reason (the zone still has no ruleset) is `provider_apply_failed` with the provider's message |
| `400 invalid_request` | an argument was refused: not a hostname, a destination with a query string, a redirect that would loop |
| `424 blocked_by_dns_authority` | the zone is not active or not visible to the token |
| `424` / `502 provider_read_failed` | the zone's rules, Page Rules or DNS records, or the destination's zone, could not be read, so nothing was planned |
| `503 declared_hostnames_unreadable` | the hostnames Enclii services declare could not be read, so nothing was planned |

The operation writes Redirect Rules only; Page Rules are read and never changed.
A zone's first Redirect Rule is written by creating the zone's redirect ruleset,
which the provider refuses when one exists; the list is never replaced. The host
must keep a proxied DNS record, since a rule only answers a request that reaches
the edge. Procedure and preconditions:
[Domain and email DNS onboarding](/runbooks/DOMAIN_AND_EMAIL_DNS_ONBOARDING).

## Cloudflare route delete

`route-delete` retires one public hostname from the platform tunnel
(`ENCLII_CLOUDFLARE_TUNNEL_ID`): it removes every ingress rule for the hostname
and deletes the hostname's DNS records that point at that tunnel. Use it when a
product or console goes away and its name should stop resolving to the tunnel.
It needs the platform operator rank, for the dry run too.

```bash
enclii providers cloudflare route-delete old.example.com
enclii providers cloudflare route-delete old.example.com --apply \
  --expect-plan <plan_fingerprint> --reason "retired with the product"
```

The dry run prints the rules it would remove (`routes_to_remove`), the records it
would delete (`records_to_delete`), the tunnel's `config_version`, and a
`plan_fingerprint`. The apply re-reads the same state and executes only that
plan. The catch-all rule is never touched; TXT, MX and other record types at the
name are not read or changed.

| Status | Meaning |
|---|---|
| `noop` | no rule for the hostname and no record pointing at the tunnel: already retired |
| `ready_to_apply` | the plan removes the listed rules and records |
| `409 refused_declared_hostname` | an Enclii service or junction declares the hostname; retire it there |
| `409 refused_foreign_record` | the name has an A, AAAA or CNAME record that does not point at the platform tunnel (`foreign_records`) |
| `409 refused_no_catch_all` | the tunnel configuration does not end with a catch-all rule, so it is not written back |
| `400 plan_required` / `409 plan_changed` | the apply needs the reviewed `--expect-plan`, and is refused when the plan moved |
| `502 partially_applied` | the route was removed but a record delete failed; `route_removed` and `records_deleted` say what changed |

## Cloudflare R2 usage

`enclii providers cloudflare r2 [bucket]` reads R2 usage from Cloudflare's
GraphQL Analytics API, for one bucket or (with no argument) the whole account.
Read-only. Platform rank: it answers for the platform's whole Cloudflare
account, any bucket.

```bash
enclii providers cloudflare r2 my-bucket --json
enclii providers cloudflare r2 my-bucket --days 30 --json
enclii providers cloudflare r2 my-bucket --since 2026-11-28T00:00:00Z --until 2026-12-05T00:00:00Z --json
```

| Section of `data.usage` | What it holds |
|-------------------------|---------------|
| `totals` | Requests in the period; Class A split into `class_a_list` and `class_a_write`; Class B, free and `unknown_class`; `list_share_of_class_a`; Class A scaled to thirty days (an extrapolation) |
| `by_action` | Every call type (`ListObjects`, `PutObject`, `HeadObject`, …) with its billing class, kind and outcome |
| `by_status_code` | Response status codes per call type (where the 404s are) |
| `hourly` | One row per UTC hour (Class A, its listings and writes, Class B, 404s), the distribution of hourly Class A, and the average per hour of the day |
| `by_storage_class` | Tried, and reported as unavailable with Cloudflare's own answer when the dataset has no such field |
| `by_prefix` | Only with `--prefixes`: operations whose object name starts with each literal prefix |
| `storage` | The bucket's latest object count, pending multipart uploads and stored bytes |

What Cloudflare offers, as its documentation stood on 2026-12-05
([R2 metrics and analytics](https://developers.cloudflare.com/r2/platform/metrics-analytics/),
[R2 pricing](https://developers.cloudflare.com/r2/pricing/)):

- The operations dataset documents the call type, the outcome, the response
  status code, the bucket, the object name and the time. Classes follow the
  pricing page; a call type it does not list is counted as `unknown_class`.
- **No breakdown by key prefix is offered.** There is no prefix dimension.
  `--prefixes` filters on the object name instead, and a listing may carry no
  object name, so `class_a_not_under_any_prefix` is reported next to the rows.
- **No storage-class and no hourly dimension are documented.** The read asks
  for both. If the hourly one is refused it reads each hour with its own time
  filter (`hourly.method` says which), for periods of up to 7 days; if the
  storage-class one is refused the section says so. A rate limit or a server
  fault is reported as such and is never retried that way.
- Cloudflare answers at most 31 days per read.
- The sections after `by_action` are read at once, within 24 seconds in all. A
  section that does not answer in time says so in its `detail`; the others are
  returned.
- Counts include failed requests. Cloudflare bills some failures and not
  others, so an invoice can be lower than `class_a`.

| Flag | Description |
|------|-------------|
| `--days` | Days to read, ending at the last whole UTC hour (default 7, at most 31) |
| `--since`, `--until` | The period as RFC 3339 instants, instead of `--days` |
| `--prefixes` | Literal key prefixes, comma-separated, at most 12; `%`, `_` and `\` are refused, and so are prefixes that overlap (they would count the same operations twice) |

The read authenticates with a read-only token that Switchyard mints and keeps
in Vault itself, never with the token it provisions with. Until that token
exists the answer is `adapter_unconfigured`; provision it once with
[`enclii ops secrets provision-cloudflare-analytics`](ops.md#ops-secrets-provision-cloudflare-analytics).

## Cloudflare estate pages

Every tunnel, R2 bucket and Access application of the platform's Cloudflare
account has its own page in Dispatch and its own read on the CLI. Like the
hetzner provider, the three reads answer to **tenant zero only**: the platform
rank and membership of the team `ENCLII_TENANT_ZERO_TEAM` names. With no
argument each lists the account's resources of its kind; with one it reads that
resource section by section. Ids come from Cloudflare at request time.

```bash
enclii providers cloudflare tunnel --json                  # every tunnel, the platform tunnel first
enclii providers cloudflare tunnel <tunnel-uuid> --json    # one tunnel
enclii providers cloudflare r2-bucket --json               # every bucket
enclii providers cloudflare r2-bucket <bucket> --json      # one bucket
enclii providers cloudflare access --json                  # every Access application
enclii providers cloudflare access <app-id> --json         # one application
```

| Page | Dispatch | Health | Usage against limits | What depends on it |
|------|----------|--------|----------------------|--------------------|
| Tunnel | `/providers/cloudflare/tunnels/<uuid>` | Cloudflare's status; each connector (cloudflared process) with its edge connections, data centres, version, and whether it runs the current configuration version | Connectors against the 25 replicas per tunnel; configuration size against 1 MB | Each route: hostname, origin (namespace/service:port for an in-cluster backend), and whether a junction or a custom domain declares the hostname |
| R2 bucket | `/providers/cloudflare/r2-buckets/<name>` | Location, storage class, whether it is publicly readable (its r2.dev URL, its custom domains), the latest stored size, this month's errors | This calendar month (UTC): the account's Class A and Class B operations and stored bytes against R2's free monthly allowance, with this bucket's share | Secrets in the cluster that bind the bucket (provisioned by Enclii or by hand), pgBackRest repositories and Longhorn backup targets that write to it |
| Access application | `/providers/cloudflare/access-apps/<id>` | Whether a policy lets everyone in, how many allow, session length, identity providers | Domains against 50 per application; rules against 1,000 per application (and applications against 500 per account on the list) | Each hostname it secures, the platform tunnel route that serves it, and what in Enclii declares it; the custom domains whose Zero Trust setting created it |

Limits are Cloudflare's published account defaults
([account limits](https://developers.cloudflare.com/cloudflare-one/account-limits/),
[R2 pricing](https://developers.cloudflare.com/r2/pricing/), read 2026-12-16).
Cloudflare can raise one for an account, which its API does not report.

A section that cannot be read is reported in place with its error; the others
are returned. A hostname nothing declares on the platform tunnel, a connector
behind the configuration, a single connector, a public bucket and an
application open to everyone are each named in a warning. Connectors' host
addresses (`origin_ip`) are never decoded or returned.

**Operations.** The pages are read-only. Each lists the operations Enclii has
for the resource and where they run: the platform tunnel's route
reconciliation (`tunnels-apply`, [procedure](#cloudflare-tunnels-apply-operator-procedure))
and the audited restart of its connectors
([`ops pods restart deployment/cloudflared -n cloudflare-tunnel`](ops.md#ops-pods-restart));
the bucket's usage read ([`r2`](#cloudflare-r2-usage)). Changes to a bucket or
an Access application are not Enclii operations yet.

**Credentials.** The reads use switchyard-api's own Cloudflare token, the one
domain sync and tunnel routes use, and the bucket's usage reads with the
read-only analytics token, as `r2` does. A refusal names the permission the
read needs (`Account > Cloudflare Tunnel > Read`,
`Account > Workers R2 Storage > Read`, `Account > Access: Apps and Policies >
Read`); the account holder adds it to that token. Without the analytics token
the bucket page shows everything but usage and says how to provision it.

## Hetzner Storage Boxes

The hetzner provider is the operating organization's own estate, so the
server answers it to **tenant zero only**: the caller needs the platform rank
and membership of the team whose slug `ENCLII_TENANT_ZERO_TEAM` names. With
that variable unset or malformed every hetzner call is refused, and the Provider Hub catalog
does not list the provider to anyone else. Dispatch shows the same data at
`/providers/hetzner` and one page per box at
`/providers/hetzner/storage-boxes/<id>`.

```bash
enclii providers hetzner storage --json            # every box the token's project holds
enclii providers hetzner storage <box-id> --json   # one box, section by section
```

| Section of `data` (one box) | What it holds |
|-----------------------------|---------------|
| `storage_box` | Type, location, status, access settings, snapshot plan, delete protection, as Hetzner returns them |
| `usage` | Bytes used (data and snapshots) against the type's quota, and the share used |
| `snapshots` | Every snapshot, manual and automatic, with counts against each limit and the latest one's age |
| `subaccounts` | Each subaccount, its home directory and access settings, against the limit |
| `folders` | The top-level folder names (Hetzner returns names only, no sizes or times) |
| `streams` | Per backup stream (`pgbackrest`, `longhorn`, `cluster-state`, `secrets-backup`): whether its folder is on the box; for `pgbackrest` and `cluster-state`, whether a writer is enrolled (`enrollment`); whether a writer actually writes to the box (an enrolled subaccount in use, a pgBackRest sftp repository in `data/pgbackrest-config`, a Longhorn backup target); and its freshness, measured from the writer's own report of its last successful write: `fresh`, `stale` (older than the writer's schedule allows), `unmeasured` (a writer writes here but has reported no write yet), `no_writer` or `unknown` |
| `ssh_keys` | Not readable: the Hetzner API cannot list or change a box's authorized keys once it exists. Writers get their own subaccount and key; the main account's keys are not managed by Enclii |

A section that cannot be read is reported in place with its error; the others
are returned. A folder on the box that no writer refreshes is named in a
warning.

### Operations

Each is a dry run unless `--apply`, takes the box id as the target, and executes
only the reviewed plan: the apply is refused without `--expect-plan` set to
the dry run's `plan_fingerprint`, and refused again if the box changed since.

```bash
enclii providers hetzner storage-snapshot-apply <box-id> --description "before the restore drill"
enclii providers hetzner storage-snapshot-apply <box-id> --description "before the restore drill" \
  --apply --expect-plan <plan_fingerprint> --reason "..."

enclii providers hetzner storage-protection-apply <box-id> --delete-protection on
enclii providers hetzner storage-protection-apply <box-id> --delete-protection on \
  --apply --expect-plan <plan_fingerprint> --reason "..."

enclii providers hetzner storage-snapshot-plan-apply <box-id> --max-snapshots 7 --hour 3 --minute 0
enclii providers hetzner storage-snapshot-plan-apply <box-id> --max-snapshots 7 --hour 3 --minute 0 \
  --apply --expect-plan <plan_fingerprint> --reason "..."
```

A snapshot is refused when the box already holds its type's manual-snapshot
limit; Enclii never deletes snapshots. Turning protection on when it is on is
a `noop`.

`storage-snapshot-plan-apply` enables the box's automatic snapshot plan or
changes it; a box has one plan at most, and Hetzner replaces it on every
change. The plan runs in UTC: `--hour` and `--minute` are required, with
`--day-of-week` (1 Monday to 7 Sunday, or a weekday name) for a weekly plan or
`--day-of-month` (1 to 31) for a monthly one, never both; neither means every
day. Hetzner keeps the newest `--max-snapshots` automatic snapshots and deletes
the oldest beyond that, so:

- a plan that keeps fewer automatic snapshots than the box already holds is
  refused with `would_delete_snapshots`: it would delete snapshots that exist
  today. Lower it in the Hetzner Console if that is intended;
- `--max-snapshots` above the box type's automatic snapshot limit is refused;
- the same schedule as the current plan is a `noop`.

### Writers: one subaccount per backup stream

```bash
enclii providers hetzner storage-writer-apply <box-id> --stream cluster-state
enclii providers hetzner storage-writer-apply <box-id> --stream cluster-state \
  --apply --expect-plan <plan_fingerprint> --reason "..."
```

`storage-writer-apply` gives `pgbackrest` or `cluster-state` its own
subaccount, home directory the stream's folder, SSH only and not reachable
from outside Hetzner's network (owner rulings IR-7 and IR-10). Enclii
generates the password and the writer's SSH key server-side and keeps them in
Vault (`secret/enclii`, `storage_box_<stream>_*`) before it creates anything,
logs in once with the password over SSH on port 23 to install the key (pgBackRest's SFTP
repositories authenticate with a key only, and Hetzner keeps a subaccount's
authorized keys in its own home directory), pins the box's host keys, and
syncs the writer's ExternalSecrets. No person sees the credentials, and the
password never reaches the cluster. The plan is `create`, `resume` (an
enrollment cut short: Vault already holds the credential) or `noop`. A
subaccount labelled for the stream whose password Vault does not hold is
refused (`subaccount_without_credential`): Enclii never resets or deletes a
subaccount. Procedure, repo2 activation and the node-key retirement (IR-6):
[`docs/runbooks/STORAGE_BOX_WRITERS.md`](../../runbooks/STORAGE_BOX_WRITERS.md).

What Enclii may change on a box is the owner's ruling IR-5 (internal-devops
RFC 0102): a manual snapshot, delete protection and the snapshot plan, plus
creating a writer's subaccount (IR-7). Never a rollback, a snapshot delete, a
type change, the box's access settings, disabling the plan, resetting or
deleting a subaccount, or deleting the box; those stay in the Hetzner Console.

### Credentials

Two Vault-held Hetzner Console API tokens, read at request time and never
returned: `enclii/hetzner-storage-read` (Console permission "Read") for every
read and every dry run, and `enclii/hetzner-storage-write` ("Read & Write")
used only at apply time. Hetzner has no API that mints a Console token, so
neither can be generated by Enclii: the account holder creates each once in
the Hetzner Console project that holds the box and enters it with
`enclii secrets intake <target>`, which writes it straight to Vault. Until a
token exists, the operations that need it answer `adapter_unconfigured` and
name the intake target.

## Cloudflare credential readiness

```bash
enclii providers cloudflare credentials --json
```

This is a contract-read surface for provider credential readiness. Treat it as advisory until the server-side endpoint returns concrete configured/missing provider keys.
