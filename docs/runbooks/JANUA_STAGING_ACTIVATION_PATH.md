# Shortest path from held Janua source to isolated staging

Boundary checkpoint (2026-11-03, platform engineering): source contracts and
synthetic tests only. No native readiness, credential custody, activation or
promotion is claimed. Native identities, costs and receipts belong in the
[private operations record](https://github.com/madfam-org/internal-devops).
See the [public repository boundary](../PUBLIC_REPO_BOUNDARY.md).

## Small prerequisite reader

`observeJanuaStagingPrerequisites` is an internal read-only helper, not an HTTP
execution route, a kernel gate or a runtime qualification receipt. It reuses the
held-native-authority, catalog, namespace/DNS baseline, canonical Kubernetes API
peer, current CNPG operator and retained StorageClass readers. It reads only the
existing project's monthly Waybill budget, throttle and evaluator metadata. Unknown budget/throttle reads are null, never a false not-throttled verdict.
It repeats the observations, rejects stale/foreign authority or catalog, and
withholds its metadata fingerprint on concurrent changes. Unknown reads remain
explicit gates; no raw native errors, endpoint addresses, policy bodies, node
identities, budget amounts or credentials appear in its diagnostic.

It makes no Secret read, dry admission or native mutation, and does not inventory
cluster-wide workloads. A catalog price of zero, generic monthly budget, Retain
StorageClass or exact policy metadata cannot clear packet isolation, actual
placement, current spend or operation-specific cost approval. Those gates stay
blocked. Do not copy its metadata hash into a database/migrator plan and call it
qualification. No existing kernel accepts this diagnostic.

## Existing versus missing operations

The dependency order below is about a real staging API, not a source percentage.
Held source must first be reviewed, merged and deployed; availability in this
branch is not availability on the running Enclii server.

| Step | Existing implementation to reuse | Minimal remaining source or owner action |
| --- | --- | --- |
| Establish fixed staging ownership | Persisted Janua project/environment/repository registration; `ops apps staging-intent`; migration045 journal | Owner reviews/records the exact held intent. Never retarget global production onboarding or create a fake active Service. |
| Prepare the application namespace | `POST /v1/admin/projects/janua/environments/staging/bootstrap`; `PrepareOwnedStagingNamespace` | Owner reviews dry-run before separate apply. This helper accepts only names ending `-staging`; it cannot prepare the addon namespace. |
| Materialize held identity | Closed `POST .../inert-materialization` and `GET .../inert-materialization/{operation_id}`; migration049 | Owner reviews the source revision and exact plan before apply. These create six inert objects only; no published materialization CLI exists. |
| Prepare the addon namespace and database plan | [Closed network preparation](JANUA_STAGING_NETWORK_PREPARATION.md) creates the exact owned addon namespace with signature/restricted-security labels and durable first UID; `januastagedb.PlanFor`, current catalog and SQLJournal050 remain reusable | Owner reviews the exact preparation fingerprint before a separately authorized apply. Then bind actual retained namespace UID, fresh storage/placement evidence, approved allocation/cost and current metered spend into a thin closed DB adapter. Never use legacy shared-data labels or claim an empty namespace is DB readiness. |
| Establish narrow networking | The same fixed preparation operation creates the six closed policies with immutable per-object intent/UID/spec receipts and exact API/Redis/DB/migrator/operator peers | Bind a fresh read of that configuration lineage into DB/migrator gates, after concrete placement/cost prerequisites qualify. A fixed native allow/deny probe with positive controls remains required for CNI/runtime qualification; policy configuration alone cannot supply it. Unknown preparation outcomes are inspect-only and never retried/adopted. |
| Establish the reviewed image-pull policy | The migrator can use a dedicated repo-scoped Secret lease or a server-approved exact signed public image. The public plan uses `PullAlways` and a separate native proof gate. | Prove signature admission, effective pod configuration and an actual pull for the exact reviewed image in staging. The held API still references `ghcr-credentials`. Update its held manifest and admission policy through their own reviews before relying on anonymous pulls there. The dedicated path requires an exact namespace/Secret UID/version receipt. |
| Create DB and migrate | `januastagedb.Kernel` DryAdmit/Apply/ObserveReadiness/RuntimeCustody/OwnerCustody; `januastagemigrate.Kernel` Start/Inspect/Abort/Cleanup; journals050/051; exact certificate/CI/source observer | Add thin closed platform-operator orchestration and plan/apply/status APIs over these kernels after the mandatory readers qualify. No Janua DB/migration execution command currently exists. Do not weaken the generic `*_sim` rule, add caller SQL or grant privileges manually. |
| Project fresh runtime dependencies | Typed crypto/Redis initialization and existing DB/CA intake targets; Janua's three staging ESO declarations | Owner initializes complete fresh crypto/Redis groups. Add server-to-server verified runtime/public-CA intake from the DB kernel and exact ESO/PVC projection. Never export owner DSNs or CA keys. |
| Release the hold and start | Existing inert Deployment/Service/App identities and held Janua overlay | Use one retained held→running transition. Verify the completed source, database, migration, custody and network evidence. Permit only the reviewed resource kinds and replica release, and retain the new native UIDs and specs. A replicas-only PR cannot do this: the inert AppProject denies every managed kind. The current inert observer deliberately rejects changed specs/nonzero replicas, so it cannot be reused as the running-state observer. |
| Smoke, auth, soak and promote | Janua `scripts/staging/public_probe.py` supplies five public GETs; production promotion hold is explicit | Add staging-only synthetic principal/client setup and auth/refresh tests, actual native network-denial/transport checks, and an append-only continuous runtime observer. Require at least 1800 healthy seconds with ownership/image/readiness/key continuity; gaps or changes reset the interval. The existing public probe cannot substitute for native evidence. Promotion stays a separate owner decision. |

The fixed addon-namespace/network preparation seam is implemented in source,
with no native call executed here. The next bounded source work is the
**credential-free native allow/deny probe and thin DB orchestration**, using
actual placement and reviewed cost evidence rather than relaxing missing gates.
Anonymous source verification can proceed independently from database and packet
qualification. It binds the reviewed digest to the held deployment and verified
Janua build. A successful registry read and signature verification still leave
native pull, admission, namespace isolation and activation open.

A live connection test has a sequencing constraint: a real DB connection cannot
be proven before the DB exists. Before creation, qualify the configured closed
policy set and its native lineage; before activation, prove actual allowed and
denied paths against the created DB/Redis. If the pre-create gate requires packet
proof, use a bounded, credential-free temporary listener/probe operation with its
own retained native UIDs, rather than treating an absent destination/timeout as a
denial proof. No such probe executor is implemented by this change.

## Unavoidable owner review and supported commands

Inspection is available through the released Enclii API/CLI. These do not apply
resources or authorize the held kernels:

```sh
enclii ops capabilities --json
enclii ops apps staging-intent --project janua --operation-id "${JANUA_STAGE_INTENT_ID:?}" --json
enclii addon staging-plan --project janua --plan standard-0 --json
enclii secrets intake targets --json
```

After reviewing an intent plan, its existing CLI can record the same operation:

```sh
enclii ops apps staging-intent --project janua --operation-id "${JANUA_STAGE_INTENT_ID:?}" \
  --record --expect-plan "${JANUA_STAGE_INTENT_PLAN_SHA256:?}" \
  --reason "retain reviewed isolated Janua staging intent" --json
```

Namespace, inert materialization and network preparation have closed APIs, not
invented CLI equivalents. Review their dry-run first; apply is a separate owner
action with its reason/exact fingerprint.

The `cross-namespace-rbac` application supplies Switchyard's list-only access
to StatefulSets, DaemonSets, HorizontalPodAutoscalers and ReplicationControllers
in `janua-staging`, and a named `get` for the `janua-staging` AppProject in
`argocd`. These permissions support the inert dry run. The materializer creates
the AppProject first and requires its first UID in the operation journal. Keep
apply held until there is an approved fixed-object creation path. Kubernetes
RBAC cannot restrict top-level create by resource name, and a precreated
AppProject cannot be adopted by the existing journal. Karafiel's fixed project
reader checks the exact GitOps owner and permitted resource kinds. A Janua
equivalent would also need to retain the reviewed AppProject UID before any
inert writes.

For custody, first use the authenticated platform-operator and project-scoped
`GET /v1/admin/projects/janua/environments/staging/custody-readiness` without
query parameters or a request body. It returns only the `crypto` and `redis`
states from one bounded read under the existing staging Vault writer identity.

- `absent` means the live KV version contains none of that group's properties.
- `partial` means one or more properties exist and the group fails the fixed
  initialization profile's presence or format checks.
- `complete` means the group matches that profile, including the crypto key
  pair and the Redis password and staging service URL. It establishes neither
  original custody nor delivery, rotation history, or runtime readiness.
- `unverified` means no current valid snapshot could be established, including
  a missing or tombstoned path. A failed or conflicted read never reports absent.

No key names, values, upstream error details or joined intake receipts are
returned. The check does not authorize retrying after an initialization conflict.
Review one intake receipt before running the next command and refuse existing,
partial or concurrent groups:

```sh
enclii secrets intake submit janua-staging/runtime-crypto \
  --generate jwt_private_key,jwt_public_key,jwt_secret_key,secret_key,field_encryption_key \
  --reason "initialize fresh isolated Janua staging crypto"
```

Then, after that separate receipt review:

```sh
enclii secrets intake submit janua-staging/redis \
  --generate redis_password,redis_url \
  --reason "initialize fresh isolated Janua staging Redis"
```

Allocation/cost approval, missing native execution phases, replica release,
synthetic identity creation and promotion still require their concrete reviewed
capabilities. No raw cluster/Vault/SQL fallback or credential-paste step is
provided, and no command here has been executed by this source change.
