---
title: ops
description: Audited MADFAM operator workflows for Kubernetes, Argo, jobs, storage, policy, and runners
---

# `enclii ops`

`enclii ops` is the contract-first replacement layer for routine direct
`kubectl`, Argo, Longhorn, ExternalSecrets, Kyverno, CronJob, and ARC operations.

Mutating commands are dry-run by default. Use `--apply --reason "..."` only
when the corresponding server-side adapter is wired and the audit reason is
clear.

Read-only commands call live Switchyard adapters when configured. Current first
coverage includes Argo/Application status and drift summaries, pod
diagnosis/logs, CronJob inventory and manual triggers, PVC/PV inventory,
Longhorn CRDs, ExternalSecrets, Vault pod readiness, Kyverno
reports/exceptions, and ARC runner-scale-set inventory. If an
adapter is missing, the API returns `adapter_unconfigured` instead of
encouraging direct `kubectl`.

## Alert rule checks

`enclii ops inventory alert-rules --json` asks the configured Prometheus
service for the two alerting rules `LokiUnavailable` and
`PersistentVolumeExpansionStalled`. The command accepts no selector, query
or target. It uses the ordinary read-only platform inventory guard.

The response includes the last evaluation, health, alert state, hold duration
in seconds and pending and firing counts for each rule. A successful read
with `status=observed` can still report a firing alert or a rule evaluation
error. Check both health and state. An inactive alert says nothing about
metric coverage or notification delivery.

Missing, duplicate, stale, incomplete or unexpected results produce
`status=unknown`. Treat this as an evidence gap. No expression, alert
annotation, instance label or upstream error text is returned.

## Worker capacity

`enclii ops capacity` uses the [read-only topology adapter](../../runbooks/DISPATCH_TOPOLOGY.md) with the current platform operator session. One request models one workload. The command never schedules pods or changes reservations.

```bash
enclii ops capacity
enclii ops capacity --cpu-m 100 --memory-mib 256 --reserve-percent 25 --surge 1 --json
```

The second example shows the defaults. Use `--require-effective` in automation to reject legacy servers. The JSON includes the observation time, assumptions, exclusions, byte counts, millicores and cluster-wide pending count. Treat node names and all output as private.

- With current topology fields, count effective requests on every bound nonterminal pod, including assigned pending pods. Switchyard uses the Kubernetes resource helper to account for init stages, restartable sidecars, pod-level requests, resizing and overhead. Cordoned workers are excluded. Unassigned requests across all roles appear separately because their placement is unknown.
- With a legacy response, `effective_requests_available` is false and `unassigned_requests` is null. Only regular-container requests of Running pods are available. Cordon state is unknown. Mixed versions within one response, incomplete required counters and inconsistent running counts fail the read.
- For each eligible worker, apply the reserve to allocatable CPU, memory and slots. Subtract requests and round each resource's fit down. Sum the smallest whole fit per worker and subtract the surge once, with a floor of zero. Negative balances remain visible. Builders, control planes, tainted workers and unhealthy workers contribute no new capacity.

The `worker_loss` array models losing each eligible worker in turn. Retain all existing worker requests, including node-local pods and requests on excluded workers. Compare that demand with the remaining eligible workers, before and after the reserve. A negative value is a shortfall under those assumptions. This stress case ignores proposed new demand, surge and unassigned pods. A nonnegative aggregate can still fail because of placement rules, storage, fragmentation or usage peaks. Never add alternative scenarios together.

Check the observation time and pending demand. Compare [service samples](observe.md#resources), peak history and storage separately before proposing a rollout.

## Offline capacity dashboard

```bash
enclii ops capacity dashboard --output capacity.html
```

Open the new private HTML file locally. Node names and aggregated operational data stay in the file.
Two read-only requests collect topology and volume placement at separately recorded times.
The export requires effective requests. It refuses existing paths and requests owner-only permissions.
Change CPU, memory, surge and reserve offline. Select a host to inspect single-host exposure.
In each bar `#` is requested, `.` is available and `|` marks where the reserve begins.
Unassigned requests are excluded from fit and shown separately. Other workers retain all existing
worker demand, including requests on excluded workers. Raw free bytes cannot establish rebuild capacity.
Re-run to a new filename to refresh the evidence.

For a bounded synthetic file exercise, see the [local recovery drill](../../runbooks/LOCAL_RECOVERY_DRILL.md).
Actual backup integrity and production recovery require separate evidence.

## Replica placement

```bash
enclii ops storage replica-placement --json
```

One platform inventory read groups volumes by state, target replica count and distinct hosts. A target of zero means unknown. Each host-loss case counts attached volumes that would lose their last observed running host and detached volumes that would lose their last recorded assignment. Distinct replicas on one host share a failure domain. Stopped replicas are expected on detached volumes. Review missing placement evidence and other states separately.

Each row in `recovery` counts the logical size of each exposed volume once on that host. Attached and detached totals use the same criteria as the host counts, including isolated volumes. `unknown_sizes` counts missing or zero sizes excluded from the sums. Keep these separate from volumes with unknown placement and other states. These totals describe exposure. They cannot predict how many bytes a rebuild will copy.

With the default storage namespace, the API adds one fixed, bounded Prometheus query to the inventory read. `disk_observation` reports capacity, usage, reservation and raw free bytes per observed disk. The CLI sums free bytes on other known replica hosts and reports the largest such disk by free space. Disks outside the observed replica host set are excluded. `disk_status` is `unknown` and the free-space fields are null on older servers, missing host coverage, failed scrapes, stale samples or inconsistent gauges. The inventory remains usable. Check `oldest_disk_sample_at` before using a saved report.

Raw free space includes reservations. It does not account for placement rules, scheduling limits, competing rebuilds or a missing data source. A complete set of gauges for observed disks cannot prove that all disks are represented. Never subtract logical exposure from free bytes to declare a host safe to remove.

The attachment node is where a workload mounts a volume. Storage hosts can be different, including hosts dedicated to builds. A running replica alone cannot prove readable data, free disk, rebuild placement or recovery time. Check independent backups and tested restores before maintenance. This command has no write mode.

## Commands

| Command | Purpose |
|---------|---------|
| `enclii ops capacity dashboard` | Write a private interactive worker and storage snapshot |
| `enclii ops storage local-drill` | Rehearse a synthetic file restore locally |
| `enclii ops capacity` | Model incremental worker fit using requests and a rollout reserve |
| `enclii ops capabilities` | List server-supported operator capabilities |
| `enclii ops apps status|sync|sync-sweep|diff|retire|rollback` | Argo app inspection and remediation |
| `enclii ops apps tracking` | Declare Argo CD's annotation tracking default once in `argocd-cm` ([below](#argo-tracking-declaration)) |
| `enclii ops apps staging-intent [read OPERATION_UUID]` | Plan, retain or read an inert Janua staging intent; never creates a service or activation authority ([below](#held-janua-staging-intent)) |
| `enclii ops pods diagnose|logs` | Pod diagnosis and logs |
| `enclii ops logging delivery` | Platform operator read of Fluent Bit delivery and buffer telemetry ([below](#ops-logging-delivery)) |
| `enclii ops pods restart` | Audited rollout restart of a Deployment, StatefulSet or DaemonSet, or recreation of one controller-owned pod; in project namespaces, of one CloudNativePG instance pod ([below](#ops-pods-restart)) |
| `enclii ops jobs list|trigger|suspend` | CronJob inspection, audited triggers and durable service-job holds; independent verified-target Jobs use the [closed API request](../../runbooks/ENCLII_VERIFIED_TARGET_JOBS.md) |
| `enclii ops jobs pause-retired-cleanup` | Review a pause of the [retired ReplicaSet cleanup schedule](#retired-replicaset-cleanup) |
| `enclii ops storage volumes|pvc|longhorn|repair-plan|settings-apply|prune-detached|storageclass-apply|r2-audit` | PVC/PV/Longhorn inspection, repair planning, CPU settings (O-5), orphan prune (O-4), StorageClass reconcile, R2 credential audit (incomplete, shared, or mismatched buckets) |
| `enclii ops storage replica-placement` | Count replica hosts and model one host offline |
| `enclii ops storage postgres-backups` | Read one database cluster's reported backup times and continuous archiving condition |
| `enclii ops storage backup-target` | Read-only: Longhorn's backup settings (the poll interval among them), the backup volumes held in the off-site store with their backup counts, and the recurring jobs ([below](#ops-storage-backup-target)) |
| `enclii ops secrets external|vault|refresh|sync|sync-sweep|rotate|vault-backfill` | ExternalSecrets and Vault readiness workflows |
| `enclii ops addons backup-credential` | Server-side provisioning of the addon backup bucket and its bucket-scoped R2 credential into Vault; no human holds it ([below](#ops-addons-backup-credential)) |
| `enclii ops addons cpu-request` | Lower one existing managed-Postgres addon's CPU request to the 100m default, keeping its plan CPU as the limit; CNPG restarts the instance ([below](#ops-addons-cpu-request)) |
| `enclii ops addons memory` | Raise one managed-Postgres addon's memory (request = limit, up to 2Gi) when its in-container base backup is OOMKilled; CNPG restarts the instance ([below](#ops-addons-memory)) |
| `enclii ops secrets provision-kalya-feed` | Server-side kalya standing-feed credential provisioning ([below](#ops-secrets-provision-kalya-feed)) |
| `enclii ops secrets provision-cloudflare-analytics` | Server-side mint of the read-only Cloudflare analytics token that `providers cloudflare r2` reads with; no human holds it ([below](#ops-secrets-provision-cloudflare-analytics)) |
| `enclii ops domains reconcile` | Declared-vs-live hostname reconcile for a service ([below](#ops-domains-reconcile)) |
| `enclii secrets intake` | Chat-safe operator credential handoff into Vault ([secrets.md](./secrets.md#enclii-secrets-intake)) |
| `enclii ops policy violations|exceptions|waiver-plan|cosign-enable` | Kyverno policy visibility, waivers, cosign namespace enforce (O-11) |
| `enclii ops runners arc|drain` | ARC runner-set inspection and drain planning |

## CronJob schedule times

`enclii ops jobs list -n example --json` returns each job's `schedule` and
`timeZone` in `data.cronJobs`. Add a job name after `list` to check one job.

- A named zone such as `Etc/UTC` is the job's explicit `spec.timeZone`.
- A JSON `null` means the controller manager uses its own local time zone.
- An absent field means this server did not report the setting.

Compare `lastScheduleTime` and `lastSuccessfulTime` as timestamps with offsets.
A timestamp ending in `Z` identifies an instant. It does not establish the time
zone of the next scheduled run. See [Kubernetes CronJob time zones](https://kubernetes.io/docs/concepts/workloads/controllers/cron-jobs/#time-zones).

## Examples

```bash
enclii ops capabilities
enclii ops apps status digifab-quoting-services --json
enclii ops apps diff monitoring -n argocd --json
enclii ops secrets external example-externalsecret -n example --json
enclii ops apps retire legacy-app -n argocd --apply --reason "retire reviewed legacy Argo application"
enclii ops jobs list -n forgesight --json
enclii ops jobs trigger forgesight-mexico-wave-seed -n forgesight --apply --reason "populate verified market data"
enclii ops storage backup-target --json
enclii ops storage settings-apply
enclii ops storage settings-apply --apply --reason "GA O-5 Longhorn CPU"
enclii ops storage prune-detached
enclii ops storage prune-detached --expect-plan <plan_hash> --apply --reason "GA O-4 orphan cleanup"
enclii ops storage storageclass-apply
enclii ops storage storageclass-apply --apply --reason "GA Longhorn StorageClass reconcile"
enclii ops policy cosign-enable
enclii ops policy cosign-enable --apply --reason "GA O-11 Cosign enforce"
./scripts/wave0-ga-ops.sh
./scripts/wave0-ga-ops.sh --apply --disk-prune --reason "GA Wave 0"
enclii ops pods diagnose switchyard-api -n enclii --json
enclii ops logging delivery --json
enclii ops pods logs forgesight-pipeline-manual-abc123 -n forgesight --tail 500 --limit-bytes 524288 --json
enclii ops pods restart pod/loki-0 -n logging
enclii ops pods restart pod/loki-0 -n logging --expect-uid <reviewed-uid> --apply --reason "recreate loki-0 on the fixed revision"
enclii ops apps sync monitoring --apply --reason "clear Argo drift after reviewed manifest patch"
enclii ops apps sync-sweep -n argocd
enclii ops apps sync-sweep -n argocd --apply --reason "GA O-8 Argo sweep"
enclii ops secrets sync janua-secrets -n janua
enclii ops secrets sync janua-secrets -n janua --apply --reason "re-read Vault after a live ExternalSecret patch"
enclii ops secrets sync-sweep
enclii ops secrets sync-sweep --apply --reason "GA O-10 ESO reconcile"
enclii secrets vault-backfill enclii-secrets --namespace enclii --vault-path secret/enclii --external-secret enclii-internal-api-key --apply --reason "GA O-10 Vault backfill"
./scripts/post-deploy-ga-adapters.sh
./scripts/wave1-ga-ops.sh --apply --backup-drill --reason "GA Wave 1"
```

## Telesia web Secret ownership

The authenticated Switchyard API read `GET /v1/ops/secrets/telesia-web-custody`
requires platform operator authority and access to the existing Telesia
project. It accepts no query or body and observes the fixed Telesia browser
session Secret through Kubernetes metadata-only requests.

| `ownership` | Meaning |
|---|---|
| `absent` | Kubernetes confirmed the named Secret does not exist. |
| `unowned` | The named Secret exists with no owner references. |
| `external_secret_owned` | Its sole controller reference matches the current ExternalSecret. |
| `other_owner` | Its owner references differ from the expected current controller. |

An unavailable or unverified read returns an error. The response contains
the ownership class alone. Credential custody, ESO readiness and any
ownership transition require their separate operator evidence.

## Ops logging delivery

`enclii ops logging delivery --json` reads a fixed Prometheus query through
Switchyard and returns per-forwarder samples in `data.pods`. This command
requires platform rank and accepts no target or custom query. The output omits
network addresses and raw Prometheus labels.

Compare the returned pods with `enclii ops pods diagnose fluent-bit -n logging
--json`. Require a recent `scrapedAtUnix` value and `scrapeUp: 1` for every
expected forwarder. Take two readings to check that processed records advance
and drops or terminal retry failures stay flat. Verify continuity when a pod
changes or a counter resets.

`filesystemChunks` counts chunks currently on disk, including chunks also
in memory. It comes from the separate, restricted Fluent Bit v2 metrics
scrape. `filesystemScrapedAtUnix` is its own sample timestamp.
Require a recent storage sample for every expected forwarder before using the
counts for a rollout decision. An absent sample does not represent a measured
zero. The pinned image serves this gauge with the existing agent settings.
The v1 delivery scrape continues feeding the delivery counters and alerts.

Run `python3 scripts/prove-fluent-bit-buffer.py` with a local Docker engine
and PyYAML to exercise the exact pinned image with disposable log input. The
fixture verifies an observed filesystem backlog after a synthetic output
failure and recovery when a replacement process receives the original state.
Production uses a pod-local `emptyDir`. Replacing a production pod removes
its buffered chunks and saved offsets, so the fixture is not a production
continuity receipt.

For a named ExternalSecret, `projectionCounts` shows the live counts of
`spec.data` and `spec.dataFrom`. Compare them with the rendered manifest when
Argo reports drift. The counts describe the ExternalSecret spec. The Ready
condition reports controller reconciliation separately. The count readback
excludes provider references and templates. The command never opens the generated Secret.

## Argo tracking declaration

Explicit workload targets (`ops apps bind-target`, and the scale path that
depends on them) refuse ownership with `argo_tracking_unverified` until
`argocd/argocd-cm` declares `application.resourceTrackingMethod`. An absent key
is not evidence of the installation's default, so Enclii does not infer it.
Declared `annotation`, `annotation+label` and `label` tracking are each accepted
by the target verifier ([explicit targets](../../runbooks/ENCLII_EXPLICIT_DEPLOYMENT_TARGETS.md)).

`ops apps tracking` requires the server-resolved platform-admin rank. Its plan
reports the ConfigMap UID/resourceVersion, the current key, whether an
`installationID` is declared and the running application controller release.
It declares only `annotation`, only when the key is absent and only while every
application controller runs the same Argo CD 3.x release, whose documented
default is annotation tracking. The declaration restates current behaviour;
it does not migrate tracking. A present `label`, `annotation+label` or other
value is refused as a migration this command does not perform.

```bash
enclii ops apps tracking --json
enclii ops apps tracking --expect-uid <reviewed-uid> \
  --expect-resource-version <reviewed-version> \
  --apply --reason "declare the reviewed annotation tracking default" --json
```

The apply writes one data key with the reviewed resourceVersion as an
optimistic-concurrency precondition; labels, annotations and other data are
unchanged. A concurrent change returns `refused` with nothing written. Any
other write error returns `unknown`: run the plan again before another attempt.
The platform intentionally grants the apply path no RBAC write on
`argocd-cm`, so it returns `refused` with nothing written: the plan is the
supported read-only check, and any declaration change is a reviewed
platform-bootstrap action.
An exact repeat after success returns `already-declared` without writing.
The `infra/argocd/resource-customizations.yaml` bootstrap patch predates this
command and does not carry the key; do not re-apply it as a substitute.

## Held Janua staging intent

`ops apps staging-intent` requires an existing actual platform-operator login and
the fixed `--project janua`. After the reviewed API/CLI and migration `045` pass
their native qualification, plan with a caller-chosen canonical operation UUID:

```bash
enclii ops apps staging-intent --project janua --operation-id <operation-uuid> --json
```

Review the exact fingerprint and all unresolved gates. To retain only that
immutable metadata intent, use the same UUID and reviewed fingerprint:

```bash
enclii ops apps staging-intent --project janua --operation-id <operation-uuid> \
  --record --expect-plan <reviewed-sha256> --reason "retain reviewed held intent" --json
```

This command uses `--record`, not the generic `--apply` switch. The default plan
and the `read` subcommand never write. After an uncertain POST outcome, inspect
the same UUID instead of automatically repeating the write:

```bash
enclii ops apps staging-intent read <operation-uuid> --project janua --json
```

The receipt always retains `REPOSITORY_OWNERSHIP_ONLY`, activation held and
`SOURCE_STAGE_REGISTRATION_NOT_PROVEN`. It creates no service, build, workload,
source registration, native binding, secret, DNS or authority grant. Private
actor/reason and upstream response bodies are not printed. See the
[held preregistration contract](../../runbooks/JANUA_STAGING_PREREGISTRATION_DESIGN.md)
for immutable replay, custody and remaining dependency gates.

## Held inert Janua staging operation reads

`ops apps staging-inert` reads one inert materialization operation. It requires
an existing platform-operator login, the fixed `--project janua` and one canonical
lowercase operation UUID. The original operator of the operation must run it. All
three verbs send one `GET` with no query and no body, and they never write:

```bash
enclii ops apps staging-inert status <operation-uuid> --project janua --json
enclii ops apps staging-inert diagnostic <operation-uuid> --project janua --json
enclii ops apps staging-inert retirement-preflight <operation-uuid> --project janua --json
```

- `status` re-verifies a confirmed operation's six held objects. It returns the
  retained authority with activation held and `runtime_qualified=false`.
- `diagnostic` shows the journal state (`prepared` or `confirmed`) and one
  closed observation for each of the six objects.
- `retirement-preflight` returns read-only retirement evidence in the fixed
  retirement order, with counts, closed reason codes, `ready` and one
  `fingerprint_sha256`. It always reports `retirement_authorized=false` and
  `delete_capability=false`. It expires ten minutes after `observed_at`.

`--json` prints only the fields of the closed response. A server response
that claims retirement authority or a delete capability, or that breaks the
fixed order, is refused. `404`, `409` and `503` map to short fixed errors.
Server and proxy bodies are not printed. See the
[inert materialization runbook](../../runbooks/JANUA_INERT_MATERIALIZATION.md) and the
[retirement preflight runbook](../../runbooks/JANUA_STAGING_RETIREMENT.md).

## Service-job suspension

`ops jobs suspend` requires the server-resolved platform-admin rank, an exact
namespace, a project slug and a service UUID. It accepts only CronJobs carrying
matching Switchyard ownership labels. It does not suspend Timetable records.

First review a read-only plan:

```bash
enclii ops jobs suspend <cronjob> --namespace <namespace> \
  --project <project-slug> --service <service-uuid> --json
```

After reviewing its binding, active-job count, UID and resourceVersion, apply:

```bash
enclii ops jobs suspend <cronjob> --namespace <namespace> \
  --project <project-slug> --service <service-uuid> \
  --expect-uid <reviewed-uid> --expect-resource-version <reviewed-version> \
  --apply --reason "reviewed operational containment" --json
```

Migration **042_service_job_holds** must be applied before the new API and service
reconcilers start. Missing hold storage fails closed. The hold records its service,
project, environment, actor, reason and reviewed Kubernetes identity in PostgreSQL.
Transaction-scoped locks serialize hold writes, reconciliation and manual triggers;
they also support transaction-pooled database connections. The hold commits before
Kubernetes is updated. A failed Kubernetes step returns `hold_pending`: inspect the
CronJob and obtain a fresh plan before retrying. A confirmed exact retry does not
write another hold.

Reconciliation enforces the hold after workload recreation and never transfers it
to another environment or service. Manual triggers are refused while held. Existing
Jobs continue: suspension prevents future scheduling and is not proof that all
writers have stopped. There is deliberately no resume command or automatic expiry.
Removing a hold requires a separate reviewed implementation; migration rollback
refuses to drop a nonempty hold table.

All Switchyard replicas must run the hold-aware reconciler before an operator
applies the first hold; an old replica does not participate in this protocol.
Do not roll back to an unaware build while holds exist. GitOps-managed workloads
are outside this adapter's scope; change their desired manifests instead.

## Retired ReplicaSet cleanup

[PR 925](https://github.com/madfam-org/enclii/pull/925) removed the original
cleanup manifest to preserve Deployment rollback history. A manually installed
schedule may remain. This action is separate from a Switchyard service hold.

A platform administrator can request a read-only plan with
`enclii ops jobs pause-retired-cleanup --json`. The target is fixed to
`enclii/replicaset-cleanup`. It accepts no namespace, project or service.
Review the UID, resource version, schedule and suspension status. An active
run, a replacement or a mismatch with the retired workload stops the request.

Applying the plan requires separate authorization. Supply the reviewed values
with `--expect-uid` and `--expect-resource-version`, plus `--apply` and an
audit reason via `--reason`. Switchyard records the request before the patch,
tests both values in the same patch, sets only `spec.suspend` to true and
reads the job again. If confirmation fails, inspect a fresh plan before
considering a retry. Keep the request audit ID if the result write fails.

Suspension prevents future scheduled runs. It leaves existing Jobs, rollback
history and permissions untouched. It does not prevent other manual triggers
or persist through recreation. Do not trigger this retired job.

## Pod Log Controls

`enclii ops pods diagnose <pod> -n <namespace> --json` reports the pod
reason when Kubernetes provides one. The optional `data.pods[].initContainers`
field reports each init container's current state, last termination state,
reason, and exit code when available. Use the container-scoped log command
below for init-container output.

`enclii ops pods logs` is the default production log-inspection path. It reads
through Switchyard's audited Kubernetes adapter and supports bounded retrieval
without direct `kubectl` access:

| Flag | Description |
|------|-------------|
| `--tail` | Recent lines to request; default `400`; use `0` for all lines within `--limit-bytes` |
| `--limit-bytes` | Maximum bytes to return; default `262144`; server-capped at 2 MiB |
| `--container` | Optional container name for multi-container pods |

## `ops pods restart`

`enclii ops pods restart <kind>/<name> -n <namespace>` replaces two break-glass
commands:

| Target | Effect | Replaces |
|--------|--------|----------|
| `deployment/<name>`, `statefulset/<name>`, `daemonset/<name>` (or `deploy`, `sts`, `ds`) | Rollout restart: one strategic-merge patch of the pod-template annotation `kubectl.kubernetes.io/restartedAt`, the same body `kubectl rollout restart` sends. Nothing else in the object changes. | `kubectl rollout restart` |
| `pod/<name>` | Deletes that one pod so its ReplicaSet, StatefulSet or DaemonSet recreates it. The delete carries a UID precondition and uses the pod's own grace period. It is a delete, not an eviction, so PodDisruptionBudgets are not consulted. | `kubectl delete pod` |

Use `pod/<name>` for a StatefulSet pod that crash-loops on an old revision.
Under the default `OrderedReady` policy the controller never replaces it, so a
merged manifest fix does not take effect, and a rollout restart stalls behind
it. The StatefulSet dry run lists the pods it selects, marks such a pod
`stuck` (not Ready, revision differs from the update revision) and prints the
`pod/<name>` command for it.

Guards, all enforced by the API:

- **Platform rank.** The route requires the server-resolved `platform_admin`
  rank (ADR-003), for the dry run too. `ENCLII_TENANT_SCOPE_ENFORCE` does not
  relax it, so a tenant administrator cannot restart any tenant's workloads.
- **Namespace allowlist.** The namespace must be listed in the API's
  `ENCLII_OPS_RESTART_NAMESPACES` (comma-separated exact names, set on the
  `switchyard-api` Deployment in `infra/k8s/base/switchyard-api.yaml`). An
  empty list refuses every namespace. `kube-*` namespaces are refused even
  when listed. A refused namespace is answered with HTTP 409 `refused` before
  anything is read from the cluster. Add a namespace by PR. The one
  exception is a CloudNativePG instance pod in an Enclii project namespace
  ([below](#cnpg-instance-pods-in-project-namespaces)).
- **Controller-owned pods only.** `pod/<name>` refuses a pod without a
  ReplicaSet, StatefulSet or DaemonSet controller (bare pods, Job pods,
  operator-managed pods), a pod already terminating, and a paused Deployment.
- **Reviewed object.** The dry run prints the object's UID. Pass it back with
  `--expect-uid`; the apply is refused (HTTP 409) when the object was replaced
  since. Without `--expect-uid` a pod delete still binds to the UID it reads
  just before deleting. **CLI version:** the flag arrived with #754
  (2026-10-14), after the last tagged release `v1.0.0-alpha.14` (2026-10-01);
  a CLI built before #754 rejects it as an unknown flag. Check with
  `enclii ops pods restart --help`; with an older CLI, build from `main` or run
  the apply without the flag.
- **Audit.** `--apply` requires `--reason`. Before the mutation the API writes
  an `ops.pods.restart` audit row with outcome `requested`: actor, time,
  namespace, kind, name, UID, reason and the patch. If that row cannot be
  written nothing is changed (HTTP 503). A second row records `success` or
  `failure` and points at the first; the response's `audit_id` is the first.

```bash
# Rollout restart, e.g. so a Deployment reads a changed Secret
enclii ops pods restart deployment/<name> -n <namespace>
enclii ops pods restart deployment/<name> -n <namespace> --expect-uid <reviewed-uid> \
  --apply --reason "load the rotated environment Secret"

# Recreate a crash-looping StatefulSet pod that OrderedReady will not replace
enclii ops pods restart statefulset/loki -n logging   # lists pods; loki-0 shows stuck
enclii ops pods restart pod/loki-0 -n logging --expect-uid <reviewed-uid> \
  --apply --reason "recreate loki-0 on the fixed revision"
```

A successful apply returns HTTP 202 `submitted`: the patch or delete was
accepted, not that the new pods are Ready. Follow it with
`enclii ops pods diagnose`. An HTTP 502 naming RBAC means the
`switchyard-api` ClusterRole rules for this command (`infra/k8s/base/rbac.yaml`)
are not live yet. For a registered Enclii service the service restart API
(`POST /v1/services/{id}/restart`) remains available and is target-bound to
the service's verified Deployment.

### CNPG instance pods in project namespaces

Project namespaces (`project-<first 8 of the project id>`) are created per
project and are never in `ENCLII_OPS_RESTART_NAMESPACES`. In them,
`pod/<name>` may still recreate **one CloudNativePG instance pod** of an
Enclii managed-Postgres addon. It replaces the break-glass `kubectl delete pod`
used on 2026-10-24, when an instance kept a broken volume mount after a node
fault (`global/pg_filenode.map: Input/output error`) and only a new pod
mounted the volume again. Everything else in a project namespace stays
refused: workload rollouts (refused before anything is read), application
pods, poolers and Job pods.

The API checks, in order, and refuses (HTTP 409, nothing changed) unless:

- the namespace is named `project-<8>`, carries `managed-by=enclii` and an
  `enclii.dev/project` UUID whose first 8 characters are that suffix;
- the pod's controller is a `postgresql.cnpg.io` `Cluster`, and its labels say
  the same thing: `cnpg.io/cluster` = that Cluster, `cnpg.io/podRole=instance`
  and `cnpg.io/instanceName` = the pod;
- that Cluster is the pod's live owner (same UID), is not being deleted, is an
  Enclii addon of the same project (`managed-by=enclii`,
  `enclii.dev/project-id`), and is not hibernating (`cnpg.io/hibernation=on`;
  use [`ops.addons.hibernate`](#opsaddonshibernate-api-only) for those);
- the pod is not already terminating.

The dry run reports mode `cnpg-instance-recreate`, the Cluster's phase,
`instances`, `readyInstances`, the pod's `instanceRole` and `pvcsKept` (the
PVCs CNPG mounts in the replacement; the delete never touches them). It warns
when the pod is still Ready (a database that answers would be interrupted),
when the Cluster runs one instance (the database is down until the new pod is
Ready) and when the pod is the primary of a multi-instance cluster (CNPG fails
over). **The apply requires `--expect-uid`** from the dry run, as well as
`--reason`; the delete carries that UID as a precondition and uses the pod's
own grace period. The audit rows add the Cluster UID, phase, instance role and
project.

```bash
enclii ops pods restart pod/<cluster>-1 -n project-<id>
enclii ops pods restart pod/<cluster>-1 -n project-<id> --expect-uid <reviewed-uid> \
  --apply --reason "remount the data volume after the node fault"
```

Do not use it for «Instance Status Extraction Error»: there the operator cannot
reach the instance's status port, and CNPG recreates the pod into the same
state. That case is the `<cluster>-operator-ingress` NetworkPolicy (see
`ops.addons.hibernate` below). The alerts that point here are in
[`ADDON_CNPG_HEALTH.md`](../../runbooks/ADDON_CNPG_HEALTH.md).

## `ops.addons.hibernate` (API only)

Stops a retired managed-Postgres addon's compute and keeps its data. It replaces
the break-glass `kubectl annotate clusters.postgresql.cnpg.io … cnpg.io/hibernation=on`.
There is no CLI verb yet; call the API.

```
POST /v1/ops/addons/hibernate
{"dry_run":true,"scope":{"project":"<slug>"},"args":{"target":"<addon uuid>"}}
→ status ready_to_apply, data.plan_hash
  (or succeeded: CNPG already confirms it; or 409 blocked: see data.blocked)

{"dry_run":false,"reason":"…","idempotency_key":"…","scope":{"project":"<slug>"},
 "args":{"target":"<addon uuid>","expected_plan":"<plan_hash>"}}
```

- **Who:** platform rank only.
- **Refused** unless the addon is managed Postgres, `ready`, belongs to the
  project, and every binding is `deleted`. An addon a service still reads is
  never stopped.
- **Blocked** (HTTP 409, `status: blocked`, nothing changed) while the Cluster's
  phase is not `Cluster in healthy state` and CNPG has not hibernated it. The
  common cause is «Instance Status Extraction Error»: the operator cannot reach
  the instance's status port 8000, so it would never act on the annotation
  (deleting the pod does not help; CNPG recreates it). The
  `<cluster>-operator-ingress` NetworkPolicy fixes that; the addon reconciler
  converges it for every live cluster on start and every 10 minutes.
- **Apply:** annotates the Cluster (an Update guarded by the reviewed
  resourceVersion), then waits up to 75 s for CNPG's `cnpg.io/hibernation`
  condition to be True with no instance pod left, and only then scales
  `<cluster>-exporter` to 0. `succeeded` means CNPG confirmed. If it has not
  confirmed in time the answer is HTTP 202 `submitted` with the annotation on
  and the exporter still running; take a new dry-run and apply again to finish.
  A live state that no longer hashes to `expected_plan` is a 409.
- **Plan fields:** `phase`, `blocked`, `already_hibernated` (annotation on) and
  `hibernated` (CNPG's condition True); the result adds
  `hibernation_confirmed`.
- **Audit:** a row before any mutation (no row, no mutation) and a result row.
- **Never deletes** a Cluster, PVC, Secret or pod, and never changes the
  addon's status.
- **Reverse:** remove the annotation; CNPG recreates the instance from its PVC.

## `ops.addons.delete-retired` (API only)

Offers a **retired** (hibernated, unbound) managed-Postgres addon to the
existing retention-hold delete. It is the closed form of `DELETE /v1/addons/:id`
for automated callers: that endpoint takes no reason, no reviewed plan and no
idempotency key, does not refuse an addon a service still reads, and its
records are best-effort or written after the change. First caller: crea-sim's
fleet reconciler, which deletes a retired kernel database 14 days after it
hibernated it (owner ruling, 2026-11-21). There is no CLI verb yet; call the API.

```
POST /v1/ops/addons/delete-retired
{"dry_run":true,"scope":{"project":"<slug>"},"args":{"target":"<addon uuid>"}}
→ status ready_to_apply, data.plan_hash
  (or succeeded: already pending_deletion; or 409 blocked: the Cluster is not hibernated)

{"dry_run":false,"reason":"…","idempotency_key":"…","scope":{"project":"<slug>"},
 "args":{"target":"<addon uuid>","expected_plan":"<plan_hash>"}}
→ status succeeded, audit_id, data.deletion_scheduled_at
```

- **Who:** platform rank only.
- **Refused** (both dry run and apply): another project (404); not managed
  Postgres, or no provisioned cluster the hold can keep, e.g.
  `shared-discovered` (422: a plain delete would remove it at once); any
  binding that is not `deleted` (409); a status other than `ready` (409).
- **Blocked** (HTTP 409, `status: blocked`, nothing changed) when the Cluster
  does not carry `cnpg.io/hibernation=on`: "retired" means hibernated, so a
  running database is never offered. Hibernate it first with
  [`ops.addons.hibernate`](#opsaddonshibernate-api-only).
- **Already scheduled:** an addon in `pending_deletion` answers `succeeded`
  with its `deletion_scheduled_at` and writes nothing, so a retry is safe.
- **Plan fields:** `addon_id`, `name`, `project`, `namespace`, `cluster`,
  `cluster_uid`, `status`, `hibernated` (annotation on),
  `hibernation_confirmed` (CNPG's condition; informational, not hashed),
  `bindings` (all `deleted`) and `retention_hours`. A live state that no
  longer hashes to `expected_plan` is a 409 and nothing is written.
- **Apply:** an audit row (with reason, idempotency key and plan hash) before
  the delete (no row, no delete), then the non-forced
  `DeleteAddonWithOptions`: the addon becomes `pending_deletion`; its Cluster,
  PVCs and backups stay for the retention hold (7 days); then the addon
  reconciler tears the Cluster down (`FinalizeExpiredDeletion`). A result row
  records success or failure. **Never forces.**
- **After the hold:** CNPG deletes the PVCs with the Cluster; managed-DB PVCs
  use the `Retain` class, so the volume becomes Released and only
  `enclii ops storage prune-detached` reclaims it.
- **Reverse:** there is no API that cancels a retention hold today; during
  the 7 days the Cluster and PVCs still exist, so recovery is a platform
  break-glass step (record the gap). After the hold the Released volume
  remains until pruned.

## `ops addons cpu-request`

Since 2026-11-04 a new managed-Postgres addon's CloudNativePG Cluster requests
`100m` CPU and keeps its plan CPU as the **limit**, so it still bursts to
what its plan sells; memory keeps request = limit. Before that the plan CPU
was both, so a `standard-1` addon reserved 500m on its node while idle. This
moves one addon created earlier to the new shape (owner decision,
2026-11-04).

```bash
enclii ops addons cpu-request <addon-uuid> --project <slug>
enclii ops addons cpu-request <addon-uuid> --project <slug> --apply \
  --expect-plan <plan_hash> --idempotency-key <key> \
  --reason "addon CPU request default (2026-11-04)"
```

- **Restart:** CNPG restarts the instance when its resources change. A
  single-instance addon is **unavailable until the new pod is Ready**; with
  replicas CNPG rolls them and switches over; with
  `primaryUpdateStrategy: supervised` it waits for an operator; a hibernated
  cluster changes nothing until it is woken. The dry run's `restart` field
  says which. Run it per addon, at a quiet time for that project.
- **Who:** platform rank only.
- **Refused** unless the addon is managed Postgres, `ready` and in the project.
  Bound addons are allowed; a live database is the point.
- **Blocked** (HTTP 409, nothing changed) when the Cluster lacks Enclii's labels
  for this addon, sets no CPU request, or is not in `Cluster in healthy state`
  while it still needs a change.
- **Apply:** sets `spec.resources.requests.cpu` to the default (or keeps a
  smaller one) and `spec.resources.limits.cpu` to the current limit, or to
  the old request when there was no limit. It is an Update carrying the
  reviewed resourceVersion, so a Cluster changed since the plan is a 409.
  Nothing else changes: not memory, not the addon row (its `config.cpu` is the
  plan CPU, now the limit, so usage metering is unchanged).
- **Done:** a Cluster already at the default reports `succeeded` and an apply
  writes nothing. Take the dry run again to follow CNPG's `phase` back to
  healthy.
- **Audit:** a row before the mutation (no row, no mutation) and a result row
  with the CPU before and after.
- **Reverse:** set the request back on the Cluster (break-glass); new addons
  keep the default.

## `ops addons memory`

Raises one existing managed-Postgres addon's memory on its CloudNativePG
Cluster: `spec.resources.requests.memory` and `limits.memory` are both set to
`--memory`, as at provisioning (`POST /v1/ops/addons/memory`, platform rank).

The base backup (`barman-cloud-backup`) runs inside the postgres container
and shares the database's memory limit. An addon sized too close to its
database is OOMKilled at every scheduled backup: each Backup fails with
«instance manager was restarted during backup», no base backup ever reaches
the object store, and WAL archiving keeps working, so `ContinuousArchiving`
stays `True` (one production `standard-0` addon, 256Mi: 41 failed Backups in a row,
2026-11-12 to 2026-12-17). Enclii has no plan change yet; this is the fix.

```bash
enclii ops addons memory <addon-uuid> --project <slug> --memory 512Mi
enclii ops addons memory <addon-uuid> --project <slug> --memory 512Mi --apply \
  --expect-plan <plan_hash> --idempotency-key <key> \
  --reason "base backup OOMKilled at 256Mi"
```

- **Restart:** as for `cpu-request`: a single-instance addon is
  **unavailable until the new pod is Ready**. The dry run's `restart` field
  says which restart applies. Run it per addon, at a quiet time for that
  project.
- **Who:** platform rank only.
- **Refused** unless the addon is managed Postgres, `ready` and in the project.
- **Blocked** (HTTP 409, nothing changed) when the Cluster lacks Enclii's labels
  for this addon, the value is not a positive quantity, it is above `2Gi`
  (the largest plan's memory: more is a plan change), it is **below** the
  Cluster's current request or limit (this only raises: lowering a live
  database's memory is how it gets OOMKilled), or the Cluster is not in
  `Cluster in healthy state` while it still needs a change.
- **Apply:** the plan hash covers the requested value, so the apply must pass
  the same `--memory`. It is an Update carrying the reviewed
  resourceVersion, so a Cluster changed since the plan is a 409. Nothing else
  changes: not CPU, not the addon row. The row keeps its plan and its
  `config.memory`, reported as `declared_memory`, so usage metering is
  unchanged until a plan change moves both.
- **Done:** a Cluster already at that memory reports `succeeded` and an apply
  writes nothing. Take the dry run again to follow CNPG's `phase` back to
  healthy, then check the next Backup
  ([ADDON_BACKUPS.md](../../runbooks/ADDON_BACKUPS.md#a-base-backup-oomkilled-in-the-instance)).
- **Audit:** a row before the mutation (no row, no mutation) and a result row
  with the memory before and after.

## `ops addons backup-credential`

Provisions the object-store credential every managed-Postgres addon backs up
with, so no human ever holds it (`POST /v1/ops/addons/backup-credential`,
platform rank). Switchyard ensures the bucket named by
`ENCLII_ADDON_BACKUP_DESTINATION_BASE`, mints a Cloudflare token scoped to that
bucket only ("Workers R2 Storage Bucket Item Write"), merges the S3 pair into
the Vault path and keys of the intake target `enclii/addon-db-backups`, and
force-syncs the `enclii-db-backup-credentials` ExternalSecret. The value is
never returned or logged.

```bash
enclii ops addons backup-credential                       # dry run: plan + plan_hash
enclii ops addons backup-credential --apply --expect-plan <plan_hash> \
  --idempotency-key <key> --reason "..."
enclii ops addons backup-credential --rotate              # plan a rotation
```

- A plan of `keep` (Vault already holds both keys) writes nothing on apply; a
  new token is minted only with `--rotate` on both the dry run and the apply.
- Apply requires `--expect-plan`, `--idempotency-key` and `--reason`; it writes
  an audit row before any mutation and a result row after.
- A Cloudflare refusal is `blocked` (HTTP 424) and names the permission the
  switchyard-api token lacks; nothing is written to Vault.
- A failed Vault write revokes the newly minted token, unless Vault turns out
  to hold it (a write can commit and still report an error): then it is kept
  and the answer carries a warning.
- Once it has started, the apply no longer follows the request. A caller that
  times out or disconnects after the mint does not leave a token that is
  neither stored nor revoked.
- Just before the Vault write the apply reads the stored credential again. If
  another apply of the same plan got there first (switchyard-api runs more
  than one replica), this one revokes its own token and answers `409`; run the
  dry run again.
- Running instances pick up the new credential within one backup sweep
  (about 10 minutes): the sweep replaces each addon namespace's copy and
  annotates the Cluster `enclii.dev/backup-credential-version`, because CNPG
  reloads the credential only when its Cluster changes.
- A Backup the old credential left in `walArchivingFailing` blocks its
  schedule. The sweep deletes it, with an audit row, once the Cluster
  reports `ContinuousArchiving=True`, and the schedule catches up.

Runbook: [ADDON_BACKUPS.md](../../runbooks/ADDON_BACKUPS.md#provisioning-the-credential-one-time-no-human-holds-it).

## Required Mutation Flags

| Flag | Description |
|------|-------------|
| `--apply` | Execute instead of returning a dry-run plan |
| `--reason` | Audit reason; required with `--apply` |
| `--idempotency-key` | Optional retry key for safely repeating an operation |
| `--namespace`, `--project`, `--service` | Scope selectors passed to the operation contract |

## `ops domains reconcile`

Provisions every hostname a service declares in its `enclii.yaml`: the proxied
DNS record, the junction, the tunnel ingress rule, and TLS. Idempotent — an
already-provisioned hostname is re-asserted, never duplicated.

Every credential is held server-side. You supply a service name and a reason;
you never supply a Cloudflare token, a zone id, or a tunnel id, and none is
returned.

```bash
# Plan: what is declared but not provisioned
enclii ops domains reconcile nauta-web

# Provision everything the manifest declares
enclii ops domains reconcile nauta-web \
  --apply --reason "<client>-erp.madfam.io declared but never provisioned"

# Provision ONE hostname, leaving every other declared hostname untouched
enclii ops domains reconcile nauta-web --domain <client>-erp.madfam.io \
  --apply --reason "route the declared ERP host"

# Read enclii.yaml at a specific commit instead of the default branch head
enclii ops domains reconcile nauta-web --ref 1a2b3c4 --apply --reason "..."
```

Besides the shared contract flags (`--apply`, `--reason`, `--idempotency-key`, `--json`, `--namespace`, `--project`, `--service`), it accepts `--domain` (reconcile only this hostname) and `--ref` (git ref to read `enclii.yaml` from; default: the repository's default branch head).

**Service names are unique per project, not platform-wide** (#793,
2026-10-18). A bare service name registered in more than one project is
refused as ambiguous; pass `--project <slug>` (or `scope.project`) to choose.

`--domain` is the safe form when only one hostname needs attention. Unlike
`providers cloudflare tunnels-apply --project X`, which reconciles every
junction in the project and can rewrite unrelated backends, a scoped reconcile
touches exactly the hostname named. A hostname the manifest does not declare
plans nothing rather than falling back to all of them.

**Which port the tunnel rule targets.** A domain's `port:` wins, then
`runtime.port`, then the port the live Service publishes. `runtime.port` is the
container port: when the Service publishes a different port in front of it (a
repository that ships its own Service, `80 → 5800`), the rule targets the
Service port that forwards to it. A named `targetPort` (`http`) is resolved
through the Service's EndpointSlices. A port nothing maps onto is refused with
the ports the Service does publish.

**After a rule is written, the canary checks it from cloudflared's side.** In
production switchyard asks cloudflared-probe, which runs in `cloudflare-tunnel`
under cloudflared's NetworkPolicy identity, whether the backend answers
(`ENCLII_TUNNEL_CANARY_PROBE_URL`). A tenant that admits only
`cloudflare-tunnel` therefore keeps its rule. A rule nothing answers is withdrawn
(or reverted to the previous one), and so is a rule the probe could not check:
"could not check" is never "fine". Read why on `enclii domains status`:
`nothing answered at … from cloudflare-tunnel (cloudflared's side)` is the
backend; `the canary could not check this route from cloudflared's side` is the
probe ([its README](../../../infra/cloudflared-probe/README.md#on-demand-checks)).

**When a hostname is left without a record.** An apply reads the registry
back after it runs. A hostname the plan set out to create that still has no
domain record is listed in `stillMissing`, the status is `partial`, and
`stillMissingReasons` gives the reason per hostname (for example an environment
the project does not have, or a registry read that failed), repeated as a
warning. Such a hostname has no record for `enclii domains status` to show, so
the response is where its reason is. A declaration the plan skips (an
unreadable hostname or `external:` value) is not in `stillMissing`; its reason
is on its `planned` and `observed` entries, as before. A project with no
`production` environment yet gets one during the apply; any other environment
a manifest names has to exist first. A dry run says so ahead of the apply: a
hostname it plans to create under an environment the project does not have
gets a warning naming the hostname and the environment.

A hostname that has a record but was refused or failed at the edge (the DNS
record, the custom hostname, or a hostname another project holds) gets a
warning with the edge step's own message. When the record is this service's,
`enclii domains status` shows the same message.

`enclii domains reconcile` is an alias for the same operation.

## `ops junctions rebind`

Binds a hostname's junction to the service **and environment** that serve it.
The junction is what `providers cloudflare tunnels-apply` plans from, so a
junction bound to the wrong service or environment makes every later
`tunnels-apply` propose a repoint (which its guard refuses).

Data only: the binding is rewritten and the tunnel route is not touched. Dry
run by default, idempotent (a junction already bound as asked is reported and
left alone), and it refuses unknown hostnames, services and environments,
listing the ones that exist.

```bash
# Preview (dry run): the row shows the backend tunnels-apply will want after
# the rebind, and whether the live route already serves it (live_matches)
enclii ops junctions rebind api.example.com --project example \
  --to-service example-api --environment production

# Afterwards, the route plan for that hostname (dry run) should be SKIP
enclii providers cloudflare tunnels-apply api.example.com --project example
```

Flags: `--to-service` and `--environment` (required), `--path` (only the
junction on that path; default every junction for the hostname), plus the
shared contract flags. API: `POST /v1/ops/junctions/rebind` with
`scope.project`, `args.target`, `args.to_service`, `args.environment`.
Available in CLI `v1.0.0-alpha.14` and later. Where a rebind fits in a route
change (dry run, review, rebind, then a reviewed `tunnels-apply` bound with
`--expect-plan`) is the
[tunnels-apply operator procedure](providers.md#cloudflare-tunnels-apply-operator-procedure).

## `ops secrets provision-kalya-feed`

Mints a kalya standing-feed token and files it into its consumers' Vault paths,
entirely server-side.

```bash
enclii ops secrets provision-kalya-feed --tenant <slug> --consumers <client-portal>,nauta
enclii ops secrets provision-kalya-feed --tenant <slug> --consumers <client-portal>,nauta \
  --apply --reason "wire the tenant's standing feed"
```

Switchyard reads kalya's internal API key from `secret/kalya`, asks kalya to
mint the token, and writes (consumer ids and Vault paths are registered in
`kalyaFeedConsumers`, `apps/switchyard-api/internal/api/kalya_feed_provisioner.go`):

| Consumer | Vault path | Properties |
|----------|-----------|------------|
| `<client-portal>` | `secret/<client-portal>` | `kalya_occupancy_feed_url`, `kalya_capacity_feed_url` |
| `nauta` | `secret/nauta` | `kalya_feed_tokens` (merged, so other tenants survive) |

The token is never returned by the API, never logged, and never reaches the
machine running the CLI. Idempotent: consumers already carrying this tenant's
properties are skipped and nothing is minted. `--rotate` is the explicit opt-in
to replace a live token.

| Flag | Description |
|------|-------------|
| `--tenant` | kalya tenant slug; required |
| `--consumers` | Consumers to provision: a registered client portal, `nauta` (comma-separated) |
| `--rotate` | Mint a replacement token even when the consumers are already provisioned |
| `--kalya-origin` | kalya origin (default: kalya's verified service domain, else `https://kalya.app`) |

It also takes the shared contract flags listed under [Required Mutation Flags](#required-mutation-flags).

`enclii secrets provision kalya-feed` is an alias for the same operation.

## `ops secrets provision-cloudflare-analytics`

Mints the read-only Cloudflare analytics token that
[`enclii providers cloudflare r2`](providers.md#cloudflare-r2-usage) reads R2
usage with, entirely server-side. Platform rank.

```bash
enclii ops secrets provision-cloudflare-analytics
enclii ops secrets provision-cloudflare-analytics --apply --expect-plan <plan_hash> \
  --idempotency-key <key> --reason "read R2 operations by call type"
```

The dry run prints the plan (mint, rotate or keep; the Vault path and keys) and
a `plan_hash`, and writes nothing. The apply, bound to that hash:

1. writes an audit row (it refuses to continue without one);
2. mints an account-owned Cloudflare token that holds only `Account Analytics
   Read` on the platform account. It can change nothing at Cloudflare;
3. proves the new token can read the R2 analytics dataset. A token that cannot
   is revoked and nothing is stored;
4. merges the token id and value into the Vault path of the intake target
   `enclii/cloudflare-analytics-read`. If the write fails the token is revoked;
5. on `--rotate`, revokes the previous token once the new one is stored.

Once it has started, the apply no longer follows the request: a caller that
times out or disconnects after the mint does not leave a token that is neither
stored nor revoked. Just before the Vault write it looks at the stored
credential again, so when two applies of the same plan run on different
replicas, the second revokes its own token and answers `409`.

The token is never returned, logged or printed; the token id (its revocation
handle) is. When Vault already holds the credential the plan is `keep` and an
apply writes nothing. No ExternalSecret is involved: Switchyard reads the token
from Vault on each read, so nothing is projected into a namespace and nothing
restarts.

If Cloudflare refuses the mint, the answer is `blocked` and names what the
switchyard-api token lacks: `API Tokens Write` and `Account Analytics Read` (a
token cannot grant a permission it does not itself hold).

| Flag | Description |
|------|-------------|
| `--expect-plan` | `plan_hash` of the reviewed dry run; required with `--apply` |
| `--rotate` | Mint a new token even though Vault holds one (pass it to the dry run and the apply) |

## `ops storage postgres-backups`

Read the [CloudNativePG Cluster status](https://cloudnative-pg.io/docs/1.29/cloudnative-pg.v1/#clusterstatus)
for one named cluster in one namespace. Both are required. This platform
operation makes a single Kubernetes GET with the existing Cluster permission.
It does not connect to Postgres, read a storage object or run a backup.

```sh
enclii ops storage postgres-backups example-db -n example --json
```

Check `data.status` first. An unreadable or deleting Cluster, invalid timestamps,
a malformed answer or no recorded backup time returns `unknown` without
partial results. An `observed` result means the controller reported at least
one backup timestamp. The timestamp can describe a failure alone.

Compare `last_successful_backup` with `last_failed_backup` and `observed_at`.
Check the age against the expected schedule. Fields the controller has not
reported are omitted. Where available, `last_successful_backup_by_method`
separates object store, plugin and volume snapshot observations.
`first_recoverability_point` is the controller's earliest reported recovery
point. `continuous_archiving` is True, False or Unknown.

A scheduled resource can be synced without a successful backup. A volume
snapshot cannot establish that an off-site database backup succeeded. A
recent backup still requires an independent restore test to verify recovery.
The report omits storage locations, condition messages, object contents and
provider error text.

## `ops storage backup-target`

Read-only. Returns what Longhorn does against its off-site backup store:

```bash
enclii ops storage backup-target --json
```

| Field | What it holds |
|-------|---------------|
| `settings`, `poll_interval` | The backup settings as they are live, `backupstore-poll-interval` among them (seconds; Longhorn's default is 300; 0 disables polling). `backup-target-credential-secret` is the name of a Secret, never its content |
| `backup_targets` | The `BackupTarget` resource: URL, poll interval, whether it is available, when it last synced |
| `backup_volumes` | Every backup volume in the store: its number of backups, the data it stores (and the same in 2 MiB blocks), its last backup, and whether its volume is `attached`, `detached` or `absent` from the cluster |
| `recurring_jobs` | Each job's task, cron, retention and groups, and how many attached volumes it selects today |
| `estimate` | Listings per poll and per day computed from the above, and, per backup job, the listings one run's retention deletes make. Estimates from Longhorn v1.7.2's source, not readings: compare them with `providers cloudflare r2` |

For each row in `backup_volumes.rows`, `completed_backups` counts non-deleting
Longhorn Backup records with `status.state` equal to `Completed`. Zero means
the list showed no completions. A failed list returns `null` for both completion
fields. Conflicting volume identities make both fields unknown for the affected
volumes. An unbound completion makes them unknown for every row.

`last_completed_at` reports the latest `status.backupCreatedAt` in UTC. It is
`null` when there are no completions or any completion lacks a valid, nonzero
timestamp at or before the read. The volume's `last_backup_at` stays separate.
These fields describe records in Longhorn. Verify restore readiness separately
before changing retention, replica counts or capacity.

Why the estimate exists: an object store bills listings, and Longhorn lists in
two places. Every poll it makes about `6 + L1 + L2 + 3N` listings for `N`
backup volumes (attached or not) spread over `L1` and `L2` hashed directories.
And every time `retain` deletes a backup, it lists the volume's whole block
tree, one listing per directory, so a volume with tens of gigabytes stored
costs tens of thousands of listings per deletion.

The read lists custom resources in `longhorn-system` and changes nothing, in
the cluster or in the store. If a resource cannot be read the status is
`partial` and `data.unreadable` names it. Changing the poll interval is a
GitOps change to the Longhorn Helm values, not an operation of this command.

## `ops secrets sync` and `refresh`

`enclii ops secrets sync <externalsecret> -n <namespace>` (also `enclii secrets
sync`) and `enclii ops secrets refresh` run the same Switchyard adapter. With
`--apply --reason "..."` it merge-patches the ExternalSecret's annotations —
`force-sync=<unix time>` plus the `enclii.dev/last-ops-*` and
`enclii.dev/refresh-requested-at` audit keys — so External Secrets re-reads
Vault on its next reconcile.

It never reads, prints or writes a secret value, and it does not change the
ExternalSecret `spec`. In particular it does **not** apply a merged change to a
manifest under `infra/k8s/base/external-secrets/vault-secrets/`: those files
are not synced by ArgoCD, so a new key needs a live patch first. See
[Procedure: changing a git-only ExternalSecret](../../infrastructure/EXTERNAL_SECRETS.md#procedure-changing-a-git-only-externalsecret-until-539).
Pods that read the Secret through env vars keep their old values until they
restart.

## Remaining Adapter Work

- `apps rollback`, `storage repair-plan`, `policy waiver-plan`, and
  `runners drain` are contract-only until guarded apply adapters are wired.
  (`secrets refresh` and its alias `secrets sync` are wired — see
  [below](#ops-secrets-sync-and-refresh); `pods restart` is wired — see
  [above](#ops-pods-restart).)
- An API build older than the `pods restart` adapter answers the dry run with
  a generic `planned` response (`adapter execution is not wired in this build`)
  and `--apply` with HTTP 501 `adapter_required`. A wired build answers with
  the live object, its UID and the patch.
- `apps retire` deletes only the Argo Application by default; the resources it
  deployed keep running, unmanaged. Argo CD decides cascade from the
  Application's own finalizers, not from the Kubernetes propagation policy:
  while `metadata.finalizers` holds `resources-finalizer.argocd.argoproj.io`
  (or its `/foreground` or `/background` variant), deleting the Application
  deletes every resource it manages, and orphan propagation protects none of
  them because they carry no ownerReference to it. So the default first
  removes those finalizers with a JSON patch that tests the resourceVersion
  and finalizers it read, keeps every other finalizer (such as
  `post-delete-finalizer.argocd.argoproj.io`), and then deletes the
  Application with orphan propagation and a UID and resourceVersion
  precondition. This is what `argocd app delete --cascade=false` does. If the
  Application changed in between, nothing is deleted (`conflict`, HTTP 409);
  rerun. The response lists `finalizersRemoved`.
- Destructive cascade retirement keeps those finalizers, so Argo CD deletes
  every managed resource. API callers must request it explicitly with
  `args.cascade=true`; the CLI does not send it.
- `apps retire` refuses (`refused`, HTTP 409), in either mode, an Application
  generated by an ApplicationSet: the ApplicationSet recreates it within
  minutes with its template's finalizer. Retire a project from
  `infra/argocd/projects/<name>/config.json` with
  `"lifecycle": "retired"` in that file instead ([`infra/argocd/README.md`,
  "Retiring a project"](../../../infra/argocd/README.md#retiring-a-project)).
  It also refuses an Application that is already being deleted
  (`already_deleting`), and warns when another Argo Application tracks the
  target (app-of-apps): while that parent still renders it and auto-syncs, it
  recreates it with the finalizers its manifest declares.
- `jobs trigger` creates a Kubernetes Job from the existing CronJob
  `jobTemplate`; it does not edit the CronJob schedule, image, command, env, or
  secret references.
- `apps diff` now reads Argo Application sync/resource/condition drift; full
  desired-vs-live patch hunks remain a follow-up.
- Pod logs currently require a pod target; workload/deployment selector
  resolution is a follow-up, but tail depth and bounded byte retrieval are
  wired.
- Missing CRDs currently return failed read responses rather than soft-empty
  inventories.
