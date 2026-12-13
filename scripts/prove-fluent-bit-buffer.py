#!/usr/bin/env python3
"""Exercise the pinned Fluent Bit image against disposable synthetic log state."""

from __future__ import annotations

import json
import os
from contextlib import contextmanager
from pathlib import Path
import re
import subprocess
from tempfile import TemporaryDirectory
import time
from urllib.error import URLError
from urllib.request import ProxyHandler, build_opener

import yaml


ROOT = Path(__file__).resolve().parents[1]
MANIFEST = ROOT / "infra/k8s/production/logging/fluent-bit-daemonset.yaml"
CHUNKS = "fluentbit_storage_fs_chunks"
RETRIES = "fluentbit_output_retries_total"
MARKER = "enclii-synthetic-buffer-recovery"
LOOPBACK_HTTP = build_opener(ProxyHandler({}))


def docker(*arguments: str, timeout: int = 25) -> str:
    result = subprocess.run(["docker", *arguments], capture_output=True, text=True, timeout=timeout)
    if result.returncode:
        raise RuntimeError(f"docker {arguments[0]} failed: {result.stderr.strip()}")
    return result.stdout.strip()


def pinned_image() -> str:
    for obj in yaml.safe_load_all(MANIFEST.read_text()):
        if obj["kind"] == "DaemonSet" and obj["metadata"]["name"] == "fluent-bit":
            (container,) = obj["spec"]["template"]["spec"]["containers"]
            image = container["image"]
            if re.fullmatch(r"docker\.io/fluent/fluent-bit:[\w.-]+@sha256:[a-f0-9]{64}", image):
                return image
    raise RuntimeError("Expected the digest-pinned Fluent Bit DaemonSet image")


def configuration(*, failing_output: bool) -> str:
    output = (
        "    Name http\n    Host 127.0.0.1\n    Port 1\n    Retry_Limit False\n"
        if failing_output
        else "    Name stdout\n"
    )
    return (
        "[SERVICE]\n"
        "    Flush 1\n"
        "    Grace 3\n"
        "    HTTP_Server On\n"
        "    HTTP_Listen 0.0.0.0\n"
        "    HTTP_Port 2020\n"
        "    storage.path /state\n"
        "[INPUT]\n"
        "    Name tail\n"
        "    Tag proof.synthetic\n"
        "    Path /fixture/input.log\n"
        "    DB /state/tail.db\n"
        "    storage.type filesystem\n"
        "    Read_from_Head false\n"
        "    Inotify_Watcher false\n"
        "    Refresh_Interval 1\n"
        "[OUTPUT]\n"
        "    Match proof.synthetic\n"
        f"{output}"
    )


@contextmanager
def forwarder(image: str, fixture: Path, state: Path, config: str):
    state.mkdir(exist_ok=True)
    (fixture / "fluent-bit.conf").write_text(config)
    container = docker(
        "run", "--detach", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
        "--user", f"{os.getuid()}:{os.getgid()}", "--publish", "127.0.0.1::2020",
        "--volume", f"{fixture}:/fixture:ro", "--volume", f"{state}:/state:rw",
        "--entrypoint", "/fluent-bit/bin/fluent-bit", image, "-c", "/fixture/fluent-bit.conf",
        timeout=180,
    )
    try:
        address = docker("port", container, "2020/tcp")
        if not re.fullmatch(r"127\.0\.0\.1:[0-9]+", address):
            raise RuntimeError("Expected a loopback-only metrics port")
        yield container, f"http://{address}"
    finally:
        try:
            docker("stop", "-t", "7", container)
        finally:
            docker("rm", "--force", container)


def metrics(endpoint: str, version: int) -> dict[str, float]:
    result = {}
    with LOOPBACK_HTTP.open(f"{endpoint}/api/v{version}/metrics/prometheus", timeout=2) as response:
        for line in response.read().decode().splitlines():
            if line and not line.startswith("#"):
                sample, value, *_ = line.split()
                result[sample.split("{", 1)[0]] = float(value)
    return result


def eventually(description: str, probe, timeout: int = 30):
    deadline = time.monotonic() + timeout
    last_error = None
    while time.monotonic() < deadline:
        try:
            value = probe()
            if value:
                return value
        except (TimeoutError, URLError) as error:
            last_error = error
        time.sleep(0.2)
    raise RuntimeError(f"Timed out waiting for {description}") from last_error


def main() -> None:
    image = pinned_image()
    with TemporaryDirectory(prefix="enclii-fluent-bit-proof-") as scratch:
        root = Path(scratch)
        fixture = root / "fixture"
        fixture.mkdir()
        source = fixture / "input.log"
        source.touch()
        state = root / "queued"
        with forwarder(image, fixture, state, configuration(failing_output=True)) as (_, endpoint):
            baseline = eventually("tail startup", lambda: metrics(endpoint, 1))
            if CHUNKS in baseline:
                raise RuntimeError("Expected the v1 endpoint to omit the filesystem chunk gauge")
            with source.open("a") as log:
                log.write(f"{MARKER}\n")

            def failed_with_backlog():
                delivery = metrics(endpoint, 1)
                storage = metrics(endpoint, 2)
                return delivery.get(RETRIES, 0) > 0 and storage.get(CHUNKS, 0) > 0

            eventually("a retry with an observable filesystem backlog", failed_with_backlog)
        if not list(state.rglob("*.flb")):
            raise RuntimeError("The queued chunk must still exist after the forwarder stops")

        # Remove the input so the recovered marker must originate in the queued chunk.
        source.unlink()
        source.touch()
        with forwarder(image, fixture, state, configuration(failing_output=False)) as (container, endpoint):
            eventually("recovery of the original marker", lambda: MARKER in docker("logs", container))
            eventually("the restored filesystem queue to drain", lambda: metrics(endpoint, 2).get(CHUNKS) == 0)
            if docker("logs", container).count(MARKER) != 1:
                raise RuntimeError("Expected one delivery of the recovered marker")
        print(json.dumps({
            "v1FilesystemChunkGauge": "absent",
            "v2FilesystemChunkGaugeWithDefaultSettings": "backlog_observed",
            "restartWithOriginalState": "marker_delivered_and_queue_drained",
        }))


if __name__ == "__main__":
    main()
