# Storage Box writers

> **Boundary checkpoint (2026-12-16):** public-safe runbook. No box id,
> hostname, username, node identity or credential appears here; Enclii reads
> them from the Hetzner API and Vault at run time. Private context:
> internal-devops RFC 0102 and `access/storage-box-runbook.md`. Policy:
> `docs/PUBLIC_REPO_BOUNDARY.md` (repo-boundary contract).

**Last updated:** 2026-12-26

The operating organization's Hetzner Storage Box becomes a live second backup
target (internal-devops RFC 0102, owner rulings of 2026-12-16):

- **IR-7:** each writer gets its own subaccount, whose home directory is its
  stream's folder. Enclii generates the credentials server-side and keeps them
  in Vault; the writer runs in the cluster; no person sees a password or key.
- **IR-10:** the first two streams are pgBackRest `repo2` over SFTP and the
  cluster-state stream.
- **IR-6:** the two node-era keys on the box's main account are retired once
  the first writer works ([below](#ir-6-retire-the-node-era-keys)). Not done yet.

## What waits on the account holder (IR-4)

Everything below needs both Hetzner Console tokens in Vault, and Hetzner has no
API that mints one. Until the account holder creates them in the Console
project that holds the box and enters each with intake, the Storage Box page
and every operation answer `adapter_unconfigured`:

```bash
enclii secrets intake enclii/hetzner-storage-read    # Console permission "Read"
enclii secrets intake enclii/hetzner-storage-write   # Console permission "Read & Write"
```

## The streams and their writers

| Stream | Box folder | Writer (namespace `data`) | When | Credential (Vault `secret/enclii`) | Projected to |
|--------|------------|---------------------------|------|------------------------------------|--------------|
| `pgbackrest` | `/pgbackrest` | Postgres `archive_command` (WAL, continuous) and CronJob `pgbackrest-backup-repo2` | WAL as written; backup 03:30 UTC (full Sunday, diff otherwise) | `storage_box_pgbackrest_*` | Secrets `pgbackrest-repo2` (env) and `pgbackrest-repo2-ssh` (key files) |
| `cluster-state` | `/cluster-state` | CronJob `storage-box-cluster-state`: copies the newest dated k3s datastore archive from R2 | 03:15 controller-local time | `storage_box_cluster_state_*` | Secret `storage-box-cluster-state` |

`longhorn` and `secrets-backup` have no writer; the page keeps reporting them
as `no_writer`.

Each writer's Vault properties: `password` (the subaccount's; used once to
install the key, kept for re-enrollment, never projected), `private_key`,
`public_key`, `username`, `host` (the subaccount's own FQDN), `subaccount_id`,
`box_id`, `known_hosts` (the box's host keys, pinned at enrollment), `state`
(`pending` or `ready`) and `enrolled_at`. The pgbackrest writer also has
`cipher_pass`, repo2's own encryption passphrase.

### Why a key and not the password

pgBackRest's SFTP repositories authenticate with a key only. Hetzner keeps a
subaccount's authorized keys in `.ssh/authorized_keys` inside the subaccount's
own home directory ("Each sub-account requires its own `authorized_keys` file
in the sub-account's directory", Hetzner's Storage Box documentation), and the
Hetzner API cannot set them. So enrollment logs in once with the generated
password over SSH on port 23 and runs Hetzner's `install-ssh-key`, which writes
the key in the formats both of the box's SSH services read. Over SFTP a
subaccount sees its home directory as `/home`.

## One-off archive batches

The `labspace-archives` stream is a separate, unscheduled writer. It has its
own subaccount, folder and `storage_box_labspace_archives_` Vault properties.
Enrollment grants no upload authorization. It starts no Job and installs no
standing credential projection. A conflicting home, externally accessible
account or missing previous binding stops enrollment. Never reuse a stream
credential to work around a refusal.

1. Review the input in private. Use a flat directory with one to 32 regular
   files and a `SHA256SUMS` file. Each line has a lowercase SHA-256 digest,
   two spaces and a unique filename. Use ASCII letters, digits, underscores,
   dots and hyphens with a letter or digit first. The complete packet must fit
   in 80 MiB. Run the offline planner and compare its manifest hash with the
   independently approved one.

   ```bash
   python3 scripts/prepare-storage-box-archive.py "$SOURCE_DIR" --batch "$UTC_DATE"
   ```

2. Plan `storage-writer-apply` with `--stream labspace-archives`. Confirm the
   box, the dedicated home and the SSH-only settings before applying the
   reviewed fingerprint. Confirm enrollment with a new dry run.
3. Review the [dormant template](../../scripts/templates/storage-box-archive.yaml)
   separately for this transfer. It lives outside the GitOps tree. After
   enrollment, project the four explicit fields only for the transfer window.
   Check a fresh Ready ExternalSecret before authorizing a Job. The egress
   policy allows DNS and the Storage Box SSH port. Check for other policies
   that might make the effective egress wider.
4. Bind a new suspended Job to the reviewed `BATCH` date, `PACKET_SHA256`
   and `MODE` of `publish` or `verify`. Inspect the admitted object, image,
   mounts and account scope. Release only that Job, then feed the same
   planner with `--emit-reviewed` and the exact packet digest directly to its
   sole non-TTY stdin. Never log, redirect to disk or publish the packet.
   The provider enrollment action cannot attach an input stream. Without an
   approved private operator transport, stop after the plan. Any exceptional
   access must be documented for that specific transfer.
5. Check the successful Job and verified termination report. Publishing
   reserves a new directory, uploads the manifest last and reads every member
   back in a separate session. An existing directory blocks every put. An
   interrupted write leaves a partial batch for review. Never delete or
   overwrite it to force a retry. A separate `verify` Job can read and compare
   an existing batch without writing or advancing its last-write date.
6. Record the checksum, recovery evidence and outcome privately. Clean up
   only projections and policies introduced for this operation. Keep the
   original material until an independent restore is verified. A Job receipt
   establishes byte equality at that time. A thin Git bundle still requires
   its prerequisite objects for a full restore.

The detail page counts only verified, successful uploads from the current
enrollment. There is no periodic deadline for this stream. When no qualifying
Job receipt remains, the page reports unmeasured. Retain the private receipt
even after the cluster has collected the completed Job.

## Enroll a writer

Tenant zero only, like every hetzner operation. Dry run, review, then apply the
reviewed plan:

```bash
enclii providers hetzner storage <box-id>                      # the box id and the streams
enclii providers hetzner storage-writer-apply <box-id> --stream cluster-state
enclii providers hetzner storage-writer-apply <box-id> --stream cluster-state \
  --apply --expect-plan <plan_fingerprint> --reason "..."
```

The plan says what it will create: a subaccount named `enclii-<stream>`,
labelled `managed-by=enclii` and `enclii.dev/stream=<stream>`, home directory
the stream's folder, SSH only (no Samba, no WebDAV), not reachable from outside
Hetzner's network, read-write. The apply:

1. generates the password, an ed25519 key pair (and, for pgbackrest, repo2's
   cipher passphrase) and writes them to Vault (`state=pending`) **before**
   anything is created at Hetzner, so a crash never leaves a subaccount whose
   password nobody holds;
2. creates the subaccount and waits for Hetzner's action;
3. logs in over SSH with the password, runs `install-ssh-key`, records every
   host key the box offers, and logs in again with the key alone to prove it;
4. writes `username`, `host`, `known_hosts` and `state=ready` to Vault and
   force-syncs any standing ExternalSecrets for the stream.

The reply lists the box's host-key fingerprints. Compare them with the ones
Hetzner publishes for Storage Boxes if in doubt; they are pinned from here on.

If Hetzner is still creating the subaccount when the apply's time budget runs
out, the answer is `in_progress`. Rerun the dry run: the plan is now `resume`
(the subaccount exists and Vault holds its password), and applying it finishes
steps 3 and 4. The same plan resumes a run that failed at the SSH step.

Refusals: `subaccount_limit_reached`; `subaccount_without_credential` (a
subaccount labelled for the stream exists but Vault holds no password for it:
Enclii will not reset a password it did not set, so remove that subaccount in
the Hetzner Console first); `ambiguous_subaccounts` (two labelled for one
stream). Enclii never deletes a subaccount.

Network: switchyard-api reaches the box on TCP 23
(`switchyard-api-storage-box-egress`), the writers through
`storage-box-cluster-state-egress` and `postgres-egress`.

## Cluster-state: after enrollment

Check `enclii ops jobs list storage-box-cluster-state -n data --json` for the
[configured time zone](../cli/commands/ops.md#cronjob-schedule-times) and most
recent successful run. The controller schedules the job at 03:15 local time.
The next run copies the newest dated archive (`k3s-YYYYMMDD.tar.gz`) and keeps the newest
14 on the box. It refuses to copy an archive older than yesterday, so a broken
`k3s-datastore-backup` shows up as a failed write here, not as a fresh copy of
an old file. The archive holds the k3s datastore, and with it the cluster's
Secrets, exactly as the R2 copy does.

## pgBackRest repo2: activation

Enrolling the pgbackrest writer creates the two Secrets, and nothing reads them
yet. repo2 is switched on by a separate change that puts them in the Postgres
pod (its `envFrom` and key mount), lets Postgres reach the box on port 23, has
the pgBackRest sidecar run `stanza-create` at start, and adds the
`pgbackrest-backup-repo2` CronJob. Merging that change restarts Postgres once,
through Argo; Enclii cannot restart workloads in `data` (it is not in
`ENCLII_OPS_RESTART_NAMESPACES`). **Merge it only after the writer is enrolled
and both Secrets exist**, so the one restart is also the activation.

Never put a `repo2-*` option in `pgbackrest-config.yaml`. pgBackRest treats any
`repo2-*` option as "repo2 exists", and a half-configured repo2 fails every
command, archive-push to repo1 included. Every repo2 option comes from the
Secret. `tests/scripts/test_storage_box_writers.py` guards this.

After the restart, check:

- the sidecar log shows `stanza-create` for repo2 without an error;
- `pgbackrest-check` keeps succeeding (it checks both repositories now);
- the next `pgbackrest-backup-repo2` run, or a manual one, succeeds, and the
  Storage Box page shows the pgbackrest stream `fresh`.

### When the box is unreachable

archive-push still reaches repo1 (R2) with every segment; repo2's failures make
Postgres keep the segment in `pg_wal` and retry, up to `archive-push-queue-max`
(2 GiB), past which pgBackRest stops holding WAL for the unreachable repository.
repo1 has no gap. `pgbackrest-check` fails while the box is down, so
`PgBackRestCheckNotSucceeding` pages; `PostgresWALDiskUsageHigh` warns if
`pg_wal` grows. To detach repo2 for good, revert the activation change (one
Postgres restart); deleting the Secrets is not enough, since their
ExternalSecrets would recreate them.

### Restoring from repo2

A restore from the box needs repo2's options as the Secret gives them, the key
files and `cipher_pass`, all in Vault. That is the same dependency repo1's
passphrase has today; escrowing Vault itself is the secrets-backup stream, which
has no writer yet.

## Freshness on the Storage Box page

Each writer reports its own last successful write: the CronJobs' pods carry
`enclii.dev/storage-box-stream=<stream>`, and the writer container ends by
writing a JSON report to its termination message:

```json
{"stream":"cluster-state","wrote":"k3s-20261216.tar.gz","at":"2026-12-16T03:16:02Z"}
```

A run that writes nothing reports `{"stream":"...","skipped":"not-enrolled"}`
and does not count. switchyard-api reads the newest report with a `wrote` field
among the Jobs the CronJob keeps (3 successful, 3 failed) and shows its age:
`fresh` within 26 hours, `stale` after. A writer that is enrolled but has not
reported a write yet is `unmeasured`; a stream nothing writes is `no_writer`.

## IR-6: retire the node-era keys

The box's **main** account trusts two public keys from the node era (finding 2
of RFC 0102). No Enclii writer uses the main account. Retire them once the
first writer works, meaning: a writer is enrolled and the Storage Box page
shows its stream `fresh` from a real write. That is the cluster-state writer at
the earliest, the morning after it is enrolled.

The step itself, which is **not done** and has no Enclii operation yet:

1. Read the main account's `.ssh/authorized_keys`: over SFTP as the main
   account, since the Hetzner API cannot list or change a box's keys after
   creation. Confirm it holds the two node-era keys and nothing else Enclii
   should keep.
2. Write the file back without them (empty, if they are the only entries).
   The subaccounts are unaffected: each has its own `authorized_keys` in its
   own home directory.
3. Confirm the writers still report `fresh` the next day.

Reaching the main account needs a credential Enclii does not hold. RFC 0102
section 5 option (a) is the ruled path (IR-7 allows it "only to retire node
keys"): reset the main account's password through the Hetzner API with the
write token, keep the new one in Vault, log in once over SFTP and rewrite the
file. That reset invalidates any password in use on the main account (the
runbook in internal-devops says none is), so it is an owner decision at the
time, and it would be a new, plan-guarded operation, not an edit by hand. Until
then the keys stay, and the page says so.
