"""Exercise the actual Sentinel script against a synthetic, offline API."""

import json
from pathlib import Path
import shlex
import shutil
import subprocess
from urllib.parse import quote

import pytest
import yaml


ROOT = Path(__file__).resolve().parents[2]
MANIFEST = ROOT / "infra/k8s/production/sentinel/sentinel-cronjob.yaml"
SCRIPT = next(
    doc["data"]["infra-audit.sh"]
    for doc in yaml.safe_load_all(MANIFEST.read_text())
    if doc["kind"] == "ConfigMap"
)
SERVICES = "/api/v1/services?limit=25"
PODS = "/api/v1/pods?limit=25"
TUNNELS = PODS + "&labelSelector=app%3Dcloudflared"
DEPLOYMENTS = "/apis/apps/v1/deployments?limit=25"
TOKEN = "cursor+/=%:"
MORE = "&continue=" + quote(TOKEN, safe="")


def page(kind, *items, token="", version="105"):
    metadata = {"resourceVersion": version}
    if token:
        metadata["continue"] = token
    return json.dumps({"kind": kind + "List", "metadata": metadata, "items": items})


def item(name, namespace="example", **fields):
    return {"metadata": {"name": name, "namespace": namespace}, **fields}


@pytest.fixture
def pages():
    tunnel = item("agent", "cloudflare-tunnel", status={"phase": "Running"})
    return {
        SERVICES: page("Service"),
        PODS: page("Pod", item("worker"), token=TOKEN),
        PODS + MORE: page("Pod", item("last")),
        # A filtered API page can have no matches but still have a continuation.
        TUNNELS: page("Pod", token=TOKEN),
        TUNNELS + MORE: page("Pod", tunnel),
        DEPLOYMENTS: page("Deployment"),
    }


def run_audit(tmp_path, pages, *, readiness="1", fail=None):
    # Only the fixture client and the script's standard tools exist on PATH.
    for tool in ("jq", "date", "grep"):
        (tmp_path / tool).symlink_to(shutil.which(tool))
    client = tmp_path / "kubectl"
    cases = []
    for url, payload in pages.items():
        status = 1 if fail == url else 0
        cases.append(
            f"{shlex.quote(url)}) printf '%s' {shlex.quote(payload)}; exit {status} ;;"
        )
    client.write_text(
        """#!/bin/bash
set -eu
if [ "$1" = -n ]; then
    [[ "$*" == *" get deployment "* ]] || exit 90
    [[ "$READY" == error ]] && exit 93
    [[ "$*" == *readyReplicas* ]] && { printf '%s' "$READY"; exit 0; }
    echo 1
    exit 0
fi
[[ "$1" == get && "$2" == --raw && "$4" == --request-timeout=30s ]] || exit 91
case "$3" in
"""
        + "\n".join(cases)
        + "\n*) exit 92 ;;\nesac\n"
    )
    client.chmod(0o700)
    return subprocess.run(
        ["/bin/bash", "-c", SCRIPT],
        capture_output=True,
        text=True,
        timeout=10,
        env={"PATH": str(tmp_path), "READY": readiness},
    )


def test_empty_page_and_opaque_continuation(tmp_path, pages):
    result = run_audit(tmp_path, pages)
    assert result.returncode == 0, result.stdout + result.stderr
    assert "AUDIT COMPLETE" in result.stdout
    assert "STATUS: PASS" in result.stdout


def test_last_page_findings_still_count_once_per_check(tmp_path, pages):
    pages[SERVICES] = page("Service", token=TOKEN)
    pages[SERVICES + MORE] = page(
        "Service", item("db", spec={"type": "NodePort", "ports": [{"port": 5432}]})
    )
    waiting = {"state": {"waiting": {"reason": "CrashLoopBackOff"}}}
    ports = {"ports": [{"hostPort": 1234}]}
    pages[PODS + MORE] = page(
        "Pod",
        *[
            item(
                name,
                spec={"containers": [ports]},
                status={"containerStatuses": [waiting]},
            )
            for name in ("first-match", "last-match")
        ],
    )
    pages[TUNNELS + MORE] = page("Pod", item("unapproved", status={"phase": "Running"}))
    pages[DEPLOYMENTS] = page("Deployment", token=TOKEN)
    container = {"env": [{"name": "REDIS_URL", "value": "localhost:6379"}]}
    pages[DEPLOYMENTS + MORE] = page(
        "Deployment",
        item("cache", spec={"template": {"spec": {"containers": [container]}}}),
    )
    result = run_audit(tmp_path, pages, readiness="0")
    assert result.returncode == 1
    assert "AUDIT COMPLETE" in result.stdout
    assert "STATUS: FAIL - 7 violation(s)" in result.stdout
    assert result.stdout.count("example/last-match") == 2


@pytest.mark.parametrize(
    "problem",
    [
        "api",
        "truncated",
        "empty",
        "wrong_kind",
        "missing_items",
        "duplicate_token",
        "changed_version",
        "malformed_token",
        "extra_document",
        "oversize",
        "unfinished",
        "deployment",
        "deployment_error",
        "after_five",
        "bad_item",
        "missing_version",
        "cycle",
        "no_services",
        "no_tunnels",
    ],
)
def test_partial_inventory_is_never_a_verdict(tmp_path, pages, problem):
    fail = None
    ready = "1"
    if problem == "api":
        fail = PODS + MORE  # An unsuccessful client can still produce valid JSON.
    elif problem == "deployment":
        ready = "invalid"
    elif problem == "deployment_error":
        ready = "error"
    elif problem == "cycle":
        pages[PODS + MORE] = page("Pod", token="other")
        pages[PODS + "&continue=other"] = page("Pod", token=TOKEN)
    elif problem in ("no_services", "no_tunnels"):
        fail = SERVICES if problem == "no_services" else TUNNELS
    elif problem == "after_five":
        container = {"env": [{"name": "REDIS_URL", "value": "localhost:6379"}] * 6}
        pages[DEPLOYMENTS] = page(
            "Deployment",
            item("cache", spec={"template": {"spec": {"containers": [container]}}}),
            token=TOKEN,
        )
        pages[DEPLOYMENTS + MORE] = page("Deployment")
        fail = DEPLOYMENTS + MORE
    else:
        bad = {
            "truncated": "{",
            "bad_item": page("Pod", None),
            "missing_version": page("Pod", version=""),
            "empty": "",
            "wrong_kind": page("Service"),
            "missing_items": '{"kind":"PodList","metadata":{"resourceVersion":"105"}}',
            "duplicate_token": page("Pod", token=TOKEN),
            "changed_version": page("Pod", version="106"),
            "malformed_token": page("Pod", token=3),
            "extra_document": page("Pod") + "\n" + page("Pod"),
            "oversize": page("Pod", *[item("worker")] * 26),
            "unfinished": page("Pod").replace('"105"', '"105","remainingItemCount":1'),
        }
        pages[PODS + MORE] = bad[problem]
    result = run_audit(tmp_path, pages, readiness=ready, fail=fail)
    assert result.returncode == 2
    assert "AUDIT INCOMPLETE" in result.stderr
    assert "AUDIT COMPLETE" not in result.stdout
    assert "STATUS:" not in result.stdout
    assert TOKEN not in result.stdout + result.stderr
    assert MORE not in result.stdout + result.stderr
