# Inert Janua staging materialization

Last updated: 2026-12-06

Boundary checkpoint (2026-11-02, platform engineering): public-safe capability and synthetic fixtures only. Reviewer/owner: platform engineering. See the [public repository boundary](../PUBLIC_REPO_BOUNDARY.md). Actors,
native identities, custody and receipts remain in the
[private operations record](https://github.com/madfam-org/internal-devops).

## Fixed scope

This adapter retains held source/native identity **outside active Services**.
It never retargets global repository onboarding, creates a native043 binding,
projects secrets, allocates storage, grants a principal access, creates a DB,
migrates, activates pods or authorizes promotion. `auto_deploy=false` alone would
not exclude singular repository lookups, preview and background consumers.

It requires an existing same-project staging environment, completed repository
ownership and separately recorded immutable held intent. The actual namespace UID
must be owned, signature admission enabled, and the exact owned DNS-only baseline
UID/spec must match. No shared-data-consumer labels, pods, foreign workloads,
autoscalers, Jobs/CronJobs, foreign services or inherited Argo global permissions
are allowed. Any zero ReplicaSets must belong to this operation's Deployments.

Source is an exact Janua repository revision and the reviewed flat v1 profile.
Four resource-file hashes pin the public held source from Janua `96545d96`.
Resource changes require a reviewed profile change; allowed image aliases accept
immutable digest pins only. Source validation does not qualify image signatures.

## Operator API and effects

`POST /v1/admin/projects/janua/environments/staging/inert-materialization`
requires platform operator and project access. Review JSON contains exactly
`operation_id`, `held_intent_id`, `revision` and `dry_run: true`. Apply adds
`expect_plan_sha256` and a bounded private `reason`, with `dry_run: false`.
Namespace, image, SQL, path, role, UID, credential and activation selectors refuse.
Apply rechecks current active platform admin, owned metadata, absent active-service
collisions and exact plan CAS.

The dry-run response includes `held_appproject_admission_ready`. It is true
when the exact installed policy and Deny binding can be read and the current
policy generation has warning-free type checking. Missing, unreadable, stale
or different guard resources report false and still return the valid plan.
The observation does not enter the plan fingerprint. The dry run uses only
named GETs for this observation and grants no CREATE authority.

Only six native objects are selected:

- `janua-staging` AppProject: one repo/destination, empty allowlists and
  wildcard denials for both cluster and namespaced kinds.
- `janua-staging` Application: exact source SHA; automatic sync is omitted entirely.
- API and Redis Deployments: zero replicas, reviewed source and operation ownership.
- API and Redis Services: namespace-local ClusterIP selectors and fixed ports.

Switchyard creates the inert Deployments and Services directly through the
Kubernetes API. The AppProject denies every managed kind in Argo, including
a manually requested selective sync. The source's ESO resources and Redis PVC
remain deferred. The Application is expected to remain held and OutOfSync.

Migration049 adds immutable operation, native-object and completed-authority
history only. It never inserts active services/addons/onboarding/targets. Rollback
locks all history before checking emptiness and refuses retained history.

Migration053 adds an append-only execution start, per-object create intent and
first native response history. Prepared intent still reserves the unique project
and environment before native effects. Existing migration049 claims stay
inspect-only for the new writer. The versioned request hash prevents an older
API replica from opening an existing durable claim with its legacy writer.
Keep native materialization held until every API replica runs the durable
writer. An older replica can still prepare a legacy claim for an empty slot.
Confirm database pool capacity for the held transaction and a second
connection for receipt writes before a separately authorized apply.

For a new apply, all six coordinates must be absent. The writer locks the project
and current operator/ownership metadata. Before each guarded native create it
commits the planned coordinate and digest. From the first successful CREATE
response it commits the UID, resource version and canonical digest before any
fresh read. Each write uses a separate bounded database operation. The writer
reserves time for that response receipt before starting the native request.
If the caller disconnects after the response arrives, the receipt write can
finish independently against its retained intent. The canceled request cannot
continue the sequence or record authority.

The writer compares the immediate read and then all six final reads with
their first responses. It publishes authority and the six verified object
records in one transaction after those checks. Uncertainty holds the operation.
A missing acknowledgement leaves an attempt to inspect, and a failed final
transaction leaves independently committed first-response records. Existing
objects, partial history and a repeated apply all require read-only inspection
of the same UUID and separately reviewed recovery.

`GET .../inert-materialization/{operation_id}` independently rechecks current
ownership and native UID/spec hashes. Partial/unconfirmed operations have no
completed authority. Results retain `activation_held=true`,
`active_service_registered=false`, `native_043_binding_proven=false` and
`runtime_qualified=false`.

Use `GET .../inert-materialization/{operation_id}/diagnostic` with the same
operation UUID and the original platform operator, with no query or request
body. It returns `prepared` or `confirmed` from one journal snapshot and six
fixed object observations. Each row shows whether a receipt was recorded and
whether the named read found an absent or unreadable object, a matching or
mismatching unretained projection, or a matching or mismatching retained
incarnation. A new journal adds an optional `create_history` field for each
attempted coordinate. `intent_recorded` identifies a durable intent. `acknowledged`
records the first native response. The original `receipt_recorded` field
still identifies a verified object in the completed authority transaction.
Native UIDs, digests, specifications and errors stay server-side.
A matching unretained object still requires a separately reviewed recovery.

`GET .../inert-materialization/{operation_id}/retirement-preflight` follows the
same request rules. It returns read-only retirement evidence for the six
objects in a fixed order, with one fingerprint, and authorizes nothing. The CLI
reads all three routes with `enclii ops apps staging-inert`. See the
[retirement preflight runbook](JANUA_STAGING_RETIREMENT.md).

This is an identity observer. Later DB steps independently qualify their exact
additional network policies, capacity/budget, image admission, owner/runtime/CA,
role flags and migration. Additional policies do not become network qualification
through this reader.

## First AppProject creation

The AppProject is the first native create in the existing journaled sequence.
Switchyard reads the exact policy and Deny binding named
`enclii-janua-held-appproject-create` before preparing a new operation that
needs a first AppProject and again at its create boundary. The policy must be
current, free of evaluator warnings and configured to fail closed. It
matches AppProject creates from the Switchyard service account across
namespaces and versions. The only allowed projection is the held
`argocd/janua-staging` AppProject with its fixed deny-all spec.

Switchyard runs fixed server dry-runs as the same Kubernetes principal
that will create the object. The native policy must deny both the alternate
name and changed description with its own validation reason. The exact
reviewed projection must pass the positive dry-run. Missing or unreadable
guard resources, a different policy or binding, and an ambiguous probe
leave the operation held before any real native create. The real CREATE and
fresh GET must agree on the first UID. Only that live UID enters the
journal. Read-only plan and status calls retain the existing scoped reads.

A separate owner-reviewed platform change is required for first-create
authority. The cross-namespace RBAC overlay defines the exact native policy
and Deny binding and the Switchyard service account's named `get` on the
pair. Its parity test checks the manifest definitions against the runtime
contract. It retains the existing named GET on `argocd/janua-staging`.
Observe installed policy and binding lineage and current, warning-free type
checking before reviewing any CREATE grant. The eventual create-only grant
must be namespace-scoped to `argocd`. Kubernetes authorizes CREATE before
admission, so an identity-specific server dry-run also requires that grant. Qualify
the exact pair with an independent local test before rollout and repeat
the signed-in guard probes before any live materialization. Close the
create lane and verify CREATE is revoked before removing the native guard
or rolling its runtime verifier back. Never delete or re-create a retained
AppProject to retry an operation. A staged source change grants no authority.

## Release gates

The deny-all AppProject changes both its object digest and the full plan
fingerprint. Review a fresh dry run before any apply. The journal refuses plans
that carry the former namespaced Deployment/Service allowlist. An existing
AppProject with that broader spec needs separate reviewed recovery.

Source/CI does not apply migration049/053 or materialize anything. Deployment and
explicit operator native apply remain separate. DB/custody/fixed migration,
Secret/PVC projection, deliberate activation, synthetic auth/recovery and
continuous native runtime soak are separate increments. Promotion cannot consume
an inert receipt as runtime readiness. The canonical pending-work list remains
[ROADMAP](../../ROADMAP.md#engineering-backlog-platform-and-fleet-wide).
