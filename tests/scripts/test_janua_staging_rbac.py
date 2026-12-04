"""Keep Janua's inert inventory access bound to the released Switchyard identity."""

from pathlib import Path

import yaml


RBAC_DIRECTORY = Path(__file__).resolve().parents[2] / "infra/k8s/cross-namespace-rbac"


def test_janua_inert_inventory_permissions_remain_namespace_scoped():
    kustomization = yaml.safe_load((RBAC_DIRECTORY / "kustomization.yaml").read_text())
    assert "namespace" not in kustomization
    assert "janua-staging.yaml" in kustomization["resources"]

    role, binding = yaml.safe_load_all((RBAC_DIRECTORY / "janua-staging.yaml").read_text())
    assert role["kind"] == "Role"
    assert binding["kind"] == "RoleBinding"
    assert role["metadata"]["namespace"] == binding["metadata"]["namespace"] == "janua-staging"
    assert binding["roleRef"] == {
        "apiGroup": "rbac.authorization.k8s.io",
        "kind": "Role",
        "name": role["metadata"]["name"],
    }
    assert binding["subjects"] == [
        {"kind": "ServiceAccount", "name": "switchyard-api", "namespace": "enclii"},
    ]
    assert role["rules"] == [
        {"apiGroups": ["apps"], "resources": ["daemonsets", "statefulsets"], "verbs": ["list"]},
        {"apiGroups": ["autoscaling"], "resources": ["horizontalpodautoscalers"], "verbs": ["list"]},
        {"apiGroups": [""], "resources": ["replicationcontrollers"], "verbs": ["list"]},
    ]


def test_argocd_application_manager_only_gets_named_staging_projects():
    role = next(
        rule_set
        for rule_set in yaml.safe_load_all((RBAC_DIRECTORY / "rbac.yaml").read_text())
        if rule_set
        and rule_set["kind"] == "Role"
        and rule_set["metadata"]["name"] == "switchyard-argocd-application-manager"
    )
    assert role["metadata"]["namespace"] == "argocd"
    assert [rule for rule in role["rules"] if "appprojects" in rule["resources"]] == [
        {
            "apiGroups": ["argoproj.io"],
            "resources": ["appprojects"],
            "resourceNames": ["karafiel-staging", "janua-staging"],
            "verbs": ["get"],
        },
    ]
