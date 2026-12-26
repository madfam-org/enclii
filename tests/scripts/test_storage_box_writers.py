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
ARCHIVE = REPO_ROOT / "scripts/templates/storage-box-archive.yaml"

# The properties a writer's credential may project. Never the password.
PROJECTABLE = {"host", "username", "cipher_pass", "private_key", "public_key", "known_hosts"}


def docs(path: Path) -> list[dict]:
    return [d for d in yaml.safe_load_all(path.read_text()) if isinstance(d, dict)]


def go_const(path: Path, pattern: str) -> set[str]:
    return set(re.findall(pattern, path.read_text()))


def external_secrets() -> list[dict]:
    return [d for path in (REPO2_EXTERNAL_SECRETS, CLUSTER_STATE, ARCHIVE) for d in docs(path) if d.get("kind") == "ExternalSecret"]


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
    assert prefixes == {"storage_box_pgbackrest_", "storage_box_cluster_state_", "storage_box_labspace_archives_"}, prefixes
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


def test_archive_template_is_inert_and_isolated():
    es, policy, job = docs(ARCHIVE)
    assert [d["kind"] for d in (es, policy, job)] == ["ExternalSecret", "NetworkPolicy", "Job"]
    assert all(d["metadata"]["namespace"] == "data" for d in (es, policy, job))
    projection = es["spec"]
    assert "template" not in projection["target"]
    assert {row["secretKey"]: row["remoteRef"]["property"] for row in projection["data"]} == {
        "host": "storage_box_labspace_archives_host",
        "username": "storage_box_labspace_archives_username",
        "id_ed25519": "storage_box_labspace_archives_private_key",
        "known_hosts": "storage_box_labspace_archives_known_hosts",
    }
    assert job["spec"]["suspend"] and job["spec"]["backoffLimit"] == 0
    assert job["spec"]["activeDeadlineSeconds"] <= 900
    pod = job["spec"]["template"]
    assert pod["metadata"]["labels"]["enclii.dev/storage-box-stream"] == "labspace-archives"
    labels = policy["spec"]["podSelector"]["matchLabels"]
    assert labels and labels.items() <= pod["metadata"]["labels"].items()
    assert policy["spec"]["ingress"] == []
    assert {p["port"] for rule in policy["spec"]["egress"] for p in rule["ports"]} == {23, 53}
    spec = pod["spec"]
    assert not spec["automountServiceAccountToken"] and spec["restartPolicy"] == "Never"
    assert spec["securityContext"]["runAsNonRoot"]
    assert not spec.get("initContainers")
    writer, = spec["containers"]
    assert writer["name"] == "writer" and "@sha256:" in writer["image"]
    assert writer["stdin"] and writer["stdinOnce"] and not writer["tty"]
    assert writer["terminationMessagePolicy"] == "File"
    assert writer["securityContext"]["readOnlyRootFilesystem"]
    assert not writer["securityContext"]["allowPrivilegeEscalation"]
    assert writer["securityContext"]["capabilities"]["drop"] == ["ALL"]
    assert all(not env["value"] for env in writer["env"] if env["name"] != "HOME")
    volumes = {item["name"]: item for item in spec["volumes"]}
    assert volumes["work"]["emptyDir"]["medium"] == "Memory"
    assert volumes["box"]["secret"]["secretName"] == projection["target"]["name"]
    assert not volumes["box"]["secret"]["optional"]


def test_private_archive_round_trip(tmp_path):
    """Run the actual writer against an offline SFTP stand-in. No cluster or credentials."""
    import hashlib
    import json
    import os
    import subprocess
    import sys

    batch = "2026-01-02"
    root = tmp_path / "batch"
    root.mkdir()
    payload = b"test archive\x00data\n"
    (root / "fixture.txt").write_bytes(payload)
    index = f"{hashlib.sha256(payload).hexdigest()}  fixture.txt\n"
    (root / "SHA256SUMS").write_text(index)
    cmd = [sys.executable, str(REPO_ROOT / "scripts/prepare-storage-box-archive.py"), str(root), "--batch", batch]

    def prepare(*args, ok=True):
        result = subprocess.run([*cmd, *args], capture_output=True, timeout=20)
        assert (result.returncode == 0) == ok
        if not ok:
            assert not result.stdout
        return result.stdout

    plan = json.loads(prepare())
    assert plan["files"] == 1 and "fixture" not in str(plan)
    digest = plan["packet_sha256"]
    packet = prepare("--emit-reviewed", digest)
    assert hashlib.sha256(packet).hexdigest() == digest
    prepare("--emit-reviewed", "0" * 64, ok=False)
    destination = tmp_path / "redirect"
    with destination.open("wb") as output:
        result = subprocess.run([*cmd, "--emit-reviewed", digest], stdout=output, stderr=subprocess.PIPE, timeout=20)
    assert result.returncode != 0 and destination.stat().st_size == 0
    (root / "fixture.txt").write_bytes(b"changed")
    prepare(ok=False)
    (root / "fixture.txt").write_bytes(payload)
    (root / "SHA256SUMS").write_text(index * 2)
    prepare(ok=False)
    (root / "SHA256SUMS").write_text(index.replace("fixture.txt", "../fixture.txt"))
    prepare(ok=False)
    (root / "SHA256SUMS").write_text(index)
    (root / "extra").symlink_to(root / "fixture.txt")
    prepare(ok=False)

    box = tmp_path / "box"
    box.mkdir()
    for filename, value in {"host": "box.example.test", "username": "example",
                             "id_ed25519": "fixture", "known_hosts": "fixture"}.items():
        (box / filename).write_text(value)
    remote = tmp_path / "remote"
    remote.mkdir()
    fake = tmp_path / "fixture-sftp"
    fake.write_text("""#!/bin/sh
set -eu
case "$*" in *StrictHostKeyChecking=yes*UserKnownHostsFile=*known_hosts*) ;; *) exit 2 ;; esac
while [ "$1" != -b ]; do shift; done
dir="$REMOTE"
while read -r op a b; do
  case "$op" in
    mkdir) mkdir "$dir/$a" ;;
    cd) dir="$dir/$a"; test -d "$dir" ;;
    put) cp "$a" "$dir/$b" ;;
    get) cp "$dir/$a" "$b" ;;
    *) exit 3 ;;
  esac
done < "$2"
""")
    fake.chmod(0o700)
    writer = docs(ARCHIVE)[-1]["spec"]["template"]["spec"]["containers"][0]
    script, = writer["args"]
    assert script.count("sftp -q") == 1
    # Use only the fixture executable. Never invoke a system transport.
    script = script.replace("sftp -q", '"$FAKE" -q').replace("/box/", '"$BOX"/')
    script = script.replace("/work", '"$WORK"').replace("/dev/termination-log", '"$REPORT"')

    def run(label, mode, data=packet, date=batch, ok=True):
        work = tmp_path / label
        work.mkdir()
        report = work / "report"
        result = subprocess.run(
            ["sh", "-c", script], input=data, capture_output=True, timeout=15,
            env=dict(PATH=os.environ["PATH"], FAKE=str(fake), BOX=str(box), REMOTE=str(remote),
                     WORK=str(work), REPORT=str(report), MODE=mode, PACKET_SHA256=digest, BATCH=date),
        )
        assert not result.stdout
        assert payload not in result.stderr
        assert (result.returncode == 0) == ok, result.stderr
        assert report.exists() == ok
        return json.loads(report.read_text()) if ok else None

    run("wrong-date", "publish", date="../other", ok=False)
    run("truncated", "publish", data=packet[:-1], ok=False)
    run("wrong-mode", "replace", ok=False)
    assert not list(remote.iterdir())
    success = run("first", "publish")
    assert success["verified"] and success["wrote"] == batch
    run("collision", "publish", ok=False)
    check = run("check", "verify")
    assert check["verified"] and "wrote" not in check
    assert (remote / batch / "fixture.txt").read_bytes() == payload
    (remote / batch / "fixture.txt").write_bytes(b"broken")
    run("corruption", "verify", ok=False)
    assert (remote / batch / "fixture.txt").read_bytes() == b"broken"
