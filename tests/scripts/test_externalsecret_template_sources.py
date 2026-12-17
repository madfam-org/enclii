"""
Guard: an ExternalSecret template reads only keys that explicit `data`
entries provide, never keys from a `dataFrom` extract.

Run with:
    pytest tests/scripts/test_externalsecret_template_sources.py -v

WHY
===
The External Secrets Operator this repo pins (chart 0.9.11,
infra/argocd/apps/external-secrets.yaml) parses v2 templates without
`missingkey=error` (pkg/template/v2/template.go). A template key that the
provider data does not hold renders as the literal string "<no value>", the
sync succeeds and the Secret is created. With `dataFrom.extract`, every
property of the Vault path is template input, so a property that was never
written, or was removed, produces a Secret holding "<no value>" instead of
failing. Until 2026-12-16 enclii-db-backup-credentials did exactly that, under
a header promising SecretSyncedError before the first submit.

An explicit `data` entry whose property is missing fails the whole sync. So a
value that must exist comes through a `data` entry, and the template, if any,
reads only those entries' secretKeys.
"""
from __future__ import annotations

import re
from pathlib import Path

import yaml

REPO_ROOT = Path(__file__).resolve().parents[2]
SKIP_DIRS = {"node_modules", ".git", "golden", ".next", "dist"}

# {{ .key }}, {{ .key | filter }}, {{ index . "key" }}
DOT_KEY = re.compile(r"{{-?\s*\.([A-Za-z0-9_]+)")
INDEX_KEY = re.compile(r"""index\s+\.\s+["']([^"']+)["']""")


def manifest_files() -> list[Path]:
    out = []
    for path in REPO_ROOT.rglob("*.y*ml"):
        if SKIP_DIRS.intersection(path.relative_to(REPO_ROOT).parts):
            continue
        if path.suffix in (".yaml", ".yml"):
            out.append(path)
    return out


def external_secrets(path: Path) -> list[dict]:
    text = path.read_text(errors="replace")
    if "kind: ExternalSecret" not in text:
        return []
    try:
        docs = list(yaml.safe_load_all(text))
    except yaml.YAMLError:
        return []
    return [d for d in docs if isinstance(d, dict) and d.get("kind") == "ExternalSecret"]


def template_keys(template: dict) -> set[str]:
    keys: set[str] = set()
    for section in ("data", "stringData"):
        for value in (template.get(section) or {}).values():
            keys |= set(DOT_KEY.findall(str(value)))
            keys |= set(INDEX_KEY.findall(str(value)))
    return keys


def problems(es: dict) -> list[str]:
    spec = es.get("spec") or {}
    template = (spec.get("target") or {}).get("template") or {}
    if not template:
        return []
    name = (es.get("metadata") or {}).get("name", "?")
    out = []
    if template.get("templateFrom"):
        out.append(f"{name}: templateFrom cannot be checked here; inline the template")
    provided = {entry.get("secretKey") for entry in spec.get("data") or []}
    missing = sorted(template_keys(template) - provided)
    if missing:
        source = "a dataFrom extract" if spec.get("dataFrom") else "nothing"
        out.append(
            f"{name}: template reads {missing} from {source}; a missing Vault property would render as "
            f"'<no value>' (ESO 0.9.11) instead of failing the sync. Map each one with an explicit data entry."
        )
    return out


def test_every_template_reads_only_explicit_data_entries():
    found = []
    checked = 0
    for path in manifest_files():
        for es in external_secrets(path):
            checked += 1
            found += [f"{path.relative_to(REPO_ROOT)}: {p}" for p in problems(es)]
    assert checked > 10, "the scan found almost no ExternalSecrets; the walk is broken"
    assert not found, "\n".join(found)


def test_finder_catches_a_template_over_an_extract():
    es = {
        "kind": "ExternalSecret",
        "metadata": {"name": "fixture"},
        "spec": {
            "target": {"template": {"engineVersion": "v2", "data": {"A": "{{ .vault_prop }}", "B": '{{ index . "other" }}'}}},
            "dataFrom": [{"extract": {"key": "secret/fixture"}}],
        },
    }
    found = problems(es)
    assert found and "['other', 'vault_prop']" in found[0] and "dataFrom" in found[0]

    es["spec"].pop("dataFrom")
    es["spec"]["data"] = [
        {"secretKey": "vault_prop", "remoteRef": {"key": "secret/fixture", "property": "vault_prop"}},  # pragma: allowlist secret -- fixture Secret key name, not a credential
        {"secretKey": "other", "remoteRef": {"key": "secret/fixture", "property": "other"}},  # pragma: allowlist secret -- fixture Secret key name, not a credential
    ]
    assert problems(es) == []
    es["spec"]["target"]["template"]["data"]["C"] = "{{ .vault_prop | upper }}-{{ .unknown }}"
    assert "unknown" in problems(es)[0]
