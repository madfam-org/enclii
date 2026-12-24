package cmd

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/stretchr/testify/require"
)

func TestCouplerPresenceCommandProjectsFixedFields(t *testing.T) {
	for _, tc := range []struct {
		name, body, redirect string
		status               int
		wantError            string
	}{
		{
			name: "closed metadata projection", status: http.StatusOK,
			body: `{"vault_version":7,"zoom_webhook_secret_token_present":false,"nauta_service_token_present":true,"private_field":"untrusted fixture"}`,
		},
		{
			name: "missing flag", status: http.StatusOK,
			body: `{"vault_version":7,"nauta_service_token_present":true}`,
		},
		{name: "unsafe redirect", status: http.StatusTemporaryRedirect, redirect: "/v1/secrets/intake/targets"},
		{name: "upstream refusal", status: http.StatusServiceUnavailable, body: `{"error":"untrusted fixture"}`},
		{
			name: "recognized refusal", status: http.StatusServiceUnavailable,
			body:      `{"error":"coupler_key_presence_unavailable","reason":"vault_read_denied","upstream":"untrusted fixture"}`,
			wantError: "the Vault server denied the Coupler key presence read",
		},
		{
			name: "unknown reason", status: http.StatusServiceUnavailable,
			body:      `{"error":"coupler_key_presence_unavailable","reason":"untrusted fixture"}`,
			wantError: "unable to check Coupler credential key presence",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/secrets/custody/coupler-key-presence" {
					t.Errorf("unexpected API request %s %s", r.Method, r.URL.RequestURI())
				}
				if tc.redirect != "" {
					w.Header().Set("Location", tc.redirect)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			command := newSecretsIntakeCommand(&config.Config{APIEndpoint: server.URL})
			var output bytes.Buffer
			command.SetOut(&output)
			command.SetErr(&output)
			command.SetArgs([]string{"coupler-key-presence", "--json"})
			err := command.Execute()
			require.Equal(t, int32(1), calls.Load())
			require.NotContains(t, output.String(), "untrusted fixture")
			if tc.name == "closed metadata projection" {
				require.NoError(t, err)
				require.JSONEq(t, `{"vault_version":7,"zoom_webhook_secret_token_present":false,"nauta_service_token_present":true}`, output.String())
			} else {
				require.Error(t, err)
				require.NotContains(t, err.Error(), "untrusted fixture")
				if tc.wantError != "" {
					require.EqualError(t, err, tc.wantError)
				}
			}
		})
	}
}
