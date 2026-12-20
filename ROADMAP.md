# Enclii + Janua Product Roadmap

> **Vision:** The complete self-hosted alternative to Vercel + Auth0  
> **Status:** Production-running beta → commercial launch (GA) program active — current program state lives in [COMMERCIAL_GA_TRACKER.md](docs/production/COMMERCIAL_GA_TRACKER.md)

---

## Next (2026-12-07)

- Kyverno admission-timeout fix (cache, timeout, 3 replicas plus a PDB, alerts): in progress; KV-4 later.
- Canary from cloudflared's side (#1062): waits on approval, then three route reconciles.
- A `status.retired` mechanism for the status page (regenerate currently keeps unmatched entries).
- The merge-train `pull_request_target` `startup_failure`: the dispatch fallback worked; root cause not investigated.
- A CLI release that embeds the current OIDC registry (older CLIs refuse newer entries).
- The pin PR #1063.

## Commercial launch (GA) program

> Boundary checkpoint (2026-07-11, platform ops): readiness percentages and
> target dates moved out of this public roadmap into the canonical GA trackers
> under `docs/production/`; no private operational detail added. Policy:
> [docs/PUBLIC_REPO_BOUNDARY.md](docs/PUBLIC_REPO_BOUNDARY.md).

**Primary objective:** Close the scoped launch gates (Gates 0–5). This roadmap intentionally carries no readiness percentages or announce dates — per-track readiness, blockers, and dates live in the tracker and scorecard below.

**Tracker (current state):** [docs/production/COMMERCIAL_GA_TRACKER.md](docs/production/COMMERCIAL_GA_TRACKER.md)  
**Master plan:** [docs/production/COMMERCIAL_GA_MASTER_PLAN.md](docs/production/COMMERCIAL_GA_MASTER_PLAN.md)  
**Scorecard:** [docs/production/GA_READINESS_SCORECARD.md](docs/production/GA_READINESS_SCORECARD.md)  
**Ops queue:** [docs/production/REMAINING_OPS_GA.md](docs/production/REMAINING_OPS_GA.md)

### Repository boundary governance

- [x] Public-boundary policy linked from agent/docs guidance.
- [x] Private operational topology/secrets remain in `internal-devops`.
- [ ] Remove any remaining public docs that still duplicate private-sensitive implementation or incident context.
- [ ] Ensure every roadmap/status update carries a boundary checkpoint note (date + privacy-safe summary + destination for private detail).

### Boundary checkpoint rule for this roadmap

- Before adding or changing any production-readiness/status claim here, add a short `boundary checkpoint` line immediately above the affected section with:
  - what changed (public-safe language),
  - what detail moved to `internal-devops` (if applicable),
  - the canonical policy pointer:
    - `docs/PUBLIC_REPO_BOUNDARY.md`
    - `https://github.com/madfam-org/internal-devops/blob/main/docs/repo-boundary-contract.md`
- Public-facing status updates in this roadmap remain "headline-safe": avoid raw private topology, costs, credentials, or incident evidence.

### Execution waves

| Wave | Target | Outcome |
|------|--------|---------|
| **0** | 1–2 days | Security release + cluster P0 (O-3, O-5, O-6) |
| **1** | 3–5 days | DR, Vault/ESO, Cosign (O-8–O-11) |
| **2** | 3–5 days | Signup/pricing QA, Dhanam checkout |
| **3** | 30 calendar days | 99.95% API SLO → stability sign-off (Gate 4) |
| **4** | 1–2 weeks | SLA, support, privacy/terms → commercial launch (Gate 5) |

### Product bets (launch scope)

| Bet | Feature | Status |
|-----|---------|--------|
| **A** | Preview environments | ✅ Staging proven 2026-05-23 |
| **B** | Custom domains + TLS | ✅ Staging proven 2026-05-23 |
| **C** | Persistent volumes | ✅ Staging proven 2026-05-23 |
| **D** | Managed DB marketplace | Post-GA |
| **E** | Jobs/Timetable GA polish | Post-GA (API exists) |

### Post-GA (not launch-blocking)

Multi-region/edge, managed DB marketplace, full sdk-ts UI migration, PostgreSQL HA, PagerDuty, SOC 2 Type II attestation.

---

## Engineering backlog (platform and fleet-wide)

> Boundary checkpoint (2026-10-02, platform close-out): public-safe pending-work
> list for this repo and the fleet-wide image/runtime items the platform owns.
> No hostnames, node identity or unfixed-vulnerability detail; operational
> detail stays in `internal-devops`. Policy:
> [docs/PUBLIC_REPO_BOUNDARY.md](docs/PUBLIC_REPO_BOUNDARY.md).

This is the canonical pending-work list for engineering items that are not GA
gates. GA gates live in the [GA tracker](docs/production/COMMERCIAL_GA_TRACKER.md);
test skips live in [SKIPPED_TESTS.md](docs/testing/SKIPPED_TESTS.md). Remove an
item in the PR that finishes it. **Kind** is either *engineering* (anyone can
pick it up) or *owner decision* (needs the maintainer before work starts).

### Fleet-wide (owned by the platform, applied in each service repo)

| Item | Why it matters | Priority | Kind | Template |
|---|---|---|---|---|
| Remove `pip` from Python runtime images (about 29 service repos still ship it) | The runtime never calls pip, but its vendored packages show up in every image SBOM and scan, so they raise findings no app change can clear and they block digest pins | P1 | engineering | karafiel#262 (removes pip from the runtime stage once dependencies are installed) |
| Remove `npm`/`npx` from Node runtime images | Same shape as pip: the runner executes `node server.js`; npm's vendored tree is scanned and can block the image gate | P1 | engineering | [#660](https://github.com/madfam-org/enclii/pull/660); `scripts/check-runner-no-npm.py` guards it here |
| Make startup database connects retry-safe | A service that exits on the first failed connect restarts 1–2 times per rollout while the database or its pooler is still settling; the restarts hide real crash loops | P2 | engineering | [voxa#12](https://github.com/madfam-org/voxa/pull/12) (bounded retry with backoff before the first query); done here for `switchyard-api` in [#781](https://github.com/madfam-org/enclii/pull/781) |
| Align every repo that ships `sharp` on 0.35.5 or newer | One override per lockfile keeps image pipelines on the same patched libvips line; a standalone app lockfile can drift from the workspace root (see the note in `apps/status/package.json`) | P2 | engineering | — |

### This repository

> Boundary checkpoint (2026-12-12, platform engineering). The capacity work below describes operator contracts only. Live measurements and capacity decisions stay private.

> Boundary checkpoint (2026-11-03, platform engineering): bounded Janua prerequisite reads and activation gaps only; no native execution or readiness claim. Native IDs/costs/custody stay private. Reviewer/owner: platform engineering; [public boundary](docs/PUBLIC_REPO_BOUNDARY.md).

> Boundary checkpoint (2026-11-02, platform engineering): inert Janua source only; no live readiness claim. Actors, native IDs and custody remain private. Reviewer/owner: platform engineering; [public boundary](docs/PUBLIC_REPO_BOUNDARY.md).

> Boundary checkpoint (2026-10-20, engineering): held preregistration source and
> remaining materialization/source-authority gates only. Operational identities,
> custody and live receipts remain private. Reviewer/owner: platform engineering;
> [public repository boundary](docs/PUBLIC_REPO_BOUNDARY.md).

| Item | Why it matters | Priority | Kind | Link |
|---|---|---|---|---|
| Validate worker-loss placement | Extend the aggregate worker-loss estimate to honor affinity, spread, volume topology, pending demand and disruption budgets. Report unresolved constraints and reconcile with observed scheduler decisions. | P1 | engineering | [Capacity](docs/cli/commands/ops.md#worker-capacity) |
| Expose workload history with coverage | Reuse the existing ledger and monitoring streams. Reconcile filtered project cards against registrations and owning controllers. Bind to verified workload identities, report measured vs expected samples, age, CPU throttling, memory peaks and restarts over a selectable window. Keep tenant scoping and never substitute API process history. | P1 | engineering | [Resource reads](docs/cli/commands/observe.md#resources) |
| Add a storage recovery margin view | Use the observed disk gauges, logical exposure and backup completion records to model placement on eligible disks. Include scheduling thresholds, competing rebuilds, backup age and last tested restore with one host offline. Preserve unknown observations and link holds to retention review. | P1 | engineering | [Storage](docs/cli/commands/ops.md) |
| Make the addon restore drill an Enclii operation, and schedule it | Addon backups are wired by the reconciler (2026-10-26), but proving one restores is still `scripts/restore-addon.sh`, break-glass `kubectl` bound to a reviewed `--dry-run` fingerprint; nothing runs it on a schedule, so "every addon is backed up" stays a claim about artefacts, not about restores | P1 | engineering | [Addon backups runbook](docs/runbooks/ADDON_BACKUPS.md#restore-drill-for-one-addon) |
| Add reviewed typed staging addon apply and nonowner/CA/owner custody binding | The [typed native DB kernel](docs/runbooks/JANUA_STAGING_DATABASE_KERNEL.md) adds immutable claim-before-write apply and separate exact-UID runtime/CA/owner custody; it stays unreachable until fresh native authority, exact network and capacity/budget observers are wired. The [fixed network preparation adapter](docs/runbooks/JANUA_STAGING_NETWORK_PREPARATION.md) adds create-only addon namespace/policy effects with durable first-UID receipts; the [activation path](docs/runbooks/JANUA_STAGING_ACTIVATION_PATH.md) still holds packet probes, placement, cost and DB execution until concrete evidence qualifies them. Actual DB, custody intake and runtime proof remain absent | P1 | engineering | [Isolated staging custody](docs/runbooks/ISOLATED_TRAINING_CUSTODY.md) |
| Add a fixed Janua isolated staging migrator profile | The [fixed empty-only Alembic kernel](docs/runbooks/JANUA_STAGING_MIGRATION_KERNEL.md) binds reviewed image/source bytes, owner-only Job custody, immutable 051 history and terminal cleanup. Its fresh manifest/certificate/CI/source observer is implemented, with no route or shared credential fallback; dedicated registry custody and concrete migration-network/orchestration observers still hold execution. Actual execution/runtime proof remains absent | P1 | engineering | [Fixed initial database Jobs](docs/runbooks/ISOLATED_TRAINING_CUSTODY.md#fixed-initial-database-jobs) |
| Qualify inert Janua materialization before activation | A closed adapter retains held identity outside active Services and creates only manual Argo plus zero-replica workloads/services. Remaining: reviewed deployment/native proof, DB/custody/migration, activation and runtime qualification; no `043` or production authority claimed | P1 | engineering + operator proof | [Inert materialization](docs/runbooks/JANUA_INERT_MATERIALIZATION.md) |
| Add canonical staging-to-production promotion dispatch with reviewed evidence | A staging digest timestamp or a successful scheduled guard does not prove Ready runtime, healthy soak or authorize a production change | P1 | engineering | [Isolated staging custody](docs/runbooks/ISOLATED_TRAINING_CUSTODY.md) |
| Verify native portal reconstruction closure in production | [#870](https://github.com/madfam-org/enclii/pull/870) implemented the positive pre-cut fence/original-binding read and server-built `portal-sim-cierre-reconstruccion` native close. Production rollout still requires a clean, verified [#871](https://github.com/madfam-org/enclii/pull/871) image and native runtime acceptance; source completion is not deployment evidence | P1 | verify after deploy | [Closure contract](docs/architecture/PORTAL_RECONSTRUCTION_CLOSE.md) |
| Add bounded workload delegation for the crea-sim fleet (phase E) | The fleet remains in operator mode with Enclii and `gh` credentials. Workload token exchange/grants, credential-free reseed and fixed image-PR adapters, and a packaged/deployed fleet runner remain future work; native closure does not create a workload grant or CronJob | P1 | engineering + owner decision | [crea-sim ADR-0008 §6](https://github.com/madfam-org/crea-sim/blob/main/docs/adr/0008-reinicio-y-actualizacion-automaticos.md#6-dónde-corre-un-reconciliador-en-el-clúster-que-sólo-llama-operaciones-cerradas-de-enclii) |
| Verify `ENCLII_TRUSTED_PROXY_CIDRS` live | Set to the cluster pod CIDR on 2026-10-18 (both production env files), and gin's `ClientIP` wired to the same list. After the rollout, confirm a public request's audit row records the visitor address, not a `10.42.` peer, and that `invalid trusted proxy` is absent from the startup log | P2 | verify after deploy | [SECURITY.md](SECURITY.md#client-address-behind-the-tunnel) |
| Taint the control-plane node for the descheduler | The descheduler (#928) moves pods off the control-plane node only once it carries `node-role.madfam.io/control-plane=true:PreferNoSchedule`. Read the first runs' node bands, adjust the 30/60 thresholds in `policy.yaml` if nodes land in the wrong class, then apply the taint and make it durable in the k3s server `node-taint` config kept in `internal-devops` | P1 | coordinator after deploy | [descheduler](infra/k8s/production/descheduler/README.md#coordinator-steps) |
| Run the ADR-003 cross-tenant `404` check | Stage 3 is live (2026-10-18) and three of its checks passed, but the cross-tenant refusal has not been observed: it needs a principal in exactly one tenant, which no existing principal is. A fresh self-serve sign-up would serve, and doubles as the self-onboarding journey test | P1 | engineering + owner sign-up | [rollout runbook](docs/runbooks/TENANT_SCOPE_ENFORCEMENT_ROLLOUT.md#production-status-2026-10-18-times-utc) |
| Give builder kubelets a memory eviction threshold and reservations | The builder kubelet's `evictionHard` sets only `imagefs`/`nodefs`, which zeroes the default `memory.available` threshold, and it reserves nothing for the system or kubelet. Under memory pressure the kernel thrashes instead of kubelet evicting a pod, and the node goes NotReady (2026-10-24). Proposed agent args: `eviction-hard=memory.available<1Gi,nodefs.available<5%,imagefs.available<5%`, `system-reserved=cpu=250m,memory=1Gi`, `kube-reserved=cpu=250m,memory=1Gi`. Node config lives outside this repo; applying it restarts the k3s agent. Since 2026-11-04 runners request 500m / 2.5Gi, below a heavy job's peak, so this threshold is now the main guard against a repeat | P1 | owner decision | [ARC requests](infra/k8s/production/arc/README.md#runner-requests-are-the-per-node-cap) |
| Watch the builders after the runner request cut | Since #924 runners request 500m / 2.5Gi, below a heavy job's peak, so more of them share a builder. For a week after it deploys, look for evicted or OOM-killed runner pods on the builders; if they appear, raise the memory request before lowering `maxRunners` | P1 | verify after deploy | [ARC requests](infra/k8s/production/arc/README.md#runner-requests-are-the-per-node-cap) |
| Keep stateful volume replicas off the node that carries the CI burst | Every live replica set of the training databases kept one replica on the runner-heavy builder; when it went NotReady those replicas faulted and one database kept a broken mount. Options: disable Longhorn replica scheduling on that node, or a node tag plus a storage-class selector | P1 | owner decision | [ARC requests](infra/k8s/production/arc/README.md#runner-requests-are-the-per-node-cap) |
| Watch for a repeat of the job-container checkout resets | Since 2026-12-05 job containers on the runner pools get MTU 1400 (read live on blue: `eth0_mtu=1400`, `path_mtu=1400`). That the old 1500/1450 mismatch caused that day's hung `git fetch` and connection resets is likely, not proven. If a checkout from a `container:` job hangs and resets again, the cause is elsewhere: read the preflight lines of that run first | P2 | verify after deploy | [Job container MTU](infra/k8s/production/arc/README.md#job-container-mtu) |
| Find why the merge train's label-event runs fail at startup | Every `pull_request_target` run of `fusionar-aprobado.yml` since 2026-12-02 18:13 UTC has ended in `startup_failure` (read 2026-12-06), so the label alone no longer approves a head: on 2026-12-05 a labelled, green PR stayed unmerged. The scheduled, `workflow_run` and dispatched runs work, and approvals since then went through the dispatch the workflow's header documents (`gh workflow run fusionar-aprobado.yml --ref main -f pr_number=<n> -f head_sha=<full sha>`), one PR at a time, waiting for each merge | P2 | engineering | [`fusionar-aprobado.yml`](.github/workflows/fusionar-aprobado.yml) |
| Tag a CLI release after `v1.0.0-alpha.14` | The last tag is from 2026-10-01; flags documented since, such as `ops pods restart --expect-uid` (#754), are rejected by a released CLI. A released CLI also still shows the plain page at the end of `enclii login`; the redrawn pages (#1107) are only in builds from `main`. After the tag, update the version in the four install snippets | P2 | engineering | [ops pods restart](docs/cli/commands/ops.md#ops-pods-restart) |
| Check the restyled pages behind a sign-in | The ASCII restyle (#1119) was checked in production on 2026-12-20 on every public page. Dispatch and the dashboard past their login pages, the new usage gauges, the status timeline and the invitation email were checked with fixture data or tests only | P2 | verify after deploy | [DESIGN.md](DESIGN.md) |
| Decide whether to keep the silent sign-in routes | The dashboard has not called `/v1/auth/silent-check` or `/v1/auth/callback/silent` since 2026-01-29 (`962d61ec`). Either give them a consumer or retire them with their OpenAPI entries and SDK types | P3 | owner decision | — |
| Give the status page's train its site's own name | The app serves other brands too. The wordmark appears only on an Enclii site, but the drawn locomotive says `enclii` on every one | P3 | engineering | [DESIGN.md](DESIGN.md#scene) |
| Add reviewed service-job hold release and environment retirement | Durable suspension has no automatic expiry or resume path; removal needs an audited binding check and explicit authorization | P2 | engineering | [Operator job suspension](docs/cli/commands/ops.md#service-job-suspension) |
| Wire the Waybill aggregator's Dhanam alert endpoint | The aggregator Deployment (`waybill-aggregator`) runs the budget evaluator, but `WAYBILL_ALERT_ENDPOINT` and `WAYBILL_ALERT_SIGNING_KEY` are not delivered, so threshold crossings are judged and dispatched nowhere. Also show `metering.status` in the dashboard billing page, which still renders `total_cents` as a figure | P1 | engineering + owner merge | [Waybill metering status](apps/waybill/README.md#metering-status-read-proof) |
| Verify the first resource usage capture after deploy | The ledger needs switchyard-api to have applied migration 047 and waybill-aggregator to reach Prometheus through the two new NetworkPolicy rules. After both roll out, the aggregator log line `resource usage capture run complete` should list the backfilled days, and `resource_daily_captures` should hold one row per day Prometheus still had, `usage_coverage` near 1 except the oldest, partly dropped day. A `failed` list means the policy or the migration is not live yet | P1 | verify after deploy | [Resource usage ledger](apps/waybill/README.md#resource-usage-ledger) |
| Build the cost side of the RFC 0049 Phase 2 ledger on `resource_daily` | The daily usage and requests history now exists (no money). Still missing: `cost_line` from the Hetzner invoice and its daily accrual, the namespace → product → engagement map, the allocation of node cost to workloads (RFC 0050 digital COGS), the nightly rightsizing recommendations, and `GET /v1/convergence/resource-usage` for converge-dash `/recursos` | P1 | engineering | [Resource usage ledger](apps/waybill/README.md#resource-usage-ledger) |
| Review the first consumer for Enclii’s native MCP (`POST /mcp`) | Verify Waybill key delivery and enforcement, the approved consumer's issued client ID and Janua organization, and owner release approval before setting `ENCLII_MCP_READ_CLIENTS` and enabling the endpoint | P1 | owner | [Native MCP](docs/operations/NATIVE_MCP.md#enabling-it-owner-steps) |
| Add the cost tool to the native MCP once node cost exists | `usage_resource_daily` / `usage_node_daily` carry usage and requests only. When `cost_line` and the node cost allocation land (row above), add a read tool over them and reconsider the EXEMPTED `/v1/admin/costs*`; then Phase B (an RFC 8707 resource `https://api.enclii.dev/mcp`, scope `enclii.cogs:read`) after Janua's promotion hold lifts | P2 | engineering | [Native MCP follow-ups](docs/operations/NATIVE_MCP.md#follow-ups) |
| Store the two Hetzner Storage Box tokens | `enclii/hetzner-storage-read` (Console permission Read) and `enclii/hetzner-storage-write` (Read & Write). Hetzner has no API that mints a Console token, so the account holder creates each once and enters it with `enclii secrets intake`; until then the reads and operations answer `adapter_unconfigured` | P1 | owner decision | [Hetzner Storage Boxes](docs/cli/commands/providers.md#hetzner-storage-boxes) |
| Writers for the Storage Box's `longhorn` and `secrets-backup` streams | `pgbackrest` (repo2) and `cluster-state` have writers by subaccount that report their last write (RFC 0102 IR-7/IR-10); `longhorn` and `secrets-backup` still read `no_writer`. `secrets-backup` is also what would escrow Vault, which repo2's restore depends on | P2 | engineering | [Storage Box writers](docs/runbooks/STORAGE_BOX_WRITERS.md) |
| Enroll the Storage Box writers and activate repo2 | Needs the Hetzner write token (IR-4). Then `storage-writer-apply --stream cluster-state` and `--stream pgbackrest`, then merge the repo2 activation change (one Postgres restart) | P1 | owner decision | [Storage Box writers](docs/runbooks/STORAGE_BOX_WRITERS.md) |
| Retire the two node-era keys on the Storage Box's main account (IR-6) | Once the first writer reports a fresh write. Needs a main-account credential Enclii does not hold; the ruled path is a new plan-guarded operation (reset the main password with the write token, rewrite `.ssh/authorized_keys` over SFTP) | P2 | owner decision | [IR-6](docs/runbooks/STORAGE_BOX_WRITERS.md#ir-6-retire-the-node-era-keys) |
| Plan-guarded writes from the Cloudflare estate pages | The tunnel, R2 bucket and Access pages are read-only (RFC 0102 IR-8, first slice). Next: run the platform tunnel's `tunnels-apply` and the cloudflared restart from the page through the plan dialog, then the first bucket write (public access) and Access policy write, each dry run, fingerprint and reason | P2 | engineering | [Cloudflare estate pages](docs/cli/commands/providers.md#cloudflare-estate-pages) |
| Decode tunnel connectors correctly in the `tunnels` status read | `GetTunnelConnections` reads Cloudflare's `/connections` answer (one entry per cloudflared process, each holding its edge connections) as flat connections, so `providers.cloudflare.tunnels` reports empty data-centre names and never sees a reconnecting connection. The estate read (`tunnel`) decodes the documented shape | P2 | engineering | [`internal/cloudflare/tunnel.go`](apps/switchyard-api/internal/cloudflare/tunnel.go) |
| Rebuild the dispatch, switchyard-ui and status images | They were last built before the base-image package updates that #669 brought to docs-site; a rebuild picks them up | P1 | engineering | [#669](https://github.com/madfam-org/enclii/pull/669) |
| `enclii registry login`: the CLI form of `infra/scripts/npm/registry-login.py` | The CLI already holds and refreshes the Janua session the script borrows from `~/.enclii/credentials.json`; a native command makes registry credentials an Enclii operation like the rest | P2 | engineering | [npm registry doc](docs/infrastructure/npm-registry.md#automated-workstations-and-agents) |
| Authenticate ECR Public pulls in CI, or pull through `mirror.gcr.io` | Anonymous pulls from GitHub-hosted runners hit HTTP 429 and fail image builds that use `public.ecr.aws` bases. The deploy-pipeline-monitor build moved to `mirror.gcr.io` in [#802](https://github.com/madfam-org/enclii/pull/802); the other builds still pull anonymously | P2 | engineering | [base-image mirror policy](docs/runbooks/ENCLII_BASE_IMAGE_MIRROR_POLICY_2026-05-14.md) |
| Shrink the pgbouncer userlist to `pgbouncer_admin` once auth_query is live | With auth_query on (2026-10-21), a userlist line still wins over the lookup, so a stale line keeps breaking a rotated role. Owner step: after `scripts/pgbouncer-auth-query.sh probe` passes, drop the application lines from Secret `data/pgbouncer-userlist`, and make switchyard-api's `EnsureUser` skip the line when `pgbouncer.ini` sets auth_query | P1 | owner decision | `infra/k8s/platform-infra/pgbouncer.yaml` |
| Move pgbouncer to `auth_type = scram-sha-256` after the userlist shrink | `md5` was chosen so the remaining plaintext lines keep a challenge every client supports; once only pgbouncer's own roles have lines, SCRAM everywhere is a one-line change | P2 | engineering | `infra/k8s/platform-infra/pgbouncer.yaml` |
| Run the database integration suites in CI | `internal/api/handlers_integration_test.go` and `internal/services/auth_integration_test.go` only run by hand | P2 | engineering | [SKIPPED_TESTS.md](docs/testing/SKIPPED_TESTS.md) |
| Fix the status-page namespace in `infra/k8s/production/expected-tunnel-config.json` (and the matching `cloudflare.tf` entry) | Both name a `status` namespace, while the status manifests deploy into `enclii`; the reference file that the tunnel-route golden test and the zero-touch boundary check read no longer describes the real backend | P2 | engineering | — |
| Public-repo sanitization pass | Decide whether and how far to sanitize history and docs; keep the public boundary generic until then | P2 | owner decision | [owner decision record](docs/PUBLIC_REPO_SANITIZATION_OWNER_DECISION_2026-06-01.md) |
| Replace the two unconditional Playwright skips | `sso-login` "Protected Routes" and the first `dashboard` block always skip; the unauthenticated redirect has unit tests but no E2E proof | P3 | engineering | [SKIPPED_TESTS.md](docs/testing/SKIPPED_TESTS.md) |
| Add a scope-only first-party SSO apply command (generalize `secrets provision oidc sim-sso` beyond crea-sim) | The registry now gives every confidential first-party login client `madfam:silent_auth` (2026-10-27), but the only way to apply a scope to an existing client is `provision oidc`, which PATCHes the scope and then stops on the secret step, or rotates the secret. `sim-sso` already does a one-scope PATCH bound to a reviewed metadata hash, for crea-sim only | P1 | engineering | [secrets provision oidc](docs/cli/commands/secrets.md#enclii-secrets-provision-oidc) |
| Decide silent SSO for the public browser clients (dhanam web, selva-office, symbiosis-hcm browser, yantra4d-studio, forgesight app/admin, the Enclii UIs) | Janua issues `prompt=none` only to confidential clients. Either each app moves its code exchange to a server-side confidential callback, or Janua's rule admits public PKCE clients with a first-party marker | P1 | owner decision | `config/ecosystem-oidc-provision.yaml` header |
| Declare post-logout destinations if Janua grows a separate list | The registry has no `post_logout_redirect_uris` field and Janua has no separate list: RP-Initiated Logout accepts a registered redirect URI or its origin root. A strict-decode test now refuses unknown registry fields, so a field added without schema support fails the build | P3 | engineering | `packages/cli/internal/ecosystemoidc/registry.go` |
| Delete the unrouted `AddCustomDomain` handler | `internal/api/domain_handlers.go` keeps a handler that no route serves; only its tests call it | P3 | engineering | [#668](https://github.com/madfam-org/enclii/pull/668) |
| Refresh the Cotiza ↔ PravaraMES line in `docs/templates/ecosystem/metadata_fabrication.py`, then regenerate the ecosystem docs | The PravaraMES entry still says «no accepted-quote call exists yet». Cotiza does dispatch accepted quotes, but the two sides disagree on route, signature header and payload shape, so the jobs don't arrive (tracked in the PravaraMES and Cotiza roadmaps) | P3 | engineering | — |
| Cache-bust the landing-page `apk upgrade` layer | The build cache can reuse an old `apk upgrade` layer, so the runtime image misses newer Alpine packages until the cache is cold | P3 | engineering | `apps/landing/Dockerfile` |
| Resume the root `CHANGELOG.md` | Its last entry is from March 2026; releases since then (CLI `v1.0.0-alpha.14` and later) are only in PR history | P3 | engineering | — |
| Replace `ubuntu-latest` in the `docs/production/ANTI_FRAGILITY_SYSTEM.md` examples with `ubuntu-24.04` | The rest of the repo pins runners; the doc is boundary-gated, so editing it needs the maintainer's boundary attestation | P3 | owner decision | — |
| Add an `ops storage snapshots` adapter (list stranded, delete with plan hash, keep the backup anchor) | Moving a volume between recurring-job groups strands the old group's snapshots; the procedure in `infra/helm/longhorn/recurring-jobs.yaml` is raw `kubectl delete snapshots.longhorn.io`. On 2026-10-26, 15 volumes still carried their 2026-08-08 `daily-s3` snapshot (about 72 GiB nominal per replica, both TSDB volumes about 19 GiB each) | P1 | engineering | `infra/helm/longhorn/recurring-jobs.yaml` (stranding procedure) |
| Backup-only recurring-job group for TSDB volumes (`prometheus-data`, `prometheus-rules-eval`) | In `high-churn` each 20 GiB TSDB volume still holds about 56 GiB per replica: the volume plus two near-full local snapshots plus the backup anchor. Dropping the local snapshot job keeps R2 backups and frees about one to two volume sizes per replica | P1 | owner decision | `infra/helm/longhorn/recurring-jobs.yaml` ("next step") |
| Retention policy for hibernated managed-Postgres addons | `ops.addons.hibernate` keeps the PVC indefinitely. A hibernated addon should be offered for the existing soft delete (`pending_deletion`, then `FinalizeExpiredDeletion` after the 7-day hold) once it has been hibernated for N days; the reconciler must never enter the hold by itself. After finalize the PV is Released (Retain class), and only then can `ops storage prune-detached` reclaim it | P2 | owner decision | `ops.addons.hibernate`, `DeleteAddonWithOptions` |
| Move the existing Postgres addons to the 100m CPU request | Addons created since #930 request 100m under their plan CPU limit; the ones provisioned earlier still reserve their whole plan CPU. Run `enclii ops addons cpu-request` per addon, one at a time at a quiet hour, since each apply restarts its instance. The verb needs a CLI built from `main` or a tag after `v1.0.0-alpha.14` | P1 | coordinator after deploy | [ops addons cpu-request](docs/cli/commands/ops.md#ops-addons-cpu-request) |
| Let `ops pods restart` recreate the pod of a single-replica stateful platform service (`vault`, `foundry-scout`) | On 2026-10-30, Longhorn auto-salvage gave two volumes a new device while their pods kept the old one mounted, so every write returned EIO (Vault for about 12.5 hours). Only a new pod remounts the volume. Neither namespace is in `ENCLII_OPS_RESTART_NAMESPACES`, so the fix was a break-glass pod delete. Recreating `vault-0` seals Vault, so the dry run must say so, and apply must require an explicit acknowledgement | P1 | engineering + owner decision | [ops pods restart](docs/cli/commands/ops.md#ops-pods-restart) |
| Add an audited `ops` scale verb (Deployment and StatefulSet replicas, plan-hash guarded) | Scaling to 0 and back is the only way to release a Deployment's stale staging mount: a rollout restart can start the new pod on the old staging mount. On 2026-10-30 this took a break-glass `kubectl scale` | P1 | engineering | — |
| Finish retiring sim4d | Since #927 `sim4d-services` has no automated sync and no resources finalizer. Scale its Deployments to 0 (break-glass until the `ops` scale verb above exists), later delete `infra/argocd/projects/sim4d/config.json` in a PR (only the Application goes), and drop `madfam-org/sim4d` from the deploy-pipeline monitor's repo list | P2 | coordinator after deploy | [Retiring a project](infra/argocd/README.md#retiring-a-project) |
| Give the `apps.retire` dry run the live Application | Since #932 the apply strips Argo's resources finalizers, refuses an ApplicationSet-generated Application (`refused`, HTTP 409) or one already being deleted, and warns when a parent Application tracks the target. The dry run (`enclii ops apps retire` without `--apply`) still answers with a fixed description and reads nothing, so a reviewer sees a refusal or warning only after `--apply`. Read the live Application in the dry run and report the finalizers the default would remove (or `cascade=true` would keep), the refusal the apply would return, and the parent-tracking warning | P2 | engineering | [ops: remaining adapter work](docs/cli/commands/ops.md#remaining-adapter-work) |
| Build the held Janua staging retirement write path | The six inert objects and the prepared claim are to be retired, and only the read-only preflight exists. Still to build, each separately reviewed: the preconditioned delete adapter (`DeleteOptions.preconditions` UID and resourceVersion, orphan propagation, reviewed EndpointSlice handling), the append-only retirement journal (intent before each delete, named absence after), the terminal `retired_held` disposition, the exact-coordinate delete permission for the AppProject (the service account has no AppProject delete today) and the successor permit. Prove the whole sequence and its failure paths in a disposable cluster and database first | P1 | engineering | [Retirement preflight](docs/runbooks/JANUA_STAGING_RETIREMENT.md) |
| Add an Enclii Vault unseal flow | Vault comes back sealed after any pod restart, including the stale-mount fix. `enclii vault status` prints a raw `kubectl exec … vault operator unseal` for the operator to run. An Enclii flow should take each share through hidden input on the operator's terminal, never through argv, chat, logs or the audit row | P1 | engineering | `packages/cli/internal/cmd/vault.go` |
| Wire `ops storage repair-plan` | It still returns the generic contract placeholder («adapter execution is not wired in this build»). Start with the stale-mount case: name each pod whose mount is on a superseded device, and the action that releases it (recreate the pod, or scale a Deployment to 0 and back). Guard apply with a plan hash | P1 | engineering | [ops command reference](docs/cli/commands/ops.md) |
| Detect stale Longhorn mounts | After a salvage, Longhorn reports the volume attached and healthy while a running pod keeps the old device. Writes fail, `/proc/mounts` still says `rw`, and nothing in Enclii or monitoring notices (2026-10-24 and 2026-10-30; neither paged anyone). Longhorn's own criterion is an API-only signal: a running pod whose `startTime` is earlier than its volume's `status.remountRequestedAt`. To confirm, compare the mount's device with the current `/dev/longhorn/<pvc>`. Expose it as an `ops storage` read, and as a gauge with a critical alert | P1 | engineering | — |
| Return replicas, engines, volume spec and settings from `ops storage longhorn` | The read returns volume status only. Diagnosing 2026-10-30 needed break-glass reads of replica nodes and failure times, engine nodes, and the auto-delete setting | P2 | engineering | — |
| Scrape Longhorn and fix its alert rules | No scrape job reads `longhorn-backend:9500/metrics`, so the six Longhorn rules have never had data. They also select `{robustness="degraded"}`, a label Longhorn v1.7.2 does not export: `longhorn_volume_robustness` is one gauge (0 unknown, 1 healthy, 2 degraded, 3 faulted). Add a critical `LonghornVolumeFaulted` on `max_over_time(longhorn_volume_robustness[15m]) == 3`; a salvaged volume is faulted for only seconds | P1 | engineering | `infra/k8s/production/monitoring/prometheus.yaml` |
| Page when monitoring loses the control plane | On 2026-10-30 the control-plane node was unreachable for nine minutes. `up{job="kubernetes-apiservers"}` was 0 and 100 targets were down, but no rule watches either. A kube-state-metrics node-readiness rule would not have fired: KSM ran on the far side and served its stale `Ready`. Add critical rules on the API-server scrape and on mass target loss, plus `KubeNodeNotReady` for single-node faults | P1 | engineering | `infra/k8s/production/monitoring/prometheus.yaml` |
| Add a Vault write canary and scrape Vault telemetry | Vault stayed up and unsealed while it could not write, so no seal or liveness check sees that failure. Add a CronJob that writes one KV path every 5 minutes (Kubernetes-auth role, policy for that path only) and pushes its last success to the pushgateway, with a critical staleness rule. Scrape Vault telemetry for `VaultSealed`. The policy and role need the Vault admin token once | P1 | engineering + owner step | — |
| Alert on I/O errors in logs | The 1,253 Vault `input/output error` lines sat in Loki for 12 hours. Loki runs no ruler, and fluent-bit ships no kernel log, so `EXT4-fs error` and `I/O error` never leave the node journal. Enable the ruler with Alertmanager as its target, and add the kernel journal input | P2 | engineering | — |
| Turn Longhorn's `autoDeletePodWhenVolumeDetachedUnexpectedly` back on, and give single-node-critical volumes a local replica | The setting has been `false` since 2026-01-12 (`infra/helm/longhorn/values.yaml`; the Argo app's inline values omit it). In Longhorn v1.7.2 it is the only path from a salvage's remount request to a pod restart, so a stale mount stays until a human notices. Trade-off: Vault would restart sealed and need unsealing, which is loud, instead of failing silently. Separately, Vault's volume keeps no replica on its engine's node (`dataLocality: disabled`), so losing that node's network loses every replica; `best-effort` keeps one local | P1 | owner decision | `infra/argocd/apps/storage.yaml` |

---

## Coupler Program — Agent Tool Plane (Jun–Oct 2026)

**Objective:** Sovereign Composio-class capabilities (delegated SaaS auth, tool execute, MCP, sandbox, triggers) in **`madfam-org/coupler`** (AGPL-3.0) — **not** embedded in Enclii or Janua.

| Track | Target | Blocker |
|-------|--------|---------|
| P0 Bootstrap | 2026-06-13 | Public repo + CI |
| P1 Janua Keyring | 2026-07-25 | ConnectedAccount (ADR-002) |
| P2 Coupler core | 2026-09-05 | Staging execute + 2 connectors |
| P3 Dev surface | 2026-10-03 | MCP + SDK + Selva PoC |
| P4 Parity | 2026-11-14 | Sandbox, triggers, 6 connectors |
| P5 Ecosystem GA | 2026-12-12 | Synthetics, runbooks, announce |

**Docs:** [AGENT_TOOL_PLANE.md](docs/strategy/AGENT_TOOL_PLANE.md) · [COUPLER_REMEDIATION_PLAN.md](docs/strategy/COUPLER_REMEDIATION_PLAN.md) · [COUPLER_EXECUTION_CHECKLIST.md](docs/strategy/COUPLER_EXECUTION_CHECKLIST.md)

**Enclii role:** onboard namespace, ops proxy (`madfam.ops.*`), docs — **no** SaaS connectors in switchyard-api.

**Runs parallel to** the Enclii Gate 4 SLO window; does not reset the Enclii GA clock.

---

## Current State (May 2026)

### Enclii (DevOps Platform) — Production-running beta

Platform foundation is live in production. Commercial launch (GA) is gated on ops proof, SLO evidence, and GTM publish — not net-new core features.

| Feature | Status | Notes |
|---------|--------|-------|
| Control Plane API | ✅ Production | Switchyard API at api.enclii.dev |
| Web Dashboard | ✅ Production | Next.js UI at app.enclii.dev |
| CLI | ✅ Production | `enclii init/up/deploy/logs` |
| Build Pipeline | ✅ Production | Buildpacks, Dockerfile, Roundhouse |
| GitOps | ✅ Production | ArgoCD App-of-Apps with self-heal |
| Storage | ✅ Production | Longhorn CSI; bet C staging-proven |
| Custom Domains | ✅ Production | Cloudflare for SaaS; bet B staging-proven |
| Preview Environments | ✅ Production | Bet A staging-proven |
| OIDC Authentication | ✅ Production | Janua SSO integration |
| GitHub OAuth | ✅ Production | Repo imports, linked accounts |
| Cost Allocation (Waybill) | 🟡 API + aggregator | `waybill-aggregator` writes hourly and daily usage and the daily per-workload resource ledger (`resource_daily`, usage only); Dhanam budget alerts and node cost allocation not wired (see backlog) |
| Billing / throttles UI+CLI | ✅ Production | `/projects/:slug/billing`, `enclii billing throttles` |
| Self-serve signup | 🟡 Staged | Disabled in prod until Wave 2 (O-17) |
| SLA / support / legal | 🟡 Draft | Wave 4 publish |
| Drift Detection | ✅ Production | Admin Console module live |
| UI Resilience | ✅ Production | Error/Loading coverage |


### Janua (Auth Platform) — Production (Auth0 parity)

| Feature | Status | Auth0 Equivalent |
|---------|--------|------------------|
| OAuth 2.0 / OIDC | ✅ Production | ✅ |
| Social Login (8 providers) | ✅ Production | ✅ |
| SAML 2.0 SSO | ✅ Production | ✅ |
| SCIM 2.0 Provisioning | ✅ Production | ✅ |
| Magic Links | ✅ Production | ✅ |
| TOTP MFA | ✅ Production | ✅ |
| WebAuthn/Passkeys | ✅ Production | ✅ |
| Backup Codes | ✅ Production | ✅ |
| Multi-tenant Orgs | ✅ Production | ✅ |
| RBAC | ✅ Production | ✅ |

---

## Q1 2026 (January - March)

### 🔐 Janua: Security Hardening

#### SMS MFA Integration
**Priority:** P1 | **Effort:** 1-2 weeks | **Dependencies:** Twilio/MessageBird account

**Scope:**
- Integration with Twilio Verify API (primary)
- MessageBird fallback for EU compliance
- Rate limiting (5 SMS/user/hour)
- Phone number verification flow
- Configurable per-tenant

**Implementation:**
```python
# apps/api/app/services/sms_mfa_service.py
class SMSMFAService:
    providers = ["twilio", "messagebird"]

    async def send_verification(self, phone: str, code: str):
        # Primary: Twilio Verify
        # Fallback: MessageBird
        # Rate limit: 5/hour per user
```

**Environment Variables:**
```bash
TWILIO_ACCOUNT_SID=
TWILIO_AUTH_TOKEN=
TWILIO_VERIFY_SERVICE_SID=
MESSAGEBIRD_API_KEY=  # Fallback
SMS_MFA_RATE_LIMIT=5  # per hour
```

---

#### Adaptive MFA (Risk-Based Authentication)
**Priority:** P1 | **Effort:** 2-3 weeks | **Dependencies:** Redis, GeoIP database

**Scope:**
- Risk scoring engine (0-100 scale)
- Challenge triggers based on risk signals
- Configurable risk thresholds per tenant

**Risk Signals:**
| Signal | Weight | Description |
|--------|--------|-------------|
| New IP Address | +30 | First login from IP |
| New Device | +25 | Unknown device fingerprint |
| Geographic Anomaly | +40 | Login from new country |
| Impossible Travel | +50 | Login from distant location within impossible timeframe |
| Failed Attempts | +20 | Recent failed login attempts |
| Off-Hours Login | +15 | Login outside normal hours |
| TOR/VPN Exit Node | +35 | Known anonymizer IP |

**Behavior:**
```
Risk Score 0-30:   Normal login (no challenge)
Risk Score 31-60:  Soft challenge (email verification)
Risk Score 61-80:  Hard challenge (MFA required)
Risk Score 81-100: Block + admin notification
```

**Implementation:**
```python
# apps/api/app/services/risk_scoring_service.py
class RiskScoringService:
    async def calculate_risk(self, context: LoginContext) -> int:
        score = 0
        score += self._check_ip_history(context.ip)
        score += self._check_device(context.device_fingerprint)
        score += self._check_geolocation(context.ip, context.user)
        score += self._check_impossible_travel(context)
        return min(score, 100)
```

---

#### Breach Detection (HaveIBeenPwned Integration)
**Priority:** P2 | **Effort:** 1 week | **Dependencies:** HIBP API key

**Scope:**
- Password breach check on registration
- Password breach check on login (optional)
- k-Anonymity API (no passwords sent to HIBP)
- Configurable enforcement (warn vs block)

**Implementation:**
```python
# apps/api/app/services/breach_detection_service.py
class BreachDetectionService:
    HIBP_API = "https://api.pwnedpasswords.com/range/"

    async def check_password(self, password: str) -> BreachResult:
        # Use k-Anonymity (send first 5 chars of SHA1 hash)
        sha1_hash = hashlib.sha1(password.encode()).hexdigest().upper()
        prefix, suffix = sha1_hash[:5], sha1_hash[5:]

        response = await self._query_hibp(prefix)
        return self._check_suffix_in_response(suffix, response)
```

**User Experience:**
- Registration: Block compromised passwords with helpful message
- Login: Warn existing users, suggest password change
- Admin: Dashboard showing breach statistics

---

### 🚀 Enclii: Platform Expansion

#### Cron Jobs / Scheduled Tasks (Timetable)

**Priority:** P1 | **Effort:** 2 weeks

**Scope:**
- Kubernetes CronJob generation from service spec
- Timezone support
- Execution history and logs
- Failure notifications

**Service Spec Addition:**
```yaml
apiVersion: enclii.dev/v1
kind: Service
metadata:
  name: my-service
spec:
  jobs:
    - name: daily-cleanup
      schedule: "0 3 * * *"  # 3 AM daily
      timezone: "America/New_York"
      command: ["node", "scripts/cleanup.js"]
      timeout: 300  # 5 minutes
      retries: 2
```

---

#### Cost Showback & Budget Alerts (Waybill)
**Priority:** P1 | **Status:** ✅ Beta | **Effort:** 2-3 weeks


**Scope:**
- Per-service resource metering (CPU, memory, storage, bandwidth)
- Per-tenant cost aggregation
- Budget threshold alerts (80%, 100%)
- Stripe billing integration (optional)

**Dashboard Features:**
- Real-time cost visualization
- Cost trends (daily/weekly/monthly)
- Per-project breakdown
- Budget vs actual graphs

---

## Q2 2026 (April - June)

### 🎯 Enclii: GA program execution (priority through July 2026)

All GA work is tracked in [COMMERCIAL_GA_MASTER_PLAN.md](docs/production/COMMERCIAL_GA_MASTER_PLAN.md). Q2 feature work below is **post-GA or parallel non-blocking** unless explicitly pulled into scope.

---

### 🌐 Enclii: "Vercel Killer" Features (post-GA / parallel)

#### Sovereign Serverless (Enclii Functions)
**Priority:** P0 | **Effort:** 4-6 weeks | **See:** Architecture Study below

**Goal:** Serverless function experience without vendor lock-in

**Scope:**
- `functions/` directory convention
- Scale-to-zero pods via KEDA
- Cold start < 500ms target
- Go, Python, Node.js, Rust support
- Edge middleware via Nginx/Lua

#### Multilingual Support (i18n)
**Priority:** P1 | **Status:** 🏗️ In Progress
**Goal:** Spanish-first (default), English, and Portuguese support.
- Hybrid URL strategy (cookie-based + query shareability)
- `next-intl` infrastructure planned
- Blocker: Registry access for `@janua/ui`


---

#### Preview Environment Enhancements
**Priority:** P1 | **Effort:** 2 weeks | **GA note:** Bet A shipped; enhancements post-GA

**Scope:**
- Automatic cleanup (TTL-based)
- Environment cloning
- Branch protection rules integration
- Preview comments on PRs

---

#### Multi-Region Deployments
**Priority:** P2 | **Effort:** 4-6 weeks

**Scope:**
- Region selector in service spec
- Cross-region database replication (PostgreSQL)
- Global load balancing via Cloudflare
- Regional failover automation

---

### 🔐 Janua: Enterprise Features

#### SSO Connections Marketplace
**Priority:** P2 | **Effort:** 3-4 weeks

**Scope:**
- Pre-configured SSO templates:
  - Okta
  - Azure AD
  - Google Workspace
  - OneLogin
  - PingIdentity
- One-click setup wizards
- Automatic metadata exchange

---

#### Session Management Dashboard
**Priority:** P2 | **Effort:** 2 weeks

**Scope:**
- Active session viewer (per user, per org)
- Remote session termination
- Session analytics (device, location, duration)
- Concurrent session limits

---

## Q3-Q4 2026 (Future Roadmap)

### Platform Maturity

| Feature | Quarter | Priority |
|---------|---------|----------|
| SOC 2 Type II Preparation | Q3 | P2 |
| Managed SaaS Option | Q3 | P3 |
| GraphQL API (Janua) | Q3 | P3 |
| Mobile SDKs Polish | Q3 | P2 |
| Enterprise Support Tier | Q4 | P3 |
| AI-Powered Anomaly Detection | Q4 | P3 |

---

## Feature Request Process

1. **Submit:** Open GitHub issue with `[Feature Request]` prefix
2. **Discuss:** Community + maintainer discussion
3. **Prioritize:** Quarterly roadmap review
4. **Implement:** PRs welcome for approved features

---

## Changelog

| Date | Change |
|------|--------|
| 2026-01-15 | Initial roadmap created |
| 2026-01-15 | SMS MFA, Adaptive MFA, Breach Detection added to Q1 |
| 2026-01-15 | Sovereign Serverless study initiated |
| 2026-02-25 | Q1 progress update: ArgoCD remediation (17 apps stable), npm-registry operational, Longhorn single-replica, monitoring exporters deployed. Identity rebranded from "Railway-style PaaS" to "open source DevOps platform". Waybill, Timetable, Junctions, Signal, Lockbox remain planned/unimplemented |
| 2026-05-01 | Platform Hardening Sweep: 100% error/loading boundary coverage across Switchyard and Dispatch. Waybill (Costs) and Drift modules launched in Admin Console. Multilingual (i18n) roadmap established (Spanish-first). |
| 2026-05-09 | Stability Remediation Plan Waves 0 & 1: Created master 5-wave remediation roadmap. Fixed digifab-quoting NestJS probe paths (/health instead of /api/health) and added 5s timeout. Re-enabled Prometheus platform and WAL rules, added custom pgBackRest health alerting rules. Created the reusable Production-Readiness Ratchet reusable CI pipeline and detailed runbooks (F1, F2, F5). |
| 2026-05-14 | Quote-flow verification roadmap added for Selva -> Yantra4D -> Cotiza -> ForgeSight, including Enclii-first operational checks and emergency-only direct production access. |
| 2026-05-22 | **Codebase audit remediation:** Phases 0–2 on `main`; security release checklist pending prod sign-off. |
| 2026-05-29 | **GA master plan:** [COMMERCIAL_GA_MASTER_PLAN.md](docs/production/COMMERCIAL_GA_MASTER_PLAN.md) — waves 0–4. Supersedes “95% ready” until Gate 5. Staging proofs A/B/C green 2026-05-23. Current program state: [COMMERCIAL_GA_TRACKER.md](docs/production/COMMERCIAL_GA_TRACKER.md). |
| 2026-05-30 | **Coupler Program:** Agent Tool Plane — separate AGPL repo, execution plan + checklist; Janua Keyring blocker documented. |
| 2026-10-02 | **Engineering backlog:** platform and fleet-wide pending work (runtime images without pip/npm, retry-safe startup connects, sharp and Next.js alignment) recorded in one canonical section. |


---

*Roadmap is subject to change based on community feedback and strategic priorities.*  
*Last updated: October 2, 2026*

---

## Cross-Ecosystem Quote Flow Verification (May-June 2026)

Enclii is the default control plane for operating and verifying the client quote flow. Direct `kubectl`, Helm, or container access is reserved for confirmed incidents or break-glass recovery.

### Scope

- [x] Add a quote-flow doctor that checks Selva worker readiness, Yantra4D project availability, Cotiza quote import readiness, ForgeSight verified pricing readiness, and auth/token presence.
- [ ] Add an authenticated smoke command for the client quote flow once safe test credentials are available.
- [ ] Surface ExternalSecret health for ForgeSight and other quote-path dependencies.
- [ ] Report whether the flow is client-ready, review-only, blocked by auth, blocked by missing market data, or blocked by unhealthy infrastructure.
- [ ] Store the runbook in ecosystem docs with exact Enclii commands and emergency escalation rules.

### Acceptance Gate

`enclii quote-flow verify --project <project> --agent selva --require-market-verified` or the equivalent Enclii operation must produce a reproducible pass/fail report without requiring direct production container access.
