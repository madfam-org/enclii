"""The deploy pipeline says "deployed" only when the pinned build answers.

Until 2026-12-23 the job that followed an image build needed a cluster
credential, printed "skipped" when it had none that worked, and passed. It also
ran before the digest was pinned, so with a credential it would have looked at
the previous image. A green main pipeline therefore said nothing about whether
the new API was running.

The contract these tests pin:

  * scripts/verify-api-rollout.sh passes only when the API reports the commit
    that was pinned, or a later one that contains it, on several reads in a
    row. Anything else, including an API that reports no commit and a history
    lookup that fails, is not a pass.
  * The job runs after the pin, only when something was pinned, and never reads
    a cluster credential.
  * The Dockerfile stamps the commit into the variable /health/public reports.

`curl`, `gh` and `sleep` are shims. Nothing here talks to a network.
"""

from __future__ import annotations

import json
import os
import re
import subprocess
from pathlib import Path

import pytest
import yaml

REPO = Path(__file__).resolve().parents[2]
SCRIPT = REPO / "scripts" / "verify-api-rollout.sh"
CI = REPO / ".github" / "workflows" / "ci.yml"
DOCKERFILE = REPO / "apps" / "switchyard-api" / "Dockerfile"
BUILDINFO = REPO / "apps" / "switchyard-api" / "internal" / "buildinfo" / "buildinfo.go"

WANT = "a" * 40
OLD = "b" * 40
NEWER = "c" * 40


def _shim(directory: Path, name: str, body: str) -> None:
    path = directory / name
    path.write_text("#!/usr/bin/env bash\n" + body)
    path.chmod(0o755)


def _run(tmp_path: Path, reads: list[str], compare: dict[str, str] | None = None, **env: str):
    """Run the script against a fixed series of /health/public bodies.

    The last body repeats. `compare` maps a commit to the status GitHub's
    compare endpoint answers for it; a commit not in it makes the lookup fail.
    """
    shims = tmp_path / "bin"
    shims.mkdir()
    for index, body in enumerate(reads):
        (tmp_path / f"read-{index}").write_text(body)
    for commit, status in (compare or {}).items():
        (tmp_path / f"compare-{commit}").write_text(status)
    _shim(
        shims,
        "curl",
        f'n=$(cat "{tmp_path}/count" 2>/dev/null || echo 0)\n'
        f'echo $((n + 1)) > "{tmp_path}/count"\n'
        f"[ $n -lt {len(reads)} ] || n={len(reads) - 1}\n"
        f'body=$(cat "{tmp_path}/read-$n")\n'
        '[ "$body" = "DOWN" ] && exit 7\n'
        'printf "%s" "$body"\n',
    )
    _shim(shims, "gh", f'f="{tmp_path}/compare-${{2##*...}}"; [ -f "$f" ] || exit 1; cat "$f"\n')
    _shim(shims, "sleep", "exit 0\n")
    return subprocess.run(
        ["bash", str(SCRIPT)],
        capture_output=True,
        text=True,
        timeout=60,
        env={
            "PATH": f"{shims}:{os.environ['PATH']}",
            "GITHUB_REPOSITORY": "madfam-org/enclii",
            "WANT_COMMIT": WANT,
            "ATTEMPTS": "8",
            "INTERVAL": "1",
            "STABLE_READS": "3",
            **env,
        },
    )


def _health(commit: str | None) -> str:
    body = {"status": "healthy", "service": "switchyard-api"}
    if commit is not None:
        body["commit"] = commit
    return json.dumps(body)


def test_passes_once_the_pinned_build_answers_steadily(tmp_path):
    result = _run(tmp_path, [_health(OLD), _health(OLD), _health(WANT)], {OLD: "behind"})
    assert result.returncode == 0, result.stdout + result.stderr
    assert f"The API runs {WANT[:8]}" in result.stdout


def test_an_old_replica_answering_in_between_restarts_the_count(tmp_path):
    reads = [_health(WANT), _health(WANT), _health(OLD), _health(WANT), _health(WANT), _health(OLD)]
    result = _run(tmp_path, reads, {OLD: "behind"})
    assert result.returncode == 1, result.stdout


@pytest.mark.parametrize(
    "body",
    [_health(OLD), _health(None), _health("not-a-sha"), "<html>502</html>", "", "DOWN"],
    ids=["old-commit", "no-commit", "junk-commit", "not-json", "empty", "unreachable"],
)
def test_anything_but_the_pinned_build_is_a_failure(tmp_path, body):
    result = _run(tmp_path, [body], {OLD: "behind"})
    assert result.returncode == 1, result.stdout
    assert "::error title=The pinned API image is not running::" in result.stdout


def test_a_later_build_that_contains_the_commit_passes(tmp_path):
    result = _run(tmp_path, [_health(NEWER)], {NEWER: "ahead"})
    assert result.returncode == 0, result.stdout + result.stderr
    assert "a later build that contains" in result.stdout


@pytest.mark.parametrize("compare", [{NEWER: "diverged"}, {}], ids=["diverged", "lookup-failed"])
def test_another_build_that_is_not_known_to_contain_it_does_not_pass(tmp_path, compare):
    assert _run(tmp_path, [_health(NEWER)], compare).returncode == 1


@pytest.mark.parametrize("want", ["", "main", "a" * 39, "A" * 40])
def test_an_unusable_commit_is_refused_before_any_read(tmp_path, want):
    result = _run(tmp_path, [_health(WANT)], WANT_COMMIT=want)
    assert result.returncode == 2
    assert not (tmp_path / "count").exists()


def test_the_api_text_is_never_printed_back(tmp_path):
    """The body is data from the network; a workflow command in it stays there."""
    result = _run(tmp_path, [_health("::add-mask::x"), "::error::injected"])
    assert result.returncode == 1
    assert "add-mask" not in result.stdout and "injected" not in result.stdout


def _job() -> dict:
    return yaml.safe_load(CI.read_text())["jobs"]["verify-deployment"]


def test_the_job_runs_after_the_pin_and_only_when_something_was_pinned():
    job = _job()
    assert job["needs"] == ["commit-digests"]
    assert "needs.commit-digests.outputs.pinned != ''" in job["if"]


def test_the_job_reads_no_secret_and_cannot_write():
    job = _job()
    assert job["permissions"] == {"contents": "read"}
    assert "secrets." not in json.dumps(job)
    assert "kubectl" not in json.dumps(job)


def test_the_job_checks_the_commit_it_built():
    step = [s for s in _job()["steps"] if "verify-api-rollout.sh" in s.get("run", "")]
    assert len(step) == 1
    assert step[0]["env"]["WANT_COMMIT"] == "${{ github.sha }}"
    assert not step[0].get("continue-on-error")


@pytest.mark.parametrize(
    ("pinned", "named"),
    [("switchyard-api", None), ("docs-site switchyard-api waybill", "docs-site waybill"), ("docs-site", "docs-site")],
)
def test_services_whose_rollout_is_not_checked_are_named(tmp_path, pinned, named):
    step = [s for s in _job()["steps"] if s.get("name", "").startswith("Name the services")]
    assert len(step) == 1
    summary = tmp_path / "summary"
    summary.touch()
    result = subprocess.run(
        ["bash", "-e", "-c", step[0]["run"]],
        capture_output=True,
        text=True,
        env={"PATH": os.environ["PATH"], "PINNED": pinned, "GITHUB_STEP_SUMMARY": str(summary)},
    )
    assert result.returncode == 0, result.stderr
    if named is None:
        assert result.stdout == "" and summary.read_text() == ""
    else:
        assert result.stdout.strip().endswith(f"not checked to be running: {named}")
        assert named in summary.read_text()


def test_the_dockerfile_stamps_the_variable_the_api_reports():
    dockerfile = DOCKERFILE.read_text()
    module = re.search(r"-X (\S+)/buildinfo\.Commit=\$\{NEXT_PUBLIC_COMMIT_SHA\}", dockerfile)
    assert module, "the Dockerfile does not stamp buildinfo.Commit"
    assert module.group(1) == "github.com/madfam-org/enclii/apps/switchyard-api/internal"
    assert re.search(r"^var Commit string$", BUILDINFO.read_text(), re.M)
    # An ARG is only visible in the stage that declares it, after its FROM.
    stage = dockerfile[: module.start()].rsplit("\nFROM ", 1)[-1]
    assert re.search(r'^ARG NEXT_PUBLIC_COMMIT_SHA=""$', stage, re.M)
    assert "NEXT_PUBLIC_COMMIT_SHA=%s" in CI.read_text()
