package api

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/secretsintake"
)

const waybillProjectionName = "waybill-internal-api-key"
const waybillIntakeTarget = "enclii/" + waybillProjectionName

// Only the dedicated projection is eligible for initial custody. A failed
// reconciliation is not proof that a property is absent. Vault's conditional
// initializer makes that decision. Never inspect the destination Secret.
func (h *Handler) waybillProjectionVersion(ctx context.Context, target secretsintake.Target) string {
	if h.k8sClient == nil || h.k8sClient.DynamicClient == nil ||
		target.Namespace != "enclii" || target.ExternalSecret != waybillProjectionName || target.VaultPath != "secret/enclii" { // pragma: allowlist secret -- fixed ExternalSecret name and registry path
		return ""
	}
	es, err := h.k8sClient.DynamicClient.Resource(externalSecretGVR).Namespace(target.Namespace).Get(ctx, target.ExternalSecret, metav1.GetOptions{})
	if err != nil || es.GetDeletionTimestamp() != nil || es.GetName() != target.ExternalSecret || es.GetNamespace() != target.Namespace {
		return ""
	}
	spec, ok, err := unstructured.NestedMap(es.Object, "spec")
	if err != nil || !ok || !matchesWaybillProjection(spec) {
		return ""
	}
	return es.GetResourceVersion()
}

func matchesWaybillProjection(spec map[string]any) bool {
	store, _ := spec["secretStoreRef"].(map[string]any)
	dest, _ := spec["target"].(map[string]any)
	data, _ := spec["data"].([]any)
	if store["kind"] != "ClusterSecretStore" || store["name"] != "vault-store" ||
		dest["name"] != "enclii-secrets" || dest["creationPolicy"] != "Merge" || dest["deletionPolicy"] != "Retain" ||
		dest["template"] != nil || spec["dataFrom"] != nil || len(data) != 1 {
		return false
	}
	entry, _ := data[0].(map[string]any)
	ref, _ := entry["remoteRef"].(map[string]any)
	return entry["secretKey"] == waybillProjectionName && entry["sourceRef"] == nil && // pragma: allowlist secret -- compares the destination field name only
		ref["key"] == "secret/enclii" && ref["property"] == "waybill_internal_api_key" &&
		ref["version"] == nil && ref["conversionStrategy"] == "Default" && ref["decodingStrategy"] == "None" &&
		ref["metadataPolicy"] == "None"
}
