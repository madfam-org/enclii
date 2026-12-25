# Enclii CLI

Command-line interface for the Enclii platform.

## Overview

The `enclii` CLI enables developers to:
- Deploy and manage services
- Stream logs and debug issues
- Configure domains and environments
- Manage teams and access
- Operate MADFAM infrastructure and providers through audited `ops` and
  `providers` replacement layers instead of raw `kubectl`, `gh`, Cloudflare,
  Porkbun, or Hetzner tooling

## Installation

### Verified Binary Releases

```bash
# Pick the archive for your platform from:
# https://github.com/madfam-org/enclii/releases
tar -xzf enclii_<version>_<os>_<arch>.tar.gz
install -m 0755 enclii_<version>_<os>_<arch>/enclii /usr/local/bin/enclii
enclii version
```

### From Source

```bash
git clone https://github.com/madfam-org/enclii.git
cd enclii
make install-cli           # builds + installs to /usr/local/bin/enclii
# or
make build-cli && ./bin/enclii version
```

`install-cli` writes a stripped, version-injected binary (`-ldflags "-s -w -X ..."`) to `CLI_INSTALL_DIR` (default `/usr/local/bin`). Override the destination:

```bash
make install-cli CLI_INSTALL_DIR=$HOME/.local/bin
```

## Quick Start

```bash
# Authenticate
enclii login

# Initialize a service
cd my-app
enclii init

# Deploy
enclii deploy

# View logs
enclii logs my-app -f
```

## Project Structure

```
packages/cli/
├── cmd/enclii/                 # main package (binary entry point)
└── internal/
    ├── client/                 # typed HTTP client for the Switchyard API
    │   ├── api.go              # core endpoints (projects, services, releases…)
    │   ├── api_admin.go        # admin + functions endpoints
    │   ├── api_canary.go       # canary rollout endpoints
    │   └── api_streaming.go    # log/event streaming over WebSocket
    ├── cmd/                    # one file per top-level Cobra command
    │   ├── root.go             # AddCommand wiring + Version/Commit/BuildDate vars
    │   ├── apirequest.go       # shared apiRequest, emitJSON, queryString helpers
    │   ├── httpclient.go       # timeout-bearing http.Client factories
    │   ├── login.go            # OAuth/PKCE flow against Janua
    │   ├── teams.go projects.go tokens.go
    │   ├── audit.go activity.go observe.go integrations.go deployments.go
    │   ├── ops.go providers.go # audited operator/provider replacement layer
    │   ├── admin.go admin_*.go # platform operator subtree (mirrors admin-console)
    │   └── …                   # one file per top-level group
    ├── config/                 # ~/.enclii config + credentials, auto-refresh
    ├── exitcodes/              # typed exit codes for non-zero returns
    ├── helpers/                # cross-cutting helpers
    └── spec/                   # service.yaml / enclii.yaml parser
```

## Commands

See the [CLI Reference](../../docs/cli/README.md) for the canonical, grouped index. The CLI ships ~38 top-level command groups; below is a non-exhaustive map of the most common.

| Command | Description |
|---------|-------------|
| `login` / `logout` / `whoami` | OAuth/PKCE auth via Janua SSO |
| `tokens` | Personal API tokens (CI/CD authentication) |
| `init` / `projects` / `services-sync` / `services-delete` | Project + service lifecycle |
| `deploy` / `rollback` / `releases` / `deployments` / `ps` / `logs` | Deployment operations |
| `secrets` / `domains` / `functions` / `jobs` / `junctions` | Service configuration |
| `teams` / `integrations` | Team management + GitHub integration |
| `tenant` | CLIENT-IN-A-DAY: one manifest -> a whole client (design preview; validates + plans, does not execute) |
| `observe` / `activity` / `audit` | Metrics, lifecycle feed, audit log (CSV export) |
| `ops` | Audited Kubernetes/Argo/Longhorn/Kyverno/ARC operator workflows |
| `quote-flow` | Enclii-first doctor for Selva -> Yantra4D -> Cotiza -> ForgeSight quote readiness |
| `providers` | Audited GitHub/Cloudflare/Porkbun/Hetzner provider workflows |
| `admin` | Platform operator subtree: `fleet`, `topology`, `clusters`, `drift`, `propagation`, `governance`, `costs`, `vclusters` |
| `vault` | Cluster Vault status (read-only) |
| `local` | Local development environment |
| `version` | Build version + commit (`--json` available) |

Most read subcommands accept `--json`; mutations require `--force` to skip confirmation prompts.
The `ops` and `providers` replacement-layer commands are plan-first: mutating
operations are dry-run by default and require `--apply --reason "..."` once the
server-side adapter is wired. Wired surfaces include `secrets sync`,
`secrets rotate` (ExternalSecret cutover), `secrets vault-backfill`,
`providers cloudflare zone-add-apply` (create the zone for a new apex),
`providers cloudflare zone-settings-apply` (Enclii HTTPS posture),
`providers cloudflare dns-apply` (zone-owned DNS create/update/no-op),
`providers cloudflare redirect-apply` (one host's edge Redirect Rule, planned
against the zone's existing rules),
`providers cloudflare route-delete` (retire one hostname: its platform tunnel
route and tunnel DNS record, bound to the reviewed plan),
`providers cloudflare tunnels-apply --project <slug>` (junction tunnel route
reconcile, with a repoint guard), `ops junctions rebind` (correct a junction's
service and environment), `ops storage storageclass-apply`, and `ops policy cosign-enable`. DNS apply
blocks when the apex zone is not visible to Enclii; registrar nameserver changes
still require the Porkbun provider adapter or another approved Enclii-controlled
domain authority path.

Tenant zero's estate reads (the operating organization's own infrastructure,
refused to anyone else) list a provider's resources of one kind, or read one by
its provider id: `providers hetzner storage` (Storage Boxes) and
`providers cloudflare tunnel`, `r2-bucket` and `access` (tunnels, R2 buckets,
Access applications). Dispatch shows the same reads as one page per resource.

## Development

### Prerequisites

- Go 1.26+ (`packages/cli/go.mod` declares `go 1.26.0`)

### Building

```bash
# Build for the current platform (stripped + version-injected via Makefile)
make build-cli

# Manual build (no version injection)
cd packages/cli && go build -o ../../bin/enclii ./cmd/enclii

# Manual build with version metadata
go build -ldflags "\
  -s -w \
  -X github.com/madfam-org/enclii/packages/cli/internal/cmd.Version=$(git describe --always --dirty) \
  -X github.com/madfam-org/enclii/packages/cli/internal/cmd.Commit=$(git rev-parse --short HEAD) \
  -X github.com/madfam-org/enclii/packages/cli/internal/cmd.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -o bin/enclii ./cmd/enclii
```

### Testing

```bash
# Run tests
go test ./...

# Run with coverage
go test -coverprofile=coverage.out ./...

# Integration tests
go test -tags=integration ./...
```

### Linting

```bash
# Run golangci-lint
golangci-lint run
```

## Configuration

OAuth credentials are stored per profile (mode `0600`): `~/.enclii/credentials.json` for the default profile, `~/.enclii/profiles/<name>/credentials.json` for `--profile <name>` / `ENCLII_PROFILE=<name>`. See [`login`](../../docs/cli/commands/login.md#several-identities-profiles-and-account-switching).

```json
{
  "access_token": "eyJhbGciOiJSUzI1NiIs...",
  "refresh_token": "rt_...",
  "token_type": "Bearer",
  "expires_at": "2026-08-01T00:00:00Z",
  "issuer": "https://auth.madfam.io"
}
```

Tokens auto-refresh on the next CLI invocation when within 60 seconds of expiry, provided a refresh token is present; the new token is written back to the same profile's file (see `internal/config/config.go`). `expires_at` is the access token's own `exp` when it is a JWT (`config.TokenExpiry`). A refused refresh is kept in `Config.RefreshError` and, once the session is unusable, reported as one stderr line with the HTTP status and the identity provider's message, never a token.

Other defaults come from environment variables (`ENCLII_API_ENDPOINT`, `ENCLII_API_TOKEN` (or legacy `ENCLII_TOKEN`), `ENCLII_OIDC_ISSUER`, `ENCLII_OIDC_CLIENT_ID`, `ENCLII_PROFILE`, `ENCLII_BROWSER`, `ENCLII_LOG_LEVEL`, `ENCLII_PROJECT`) or the global flags (`--api-endpoint`, `--api-token`, `--log-level`, `--profile`).

The API endpoint defaults to `https://api.enclii.dev`. For a local Switchyard, set `ENCLII_API_ENDPOINT=http://localhost:4200` (aligned with `switchyard-ui`; `enclii local up` prints this line). See `docs/contracts/DEV_ENV_ALIGNMENT.md`. `ENCLII_ENVIRONMENT=production` only switches the CLI's log output to JSON.

Timetable (`enclii jobs`) and Junction (`enclii junctions`) commands use the same `apiRequest` / `apiRequestResponse` helpers as billing and admin commands.

## Authentication Flow

The CLI uses OAuth 2.0 with PKCE:

```
1. CLI generates code_verifier and code_challenge
2. Opens the browser (or, with --no-browser, prints the URL) at Janua's
   authorize endpoint, adding prompt=select_account|login when --prompt is set
3. User authenticates with Janua SSO, or Janua answers from the browser session
4. Janua redirects to the local callback on 127.0.0.1 (port 8080, or 3000)
5. CLI exchanges code for tokens
6. Tokens are saved to the active profile's credentials file
```

## API Client

`internal/client/api.go` (and `api_admin.go`, `api_canary.go`, `api_streaming.go`) hold the typed `APIClient` covering projects, services, releases, deployments, env-vars, functions, and admin/onboarding endpoints. Commands without a typed method use the shared `apiRequest` helper in `internal/cmd/apirequest.go`, which wraps `httpClient()` (30s timeout) and adds auth + standard headers. Legacy per-command HTTP wrappers (`billingRequest`, `jobsRequest`, `junctionsRequest`) delegate to these helpers.

## Output Formatting

The CLI prefers domain-appropriate human output (tables via `text/tabwriter`) and exposes `--json` on most read subcommands for stable machine-readable output. There is no global `-o` flag — `--json` is opt-in per command. Shared JSON emission goes through `emitJSON` in `internal/cmd/apirequest.go`.

## WebSocket Log Streaming

`enclii logs -f` uses the streaming endpoints in `internal/client/api_streaming.go`. The implementation is built on `gorilla/websocket` and shares the same auth conventions as the typed `APIClient`.

## Release Process

1. Ensure `go test ./packages/cli/...` passes.
2. Create an annotated `v*` tag on the commit to release, with a message that
   lists what changed, for example `git tag -a v1.0.0-alpha.11 <commit>`.
3. Push the tag, for example `git push origin v1.0.0-alpha.11`.
4. The `CLI Release` workflow builds Linux, macOS, and Windows archives and
   publishes checksums to the GitHub release.

Homebrew, Scoop, and `get.enclii.dev` are convenience distribution targets, but
GitHub Releases are the verified binary channel in this repository until those
adapters are present and monitored.

## Related Components

- **[Switchyard API](../../apps/switchyard-api/)** - Backend API
- **[Switchyard UI](../../apps/switchyard-ui/)** - Web dashboard
- **[SDK Go](../sdk-go/)** - Go SDK

## License

AGPL-3.0: see [LICENSE](../../LICENSE). Commercial terms are in
[COMMERCIAL_LICENSE.md](../../COMMERCIAL_LICENSE.md).

## DNS rehearsal cleanup

The platform-only `enclii ops inventory write-drain --json` dry run reads a fixed database claim and aggregate activity. It accepts no target and never stops writes. Confirm the StorageClass permits expansion, claim and volume match, and the filesystem is compatible. Verify backup freshness, driver version, replica capacity and measured filesystem growth separately. An unknown or changing observation blocks clearance.

Activity uses sampled row changes, open client transactions and prepared transactions. A quiet interval can miss work between samples, DDL and background writes. Require independent admission controls, owner acknowledgements and separate WAL readings. This read never authorizes a drain or restart.

Platform operators can run `enclii ops inventory backup-policy --json` for the fixed policy rehearsal. This dry run accepts no target. It checks eight named objects and counts residual Pods and EndpointSlices, including terminating objects. Require two fresh absence observations and independently check the registration. Failed or incomplete reads cannot establish cleanup.

The read compares selected Pod and EndpointSlice status in memory. It reports database address families, whether all three running fixtures share database placement, and whether the listener alone or with clients has exactly one matching ready endpoint per family. Empty families mean unverified. Addresses, names and workload contents stay out of the response. These observations cannot establish packet delivery or policy enforcement.

Platform operators can run `enclii ops inventory backup-dns --json` before registration and after removal. This fixed read checks the two rehearsal Jobs, the ConfigMap, the NetworkPolicy and residual rehearsal pods in the data namespace. It accepts no target or apply flag. The API requests metadata only. A terminating resource counts as present.

Require a fresh successful dry-run envelope, four false presence flags, zero matching pods and `all_absent: true`. A missing adapter, denied read, partial result or stale report leaves the decision open. These reads are sequential. Check the Argo child is gone and the parent is healthy at the removal revision, then repeat the inventory to catch recreation. Check the existing backup policy and database independently. No cleanup is performed by this command.

The existing platform topology is available with `enclii ops inventory topology --json`. Keep its output private. Worker capacity estimates do not confer placement authority.
