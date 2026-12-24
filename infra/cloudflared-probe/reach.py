"""On-demand reachability check, asked for by Enclii's control plane.

WHY THIS EXISTS
---------------
After switchyard-api writes a tunnel ingress rule it probes the backend and
withdraws the rule if nothing answers (the post-write canary,
apps/switchyard-api/internal/api/domain_tunnel_backend.go). That probe used to
dial from switchyard's own pod, in namespace `enclii`. Tenants with a
`default-deny` that admit only `cloudflare-tunnel` (ceq and asset-shells on
2026-12-07) refuse that dial, so the canary withdrew rules that cloudflared
itself could have used: failure mode 3 of this probe's README, seen from the
other side. This module lets the canary ask the question from here, where the
network identity is cloudflared's and the answer is therefore cloudflared's.

CONTRACT
--------
    POST /v1/reach
    Authorization: Bearer <ServiceAccount token, audience CHECK_TOKEN_AUDIENCE>
    {"namespace": "ceq", "service": "ceq-api", "port": 80}

    200  {"checked": true, "reachable": <bool>, "status": <int|null>,
          "error": <str|null>, "url": "...", "attempts": <int>,
          "latency_ms": <float>, "vantage": "<this pod's namespace>"}
    400  malformed request             401  no token, or the token is not valid
    403  valid token, caller not allowed
    404  unknown path                  405  wrong method
    413  body too large                429  too many checks in flight
    503  the caller could not be verified (TokenReview did not complete)

Every non-200 answer carries `"checked": false`. The caller must treat any of
them as "could not check", which is never "checked and fine".

What counts as reachable matches the canary: ANY HTTP response from the backend
(a 404 or a 500 still proves a listener spoke HTTP); only a transport failure
(DNS, refused, reset, timeout) is unreachable. The dialed URL is always
`http://<service>.<namespace>.svc.cluster.local:<port>/`, built from validated
names, so a caller cannot make this fetch an arbitrary URL.

WHO MAY ASK
-----------
Only callers whose token passes a Kubernetes TokenReview for this audience and
whose username is in CHECK_ALLOWED_SUBJECTS (in production, switchyard-api's
ServiceAccount). Without an allow-list the server does not start: an
unauthenticated "dial any Service from cloudflared's namespace" endpoint would
widen every tenant's NetworkPolicy to anyone who can reach this pod.
"""

from __future__ import annotations

import json
import logging
import re
import threading
import time
from dataclasses import dataclass
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Callable

import requests
from prometheus_client import CollectorRegistry, Counter

LOG = logging.getLogger("cloudflared-probe.reach")

REACH_PATH = "/v1/reach"

# Matches the canary's own budget (two attempts at 2s, 250ms apart): a backend
# whose endpoints are converging in the second after a write gets one retry,
# not a poll loop.
DEFAULT_REACH_TIMEOUT_SECONDS = 2.0
DEFAULT_REACH_ATTEMPTS = 2
DEFAULT_REACH_RETRY_DELAY_SECONDS = 0.25
# Checks only happen when a rule is written, which in steady state is close to
# never; four in flight is generous and bounds what a flood can cost.
DEFAULT_MAX_CONCURRENT_CHECKS = 4
MAX_BODY_BYTES = 4096
# A slow client must not hold a handler thread for long.
HANDLER_SOCKET_TIMEOUT_SECONDS = 15

DEFAULT_TOKEN_AUDIENCE = "cloudflared-probe"

SA_DIR = "/var/run/secrets/kubernetes.io/serviceaccount"

# Kubernetes name rules: a Service name is a DNS-1035 label (starts with a
# letter), a namespace a DNS-1123 label. Anything else cannot name a Service,
# so it is refused before any dial.
_SERVICE_NAME = re.compile(r"^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$")
_NAMESPACE_NAME = re.compile(r"^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$")


# ---------------------------------------------------------------------------
# Request parsing
# ---------------------------------------------------------------------------


@dataclass(frozen=True)
class ReachRequest:
    namespace: str
    service: str
    port: int

    @property
    def url(self) -> str:
        """The backend URL exactly as switchyard writes it into the rule."""
        return f"http://{self.service}.{self.namespace}.svc.cluster.local:{self.port}"


def parse_reach_request(raw: bytes) -> ReachRequest:
    """Validate a request body. Raises ValueError with a caller-safe message."""
    try:
        data = json.loads(raw.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise ValueError(f"body is not JSON: {exc}") from exc
    if not isinstance(data, dict):
        raise ValueError("body must be a JSON object")

    namespace = data.get("namespace")
    service = data.get("service")
    port = data.get("port")

    if not isinstance(namespace, str) or not _NAMESPACE_NAME.match(namespace):
        raise ValueError("namespace must be a Kubernetes namespace name")
    if not isinstance(service, str) or not _SERVICE_NAME.match(service):
        raise ValueError("service must be a Kubernetes Service name")
    # bool is an int in Python; `true` is not a port.
    if isinstance(port, bool) or not isinstance(port, int) or not 1 <= port <= 65535:
        raise ValueError("port must be an integer from 1 to 65535")
    return ReachRequest(namespace=namespace, service=service, port=port)


# ---------------------------------------------------------------------------
# The dial
# ---------------------------------------------------------------------------


@dataclass(frozen=True)
class ReachResult:
    reachable: bool
    status: int | None
    error: str | None
    attempts: int
    latency_seconds: float


def check_reach(
    request: ReachRequest,
    *,
    timeout: float = DEFAULT_REACH_TIMEOUT_SECONDS,
    attempts: int = DEFAULT_REACH_ATTEMPTS,
    retry_delay: float = DEFAULT_REACH_RETRY_DELAY_SECONDS,
    get: Callable[..., Any] = requests.get,
    sleep: Callable[[float], None] = time.sleep,
) -> ReachResult:
    """GET the backend's `/` from this pod. Any HTTP response is reachable."""
    attempts = max(1, attempts)
    last_error: str | None = None
    start = time.monotonic()
    for attempt in range(1, attempts + 1):
        if attempt > 1:
            sleep(retry_delay)
        try:
            # No proxy: the in-cluster path is the one under test. No
            # redirects: the first response already answers the question.
            # stream=True: the body is of no interest, only that one came.
            resp = get(
                request.url + "/",
                timeout=timeout,
                allow_redirects=False,
                proxies={"http": "", "https": ""},
                stream=True,
            )
        except requests.RequestException as exc:
            last_error = f"{type(exc).__name__}: {exc}"
            continue
        try:
            status = int(resp.status_code)
        finally:
            close = getattr(resp, "close", None)
            if callable(close):
                close()
        return ReachResult(
            reachable=True,
            status=status,
            error=None,
            attempts=attempt,
            latency_seconds=time.monotonic() - start,
        )
    return ReachResult(
        reachable=False,
        status=None,
        error=last_error or "no attempt completed",
        attempts=attempts,
        latency_seconds=time.monotonic() - start,
    )


# ---------------------------------------------------------------------------
# Who is asking
# ---------------------------------------------------------------------------


@dataclass(frozen=True)
class CallerVerdict:
    """Outcome of verifying a caller's token.

    `verified` is False when the review itself did not complete (no API
    access, RBAC, transport error). That is answered 503, never treated as
    permission: a caller that could not be checked is not an allowed caller.
    """

    verified: bool
    allowed: bool
    subject: str | None = None
    error: str | None = None


class TokenReviewer:
    """Verifies bearer tokens with the Kubernetes TokenReview API."""

    def __init__(
        self,
        *,
        audience: str,
        allowed_subjects: frozenset[str],
        api_host: str = "",
        api_port: str = "443",
        token_path: str = f"{SA_DIR}/token",
        ca_path: str = f"{SA_DIR}/ca.crt",
        timeout: float = 5.0,
        session: Any = None,
    ) -> None:
        self.audience = audience
        self.allowed_subjects = allowed_subjects
        self.api_host = api_host
        self.api_port = api_port
        self.token_path = token_path
        self.ca_path = ca_path
        self.timeout = timeout
        self.session = session or requests

    def _own_token(self) -> str | None:
        try:
            token = Path(self.token_path).read_text(encoding="utf-8").strip()
        except OSError:
            return None
        return token or None

    def _verify(self) -> Any:
        # Never disable verification; fall back to the system trust store only
        # where the projected CA is absent.
        return self.ca_path if Path(self.ca_path).exists() else True

    def review(self, token: str) -> CallerVerdict:
        if not self.api_host:
            return CallerVerdict(False, False, error="KUBERNETES_SERVICE_HOST unset")
        own = self._own_token()
        if own is None:
            return CallerVerdict(False, False, error=f"no ServiceAccount token at {self.token_path}")

        body = {
            "apiVersion": "authentication.k8s.io/v1",
            "kind": "TokenReview",
            "spec": {"token": token, "audiences": [self.audience]},
        }
        try:
            resp = self.session.post(
                f"https://{self.api_host}:{self.api_port}"
                "/apis/authentication.k8s.io/v1/tokenreviews",
                json=body,
                headers={"Authorization": f"Bearer {own}", "Accept": "application/json"},
                timeout=self.timeout,
                verify=self._verify(),
                proxies={"http": "", "https": ""},
            )
        except requests.RequestException as exc:
            return CallerVerdict(False, False, error=f"TokenReview failed: {type(exc).__name__}")

        if resp.status_code not in (200, 201):
            return CallerVerdict(False, False, error=f"TokenReview answered HTTP {resp.status_code}")
        try:
            status = (resp.json() or {}).get("status") or {}
        except ValueError:
            return CallerVerdict(False, False, error="TokenReview answered with a malformed body")
        if not isinstance(status, dict):
            return CallerVerdict(False, False, error="TokenReview answered with a malformed status")

        if status.get("authenticated") is not True:
            return CallerVerdict(True, False, error="token not authenticated for this audience")

        # The API server echoes the audiences the token was valid for. A
        # missing echo is not proof of the audience, so it is not accepted.
        audiences = status.get("audiences") or []
        if self.audience not in audiences:
            return CallerVerdict(True, False, error="token audience does not match")

        user = status.get("user") or {}
        subject = user.get("username") if isinstance(user, dict) else None
        if not isinstance(subject, str) or subject not in self.allowed_subjects:
            return CallerVerdict(True, False, subject=subject if isinstance(subject, str) else None,
                                 error="caller is not allowed to request checks")
        return CallerVerdict(True, True, subject=subject)


# ---------------------------------------------------------------------------
# The endpoint
# ---------------------------------------------------------------------------


@dataclass(frozen=True)
class ReachAnswer:
    status: int
    body: dict[str, Any]


def _refusal(status: int, message: str) -> ReachAnswer:
    return ReachAnswer(status, {"checked": False, "error": message})


class ReachService:
    """The decision logic of POST /v1/reach, free of sockets so it can be tested."""

    def __init__(
        self,
        *,
        reviewer: TokenReviewer,
        vantage: str,
        registry: CollectorRegistry | None = None,
        max_concurrent: int = DEFAULT_MAX_CONCURRENT_CHECKS,
        timeout: float = DEFAULT_REACH_TIMEOUT_SECONDS,
        attempts: int = DEFAULT_REACH_ATTEMPTS,
        retry_delay: float = DEFAULT_REACH_RETRY_DELAY_SECONDS,
        check: Callable[..., ReachResult] = check_reach,
    ) -> None:
        self.reviewer = reviewer
        self.vantage = vantage
        self.timeout = timeout
        self.attempts = attempts
        self.retry_delay = retry_delay
        self.check = check
        self._slots = threading.BoundedSemaphore(max(1, max_concurrent))
        self.checks = Counter(
            "cloudflared_probe_reach_checks_total",
            "On-demand reachability checks requested by the control plane, by outcome",
            ("result",),
            registry=registry or CollectorRegistry(),
        )

    def _count(self, result: str) -> None:
        self.checks.labels(result=result).inc()

    def handle(self, method: str, path: str, authorization: str | None, body: bytes | None) -> ReachAnswer:
        if path.split("?", 1)[0] != REACH_PATH:
            self._count("not_found")
            return _refusal(404, "not found")
        if method != "POST":
            self._count("method_not_allowed")
            return _refusal(405, "use POST")
        if body is None:
            self._count("too_large")
            return _refusal(413, f"body must be at most {MAX_BODY_BYTES} bytes")

        scheme, _, token = (authorization or "").partition(" ")
        token = token.strip()
        if scheme.lower() != "bearer" or not token:
            self._count("unauthenticated")
            return _refusal(401, "a bearer token is required")

        if not self._slots.acquire(blocking=False):
            self._count("busy")
            return _refusal(429, "too many checks in flight")
        try:
            verdict = self.reviewer.review(token)
            if not verdict.verified:
                self._count("auth_unavailable")
                LOG.warning(json.dumps({"event": "reach_auth_unavailable", "error": verdict.error}))
                return _refusal(503, "the caller could not be verified")
            if not verdict.allowed:
                if verdict.subject is None:
                    self._count("unauthenticated")
                    return _refusal(401, "token not accepted")
                self._count("forbidden")
                LOG.warning(json.dumps({"event": "reach_forbidden", "subject": verdict.subject}))
                return _refusal(403, "caller is not allowed to request checks")

            try:
                request = parse_reach_request(body)
            except ValueError as exc:
                self._count("invalid")
                return _refusal(400, str(exc))

            result = self.check(
                request,
                timeout=self.timeout,
                attempts=self.attempts,
                retry_delay=self.retry_delay,
            )
            self._count("reachable" if result.reachable else "unreachable")
            LOG.info(
                json.dumps(
                    {
                        "event": "reach_check",
                        "caller": verdict.subject,
                        "url": request.url,
                        "reachable": result.reachable,
                        "status": result.status,
                        "error": result.error,
                        "attempts": result.attempts,
                    }
                )
            )
            return ReachAnswer(
                200,
                {
                    "checked": True,
                    "reachable": result.reachable,
                    "status": result.status,
                    "error": result.error,
                    "url": request.url,
                    "attempts": result.attempts,
                    "latency_ms": round(result.latency_seconds * 1000, 1),
                    "vantage": self.vantage,
                },
            )
        finally:
            self._slots.release()


def _handler_for(service: ReachService) -> type[BaseHTTPRequestHandler]:
    class Handler(BaseHTTPRequestHandler):
        timeout = HANDLER_SOCKET_TIMEOUT_SECONDS
        server_version = "cloudflared-probe-reach"
        sys_version = ""

        def _answer(self, answer: ReachAnswer) -> None:
            payload = json.dumps(answer.body).encode("utf-8")
            self.send_response(answer.status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(payload)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(payload)

        def _read_body(self) -> bytes | None:
            try:
                length = int(self.headers.get("Content-Length") or 0)
            except ValueError:
                length = MAX_BODY_BYTES + 1
            if length < 0 or length > MAX_BODY_BYTES:
                self.close_connection = True
                return None
            return self.rfile.read(length) if length else b""

        def do_POST(self) -> None:  # noqa: N802 (http.server naming)
            body = self._read_body()
            self._answer(service.handle("POST", self.path, self.headers.get("Authorization"), body))

        def do_GET(self) -> None:  # noqa: N802
            self._answer(service.handle("GET", self.path, self.headers.get("Authorization"), b""))

        def log_message(self, format: str, *args: Any) -> None:  # noqa: A002
            # Request lines go through the structured log in ReachService;
            # http.server's own stderr line would only duplicate them.
            return

    return Handler


def start_reach_server(service: ReachService, port: int, host: str = "") -> ThreadingHTTPServer:
    """Serve POST /v1/reach on a daemon thread and return the server."""
    server = ThreadingHTTPServer((host, port), _handler_for(service))
    server.daemon_threads = True
    thread = threading.Thread(target=server.serve_forever, name="reach-server", daemon=True)
    thread.start()
    return server


def parse_allowed_subjects(raw: str) -> frozenset[str]:
    return frozenset(s.strip() for s in raw.split(",") if s.strip())


def own_namespace(path: str = f"{SA_DIR}/namespace") -> str:
    try:
        return Path(path).read_text(encoding="utf-8").strip() or "unknown"
    except OSError:
        return "unknown"
