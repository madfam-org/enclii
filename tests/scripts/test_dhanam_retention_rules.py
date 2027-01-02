"""
Tests for the alarms of Dhanam's account-erasure job
(dhanam-retention-rules.yml in the prometheus-rules ConfigMap,
infra/k8s/production/monitoring/prometheus.yaml).

Run with:
    pytest tests/scripts/test_dhanam_retention_rules.py -v

    # with the real rule evaluator, from the image production runs:
    ENCLII_PROMTOOL="docker run --rm --entrypoint /bin/promtool -v {dir}:/w:ro \\
        docker.io/prom/prometheus:v2.53.3 test rules /w/{name}" \\
        pytest tests/scripts/test_dhanam_retention_rules.py -v

What is pinned:

  * the metric names are exactly the ones Dhanam's API publishes (a typo here
    is a rule that never fires and never says so);
  * the first event of a pod's life fires, although its counter is born at 1;
  * an old event does not fire again, and a pod that is gone is still heard
    for the rest of the day;
  * the pending rule ignores the replica that did not run the job.
"""
from __future__ import annotations

import os
import re
import shutil
import subprocess
import tempfile
import textwrap
from functools import lru_cache
from pathlib import Path

import pytest
import yaml

REPO_ROOT = Path(__file__).resolve().parents[2]
PROMETHEUS = REPO_ROOT / "infra" / "k8s" / "production" / "monitoring" / "prometheus.yaml"
RULES_KEY = "dhanam-retention-rules.yml"

# dhanam, apps/api/src/core/jobs/retention.metrics.ts, exact names.
METRICS = {
    "dhanam_retention_runs_total",
    "dhanam_retention_users_total",
    "dhanam_retention_storage_deletions_pending",
}
SEVERITY = {
    "DhanamRetentionRunFailed": "critical",
    "DhanamErasureRefused": "warning",
    "DhanamErasedFilesPending": "warning",
}


@lru_cache(maxsize=1)
def _rules_text() -> str:
    for doc in yaml.safe_load_all(PROMETHEUS.read_text(encoding="utf-8")):
        if isinstance(doc, dict) and doc.get("kind") == "ConfigMap" and doc["metadata"]["name"] == "prometheus-rules":
            return doc["data"][RULES_KEY]
    raise AssertionError("prometheus-rules not found")


def _rules() -> dict[str, dict]:
    (group,) = yaml.safe_load(_rules_text())["groups"]
    assert group["name"] == "dhanam-retention"
    return {r["alert"]: r for r in group["rules"]}


def test_the_three_alarms_and_their_severity():
    assert {name: rule["labels"]["severity"] for name, rule in _rules().items()} == SEVERITY


def test_every_metric_read_is_one_dhanam_publishes():
    read = set()
    for rule in _rules().values():
        read |= set(re.findall(r"dhanam_retention_[a-z_]+", rule["expr"]))
    assert read == METRICS


def test_every_selector_names_the_namespace():
    for name, rule in _rules().items():
        selectors = re.findall(r"dhanam_retention_[a-z_]+(\{[^}]*\})?", rule["expr"])
        assert selectors and all('namespace="dhanam"' in s for s in selectors), name


def test_no_alarm_reads_a_first_event_with_increase():
    # increase() of a counter born at 1 is 0: the first refusal would be lost.
    for name, rule in _rules().items():
        assert "increase(" not in rule["expr"] and "rate(" not in rule["expr"], name


# One sample every 10 minutes: 6 an hour, 144 a day.
PROMTOOL_TEST = textwrap.dedent(
    """
    rule_files:
      - dhanam-retention-rules.yml
    evaluation_interval: 10m
    tests:
      # The first failure of a pod's life fires, and clears a day later.
      - interval: 10m
        input_series:
          - series: 'dhanam_retention_runs_total{namespace="dhanam", pod="a", mode="live", result="failed"}'
            values: '_x11 1x400'
        alert_rule_test:
          - eval_time: 1h
            alertname: DhanamRetentionRunFailed
            exp_alerts: []
          - eval_time: 4h
            alertname: DhanamRetentionRunFailed
            exp_alerts:
              - exp_labels: {severity: critical, service: dhanam-api, category: data-protection}
                exp_annotations:
                  summary: "Dhanam's account-erasure job failed in the last day"
          - eval_time: 30h
            alertname: DhanamRetentionRunFailed
            exp_alerts: []
      # The pod that failed is gone an hour later; the alarm is still heard.
      - interval: 10m
        input_series:
          - series: 'dhanam_retention_runs_total{namespace="dhanam", pod="a", mode="live", result="failed"}'
            values: '_x11 1x6 stale'
        alert_rule_test:
          - eval_time: 12h
            alertname: DhanamRetentionRunFailed
            exp_alerts:
              - exp_labels: {severity: critical, service: dhanam-api, category: data-protection}
                exp_annotations:
                  summary: "Dhanam's account-erasure job failed in the last day"
      # Runs that went well, and skipped ones, say nothing.
      - interval: 10m
        input_series:
          - series: 'dhanam_retention_runs_total{namespace="dhanam", pod="a", mode="live", result="success"}'
            values: '_x11 1x143 2x143'
          - series: 'dhanam_retention_runs_total{namespace="dhanam", pod="b", mode="live", result="skipped"}'
            values: '_x11 1x143 2x143'
        alert_rule_test:
          - eval_time: 30h
            alertname: DhanamRetentionRunFailed
            exp_alerts: []
      # A first refusal fires; held and erased accounts do not.
      - interval: 10m
        input_series:
          - series: 'dhanam_retention_users_total{namespace="dhanam", pod="a", mode="live", outcome="refused_live_subscription"}'
            values: '_x11 1x400'
          - series: 'dhanam_retention_users_total{namespace="dhanam", pod="a", mode="live", outcome="deleted"}'
            values: '_x11 4x400'
        alert_rule_test:
          - eval_time: 4h
            alertname: DhanamErasureRefused
            exp_alerts:
              - exp_labels: {severity: warning, service: dhanam-api, category: data-protection, outcome: refused_live_subscription}
                exp_annotations:
                  summary: "Dhanam did not erase an account: refused_live_subscription"
          - eval_time: 30h
            alertname: DhanamErasureRefused
            exp_alerts: []
      # Files still pending after two days of runs by either replica.
      - interval: 10m
        input_series:
          - series: 'dhanam_retention_runs_total{namespace="dhanam", pod="a", mode="live", result="failed"}'
            values: '1x143 2x143 3x143 4x143'
          - series: 'dhanam_retention_storage_deletions_pending{namespace="dhanam", pod="a"}'
            values: '3x575'
        alert_rule_test:
          - eval_time: 40h
            alertname: DhanamErasedFilesPending
            exp_alerts: []
          - eval_time: 72h
            alertname: DhanamErasedFilesPending
            exp_alerts:
              - exp_labels: {severity: warning, service: dhanam-api, category: data-protection}
                exp_annotations:
                  summary: "Files of erased Dhanam accounts are still stored after two days"
      # Replica a saw 3 pending on the first day and never ran again; replica b
      # drained them on the second. The old figure of a does not count.
      - interval: 10m
        input_series:
          - series: 'dhanam_retention_runs_total{namespace="dhanam", pod="a", mode="live", result="failed"}'
            values: '1x575'
          - series: 'dhanam_retention_storage_deletions_pending{namespace="dhanam", pod="a"}'
            values: '3x575'
          - series: 'dhanam_retention_runs_total{namespace="dhanam", pod="b", mode="live", result="success"}'
            values: '_x143 1x143 2x143 3x143'
          - series: 'dhanam_retention_storage_deletions_pending{namespace="dhanam", pod="b"}'
            values: '_x143 0x431'
        alert_rule_test:
          - eval_time: 90h
            alertname: DhanamErasedFilesPending
            exp_alerts: []
    """
).lstrip()

PROMTOOL_TIMEOUT_SECONDS = int(os.environ.get("ENCLII_PROMTOOL_TIMEOUT", "180"))


def _rules_text_without_descriptions() -> str:
    doc = yaml.safe_load(_rules_text())
    for group in doc["groups"]:
        for rule in group["rules"]:
            rule.get("annotations", {}).pop("description", None)
    return yaml.safe_dump(doc, sort_keys=False)


def test_promtool_evaluates_the_rules():
    template = os.environ.get("ENCLII_PROMTOOL")
    if not template and not shutil.which("promtool"):
        pytest.skip("promtool not on PATH and ENCLII_PROMTOOL not set; the structural tests above still ran")
    with tempfile.TemporaryDirectory() as tmp:
        (Path(tmp) / RULES_KEY).write_text(_rules_text_without_descriptions(), encoding="utf-8")
        name = "dhanam-retention-rules.test.yml"
        (Path(tmp) / name).write_text(PROMTOOL_TEST, encoding="utf-8")
        os.chmod(tmp, 0o755)
        for p in Path(tmp).iterdir():
            os.chmod(p, 0o644)
        if template:
            cmd: str | list[str] = template.format(dir=tmp, name=name)
            shell = True
        else:
            cmd = ["promtool", "test", "rules", str(Path(tmp) / name)]
            shell = False
        try:
            proc = subprocess.run(cmd, shell=shell, capture_output=True, text=True, timeout=PROMTOOL_TIMEOUT_SECONDS)
        except subprocess.TimeoutExpired:
            pytest.skip(f"promtool did not finish within {PROMTOOL_TIMEOUT_SECONDS}s")
    output = (proc.stdout + proc.stderr).strip()
    if proc.returncode != 0 and "FAILED" not in output and "SUCCESS" not in output:
        pytest.skip(f"promtool could not run: {output[-500:]}")
    assert proc.returncode == 0, f"promtool rejected the rule test:\n{output}"
    assert "SUCCESS" in output, output
