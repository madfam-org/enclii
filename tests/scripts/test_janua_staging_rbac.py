"""Keep Janua's inert inventory access bound to the released Switchyard identity."""

from pathlib import Path

import pytest
import yaml


RBAC_DIRECTORY = Path(__file__).resolve().parents[2] / "infra/k8s/cross-namespace-rbac"


@pytest.mark.parametrize(
    ("namespace", "role_name", "rules"),
    [
        (
            "janua-staging",
            "switchyard-janua-inert-inventory",
            [
                {"apiGroups": ["apps"], "resources": ["daemonsets", "statefulsets"], "verbs": ["list"]},
                {"apiGroups": ["autoscaling"], "resources": ["horizontalpodautoscalers"], "verbs": ["list"]},
                {"apiGroups": [""], "resources": ["replicationcontrollers"], "verbs": ["list"]},
            ],
        ),
        (
            "argocd",
            "switchyard-janua-appproject-reader",
            [
                {
                    "apiGroups": ["argoproj.io"],
                    "resources": ["appprojects"],
                    "resourceNames": ["janua-staging"],
                    "verbs": ["get"],
                },
            ],
        ),
    ],
)
def test_janua_inert_permissions_remain_namespace_scoped(namespace, role_name, rules):
    kustomization = yaml.safe_load((RBAC_DIRECTORY / "kustomization.yaml").read_text())
    assert "namespace" not in kustomization
    # janua-appproject-admission.yaml (#1037) is the deny-only AppProject guard
    # and its reader. Its contract is held by apps/switchyard-api's
    # internal/januastage/appproject_admission_manifest_test.go. This list is
    # exact so a new file here gets a reviewer.
    assert kustomization["resources"] == [
        "rbac.yaml",
        "janua-staging.yaml",
        "janua-appproject-admission.yaml",
    ]

    objects = list(yaml.safe_load_all((RBAC_DIRECTORY / "janua-staging.yaml").read_text()))
    assert len(objects) == 4
    role, binding = [item for item in objects if item["metadata"]["namespace"] == namespace]
    assert role["kind"] == "Role"
    assert binding["kind"] == "RoleBinding"
    assert role["metadata"]["name"] == binding["metadata"]["name"] == role_name
    assert binding["roleRef"] == {
        "apiGroup": "rbac.authorization.k8s.io",
        "kind": "Role",
        "name": role_name,
    }
    assert binding["subjects"] == [
        {"kind": "ServiceAccount", "name": "switchyard-api", "namespace": "enclii"},
    ]
    assert role["rules"] == rules
