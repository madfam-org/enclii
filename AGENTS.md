# Enclii Agent Operating Guide

> [!IMPORTANT]
> MADFAM-ENCLII-FIRST-LEGACY-RAW v1: This document contains legacy raw infrastructure command examples.
> Routine production operations must use Enclii web, API, or CLI. Treat raw
> `kubectl`, `helm`, SSH, provider CLI/API, `docker exec`, and direct container
> access as platform bootstrap or documented break-glass only, and record any
> missing Enclii adapter gap.
> Last Updated: 2026-10-18


<!-- MADFAM-AGENTS-CANONICAL v1 -->

This is the canonical instruction file for Claude, Codex, and any other LLM
agent working in this repository. `CLAUDE.md` is kept only as a compatibility
redirect and should not become the source of truth again.

## Required operating doctrine

- Read this file before making repo changes.
- Prefer existing repo conventions, scripts, and docs over introducing new
  patterns.
- Preserve user work and never revert unrelated changes.
- Treat production operations as Enclii-first: use Enclii web, API, or CLI for
  provisioning, deployment, observability, domains, secrets, provider
  operations, scaling, rollback, and remediation.
- Use direct `kubectl`, `helm`, SSH, provider CLIs/APIs, `docker exec`, or
  direct container access only for platform bootstrap or documented break-glass
  emergencies when Enclii is unavailable or lacks an implemented adapter.
- Record any missing Enclii adapter gap instead of normalizing raw production
  access in docs or runbooks.

## Change procedures that are easy to get wrong

- **Tunnel routes (`enclii providers cloudflare tunnels-apply`).** The dry run
  and the apply are two steps with a review between them; never run or paste
  them as one block.
  1. Dry run.
  2. Review every row.
  3. Apply with `--expect-plan <fingerprint>` bound to the reviewed plan.
  4. When a project's hostnames are served by more than one service or
     environment, rebind the junctions first (`enclii ops junctions rebind`,
     a dry run unless `--apply --reason`), then start again at step 1.

  A `REFUSED:` summary means nothing will be written; fix the junction data,
  not the route. Needs CLI `v1.0.0-alpha.14` or later. Procedure:
  [`docs/cli/commands/providers.md`](docs/cli/commands/providers.md#cloudflare-tunnels-apply-operator-procedure);
  background:
  [`docs/runbooks/ENCLII_JUNCTION_ROUTE_RECONCILIATION_2026-05-16.md`](docs/runbooks/ENCLII_JUNCTION_ROUTE_RECONCILIATION_2026-05-16.md).
- **GitHub-hosted runners are pinned to `ubuntu-24.04`**, ahead of GitHub
  moving `ubuntu-latest` to Ubuntu 26 on 2026-10-19. New workflows and doc
  examples use `ubuntu-24.04`; moving to 26 is a deliberate change.
- **Self-pinning workflows** (`weighbridge.yml`, `deploy-pipeline-monitor.yml`)
  retry a rejected digest-pin push up to 5 times. Each retry fetches, resets
  onto `origin/main`, re-applies the digest, and exits 0 when fresh main
  already pins it. Tested by `tests/scripts/test_digest_pin_push_retry.py`.
- **Never give a job in `build-publish.yml` a permission beyond `contents`,
  `packages` and `id-token`,** even a job that is skipped. GitHub checks every
  job of a called workflow against the caller's grant before anything starts,
  so one wider job ends every caller's run in `startup_failure`.
  `pin-pull-request` declares none and inherits the caller's. Tested by
  `tests/scripts/test_build_publish_pin_mode.py`; behaviour in
  [`reusable-workflows.md`](docs/guides/reusable-workflows.md#when-main-requires-status-checks).
- **`arc-runner-image.yml` moves `:stable` only after** both smoke checks and
  the cosign signature, and never from a pull request. Tested by
  `tests/scripts/test_arc_runner_image_promotion.py`.
- **Never switch an existing Deployment to `strategy.type: Recreate`.** Most
  Argo apps apply server-side; the live object keeps its defaulted
  `rollingUpdate` block and the API refuses the pair, so the sync never lands
  (#799). For a single-replica Deployment on a ReadWriteOnce volume use
  `RollingUpdate` with `maxSurge: 0` / `maxUnavailable: 1` (#804, Grafana).
  Guarded by `tests/scripts/test_deployment_strategy_switch.py`.
- **The `ci.yml` pin job (`commit-digests`) fails red when a built service is
  not pinned** (#787): a skipped scan, a missing digest artifact or an
  unverifiable signature. Other services' pins still land first. A main run
  red only on "Fail when a built service was not pinned" means that service's
  change is NOT deployed. Tested by
  `tests/scripts/test_commit_digests_unpinned_gate.py`.
- **ARC runner pins deploy through Argo** (`arc-runners-blue`,
  `arc-runners-deploy`), not through `arc-self-deploy.yml`, which on a push
  only validates: [`infra/k8s/production/arc/README.md`](infra/k8s/production/arc/README.md#how-a-merged-pin-reaches-the-pools).
- **Never `kubectl patch` a key into `monitoring/prometheus-rules`.** Prometheus
  loads every key, and under server-side apply Argo never removed keys another
  field manager wrote: an April hand-patch kept an unfiltered `PodNotReady`
  firing for finished Job pods until 2026-10-21. That ConfigMap now syncs with
  `Replace=true`, and `PrometheusRuleFileNotInGit` warns about a stray key.
  Add rules in `prometheus.yaml` and in that alert's `rule_group` regex;
  `tests/scripts/test_alert_noise_rules.py` checks the two match.
- **pgBackRest versions move together** (postgres init container, sidecar
  image, restore drill); `tests/scripts/test_pgbackrest_version_parity.py`.
- **Bundled cosign floors move together.** `apps/switchyard-api/Dockerfile`
  and `apps/roundhouse/Dockerfile` build cosign from source and `go get` the
  same dependency floors; a bump in the repo's `go.mod` does not reach them.
  `tests/scripts/test_bundled_cosign_floors.py` fails on drift or on a floor
  below its advisory's fixed version.
- **Every test file under `tests/scripts` must be named in a workflow.** CI
  runs that directory file by file, each from a step that names it. A
  `test_*.py` or `test_*.sh` file that no step names never runs, and nothing
  says so: four did not until #1049, one of them red on `main`. Add the file
  to a step in `.github/workflows/` in the PR that adds it; that PR cannot go
  through the label merge train. `tests/scripts/test_script_tests_run_in_ci.py`
  fails otherwise.
- **The label merge train (`fusionar-aprobado.yml`) merges as the GitHub App
  `madfam-fusionador`** (installed on this repo only; Contents and Pull
  requests write, no Workflows), minting a per-run token from
  `vars.FUSIONADOR_APP_ID` + `secrets.FUSIONADOR_APP_PRIVATE_KEY`. It goes red
  when it cannot merge an owner-approved PR (no identity, or a merge GitHub
  refused, e.g. a PR that changes `.github/workflows/`): a red `fusionar/tren`
  status and one comment per head; the PR stays approved. Agents never add
  `aprobado-para-fusionar` and never merge. GitHub blocked the public PR target trigger
  ([run annotation](https://github.com/madfam-org/enclii/actions/runs/50684690112)).
  The owner labels a green PR and dispatches from main with
  `gh workflow run fusionar-aprobado.yml --ref main -f pr_number=N -f head_sha=FULL_SHA`.
  New heads and reapplied labels require fresh dispatch. Scheduled and CI
  retries require the same PR, head and label event. The label counts only from an account in `APROBADORES_FUSION`; `gh` on an agent's
  machine is usually signed in as another one. github-script@v7 cannot
  `require('@actions/github')`; build extra clients with
  `new github.constructor({auth})`. Tested by
  `tests/scripts/test_fusionar_aprobado_train.py`.
- **`packages/sdk-py` models** are generated from `docs/api/openapi.yaml` with
  `datamodel-code-generator==0.83.0`; CI fails on drift. Regenerate in the
  same PR as a spec change.
- **The ASCII visual language is generated into five web applications.** Never
  edit an `ascii.css`, an `art.generated.ts`, or a file under
  `components/ascii-art` that says "Code generated". Change the source
  (`packages/cli/internal/asciiart`, or the dashboard's component), then run
  `go generate ./internal/asciiart` in `packages/cli` and commit every file it
  rewrites. `TestWebFilesAreCurrent` fails otherwise. Read
  [`DESIGN.md`](DESIGN.md) before changing how any surface looks.
- **Search engines: the console stays out, the public sites stay in.**
  `app.enclii.dev` (`apps/switchyard-ui`) sends `X-Robots-Tag: noindex, nofollow`
  on every response from `instrumentation.ts`, on Node's own HTTP server:
  `middleware.ts` misses `/_next/static`, and `headers()` in `next.config.js`
  misses the 308s Next answers by itself. `enclii.dev`, `www`, `docs` and
  `status` are other apps and must never send it site-wide; the file also exempts
  them by name. `app/robots.txt/route.ts` refuses nine AI crawlers and leaves
  `User-agent: *` open on purpose: a crawler that may not fetch a page never
  reads the header. Tested by `apps/switchyard-ui/instrumentation.test.ts`.
- **Pending work** lives in one place: the «Engineering backlog (platform and
  fleet-wide)» section of [`ROADMAP.md`](ROADMAP.md#engineering-backlog-platform-and-fleet-wide).
  Remove an item in the PR that finishes it.
- **Dedicated synthetic database runtime profiles** opt in with both
  `database_name` (`*_sim`) and `runtime_role`; defaults remain the legacy
  profile. Binding requires a Ready, dedicated, same-project addon and an
  owned persisted service namespace. The runtime gets no owner credential;
  migrations use the fixed separate migrator. Transport custody exports only
  the verified public CA certificate, never its key. See
  [`ONBOARDING_GUIDE.md`](docs/guides/ONBOARDING_GUIDE.md) and the native
  PostgreSQL 16 proof job in `ci.yml`. Do not describe a source/CI proof as
  live namespace, readiness, RLS or network validation.
- **Skipped tests** are inventoried in
  [`docs/testing/SKIPPED_TESTS.md`](docs/testing/SKIPPED_TESTS.md). Add a
  line there when you add one.

## Repo entrypoints

- `README.md`
- `ECOSYSTEM.md`
- `DESIGN.md` (the visual language every surface follows)
- `docs/`
- `infra/`
- `.github/workflows/`

## LLM context files

- `llms.txt` is the compact context index.
- `llms-full.txt` is the durable full-context map and operating contract.
- `AGENTS.md` is canonical for agent instructions.
- `CLAUDE.md` redirects here for Claude compatibility.
- `docs/PUBLIC_REPO_BOUNDARY.md` defines this repo's public documentation scope.

## Native MCP (cost ledger, RFC 0051)

- `POST /mcp` on switchyard-api (`api.enclii.dev`) serves agents Waybill's
  daily resource ledger: tools `usage_resource_daily` and `usage_node_daily`
  (titles `usage.resource_daily`, `usage.node_daily`), usage and requests
  only, no money, no write tools.
- Off unless `ENCLII_MCP_ENABLED=true`, which only the owner sets (404 when
  off). Callers: Janua machine tokens (`client_credentials`) with the API's
  audience, exact client-to-organization binding in `ENCLII_MCP_READ_CLIENTS`, holding
  `enclii-cogs:read`.
- A new Waybill route (`apps/waybill/http-routes.json`) or a new switchyard
  usage/billing/cost route fails CI until `internal/waybillmcp/coverage.go`
  marks it COVERED or EXEMPTED. Tool names allow no dots.
- Contract, gates, owner enablement and follow-ups:
  [`docs/operations/NATIVE_MCP.md`](docs/operations/NATIVE_MCP.md).

## Repo-boundary contract

- **No node identity in this repo, in any file type.** Hostnames, IP addresses
  and hardware SKUs are private. Public docs name a ROLE (control-plane,
  worker, builder) or use a `<TOKEN>` placeholder; manifests select nodes by
  LABEL (`role=builder`) and never by `kubernetes.io/hostname`; scripts read
  `${NODE_HOST:?}`-style required variables; tests use fixture names such as
  `node-a`. Resolve real values from `internal-devops/infrastructure/nodes.md`.
  Enforced by `scripts/public-hygiene-check.sh` (which reads its needles from
  a private pattern file via `MADFAM_HYGIENE_PATTERNS` and reports
  `classes_skipped=1` when that file is absent).
- `solarpunk-foundry` is the public ecosystem contract hub.
- `internal-devops` stores private operational details, raw topology, secrets, and sensitive runbook internals.
- Keep `enclii` docs focused on public-safe architecture and implementation.
- If uncertain, add minimal redacted context and a canonical pointer to private sources.
- See [`internal-devops` rollout plan](https://github.com/madfam-org/internal-devops/blob/main/docs/repo-boundary-remediation-plan.md) for cross-repo execution order.

## Maintenance

Regenerate or repair these files with
`internal-devops/scripts/sync-agent-docs.py` from the labspace ecosystem.

## Cursor IDE

- Open `labspace/madfam-platform.code-workspace` for platform work (not full `labspace/` root).
- Entrypoints: `apps/switchyard-api/`, `apps/switchyard-ui/`, `packages/cli/`, `infra/k8s/`.
- Default agent model: **Auto**; use **Opus 4.7** / **GPT-5.3 Codex** + Max Mode only for large infra/API spans.
- `.cursorignore` excludes `tests/golden/` and rendered manifests from indexing.
- Playbook: `internal-devops/ecosystem/cursor-usage-playbook.md`.
- Cursor harness truth: `internal-devops/ecosystem/cursor-harness-truth.md`.
