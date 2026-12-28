package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
	"sigs.k8s.io/yaml"

	k8sclient "github.com/madfam-org/enclii/apps/switchyard-api/internal/k8s"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/lockbox"
)

const waybillInitBody = `{"target":"enclii/waybill-internal-api-key","waybill_initialize":true,"reason":"reviewed initialization"}`

func waybillProjection(t *testing.T) *unstructured.Unstructured {
	t.Helper()
	b, err := os.ReadFile("../../../../infra/k8s/production/waybill-internal-api-key.externalsecret.yaml")
	require.NoError(t, err)
	var es unstructured.Unstructured
	require.NoError(t, yaml.Unmarshal(b, &es.Object))
	es.SetNamespace("enclii")
	es.SetResourceVersion("27")
	return &es
}

func waybillClient(objects ...runtime.Object) *k8sclient.Client {
	return &k8sclient.Client{DynamicClient: dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)}
}

func TestWaybillIntakeDiscovery(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	(&Handler{}).ListSecretIntakeTargets(c)
	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Targets []struct {
			ID                 string
			InitializationOnly bool `json:"initialization_only"`
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	var ids []string
	for _, r := range body.Targets {
		if r.InitializationOnly {
			ids = append(ids, r.ID)
		}
	}
	require.Equal(t, []string{waybillIntakeTarget, "forgesight/brand-pilot"}, ids)
}

func TestWaybillIntakeRefusesGenericWrites(t *testing.T) {
	for _, body := range []string{
		`{"target":"enclii/waybill-internal-api-key","reason":"r","generate":["waybill_internal_api_key"]}`,
		`{"target":"enclii/waybill-internal-api-key","reason":"r","values":{"waybill_internal_api_key":"supplied"}}`,
		`{"target":"enclii/waybill-internal-api-key","waybill_initialize":true,"reason":"r","values":{"waybill_internal_api_key":"supplied"}}`,
		`{"target":"enclii/waybill-internal-api-key","waybill_initialize":true,"reason":"r","generate":["waybill_internal_api_key"]}`,
		`{"target":"telesia/web-session","waybill_initialize":true,"reason":"r","generate":["auth_secret"]}`,
	} {
		writer := &initializerWriter{}
		w := postIntake(t, &Handler{vaultClient: writer, k8sClient: waybillClient(waybillProjection(t))}, body)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.False(t, writer.initialized || writer.merged)
	}
}

func TestWaybillIntakeRequiresDedicatedProjection(t *testing.T) {
	es := waybillProjection(t)
	clients := []*k8sclient.Client{nil, {}, waybillClient()}
	for _, path := range [][]string{
		{"spec", "target", "name"}, {"spec", "target", "creationPolicy"}, {"spec", "target", "deletionPolicy"},
		{"spec", "secretStoreRef", "name"}, {"spec", "secretStoreRef", "kind"}, {"spec", "target", "template"},
		{"spec", "dataFrom"}, {"metadata", "deletionTimestamp"},
	} {
		changed := es.DeepCopy()
		require.NoError(t, unstructured.SetNestedField(changed.Object, "2026-01-01T00:00:00Z", path...))
		clients = append(clients, waybillClient(changed))
	}
	for _, key := range []string{"key", "property", "version", "decodingStrategy", "conversionStrategy", "metadataPolicy"} {
		changed := es.DeepCopy()
		data, _, err := unstructured.NestedSlice(changed.Object, "spec", "data")
		require.NoError(t, err)
		data[0].(map[string]any)["remoteRef"].(map[string]any)[key] = "other"
		require.NoError(t, unstructured.SetNestedSlice(changed.Object, data, "spec", "data"))
		clients = append(clients, waybillClient(changed))
	}
	for _, client := range clients {
		writer := &initializerWriter{}
		w := postIntake(t, &Handler{vaultClient: writer, k8sClient: client}, waybillInitBody)
		require.Equal(t, http.StatusPreconditionFailed, w.Code)
		require.False(t, writer.initialized || writer.merged)
	}
}

func TestWaybillIntakeNeverFallsBackToMerge(t *testing.T) {
	client := waybillClient(waybillProjection(t))
	only := &mergeOnlyWriter{}
	require.Equal(t, http.StatusServiceUnavailable, postIntake(t, &Handler{vaultClient: only, k8sClient: client}, waybillInitBody).Code)
	require.False(t, only.merged)
	for _, tc := range []struct {
		err    error
		status int
	}{
		{lockbox.ErrSecretInitializationConflict, http.StatusConflict},
		{lockbox.ErrSecretInitializationOutcomeUnknown, http.StatusServiceUnavailable},
	} {
		writer := &initializerWriter{err: tc.err}
		w := postIntake(t, &Handler{vaultClient: writer, k8sClient: client}, waybillInitBody)
		require.Equal(t, tc.status, w.Code)
		require.True(t, writer.initialized)
		require.False(t, writer.merged)
	}
	for _, a := range client.DynamicClient.(*dynamicfake.FakeDynamicClient).Actions() {
		require.Equal(t, "get", a.GetVerb())
	}
}

func TestWaybillIntakeReceiptDoesNotClaimDelivery(t *testing.T) {
	for _, accepted := range []bool{true, false} {
		var written map[string]interface{}
		h := newIntakeVaultRecorder(t, &written)
		h.k8sClient = waybillClient(waybillProjection(t))
		dyn := h.k8sClient.DynamicClient.(*dynamicfake.FakeDynamicClient)
		dyn.PrependReactor("patch", "externalsecrets", func(a ktesting.Action) (bool, runtime.Object, error) {
			var patch struct {
				Metadata struct{ ResourceVersion string }
			}
			require.NoError(t, json.Unmarshal(a.(ktesting.PatchAction).GetPatch(), &patch))
			require.Equal(t, "27", patch.Metadata.ResourceVersion)
			if !accepted {
				return true, nil, errors.New("concurrent change")
			}
			return false, nil, nil
		})
		w := postIntake(t, h, waybillInitBody)
		require.Equal(t, http.StatusAccepted, w.Code)
		require.Len(t, written, 1)
		secret, err := base64.RawURLEncoding.DecodeString(written["waybill_internal_api_key"].(string))
		require.NoError(t, err)
		require.Len(t, secret, 32)
		assertIntakeValuesNotDisclosed(t, h, w.Body.Bytes(), written)
		var receipt secretIntakeStatus
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &receipt))
		require.Equal(t, "initialized", receipt.Status)
		require.Equal(t, accepted, receipt.ExternalSecretRefreshed)
		require.Contains(t, receipt.Message, "Do not resubmit")
		require.Len(t, dyn.Actions(), 2)
	}
}
