"""Tests for the on-demand reachability check (reach.py).

The check exists so Enclii's post-write tunnel-route canary can ask "does this
backend answer?" from cloudflared's namespace instead of its own. Two things
matter most and are pinned here:

* a caller that is not verified, for any reason, never gets a dial;
* every answer that is not a completed check says `"checked": false`, so the
  canary can never read "could not check" as "checked and fine".
"""

from __future__ import annotations

import json
import socket
from typing import Any

import pytest
import requests
from prometheus_client import CollectorRegistry

import probe as probe_mod
import reach
from reach import (
    CallerVerdict,
    ReachRequest,
    ReachResult,
    ReachService,
    TokenReviewer,
    check_reach,
    parse_reach_request,
)

SWITCHYARD = "system:serviceaccount:enclii:switchyard-api"


# ---------------------------------------------------------------------------
# parse_reach_request
# ---------------------------------------------------------------------------


def _body(**fields: Any) -> bytes:
    base: dict[str, Any] = {"namespace": "ceq", "service": "ceq-api", "port": 80}
    base.update(fields)
    return json.dumps(base).encode()


def test_parse_builds_the_url_switchyard_writes():
    req = parse_reach_request(_body())
    assert req == ReachRequest(namespace="ceq", service="ceq-api", port=80)
    # Byte-identical to tunnelRouteServiceURL in domain_tunnel_routes.go.
    assert req.url == "http://ceq-api.ceq.svc.cluster.local:80"


@pytest.mark.parametrize(
    "raw",
    [
        b"not json",
        b"[1, 2]",
        _body(namespace="Ceq"),
        _body(namespace="ceq.svc.cluster.local"),
        _body(namespace="a" * 64),
        _body(namespace=""),
        _body(namespace=None),
        _body(service="1ceq"),
        _body(service="ceq-api:80/admin"),
        _body(service="evil.example.com"),
        _body(port=0),
        _body(port=65536),
        _body(port="80"),
        _body(port=True),
        _body(port=80.5),
    ],
)
def test_parse_refuses_anything_that_is_not_a_service_coordinate(raw):
    with pytest.raises(ValueError):
        parse_reach_request(raw)


# ---------------------------------------------------------------------------
# check_reach
# ---------------------------------------------------------------------------


class _Resp:
    def __init__(self, status: int) -> None:
        self.status_code = status
        self.closed = False

    def close(self) -> None:
        self.closed = True


def _no_sleep(_: float) -> None:
    return None


@pytest.mark.parametrize("status", [200, 301, 401, 404, 500, 503])
def test_any_http_response_is_reachable(status):
    # A 404 from `/` proves a listener; reading the status instead is how a
    # good rule whose backend 404s on `/` gets withdrawn.
    resp = _Resp(status)
    result = check_reach(ReachRequest("ceq", "ceq-api", 80), get=lambda *a, **k: resp, sleep=_no_sleep)
    assert result.reachable is True
    assert result.status == status
    assert result.attempts == 1
    assert resp.closed


def test_transport_failure_on_every_attempt_is_unreachable():
    calls: list[str] = []

    def refused(url, **_):
        calls.append(url)
        raise requests.ConnectionError("connection refused")

    result = check_reach(ReachRequest("ceq", "ceq-api", 80), attempts=2, get=refused, sleep=_no_sleep)
    assert result.reachable is False
    assert result.status is None
    assert "ConnectionError" in (result.error or "")
    assert result.attempts == 2
    assert calls == ["http://ceq-api.ceq.svc.cluster.local:80/"] * 2


def test_a_retry_that_answers_is_reachable():
    answers: list[Any] = [requests.Timeout("slow"), _Resp(404)]

    def flaky(url, **_):
        item = answers.pop(0)
        if isinstance(item, Exception):
            raise item
        return item

    result = check_reach(ReachRequest("ceq", "ceq-api", 80), attempts=2, get=flaky, sleep=_no_sleep)
    assert result.reachable is True
    assert result.attempts == 2


def test_the_dial_uses_no_proxy_and_follows_no_redirect():
    seen: dict[str, Any] = {}

    def capture(url, **kwargs):
        seen.update(kwargs, url=url)
        return _Resp(302)

    check_reach(ReachRequest("asset-shells", "asset-shells", 80), timeout=1.5, get=capture, sleep=_no_sleep)
    assert seen["url"] == "http://asset-shells.asset-shells.svc.cluster.local:80/"
    assert seen["proxies"] == {"http": "", "https": ""}
    assert seen["allow_redirects"] is False
    assert seen["timeout"] == 1.5


# ---------------------------------------------------------------------------
# TokenReviewer
# ---------------------------------------------------------------------------


class _JSONResp:
    def __init__(self, status: int, payload: Any) -> None:
        self.status_code = status
        self._payload = payload

    def json(self) -> Any:
        if isinstance(self._payload, Exception):
            raise self._payload
        return self._payload


class _Session:
    def __init__(self, response: Any) -> None:
        self.response = response
        self.calls: list[dict[str, Any]] = []

    def post(self, url, **kwargs):
        self.calls.append({"url": url, **kwargs})
        if isinstance(self.response, Exception):
            raise self.response
        return self.response


def _reviewer(tmp_path, response: Any, *, token: str | None = "own-token") -> tuple[TokenReviewer, _Session]:
    token_path = tmp_path / "token"
    if token is not None:
        token_path.write_text(token)
    session = _Session(response)
    reviewer = TokenReviewer(
        audience="cloudflared-probe",
        allowed_subjects=frozenset({SWITCHYARD}),
        api_host="10.43.0.1",
        api_port="443",
        token_path=str(token_path),
        ca_path=str(tmp_path / "absent-ca.crt"),
        session=session,
    )
    return reviewer, session


def _review_status(username: str = SWITCHYARD, audiences=("cloudflared-probe",), authenticated=True):
    return {
        "status": {
            "authenticated": authenticated,
            "user": {"username": username},
            "audiences": list(audiences),
        }
    }


def test_review_allows_the_listed_subject_and_sends_the_audience(tmp_path):
    reviewer, session = _reviewer(tmp_path, _JSONResp(201, _review_status()))
    verdict = reviewer.review("caller-token")
    assert verdict == CallerVerdict(verified=True, allowed=True, subject=SWITCHYARD)

    call = session.calls[0]
    assert call["url"] == "https://10.43.0.1:443/apis/authentication.k8s.io/v1/tokenreviews"
    assert call["json"]["spec"] == {"token": "caller-token", "audiences": ["cloudflared-probe"]}
    assert call["headers"]["Authorization"] == "Bearer own-token"
    assert call["verify"] is True  # never disabled


def test_review_refuses_a_subject_that_is_not_listed(tmp_path):
    other = "system:serviceaccount:ceq:default"
    reviewer, _ = _reviewer(tmp_path, _JSONResp(201, _review_status(username=other)))
    verdict = reviewer.review("t")
    assert verdict.verified and not verdict.allowed
    assert verdict.subject == other


def test_review_refuses_an_unauthenticated_token(tmp_path):
    reviewer, _ = _reviewer(tmp_path, _JSONResp(201, _review_status(authenticated=False)))
    verdict = reviewer.review("t")
    assert verdict.verified and not verdict.allowed and verdict.subject is None


def test_review_refuses_a_token_without_the_audience_echo(tmp_path):
    reviewer, _ = _reviewer(tmp_path, _JSONResp(201, _review_status(audiences=())))
    verdict = reviewer.review("t")
    assert verdict.verified and not verdict.allowed


@pytest.mark.parametrize(
    "response",
    [
        requests.ConnectionError("api down"),
        _JSONResp(403, {"kind": "Status"}),
        _JSONResp(500, {}),
        _JSONResp(201, ValueError("not json")),
        _JSONResp(201, {"status": "weird"}),
    ],
)
def test_review_that_does_not_complete_is_unverified_not_allowed(tmp_path, response):
    reviewer, _ = _reviewer(tmp_path, response)
    verdict = reviewer.review("t")
    assert verdict.verified is False
    assert verdict.allowed is False


def test_review_without_own_credentials_is_unverified(tmp_path):
    reviewer, session = _reviewer(tmp_path, _JSONResp(201, _review_status()), token=None)
    assert reviewer.review("t").verified is False
    assert session.calls == []

    no_host = TokenReviewer(audience="a", allowed_subjects=frozenset({SWITCHYARD}), api_host="")
    assert no_host.review("t").verified is False


# ---------------------------------------------------------------------------
# ReachService.handle
# ---------------------------------------------------------------------------


class _StubReviewer:
    def __init__(self, verdict: CallerVerdict) -> None:
        self.verdict = verdict
        self.tokens: list[str] = []

    def review(self, token: str) -> CallerVerdict:
        self.tokens.append(token)
        return self.verdict


class _StubCheck:
    def __init__(self, result: ReachResult) -> None:
        self.result = result
        self.requests: list[ReachRequest] = []

    def __call__(self, request: ReachRequest, **_: Any) -> ReachResult:
        self.requests.append(request)
        return self.result


ALLOWED = CallerVerdict(verified=True, allowed=True, subject=SWITCHYARD)
REACHABLE = ReachResult(reachable=True, status=404, error=None, attempts=1, latency_seconds=0.01)
UNREACHABLE = ReachResult(
    reachable=False, status=None, error="ConnectionError: refused", attempts=2, latency_seconds=0.3
)


def _service(verdict: CallerVerdict = ALLOWED, result: ReachResult = REACHABLE, **kwargs: Any):
    registry = CollectorRegistry()
    check = _StubCheck(result)
    service = ReachService(
        reviewer=_StubReviewer(verdict),  # type: ignore[arg-type]
        vantage="cloudflare-tunnel",
        registry=registry,
        check=check,
        **kwargs,
    )
    return service, check, registry


def _count(registry: CollectorRegistry, result: str) -> float:
    return registry.get_sample_value("cloudflared_probe_reach_checks_total", {"result": result}) or 0.0


def test_a_reachable_backend_is_a_completed_check():
    service, check, registry = _service()
    answer = service.handle("POST", "/v1/reach", "Bearer tok", _body())
    assert answer.status == 200
    assert answer.body == {
        "checked": True,
        "reachable": True,
        "status": 404,
        "error": None,
        "url": "http://ceq-api.ceq.svc.cluster.local:80",
        "attempts": 1,
        "latency_ms": 10.0,
        "vantage": "cloudflare-tunnel",
    }
    assert check.requests == [ReachRequest("ceq", "ceq-api", 80)]
    assert service.reviewer.tokens == ["tok"]
    assert _count(registry, "reachable") == 1


def test_an_unreachable_backend_is_a_completed_check_that_says_so():
    service, _, registry = _service(result=UNREACHABLE)
    answer = service.handle("POST", "/v1/reach", "Bearer tok", _body())
    assert answer.status == 200
    assert answer.body["checked"] is True
    assert answer.body["reachable"] is False
    assert "refused" in answer.body["error"]
    assert _count(registry, "unreachable") == 1


@pytest.mark.parametrize(
    "verdict, status, result",
    [
        (CallerVerdict(verified=False, allowed=False, error="api down"), 503, "auth_unavailable"),
        (CallerVerdict(verified=True, allowed=False, subject=None), 401, "unauthenticated"),
        (CallerVerdict(verified=True, allowed=False, subject="system:serviceaccount:x:y"), 403, "forbidden"),
    ],
)
def test_a_caller_that_is_not_verified_and_allowed_never_gets_a_dial(verdict, status, result):
    service, check, registry = _service(verdict=verdict)
    answer = service.handle("POST", "/v1/reach", "Bearer tok", _body())
    assert answer.status == status
    assert answer.body["checked"] is False
    assert check.requests == []
    assert _count(registry, result) == 1


@pytest.mark.parametrize("authorization", [None, "", "Bearer", "Bearer   ", "Basic dXNlcjpwYXNz", "tok"])
def test_no_bearer_token_is_refused_before_any_review(authorization):
    service, check, _ = _service()
    answer = service.handle("POST", "/v1/reach", authorization, _body())
    assert answer.status == 401
    assert answer.body["checked"] is False
    assert service.reviewer.tokens == []
    assert check.requests == []


def test_a_malformed_body_from_an_allowed_caller_is_400_and_not_dialled():
    service, check, _ = _service()
    answer = service.handle("POST", "/v1/reach", "Bearer tok", _body(service="evil.example.com"))
    assert answer.status == 400
    assert answer.body["checked"] is False
    assert check.requests == []


def test_wrong_path_method_and_size_are_refused():
    service, check, _ = _service()
    assert service.handle("POST", "/v1/other", "Bearer tok", _body()).status == 404
    assert service.handle("GET", "/v1/reach", "Bearer tok", b"").status == 405
    assert service.handle("POST", "/v1/reach", "Bearer tok", None).status == 413
    assert check.requests == []


def test_too_many_checks_in_flight_is_429_not_a_dial():
    service, check, registry = _service(max_concurrent=1)
    assert service._slots.acquire(blocking=False)  # one check already running
    try:
        answer = service.handle("POST", "/v1/reach", "Bearer tok", _body())
    finally:
        service._slots.release()
    assert answer.status == 429
    assert answer.body["checked"] is False
    assert check.requests == []
    assert _count(registry, "busy") == 1


# ---------------------------------------------------------------------------
# Over a real socket
# ---------------------------------------------------------------------------


def _free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def test_the_server_answers_json_over_http():
    service, check, _ = _service(result=UNREACHABLE)
    server = reach.start_reach_server(service, _free_port(), host="127.0.0.1")
    base = f"http://127.0.0.1:{server.server_address[1]}"
    try:
        resp = requests.post(
            base + "/v1/reach",
            json={"namespace": "asset-shells", "service": "asset-shells-web", "port": 80},
            headers={"Authorization": "Bearer tok"},
            timeout=5,
        )
        assert resp.status_code == 200
        assert resp.headers["Content-Type"] == "application/json"
        assert resp.json()["reachable"] is False
        assert check.requests == [ReachRequest("asset-shells", "asset-shells-web", 80)]

        oversized = requests.post(
            base + "/v1/reach",
            data=b"x" * (reach.MAX_BODY_BYTES + 1),
            headers={"Authorization": "Bearer tok", "Content-Type": "application/json"},
            timeout=5,
        )
        assert oversized.status_code == 413
        assert oversized.json()["checked"] is False

        unauthenticated = requests.post(base + "/v1/reach", json={}, timeout=5)
        assert unauthenticated.status_code == 401
    finally:
        server.shutdown()
        server.server_close()


# ---------------------------------------------------------------------------
# probe.start_on_demand_checks
# ---------------------------------------------------------------------------


def test_on_demand_checks_are_off_without_a_port(monkeypatch):
    monkeypatch.delenv("CHECK_PORT", raising=False)
    assert probe_mod.start_on_demand_checks(CollectorRegistry()) is None
    monkeypatch.setenv("CHECK_PORT", "0")
    assert probe_mod.start_on_demand_checks(CollectorRegistry()) is None


def test_on_demand_checks_refuse_to_start_without_an_allow_list(monkeypatch, caplog):
    monkeypatch.setenv("CHECK_PORT", str(_free_port()))
    monkeypatch.setenv("CHECK_ALLOWED_SUBJECTS", " , ")
    with caplog.at_level("ERROR"):
        assert probe_mod.start_on_demand_checks(CollectorRegistry()) is None
    assert "refusing to serve unauthenticated checks" in caplog.text


def test_on_demand_checks_refuse_a_non_numeric_port(monkeypatch):
    monkeypatch.setenv("CHECK_PORT", "reach")
    monkeypatch.setenv("CHECK_ALLOWED_SUBJECTS", SWITCHYARD)
    assert probe_mod.start_on_demand_checks(CollectorRegistry()) is None


def test_on_demand_checks_start_with_an_allow_list(monkeypatch):
    monkeypatch.setenv("CHECK_PORT", str(_free_port()))
    monkeypatch.setenv("CHECK_ALLOWED_SUBJECTS", f"{SWITCHYARD}, ")
    monkeypatch.delenv("KUBERNETES_SERVICE_HOST", raising=False)
    server = probe_mod.start_on_demand_checks(CollectorRegistry())
    assert server is not None
    try:
        # No API server here, so every caller is unverifiable: 503, not a dial.
        resp = requests.post(
            f"http://127.0.0.1:{server.server_address[1]}/v1/reach",
            json={"namespace": "ceq", "service": "ceq-api", "port": 80},
            headers={"Authorization": "Bearer tok"},
            timeout=5,
        )
        assert resp.status_code == 503
        assert resp.json()["checked"] is False
    finally:
        server.shutdown()
        server.server_close()
