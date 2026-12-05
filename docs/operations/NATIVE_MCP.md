# Native MCP (cost ledger reads)

> Last Updated: 2026-12-04

`POST /mcp` on Enclii's API host (`api.enclii.dev`, switchyard-api) is a
native [Model Context Protocol](https://modelcontextprotocol.io) endpoint.
Agents and agent fleets use it to read what the cost ledger needs from
Enclii: Waybill's daily resource ledger. It serves **usage and requests
only, never money**. There is no node cost yet.

It is **off by default**. With `ENCLII_MCP_ENABLED` unset or `false`, the
route is not registered and answers 404. The owner turns it on (see
[Enabling it](#enabling-it-owner-steps)); agents never do.

This is Enclii's part of wave A2 of RFC 0051 (native MCP per platform, the
COGS slice of P1, private `internal-devops` repo).

Code:

| Path | What |
| --- | --- |
| `apps/switchyard-api/internal/mcp` | Protocol, gates, audit line, rate limit |
| `apps/switchyard-api/internal/waybillmcp` | The tools, the coverage contract, the drift guard |
| `apps/switchyard-api/internal/api/mcp_routes.go` | Mounting and the switch |
| `apps/switchyard-api/internal/auth/jwt_machine.go` | Janua machine-token signature and claim verification |
| `apps/waybill/http-routes.json` | Waybill's published route list, which the drift guard reads |

## Why the endpoint is on switchyard-api

RFC 0051 puts `/mcp` on each platform's own API host. Waybill has no public
route of its own: its Service is reachable only in-cluster, from
switchyard-api, Prometheus, Roundhouse and Weighbridge (NetworkPolicy
`waybill-ingress`). It also verifies no Janua token. Its `/api/v1` group is
open in-cluster until enclii#907 adds the service key. Enclii's API host is
switchyard-api, which already reaches Waybill for the billing proxy
(`/v1/projects/:slug/billing/*`).

So the MCP lives on switchyard-api. Each tool calls the Waybill route it
covers, with the billing proxy's base URL (`ENCLII_WAYBILL_BASE_URL`) and
service key (`ENCLII_WAYBILL_INTERNAL_API_KEY`, sent as `X-API-Key` when
set). Waybill's own handler parses and validates every argument. There is
no second implementation and no back door. No new network path exists:
`switchyard-api-waybill-egress` and `waybill-ingress` already allow it.

## Transport

- Streamable HTTP, JSON-RPC 2.0. MCP revisions `2025-11-25` (preferred),
  `2025-06-18` and `2025-03-26`.
- Stateless: no `Mcp-Session-Id`, no server-sent streams. Every response is
  one `application/json` body. `GET` and `DELETE /mcp` answer 405.
- Methods: `initialize`, `ping`, `tools/list`, `tools/call`. Notifications
  answer 202. Batches are refused (400).
- Request bodies are `application/json` (415 otherwise), at most 64 KiB (413).

## Who may call it

Only **Janua machine tokens** (`client_credentials`) use this endpoint. Send the
token as an `Authorization: Bearer` header. Switchyard requires an RS256
signature from the token's named key in `ENCLII_EXTERNAL_JWKS_URL`, an expiry,
the configured issuer (`ENCLII_EXTERNAL_ISSUER`) and the API's existing
audience (`ENCLII_JANUA_AUDIENCE`).

| Condition | Answer |
| --- | --- |
| Browser `Origin` header present | 403 `origin_not_allowed` |
| Missing bearer, invalid signature, missing or expired expiry, or wrong issuer or audience | 401 with `WWW-Authenticate: Bearer realm="enclii-mcp"` |
| Missing canonical machine identity | 403 `machine_token_required` |
| Client ID or either org claim differs from its explicit binding | 403 `client_binding_not_allowed` |
| Token lacks the exact `enclii-cogs:read` scope | 403 `insufficient_scope` |
| Client exceeds its rate | 429 with `Retry-After` |

A machine identity requires an access token with `token_use=client_credentials`,
`actor_type=service_account`, and `sub=service-account:<client_id>` with an
explicit `client_id`. Both signed `org_id` and `tenant_id` must equal the
organization configured for that exact client. The ledger covers every
namespace, so bind only approved clients for the platform operator's
Janua organization.

Production's existing audience is shared across Janua clients. The explicit
client-and-organization binding and the reserved `enclii-cogs:read` scope
restrict this route to the approved consumers. A dedicated audience for the
Enclii API would require a separate migration of CLI and session tokens.

## Tools

Both tools are read-only (`readOnlyHint: true`). There are no write tools.
Tool names follow Anthropic's `^[a-zA-Z0-9_-]{1,64}$`, which has no dots.
The RFC 0051 catalog names lead each tool's `title`.

| Tool (title) | Arguments | Returns | Same read as |
| --- | --- | --- | --- |
| `usage_resource_daily` (`usage.resource_daily`) | `from`, `to` (civil dates `YYYY-MM-DD`, both inclusive, required, at most 62 days), `namespace?`, `cluster?` | `{from, to, timezone, captures, uncaptured_dates, rows}`: per day, node, namespace, workload and container, CPU core-hours and memory GiB-hours used, requested and limit, p95/max, pod and sample counts, coverage | `GET /api/v1/resource-usage/daily` (Waybill) |
| `usage_node_daily` (`usage.node_daily`) | `from`, `to` (as above), `cluster?` | `{from, to, timezone, captures, uncaptured_dates, nodes}`: per day and node, allocatable, requested and used CPU and memory, p95/max, pod and sample counts, coverage | `GET /api/v1/resource-usage/nodes/daily` (Waybill) |

- Days in `uncaptured_dates` have no data yet. They are not zeros.
  `captures` says how much of each captured day Prometheus held.
- The HTTP routes default `from`/`to` to the week ending yesterday. The
  tools require both, so every answer names its period.
- The output contains only fields in the tool's schema. A wrong shape or a
  missing required field at any depth rejects the whole Waybill response.
- An argument the caller can fix comes back as a tool result with
  `isError: true`. That covers an unknown argument, a malformed date, and
  every 400 from Waybill's handler (from after to, more than 62 days, a bad
  namespace or cluster). An answer larger than 4 MiB is refused the same
  way, with a request to narrow the range or pass `namespace`.
- An unknown tool is JSON-RPC `-32602`. A Waybill failure (unreachable, 5xx,
  key refused, malformed JSON or schema mismatch) is HTTP 500 with `-32603`.

## Coverage contract and drift guard

`apps/switchyard-api/internal/waybillmcp/coverage.go` classifies each
COGS-relevant route as COVERED by a tool or EXEMPTED with a reason:

- **Waybill:** every route except `/health` and `/ready`. The two
  resource-usage reads are COVERED. Event ingest, per-project metering,
  list-priced spend, estimates, invoices, plans and budgets are EXEMPTED.
- **switchyard-api:** every route with a `usage`, `billing`, `cost(s)`,
  `invoices`, `budgets`, `resource-usage` or `convergence` path segment.
  `/v1/usage*`, the billing proxy, the Dhanam checkout and
  `/v1/admin/costs*` are all EXEMPTED. They serve people under session
  RBAC, move money, or are hand-entered allocations.

The guard (`coverage_test.go`) fails CI when:

- a Waybill route, or a switchyard usage/billing/cost route, is added
  without an entry, or an entry matches no route;
- a tool covers no route, or a COVERED route is not a GET;
- a tool's arguments differ from the query parameters Waybill publishes for
  its route;
- a tool's output fields differ from the response fields Waybill publishes.

Switchyard cannot import the Waybill module, so Waybill publishes
`apps/waybill/http-routes.json`. Waybill's own test
(`internal/api/http_routes_manifest_test.go`) keeps that file equal to its
router, its handlers' query parameters and its response types. CI tests
every Go module on every PR, so a Waybill change runs both checks.

## Audit and limits

- Requests that reach the MCP handler emit one `mcp.call` record. It includes
  the verified binding's `mcp_client_id` and `org_id`, bounded method and
  tool names, outcome, latency, status, and the SHA-256 of canonical
  arguments. The record excludes raw arguments, tokens and upstream errors.
- Metrics: `enclii_mcp_calls_total{method,tool,outcome}` and
  `enclii_mcp_call_duration_seconds{method,tool}`, on the existing
  in-cluster `/metrics`.
- Rate limit per Janua client (token bucket): `ENCLII_MCP_RATE_PER_MINUTE`
  (default 60) and `ENCLII_MCP_BURST` (default 10). The API's global
  per-address limiter still applies.

## Configuration

| Variable | Default | Meaning |
| --- | --- | --- |
| `ENCLII_MCP_ENABLED` | `false` | Mounts `POST /mcp`. Off: 404. |
| `ENCLII_MCP_READ_CLIENTS` | empty | Comma-separated `client_id@organization_id` pairs. Use opaque Janua client IDs and canonical organization UUIDs. An empty, duplicate or malformed binding list leaves the route unmounted. |
| `ENCLII_MCP_RATE_PER_MINUTE` | `60` | Sustained calls per minute per client. |
| `ENCLII_MCP_BURST` | `10` | Calls a client may make at once. |

The route also stays unmounted if the Janua verifier lacks its JWKS URL,
issuer or audience, or if `ENCLII_WAYBILL_BASE_URL` is missing.

## Enabling it (owner steps)

These steps belong to the owner or the platform. No agent runs them (RFC 0051
M6).

1. Verify Janua's reserved `enclii-cogs:read` scope and obtain the exact issued
   opaque client ID and platform operator organization ID for the consumer
   approved for release. The catalog already declares the separate Selva and
   ops-agent confidential clients. A catalog declaration alone is not evidence
   that a credential has been issued or delivered.
2. Verify the Waybill service key is delivered to Switchyard and enforced on
   the Waybill API. The delivery and enforcement are tracked by
   [#906](https://github.com/madfam-org/enclii/pull/906) and
   [#907](https://github.com/madfam-org/enclii/pull/907).
3. Set `ENCLII_MCP_READ_CLIENTS` to the reviewed exact bindings and
   `ENCLII_MCP_ENABLED=true` in the production environment. Enable only after
   reviewing the MCP release and the client evidence for the specific consumer.
4. From that client, call `initialize`, `tools/list` (two entries), and
   `usage_node_daily` for yesterday. Check `mcp.call` and
   `enclii_mcp_calls_total`.

To turn it off, unset the variable or set it to `false`. The route answers
404 again.

## Follow-ups

- Node cost: `cost_line` from the provider invoice, its daily accrual and
  its allocation to workloads (RFC 0049 Phase 2, RFC 0050 digital COGS).
  When that ships, a cost tool covers it, and `/v1/admin/costs*` is
  reconsidered.
- Phase B: an RFC 8707 protected resource `https://api.enclii.dev/mcp` with
  RFC 9728 metadata and scope `enclii.cogs:read`, for people through Claude
  connectors. It waits for Janua's production promotion hold to lift.
- A dedicated Enclii API audience (see the audience caveat).
- The ecosystem registry's `mcp` field for Enclii (RFC 0051 M5).
