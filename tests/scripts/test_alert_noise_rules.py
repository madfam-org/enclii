"""
Tests for the critical-alert noise fixes of 2026-10-11 (money-machine audit,
M2 F6/F12/F13).

Run with:
    pytest tests/scripts/test_alert_noise_rules.py -v

    # with the real rule evaluator, from the image production runs:
    ENCLII_PROMTOOL="docker run --rm --entrypoint /bin/promtool -v {dir}:/w:ro \\
        docker.io/prom/prometheus:v2.53.3 test rules /w/{name}" \\
        pytest tests/scripts/test_alert_noise_rules.py -v

WHY THIS EXISTS
===============
Critical rules paging every 4h on standing conditions teach the reader of the
pager to ignore it, and a real revenue page then lands in that noise. Three
sources are pinned here:

  1. ArgoCDAppDegraded / ArgoCDAppMissing paged for staging apps and for apps
     whose only Degraded cause was a Job that failed weeks ago. They now page
     only for production apps not explained by stale failed Jobs alone; each
     excluded case has a warning twin, so nothing goes dark.
  2. PodChronicRestart7d (critical) paged for staging crash loops.
  3. CNPGClusterDegraded compared against 3 instances while cluster.yaml runs
     2, and read a metric CNPG does not export, so it could never fire.
     CNPGSyncReplicaLost matched a standby's normal observed=0.

Structural tests read the rules straight out of the manifests Prometheus
loads. The promtool tests evaluate them with Prometheus's own engine; if the
evaluator cannot RUN they skip with the reason, never pass silently.
"""
from __future__ import annotations

import os
import re
import shutil
import subprocess
import tempfile
import textwrap
import time
from fnmatch import fnmatchcase
from functools import lru_cache
from pathlib import Path

import pytest
import yaml

REPO_ROOT = Path(__file__).resolve().parents[2]
PROMETHEUS = REPO_ROOT / "infra" / "k8s" / "production" / "monitoring" / "prometheus.yaml"
FLUENT_BIT = REPO_ROOT / "infra" / "k8s" / "production" / "logging" / "fluent-bit-daemonset.yaml"
PG_HA = REPO_ROOT / "infra" / "k8s" / "production" / "postgres-ha"
PODMONITOR = PG_HA / "podmonitor.yaml"
CLUSTER = PG_HA / "cluster.yaml"
LOKI = REPO_ROOT / "infra" / "k8s" / "production" / "logging" / "loki-statefulset.yaml"

STAGING_APP = ".+-staging(-.+)?"
RECORD = "argocd:namespace_degraded_only_by_stale_failed_jobs"


def _docs(path: Path) -> list[dict]:
    with path.open("r", encoding="utf-8") as fh:
        return [d for d in yaml.safe_load_all(fh) if isinstance(d, dict)]


def test_fluent_bit_excludes_pipeline_diagnostics_from_loki():
    config, = [doc for doc in _docs(FLUENT_BIT) if doc["metadata"]["name"] == "fluent-bit-config"]
    text = config["data"]["fluent-bit.conf"]
    log_dir = "/var/log/containers/"
    paths = re.findall(r"(?m)^[ \t]+Path[ \t]+(\S+)$", text)
    assert paths == [f"{log_dir}*.log"]
    exclusion, = re.findall(r"(?m)^[ \t]+Exclude_Path[ \t]+(\S+)$", text)
    patterns = exclusion.split(",")
    assert patterns == [
        f"{log_dir}fluent-bit-*_logging_fluent-bit-*.log",
        f"{log_dir}loki-*_logging_loki-*.log",
    ]

    def is_tailed(filename: str) -> bool:
        path = log_dir + filename
        return fnmatchcase(path, paths[0]) and not any(fnmatchcase(path, pattern) for pattern in patterns)

    for filename in (
        "fluent-bit-abc12_logging_fluent-bit-deadbeef.log",
        "loki-0_logging_loki-deadbeef.log",
        "loki-12_logging_loki-deadbeef.log",
    ):
        assert not is_tailed(filename), filename
    for filename in (
        "switchyard-api-abc12_enclii_switchyard-api-deadbeef.log",
        "fluent-bit-abc12_monitoring_fluent-bit-deadbeef.log",
        "loki-0_monitoring_loki-deadbeef.log",
        "fluent-bit-abc12_logging_metrics-deadbeef.log",
        "loki-0_logging_config-reloader-deadbeef.log",
        "loki-exporter-abc12_logging_exporter-deadbeef.log",
    ):
        assert is_tailed(filename), filename


@lru_cache(maxsize=None)
def _rules_key(key: str) -> str:
    for doc in _docs(PROMETHEUS):
        if doc.get("kind") == "ConfigMap" and doc["metadata"]["name"] == "prometheus-rules":
            return doc["data"][key]
    raise AssertionError("prometheus-rules ConfigMap not found")


def _group(text: str, name: str) -> list[dict]:
    groups = [g for g in yaml.safe_load(text)["groups"] if g["name"] == name]
    assert len(groups) == 1, name
    return groups[0]["rules"]


def _argocd_rules() -> list[dict]:
    return _group(_rules_key("enclii-alerts.yml"), "argocd-gitops")


def _by_alert(rules: list[dict]) -> dict[str, dict]:
    return {r["alert"]: r for r in rules if "alert" in r}


@lru_cache(maxsize=1)
def _cnpg_rules_text() -> str:
    for doc in _docs(PODMONITOR):
        if doc.get("kind") == "PrometheusRule":
            return yaml.safe_dump({"groups": doc["spec"]["groups"]}, sort_keys=False)
    raise AssertionError("PrometheusRule not found in podmonitor.yaml")


def _cnpg_rules() -> dict[str, dict]:
    return _by_alert(_group(_cnpg_rules_text(), "postgres-ha.rules"))


def _cluster_instances() -> int:
    (cluster,) = [d for d in _docs(CLUSTER) if d.get("kind") == "Cluster"]
    return int(cluster["spec"]["instances"])


# ---------------------------------------------------------------------------
# Structural: Argo
# ---------------------------------------------------------------------------


@pytest.mark.parametrize(
    "app",
    ["karafiel-staging", "dhanam-staging", "phynd-crm-staging", "selva-office-staging", "voxa-staging-services"],
)
def test_staging_regex_matches_the_staging_apps(app):
    assert re.fullmatch(STAGING_APP, app)


@pytest.mark.parametrize(
    "app", ["dhanam-services", "karafiel-services", "core-services", "monitoring", "staging", "voxa-services"]
)
def test_staging_regex_spares_production_apps(app):
    assert not re.fullmatch(STAGING_APP, app)


@pytest.mark.parametrize("alert", ["ArgoCDAppDegraded", "ArgoCDAppMissing"])
def test_critical_argo_rules_exclude_staging(alert):
    rule = _by_alert(_argocd_rules())[alert]
    assert rule["labels"]["severity"] == "critical"
    assert f'name!~"{STAGING_APP}"' in rule["expr"]


@pytest.mark.parametrize(
    "alert,health", [("ArgoCDStagingAppDegraded", "Degraded"), ("ArgoCDStagingAppMissing", "Missing")]
)
def test_staging_has_a_warning_twin(alert, health):
    rule = _by_alert(_argocd_rules())[alert]
    assert rule["labels"]["severity"] == "warning"
    assert f'health_status="{health}"' in rule["expr"]
    assert f'name=~"{STAGING_APP}"' in rule["expr"]


def test_stale_job_demotion_has_a_warning_twin_and_record_comes_first():
    rules = _argocd_rules()
    names = [r.get("record") or r.get("alert") for r in rules]
    assert names.index(RECORD) < names.index("ArgoCDAppDegraded")
    by = _by_alert(rules)
    assert f"unless on (dest_namespace)\n{RECORD}" in by["ArgoCDAppDegraded"]["expr"]
    twin = by["ArgoCDAppDegradedByStaleFailedJobs"]
    assert twin["labels"]["severity"] == "warning"
    assert f"and on (dest_namespace)\n{RECORD}" in twin["expr"]


def test_chronic_restart_7d_excludes_staging():
    rule = _by_alert(_group(_rules_key("chronic-restart-rules.yml"), "chronic-restart"))["PodChronicRestart7d"]
    assert rule["labels"]["severity"] == "critical"
    assert 'namespace!~".+-staging"' in rule["expr"]


def test_chronic_restart_7d_counts_only_pods_that_still_exist():
    """A replaced pod's restarts must not keep the 7d critical firing.

    The 7d range keeps a deleted pod's samples for a week; the join on `uid`
    (not on the pod name, which a StatefulSet reuses) drops them.
    """
    rule = _by_alert(_group(_rules_key("chronic-restart-rules.yml"), "chronic-restart"))["PodChronicRestart7d"]
    assert "and on (uid) kube_pod_info" in rule["expr"]


@pytest.mark.parametrize(
    "key,group,alert",
    [
        ("deploy-parity-alerts.yml", "argo-rollout-truth", "ArgoMainRolloutNotLanded"),
        ("deploy-parity-alerts.yml", "argo-rollout-truth", "ArgoMainRolloutStuckForTooLong"),
        ("deploy-pipeline-freshness-rules.yml", "deploy-pipeline-monitor", "MainCIFailingForTooLong"),
    ],
)
def test_rollout_and_main_ci_rules_page_nobody(key, group, alert):
    """Pager noise plan 2026-10-17: these go to the warning digest, never Telegram.

    The previous image keeps serving while they fire; the client-facing
    outage rules (client-slo, Argo health, revenue probes) stay critical.
    """
    rule = _by_alert(_group(_rules_key(key), group))[alert]
    assert rule["labels"]["severity"] == "warning"


# ---------------------------------------------------------------------------
# Structural: CNPG
# ---------------------------------------------------------------------------


def test_cnpg_degraded_threshold_equals_cluster_instances():
    """Raise both together: cluster.yaml spec.instances and the rule."""
    rule = _cnpg_rules()["CNPGClusterDegraded"]
    (threshold,) = re.findall(r"<\s*(\d+)\s*$", rule["expr"].strip())
    assert int(threshold) == _cluster_instances()
    assert f"of {_cluster_instances()} instances" in rule["annotations"]["summary"]


def test_cnpg_degraded_reads_a_metric_cnpg_exports():
    expr = _cnpg_rules()["CNPGClusterDegraded"]["expr"]
    assert "cnpg_collector_up" in expr
    assert "cnpg_collector_instances_ready" not in expr


def test_cnpg_absence_is_visible():
    rule = _cnpg_rules()["CNPGMetricsAbsent"]
    assert "absent(cnpg_collector_up" in rule["expr"]


# ---------------------------------------------------------------------------
# promtool
# ---------------------------------------------------------------------------

ARGO_TEST = textwrap.dedent(
    """
    rule_files:
      - enclii-alerts.yml
      - chronic-restart-rules.yml
    evaluation_interval: 30s
    tests:
      - interval: 1m
        input_series:
          # forgesight: Degraded, one Job failed 10 days ago, workloads fine.
          - series: 'argocd_app_info{name="forgesight-services",dest_namespace="forgesight",health_status="Degraded"}'
            values: '1x450'
          - series: 'kube_job_status_condition{namespace="forgesight",job_name="crawler-29000000",condition="Failed",status="true"}'
            values: '1x450'
          - series: 'kube_job_created{namespace="forgesight",job_name="crawler-29000000"}'
            values: '-864000x450'
          - series: 'kube_deployment_spec_replicas{namespace="forgesight",deployment="forgesight-api"}'
            values: '1x450'
          - series: 'kube_deployment_status_replicas_available{namespace="forgesight",deployment="forgesight-api"}'
            values: '1x450'
          # rondelio: Degraded, a Job that failed at t=0 (fresh until 6h).
          - series: 'argocd_app_info{name="rondelio-services",dest_namespace="rondelio",health_status="Degraded"}'
            values: '1x450'
          - series: 'kube_job_status_condition{namespace="rondelio",job_name="top100-baseline",condition="Failed",status="true"}'
            values: '1x450'
          - series: 'kube_job_created{namespace="rondelio",job_name="top100-baseline"}'
            values: '0x450'
          # core-services: an old failed Job AND a stuck rollout (new
          # ReplicaSet in ImagePullBackOff, the old pod still serving, so
          # replicas look full). The stuck rollout must keep it paging.
          - series: 'argocd_app_info{name="core-services",dest_namespace="enclii",health_status="Degraded"}'
            values: '1x450'
          - series: 'kube_job_status_condition{namespace="enclii",job_name="old-migrate",condition="Failed",status="true"}'
            values: '1x450'
          - series: 'kube_job_created{namespace="enclii",job_name="old-migrate"}'
            values: '-864000x450'
          - series: 'kube_deployment_spec_replicas{namespace="enclii",deployment="roundhouse-worker"}'
            values: '1x450'
          - series: 'kube_deployment_status_replicas_available{namespace="enclii",deployment="roundhouse-worker"}'
            values: '1x450'
          - series: 'kube_deployment_status_condition{namespace="enclii",deployment="roundhouse-worker",condition="Progressing",status="false"}'
            values: '1x450'
          # tlacuilo: an old failed Job AND a Deployment short of replicas.
          # The shortfall must keep it paging.
          - series: 'argocd_app_info{name="tlacuilo-services",dest_namespace="tlacuilo",health_status="Degraded"}'
            values: '1x450'
          - series: 'kube_job_status_condition{namespace="tlacuilo",job_name="old-seed",condition="Failed",status="true"}'
            values: '1x450'
          - series: 'kube_job_created{namespace="tlacuilo",job_name="old-seed"}'
            values: '-864000x450'
          - series: 'kube_deployment_spec_replicas{namespace="tlacuilo",deployment="tlacuilo-api"}'
            values: '1x450'
          - series: 'kube_deployment_status_replicas_available{namespace="tlacuilo",deployment="tlacuilo-api"}'
            values: '0x450'
          # converge-dash: Degraded, no Jobs at all. Pages.
          - series: 'argocd_app_info{name="converge-dash-services",dest_namespace="converge-dash",health_status="Degraded"}'
            values: '1x450'
          # Staging: never critical.
          - series: 'argocd_app_info{name="karafiel-staging",dest_namespace="enclii-karafiel-staging",health_status="Degraded"}'
            values: '1x450'
          - series: 'argocd_app_info{name="selva-office-staging",dest_namespace="selva-staging",health_status="Missing"}'
            values: '1x450'
          # Restarts: 300 in the window, production and staging.
          - series: 'kube_pod_container_status_restarts_total{namespace="logging",pod="loki-0",uid="u-loki-0",container="loki"}'
            values: '0+1x450'
          - series: 'kube_pod_info{namespace="logging",pod="loki-0",uid="u-loki-0"}'
            values: '1x450'
          - series: 'kube_pod_container_status_restarts_total{namespace="enclii-karafiel-staging",pod="karafiel-admin-x",uid="u-admin-x",container="admin"}'
            values: '0+1x450'
          - series: 'kube_pod_info{namespace="enclii-karafiel-staging",pod="karafiel-admin-x",uid="u-admin-x"}'
            values: '1x450'
          # A REPLACED pod: 240 restarts, then deleted at 4h (its series end).
          # Its samples stay inside the 7d range; it must not page.
          - series: 'kube_pod_container_status_restarts_total{namespace="logging",pod="fluent-bit-old",uid="u-fb-old",container="fluent-bit"}'
            values: '0+1x240'
          - series: 'kube_pod_info{namespace="logging",pod="fluent-bit-old",uid="u-fb-old"}'
            values: '1x240'
          # A StatefulSet pod recreated under the SAME name at 4h: the old uid
          # carries the restarts, the new one is healthy. Must not page.
          - series: 'kube_pod_container_status_restarts_total{namespace="data",pod="redis-0",uid="u-redis-old",container="redis"}'
            values: '0+1x240'
          - series: 'kube_pod_info{namespace="data",pod="redis-0",uid="u-redis-old"}'
            values: '1x240'
          - series: 'kube_pod_container_status_restarts_total{namespace="data",pod="redis-0",uid="u-redis-new",container="redis"}'
            values: '_x240 0x210'
          - series: 'kube_pod_info{namespace="data",pod="redis-0",uid="u-redis-new"}'
            values: '_x240 1x210'
        alert_rule_test:
          - eval_time: 10m
            alertname: ArgoCDAppDegraded
            exp_alerts:
              - exp_labels: {severity: critical, service: argocd, name: rondelio-services, dest_namespace: rondelio, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded"}
              - exp_labels: {severity: critical, service: argocd, name: core-services, dest_namespace: enclii, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded"}
              - exp_labels: {severity: critical, service: argocd, name: tlacuilo-services, dest_namespace: tlacuilo, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded"}
              - exp_labels: {severity: critical, service: argocd, name: converge-dash-services, dest_namespace: converge-dash, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded"}
          - eval_time: 10m
            alertname: ArgoCDAppDegradedByStaleFailedJobs
            exp_alerts:
              - exp_labels: {severity: warning, service: argocd, name: forgesight-services, dest_namespace: forgesight, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded only by Jobs that failed over 6h ago"}
          # 7h: rondelio's failed Job is now stale too, so it is demoted.
          - eval_time: 7h
            alertname: ArgoCDAppDegraded
            exp_alerts:
              - exp_labels: {severity: critical, service: argocd, name: core-services, dest_namespace: enclii, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded"}
              - exp_labels: {severity: critical, service: argocd, name: tlacuilo-services, dest_namespace: tlacuilo, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded"}
              - exp_labels: {severity: critical, service: argocd, name: converge-dash-services, dest_namespace: converge-dash, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded"}
          - eval_time: 7h
            alertname: ArgoCDAppDegradedByStaleFailedJobs
            exp_alerts:
              - exp_labels: {severity: warning, service: argocd, name: forgesight-services, dest_namespace: forgesight, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded only by Jobs that failed over 6h ago"}
              - exp_labels: {severity: warning, service: argocd, name: rondelio-services, dest_namespace: rondelio, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD application degraded only by Jobs that failed over 6h ago"}
          - eval_time: 40m
            alertname: ArgoCDAppMissing
            exp_alerts: []
          - eval_time: 40m
            alertname: ArgoCDStagingAppMissing
            exp_alerts:
              - exp_labels: {severity: warning, service: argocd, name: selva-office-staging, dest_namespace: selva-staging, health_status: Missing}
                exp_annotations: {summary: "ArgoCD staging application missing"}
          - eval_time: 40m
            alertname: ArgoCDStagingAppDegraded
            exp_alerts:
              - exp_labels: {severity: warning, service: argocd, name: karafiel-staging, dest_namespace: enclii-karafiel-staging, health_status: Degraded}
                exp_annotations: {summary: "ArgoCD staging application degraded"}
          # 300 restarts by 5h: production pages, staging does not, and
          # neither do the replaced fluent-bit pod or redis-0's old uid.
          - eval_time: 5h
            alertname: PodChronicRestart7d
            exp_alerts:
              - exp_labels: {severity: critical, category: chronic-restart, window: 7d, namespace: logging, pod: loki-0}
                exp_annotations: {summary: "logging/loki-0 restarted >200 times in 7d"}
    """
).lstrip()

CNPG_TEST = textwrap.dedent(
    """
    rule_files:
      - postgres-ha-rules.yml
    evaluation_interval: 30s
    tests:
      # Healthy: both instances up, primary observes its 1 sync standby; the
      # standby's own observed/expected are 0, which must not page.
      - interval: 1m
        input_series:
          - series: 'cnpg_collector_up{cluster="postgres-ha",instance="i-1"}'
            values: '1x10'
          - series: 'cnpg_collector_up{cluster="postgres-ha",instance="i-2"}'
            values: '1x10'
          - series: 'cnpg_collector_sync_replicas{cluster="postgres-ha",instance="i-1",value="observed"}'
            values: '1x10'
          - series: 'cnpg_collector_sync_replicas{cluster="postgres-ha",instance="i-1",value="expected"}'
            values: '1x10'
          - series: 'cnpg_collector_sync_replicas{cluster="postgres-ha",instance="i-2",value="observed"}'
            values: '0x10'
          - series: 'cnpg_collector_sync_replicas{cluster="postgres-ha",instance="i-2",value="expected"}'
            values: '0x10'
          - series: 'cnpg_collector_sync_replicas{cluster="postgres-ha",instance="i-2",value="min"}'
            values: '0x10'
        alert_rule_test:
          - eval_time: 9m
            alertname: CNPGClusterDegraded
            exp_alerts: []
          - eval_time: 9m
            alertname: CNPGSyncReplicaLost
            exp_alerts: []
          - eval_time: 9m
            alertname: CNPGMetricsAbsent
            exp_alerts: []

      # One instance's PostgreSQL down, and the primary lost its sync standby.
      - interval: 1m
        input_series:
          - series: 'cnpg_collector_up{cluster="postgres-ha",instance="i-1"}'
            values: '1x10'
          - series: 'cnpg_collector_up{cluster="postgres-ha",instance="i-2"}'
            values: '0x10'
          - series: 'cnpg_collector_sync_replicas{cluster="postgres-ha",instance="i-1",value="observed"}'
            values: '0x10'
          - series: 'cnpg_collector_sync_replicas{cluster="postgres-ha",instance="i-1",value="expected"}'
            values: '1x10'
        alert_rule_test:
          - eval_time: 3m
            alertname: CNPGClusterDegraded
            exp_alerts:
              - exp_labels: {severity: critical, component: postgres-ha, cluster: postgres-ha}
                exp_annotations: {summary: "Postgres HA cluster has 1 of 2 instances up"}
          - eval_time: 6m
            alertname: CNPGSyncReplicaLost
            exp_alerts:
              - exp_labels: {severity: warning, component: postgres-ha, cluster: postgres-ha}
                exp_annotations: {summary: "Postgres HA has no synchronous replica"}

      # One instance's pod gone entirely (no series): still degraded.
      - interval: 1m
        input_series:
          - series: 'cnpg_collector_up{cluster="postgres-ha",instance="i-1"}'
            values: '1x10'
        alert_rule_test:
          - eval_time: 3m
            alertname: CNPGClusterDegraded
            exp_alerts:
              - exp_labels: {severity: critical, component: postgres-ha, cluster: postgres-ha}
                exp_annotations: {summary: "Postgres HA cluster has 1 of 2 instances up"}

      # Nothing scraped at all: the absence warning, not a silent pass.
      - interval: 1m
        input_series:
          - series: 'up{job="unrelated"}'
            values: '1x20'
        alert_rule_test:
          - eval_time: 16m
            alertname: CNPGMetricsAbsent
            exp_alerts:
              # absent() carries the selector's equality labels.
              - exp_labels: {severity: warning, component: postgres-ha, cluster: postgres-ha}
                exp_annotations: {summary: "No metrics from the postgres-ha instances"}
    """
).lstrip()

PROMTOOL_TIMEOUT_SECONDS = int(os.environ.get("ENCLII_PROMTOOL_TIMEOUT", "180"))


def _without_descriptions(text: str) -> str:
    """promtool compares the full annotation map; summaries are compared
    exactly, multi-line descriptions are dropped so wording fixes are not
    test changes (their templates are parsed by `promtool check rules`)."""
    doc = yaml.safe_load(text)
    for group in doc["groups"]:
        for rule in group["rules"]:
            for key in ("description", "runbook", "runbook_url"):
                rule.get("annotations", {}).pop(key, None)
    return yaml.safe_dump(doc, sort_keys=False)


def _run_promtool(files: dict[str, str], test_name: str, test_body: str) -> None:
    template = os.environ.get("ENCLII_PROMTOOL")
    if not template and not shutil.which("promtool"):
        pytest.skip("promtool not on PATH and ENCLII_PROMTOOL not set; structural tests still ran")
    with tempfile.TemporaryDirectory() as tmp:
        for name, text in files.items():
            (Path(tmp) / name).write_text(_without_descriptions(text), encoding="utf-8")
        (Path(tmp) / test_name).write_text(test_body, encoding="utf-8")
        # The prometheus image runs as nobody; a 0700 tempdir is unreadable
        # to it through a bind mount.
        os.chmod(tmp, 0o755)
        for p in Path(tmp).iterdir():
            os.chmod(p, 0o644)
        if template:
            cmd: str | list[str] = template.format(dir=tmp, name=test_name)
            shell = True
        else:
            cmd = ["promtool", "test", "rules", str(Path(tmp) / test_name)]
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


def test_promtool_argo_and_chronic_restart_rules():
    _run_promtool(
        {
            "enclii-alerts.yml": _rules_key("enclii-alerts.yml"),
            "chronic-restart-rules.yml": _rules_key("chronic-restart-rules.yml"),
        },
        "argo-noise.test.yml",
        ARGO_TEST,
    )


def test_promtool_cnpg_rules():
    _run_promtool({"postgres-ha-rules.yml": _cnpg_rules_text()}, "cnpg.test.yml", CNPG_TEST)


# ---------------------------------------------------------------------------
# Main CI vs scheduled canaries (infra-stability audit 2026-10-17, W1O-1)
# ---------------------------------------------------------------------------


def _freshness_rules() -> dict[str, dict]:
    return _by_alert(_group(_rules_key("deploy-pipeline-freshness-rules.yml"), "deploy-pipeline-monitor"))


def test_main_ci_alert_reads_the_push_build_signal_only():
    """MainCIFailingForTooLong reads the push metric, never the canary one."""
    rule = _freshness_rules()["MainCIFailingForTooLong"]
    assert "repo_main_blocked_seconds" in rule["expr"]
    assert "scheduled" not in rule["expr"]


def test_canary_failure_has_its_own_warning_alert():
    rules = _freshness_rules()
    canary = rules["MainCanaryFailing"]
    assert canary["labels"]["severity"] == "warning"
    assert canary["expr"].strip() == "repo_main_scheduled_failure_streak_count >= 2"
    probe = rules["DeployPipelineMonitorScheduledProbeFailing"]
    assert probe["labels"]["severity"] == "warning"
    assert "repo_main_scheduled_probe_ok == 0" in probe["expr"]


CANARY_TEST = textwrap.dedent(
    """
    rule_files:
      - deploy-pipeline-freshness-rules.yml
    evaluation_interval: 30s
    tests:
      - interval: 1m
        input_series:
          # forgesight: push CI green, the scheduled canary red 3 runs running.
          - series: 'repo_main_blocked_seconds{repo="madfam-org/forgesight",branch="main"}'
            values: '0x60'
          - series: 'repo_main_scheduled_failure_streak_count{repo="madfam-org/forgesight",branch="main",workflow="Production Smoke"}'
            values: '3x60'
          # karafiel: one canary failure is a flake, not a page.
          - series: 'repo_main_scheduled_failure_streak_count{repo="madfam-org/karafiel",branch="main",workflow="Nightly"}'
            values: '1x60'
        alert_rule_test:
          - eval_time: 45m
            alertname: MainCIFailingForTooLong
            exp_alerts: []
          - eval_time: 45m
            alertname: MainCanaryFailing
            exp_alerts:
              - exp_labels: {severity: warning, category: deploy-pipeline, repo: madfam-org/forgesight, branch: main, workflow: Production Smoke}
                exp_annotations: {summary: 'madfam-org/forgesight scheduled workflow "Production Smoke" failed 3 times running'}
    """
).lstrip()


def test_promtool_canary_is_a_warning_and_not_a_build_failure():
    _run_promtool(
        {"deploy-pipeline-freshness-rules.yml": _rules_key("deploy-pipeline-freshness-rules.yml")},
        "canary.test.yml",
        CANARY_TEST,
    )


# ---------------------------------------------------------------------------
# PodNotReady and rule files that are not in git (2026-10-21)
#
# The git PodNotReady excludes Succeeded/Failed pods, yet about 30 finished
# Job pods in crea-map/crea-sim fired it live. The cause was a second
# PodNotReady, unfiltered, in a ConfigMap key that `kubectl patch` added in
# April and Argo's server-side apply never removed (it owned no part of it).
# Pinned here: one PodNotReady and it excludes finished pods; the ConfigMap
# syncs with Replace=true; PrometheusRuleFileNotInGit knows every key.
# ---------------------------------------------------------------------------


def _rules_configmap() -> dict:
    for doc in _docs(PROMETHEUS):
        if doc.get("kind") == "ConfigMap" and doc["metadata"]["name"] == "prometheus-rules":
            return doc
    raise AssertionError("prometheus-rules ConfigMap not found")


def _all_alert_names() -> list[str]:
    names = []
    for text in _rules_configmap()["data"].values():
        for group in yaml.safe_load(text)["groups"]:
            names += [r["alert"] for r in group["rules"] if "alert" in r]
    return names


def test_pod_not_ready_is_defined_once():
    """Two rules with one alertname fire as one alert family and can't be told apart."""
    assert _all_alert_names().count("PodNotReady") == 1


def test_pod_not_ready_excludes_finished_pods():
    rule = _by_alert(_group(_rules_key("enclii-alerts.yml"), "kubernetes-resources"))["PodNotReady"]
    expr = " ".join(rule["expr"].split())
    assert 'unless on(namespace, pod) kube_pod_status_phase{phase=~"Succeeded|Failed"} == 1' in expr


def test_rules_configmap_syncs_with_replace():
    """Server-side apply leaves keys another field manager wrote; Replace does not."""
    annotations = _rules_configmap()["metadata"].get("annotations", {})
    assert annotations.get("argocd.argoproj.io/sync-options") == "Replace=true"


def _rule_file_guard() -> dict:
    return _by_alert(_group(_rules_key("alert-delivery-rules.yml"), "alert-delivery"))["PrometheusRuleFileNotInGit"]


def test_rule_file_guard_lists_exactly_the_configmap_keys():
    expr = _rule_file_guard()["expr"]
    (alternation,) = re.findall(r'rule_group!~"/etc/prometheus/rules/\(([^)]*)\)\\\\\.yml;\.\*"', expr)
    listed = sorted(f"{name}.yml" for name in alternation.split("|"))
    assert listed == sorted(_rules_configmap()["data"])


def test_rule_file_guard_reads_only_this_prometheus():
    """rules-eval loads operator rule files from another directory; it is not this check's business."""
    rule = _rule_file_guard()
    assert 'job="prometheus"' in rule["expr"]
    assert rule["labels"]["severity"] == "warning"


def test_fluent_bit_delivery_scrape_reaches_only_the_metrics_listener():
    config = next(d for d in _docs(PROMETHEUS) if d["metadata"]["name"] == "prometheus-config")
    scrape = yaml.safe_load(config["data"]["prometheus.yml"])["scrape_configs"]
    (job,) = [item for item in scrape if item["job_name"] == "fluent-bit"]
    assert job["metrics_path"] == "/api/v1/metrics/prometheus"
    assert job["kubernetes_sd_configs"] == [{"role": "pod", "namespaces": {"names": ["logging"]}}]
    assert job["relabel_configs"][0]["regex"] == "fluent-bit;http-metrics;Running"
    kept_series = job["metric_relabel_configs"][0]["regex"]
    assert re.fullmatch(kept_series, "fluentbit_output_dropped_records_total;loki.0")
    assert re.fullmatch(kept_series, "fluentbit_output_retries_failed_total;loki.0")
    assert not re.fullmatch(kept_series, "fluentbit_output_dropped_records_total;stdout.0")

    (storage,) = [item for item in scrape if item["job_name"] == "fluent-bit-storage"]
    assert storage["metrics_path"] == "/api/v2/metrics/prometheus"
    assert storage["kubernetes_sd_configs"] == job["kubernetes_sd_configs"]
    assert storage["relabel_configs"] == job["relabel_configs"]
    assert storage["metric_relabel_configs"] == [{
        "source_labels": ["__name__"],
        "action": "keep",
        "regex": "fluentbit_storage_fs_chunks",
    }]

    root = PROMETHEUS.parents[1]
    logging = _docs(root / "logging" / "fluent-bit-daemonset.yaml")
    agent = next(d for d in logging if d["kind"] == "DaemonSet")
    agent_ports = agent["spec"]["template"]["spec"]["containers"][0]["ports"]
    assert {"name": "http-metrics", "containerPort": 2020, "protocol": "TCP"} in agent_ports

    ingress = next(d["spec"] for d in logging if d["metadata"]["name"] == "fluent-bit-metrics-ingress")
    fluent_bit = {"matchLabels": {"app.kubernetes.io/name": "fluent-bit"}}
    assert ingress["podSelector"] == fluent_bit
    assert ingress["ingress"] == [{
        "from": [{
            "namespaceSelector": {"matchLabels": {"kubernetes.io/metadata.name": "monitoring"}},
            "podSelector": {"matchLabels": {"app": "prometheus"}},
        }],
        "ports": [{"protocol": "TCP", "port": 2020}],
    }]

    monitoring = _docs(PROMETHEUS.with_name("network-policies.yaml"))
    egress = next(d["spec"]["egress"] for d in monitoring if d["metadata"]["name"] == "prometheus-egress")
    assert {
        "to": [{
            "namespaceSelector": {"matchLabels": {"kubernetes.io/metadata.name": "logging"}},
            "podSelector": fluent_bit,
        }],
        "ports": [{"protocol": "TCP", "port": 2020}],
    } in egress


FLUENT_BIT_DELIVERY_TEST = textwrap.dedent(
    """
    rule_files: [logging-delivery-rules.yml]
    evaluation_interval: 1m
    tests:
      - interval: 1m
        input_series:
          - series: 'up{job="fluent-bit",namespace="logging",pod="agent-drop",instance="drop:2020"}'
            values: '1+0x7'
          - series: 'up{job="fluent-bit",namespace="logging",pod="agent-retry",instance="retry:2020"}'
            values: '1+0x7'
          - series: 'up{job="fluent-bit",namespace="logging",pod="agent-healthy",instance="healthy:2020"}'
            values: '1+0x7'
          - series: 'up{job="fluent-bit",namespace="logging",pod="agent-down",instance="down:2020"}'
            values: '0+0x7'
          - series: 'up{job="fluent-bit",namespace="logging",pod="agent-empty",instance="empty:2020"}'
            values: '1+0x7'
          - series: 'fluentbit_output_proc_records_total{job="fluent-bit",instance="drop:2020",name="loki.0"}'
            values: '0+1x7'
          - series: 'fluentbit_output_proc_records_total{job="fluent-bit",instance="retry:2020",name="loki.0"}'
            values: '0+1x7'
          - series: 'fluentbit_output_proc_records_total{job="fluent-bit",instance="healthy:2020",name="loki.0"}'
            values: '0+1x7'
          - series: 'fluentbit_output_dropped_records_total{job="fluent-bit",namespace="logging",pod="agent-drop",name="loki.0"}'
            values: '0 0 3+0x5'
          - series: 'fluentbit_output_dropped_records_total{job="fluent-bit",namespace="logging",pod="agent-retry",name="loki.0"}'
            values: '0+0x7'
          - series: 'fluentbit_output_retries_failed_total{job="fluent-bit",namespace="logging",pod="agent-retry",name="loki.0"}'
            values: '0 0 2+0x5'
          - series: 'fluentbit_output_retries_total{job="fluent-bit",namespace="logging",pod="agent-healthy",name="loki.0"}'
            values: '0+1x7'
          - series: 'fluentbit_output_dropped_records_total{job="fluent-bit",namespace="logging",pod="agent-down",name="loki.0"}'
            values: '0 0 3+0x5'
        alert_rule_test:
          - eval_time: 7m
            alertname: FluentBitLokiDeliveryFailures
            exp_alerts:
              - exp_labels: {namespace: logging, pod: agent-drop, severity: warning, service: logging}
                exp_annotations:
                  summary: "Fluent Bit lost log delivery on agent-drop"
              - exp_labels: {namespace: logging, pod: agent-retry, severity: warning, service: logging}
                exp_annotations:
                  summary: "Fluent Bit lost log delivery on agent-retry"
          - eval_time: 7m
            alertname: FluentBitMetricsUnavailable
            exp_alerts:
              - exp_labels: {job: fluent-bit, namespace: logging, pod: agent-down, instance: 'down:2020', severity: warning, service: logging}
                exp_annotations:
                  summary: "Fluent Bit delivery metrics are unavailable"
              - exp_labels: {job: fluent-bit, namespace: logging, pod: agent-empty, instance: 'empty:2020', severity: warning, service: logging}
                exp_annotations:
                  summary: "Fluent Bit delivery metrics are unavailable"
      - interval: 1m
        alert_rule_test:
          - eval_time: 6m
            alertname: FluentBitMetricsUnavailable
            exp_alerts:
              - exp_labels: {job: fluent-bit, severity: warning, service: logging}
                exp_annotations:
                  summary: "Fluent Bit delivery metrics are unavailable"
    """
)


def test_promtool_fluent_bit_drops_and_missing_scrapes():
    name = "logging-delivery-rules.yml"
    _run_promtool({name: _rules_key(name)}, "logging-delivery.test.yml", FLUENT_BIT_DELIVERY_TEST)


def test_loki_alert_watches_the_deployed_statefulset():
    workload = next(d for d in _docs(LOKI) if d["kind"] == "StatefulSet")
    rule = _by_alert(_group(_rules_key("logging-delivery-rules.yml"), "logging-delivery"))["LokiUnavailable"]
    meta = workload["metadata"]
    assert f'namespace="{meta["namespace"]}",statefulset="{meta["name"]}"' in rule["expr"]
    assert rule["for"] == "10m"
    assert rule["labels"] == {"severity": "critical", "service": "logging"}


def test_promtool_loki_readiness_deletion_and_blind_exporter():
    name = "logging-delivery-rules.yml"
    body = textwrap.dedent(
        """
        rule_files:
          - logging-delivery-rules.yml
        evaluation_interval: 1m
        tests:
          - interval: 1m
            input_series:
              - series: 'up{job="kube-state-metrics"}'
                values: '1x19'
              - series: 'kube_statefulset_status_replicas_ready{job="kube-state-metrics",namespace="logging",statefulset="loki",instance="a"}'
                values: '0x11 1x7'
            alert_rule_test:
              - eval_time: 9m
                alertname: LokiUnavailable
                exp_alerts: []
              - eval_time: 11m
                alertname: LokiUnavailable
                exp_alerts:
                  - exp_labels: {namespace: logging, statefulset: loki, severity: critical, service: logging}
                    exp_annotations: {summary: "Loki has no ready replica"}
              - eval_time: 13m
                alertname: LokiUnavailable
                exp_alerts: []
          - interval: 1m
            input_series:
              - series: 'up{job="kube-state-metrics"}'
                values: '1x12 0x14'
              - series: 'kube_statefulset_status_replicas_ready{job="kube-state-metrics",namespace="other",statefulset="loki"}'
                values: '1x27'
            alert_rule_test:
              - eval_time: 11m
                alertname: LokiUnavailable
                exp_alerts:
                  - exp_labels: {namespace: logging, statefulset: loki, severity: critical, service: logging}
                    exp_annotations: {summary: "Loki has no ready replica"}
              - eval_time: 25m
                alertname: LokiUnavailable
                exp_alerts: []
          - interval: 1m
            input_series:
              - series: 'up{job="kube-state-metrics"}'
                values: '1x12'
            alert_rule_test:
              - eval_time: 11m
                alertname: LokiUnavailable
                exp_alerts: []
        """
    )
    _run_promtool({name: _rules_key(name)}, "loki-readiness.test.yml", body)


POD_NOT_READY_TEST = textwrap.dedent(
    """
    rule_files:
      - enclii-alerts.yml
      - alert-delivery-rules.yml
    evaluation_interval: 30s
    tests:
      - interval: 1m
        input_series:
          # A running pod that is not ready: fires.
          - series: 'kube_pod_status_ready{namespace="crea-map",pod="crea-map-web-1",condition="true"}'
            values: '0x30'
          - series: 'kube_pod_status_phase{namespace="crea-map",pod="crea-map-web-1",phase="Running"}'
            values: '1x30'
          - series: 'kube_pod_status_phase{namespace="crea-map",pod="crea-map-web-1",phase="Succeeded"}'
            values: '0x30'
          # A Completed CronJob pod: never fires.
          - series: 'kube_pod_status_ready{namespace="crea-map",pod="recordatorios-29000000-abcde",condition="true"}'
            values: '0x30'
          - series: 'kube_pod_status_phase{namespace="crea-map",pod="recordatorios-29000000-abcde",phase="Succeeded"}'
            values: '1x30'
          # A Job pod that ended in Error: never fires.
          - series: 'kube_pod_status_ready{namespace="crea-sim",pod="sim-run-xyz12",condition="true"}'
            values: '0x30'
          - series: 'kube_pod_status_phase{namespace="crea-sim",pod="sim-run-xyz12",phase="Failed"}'
            values: '1x30'
          # Rule files: two from git, one added by hand, and rules-eval's own.
          - series: 'prometheus_rule_group_rules{job="prometheus",rule_group="/etc/prometheus/rules/enclii-alerts.yml;kubernetes-resources"}'
            values: '6x30'
          - series: 'prometheus_rule_group_rules{job="prometheus",rule_group="/etc/prometheus/rules/alert-delivery-rules.yml;alert-delivery"}'
            values: '4x30'
          - series: 'prometheus_rule_group_rules{job="prometheus",rule_group="/etc/prometheus/rules/ecosystem-alerts.yml;ecosystem.pod_health"}'
            values: '3x30'
          - series: 'prometheus_rule_group_rules{job="rules-eval",rule_group="/etc/prometheus/rules/prometheus-rules-eval-rulefiles-0/data-postgres-ha-rules.yaml;postgres-ha"}'
            values: '5x30'
        alert_rule_test:
          - eval_time: 10m
            alertname: PodNotReady
            exp_alerts:
              - exp_labels: {severity: warning, namespace: crea-map, pod: crea-map-web-1, condition: "true"}
                exp_annotations: {summary: "Pod not ready"}
          - eval_time: 20m
            alertname: PrometheusRuleFileNotInGit
            exp_alerts:
              - exp_labels:
                  severity: warning
                  service: prometheus
                  category: alerting-pipeline
                  rule_group: "/etc/prometheus/rules/ecosystem-alerts.yml;ecosystem.pod_health"
                exp_annotations:
                  summary: "Prometheus evaluates a rule file that is not in git: /etc/prometheus/rules/ecosystem-alerts.yml;ecosystem.pod_health"
    """
).lstrip()


def test_promtool_pod_not_ready_and_rule_file_guard():
    _run_promtool(
        {
            "enclii-alerts.yml": _rules_key("enclii-alerts.yml"),
            "alert-delivery-rules.yml": _rules_key("alert-delivery-rules.yml"),
        },
        "pod-not-ready.test.yml",
        POD_NOT_READY_TEST,
    )


def test_wal_queue_alerts_use_real_pending_bytes_and_signal_blindness():
    rules = _rules_key("postgres-wal-archive-rules.yml")
    group = _group(rules, "postgres-wal-archive")
    by_name = {r["alert"]: r for r in group if r.get("alert", "").startswith("PostgresWALQueue")}
    assert set(by_name) == {"PostgresWALQueueBlind", "PostgresWALQueueGrowing", "PostgresWALQueuePressure"}
    assert "pg_archive_queue_ready_bytes" in by_name["PostgresWALQueuePressure"]["expr"]
    assert "unmatched_files" in by_name["PostgresWALQueueBlind"]["expr"]


def test_promtool_wal_queue_missing_empty_lag_and_pressure():
    key = "postgres-wal-archive-rules.yml"
    rules = _group(_rules_key(key), "postgres-wal-archive")
    cases = []
    for mode in ("empty", "missing", "lag", "pressure"):
        values = {
            "ready_bytes": 536870912 if mode == "pressure" else 0,
            "ready_files": 32 if mode == "pressure" else 0,
            "oldest_seconds": 180 if mode == "lag" else 0,
            "observed_seconds": "0+30", "unmatched_files": 0, "position_bytes": 900000,
        }
        series = [
            {"series": 'pg_archive_queue_' + k + '{job="postgres"}', "values": f"{v}x12"}
            for k, v in values.items() if mode != "missing"
        ]
        alerts = []
        for suffix, modes in (("Blind", {"missing"}), ("Growing", {"lag", "pressure"}), ("Pressure", {"pressure"})):
            name = "PostgresWALQueue" + suffix
            rule = next(r for r in rules if r.get("alert") == name)
            expected = {"exp_labels": dict(rule["labels"], job="postgres"),
                        "exp_annotations": {"summary": rule["annotations"]["summary"]}}
            alerts.append({"eval_time": "5m", "alertname": name, "exp_alerts": [expected] if mode in modes else []})
        cases.append({"interval": "30s", "input_series": series, "alert_rule_test": alerts})
    body = yaml.safe_dump({"rule_files": [key], "evaluation_interval": "30s", "tests": cases})
    _run_promtool({key: _rules_key(key)}, "wal-queue.test.yml", body)


def test_loki_disk_recovery_deletes_only_the_cache_and_old_quarantines(tmp_path):
    """Runs the init container's own script against a stand-in /loki volume."""
    sts, = [doc for doc in _docs(LOKI) if doc["kind"] == "StatefulSet"]
    inits = sts["spec"]["template"]["spec"]["initContainers"]
    recovery, = [init for init in inits if init["name"] == "disk-recovery"]
    shell, script = recovery["command"][:3], recovery["command"][3]
    assert shell == ["/bin/sh", "-eu", "-c"]

    volume = tmp_path / "loki"
    doomed = (
        "tsdb-cache/index_20809/fake/a.tsdb",
        "quarantine/2026-09-23-index_20678-eof/table",
        "tsdb-index/wal.quarantined-2026-10-13-tsdb-wal-checksum/00000000",
    )
    kept = (
        "chunks/fake/chunk",
        "chunks/index/index_20809/fake/a.tsdb.gz",
        "compactor/state",
        "tsdb-index/wal/filesystem_2026-03-20/1/00000000",
        "tsdb-index/multitenant/index_20809/a.tsdb",
        "wal/00000000",
        ".wal-quarantine-2026-10-13-tsdb-wal-checksum",
        ".index-quarantine-2026-09-23-index_20678-eof",
    )
    for name in doomed + kept:
        (volume / name).parent.mkdir(parents=True, exist_ok=True)
        (volume / name).write_text(name)

    def run() -> str:
        done = subprocess.run([*shell, script.replace("/loki", str(volume))], capture_output=True, text=True, timeout=30)
        assert done.returncode == 0, done.stderr
        return done.stdout

    def files() -> set[str]:
        return {str(path.relative_to(volume)) for path in volume.rglob("*") if path.is_file()}

    run()
    marker = files() - set(kept)
    assert marker == {".disk-recovery-2026-12-25-volume-full"}
    assert set(kept) <= files()

    # A later start must not delete the cache Loki has rebuilt.
    (volume / doomed[0]).parent.mkdir(parents=True)
    (volume / doomed[0]).write_text("rebuilt")
    assert "already applied" in run()
    assert doomed[0] in files()


def test_loki_chunk_recovery_deletes_only_chunks_past_retention(tmp_path):
    """Runs the init container's own script against a stand-in /loki volume."""
    sts, = [doc for doc in _docs(LOKI) if doc["kind"] == "StatefulSet"]
    inits = sts["spec"]["template"]["spec"]["initContainers"]
    # It runs last: disk-recovery first frees what holds no data at all.
    assert [init["name"] for init in inits][-2:] == ["disk-recovery", "chunk-recovery"]
    recovery = inits[-1]
    shell, script = recovery["command"][:3], recovery["command"][3]
    assert shell == ["/bin/sh", "-eu", "-c"]
    # The age it deletes at is the configured retention, in minutes.
    config, = [doc for doc in _docs(LOKI) if doc["kind"] == "ConfigMap"]
    assert "retention_period: 24h" in next(iter(config["data"].values()))
    assert "RETENTION_MINUTES=1440" in script

    volume = tmp_path / "loki"
    old_chunks = ("chunks/fake/40cbe34ea9cfa5d1/old-chunk", "chunks/fake/fd0b932d5f2d6352/old-chunk")
    fresh_chunk = "chunks/fake/40cbe34ea9cfa5d1/fresh-chunk"
    kept_old = (
        "chunks/index/index_20809/fake/a.tsdb.gz",
        "chunks/index/delete_requests/delete_requests.gz",
        "compactor/state",
        "tsdb-index/wal/filesystem_2026-03-20/1/00000000",
        "tsdb-index/multitenant/index_20809/a.tsdb",
        "wal/00000000",
        ".disk-recovery-2026-12-25-volume-full",
    )
    two_days_ago = time.time() - 2 * 24 * 3600
    for name in old_chunks + kept_old + (fresh_chunk,):
        (volume / name).parent.mkdir(parents=True, exist_ok=True)
        (volume / name).write_text(name)
        if name != fresh_chunk:
            os.utime(volume / name, (two_days_ago, two_days_ago))

    def run() -> str:
        done = subprocess.run([*shell, script.replace("/loki", str(volume))], capture_output=True, text=True, timeout=30)
        assert done.returncode == 0, done.stderr
        return done.stdout

    def files() -> set[str]:
        return {str(path.relative_to(volume)) for path in volume.rglob("*") if path.is_file()}

    out = run()
    assert "deleted 2 chunk files" in out and "kept 1" in out
    assert files() == set(kept_old) | {fresh_chunk, ".chunk-recovery-2026-12-25-chunks-past-retention"}

    # A later start must not delete what Loki has written since, however old it grows.
    (volume / old_chunks[0]).write_text("written later")
    os.utime(volume / old_chunks[0], (two_days_ago, two_days_ago))
    assert "already applied" in run()
    assert old_chunks[0] in files()
