# Reusable workflows

> Published from `madfam-org/enclii` (public repo). Callable from any
> MADFAM service repo — private or public — without extra permissions.

## `build-publish.yml` — build, sign, push, and pin digest

Replaces the hand-rolled "enclii-build" pattern that each service repo
has historically copy-pasted. The reusable captures every fix we've
landed over time:

- pinned cosign installer + release (broken @v3 head drift)
- Docker Hub login BEFORE setup-buildx, `continue-on-error` when creds
  unavailable (org-secret visibility edge cases + self-hosted runners)
- no `:latest` tags (Kyverno `disallow-latest-tag`)
- cosign keyless sign after push (Kyverno `verify-image-signatures`)
- `kustomize edit set image … @sha256:<digest>` pin commit back to main, or
  a pull request when `main` requires checks (Kyverno `require-image-digest`)
- ARC runner routing via `vars.ARC_BOOTSTRAP_COMPLETE`
- while-read loop over JSON services (bash doesn't word-split)
- single-line `GITHUB_OUTPUT` (no multi-line heredoc)

### How to adopt

Replace your repo's `.github/workflows/enclii-build.yml` (or similar)
with a ~20-line caller:

```yaml
name: Build & Deploy

on:
  push:
    branches: [main]
    paths:
      - 'apps/**'
      - 'services/**'
      - 'packages/**'
      - 'infra/k8s/production/**'
      - '.github/workflows/**'
  workflow_dispatch:
    inputs:
      services:
        description: Comma-separated service names (empty = change-detect)
        required: false
        default: ''

jobs:
  build-publish:
    # Pin a release by its commit SHA, with the tag as a comment. See
    # "Pinning the reusable workflow" below for how to find the SHA.
    uses: madfam-org/enclii/.github/workflows/build-publish.yml@<40-hex commit SHA>  # vX.Y.Z
    with:
      image_prefix: ghcr.io/madfam-org/<repo-slug>
      kustomization_path: infra/k8s/production
      services: |
        [
          {"name":"api",       "dockerfile":"apps/api/Dockerfile",       "paths":"apps/api packages"},
          {"name":"web",       "dockerfile":"apps/web/Dockerfile",       "paths":"apps/web packages"},
          {"name":"admin",     "dockerfile":"apps/admin/Dockerfile",     "paths":"apps/admin"}
        ]
      # Per-service `context` is optional (defaults to "."). Set it when
      # the Dockerfile's COPY paths are relative to a subdirectory
      # rather than the repo root, e.g.:
      #   {"name":"api","context":"backend","dockerfile":"backend/Dockerfile","paths":"backend"}
    # Named secrets: pass only what this repo needs (see "Secrets" below).
    # `secrets: inherit` also still works.
    secrets:
      NPM_MADFAM_TOKEN: ${{ secrets.NPM_MADFAM_TOKEN }}
      ENCLII_CALLBACK_TOKEN: ${{ secrets.ENCLII_CALLBACK_TOKEN }}
    permissions:
      contents: write
      packages: write
      id-token: write
```

### Opt-in scan before digest pinning

Set `with.require_image_scan: true` to require the fixed Trivy 0.76.1 policy in
this publisher's pin job. The default is `false` for existing callers. Pin a
reviewed immutable reusable-workflow commit that contains this input; do not
add a downstream scan after the publisher has already written production pins.

The gate verifies each registry-derived digest with the existing signer rules,
then scans all installed OS and language packages and package relationships for
HIGH/CRITICAL findings, including unfixed vulnerabilities. All services must pass
before any manifest edit. Private GHCR credentials are passed only through the
scanner environment.
The fixed checksum, private empty configuration/ignore file and sanitized child
environment prevent caller suppression. Missing images, scanner/auth/database
errors, unrecognized or incomplete reports and stale evidence fail closed.

A source/run-bound private ledger binds each exact digest and scan receipt.
Initial writes and push retries revalidate it; retries retain those digests and
never rederive an unchecked tag. Before the first manifest edit, closed JSON
receipts bind each accepted digest, zero HIGH/CRITICAL counts, inventory counts,
validated database metadata and report hashes to the sealed cohort ledger.
Raw reports, image configuration and scanner logs are ephemeral, private,
bounded and never uploaded. Output contains bounded vulnerability coordinates
and sanitized acceptance receipts. Normal CI checks the actual fixed scanner's
image command arguments without accessing an image or database.

Strict callers normally use `ghcr.io/<owner>/<repository>/<service>`. The
existing flat Money Moves package is limited to repository
`madfam-org/money-moves`, prefix `ghcr.io/madfam-org` and sole service
`money-moves`; other flat mappings are refused.

This gate does not provide staging, soak,
runtime acceptance or authority for financial or fiscal actions.

### Required repo setup

1. **Dockerfiles**: use `FROM public.ecr.aws/docker/library/<image>`
   for Docker Hub images (avoid the anon rate limit on self-hosted
   runners). Don't build with `:latest` as the default tag.
2. **ARC runner routing**: set repo variable
   `ARC_BOOTSTRAP_COMPLETE=true` if you want self-hosted runners
   (recommended once the `madfam-runners-blue` pool is healthy).
   Pinned to ubuntu-24.04 ahead of the 2026-10-19 ubuntu-latest → 26 move; migrate deliberately.
3. **Kustomization**: `infra/k8s/production/kustomization.yaml`
   must have an `images:` section listing each service's image name;
   the workflow edits these entries with the pushed digest.
4. **Branch protection**: if `main` requires status checks or a pull
   request, a direct push of the digest pin is refused (GH006 or GH013).
   Set `pin_mode: pull-request`; see
   [When main requires status checks](#when-main-requires-status-checks).

### When main requires status checks

By default the pin job pushes the digest pin straight to the branch it built.
A branch that requires status checks refuses that push, because the new commit
has none. The run then fails on the first attempt with GitHub's own reason;
retrying or rerunning it cannot help.

Opt in to proposing the pin instead:

```yaml
    with:
      pin_mode: pull-request   # default: direct
```

What changes for that caller:

1. The pin goes to a branch of its own, `ci/pin-<overlay>-<commit>-<run id>`,
   cut from the current tip of `main`. `main` is not touched.
2. The workflow opens the pull request if it is allowed to. Otherwise the run
   summary holds a link that opens it with the title and text filled in.
3. **Merging that pull request is the deploy.** Until then the live host keeps
   serving the previous build, and the run says so in a warning.

`pin_mode: pull-request` needs no new token, permission or setting.

#### Who opens the pull request, and when its checks start

| Opened by | Needs | Its required checks |
|---|---|---|
| A person, from the link | Nothing | Start at once |
| The workflow, with `github.token` | `pull-requests: write` in the caller's `permissions`, and "Allow GitHub Actions to create and approve pull requests" switched on for the repository (its organisation must allow it) | Wait until someone with write access presses **Approve workflows to run** |
| The workflow, with `ENCLII_COMMIT_TOKEN` | That secret, able to open pull requests | Start at once |

Starting the checks with `workflow_dispatch` is not an option: GitHub does not
count a dispatched run toward required status checks.

#### What the run reports

| Pull request | Run started by | `Guard against silent stale deploy` |
|---|---|---|
| Open | Anything | Passes, with a "Not deployed yet" warning and the link |
| Not opened | `workflow_dispatch` | Passes, with the same warning and the link that opens it |
| Not opened | A push or a schedule | Fails, with the link: nobody is watching that run |

#### The lifecycle event waits for the merge

The build run does not send `enclii_notify_event` while the pin is only
proposed. Enclii would record a deployment in progress and mark it failed after
30 minutes without a sync. The event is sent when the pin lands on `main`, by
the caller's own workflow: a push that only moves image pins builds nothing and
runs `Register the merged digest pin`, naming the commit the images were built
from. Reverting a pin works the same way.

This needs a `push` trigger on `main` that covers
`<kustomization_path>/kustomization.yaml`. A caller that only has
`workflow_dispatch` still deploys on the merge, because ArgoCD follows `main`,
but sends no lifecycle event. A push that changes that file *and* something
else is a normal change and builds as usual.

#### More than one open pin

Each run proposes its own branch. Merge the newest and close the others. If an
older one is merged second, Git reports a conflict on the digest line instead
of rolling the image back.

### Secrets

`build-publish.yml` declares every secret it reads under
`on.workflow_call.secrets`, all `required: false`. A caller can either:

- keep `secrets: inherit`, which passes every secret the caller repo can
  see, declared or not; or
- pass named secrets (`secrets: { NAME: ${{ secrets.NAME }} }`), which
  hands the reusable workflow only what you list. Passing a name that is
  not in the table below is a caller-side error: GitHub rejects a secret the
  called workflow does not declare.

Anything you do not pass is empty inside the workflow, and each use falls
back as listed. Pass the ones whose fallback is wrong for your repo.

| Secret | Purpose | When not passed |
|---|---|---|
| `NPM_MADFAM_TOKEN` | npm.madfam.io auth, mounted as the BuildKit secret `npmrc` | Empty token; any `pnpm install` of `@janua`/`@madfam`/`@forj`/`@cotiza` packages fails |
| `NEXT_SERVER_ACTIONS_ENCRYPTION_KEY` | Next.js Server Actions key (base64 of 16/24/32 bytes), mounted as the BuildKit secret `next_server_actions_encryption_key` so action ids stay the same across builds; the Dockerfile must read it (see the `build-publish.yml` header) | Not forwarded at all; the build runs as before (Next draws a new key, every action id changes) |
| `ENCLII_CALLBACK_TOKEN` | Lifecycle-callback bearer (matches the server's `ENCLII_ARGOCD_WEBHOOK_SECRET`) | Warning, no Release registered: a new service stays at 0 replicas |
| `ENCLII_DEPLOY_TOKEN` | Legacy name for the callback bearer | Unused when `ENCLII_CALLBACK_TOKEN` is set |
| `ENCLII_API_URL` | Callback endpoint | `https://api.enclii.dev` |
| `ENCLII_COMMIT_TOKEN` | Token the digest pin is pushed with, and its pull request opened with | `github.token`, which a protected `main` refuses: use `pin_mode: pull-request`, or pass a token whose owner may bypass the protection |
| `GHCR_PAT` | GHCR auth override for push, digest read and verify | `github.token` |
| `DOCKER_USERNAME` / `DOCKER_TOKEN` | Docker Hub login | Login skipped (soft-fail); use `public.ecr.aws` mirrors |

### Pinning the reusable workflow

Pin a release, not `@main`. With `secrets: inherit`, whatever code sits at
the ref receives every secret your repo holds, so a moving ref is a standing,
unreviewed hand-off of those secrets. Two forms work:

- **Commit SHA plus the tag in a comment** (GitHub's recommended form:
  "Using the commit SHA is the safest option for stability and security"):

  ```yaml
  uses: madfam-org/enclii/.github/workflows/build-publish.yml@<sha>  # vX.Y.Z
  ```

  Only commits that contain the SHA-aware signer check can be pinned this
  way: the first release tag cut after madfam-org/enclii#620, and anything
  later. Older commits still reject their own SHA identity at the pin step
  (see below).
- **Tag**: `@vX.Y.Z`. Still accepted. A tag can be moved by anyone with
  write access to enclii, which a SHA cannot.

**Callers that require SHA-pinned actions.** GitHub's policy "Require actions
to be pinned to a full-length commit SHA" also applies inside called reusable
workflows. If a caller repo (or its org) enables it, GitHub refuses the run
before any job starts unless every `uses:` in `build-publish.yml` at the pinned
ref is itself SHA-pinned. That holds from madfam-org/enclii#671
(`c8b4647e8300733bc0a3d70a067173378aac633a`) onward; `v1.0.0-alpha.14` and
earlier still pin actions by tag. Until a release tag contains #671, such a
caller pins a `main` commit at or after it, with a comment saying so. The pin
job accepts it because the SHA is reachable from `main` (see below). When
bumping, diff `build-publish.yml` between the two SHAs and confirm every
`uses:` is still SHA-pinned.

Find a release's commit SHA. The `^{}` suffix peels an annotated tag to the
commit it points at, and that commit is the SHA to pin:

```bash
git ls-remote https://github.com/madfam-org/enclii.git 'refs/tags/vX.Y.Z^{}'
# <40-hex sha>	refs/tags/vX.Y.Z^{}
# No output? It is a lightweight tag. Drop the ^{}:
git ls-remote https://github.com/madfam-org/enclii.git 'refs/tags/vX.Y.Z'
```

Dependabot (`package-ecosystem: github-actions`) understands the
`@<sha>  # vX.Y.Z` form and bumps both together.

#### How a SHA pin is verified

Keyless signing records the build job's OIDC `job_workflow_ref` as the
certificate identity: `https://github.com/madfam-org/enclii/.github/workflows/build-publish.yml@<ref>`,
where `<ref>` is exactly what the caller wrote after `@`. Before pinning a
digest, the pin job runs `cosign verify` against an identity regexp:

- A tag or `main` caller gets the long-standing regexp: any `madfam-org`
  workflow at `@refs/heads/main` or `@refs/tags/v…`. This is unchanged.
- A SHA caller first has the SHA checked. It must be reachable from
  `madfam-org/enclii` `main` (the GitHub compare API reports
  `main...<sha>` as `identical` or `behind`) or be the commit of a `v*`
  tag. If it is, the regexp additionally accepts exactly one identity:
  `build-publish.yml@<that sha>`. If it is not, the pin step fails with
  `NOT reachable from madfam-org/enclii main`.

#### What that check does not protect against (imposter commits)

`uses: madfam-org/enclii/...@<sha>` resolves a commit from **any fork in
the repository network**, not only from `madfam-org/enclii`, and the code
that runs is the code at that SHA. The reachability check lives in that
code. An attacker who chooses the SHA also chooses the check, and can
delete it. So the check does exactly one job: it stops an **honest** caller
from pinning an unmerged PR head or a fork commit by mistake. It is not a
security boundary against a malicious SHA.

The controls that do hold are elsewhere:

- **Who can edit caller workflows.** A malicious `uses:` line has to be
  merged into a caller repo. Review changes to `.github/workflows/` there.
- **Kyverno admission.** The cluster admits `ghcr.io/madfam-org/*` images
  only with a keyless signature from the GitHub Actions OIDC issuer (see
  `infra/k8s/base/kyverno/policies/image-policies.yaml`). That policy does
  not look at the workflow ref, so a SHA-pinned signature is admitted
  exactly as a tag-pinned one was before. Pushing to `ghcr.io/madfam-org`
  still requires that org's package write access. If that policy regains a
  subject pattern, the pattern must accept `@<40-hex sha>` refs or SHA-pinned
  callers' pods are refused at admission; see
  [Kyverno Policies](../infrastructure/KYVERNO_POLICIES.md#restoring-subject-enforcement-accept-sha-pinned-callers).

When you pin a SHA, check it before merging:
`git ls-remote https://github.com/madfam-org/enclii.git 'refs/tags/vX.Y.Z^{}'`
must print the same SHA as your `uses:` line.

### Migration playbook

For each repo:

1. Replace `.github/workflows/enclii-build.yml` with the caller above.
2. Verify `Dockerfile` FROM lines use `public.ecr.aws/docker/library/…`
   for Docker Hub images.
3. Confirm `infra/k8s/production/kustomization.yaml` has the `images:`
   stanza.
4. Open a PR — the reusable workflow will run, validate the pipeline
   end-to-end, and (on merge) commit the first digest pin.

### Debugging

- Matrix resolves to `[]` on workflow_dispatch with no changes: the
  `services` input in the caller must include `paths` for each service,
  OR you pass an explicit list via dispatch input.
- A `paths` entry is a directory (prefix match: anything under it) or a
  file (exact match): `"src package.json .npmrc"` rebuilds on a change
  under `src/` and on a change to either file. Before 2026-09-06 only the
  prefix form matched, so a dependency-only merge (lockfile + manifest)
  produced a green run with **no image and no pin** — read the run: if
  `Build <service>` is `skipped` and no `ci: pin image digests` commit
  follows on main, nothing shipped. Pin `@v1.0.0-alpha.8` or later.
- 429 on base-image pull: flip the Dockerfile's `FROM` to
  `public.ecr.aws/docker/library/…`.
- Cosign fails to sign: verify the OIDC token is being issued
  (`id-token: write` permission on the caller job).
- `Refusing to pin unsigned or unverifiable digest` on a SHA-pinned
  caller: the pinned commit predates the SHA-aware check (#620). Pin a newer
  release's SHA. The step log prints the accepted identity regexp.
- `<branch> does not accept direct pushes`: branch protection or a ruleset
  refused the digest pin. Set `pin_mode: pull-request` (see
  [When main requires status checks](#when-main-requires-status-checks)).
- `startup_failure` with "The nested job … is requesting": the caller's
  `permissions` block lacks one of the three scopes in the example above.
- `NOT reachable from madfam-org/enclii main`: the SHA is not on `main`
  and is not a release tag's commit. Re-derive it with `git ls-remote`
  (above).

## Blueprint service publisher

The separate `.github/workflows/blueprint-api-publish.yml` entrypoint publishes
reviewed Blueprint API, ML, compliance and ingestion images. Supply the exact
current Blueprint main SHA after its CI succeeds; moving branches and a changed
main during publication are rejected. The ingestion service uses
`services/Dockerfile.ingestion`; other selected services use their own Dockerfile
directories. Signing must succeed before a digest is committed.

This publisher preserves the configured service image namespaces. Runtime
acceptance still requires Enclii to report the expected serving image and the
service's affected behavior. Deployment does not approve new source harvesting,
rewrite catalog provenance or grant registry access. Private production evidence
belongs in Internal DevOps under the [repository boundary](../PUBLIC_REPO_BOUNDARY.md).
