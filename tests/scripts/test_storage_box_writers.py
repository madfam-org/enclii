"""
Guard: the Storage Box writers (internal-devops RFC 0102, IR-7 and IR-10) stay
safe for the production database and honest on the Storage Box page.

Run with:
    pytest tests/scripts/test_storage_box_writers.py -v

WHY
===
- pgBackRest treats ANY repo2-* option as "repo2 exists", and a half-configured
  repo2 fails every command, archive-push to repo1 (R2) included. So no repo2
  option may ever sit in the shared pgbackrest-config.yaml; repo2 comes only
  from the Secrets Enclii's enrollment creates.
- Those Secrets must not exist before enrollment. ESO 0.9.11 (the pinned
  chart) renders a missing template key as "<no value>" instead of failing, so
  every Vault value must come through an explicit `data` entry, which fails the
  whole sync while the property is missing. Never `dataFrom`.
- The subaccount password stays in Vault: no ExternalSecret projects it.
- The Storage Box page (switchyard-api) finds a writer's reports by the pod
  label and container name below; the manifests must use the same ones.

See docs/runbooks/STORAGE_BOX_WRITERS.md.
"""
from __future__ import annotations

import re
from pathlib import Path

import yaml

REPO_ROOT = Path(__file__).resolve().parents[2]
PLATFORM_INFRA = REPO_ROOT / "infra" / "k8s" / "platform-infra"
BACKUP = REPO_ROOT / "infra" / "k8s" / "production" / "backup"
WRITER_GO = REPO_ROOT / "apps" / "switchyard-api" / "internal" / "api" / "operator_provider_hetzner_storage_writer.go"
FRESHNESS_GO = REPO_ROOT / "apps" / "switchyard-api" / "internal" / "api" / "operator_provider_hetzner_storage_freshness.go"

REPO2_EXTERNAL_SECRETS = PLATFORM_INFRA / "pgbackrest-repo2.externalsecret.yaml"
CLUSTER_STATE = BACKUP / "storage-box-cluster-state.yaml"

# The properties a writer's credential may project. Never the password.
PROJECTABLE = {"host", "username", "cipher_pass", "private_key", "public_key", "known_hosts"}


def docs(path: Path) -> list[dict]:
    return [d for d in yaml.safe_load_all(path.read_text()) if isinstance(d, dict)]


def go_const(path: Path, pattern: str) -> set[str]:
    return set(re.findall(pattern, path.read_text()))


def external_secrets() -> list[dict]:
    return [d for path in (REPO2_EXTERNAL_SECRETS, CLUSTER_STATE) for d in docs(path) if d.get("kind") == "ExternalSecret"]


def test_shared_pgbackrest_config_names_no_second_repository():
    conf = next(d for d in docs(PLATFORM_INFRA / "pgbackrest-config.yaml") if d.get("kind") == "ConfigMap")["data"]["pgbackrest.conf"]
    offending = [
        line.strip()
        for line in conf.splitlines()
        if not line.strip().startswith("#") and re.match(r"\s*repo([2-9]|\d{2,})-", line)
    ]
    assert not offending, f"repo2+ options belong in the enrollment Secret, never in pgbackrest-config.yaml: {offending}"


def test_writer_secrets_come_only_from_explicit_vault_properties():
    prefixes = go_const(WRITER_GO, r'VaultPrefix:\s+"(storage_box_[a-z_]+_)"')
    assert prefixes == {"storage_box_pgbackrest_", "storage_box_cluster_state_"}, prefixes
    seen = set()
    for es in external_secrets():
        name = es["metadata"]["name"]
        spec = es["spec"]
        assert "dataFrom" not in spec, f"{name}: dataFrom would let a missing property render as <no value>"
        assert spec["secretStoreRef"]["name"] == "vault-store", name
        assert spec["target"]["deletionPolicy"] == "Retain", name
        inputs = set()
        for entry in spec["data"]:
            ref = entry["remoteRef"]
            assert ref["key"] == "secret/enclii", name
            prefix = next((p for p in prefixes if ref["property"].startswith(p)), None)
            assert prefix, f"{name}: {ref['property']} is not a writer property"
            suffix = ref["property"][len(prefix):]
            assert suffix in PROJECTABLE, f"{name}: {ref['property']} must not reach the cluster"
            inputs.add(entry["secretKey"])
            seen.add(ref["property"])
        template = (spec["target"].get("template") or {}).get("data") or {}
        for key, value in template.items():
            for used in re.findall(r"{{\s*\.([A-Za-z0-9_]+)\s*}}", str(value)):
                assert used in inputs, f"{name}: template key {key} reads .{used}, which no data entry provides"
    assert not any(p.endswith("_password") for p in seen)


def test_repo2_env_secret_sets_only_repo2_options_and_its_key_files_exist():
    by_name = {es["metadata"]["name"]: es for es in external_secrets()}
    env = by_name["pgbackrest-repo2"]["spec"]["target"]["template"]["data"]
    assert all(k.startswith("PGBACKREST_REPO2_") for k in env), sorted(env)
    for option in ("TYPE", "PATH", "SFTP_HOST", "SFTP_HOST_USER", "SFTP_PRIVATE_KEY_FILE", "SFTP_KNOWN_HOST", "CIPHER_TYPE", "CIPHER_PASS"):
        assert f"PGBACKREST_REPO2_{option}" in env, option
    assert env["PGBACKREST_REPO2_TYPE"] == "sftp"
    assert env["PGBACKREST_REPO2_SFTP_HOST_KEY_CHECK_TYPE"] == "strict", "host keys are pinned at enrollment"
    files = by_name["pgbackrest-repo2-ssh"]["spec"]["target"]["template"]["data"]
    for option in ("SFTP_PRIVATE_KEY_FILE", "SFTP_PUBLIC_KEY_FILE", "SFTP_KNOWN_HOST"):
        path = env[f"PGBACKREST_REPO2_{option}"]
        assert path.startswith("/etc/pgbackrest-repo2/") and path.rsplit("/", 1)[1] in files, path


def test_cluster_state_writer_reports_where_the_page_reads():
    label = go_const(FRESHNESS_GO, r'storageBoxPodStreamLabel\s*=\s*"([^"]+)"')
    container = go_const(FRESHNESS_GO, r'storageBoxWriterContainer\s*=\s*"([^"]+)"')
    assert label == {"enclii.dev/storage-box-stream"} and container == {"writer"}
    cron = next(d for d in docs(CLUSTER_STATE) if d.get("kind") == "CronJob")
    pod = cron["spec"]["jobTemplate"]["spec"]["template"]
    assert pod["metadata"]["labels"]["enclii.dev/storage-box-stream"] == "cluster-state"
    writer = next(c for c in pod["spec"]["containers"] if c["name"] == "writer")
    assert writer.get("terminationMessagePolicy", "File") == "File"
    assert cron["spec"]["successfulJobsHistoryLimit"] >= 2, "the page reads the kept Jobs"
    secret_volumes = [v for v in pod["spec"]["volumes"] if "secret" in v]
    assert secret_volumes and all(v["secret"].get("optional") for v in secret_volumes), "a run before enrollment must start and write nothing"
    fetch = next(c for c in pod["spec"]["initContainers"] if c["name"] == "fetch")
    fetch_mounts = {m["name"] for m in fetch["volumeMounts"]}
    host_only = next(v for v in pod["spec"]["volumes"] if v["name"] in fetch_mounts and "secret" in v)
    assert [i["key"] for i in host_only["secret"]["items"]] == ["host"], "the R2 fetch never sees the writer key"


def test_writers_can_reach_the_box_on_its_ssh_port():
    policies = docs(REPO_ROOT / "infra" / "k8s" / "policies" / "data-network-policies.yaml")
    egress = next(p for p in policies if p["metadata"]["name"] == "storage-box-cluster-state-egress")
    ports = {port["port"] for rule in egress["spec"]["egress"] for port in rule.get("ports", [])}
    assert {23, 443, 53} <= ports
    base = docs(REPO_ROOT / "infra" / "k8s" / "base" / "network-policies.yaml")
    api = next(p for p in base if p["metadata"]["name"] == "switchyard-api-storage-box-egress")
    assert [port["port"] for rule in api["spec"]["egress"] for port in rule["ports"]] == [23]


def test_postgres_loads_repo2_only_from_optional_secrets():
    pod = next(d for d in docs(PLATFORM_INFRA / "postgres.yaml") if d.get("kind") == "Deployment")["spec"]["template"]["spec"]
    volumes = {v["name"]: v for v in pod["volumes"]}
    ssh = volumes["pgbackrest-repo2-ssh"]["secret"]
    assert ssh["secretName"] == "pgbackrest-repo2-ssh" and ssh["optional"] is True  # pragma: allowlist secret -- Secret object name, not a credential
    for name in ("postgres", "pgbackrest"):
        container = next(c for c in pod["containers"] if c["name"] == name)
        refs = [e["secretRef"] for e in container.get("envFrom", []) if "secretRef" in e]
        repo2 = [r for r in refs if r["name"] == "pgbackrest-repo2"]
        assert repo2 and repo2[0].get("optional") is True, f"{name}: repo2 must stay optional so Postgres starts before enrollment"
        mounts = {m["name"]: m for m in container["volumeMounts"]}
        assert mounts["pgbackrest-repo2-ssh"]["mountPath"] == "/etc/pgbackrest-repo2"
        assert mounts["pgbackrest-repo2-ssh"].get("readOnly") is True
        assert not any(e.get("name", "").startswith("PGBACKREST_REPO2_") for e in container.get("env", [])), \
            f"{name}: a repo2 option outside the Secret would configure repo2 before enrollment"


def test_repo2_writer_reports_where_the_page_reads_and_only_when_it_wrote():
    docs_ = docs(PLATFORM_INFRA / "pgbackrest-cronjobs.yaml")
    cron = next(d for d in docs_ if d.get("kind") == "CronJob" and d["metadata"]["name"] == "pgbackrest-backup-repo2")
    pod = cron["spec"]["jobTemplate"]["spec"]["template"]
    assert pod["metadata"]["labels"]["enclii.dev/storage-box-stream"] == "pgbackrest"
    assert [c["name"] for c in pod["spec"]["containers"]] == ["writer"]
    enrollment = next(v for v in pod["spec"]["volumes"] if v["name"] == "enrollment")["secret"]
    assert enrollment["optional"] is True and [i["key"] for i in enrollment["items"]] == ["PGBACKREST_REPO2_TYPE"]
    script = next(d for d in docs_ if d.get("kind") == "ConfigMap")["data"]["backup-repo2.sh"]
    assert script.rstrip().splitlines()[-2].startswith("report "), "the write is reported last, after the backup"
    assert "--repo=2" in script
    assert cron["spec"]["timeZone"] == "Etc/UTC"
    assert cron["spec"]["schedule"] == "30 3 * * *"
    assert cron["spec"]["concurrencyPolicy"] == "Forbid"


def test_public_postgres_policy_never_opens_the_storage_port():
    # The destination-specific companion must be reviewed in private first.
    policies = docs(REPO_ROOT / "infra" / "k8s" / "policies" / "data-network-policies.yaml")
    policy = next(p for p in policies if p["metadata"]["name"] == "postgres-egress")
    assert policy["spec"]["podSelector"] == {"matchLabels": {"app": "postgres"}}
    ports = set()
    for rule in policy["spec"]["egress"]:
        assert rule.get("ports"), "an omitted or empty port list allows all ports"
        for port in rule["ports"]:
            assert "endPort" not in port
            ports.add((port.get("protocol", "TCP"), port["port"]))
    assert ports == {("UDP", 53), ("TCP", 80), ("TCP", 443)}


def test_repo2_declares_external_secret_operator_defaults():
    """Keep Argo comparing the full references, including admission defaults."""
    docs = list(yaml.safe_load_all(REPO2_EXTERNAL_SECRETS.read_text()))
    assert {doc["metadata"]["name"] for doc in docs} == {"pgbackrest-repo2", "pgbackrest-repo2-ssh"}
    for doc in docs:
        spec = doc["spec"]
        assert spec["target"]["template"]["mergePolicy"] == "Replace"
        assert len(spec["data"]) == 3
        for item in spec["data"]:
            ref = item["remoteRef"]
            assert ref["conversionStrategy"] == "Default"
            assert ref["decodingStrategy"] == "None"
            assert ref["metadataPolicy"] == "None"


def test_cluster_state_declares_reference_defaults_without_a_template():
    secret, = [doc for doc in docs(CLUSTER_STATE) if doc["kind"] == "ExternalSecret"]
    spec = secret["spec"]
    assert "template" not in spec["target"]
    assert len(spec["data"]) == 4
    for entry in spec["data"]:
        ref = entry["remoteRef"]
        assert ref["conversionStrategy"] == "Default"
        assert ref["decodingStrategy"] == "None"
        assert ref["metadataPolicy"] == "None"


def test_async_archiving_never_discards_a_batch_on_queue_overflow():
    """Finite queue caps may acknowledge a segment before either copy exists."""
    config = next(d for d in docs(PLATFORM_INFRA / "pgbackrest-config.yaml") if d.get("kind") == "ConfigMap")
    settings = config["data"]["pgbackrest.conf"]
    assert re.search(r"(?m)^\s*archive-async\s*=\s*y\s*$", settings)
    assert not re.search(r"(?im)^\s*archive-(?:push-)?queue-max\s*=", settings)
    pod = next(d for d in docs(PLATFORM_INFRA / "postgres.yaml") if d["kind"] == "Deployment")["spec"]["template"]["spec"]
    for container in pod["containers"]:
        names = {entry["name"] for entry in container.get("env", [])}
        assert not names.intersection({"PGBACKREST_ARCHIVE_PUSH_QUEUE_MAX", "PGBACKREST_ARCHIVE_QUEUE_MAX"})
        assert not re.search(r"--archive-(?:push-)?queue-max", str(container.get("args", [])))
