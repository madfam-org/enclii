# Restore Drill Log

> [!IMPORTANT]
> MADFAM-ENCLII-FIRST-LEGACY-RAW v1: This document contains legacy raw infrastructure command examples.
> Routine production operations must use Enclii web, API, or CLI. Treat raw
> `kubectl`, `helm`, SSH, provider CLI/API, `docker exec`, and direct container
> access as platform bootstrap or documented break-glass only, and record any
> missing Enclii adapter gap.


**Owner:** Platform Team
**Cadence:** Monthly (1st of each month, 5 AM UTC)
**Last Updated:** 2026-12-22

> **Boundary checkpoint (2026-09-24, platform on-call):** Public-safe runbook:
> drill procedure and pass/fail semantics only, no node identity, secrets or
> tenant data. Private operational detail stays in `internal-devops`; see
> [`docs/PUBLIC_REPO_BOUNDARY.md`](../PUBLIC_REPO_BOUNDARY.md).

---

## Purpose

Track monthly backup restoration test results to ensure database backups are valid and the restore procedure works end-to-end. A passing drill confirms that:

1. R2 backups are intact and downloadable
2. The SQL dump restores without errors into a temporary database
3. All expected tables are present after restoration
4. The cleanup step drops the temporary database without side effects

Restore drills are **non-destructive**: they never connect to the production server. Each drill restores into an ephemeral cluster (a throwaway `initdb` for the logical drill, a side-channel PVC for the pgBackRest drill) that is discarded when the Job ends.

---

## Procedure

### Automated (K8s CronJob)

The CronJob `postgres-restore-drill` in the `data` namespace runs automatically on the 1st of each month at 5 AM UTC. Results appear in job logs.

```bash
# View the most recent drill result
kubectl logs -n data job/postgres-restore-drill

# View CronJob status
kubectl get cronjob postgres-restore-drill -n data
```

**Manifest:** [`infra/k8s/production/backup/restore-drill-cronjob.yaml`](../../infra/k8s/production/backup/restore-drill-cronjob.yaml)

### Manual

Start a one-off Job from the CronJob (there is exactly one drill definition),
wait for it and print its logs:

```bash
./scripts/backup-restore-drill.sh
```

**Script:** [`scripts/backup-restore-drill.sh`](../../scripts/backup-restore-drill.sh)

The one-shot Job manifests (`postgres-restore-drill.yaml`) were removed on
2026-09-24: they had drifted from the CronJob and could not fail.

---

## Drill Steps (what the job does)

The drill restores into an ephemeral Postgres inside its own pod and never
connects to the production server. Every validation below is a hard
failure: a drill that restores nothing, or restores a stale dump, exits
non-zero.

| Step | Action | Validation (fails the drill) |
|------|--------|------------------------------|
| 1/5 | Find the newest dated backup in R2 (`s3://enclii-backups/postgres/<YYYYMMDD_HHMMSS>.sql.gz`; the rolling `latest.sql.gz` copy is never chosen, it carries no timestamp to age the dump by) | A dated backup exists and is at most `MAX_DUMP_AGE_HOURS` (48) old |
| 2/5 | Download it to the pod | Download completes |
| 3/5 | `initdb` an ephemeral cluster and restore the pg_dumpall | The dump declares at least `MIN_DATABASES` (5) databases. Decompression, the restore client and diagnostic checks succeed. No fatal diagnostic or SQL `ERROR` outside `RESTORE_ERROR_ALLOWLIST` is accepted. |
| 4/5 | Validate | All catalog queries complete successfully. Every declared database exists and the total reaches `MIN_USER_TABLES` (500) user tables. |
| 5/5 | Stop the ephemeral cluster | Always runs (trap) |

Its signal is the CronJob's last successful run
(`kube_cronjob_status_last_successful_time`), alerted by
`RestoreDrillNeverSucceeded` and `RestoreDrillOverdue` in
`infra/k8s/production/monitoring/prometheus.yaml`.

The pgBackRest point-in-time drill
([`postgres-pgbackrest-restore-drill.yaml`](../../infra/k8s/platform-infra/postgres-pgbackrest-restore-drill.yaml))
is stricter still: it restores the latest backup plus all archived WAL,
starts the restored cluster with archiving off, waits for it to finish the
replay and promote, and fails unless no WAL fetch failed on the way, it holds
at least 5 databases and 500 user tables, and its last replayed transaction is
at most 30 minutes older than the drill start. It reaches R2 through its own
egress policy (`pgbackrest-restore-drill-egress` in
[`data-network-policies.yaml`](../../infra/k8s/policies/data-network-policies.yaml)),
which allows DNS, 80 and 443 only. It restores into a 12Gi scratch claim
(8Gi until #791, 2026-10-17: the data had outgrown it) and prints that
volume's real fill after the restore; Longhorn's `actualSize` for the claim is
a high-water mark, not the fill. It reads the repository with the same
pgBackRest version that writes it (2.59.1 since #785, enforced by
`tests/scripts/test_pgbackrest_version_parity.py`). Run it on demand with
`enclii ops jobs trigger pgbackrest-restore-drill -n data --api-endpoint https://api.enclii.dev --apply --reason "<why>"`.

---

## Results

| Date | Backup Source | Tables Restored | Duration | Pass/Fail | Operator | Notes |
|------|---------------|-----------------|----------|-----------|----------|-------|
| 2026-05-30 | R2 latest pg_dumpall (`backup-verify-ga-0529-2046`) | 1135 | ~64s | **PASS** | platform-ops | Ephemeral postgres restore; 59 projects in `enclii` DB. `postgres-restore-drill` CronJob fixed (initContainer + ephemeral cluster; prior single-DB restore incompatible with pg_dumpall). |
| 2026-10-01 | pgBackRest `main`: newest backup + archived WAL (`pgbackrest-restore-drill`) | none | ~20m (exit 1) | **FAIL** | cron | First scheduled run after #627. The container log was gone before anyone read it, so the exact line is unknown. Two defects, each enough to fail every run: no egress policy (DNS and R2 refused under `default-deny-egress`), and `pg_ctl -w` returning when the replay starts (`hot_standby=off`), so the next query was refused. Both fixed in #705, with a test; next: an on-demand run. |
| 2026-10-21 | pgBackRest `main`: set `20261018-000013F_20261021-000006D` (10-18 full + 10-21 diff) + archived WAL (`pgbackrest-restore-drill`) | 1790 (47 databases) | 1512s | **PASS** | on-demand (owner go), `enclii ops jobs trigger … --apply`, operation `op_1792574619475843700` | First pass of this drill, on demand after #705 and #791. 695 WAL segments replayed; last replayed transaction 2026-10-21 09:48:25Z, written during the drill (`replay_age=-1458s`). `RESTORE CLEANUP PASSED: server_stopped=true scratch_empty=true`. Four databases warn of a collation version mismatch (created under glibc 2.41, the image provides 2.36). The drill uses the production image, so production has the same mismatch: their text indexes need `REINDEX` and `ALTER DATABASE … REFRESH COLLATION VERSION`. |
| 2026-12-22 | `20261222_020001.sql.gz` | 2043 (48 databases) | 216s | **PASS** | on-demand (owner go), `enclii ops jobs trigger postgres-restore-drill … --apply` | First pass of the logical drill since 2026-11-01, and the first run since #1013 (streamed download). Compressed dump 1.2G, 6h old. Restored cluster 8.7G, over the 8Gi `temp-data` limit: it most likely passed because it ended before the kubelet acted on the overrun. Limits raised: `temp-data` to 16Gi, and the download volume from 2Gi to 8Gi. |
| _template_ | `YYYYMMDD_HHMMSS.sql.gz` | _N_ | _Xm Ys_ | PASS/FAIL | _initials_ | _any observations_ |

> **Instructions:** After each drill (automated or manual), add a row to the table above with the results from the job log output. The job prints the backup filename, table count, and timestamps.

---

## Interpreting Results

### PASS

The log ends with:

```
=== RESTORE DRILL PASSED ===
  Backup: YYYYMMDD_HHMMSS.sql.gz
  Databases: N
  Tables: N
  Duration: Ns
```

Record the backup filename, table count, and elapsed time in the results table.

### FAIL

Common failure modes:

| Failure | Log Message | Action |
|---------|-------------|--------|
| No backups in R2 | `FAIL: No backups found in s3://enclii-backups/postgres/` | Check daily backup CronJob (`postgres-backup`). Verify R2 credentials in `r2-backup-credentials` secret. |
| Download error | AWS CLI errors | Verify `r2-backup-credentials` secret has valid keys. Check R2 bucket exists. |
| Stale dump | `FAIL: newest dump is Nh old` | The daily `postgres-backup` CronJob has stopped producing dumps. Fix that first. |
| Unexpected key name | `FAIL: unexpected backup name '<key>'` | The download step only selects `<YYYYMMDD_HHMMSS>.sql.gz` keys, so this means `postgres-backup` changed its key format. Change the key filter in the download step and the name check in the restore step together; `tests/scripts/test_restore_drill_backup_selection.py` pins the pairing. |
| Interrupted restore | `FAIL: dump decompression or psql failed` | A reader or client exited unsuccessfully. An interrupted import can leave enough tables to pass the inventory checks. |
| Unverified diagnostics | `FAIL: cannot verify restore diagnostics` | Check for a fatal diagnostic, an unreadable error file or an invalid filter. |
| Restore error | `FAIL: restore raised SQL errors outside the allowlist` | The log lists the first 40 errors. Widen `RESTORE_ERROR_ALLOWLIST` only with evidence that an error is benign. |
| Catalog query failure | `cannot check declared database`, `cannot list restored databases` or `cannot query restored database` | A catalog read failed. Discard any partial counts. |
| Missing databases or tables | `FAIL: N declared databases are missing` / `FAIL: only N user tables restored` | The dump is incomplete. Check the daily backup job logs for dump errors. |
| Pod killed before a verdict | Job `DeadlineExceeded`, or pod evicted for ephemeral storage | The instance outgrew the drill. Raise `activeDeadlineSeconds` or the `temp-data` sizeLimit, using the sizes the last passing run printed. |

#### pgBackRest drill (`pgbackrest-restore-drill`)

Every failure prints the restored server's log tail and then, as its last
line, `RESTORE DRILL FAILED: <why>`. That tail is also the pod's termination
message, so it is still readable after the container log is gone:
`enclii ops pods diagnose -n data --json --api-endpoint https://api.enclii.dev`,
field `containers[].state.message` of the `drill` container.

| Failure | Log Message | Action |
|---------|-------------|--------|
| R2 unreachable | `restored cluster did not start`, with `could not locate required checkpoint record` and a pgBackRest `ERROR` (for example `unable to get address`) above it; or `pgbackrest info failed` / `pgbackrest restore failed` | Check that `pgbackrest-restore-drill-egress` is synced (Argo app `network-policies`) and that `pgbackrest-r2-credentials` is ready. |
| WAL fetch failed during the replay | `archive-get failed N time(s) during WAL replay` | PostgreSQL treats a failed fetch as the end of the archive and promotes early, so the data may be old. Read the `ERROR` lines in the log tail (network, TLS, decrypt). |
| Replay stopped short | `restored data is Ns old (> 1800s): WAL chain incomplete` | WAL archiving is behind or broken. Check the `PostgresWALArchive*` alerts and `enclii db wal-status`. |
| Server died during the replay | `restored cluster stopped during WAL replay` | The PostgreSQL `FATAL`/`PANIC` is in the log tail above the FAIL line. |
| Too slow | `WAL replay still running after 6600s` | More WAL than the drill's budget. Raise `DRILL_DEADLINE_SECONDS` together with `activeDeadlineSeconds`, keeping the first below the second. |

---

## Monthly Cadence Reminder

The automated CronJob handles scheduling, but operators should:

1. **By the 2nd of each month:** Check the CronJob completed successfully
   ```bash
   kubectl get cronjob postgres-restore-drill -n data
   kubectl get jobs -n data -l app=postgres-restore-drill --sort-by=.metadata.creationTimestamp
   ```

2. **Log the result:** Add a row to the Results table above

3. **Escalate failures:** If the drill fails, open an incident and follow the [Database Recovery Runbook](./DATABASE_RECOVERY.md)

---

## Related Documents

- [Database Recovery Runbook](./DATABASE_RECOVERY.md)
- [Disaster Recovery Runbook](./DISASTER_RECOVERY.md)
- Daily backup CronJob: [`infra/k8s/production/backup/postgres-backup.yaml`](../../infra/k8s/production/backup/postgres-backup.yaml)
- Backup secrets template: [`infra/k8s/production/backup/backup-secrets.yaml.template`](../../infra/k8s/production/backup/backup-secrets.yaml.template)
