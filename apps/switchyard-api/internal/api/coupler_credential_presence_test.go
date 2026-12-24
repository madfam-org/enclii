package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/lockbox"
	"github.com/stretchr/testify/require"
)

type couplerPresenceTestReader struct {
	VaultSecretWriter
	calls int
	err   error
}

func (reader *couplerPresenceTestReader) ReadCouplerCredentialPresence(context.Context) (lockbox.CouplerCredentialPresence, error) {
	reader.calls++
	return lockbox.CouplerCredentialPresence{VaultVersion: 7, NautaServiceKeyPresent: true}, reader.err
}

func TestCouplerCredentialPresenceReadout(t *testing.T) {
	for _, tc := range []struct {
		name, query, body string
		providerErr       error
		wantReason        string
		status, wantCalls int
	}{
		{name: "projected", status: http.StatusOK, wantCalls: 1},
		{name: "query control", query: "?path=other", status: http.StatusBadRequest},
		{name: "body control", body: `{}`, status: http.StatusBadRequest},
		{name: "upstream refusal", providerErr: errors.New("untrusted upstream fixture"), status: http.StatusServiceUnavailable, wantCalls: 1},
		{name: "Vault denied", providerErr: lockbox.ErrCouplerSubkeysDenied, wantReason: "vault_read_denied", status: http.StatusServiceUnavailable, wantCalls: 1},
		{name: "missing record or route", providerErr: lockbox.ErrCouplerSubkeysNotFound, wantReason: "vault_record_or_route_missing", status: http.StatusServiceUnavailable, wantCalls: 1},
		{name: "unverified metadata", providerErr: lockbox.ErrCouplerSubkeysUnverified, wantReason: "vault_metadata_unverified", status: http.StatusServiceUnavailable, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &couplerPresenceTestReader{err: tc.providerErr}
			h := Handler{vaultClient: probe}
			engine := gin.New()
			engine.GET(couplerCredentialPresenceRoute, h.couplerCredentialPresence)
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, couplerCredentialPresenceRoute+tc.query, strings.NewReader(tc.body)))
			require.Equal(t, tc.status, response.Code)
			require.Equal(t, tc.wantCalls, probe.calls)
			require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			require.NotContains(t, response.Body.String(), "untrusted upstream fixture")
			if tc.status == http.StatusOK {
				require.JSONEq(t, `{"vault_version":7,"zoom_webhook_secret_token_present":false,"nauta_service_token_present":true}`, response.Body.String())
			}
			if tc.status == http.StatusServiceUnavailable {
				expected := `{"error":"coupler_key_presence_unavailable"}`
				if tc.wantReason != "" {
					expected = `{"error":"coupler_key_presence_unavailable","reason":"` + tc.wantReason + `"}`
				}
				require.JSONEq(t, expected, response.Body.String())
			}
		})
	}
}
