# Held Janua staging retirement preflight

Last updated: 2026-12-06

Boundary checkpoint (2026-12-06, platform engineering): public-safe capability and synthetic fixtures only. Reviewer/owner: platform engineering. See the [public repository boundary](../PUBLIC_REPO_BOUNDARY.md). Actors,
native identities, rulings, custody and receipts remain in the
[private operations record](https://github.com/madfam-org/internal-devops).

## Fixed scope

The held operation from the
[inert materialization runbook](JANUA_INERT_MATERIALIZATION.md) has six native
objects. This change adds only the **read-only evidence step** that must exist
before any retirement. It deletes, patches and authorizes nothing.

The preflight reads the six coordinates in the fixed retirement order:

1. Application `argocd/janua-staging`
2. Service `janua-staging/janua-api-staging`
3. Deployment `janua-staging/janua-api-staging`
4. Service `janua-staging/janua-staging-redis`
5. Deployment `janua-staging/janua-staging-redis`
6. AppProject `argocd/janua-staging`

The order has three reasons:

- The reconciler goes first, so that nothing re-creates or adopts the objects
  that follow.
- Each Service goes before the Deployment it selects. No selector points at a
  workload during the retirement.
- The deny-only AppProject goes last. It keeps refusing every Argo sync until
  no Application references it.

## Operator API

`GET /v1/admin/projects/janua/environments/staging/inert-materialization/{operation_id}/retirement-preflight`
uses the same rules as the diagnostic route. The caller must be a platform
operator, the original actor of the operation, and the project must be `janua`.
A query string, a request body or a non-canonical UUID returns `400`. An unknown
or foreign operation returns `404`. A journal or adapter failure returns `503`
with a fixed error. Responses carry `Cache-Control: no-store`. CLI:
`enclii ops apps staging-inert retirement-preflight <operation-uuid> --project janua --json`
([ops command reference](../cli/commands/ops.md#held-inert-janua-staging-operation-reads)).

The operation is loaded through the same journal read as the diagnostic. Its
state must be `prepared` or `confirmed`. Native reads are one named GET for
each coordinate, then one namespaced LIST for each dependent collection:
EndpointSlices, ReplicaSets, Pods, HorizontalPodAutoscalers,
PersistentVolumeClaims, Jobs, CronJobs, StatefulSets and DaemonSets in
`janua-staging`, and Applications in `argocd`. The namespace, DNS-only baseline
and admission guard reuse the existing readers. Lists use a page limit. A
continued, forbidden, timed-out or failed read is **unknown**, never zero.

The existing `switchyard-api` grants already cover every read. This change adds
no RBAC. A Go contract test checks each read against the reviewed manifests.

## Evidence and readiness

Each row reports `observation` in the diagnostic vocabulary (`absent`,
`unreadable`, `unretained_match`, `unretained_mismatch`, `retained_match`,
`retained_mismatch`), `deleting`, `finalizers`, `owner_references`, `ready` and
`blockers`. A row is ready only when it is present and matching, not deleting,
without finalizers or owner references, and has no blocker and no unknown
evidence.

| Row | Evidence | Reason codes |
|---|---|---|
| Application | operation in flight (requested, `Running` or `Terminating`), automated sync policy, history entries, declared resources, resources `Synced`, resources with a health other than `Missing`, resources with sync `Unknown` and no health, GitOps parent (owner reference, Argo tracking annotation or instance label) | `operation_in_flight`, `automated_sync`, `sync_history_present`, `live_resources_present`, `gitops_parent_present`, `finalizer_present` |
| Service | labelled EndpointSlices, slices controller-owned by the Service's exact UID, endpoint addresses, unverified owner | `endpoint_addresses_present`, `slice_owner_unverified`, `slice_count_unexpected` (more than one owned slice) |
| Deployment | spec replicas; status replicas, ready, available and updated; ReplicaSets controller-owned by its UID and whether all are idle; Pods matching its selector; autoscalers targeting it; claims referenced by its pod template that exist | `replicas_nonzero`, `replicaset_active`, `pods_present`, `hpa_present`, `pvc_bound` |
| AppProject | Applications in `argocd` whose project is `janua-staging` (one, the held Application, is expected before step 1), whether its spec equals the reviewed deny-only projection | `foreign_application_reference`, `projection_mismatch` |

Argo lists the held Application's declared resources with sync `Unknown` and
no health, whether or not they exist. Those entries are counted, not blocked.
The cascade safeguard is the finalizer: any finalizer on the Application,
including `resources-finalizer.argocd.argoproj.io` and its `/foreground` and
`/background` forms, is `finalizer_present`.

Common row codes are `object_absent`, `object_unreadable`, `object_mismatch`,
`object_deleting`, `finalizer_present`, `owner_reference_present` and
`evidence_unknown`. The `guards` block requires an owned namespace with the
planned UID, the exact owned DNS-only baseline with the planned UID, the
signature-admission label, zero Pods, Jobs, CronJobs, StatefulSets and
DaemonSets, and a readable admission policy and Deny binding. Its codes are
`namespace_unreadable`, `namespace_not_owned`, `namespace_uid_mismatch`,
`baseline_not_exact`, `baseline_uid_mismatch`,
`signature_admission_label_missing`, `pods_present`, `jobs_present`,
`cronjobs_present`, `statefulsets_present`, `daemonsets_present`,
`admission_policy_unreadable`, `admission_binding_unreadable` and
`evidence_unknown`. The top-level `ready` is true only when all six rows and
the guards are ready.

## Fingerprint

`fingerprint_sha256` is SHA-256 over a canonical JSON document tagged
`enclii-janua-inert-retirement-preflight-v1`. Keys are sorted, rows keep the
fixed order and children are sorted by UID. For every row it binds the kind,
namespace and name, the observation, and the live UID, resourceVersion,
canonical object digest, deletion state, finalizer list and owner references.
It also binds every dependency observation, with the UID and resourceVersion
of each EndpointSlice, ReplicaSet, selected Pod, autoscaler, claim and
referencing Application. It adds the operation, project, environment and held
intent IDs, the source revision, the plan SHA-256, the journal state, the
namespace and baseline UIDs, and the admission policy and binding UIDs and
generations. An absent object, an unknown read and every value are encoded
distinctly. Any change, including a status-only resourceVersion bump, changes
the fingerprint. The observation time is not bound, so identical state gives
the same fingerprint.

`expires_at` is `observed_at` plus ten minutes. A later apply must re-read every
coordinate, recompute the fingerprint and refuse when it differs or has expired.

## What the response never returns

The response carries counts, booleans, closed enums and the one SHA-256 only.
It never returns a UID, resourceVersion, digest, address, node name, spec body
or raw error text. `retirement_authorized` and `delete_capability` are always
`false`. This route cannot authorize anything.

## Disposable rehearsal

The integration workflow exercises the proposed sequence only in tests.
No command or endpoint runs it in Switchyard. The SQL fixture under
`internal/januastageretire/testdata` is outside the migration directory.

The ordinary package tests inject stale approvals, lost authority, incomplete
reads, changed identities, unexpected dependencies, denial, timeouts, lost
receipts, concurrent calls and replacements during the last read. The
`janua_retirement_lab` build tag additionally exercises two disposable systems.

- PostgreSQL starts in a private temporary directory with TCP disabled.
  The tests apply migrations 045, 049 and 053 to fixture tables and prepare a
  synthetic operation. The prototype journal takes the project lock used by
  materialization. A separate connection commits each receipt. Tests check
  that losing the lock after a child request leaves its intent intact,
  suppresses completion and blocks reuse of the original operation.
- The GitHub-hosted integration job uses only its single-node Kind cluster.
  It creates both namespaces, a deny policy, two schema-only Argo CRDs and
  the six inert objects. The Kubernetes controllers supply the two empty
  EndpointSlices and two idle ReplicaSets. The test checks conflict responses
  for stale preconditions before running the sequence against PostgreSQL.
  The existing workflow destroys the disposable cluster.

The test uses orphan propagation and both UID and resourceVersion on every
delete. A dependent that remains must have the reviewed UID, a new version
and only the expected ownership change. A separate fixture decision checks
that identity and the test reads it again. If a controller removed the child,
the test records a named absence without claiming it issued a delete.
The final read must find all six parents absent, no unaccounted children
or active workloads, and the namespace and baseline intact.

Operator decisions, the Argo controllers and signature admission are
simulated. The exercise cannot prove that production writers are fenced or
that the live admission configuration permits the sequence. It creates no
runtime authority or successor permit. No production data or cluster access
is required. To run the local database cases as an unprivileged user with
PostgreSQL binaries on the path, run the following from `apps/switchyard-api`.

```sh
go test -count=1 -tags janua_retirement_lab -run '^TestRetirementPostgres' ./internal/januastageretire
```

## Production work still required

Each production change requires separate review.

- A preconditioned delete adapter: `DeleteOptions.preconditions` with the
  previewed `uid` and `resourceVersion`, and `orphan` propagation.
- An append-only retirement journal: the intent is recorded before each
  delete, and the named absence is confirmed after it.
- A terminal `retired_held` disposition for the operation.
- A temporary delete policy limited to the exact coordinates.
- The successor permit that allows a new staging operation after retirement.

The base `switchyard-api` ClusterRole already holds `delete` on Deployments,
Services and Argo Applications cluster-wide. It has no AppProject delete. The
delete adapter must not rely on that breadth, and its own exact-coordinate grant
needs review. The generic `ops apps retire` path strips Argo cascade finalizers
before an orphaning delete. The held Application is expected to carry none,
and the preflight blocks on any finalizer rather than removing one.
