"""Run the shipped Sentinel script with fixture pages and real bash and jq."""

import json
import subprocess
from pathlib import Path

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[2]
MANIFEST = ROOT / "infra/k8s/production/sentinel/sentinel-cronjob.yaml"
FIRST = "/api/v1/pods?limit=50"

# Never invoke a real client. An unexpected request must also fail the test
# when a legacy pipeline in the script suppresses a nonzero exit status.
STUB = r"""
fixture() {
    if [[ -e "$1.out" ]]; then cat "$1.out"; else printf '%s' "$2"; fi
    [[ ! -e "fail-$1" ]]
}

kubectl() {
    # A stalled read must time out even when the inventory fits on one page.
    if [[ "$1" != --request-timeout=30s ]]; then
        echo missing-request-timeout >> unexpected
        return 1
    fi
    shift
    case "$*" in
        "get --raw "*)
            printf '%s\n' "$3" >> requests
            local n
            n=$(wc -l < requests)
            cat "page-$((n))" || return 1
            [[ ! -e "fail-$((n))" ]]
            ;;
        "get services -A -o json") fixture services '{"items":[]}' ;;
        "get deployments -A -o json") fixture deployments '{"items":[]}' ;;
        "get pods -A -l app=cloudflared -o json")
            fixture tunnels '{"items":[{"metadata":{"namespace":"cloudflare-tunnel","name":"ok"},"status":{"phase":"Running"}}]}' ;;
        "-n janua get deployment janua-api -o jsonpath="*|"-n enclii get deployment switchyard-api -o jsonpath="*)
            if [[ "$*" == *readyReplicas* ]]; then fixture ready 1; else fixture desired 1; fi ;;
        *) echo "$*" >> unexpected; return 1 ;;
    esac
}
"""


def page(items=(), token=None):
    metadata = {} if token is None else {"continue": token}
    return json.dumps({"kind": "PodList", "metadata": metadata, "items": items})


def audit(tmp_path, *pages):
    (tmp_path / "requests").touch()  # A failed first read precedes the pod scan.
    for index, response in enumerate(pages, 1):
        (tmp_path / f"page-{index}").write_text(response)
    (config,) = (
        d for d in yaml.safe_load_all(MANIFEST.read_text()) if d["kind"] == "ConfigMap"
    )
    script = config["data"]["infra-audit.sh"]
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
    return result, (tmp_path / "requests").read_text().splitlines()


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
    (tmp_path / "fail-2").touch()
    result, calls = audit(tmp_path, page(token="more"), page())
    assert len(calls) == 2
    assert result.returncode != 0
    assert "Incomplete pod inventory" in result.stderr
    assert "AUDIT COMPLETE" not in result.stdout


def assert_incomplete(tmp_path):
    result, _ = audit(tmp_path, page())
    assert result.returncode != 0
    assert "Incomplete" in result.stderr
    assert "AUDIT COMPLETE" not in result.stdout
    assert "STATUS:" not in result.stdout


@pytest.mark.parametrize(
    "read", ["services", "deployments", "tunnels", "desired", "ready"]
)
def test_failed_reads_abort_even_with_valid_output(tmp_path, read):
    (tmp_path / f"fail-{read}").touch()
    assert_incomplete(tmp_path)


@pytest.mark.parametrize(
    "read, response",
    [
        ("services", ""),
        ("services", '{"items":[]}\n{"items":[]}'),
        ("services", '{"items":[null]}'),
        ("services", '{"items":[],"metadata":{"continue":"more"}}'),
        ("deployments", '{"items":null}'),
        ("deployments", '{"items":['),
        ("tunnels", '{"kind":"Status"}'),
        ("desired", ""),
        ("desired", "invalid"),
        ("ready", "invalid"),
    ],
)
def test_unreadable_response_has_no_verdict(tmp_path, read, response):
    (tmp_path / f"{read}.out").write_text(response)
    assert_incomplete(tmp_path)


def test_empty_and_nonmatching_lists_are_successful_reads(tmp_path):
    (tmp_path / "services.out").write_text('{"items":[{"spec":{"type":"ClusterIP"}}]}')
    result, _ = audit(tmp_path, page())
    assert result.returncode == 0
    assert "STATUS: PASS" in result.stdout


def test_successful_read_with_a_match_still_reports_the_violation(tmp_path):
    service = {"spec": {"type": "NodePort", "ports": [{"port": 5432}]}}
    (tmp_path / "services.out").write_text(json.dumps({"items": [service]}))
    result, _ = audit(tmp_path, page())
    assert result.returncode == 1
    assert "STATUS: FAIL - 1 violation(s)" in result.stdout


def test_no_tunnel_or_ready_replicas_remain_real_violations(tmp_path):
    (tmp_path / "tunnels.out").write_text('{"items":[]}')
    (tmp_path / "ready.out").write_text("")
    result, _ = audit(tmp_path, page())
    assert result.returncode == 1
    assert "STATUS: FAIL - 3 violation(s)" in result.stdout
    assert "AUDIT COMPLETE" in result.stdout


@pytest.mark.parametrize("failure", [False, True])
def test_five_line_display_limit_does_not_hide_a_failed_read(tmp_path, failure):
    env = [{"name": "REDIS_URL", "value": "localhost:6379"}] * 6
    template = {"spec": {"containers": [{"env": env}]}}
    item = {"spec": {"template": template}}
    (tmp_path / "deployments.out").write_text(json.dumps({"items": [item]}))
    if failure:
        (tmp_path / "fail-deployments").touch()
        assert_incomplete(tmp_path)
    else:
        result, _ = audit(tmp_path, page())
        assert result.returncode == 1
        assert "STATUS: FAIL - 1 violation(s)" in result.stdout
        assert result.stdout.count("localhost:6379") == 5
