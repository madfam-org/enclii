# Enclii adapter gaps registry

Track operations that still require break-glass (`kubectl`, provider CLIs, manual secrets) until an Enclii web/API/CLI adapter exists.

| Gap | Current workaround | Target adapter | Priority |
|-----|-------------------|----------------|----------|
| Production build secrets | Manual `kubectl apply` per `infra/k8s/production/kustomization.yaml` comments | `enclii secrets` + ExternalSecrets sync | P1 |
| Cloudflare optional secrets | Manual kubectl when not in git | `enclii providers cloudflare` | P2 |
| Dispatch direct Cloudflare API | ~~`CLOUDFLARE_API_TOKEN` on Dispatch~~ | **Closed** — Dispatch uses Switchyard provider APIs (W3) | — |
| Policy-only kubectl comment | `infra/k8s/policies/enclii-default-deny.yaml` header | ArgoCD app docs only | P3 |
| Makefile `deploy-prod` | Break-glass raw `kubectl apply -k` only | `enclii deploy` / GitOps-only path | P2 |
| GA staging-proof secrets | Manual `workflow_dispatch` + repo secrets | GitHub Environment `commercial-ga-staging` — **8/8 populated** 2026-05-30 | P2 |
| Enclii Vault `internal_api_key` backfill | ~~Manual `VAULT_TOKEN` + `scripts/backfill-vault-path-from-k8s-secret.sh`~~ | **Closed** — `enclii secrets vault-backfill` merges K8s Secret keys into Vault KV v2 and force-syncs merge ESO | — |
| Switchyard Vault writer bootstrap | Manual `vault-credentials` + `scripts/provision-switchyard-vault-writer.sh` | Automated token rotation via K8s auth (future) | **P0** — intake returns `503` until secret exists |
| Signup verification email (Resend) | ~~Janua bridge~~ | **Closed** — `enclii.dev` verified; Vault backfill via `enclii secrets vault-backfill`; `providers.resend.*` + Dispatch Provider Hub | — |
| Agent SaaS tool plane (`madfam.ops.*` proxy) | N/A — not built | Coupler `madfam.ops.*` → Enclii `providers.*` / `ops.*` (admin JWT) | P1 — track in [COUPLER_REMEDIATION_PLAN.md](strategy/COUPLER_REMEDIATION_PLAN.md) |
| GitOps deploy tracking has no reconcile fallback | ArgoCD Notifications push (`/v1/callbacks/argocd-sync`) is the **only** release/deployment/activity signal for externally-managed (GitOps) services; if the push channel breaks, tracking silently freezes | ArgoCD `Application` poller in switchyard-api (reads `status.sync.revision` + `status.summary.images` directly) **or** relax the K8s-poll reconciler to track image-digest changes for name/repo-matched services (not only `enclii.dev/managed-by: switchyard`) | **P1** — see progress log 2026-07-12 |
| `ops.pods.restart` apply not wired | ~~`--apply` returned HTTP 501 `adapter_required`, so a wedged pod needed break-glass `kubectl delete pod` and a workload restart needed `kubectl rollout restart`. The common case was a StatefulSet pod crash-looping on an old revision, which `OrderedReady` never replaces (loki-0, 2026-10-14, after #736).~~ | **Closed** — `enclii ops pods restart <kind>/<name>`: a rollout restart of a Deployment, StatefulSet or DaemonSet, or the recreation of one controller-owned pod (the stuck-ordinal case, flagged by the StatefulSet dry run). Platform rank, `ENCLII_OPS_RESTART_NAMESPACES` allowlist, audit row before the mutation. See the progress log, 2026-10-14 | — |
| k3s packaged addons (CoreDNS replicas) | CoreDNS is k3s's packaged `coredns` manifest, applied by the k3s server and not by GitOps; nothing in this repo manages it. It runs 1 replica, so cluster DNS lives on one node. Raising it is a break-glass `kubectl -n kube-system scale deployment coredns --replicas=2` by the owner (the packaged manifest sets no `replicas`, and already spreads by hostname with `DoNotSchedule`) | An `ops` operation for the replica count of a named kube-system addon, audited, or a GitOps-owned CoreDNS with `--disable=coredns` on the server | P1: DNS is a single-node dependency of every workload (infra-stability audit 2026-10-17, E2-04) |
| Cloudflare tunnel route and DNS deletion | ~~Enclii can add and reconcile tunnel routes and DNS records but cannot delete one. Retiring a public hostname (2026-10-17: two operator consoles closed to the tunnel by #772) leaves its route and record to the Cloudflare dashboard, as break-glass~~ | **Closed** — `enclii providers cloudflare route-delete <hostname>`: removes the hostname's ingress rules from the platform tunnel and deletes its DNS records that point at that tunnel. Dry run first, apply bound to its `plan_fingerprint` (`--expect-plan`, required). Refuses a hostname an Enclii service or junction declares, a name with A/AAAA/CNAME records pointing elsewhere, and a tunnel configuration without a catch-all rule. Platform rank. See the progress log, 2026-12-17 | — |
| Redirect Rules unreadable in the platform zone | `providers cloudflare redirects` and `redirect-apply` fail with Cloudflare API error 10000 (Authentication error) on the platform zone: the provider token cannot read that zone's Redirect Rules (dynamic redirect ruleset), so no edge redirect can be planned there through Enclii (seen 2026-12-17) | A token with Zone Rulesets read and edit on the platform zone, provisioned through Enclii like the other Cloudflare credentials, and a credential-readiness check that names the missing permission | P2 |
| Shared Postgres server settings read | No Enclii read returns `pg_settings` (for example `max_connections`, `shared_buffers`) of the shared Postgres; `enclii db wal-status` needs a local kubeconfig. #785's settings (2026-10-18) were confirmed by an operator read, not through Enclii | A read-only `ops`/`db` operation that returns named server settings and connection counts | P2 |
| Scale a retired legacy project to 0 | A legacy `projects/<name>/config.json` project has no Enclii service bound to an explicit workload target, so Enclii's scale path does not reach it. After `"lifecycle": "retired"` drops its Argo auto-sync, its Deployments are scaled to 0 with break-glass `kubectl -n <namespace> scale deploy --all --replicas=0` ([Retiring a project](../infra/argocd/README.md#retiring-a-project); sim4d, 2026-11-04) | An audited `ops apps` operation that scales a retired project's Deployments to 0, refusing while its Application still auto-syncs | P3 |
| ARC runner image read | `enclii ops runners arc` returns scale-set runner counts but not the runner image, so the digest a pool actually runs is read with break-glass `kubectl` (`infra/k8s/production/arc/README.md`) | Add each scale set's runner and init-container image to the `ops.runners.arc` read | P3 |
| Node scheduling reads (taints, allocatable, requests) | None through Enclii: node taints, conditions and allocatable-vs-requested cannot be read, so whether a constraint (`required` anti-affinity, a spread) can be satisfied is inferred from pod placement | A read in `ops` (or `admin topology`) that returns, per node ROLE, taints, conditions, allocatable and summed requests, never hostnames or IPs | P2 |
| Managed-DB plan change | No producer for `addon.plan.changed`: an addon cannot move from one plan to another. `enclii ops addons memory` (raise only, up to 2Gi) and `ops addons cpu-request` change one Cluster's resources but leave the addon row on its old plan and `config`, so metering and `enclii addon ls` still show the old size, and storage is not resized with them | `enclii addon plan <addon> --plan <code>`: dry run and apply bound to the plan, moving the Cluster's CPU, memory and storage together with the row's plan and config, audited, with the restart stated | P2: a too-small plan already cost one production addon five weeks of base backups (2026-11-12 to 2026-12-17; [ADDON_BACKUPS.md](runbooks/ADDON_BACKUPS.md#a-base-backup-oomkilled-in-the-instance)) |
| Addon restore drill | `scripts/restore-addon.sh`: break-glass `kubectl` (namespace, credential copy, recovery Cluster, row counts over `kubectl exec`), dry run first and bound to its `PLAN-HASH` with `--expect-plan` (2026-10-26). Backups themselves are converged by switchyard-api; only the proof is manual | `enclii ops addons restore-drill <addon>`: dry run returns the plan and hash, apply with `--expect-plan` and `--reason`, audited, result row recorded; then a schedule | P1: a backup nobody restores is a hypothesis ([ADDON_BACKUPS.md](runbooks/ADDON_BACKUPS.md)) |
| Monitoring reads and a test alert | None through Enclii: the value of a series, the state of a rule in `rules-eval`, the receiver an alert would take and a marked test alert all need break-glass `kubectl exec` in `monitoring` (`promtool query`, `amtool config routes test`, `amtool alert add`), on the owner's word each time. `enclii observe alerts` lists Switchyard's own checks, not Alertmanager's, and `ops logging delivery` reads one fixed query. Used on 2026-12-24 to prove the route of [#1176](https://github.com/madfam-org/enclii/pull/1176). `amtool config routes test` needs `--config.file` with the mounted config: read through the API, the webhook URLs come redacted and it refuses them | Read-only `ops` operations for one named series or rule and for the route of a label set, returning the receiver's name and never its recipients; plus a test alert that is dry run first, marked as a test, expires by itself and is audited | P2: until then «does this alarm reach a person?» cannot be answered through Enclii |
| CI registry token on a new repo | `infra/k8s/base/verdaccio/token-rotation-cronjob.yaml` copies `NPM_MADFAM_TOKEN` to org repos only when it rotates the token, and the org-level secret is not visible to every new private repo, so a repo created between rotations gets E401 from `npm.madfam.io` in CI. 2026-11-12: the owner piped the token into `madfam-org/telemetry-gate` with break-glass `kubectl … get secret npm-token-rotation-creds … \| gh secret set` | Propagate the current token (without rotating) to a named repo on demand, e.g. `enclii providers github secret-sync NPM_MADFAM_TOKEN --repo <org/repo>`, or have `enclii onboard` do it | P2 |

When closing a gap, remove the row and link the PR that added the adapter.

## Progress log

### 2026-12-17 — `providers cloudflare route-delete` wired (row closed)

- `enclii providers cloudflare route-delete <hostname>`: retires one public hostname from the platform tunnel
  (`ENCLII_CLOUDFLARE_TUNNEL_ID`). The dry run reads the tunnel configuration (with its version), the zone's A, AAAA
  and CNAME records for the name and the hostnames Enclii services and junctions declare, and prints the rules it
  would remove, the records it would delete and a `plan_fingerprint`. The apply re-reads the same state, is refused
  without `--expect-plan` or when the plan changed, writes the tunnel configuration without the hostname's rules and
  then deletes the planned records. A record delete that fails after the route was removed reports
  `partially_applied` with what changed.
- Refusals: a declared hostname (retire it in the service or junction), records that do not point at the platform
  tunnel, and a configuration whose last rule is not a catch-all. The catch-all is never touched; TXT, MX and other
  types at the name are not read.
- Platform rank, dry run included, like `redirect-apply`. No audit row of its own: the audit middleware records the
  request and its reason, as for the Hetzner storage applies.

### 2026-12-05 — R2 usage and the Longhorn backup store are readable through Enclii

Three gaps, found while asking why the object-storage bill kept growing, closed
in one change:

- `enclii providers cloudflare r2` answered `adapter_unconfigured`: the read
  adapter had no credential and no implementation. It now reads R2 usage for a
  bucket or the account from Cloudflare's GraphQL Analytics API: operations by
  call type and billing class, the hourly shape, status codes, storage
  (`apps/switchyard-api/internal/r2analytics`). Cloudflare's dataset offers no
  breakdown by key prefix; the read says so.
- No intake target or mint existed for a read-only Cloudflare analytics
  credential. `enclii ops secrets provision-cloudflare-analytics` mints one
  server-side (only `Account Analytics Read`), proves it can read, and merges
  it into Vault under the new intake target `enclii/cloudflare-analytics-read`;
  plan-hash guarded, audited, never returned. Same pattern as
  `ops addons backup-credential`.
- Nothing read Longhorn's backup settings or the backup volumes in the store
  (`ops storage longhorn` returns volumes; `settings-apply` covers CPU settings
  only). `enclii ops storage backup-target` reads the settings with the poll
  interval, the BackupTarget, every backup volume with its backup count and
  stored blocks, and the recurring jobs, read-only. RBAC: `get`, `list`,
  `watch` on `backuptargets`, `backupvolumes`, `backups` and `recurringjobs`
  of `longhorn.io`, and no write verb.

Still open: deleting a backup volume's off-site backups, or a detached volume's
backups, has no Enclii operation. It deletes off-site data, so it stays a
decision of the owner before it becomes an adapter.

Procedure: [`cli/commands/providers.md`](cli/commands/providers.md#cloudflare-r2-usage),
[`cli/commands/ops.md`](cli/commands/ops.md#ops-storage-backup-target).

### 2026-11-02 — Full sync clears completed Argo operation state atomically

Boundary checkpoint: platform engineering; public source behavior only. Runtime
receipts and recovery details remain in `internal-devops`; see
[PUBLIC_REPO_BOUNDARY.md](PUBLIC_REPO_BOUNDARY.md).

Replacing an Application's root `operation` alone can retain a previous
selective sync in `status.operationState`: Argo's controller merge-patches the
new state and can inherit omitted resource filters and automated flags. The
source fix matches [Argo CD v3.2.5 SetAppOperation](https://github.com/argoproj/argo-cd/blob/v3.2.5/util/argo/argo.go#L811-L835): clear only the completed operation state and assign the
new operation in one resource-version-conditional Application Update. The
[Application CRD](https://github.com/argoproj/argo-cd/blob/v3.2.5/manifests/crds/application-crd.yaml)
has no status subresource. Other status/history remains; active or unknown
operation state refuses and a concurrent update is never retried. Source tests
do not establish deployed hook execution; release verification remains separate.

### 2026-11-01 — The backup sweep clears a ScheduledBackup wedged behind `walArchivingFailing`

In CloudNativePG 1.29 a Backup in phase `walArchivingFailing` never ends, and
its ScheduledBackup takes no other backup while it exists («The system is
already taking a backup for this ScheduledBackup, retrying in 60 seconds»).
That kept two addon schedules without a daily for 4–5 days after archiving
recovered, and the fix on 2026-11-01 was a break-glass `kubectl delete backup`
for each. The addon backup sweep now deletes such a Backup itself: only one its
cluster's own Enclii schedule created, only while the Cluster reports
`ContinuousArchiving=True`, with an `addon.backup.wedged_deleted` audit row
before and after the UID-preconditioned delete
(`apps/switchyard-api/internal/addons/postgres_backup_wedged.go`).
RBAC: `delete` on `backups.postgresql.cnpg.io`. Procedure:
[`runbooks/ADDON_BACKUPS.md`](runbooks/ADDON_BACKUPS.md#a-schedule-wedged-behind-walarchivingfailing).

### 2026-10-26 — `ops pods restart` recreates CNPG instance pods in project namespaces

On 2026-10-24 a project database instance kept a broken volume mount after a
node fault, and the fix was a break-glass `kubectl delete pod`:
`ENCLII_OPS_RESTART_NAMESPACES` lists platform namespaces, and project
namespaces are never listed. `pod/<name>` in an Enclii `project-<id>`
namespace now recreates a CloudNativePG instance pod of an Enclii addon of
that project, and nothing else; apply needs `--expect-uid`
(`apps/switchyard-api/internal/api/operator_pods_restart_cnpg.go`). No RBAC
change: pod `delete` and Cluster `get` were already in the ClusterRole.
Procedure: [`docs/cli/commands/ops.md`](cli/commands/ops.md#cnpg-instance-pods-in-project-namespaces).

### 2026-10-17 — Longhorn replica count: drift is visible, changing it is not wired (gap open)

`storageclass-apply` now asks for 2 replicas on `longhorn` and
`longhorn-replicated`, and its dry run and apply report a live class whose
`numberOfReplicas` differs as `drift` (status `drift_detected`) instead of
"already present". It still never mutates an existing class. Open gaps, each
done today by break-glass `kubectl` or the Longhorn UI:

- deleting a StorageClass so `storageclass-apply` can recreate it
  (parameters are immutable);
- reading and patching a Longhorn volume's `spec.numberOfReplicas`
  (`ops storage longhorn` does not return it);
- reading StorageClass parameters (`ops storage volumes` returns only the
  class name);
- moving a volume between recurring-job groups (the
  `recurring-job-group.longhorn.io/<group>` volume labels) and deleting the
  snapshots the old group leaves behind
  (`infra/helm/longhorn/recurring-jobs.yaml` header).

### 2026-10-14 — `ops pods restart` wired (row closed)

`enclii ops pods restart` advertised a capability whose apply returned HTTP
501, so restarts went through break-glass `kubectl`: deleting a crash-looping
StatefulSet pod that `OrderedReady` would not replace (`loki-0`), and rolling
Deployments so they read a changed Secret. The adapter now does both
(`apps/switchyard-api/internal/api/operator_pods_restart.go`):

- `deployment|statefulset|daemonset/<name>` sends `kubectl rollout restart`'s
  strategic-merge patch, the pod-template annotation
  `kubectl.kubernetes.io/restartedAt`, and nothing else.
- `pod/<name>` deletes one pod owned by a ReplicaSet, StatefulSet or DaemonSet,
  with a UID precondition and the pod's own grace period. Other pods are
  refused. The StatefulSet dry run marks a pod that is not Ready and runs a
  revision other than the update revision as `stuck`, and prints the
  `pod/<name>` command for it.
- Guards: the route needs the database-resolved `platform_admin` rank (the
  same guard as `jobs suspend` and `apps tracking`), so tenant administrators
  cannot reach it. The namespace must be in `ENCLII_OPS_RESTART_NAMESPACES`
  (empty refuses all; `kube-*` is refused even when listed). Apply needs
  `--reason`. An audit row (actor, time, object, UID, reason, patch) is written
  before the mutation, and nothing is changed if it cannot be written; a second
  row records the result. `--expect-uid` binds the apply to the reviewed object.
- RBAC (`infra/k8s/base/rbac.yaml`): `get`/`patch` on StatefulSets and
  DaemonSets and `delete` on pods, added to the `switchyard-api` ClusterRole.
  Deployment patch was already granted there. The namespace allowlist is
  enforced by the API, because RBAC would need one Role per namespace.

Procedure: [`docs/cli/commands/ops.md`](cli/commands/ops.md#ops-pods-restart).
PR: feat/ops-pods-restart-adapter.

### 2026-08-17 — `domains add` provisions the edge (issue #386 closed)

`enclii domains add` used to write the `custom_domains` row and print manual
DNS instructions while creating **neither** the DNS record nor the tunnel
ingress rule — reproduced on two platforms (eido 2026-07-10, nauta
2026-08-16), both hand-fixed under break-glass §4. The manifest deploy path
already called `provisionDomainEdge`; the CLI/API path now takes the same
door on both the create and already-registered branches
(`internal/api/networking_handlers.go` `AddServiceDomain`).

Because the machinery already existed, this also closes the two sharp edges
the issue named: **zone resolution by hostname** (`bestZoneMatch` in
`internal/cloudflare/dns.go` — a `madfam.io` host can never be written into
the stored `enclii.dev` zone default) and the tunnel config write preserves
the catch-all rule. Manual `dns_instructions` now appear ONLY for a
client-owned domain whose records the platform cannot write.

PR: fix/domains-add-provisions-edge.


### 2026-07-12 — ArgoCD Application poller lands (ships dark)

Implemented adapter option 1 from the row below: a read-only ArgoCD `Application`
poller in switchyard-api (`internal/api/argocd_poller.go`). It lists Applications
on an interval and reconciles release/deployment/activity records directly from
`status.sync.revision` + `status.summary.images` + `status.health`, independent
of the notifications webhook, so a frozen push channel (OutOfSync-but-healthy)
no longer stops tracking.

- **Shared logic, no divergence.** The webhook loop was refactored into
  `Handler.processArgocdSyncRequest` (+ `argocdServiceForImage` for
  image→service association); the poller calls the same function, so records are
  identical. Source is stamped `tracking_source: webhook|poller`.
- **Idempotent.** Dedup key is `(service, git revision)` (image-digest fallback
  when no revision); a steady-state Application produces no writes.
- **Ships dark.** Gated by `ENCLII_ARGOCD_POLLER_ENABLED` (default `false`);
  cadence via `ENCLII_ARGOCD_POLL_INTERVAL` (default `3m`, floor `30s`).
  Read-only against the cluster (list Applications only; writes are DB records).
- Docs: `docs/guides/DEPLOYMENT_TRACKING.md` (design + env names). Unit tests
  cover the observation extraction, `(service, revision)` dedup, the
  reconcile decision (create-once / idempotent no-op / unknown-skip), and
  interval parsing.

**Row stays open** until the flag is enabled on prod and a poll is confirmed to
re-establish a frozen service's tracking (e.g. `tulana-services`). Close it then,
linking this PR.

### 2026-07-12 — GitOps deploy tracking has no reconcile fallback (tulana freeze)

**Symptom.** `enclii releases tulana-api --all`, `enclii deployments list`, and
`enclii activity list` returned state frozen at **2026-06-04** for the `tulana`
project (service `2e0cf4c9-7afc-4cf3-9207-ec68a8b37a56`), even though tulana's
production kept rolling — prod runs api digest `ba27878a`, pinned by
`madfam-org/tulana@050974a` on **2026-07-11**.

**Root cause — architectural, not an association bug.** enclii's only live
tracking channel for a GitOps service is the **ArgoCD Notifications → webhook
push** to `POST /v1/callbacks/argocd-sync`
(`argocd-notifications-cm.yaml` triggers `on-sync-succeeded` /
`on-sync-failed`; handled by `internal/api/argocd_callbacks.go`, which maps
`app.status.summary.images` → service by name and creates the
release + deployment + audit-activity records). For tulana this is the *sole*
channel because:

- **The K8s-poll reconciler cannot back it up.** `internal/reconciler/controller_sync.go`
  (`runK8sSync` → `syncDeploymentToDatabase`) only creates release/deployment
  records for Deployments labeled `enclii.dev/managed-by: switchyard`
  (`isEncliiManagedDeployment`). tulana's manifests are authored in
  `madfam-org/tulana` and carry only `app.kubernetes.io/*` labels, so the poll
  path does health propagation by name **but never creates release/deployment
  rows**.
- **tulana CI never calls enclii.** `tulana/.github/workflows/deploy-api.yml`
  only builds, cosign-signs, and writes a digest-pin commit — it emits no
  `ci_callback` lifecycle events and there is no `github_webhook` release path
  in play. (deploy-web.yml likewise.)

So when the ArgoCD push channel goes quiet, tracking freezes with **no
self-healing** — the failure mode this ecosystem hit. The `tulana-services`
ArgoCD app has been **OutOfSync (Git drift, healthy pods)** since early June
(internal-devops `audits/2026-06-04-tulana-prod-data-truth-audit.md`,
`runbooks/2026-06-14-enclii-project-health-remediation.md`). An OutOfSync app
whose sync operations don't cleanly reach `operationState.phase == Succeeded`
on each new revision stops emitting the `on-sync-succeeded` notification, so no
new callback reaches enclii — while GitHub Actions keeps pinning digests and
the already-admitted pods keep serving. The image→service association itself is
correct and unchanged: `ghcr.io/madfam-org/tulana-api@sha256:…` →
`extractServiceCandidates` → `tulana-api` → `Services.GetByName`; the image name
and callback/notification code have not changed since the tracking last worked.

**Operator action (unfreezes tracking now).** Resolve the `tulana-services`
Git drift and re-sync so the app returns to Synced and resumes emitting sync
notifications (per `2026-06-14-enclii-project-health-remediation.md`). A hard
re-sync produces a fresh `on-sync-succeeded` callback and re-establishes the
current release/deployment row; the June-4→now gap is not automatically
backfilled (records are only created on notification receipt).

**Adapter that closes the gap durably (either is sufficient):**
1. **ArgoCD `Application` poller in switchyard-api.** `internal/argocd` already
   holds a dynamic client for the `applications` GVR (used by
   `application_reconciler.go`). Add a read reconciler that lists Applications,
   reads `status.sync.revision` + `status.summary.images`, and reconciles
   release/deployment/activity rows directly — independent of the
   notifications controller. This is the true ArgoCD-event adapter and is
   immune to notification-channel breakage.
2. **Relax the K8s-poll reconciler.** Let `syncDeploymentToDatabase` create a
   new release/deployment when a *registered* service (matched by name or
   git-repo) is running an image digest that differs from its latest tracked
   release — not only when `enclii.dev/managed-by: switchyard` is present.
   Gate on service registration to avoid importing unmanaged workloads.

Until one ships, GitOps services depend on an unmonitored push and can silently
stop reporting. Close this row with the PR that lands the poller/reconcile path.

### 2026-06-15 — Secret intake (chat-safe handoff)

`enclii secrets intake targets|submit|status` routes operator credentials into Vault
via Switchyard without values in agent transcripts. Requires `vault-credentials`
K8s secret — run `scripts/provision-switchyard-vault-writer.sh`. See
`docs/runbooks/SECRET_INTAKE.md`. Close P0 vault-writer bootstrap row when
provisioned and `enclii secrets intake targets` succeeds on prod.

### 2026-05-25 — Secrets adapter surface

`enclii secrets sync EXTERNAL_SECRET --namespace <ns>` now routes routine ExternalSecret reconciliation refresh through the audited Enclii ops contract (`ops.secrets.sync`, backed by the existing refresh adapter). This replaces ad-hoc `kubectl annotate externalsecret ... force-sync=...` for the common sync case.

`enclii secrets vault-backfill SOURCE_SECRET --namespace <ns> --vault-path <path> --external-secret <name>` now replaces the manual Vault backfill script for merge ESO migration. The server reads source Kubernetes Secret values, normalizes keys to lower snake case, merges them into Vault KV v2, omits values from responses, and force-syncs the target ExternalSecret when supplied.

`enclii secrets rotate TARGET` now supports audited ExternalSecret rotation cutover apply (`ops.secrets.rotate`) once the backing provider value/version has already been staged. The adapter patches rotation metadata plus `force-sync` without reading or writing secret values, then points verification back to `ops.secrets.external`.

Keep the P1 production-build-secret gap open until Enclii can generate/write new provider values, verify dual-consumer rollout, and revoke old values end-to-end.

### 2026-05-25 — Cloudflare provider CLI hardening

`enclii providers cloudflare dns-apply` now exposes the concrete DNS mutation flags used by the existing server-side Cloudflare adapter: `--type`, `--content`, and `--proxied`. `enclii providers cloudflare credentials` is also exposed as a contract-read surface for provider credential readiness.

Keep the Cloudflare optional-secrets gap open until the credentials read endpoint reports concrete provider environment state instead of only the generic operation contract.

### 2026-05-30 — Coupler Program (Agent Tool Plane)

Documented separate AGPL repo `madfam-org/coupler` for Composio-class agent tools. Enclii retains operator Provider Hub only; end-user SaaS connectors and MCP live in Coupler. See `docs/strategy/COUPLER_REMEDIATION_PLAN.md`. Open adapter gap: `madfam.ops.*` proxy (closes in Coupler P4).

### 2026-05-29 — GA adapter surfaces (Wave 0 engineering)

- `enclii projects reconcile-services <slug>` — admin POST `/v1/admin/projects/:slug/reconcile-services`
- `enclii db schema` + `GET /v1/admin/db/schema` — migration version, dirty flag, GA column checks (migration 030 `rollout_blocked_reason`)
- `enclii ops storage settings-apply` — Longhorn CPU settings from helm values (O-5)
- `enclii ops storage prune-detached` — delete orphaned Longhorn volumes (O-4): detached with a Released PV or none; Bound claims refused; apply needs `--expect-plan` (2026-10-26)
- `enclii admin ga-verify` — Wave 0 security + schema + Longhorn plan smoke
- `scripts/wave0-ga-ops.sh` — Enclii-first Wave 0 orchestration (O-4–O-6)

### 2026-05-29 — Wave 1 stability adapters

- `enclii ops apps sync-sweep` — batch sync drifted Argo apps with default exclusion `network-policies` (O-8)
- `enclii admin ga-verify --stability` — Wave 1 read-only checks (Argo drift, Vault, policy)
- `scripts/wave1-ga-ops.sh` — Enclii-first Wave 1 orchestration (O-8–O-11)

### 2026-05-29 — Wave 1.5 storage + cosign adapters

- `enclii ops storage storageclass-apply` — create missing Longhorn StorageClasses from GA manifest
- `enclii ops policy cosign-enable` — label phased namespaces for Kyverno cosign enforce (O-11)

### 2026-05-29 — Cloudflare tunnel route reconcile adapter

- `enclii providers cloudflare tunnels-apply --project <slug>` — diff junction domains against live tunnel ingress and apply corrected K8s service backends (since 2026-10-01: derived from each junction's service and environment, with a repoint guard; see `docs/runbooks/ENCLII_JUNCTION_ROUTE_RECONCILIATION_2026-05-16.md`)
- Replaces break-glass `enclii junctions add` / manual Cloudflare tunnel edits when routes point at wrong namespaces

### 2026-05-29 — ESO sync-sweep + post-deploy adapter smoke

- `enclii ops secrets sync-sweep` — batch force-sync ExternalSecrets with `Ready!=True` in GA namespaces (`enclii`, `data`, `monitoring`, `cloudflare-tunnel`)
- `scripts/post-deploy-ga-adapters.sh` — verify Wave 0–1.5 adapter routes are live after deploy

### 2026-05-30 — Switchyard-api Longhorn ops RBAC

`infra/k8s/base/rbac.yaml` now grants `switchyard-api` delete on `longhorn.io/volumes`, patch on `longhorn.io/settings`, and list/create on `storageclasses`. `enclii ops storage prune-detached`, `settings-apply`, and `storageclass-apply` verified on prod after `core-services` sync (`85ad80a3`).

### 2026-05-30 — Staging env bootstrap + ops runbook

- GitHub environment `commercial-ga-staging` created on `madfam-org/enclii`
- `scripts/setup-commercial-ga-staging-env.sh` — idempotent env check + missing secret report
- `scripts/ga-ops-runbook.sh` — ROI-ordered public proof → adapter smoke → Wave 0/1
- `scripts/security-release-tenant-smoke.sh` — O-3 step 3 tenant junction/cron IDOR smoke (requires non-admin token)
- `enclii secrets vault-backfill` — O-10 Vault backfill + ESO refresh through Switchyard API

## 2026-05-25 Cloudflare credential-readiness adapter

Implemented the local API handler for `providers.cloudflare.credentials` after production preflight confirmed the deployed API returns `404 unsupported operation cloudflare.credentials`.

- Registered `cloudflare.credentials` as a read-only provider action.
- Added metadata-only readiness output for required config keys: `ENCLII_CLOUDFLARE_API_TOKEN`, `ENCLII_CLOUDFLARE_ACCOUNT_ID`, `ENCLII_CLOUDFLARE_ZONE_ID`, and `ENCLII_CLOUDFLARE_TUNNEL_ID`.
- The handler returns presence booleans and service wiring state only; it does not return secret values.
- Deployment remains required before production preflight can pass this capability.
