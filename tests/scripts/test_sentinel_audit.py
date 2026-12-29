"""Run the shipped Sentinel script with fixture pages and real bash and jq."""

import json
import subprocess
from pathlib import Path

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[2]
MANIFEST = ROOT / "infra/k8s/production/sentinel/sentinel-cronjob.yaml"
FIRST = "/api/v1/pods?limit=50"
SERVICES = "/api/v1/services?limit=50"
DEPLOYMENTS = "/apis/apps/v1/deployments?limit=50"
TUNNELS = FIRST + "&labelSelector=app%3Dcloudflared"
APPROVED = {
    "metadata": {"namespace": "cloudflare-tunnel", "name": "ok"},
    "status": {"phase": "Running"},
}

# Never invoke a real client. An unexpected request must also fail the test
# when a legacy pipeline in the script suppresses a nonzero exit status.
STUB = r"""
jq() {
    if [[ -e fail-jq ]]; then
        cat > /dev/null
        echo "private local error" >&2
        return 3
    fi
    command jq "$@"
}

kubectl() {
    # A direct call would bypass the deadline.
    echo "$*" >> unexpected
    return 1
}

timeout() {
    if [[ $# != 7 || "$1" != -k || "$2" != 5s || "$3" != 30s ||
          "$4" != kubectl || "$5" != get || "$6" != --raw ]]; then
        echo "$*" >> unexpected
        return 1
    fi
    if [[ -e fail-timeout ]]; then return 125; fi
    # CI runs the real deadline tool around the fixture executable. The
    # same routing checks run on developer systems without GNU coreutils.
    if type -P timeout >/dev/null; then
        command timeout "$1" "$2" "$3" ./kubectl "$5" "$6" "$7"
    else
        ./kubectl "$5" "$6" "$7"
    fi
}
"""

CLIENT = r"""#!/bin/bash
if [[ $# != 3 || "$1" != get || "$2" != --raw ]]; then
    echo "$*" >> unexpected
    exit 1
fi
case "$3" in
    "/api/v1/pods?limit=50"|"/api/v1/pods?limit=50&continue="*) resource=pods ;;
    "/api/v1/services?limit=50"*) resource=services ;;
    "/apis/apps/v1/deployments?limit=50"*) resource=deployments ;;
    "/api/v1/pods?limit=50&labelSelector=app%3Dcloudflared"*) resource=tunnels ;;
    "/apis/apps/v1/namespaces/janua/deployments/janua-api") resource=janua ;;
    "/apis/apps/v1/namespaces/enclii/deployments/switchyard-api") resource=switchyard ;;
    *) echo "$*" >> unexpected; exit 1 ;;
esac
printf '%s\n' "$3" >> "$resource.requests"
n=$(wc -l < "$resource.requests")
if (( n > 1 )); then resource="$resource-$((n))"; fi
if [[ -e "$resource.stderr" ]]; then
    cat "$resource.stderr" >&2 || exit 88
fi
cat "$resource.out" || exit 1
if [[ -e "expire-$resource" ]]; then
    echo "private: $3" >&2
    exit 124
fi
if [[ -e "fail-$resource" ]]; then
    if [[ -e "$resource.stderr" ]]; then exit 1; fi
    echo "private client error: $3" >&2
    exit 19
fi
"""


def page(items=(), token=None, *, kind="PodList", version=None):
    metadata = {} if token is None else {"continue": token}
    version = version or ("apps/v1" if kind == "DeploymentList" else "v1")
    return json.dumps(
        {"apiVersion": version, "kind": kind, "metadata": metadata, "items": items}
    )


def deployment(desired=1, ready=1):
    return json.dumps(
        {
            "apiVersion": "apps/v1",
            "kind": "Deployment",
            "metadata": {},
            "spec": {"replicas": desired},
            "status": {} if ready is None else {"readyReplicas": ready},
        }
    )


def audit(tmp_path, *pages):
    (tmp_path / "pods.requests").touch()  # A failed first read precedes the pod scan.
    defaults = {
        "services": page(kind="ServiceList"),
        "tunnels": page([APPROVED]),
        "janua": deployment(),
        "switchyard": deployment(),
        "deployments": page(kind="DeploymentList"),
    }
    for name, response in defaults.items():
        path = tmp_path / f"{name}.out"
        if not path.exists():
            path.write_text(response)
    for index, response in enumerate(pages, 1):
        name = "pods" if index == 1 else f"pods-{index}"
        (tmp_path / f"{name}.out").write_text(response)
    (config,) = (
        d for d in yaml.safe_load_all(MANIFEST.read_text()) if d["kind"] == "ConfigMap"
    )
    script = config["data"]["infra-audit.sh"]
    client = tmp_path / "kubectl"
    client.write_text(CLIENT)
    client.chmod(0o700)
    result = subprocess.run(
        ["bash", "-s"],
        cwd=tmp_path,
        input=STUB + script,
        text=True,
        capture_output=True,
        check=False,
        timeout=30,
    )
    assert not (tmp_path / "unexpected").exists()
    return result, (tmp_path / "pods.requests").read_text().splitlines()


def test_one_snapshot_at_scale(tmp_path):
    # Include a page without matches, an empty intermediate page, and a
    # finding on the last page. Only the continuation field ends the scan.
    pods = [
        {"metadata": {"name": f"worker-{i}", "namespace": "demo"}} for i in range(900)
    ]
    pods[0]["status"] = {
        "containerStatuses": [
            {"state": {"running": {}}},
            {"state": {"waiting": {"reason": "CrashLoopBackOff"}}},
        ]
    }
    pods[-1]["spec"] = {"containers": [{}, {"ports": [{"hostPort": 8080}]}]}
    pages = [page([], "a+/=")]
    for i in range(0, len(pods), 50):
        end = i + 50
        pages.append(page(pods[i:end], str(end) if end < len(pods) else None))
    result, calls = audit(tmp_path, *pages)
    assert calls == [FIRST, FIRST + "&continue=a%2B%2F%3D"] + [
        FIRST + f"&continue={i}" for i in range(50, 900, 50)
    ]
    assert result.returncode == 1
    assert "2 violation(s)" in result.stdout
    assert "demo/worker-0" in result.stdout
    assert "demo/worker-899" in result.stdout
    assert result.stdout.count("demo/worker-") == 2


def test_clean_snapshot(tmp_path):
    result, calls = audit(tmp_path, page([{"status": {}}], "more"), page([]))
    assert calls == [FIRST, FIRST + "&continue=more"]
    assert result.returncode == 0, result.stderr
    assert "STATUS: PASS" in result.stdout


@pytest.mark.parametrize(
    "response",
    [
        "",
        "not JSON",
        '{"kind":"Status","code":410}',
        '{"kind":"PodList","metadata":{}}',
        page(token="more"),
        page(token=123),
        page() + page(),
    ],
)
def test_incomplete_or_repeated_page_cannot_pass(tmp_path, response):
    result, calls = audit(tmp_path, page(token="more"), response)
    assert calls == [FIRST, FIRST + "&continue=more"]
    assert result.returncode != 0
    assert "Incomplete pod inventory" in result.stderr
    assert "AUDIT COMPLETE" not in result.stdout


def test_nonzero_client_exit_even_after_valid_output(tmp_path):
    (tmp_path / "fail-pods-2").touch()
    result, calls = audit(tmp_path, page(token="more"), page())
    assert len(calls) == 2
    assert result.returncode != 0
    assert "Incomplete pod inventory" in result.stderr
    assert "phase=client-read code=19 page=2" in result.stderr
    assert "AUDIT COMPLETE" not in result.stdout


def assert_incomplete(tmp_path):
    result, _ = audit(tmp_path, page())
    assert result.returncode != 0
    assert "Incomplete" in result.stderr
    assert "AUDIT COMPLETE" not in result.stdout
    assert "STATUS:" not in result.stdout
    assert "private" not in result.stderr + result.stdout
    return result


def test_deadline_wins_even_if_the_response_looked_complete(tmp_path):
    (tmp_path / "expire-services").touch()
    result = assert_incomplete(tmp_path)
    assert result.stderr.splitlines() == [
        "   ERROR: client class=timeout",
        "   ERROR: Incomplete service inventory, audit aborted (phase=client-read code=124 page=1)",
    ]
    assert not (tmp_path / "pods.requests").read_text()


def test_broken_deadline_tool_aborts_locally(tmp_path):
    (tmp_path / "fail-timeout").touch()
    result = assert_incomplete(tmp_path)
    assert "phase=local-tool code=125 page=1" in result.stderr
    assert "client class=" not in result.stderr
    assert not (tmp_path / "services.requests").exists()


@pytest.mark.parametrize(
    "read", ["services", "deployments", "tunnels", "janua", "switchyard"]
)
def test_failed_reads_abort_even_with_valid_output(tmp_path, read):
    (tmp_path / f"fail-{read}").touch()
    result = assert_incomplete(tmp_path)
    assert "client class=unknown" in result.stderr
    assert "phase=client-read code=19 page=1" in result.stderr


@pytest.mark.parametrize(
    "message, category",
    [
        ("Error from server (Forbidden): private", "forbidden"),
        ("warning: private\nYou must be logged in to the server", "unauthenticated"),
        ("error loading config file: private", "client-config"),
        ("private: permission denied", "permission-denied"),
        ("Error from server (TooManyRequests): private", "throttled"),
        ("private: context deadline exceeded", "timeout"),
        ("private: x509: certificate has expired", "tls"),
        ("private: no such host", "name-resolution"),
        ("private?timeout=30s: connection refused", "refused"),
        ("private: no route to host", "unreachable"),
        ("Error from server (NotFound): private", "not-found"),
        ("Error from server (ServiceUnavailable): private", "server"),
        ("private: client class=untrusted\nphase=injected", "unknown"),
        ("", "unknown"),
    ],
)
def test_failed_client_only_emits_fixed_class_and_status(tmp_path, message, category):
    (tmp_path / "services.out").write_text("")
    (tmp_path / "services.stderr").write_text(message)
    (tmp_path / "fail-services").touch()
    result = assert_incomplete(tmp_path)
    assert result.stderr.splitlines() == [
        f"   ERROR: client class={category}",
        "   ERROR: Incomplete service inventory, audit aborted (phase=client-read code=1 page=1)",
    ]


@pytest.mark.parametrize("marker_first", [True, False])
def test_client_classification_bounds_and_drains_an_unbroken_line(tmp_path, marker_first):
    marker = "Error from server (Forbidden): private"
    # More than a pipe buffer. Closing the reader early would make the stub
    # return 88. A match only beyond the first 4 KiB must stay unknown.
    tail = "x" * (512 * 1024)
    message = marker + tail if marker_first else "x" * 4096 + marker + tail
    (tmp_path / "services.stderr").write_text(message)
    (tmp_path / "fail-services").touch()
    result = assert_incomplete(tmp_path)
    category = "forbidden" if marker_first else "unknown"
    assert f"client class={category}" in result.stderr
    assert "phase=client-read code=1 page=1" in result.stderr
    assert len(result.stderr) < 200


def test_client_failure_with_truncated_page_preserves_status_and_page(tmp_path):
    (tmp_path / "services.out").write_text(page(token="private", kind="ServiceList"))
    (tmp_path / "services-2.out").write_text('{"kind":')
    (tmp_path / "services-2.stderr").write_text("private: TLS handshake timeout")
    (tmp_path / "fail-services-2").touch()
    result = assert_incomplete(tmp_path)
    assert "client class=timeout" in result.stderr
    assert "phase=client-read code=1 page=2" in result.stderr


def test_client_warnings_do_not_change_success_or_emit_a_class(tmp_path):
    (tmp_path / "services.stderr").write_text("private: warning about a timeout")
    result, _ = audit(tmp_path, page())
    assert result.returncode == 0
    assert result.stderr == ""
    assert "private" not in result.stdout


def test_local_tool_failure_reports_only_phase_code_and_page(tmp_path):
    (tmp_path / "fail-jq").touch()
    result = assert_incomplete(tmp_path)
    assert result.stderr.strip() == (
        "ERROR: Incomplete service inventory, audit aborted (phase=local-tool code=3 page=1)"
    )


@pytest.mark.parametrize(
    "read, response",
    [
        ("services", ""),
        ("services", page(kind="ServiceList") * 2),
        ("services", page([None], kind="ServiceList")),
        ("services", page(kind="ServiceList", version="apps/v1")),
        ("services", page(kind="ServiceList", token=123)),
        ("deployments", page(kind="DeploymentList", items=None)),
        ("deployments", page(kind="DeploymentList", version="v1")),
        ("deployments", page(kind="ServiceList")),
        ("deployments", '{"items":['),
        ("tunnels", '{"kind":"Status"}'),
        ("janua", deployment(desired=None)),
        ("janua", deployment(desired="invalid")),
        ("switchyard", deployment(ready="invalid")),
        ("switchyard", deployment(ready=False)),
    ],
)
def test_unreadable_response_has_no_verdict(tmp_path, read, response):
    (tmp_path / f"{read}.out").write_text(response)
    result = assert_incomplete(tmp_path)
    assert "phase=bad-page" in result.stderr
    assert "client class=" not in result.stderr


def test_empty_and_nonmatching_lists_are_successful_reads(tmp_path):
    (tmp_path / "services.out").write_text(
        page([{"spec": {"type": "ClusterIP"}}], kind="ServiceList")
    )
    result, _ = audit(tmp_path, page())
    assert result.returncode == 0
    assert "STATUS: PASS" in result.stdout


def test_successful_read_with_a_match_still_reports_the_violation(tmp_path):
    service = {"spec": {"type": "NodePort", "ports": [{"port": 5432}]}}
    (tmp_path / "services.out").write_text(page(token="a+/=", kind="ServiceList"))
    (tmp_path / "services-2.out").write_text(page([service], kind="ServiceList"))
    result, _ = audit(tmp_path, page())
    assert (tmp_path / "services.requests").read_text().splitlines() == [
        SERVICES, SERVICES + "&continue=a%2B%2F%3D"
    ]
    assert result.returncode == 1
    assert "STATUS: FAIL - 1 violation(s)" in result.stdout


def test_repeated_service_cursor_discards_partial_results(tmp_path):
    service = {"spec": {"type": "LoadBalancer", "ports": [{"port": 6379}]}}
    response = page([service], token="private", kind="ServiceList")
    (tmp_path / "services.out").write_text(response)
    (tmp_path / "services-2.out").write_text(response)
    result = assert_incomplete(tmp_path)
    assert "phase=bad-page code=1 page=2" in result.stderr
    assert "VIOLATION" not in result.stdout


def test_tunnel_selector_is_preserved_across_pages(tmp_path):
    (tmp_path / "tunnels.out").write_text(page([APPROVED], token="more"))
    other = {"metadata": {"namespace": "other", "name": "bad"}}
    (tmp_path / "tunnels-2.out").write_text(page([other]))
    result, _ = audit(tmp_path, page())
    assert (tmp_path / "tunnels.requests").read_text().splitlines() == [
        TUNNELS, TUNNELS + "&continue=more"
    ]
    assert result.returncode == 1
    assert "STATUS: FAIL - 1 violation(s)" in result.stdout
    assert "cloudflared pod outside" in result.stdout


def test_no_tunnel_or_ready_replicas_remain_real_violations(tmp_path):
    (tmp_path / "tunnels.out").write_text(page())
    for name in ("janua", "switchyard"):
        (tmp_path / f"{name}.out").write_text(deployment(ready=None))
    result, _ = audit(tmp_path, page())
    assert result.returncode == 1
    assert "STATUS: FAIL - 3 violation(s)" in result.stdout
    assert "AUDIT COMPLETE" in result.stdout


@pytest.mark.parametrize("failure", [False, True])
def test_five_line_display_limit_does_not_hide_a_failed_read(tmp_path, failure):
    env = [{"name": "REDIS_URL", "value": "private@localhost:6379"}] * 6
    template = {"spec": {"containers": [{"env": env}]}}
    item = {"spec": {"template": template}}
    (tmp_path / "deployments.out").write_text(
        page([item], token="private+", kind="DeploymentList")
    )
    (tmp_path / "deployments-2.out").write_text(page([item], kind="DeploymentList"))
    if failure:
        (tmp_path / "fail-deployments-2").touch()
        result = assert_incomplete(tmp_path)
        assert "phase=client-read code=19 page=2" in result.stderr
        assert "Redis endpoint (redacted)" not in result.stdout
    else:
        result, _ = audit(tmp_path, page())
        assert result.returncode == 1
        assert "STATUS: FAIL - 1 violation(s)" in result.stdout
        assert result.stdout.count("Redis endpoint (redacted)") == 5
    assert (tmp_path / "deployments.requests").read_text().splitlines() == [
        DEPLOYMENTS, DEPLOYMENTS + "&continue=private%2B"
    ]
    assert "private" not in result.stdout + result.stderr
    assert "localhost:6379" not in result.stdout + result.stderr
