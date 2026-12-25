# Changelog

All notable changes to the Enclii platform are documented here.

This project follows [Conventional Commits](https://www.conventionalcommits.org/) for changelog generation.

## [Unreleased]

> Boundary checkpoint (2026-12-18, docs change, pending maintainer review): the
> four entries added today (the ASCII visual language, the CLI login pages and
> version banner, the dashboard restyle) describe user-facing behaviour in
> public-safe terms. They name no deployment, host or operational detail, so
> nothing was withheld to a private sink. Policy:
> [docs/PUBLIC_REPO_BOUNDARY.md](docs/PUBLIC_REPO_BOUNDARY.md).

> Boundary checkpoint (2026-12-19, docs change, pending maintainer review): the
> entries that bring the ASCII language to Dispatch, the status page, the
> landing page, the docs site and the invitation email describe appearance
> only. Nothing was withheld to a private sink.

> Boundary checkpoint (2026-12-20, code and docs change, pending maintainer
> review): the entry on the API's response headers says what the API sends.
> Nothing was withheld to a private sink.

> Boundary checkpoint (2026-12-23, code and docs change, pending maintainer
> review): the entry on domain items without a hostname describes product
> behaviour. It names no project or host. Nothing was withheld to a private
> sink.

> Boundary checkpoint (2026-12-22, workflow and docs change, pending maintainer
> review): the entries on digest pins describe a public reusable workflow. They
> name no deployment, host or secret value. Nothing was withheld to a private
> sink.

> Boundary checkpoint (2026-12-23, code and docs change, pending maintainer
> review): the entry on `status.enabled: false` describes product behaviour. It
> names no project or host. Nothing was withheld to a private sink.

> Boundary checkpoint (2026-12-25, code and docs change, pending maintainer
> review): the entry on search engines and the console names only public hosts.
> Nothing was withheld to a private sink.

### Added
- Reusable `build-publish.yml`: `pin_mode: pull-request` proposes the digest pin on a branch, for repositories whose `main` requires status checks. The default is still the direct push
- API: every answer carries security headers (a Content-Security-Policy that loads and frames nothing, HSTS for the API's own host, `nosniff`, a referrer and a permissions policy); the silent sign-in page has a policy of its own
- Dispatch, the status page, the landing page and the docs site are restyled in the ASCII language, and share one generated kit of art, rules and components with the dashboard
- Dashboard: usage gauges are a figure over a bar of cells, and the last-resort error page is drawn like the other error pages
- CLI: the capacity snapshot (`enclii ops capacity dashboard`) and the tab icon of the login pages follow the same palette
- The team invitation email opens with the wordmark and uses the day scheme
- ASCII visual language, recorded in `DESIGN.md`: coloured 7-bit ASCII art from one set of art files (`packages/cli/internal/asciiart`), rendered as HTML, as ANSI for a terminal, and through a generated module for the dashboard
- CLI: the browser pages at the end of `enclii login` are redrawn, one per outcome, and report the real result of the login (the token exchange and the save included)
- CLI: `enclii version` prints the wordmark on a terminal; piped output and `--json` are unchanged
- Dashboard: restyled in the ASCII language (one monospace family, square corners, framed cards, dialogs and menus, bracketed tokens, ASCII spinner and progress bar, railway scenes for error, loading, empty and not-found states)
- Cloudflare tunnel routes for vault.madfam.io and analytics.madfam.io (backends pending deploy)
- ArgoCD network-policies app for GitOps-managed NetworkPolicy enforcement
- PostHog Helm values, ArgoCD app, Go/frontend SDKs (pending cluster deploy)
- Vault Helm values, ArgoCD app, ESO ClusterSecretStore (pending cluster deploy)
- Status page 24h timeline history (PostgreSQL-backed, 5-min aggregation windows)
- Status page health check retry logic (2 retries with exponential backoff for transient failures)
- Status page dark/light theme toggle with localStorage persistence and FOUC prevention
- Status page uptime API endpoint (`GET /api/status/uptime?days=7`)
- Status page expand/collapse all for service groups with localStorage persistence
- Status page granular overall status labels ("Some Systems Experiencing Issues", "Partial System Outage", etc.)
- Status page reduced-motion accessibility support
- Cluster operations deployment script (`scripts/cluster-ops-deploy.sh`)

### Changed
- Dashboard: `app.enclii.dev` stays out of search engines. Every response carries `X-Robots-Tag: noindex, nofollow`, and the console now has its own `robots.txt`, which refuses nine AI crawlers by name. The public site, the docs and the status page are unchanged
- API: the silent sign-in callback page is built in one place, and browsers are told not to store it

### Fixed
- Status page: `status.enabled: false` in `enclii.yaml` is honoured. The project's entries are not published, an entry already on the page leaves on the next regenerate, and `enclii onboard ensure` clears the copy saved at onboarding
- Reusable `build-publish.yml`: a digest pin refused by branch protection fails at once with GitHub's reason, instead of retrying five times and blaming push contention
- Dashboard: cards, dialogs and menus show their whole frame in current Chrome, not only its corners
- Dispatch: the large sign-in button has its full height
- API: a `domains` item in `enclii.yaml` that declares no hostname (`domain:` written where `name:` is read) is reported, by position and by what it says, in onboarding, `enclii onboard ensure`, `enclii ops domains reconcile` and the API log. It no longer adds an entry with no name to the status page's configuration, which the page skipped without a word
- Landing page and docs site: the tab icon is a valid file
- NetworkPolicy default-deny across all namespaces
- Cosign image verification (Audit mode, Enforce pending verification)

## [0.1.0] - 2026-01-25

### Added
- Switchyard control plane API (Go/Gin) — 107+ REST endpoints
- Switchyard web UI (Next.js) — project/service/deployment management
- Dispatch admin platform — fleet management, topology visualization
- CLI (`enclii` command) — deploy, logs, rollback, onboard
- Go SDK — API client and type definitions
- Build pipeline — GitHub webhooks + Buildpacks/Dockerfile detection
- ArgoCD App-of-Apps GitOps with self-heal
- Longhorn CSI storage (single-replica, multi-node ready)
- Cloudflare Tunnel zero-trust ingress
- Janua SSO integration (OIDC/RS256 JWT)
- Status pages — status.enclii.dev, status.madfam.io
- Self-service repo onboarding API
- Deployment lifecycle event tracking

---

For the full commit history, see: `git log --oneline`
