# ARC (Actions Runner Controller) manifests

What the cluster actually reads for the self-hosted GitHub Actions fleet.
The Helm values under [`../../../helm/arc/`](../../../helm/arc/) are the
inputs; the `rendered.yaml` files here are what ArgoCD syncs. **Keep both in
agreement** — the one time they drifted, a `maxRunners` raise lived only in
the rendered manifest and the next Helm-path deploy would have silently
halved capacity. Since 2026-12 the values write the whole runner pod template
and differ from the rendered runner manifests only in the image digest pins
(and the comments); `tests/scripts/test_arc_runner_requests.py` checks it.

## What is here

| Path | What it is | Synced by |
| --- | --- | --- |
| `controller/rendered.yaml` | the ARC controller (chart 0.14.0) | `arc-runners` |
| `runner-blue/rendered.yaml` | `madfam-runners-blue` — the whole org's CI pool, `maxRunners: 30` | `arc-runners-blue` |
| `runner-deploy/rendered.yaml` | `madfam-runners-deploy` — the ADR-010a deploy pool, `maxRunners: 2` | `arc-runners-deploy` |
| `pool-health-alert.yaml` | the detector that pages when the pool stops serving jobs | `arc-watchdog` |
| `stuck-runner-watchdog.yaml` | purges EphemeralRunners stuck against completed runs | `arc-watchdog` |
| `priority-classes.yaml` | non-preempting deploy priority; other classes declared | `arc-watchdog` |
| `monitoring.yaml` | ServiceMonitor + PrometheusRule. **Not deployed and not coverage** — see its own header | nothing |

`madfam-runners-green` exists only as Helm values: a dormant standby for
blue/green switches, with no rendered manifest and no digest pin.

The `arc-watchdog` Application uses an explicit `directory.include`
allowlist. **A new file in this directory is not deployed until it is named
there.** That is why `monitoring.yaml` sat looking healthy for 82 days
without ever being applied.

## Runner requests are the per-node cap

The scheduler packs builder nodes by **request**, so the runner and dind
requests are what decide how many runners share a node. Until 2026-10-26 the
runner asked for 400m / 2Gi and dind for nothing; on 2026-10-24 that let 15
runners onto an 8 vCPU / 31Gi builder (the other builder was at its pod cap).
The node ran out of memory without ever crossing a pod limit (node-level OOM
kills, no cgroup OOMs), stopped answering the control plane and went NotReady
twice. The taint-eviction controller then deleted its runners and its Longhorn
instance-manager, and the volume replicas on that node had to be rebuilt.

From 2026-10-26 both pools requested runner `1` CPU / `4Gi`, the p90
per-pod peak of the following week, so a wave queued at GitHub instead of
taking a node down. That reserved a heavy job's peak for every job.

Since 2026-11-04 (owner decision) the runner requests `500m` / `2.5Gi`
(written `2560Mi`) with a `2` CPU / `7Gi` limit; dind still requests `100m` /
`512Mi`. Over 2 days and 3,436 runner pods the median job peaked at 0.23 CPU /
0.3GiB, p95 at 1.37 CPU / 4.75GiB, and the largest at 6GiB. The request now
matches a typical job and the limit covers the measured max. Blue's
`maxRunners` went from 20 to 30 at the same time.

Later on 2026-11-04 (owner decision) the CPU request went to `750m`. At `500m`
a full pool saturated the builders' CPU, a builder went NotReady for a few
seconds, and the slowest jobs ran longer, even though queue times had dropped
sharply. `750m` keeps most of the queue gain and leaves the kubelet room. The
node-side half (kubelet `system-reserved` / `kube-reserved` and a memory
eviction threshold on the builders) is applied on the nodes, outside this
repo; see ROADMAP.md.

How many runners run at once is still set by what the builder nodes hold by
request, not by `maxRunners`; the node layout and its per-node runner counts
are kept in the private ops repo (`internal-devops`). Runners beyond that wait
as Pending pods and their jobs wait queued at GitHub; the pool-health alert
pages only when nothing is running.

The trade-off, stated plainly: the scheduler now places more runners per node
than their combined peaks would fit, betting that heavy jobs rarely coincide
on one node. When they do, memory pressure is the 2026-10-24 failure again.
The guard against that is the builder kubelet's memory eviction threshold
(engineering backlog), which turns pressure into one evicted runner instead
of a NotReady node. Watch for runner pods evicted or OOM-killed on the
builders after this change; if they appear, raise the memory request before
lowering `maxRunners`.

Changing `maxRunners` replaces the listener. Under `updateStrategy: eventual`
the new listener waits until the running runners finish, so no new job is
assigned for up to one job's length; merge such a change in a quiet hour.
On chart 0.14.0 an idle warm runner (`minRunners: 1`) can keep the listener
from coming back at all ([upstream report](https://github.com/actions/actions-runner-controller/issues/4432)).
If `AutoscalingListener` is still absent once no job is running, scale the
blue `EphemeralRunnerSet` to 0 replicas, which is break-glass, and let ARC
recreate both.

`tests/scripts/test_arc_runner_requests.py` keeps the Helm values, both
rendered pools and `infra/scripts/arc/blue-green-switch.sh` in agreement,
refuses requests below the approved floor and limits below the measured
peaks. Moving either is a capacity decision made with new measurements; see
the ARC items in the
[engineering backlog](../../../../ROADMAP.md#engineering-backlog-platform-and-fleet-wide).

## Job container MTU

dockerd gives every bridge an MTU of 1500 unless told otherwise, and the pod
network carries less. On 2026-12-05 the "Network preflight" step of horai's
CI, a `container:` job on the blue pool, printed `eth0_mtu=1500` inside the
job container and `path_mtu=1450` towards github.com; the same day two
checkouts from a job container hung in `git fetch` and ended in a connection
reset while non-container jobs on the pool passed. The mismatch is the likely cause, not a
proven one. Both pools' dind sidecars now start with `--mtu=1400` (the default
bridge: `docker run`, `docker build`) and
`--default-network-opt=bridge=com.docker.network.driver.mtu=1400` (every
network created afterwards, which is what the runner does for `container:` and
`services:` jobs). 1400 is 50 bytes under the one path measured, so a second
path a little narrower still fits; the cost is about 3.5% more packets on bulk
transfers. The pinned `docker:dind` is Engine 29.5.2 and the option exists
since 24.0.0. Chart 0.14.0 cannot set dind args from values in `dind` mode, so
the Helm values leave `containerMode` unset and write the whole pod template,
dind included; `tests/scripts/test_arc_runner_requests.py` keeps the values
and both `rendered.yaml` files equal in everything but the digest pins, so a
Helm-path deploy and the green standby get the flags too. Verified on
2026-12-05 after the rollout: the same preflight step, on a blue runner
created after the sync, printed `eth0_mtu=1400` and `path_mtu=1400`, and the
checkout passed. Read it there again after any change to these flags or to
the pod network. Nothing prints it on the deploy pool, which gets the same
flags. To roll back, revert the commit; runner pods are ephemeral, so the
next pods start without the flags.

## Capacity recovery without cancelling jobs

Controller pods require non-builder nodes and retain two replicas, leader
election and a disruption budget. Values and rendered manifests explicitly
select `updateStrategy: eventual`: a runner-template change waits for assigned
jobs to finish instead of stopping active runners. ARC configuration validation
uses the existing dedicated deploy pool, with the same Helm and manifest checks,
so a blue scheduling backlog cannot block its own repair.

Do not change an active scale set's listener template merely to move its listener.
Upstream reports a warm-runner listener recreation deadlock for values-only
changes on the deployed controller version
([upstream report](https://github.com/actions/actions-runner-controller/issues/4432)).
The deploy-pool capacity change must wait until the eventual-strategy
controller rollout is verified through Enclii. Observe pool assignments before
and after the change; no active runner deletion or workflow cancellation is part
of this recovery. The deploy pool now starts on demand (`minRunners: 0`, `maxRunners: 2`) and
uses the existing non-preempting deploy PriorityClass. Its listener requires a
non-builder node. It must preserve the blue
worker template and verify actual pickup of previously queued jobs.

## Controller ownership

The controller excludes `app.kubernetes.io/instance` when copying labels to
dynamic children. Without this ARC-supported filter, listener Roles and
RoleBindings inherit Argo's tracking label and Argo repeatedly prunes them as
resources absent from Git. Keep `flags.excludeLabelPropagationPrefixes` in the
controller values and its rendered command argument in agreement. Other labels,
RBAC rules, and Argo pruning remain unchanged.

Verify the controller rollout through Enclii:

```bash
enclii ops apps status arc-runners -n argocd --json
enclii ops pods diagnose -n arc-system --json
```

Then check both runner Applications for recurring prune operations. Existing dynamic
resources acquire filtered labels when ARC recreates them; controller readiness
alone is not evidence that the reconciliation loop has stopped.

## The digest pin lives in two places now

Both `runner-blue/rendered.yaml` and `runner-deploy/rendered.yaml` pin the
overlay image **by digest** (twice each: the `runner` container and the
`init-dind-externals` initContainer), because Kyverno's
`require-image-digest` rejects a floating tag and `imagePullPolicy: Always`
does not rescue one.

So a base-image bump is **three** steps, not two:

1. bump `BASE_TAG` + `BASE_TAG_DATE` in
   [`../../../docker/arc-runner/Dockerfile`](../../../docker/arc-runner/Dockerfile);
2. merge, and take the digest from the `arc-runner-image.yml` run on `main`:
   the job summary's "Digest (smoke-tested, signed)" line, which is the build
   step's `digest` output. That is the signed single-platform manifest, and
   the digest `:stable` is promoted to once the run's smoke checks and
   signature pass (see
   [`../../../docker/arc-runner/README.md`](../../../docker/arc-runner/README.md#stable-is-promoted-after-verification)
   and the header of
   [`../../../../.github/workflows/arc-runner-image.yml`](../../../../.github/workflows/arc-runner-image.yml)).
   A run that did not promote `:stable` is not a candidate for a pin;
3. repin **all four** image references — both files, two each.

Both pools currently run
`ghcr.io/madfam-org/enclii/arc-runner:stable@sha256:5269fcf6227cfbdfc4a98e2a7e59933513e5df21be29a61b4a45da23e74f0f61`
(#995, actions-runner 2.338.0 with `/home/runner` at 0755, the image built and
promoted on `main` on 2026-12-25 in run 51690388497; it is the single-platform
manifest digest). Rollback digest:
`sha256:d12ef5e0f5314a878970d079b3e64e85ee9837f23ea8ad4538f5db9ac38e2cb3`,
the pin this one replaced (#771, actions-runner 2.338.0, built on 2026-10-17).
Before that: `sha256:2f5876c2b29d4fb42640fae93579f488b11aa7ee17935ddd2dc1091c89784230`
(#656, actions-runner 2.337.0, built on 2026-09-29), and
`sha256:c35966ed277acedf16953c1e8075a2c9d92509be488b4de48b9487605da5a162`
(#521, the image built from #520 — the render-library parity fix that added
`libcomerr2` and `libgpg-error0`). That one is a
**manifest list** digest: pins before #656 took the list digest from the build
log's `pushing manifest for …` line. Both are valid digest pins for the
pools' `linux/amd64` nodes. Read both from `git log -p` on the two
`rendered.yaml` files rather than from this paragraph if they ever disagree.

### How a merged pin reaches the pools

Through Argo, not through `arc-self-deploy.yml`. The Applications
`arc-runners-blue` and `arc-runners-deploy`
([`infra/argocd/apps/arc-runners.yaml`](../../../argocd/apps/arc-runners.yaml),
[`infra/argocd/apps/arc-runners-deploy.yaml`](../../../argocd/apps/arc-runners-deploy.yaml))
auto-sync `runner-blue/` and `runner-deploy/` from `main` (automated, prune,
self-heal). The controller comes the same way from `controller/` through
`arc-runners`.

`arc-self-deploy.yml` ("ARC Configuration and Bootstrap") is not that path.
On a push to `main` it runs only its Validate job (client-side dry runs). Its
Deploy job runs only on a non-dry-run `workflow_dispatch`, for bootstrap or
recovery, and even then it applies `infra/k8s/base/arc/` and the
**top-level** `infra/k8s/production/arc/*.yaml` files, never
`runner-*/rendered.yaml` or `controller/rendered.yaml`, before the Helm
blue/green switch. A green run of it after a pin merge is not evidence that
the pools moved.

Observed with #780 (2026-10-18, times UTC): merged 04:11; `arc-runners-deploy`
synced the new revision at 04:15 and `arc-runners-blue` right after; jobs
already running finished on their old pods, new jobs got 2.338.0. Check the
synced revision and the runner counts through Enclii:

```bash
enclii ops apps status arc-runners-blue -n argocd --json
enclii ops apps status arc-runners-deploy -n argocd --json
enclii ops runners arc -n arc-runners --json   # counts per scale set, no image
```

`ops runners arc` does not report the runner image (adapter gap, checked
2026-10-18), so the image pin itself is read with the break-glass command
below.

The pools never follow the `:stable` tag; moving or rolling back `:stable`
changes no running runner. The `:stable` rollback command lives in
[`../../../docker/arc-runner/README.md`](../../../docker/arc-runner/README.md#rolling-stable-back).

Verify what the pools actually run, read-only:

```bash
kubectl get autoscalingrunnerset -n arc-runners -o jsonpath=\
'{range .items[*]}{.metadata.name}{"\t"}{.spec.template.spec.containers[?(@.name=="runner")].image}{"\n"}{end}'
```

Repinning blue and forgetting deploy leaves a small pool quietly running an
old agent that starts failing registration ~60 days later while blue looks
perfectly healthy. The Image Age Ratchet watches the tag, not the digests;
this list is the control for those.

## The deploy pool (ADR-010a)

`madfam-runners-deploy` exists so a deploy does not queue behind a ten-shard
browser matrix — the observed case was ~30 minutes for one deploy job, then
~an hour end to end once the serial concurrency group backed up. It is a
**priority rule, not a partition**: nothing reserves blue for CI, and
nothing stops other workflows being pointed at this label later.

It is small and starts on demand (`minRunners: 0`, `maxRunners: 2`). Workers
land on builder nodes; the listener stays off builders. This reclaims an idle
worker reservation when no deploy is waiting. Non-preempting priority lets a
waiting deploy use the next available slot without evicting a running job.

**Provisioning order matters, and it is the reason this is a separate PR
from any workflow change.** The scale set must exist and be observed
registering *before* `vars.DEPLOY_RUNNER_LABEL` is set on the consuming
repository. Setting the variable first points every deploy job at a label no
runner offers, and those jobs queue **indefinitely** rather than failing
fast — the one way this change can make shipping worse than it is today.
With the variable unset, deploy behaviour is exactly what it is today, so
the two steps are independently revertible.

## Priority classes

`priority-classes.yaml` declares, highest first:

`enclii-deploy` > `fragua-paid` > `fragua-trial` > `enclii-internal-ci`

The deploy pool sets `priorityClassName: enclii-deploy`; blue CI retains its
existing default priority. They are declared now so the ordering
is a reviewed artifact instead of a number invented during the first capacity
incident. All four use `preemptionPolicy: Never`: they change queue order,
never evicting a running job — a CI job killed mid-run presents as a lost
runner pod, which is the hardest failure on this fleet to diagnose. Enabling
preemption for `enclii-deploy` is a separate decision with its own evidence.
