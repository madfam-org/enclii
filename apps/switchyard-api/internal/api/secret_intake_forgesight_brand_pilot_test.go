package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/lockbox"
)

type pilotWriter struct {
	initializerWriter
	calls   int
	values  map[string]string
	version int
}

func (w *pilotWriter) InitializeForgeSightBrandPilot(_ context.Context, values map[string]string) (int, error) {
	w.calls++
	w.values = values
	return w.version, w.err
}

func TestForgeSightPilotNoFallbackOrPartialIntake(t *testing.T) {
	good := pilotIntakeFixture()
	body, err := json.Marshal(good)
	require.NoError(t, err)
	generic := &initializerWriter{}
	failed := postIntake(t, &Handler{vaultClient: generic}, string(body))
	require.Equal(t, http.StatusServiceUnavailable, failed.Code)
	require.False(t, generic.initialized || generic.merged)
	for _, change := range []func(*secretIntakeSubmitRequest){
		func(r *secretIntakeSubmitRequest) { delete(r.Values, "FORGESIGHT_BRANDS_STAFF_IDS") },
		func(r *secretIntakeSubmitRequest) { delete(r.Values, "FORGESIGHT_BRANDS_MACHINE_BINDING") },
		func(r *secretIntakeSubmitRequest) { r.Values["FORGESIGHT_BRANDS_MACHINE_BINDING"] = "private-fixture" },
		func(r *secretIntakeSubmitRequest) {
			r.Values["FORGESIGHT_BRANDS_MACHINE_BINDING"] = "jnc_" + "Fixture1" + ":" + r.Values["FORGESIGHT_BRANDS_VENDOR_IDS"]
		},
		func(r *secretIntakeSubmitRequest) { r.Values["FORGESIGHT_BRANDS_ENABLED"] = "private-fixture" },
		func(r *secretIntakeSubmitRequest) { r.Values["FORGESIGHT_BRANDS_VENDOR_IDS"] += ",private-fixture" },
		func(r *secretIntakeSubmitRequest) { r.Values["FORGESIGHT_BRANDS_ORG_MAP"] = "private-fixture" },
		func(r *secretIntakeSubmitRequest) { r.Generate = []string{"private-fixture"} },
		func(r *secretIntakeSubmitRequest) { r.Reason = "private-fixture" },
	} {
		req := pilotIntakeFixture()
		change(&req)
		raw, err := json.Marshal(req)
		require.NoError(t, err)
		writer := &pilotWriter{}
		w := postIntake(t, &Handler{vaultClient: writer}, string(raw))
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Zero(t, writer.calls)
		require.False(t, writer.initialized || writer.merged)
		require.NotContains(t, w.Body.String(), "private-fixture")
		for _, v := range good.Values {
			require.NotContains(t, w.Body.String(), v)
		}
	}
}

func TestForgeSightPilotCreateAndReceipts(t *testing.T) {
	req := pilotIntakeFixture()
	body, err := json.Marshal(req)
	require.NoError(t, err)
	for _, tc := range []struct {
		version int
		err     error
		status  int
	}{
		{1, nil, http.StatusAccepted},
		{2, nil, http.StatusServiceUnavailable},
		{0, lockbox.ErrSecretInitializationConflict, http.StatusConflict},
		{0, lockbox.ErrSecretInitializationOutcomeUnknown, http.StatusServiceUnavailable},
		{0, errors.New("private-fixture"), http.StatusServiceUnavailable},
	} {
		writer := &pilotWriter{version: tc.version}
		writer.err = tc.err
		h := &Handler{vaultClient: writer, k8sClient: waybillClient()}
		w := postIntake(t, h, string(body))
		require.Equal(t, tc.status, w.Code)
		require.Equal(t, 1, writer.calls)
		require.Equal(t, req.Values, writer.values)
		require.False(t, writer.initialized || writer.merged)
		require.Empty(t, h.k8sClient.DynamicClient.(*dynamicfake.FakeDynamicClient).Actions())
		require.NotContains(t, w.Body.String(), "private-fixture")
		require.NotContains(t, w.Body.String(), "actor_sub")
		for _, v := range req.Values {
			for _, part := range strings.Split(v, ":") {
				require.NotContains(t, w.Body.String(), part)
			}
		}
		if tc.status != http.StatusAccepted {
			continue
		}
		var status secretIntakeStatus
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
		require.Equal(t, "initialized", status.Status)
		require.Equal(t, 1, status.VaultVersion)
		require.False(t, status.ExternalSecretRefreshed)
		require.Empty(t, status.KeysGenerated)
		require.Equal(t, []string{"FORGESIGHT_BRANDS_MACHINE_BINDING", "FORGESIGHT_BRANDS_ORG_MAP", "FORGESIGHT_BRANDS_STAFF_IDS", "FORGESIGHT_BRANDS_VENDOR_IDS"}, status.KeysWritten)
		t.Cleanup(func() { intakeStatusFallback.Delete(status.IntakeID) })
		internal, err := h.loadIntakeStatus(t.Context(), status.IntakeID)
		require.NoError(t, err)
		require.Equal(t, "janua:test-user", internal.ActorSub)
		poll := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(poll)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		c.Params = gin.Params{{Key: "id", Value: status.IntakeID}}
		h.GetSecretIntakeStatus(c)
		require.Equal(t, http.StatusOK, poll.Code)
		require.JSONEq(t, w.Body.String(), poll.Body.String())
	}
}

// The neighbouring machine registration keeps its existing merge and audit
// response. The pilot adds neither a new generation path nor a global redaction.
func TestForgeSightClientKeepsOrdinaryIntake(t *testing.T) {
	writer := &pilotWriter{}
	w := postIntake(t, &Handler{vaultClient: writer}, `{"target":"forgesight/dhanam-brands-client","reason":"ordinary","values":{"dhanam_brands_client_id":"fixture-only"}}`)
	require.Equal(t, http.StatusAccepted, w.Code)
	require.True(t, writer.merged)
	require.False(t, writer.initialized)
	require.Zero(t, writer.calls)
	var status secretIntakeStatus
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
	t.Cleanup(func() { intakeStatusFallback.Delete(status.IntakeID) })
	require.Equal(t, "janua:test-user", status.ActorSub)
	require.Equal(t, "ready", status.Status)
	require.NotContains(t, w.Body.String(), "fixture-only")
}
