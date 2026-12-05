package lockbox

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadCouplerCredentialPresenceUsesOnlySubkeys(t *testing.T) {
	for _, tc := range []struct {
		name, body, redirect string
		status               int
		want                 CouplerCredentialPresence
		wantErr              error
	}{
		{
			name: "present and missing", status: http.StatusOK,
			body: `{"data":{"subkeys":{"zoom_webhook_secret_token":null,"unrelated_fixture":null},"metadata":{"version":7,"destroyed":false,"deletion_time":""}}}`,
			want: CouplerCredentialPresence{VaultVersion: 7, ZoomWebhookKeyPresent: true},
		},
		{
			name: "nauta without zoom", status: http.StatusOK,
			body: `{"data":{"subkeys":{"nauta_service_token":null},"metadata":{"version":8,"destroyed":false,"deletion_time":""}}}`,
			want: CouplerCredentialPresence{VaultVersion: 8, NautaServiceKeyPresent: true},
		},
		{
			name: "active record with neither key", status: http.StatusOK,
			body: `{"data":{"subkeys":{},"metadata":{"version":9,"destroyed":false,"deletion_time":""}}}`,
			want: CouplerCredentialPresence{VaultVersion: 9},
		},
		{name: "denied", status: http.StatusForbidden, body: `{"errors":["untrusted fixture detail"]}`, wantErr: ErrCouplerSubkeysDenied},
		{name: "missing or unsupported", status: http.StatusNotFound, body: `{"errors":["untrusted fixture detail"]}`, wantErr: ErrCouplerSubkeysNotFound},
		{name: "redirect to data", status: http.StatusTemporaryRedirect, redirect: "/v1/secret/data/coupler", wantErr: errCouplerSubkeysUnavailable},
		{name: "oversized", status: http.StatusOK, body: strings.Repeat(" ", maxCouplerSubkeysResponse+1), wantErr: ErrCouplerSubkeysUnverified},
		{
			name: "body carries values", status: http.StatusOK,
			body:    `{"data":{"subkeys":{"nauta_service_token":null},"data":{"unexpected":"fixture"},"metadata":{"version":7,"destroyed":false,"deletion_time":""}}}`,
			wantErr: ErrCouplerSubkeysUnverified,
		},
		{
			name: "non-redacted subkey", status: http.StatusOK,
			body:    `{"data":{"subkeys":{"nauta_service_token":"fixture"},"metadata":{"version":7,"destroyed":false,"deletion_time":""}}}`,
			wantErr: ErrCouplerSubkeysUnverified,
		},
		{
			name: "destroyed version", status: http.StatusOK,
			body:    `{"data":{"subkeys":{},"metadata":{"version":7,"destroyed":true,"deletion_time":""}}}`,
			wantErr: ErrCouplerSubkeysUnverified,
		},
		{
			name: "deleted version", status: http.StatusOK,
			body:    `{"data":{"subkeys":{},"metadata":{"version":7,"destroyed":false,"deletion_time":"2026-01-01T00:00:00Z"}}}`,
			wantErr: ErrCouplerSubkeysUnverified,
		},
		{
			name: "missing metadata", status: http.StatusOK,
			body:    `{"data":{"subkeys":{"nauta_service_token":null},"metadata":{"version":7}}}`,
			wantErr: ErrCouplerSubkeysUnverified,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodGet || r.URL.RequestURI() != couplerSubkeysRoute {
					t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.RequestURI())
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if tc.redirect != "" {
					w.Header().Set("Location", tc.redirect)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			probe := newTestVaultClient(t, server)
			result, err := probe.ReadCouplerCredentialPresence(t.Context())
			require.Equal(t, int32(1), calls.Load())
			require.Equal(t, tc.want, result)
			if tc.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.wantErr)
				require.NotContains(t, err.Error(), "untrusted fixture detail")
			}
		})
	}
}
