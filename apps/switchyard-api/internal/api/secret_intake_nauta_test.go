package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type nautaIntakeRecorder struct {
	path   string
	values map[string]any
	writes int
}

func (*nautaIntakeRecorder) IsEnabled() bool { return true }

func (*nautaIntakeRecorder) GetSecretData(context.Context, string) (map[string]any, error) {
	panic("Nauta intake must not request existing credentials")
}

func (v *nautaIntakeRecorder) MergeSecretData(_ context.Context, path string, values map[string]any) (int, error) {
	v.path, v.values = path, values
	v.writes++
	return 1, nil
}

func TestNautaInternationalIntakeBeforeVault(t *testing.T) {
	gin.SetMode(gin.TestMode)
	writer := &nautaIntakeRecorder{}
	h := &Handler{vaultClient: writer}
	const key = "international_bank_details"
	const marker = "invalid-synthetic-marker"
	submit := func(values map[string]string, generate []string, code int) []byte {
		req := secretIntakeSubmitRequest{Target: "nauta/international-bank-details", Values: values, Generate: generate, Reason: "synthetic"}
		raw, err := json.Marshal(req)
		require.NoError(t, err)
		response := postIntake(t, h, string(raw))
		require.Equal(t, code, response.Code)
		require.NotContains(t, response.Body.String(), marker)
		return response.Body.Bytes()
	}
	for _, values := range []map[string]string{{key: marker}, {marker: "x"}, {key: "{}", marker: "x"}} {
		submit(values, nil, http.StatusBadRequest)
	}
	submit(nil, []string{key}, http.StatusBadRequest)
	const sample = `{"beneficiario":"invalid-synthetic-marker","banco":"x","direccionBanco":"x","swiftBic":"zzzzzz00","cuenta":"XXXXX","monedaCuenta":"xxx","referencia":"x"}`
	submit(map[string]string{key: sample}, []string{key}, http.StatusBadRequest)
	require.Zero(t, writer.writes)

	raw := submit(map[string]string{"INTERNATIONAL_BANK_DETAILS": sample}, nil, http.StatusAccepted)
	require.Equal(t, 1, writer.writes)
	require.Equal(t, "secret/nauta", writer.path)
	require.Equal(t, map[string]any{key: sample}, writer.values)
	var status secretIntakeStatus
	require.NoError(t, json.Unmarshal(raw, &status))
	require.Empty(t, status.ExternalSecret)
	require.False(t, status.ExternalSecretRefreshed)
	require.Empty(t, status.KeysGenerated)
	require.Equal(t, []string{"INTERNATIONAL_BANK_DETAILS"}, status.KeysWritten)
	cached, err := h.loadIntakeStatus(t.Context(), status.IntakeID)
	require.NoError(t, err)
	audit, err := json.Marshal(cached)
	require.NoError(t, err)
	require.NotContains(t, string(audit), marker)
}
