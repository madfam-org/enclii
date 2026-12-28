"""The logical drill must select a dated dump and complete its restore.

Why this file exists
--------------------
`postgres-backup` uploads every daily dump twice into the same R2 prefix:
first as `<YYYYMMDD_HHMMSS>.sql.gz`, then straight afterwards as the rolling
`latest.sql.gz`. The drill's download init container took "the newest object"
with `aws s3 ls | sort | tail -1`; every listing line starts with the upload
time, so the rolling copy always won. The `restore-drill` container derives the
dump's age from the stamp in the key name and rejects any name that is not
`<YYYYMMDD_HHMMSS>.sql.gz`, so a monthly run that picked `latest.sql.gz` failed
seconds after the download.

The tests run the container scripts from the manifest against a stub `aws`
and a synthetic database client. Nothing here talks to R2 or to a cluster.
"""

from __future__ import annotations

import os
import re
import shutil
import subprocess
import textwrap
from pathlib import Path

import pytest
import yaml

REPO_ROOT = Path(__file__).resolve().parents[2]
MANIFEST = REPO_ROOT / "infra/k8s/production/backup/restore-drill-cronjob.yaml"

# Stub aws CLI. `s3 ls` serves the listing and `s3api get-object` records
# the selected object before simulating a full, interrupted or empty body.
FAKE_AWS = """\
#!/bin/bash
set -uo pipefail
case "$1 $2" in
  "s3 ls")
    cat "$FIXTURE_DIR/listing.txt"; exit 0 ;;
  "s3api get-object")
    if [ "$#" -ne 9 ] || [ "$3" != --bucket ] || [ "$5" != --key ] || [ "$7" != --endpoint-url ]; then
      echo "fake-aws: unexpected GetObject arguments" >&2
      exit 1
    fi
    printf '%s\n' "s3://$4/$6" >> "$FIXTURE_DIR/get.log"
    case "$FIXTURE_GET_RESULT" in
      interrupted) printf 'partial' > "$9"; exit 12 ;;
      empty) : > "$9"; exit 0 ;;
      complete) printf 'dump' > "$9"; exit 0 ;;
    esac ;;
esac
echo "fake-aws: unhandled call: $*" >&2
exit 1
"""

# `aws s3 ls` prints "<date> <time> <size right-aligned to 10> <key>", one
# line per object, keys in alphabetical order. The drill's `sort` therefore
# ordered by upload time, and latest.sql.gz (uploaded straight after the dated
# dump) was always the newest object.
ROLLING_COPY_NEWEST = textwrap.dedent(
    """\
    2026-10-05 01:03:31  419100000 20261005_010011.sql.gz
    2026-10-06 01:03:29  419200000 20261006_010009.sql.gz
    2026-10-07 01:03:34  419430400 20261007_010012.sql.gz
    2026-10-07 01:03:52  419430400 latest.sql.gz
    """
)

# A stray hand-uploaded object and a sub-prefix marker must not be picked
# either, even though the stray is the newest object in the listing.
STRAYS_NEWEST = textwrap.dedent(
    """\
                               PRE archive/
    2026-10-05 01:03:31  419100000 20261005_010011.sql.gz
    2026-10-06 01:03:29  419200000 20261006_010009.sql.gz
    2026-10-07 01:03:34  419430400 20261007_010012.sql.gz
    2026-10-07 01:03:52  419430400 latest.sql.gz
    2026-10-07 02:10:00     123456 manual-test.sql.gz
    """
)


def _pod_spec() -> dict:
    docs = [d for d in yaml.safe_load_all(MANIFEST.read_text()) if d]
    cron = next(
        d
        for d in docs
        if d.get("kind") == "CronJob" and d["metadata"]["name"] == "postgres-restore-drill"
    )
    return cron["spec"]["jobTemplate"]["spec"]["template"]["spec"]


def _init_command() -> list[str]:
    init = next(c for c in _pod_spec()["initContainers"] if c["name"] == "download-backup")
    return init["command"]


def _run_init(
    tmp_path: Path, listing: str, get_result: str = "complete"
) -> tuple[subprocess.CompletedProcess, Path, Path]:
    """Run the init container's script; return (process, fixture dir, /shared dir)."""
    fixture = tmp_path / "fixture"
    shared = tmp_path / "shared"
    bindir = tmp_path / "bin"
    for d in (fixture, shared, bindir):
        d.mkdir()
    (fixture / "listing.txt").write_text(listing)
    aws = bindir / "aws"
    aws.write_text(FAKE_AWS)
    aws.chmod(0o755)

    command = _init_command()
    # The pod mounts its scratch volume at /shared; point it at a temp dir.
    script = command[-1].replace("/shared", str(shared))
    env = {
        "PATH": f"{bindir}{os.pathsep}{os.environ['PATH']}",
        "FIXTURE_DIR": str(fixture),
        "FIXTURE_GET_RESULT": get_result,
        "R2_ACCOUNT_ID": "test-account",
        "R2_BUCKET": "enclii-backups",
        "HOME": str(tmp_path),
    }
    # Same argv shape as the pod: bash -euo pipefail -c <script>.
    proc = subprocess.run(
        [shutil.which("bash") or command[0], *command[1:-1], script],
        env=env,
        check=False,
        capture_output=True,
        text=True,
        timeout=60,
    )
    return proc, fixture, shared


def _name_gate() -> re.Pattern:
    """The key-name gate the restore-drill container applies to the download."""
    restore = next(c for c in _pod_spec()["containers"] if c["name"] == "restore-drill")
    match = re.search(r'\[\[ "\$\{STAMP\}" =~ (\S+) \]\]', restore["command"][-1])
    assert match, "restore-drill no longer gates on the backup key name; update this test"
    return re.compile(match.group(1))


@pytest.mark.parametrize(
    "listing, expected",
    [
        pytest.param(ROLLING_COPY_NEWEST, "20261007_010012.sql.gz", id="rolling-copy-is-newest-object"),
        pytest.param(STRAYS_NEWEST, "20261007_010012.sql.gz", id="strays-and-prefix-markers-ignored"),
    ],
)
def test_picks_newest_dated_dump(tmp_path: Path, listing: str, expected: str) -> None:
    proc, fixture, shared = _run_init(tmp_path, listing)

    assert proc.returncode == 0, proc.stdout + proc.stderr
    assert (fixture / "get.log").read_text().splitlines() == [
        f"s3://enclii-backups/postgres/{expected}"
    ]
    assert (shared / "backup.sql.gz").read_bytes() == b"dump"
    assert (shared / "backup-name.txt").read_text().strip() == expected

    # The pick must pass the restore-drill container's own name gate, and the
    # rolling copy must not: that mismatch is what failed the drill.
    gate = _name_gate()
    assert gate.match(expected.split(".")[0])
    assert not gate.match("latest")


def test_only_rolling_copy_fails_with_a_message(tmp_path: Path) -> None:
    """No dated dump at all: fail on the explicit message, download nothing.

    Under `set -o pipefail` a filter that exits 1 on "no match" would abort the
    script before it reaches the FAIL line, leaving a bare non-zero exit.
    """
    proc, fixture, shared = _run_init(
        tmp_path, "2026-10-07 01:03:52  419430400 latest.sql.gz\n"
    )

    assert proc.returncode == 1, proc.stdout + proc.stderr
    assert "FAIL: No backups found" in proc.stdout
    assert not (fixture / "get.log").exists()
    assert not (shared / "backup-name.txt").exists()


@pytest.mark.parametrize(
    "get_result, expected_code, expected_body",
    [("interrupted", 12, b"partial"), ("empty", 1, b"")],
)
def test_unusable_download_never_publishes_the_backup_name(
    tmp_path: Path, get_result: str, expected_code: int, expected_body: bytes
) -> None:
    proc, fixture, shared = _run_init(tmp_path, ROLLING_COPY_NEWEST, get_result)
    assert proc.returncode == expected_code, proc.stdout + proc.stderr
    assert len((fixture / "get.log").read_text().splitlines()) == 1
    assert (shared / "backup.sql.gz").read_bytes() == expected_body
    assert not (shared / "backup-name.txt").exists()
    assert "Downloaded:" not in proc.stdout
    if get_result == "empty":
        assert "FAIL: Downloaded backup is empty" in proc.stdout


# Return enough rows to pass the inventory thresholds, even when the client
# exits unsuccessfully after sending its output. No database engine is used.
FAKE_RESTORE = r"""
date() { echo 1735689600; }
initdb() { :; }
pg_ctl() {
    case " $* " in
        *" start "*) : > started ;;
        *" stop "*) : > stopped ;;
        *) return 80 ;;
    esac
}
gunzip() {
    for i in 1 2 3 4 5; do echo "CREATE DATABASE db$i WITH TEMPLATE template0;"; done
    if [[ "$CASE" == stream && -f started ]]; then return 1; fi
}
psql() {
    case "$*" in
        *" -q")
            cat >/dev/null
            case "$CASE" in
                client) return 2 ;;
                sql) echo 'ERROR:  unexpected statement' >&2 ;;
                fatal) echo 'FATAL:  connection lost' >&2 ;;
                panic) echo 'psql:stdin:2: PANIC:  restore aborted' >&2 ;;
                clean|bad_filter) ;;
                *) echo 'ERROR:  role "postgres" already exists' >&2 ;;
            esac ;;
        *"SELECT count(*) FROM pg_database"*)
            if [[ "$CASE" == missing ]]; then echo 0; else echo 1; fi
            if [[ "$CASE" == existence ]]; then return 2; fi ;;
        *"SELECT datname FROM pg_database"*)
            echo db1
            if [[ "$CASE" == listing ]]; then return 2; fi
            printf '%s\n' db2 db3 db4 db5 ;;
        *"SELECT count(*) FROM pg_class"*)
            case "$*" in
                *" -d db1 "*) if [[ "$CASE" == too_few ]]; then echo 499; else echo 500; fi ;;
                *) echo 0 ;;
            esac
            if [[ "$CASE" == tables ]]; then return 2; fi ;;
        *) return 81 ;;
    esac
}
"""


@pytest.mark.parametrize(
    "case, failure",
    [
        ("clean", None),
        ("bootstrap", None),
        ("stream", "dump decompression or psql failed"),
        ("client", "dump decompression or psql failed"),
        ("sql", "restore raised SQL errors outside the allowlist"),
        ("fatal", "cannot verify restore diagnostics"),
        ("panic", "cannot verify restore diagnostics"),
        ("bad_filter", "cannot verify restore diagnostics"),
        ("existence", "cannot check declared database db1"),
        ("listing", "cannot list restored databases"),
        ("tables", "cannot query restored database db1"),
        ("missing", "5 declared databases are missing"),
        ("too_few", "only 499 user tables restored"),
    ],
)
def test_only_a_complete_restore_can_pass(tmp_path: Path, case: str, failure: str | None) -> None:
    restore = next(c for c in _pod_spec()["containers"] if c["name"] == "restore-drill")
    command = restore["command"]
    script = command[-1].replace("/shared/", "./").replace("/tmp/", "./")
    (tmp_path / "backup-name.txt").write_text("20250101_000000.sql.gz\n")
    env = {item["name"]: item["value"] for item in restore["env"] if "value" in item}
    env.update(PATH="/usr/bin:/bin", PGDATA=".", CASE=case)
    if case == "bad_filter":
        env["RESTORE_ERROR_ALLOWLIST"] = "["
    proc = subprocess.run(
        [*command[:-1], FAKE_RESTORE + script],
        cwd=tmp_path,
        env=env,
        check=False,
        capture_output=True,
        text=True,
        timeout=10,
    )
    assert (tmp_path / "stopped").exists(), proc.stdout + proc.stderr
    passed = failure is None
    assert (proc.returncode == 0) == passed, proc.stdout + proc.stderr
    assert ("RESTORE DRILL PASSED" in proc.stdout) == passed
    if failure:
        assert f"FAIL: {failure}" in proc.stderr
