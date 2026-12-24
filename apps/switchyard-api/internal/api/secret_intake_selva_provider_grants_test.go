package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// selva/provider-grants carries a JSON document, not a token. The intake must
// hand it to Vault byte for byte under the lowercase property Selva's
// ExternalSecret reads, never echo it, and never mint a value in its place.
func TestSubmitSecretIntake_SelvaProviderGrantsDocument(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const document = `{"fixture":true,"grants":[{"id":"fixture-grant","note":"a=b, c"}]}`

	var written map[string]interface{}
	h := newIntakeVaultRecorder(t, &written)
	body, err := json.Marshal(map[string]interface{}{
		"target": "selva/provider-grants",
		"values": map[string]string{"provider_grants_json": document},
		"reason": "fixture",
	})
	require.NoError(t, err)

	w := postIntake(t, h, string(body))
	require.Equal(t, http.StatusAccepted, w.Code)
	assert.Equal(t, map[string]interface{}{"provider_grants_json": document}, written,
		"one property, lowercase, holding the document unchanged")
	assert.NotContains(t, w.Body.String(), "fixture-grant", "the declaration is never echoed")

	var resp secretIntakeStatus
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, []string{"PROVIDER_GRANTS_JSON"}, resp.KeysWritten)
	assert.Empty(t, resp.KeysGenerated)
	assert.Equal(t, "selva", resp.Namespace)
	assert.Equal(t, "selva-provider-grants", resp.ExternalSecret)
}

func TestSubmitSecretIntake_SelvaProviderGrantsCannotBeGenerated(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var written map[string]interface{}
	h := newIntakeVaultRecorder(t, &written)

	w := postIntake(t, h, `{"target":"selva/provider-grants","generate":["provider_grants_json"],"reason":"fixture"}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Nil(t, written, "a refused generation must not write to Vault")
}
