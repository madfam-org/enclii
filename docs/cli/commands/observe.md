# enclii observe

Read service observability data (metrics, health, errors, alerts).

## Synopsis

```bash
enclii observe <subcommand> [flags]
```

**Aliases:** `metrics`

## Description

Use `resources` for current service CPU and memory. The legacy observability endpoints include process-level signals. Check their scope before attributing any sample to a workload.

Most subcommands require `--service <id>` to scope the query. All subcommands are read-only and accept `--json`.

## Subcommands

### `resources`

```bash
enclii observe resources --service <service-uuid> --json
```

Reads `GET /v1/services/:id/metrics` once. The server checks service access and sums the latest matching pod samples in its resolved namespace. CPU is in millicores. The API field `memory_usage_mb` uses MiB. The sample has no collection timestamp or per-container completeness guarantee.

If no pod matches, `measured` is false and both readings are null. Check the app selector, namespace and metrics coverage. An unavailable collector also yields a null pod count. A measured zero with positive sample count stays numeric. A gap in coverage cannot justify reducing a request. Use [worker capacity](ops.md#worker-capacity) to model placement separately.

### `metrics`

Legacy service snapshot. A server returning only replica metrics, a different service ID, a missing timestamp or incomplete numbers now produces an error. Scripts relying on a successful zero-filled response should migrate to `resources` and check `measured` before calculating ratios.

```bash
enclii observe metrics --service <id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--service` | string | | Service ID (required) |
| `--json` | bool | `false` | Emit machine-readable JSON |

### `history`

Shows traffic and process history from the responding Switchyard replica. The CLI still requires a service argument for compatibility. The handler ignores that filter. Check `scope`, `retained_since` and `note` before using the results. Even a seven-day request can return only the last day or less.

```bash
enclii observe history --service <id> [--window <window>] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--service` | string | | Service ID (required) |
| `--window` | string | `1h` | Time window: `1h`\|`6h`\|`24h`\|`7d` |
| `--json` | bool | `false` | Emit machine-readable JSON |

### `health`

Show service health status. Omit `--service` for cluster-wide health.

```bash
enclii observe health [--service <id>] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--service` | string | | Service ID (optional — omit for cluster-wide health) |
| `--json` | bool | `false` | Emit machine-readable JSON |

### `errors`

List recent error events for a service. Backed by Sentry on the server side.

```bash
enclii observe errors [--service <id>] [--limit <n>] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--service` | string | | Service ID (optional) |
| `--limit` | int | `50` | Maximum number of error events, 1 to 200. The API answers `400` outside that range (older servers clamped a larger value to 200 and replaced 0 or less with 50). |
| `--json` | bool | `false` | Emit machine-readable JSON |

### `alerts`

List active alerts for a service.

```bash
enclii observe alerts [--service <id>] [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--service` | string | | Service ID (optional) |
| `--json` | bool | `false` | Emit machine-readable JSON |

## Examples

### Current metrics snapshot

```bash
enclii observe metrics --service svc_storefront
```

**Output:**
```
METRIC        VALUE
service       svc_storefront
captured_at   2026-05-02 17:32
cpu           34.20%
memory        58.10%
rps           142.40
latency_p50   18.40ms
latency_p95   62.10ms
latency_p99   189.30ms
```

### 24-hour history

```bash
enclii observe history --service svc_storefront --window 24h
```

**Output:**
```
TIMESTAMP         CPU      MEM      RPS     P95
2026-05-01 18:00  31.20%   55.40%   118.30  58.10ms
2026-05-01 19:00  29.80%   55.90%   124.10  60.40ms
... (truncated) ...
```

### Cluster-wide health (JSON)

```bash
enclii observe health --json
```

### Recent error events from Sentry

```bash
enclii observe errors --service svc_storefront --limit 20
```

**Output:**
```
TIMESTAMP         LEVEL    COUNT  SERVICE         MESSAGE
2026-05-02 17:18  error    14     svc_storefront  TypeError: cannot read property 'id'
2026-05-02 17:02  warning  3      svc_storefront  Rate limit exceeded for /v1/checkout
```

### Active alerts

```bash
enclii observe alerts --service svc_storefront
```

## Notes

- `--window` only supports the documented values; arbitrary durations are rejected.
- The `errors` subcommand requires Sentry to be configured for the target service. Services without a configured DSN return an empty list.
- Cluster-wide queries (`health` without `--service`) may return aggregated data that is more expensive to compute; prefer scoping when possible.

## Exit Codes

| Code | Meaning |
|------|---------|
| `0` | Operation successful |
| `1` | Any other error: invalid arguments or flags, API errors (including `403 Forbidden`), or an expired/invalid API token |
| `10` | Validation error (missing `--service`) |

## See Also

- [`enclii ps`](./ps.md) - Process and replica status
- [`enclii logs`](./logs.md) - Stream service logs
- [`enclii deployments`](./deployments.md) - Deployment runs and health
- [`enclii activity`](./activity.md) - Lifecycle event stream
