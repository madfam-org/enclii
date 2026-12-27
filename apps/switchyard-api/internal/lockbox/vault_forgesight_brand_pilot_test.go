package lockbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type pilotTransport func(*http.Request) (*http.Response, error)

func (f pilotTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestForgeSightPilotOnlyCreatesOneCompleteDocument(t *testing.T) {
	id := func(n int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", n, n) }
	values := map[string]string{
		"FORGESIGHT_BRANDS_ORG_MAP":         id(1) + ":" + id(2),
		"FORGESIGHT_BRANDS_VENDOR_IDS":      id(3),
		"FORGESIGHT_BRANDS_STAFF_IDS":       id(4),
		"FORGESIGHT_BRANDS_MACHINE_BINDING": "jnc_" + "Fixture1" + ":" + id(1),
	}
	for _, tc := range []struct {
		name     string
		status   int
		response string
		want     error
	}{
		{"new", 200, `{"data":{"version":1}}`, nil},
		{"previous", 400, "private-fixture", ErrSecretInitializationConflict},
		{"race", 409, "private-fixture", ErrSecretInitializationConflict},
		{"unknown", 503, "private-fixture", ErrSecretInitializationOutcomeUnknown},
		{"redirect", 307, "private-fixture", ErrSecretInitializationOutcomeUnknown},
		{"invalid receipt", 200, `{"data":{"version":2}}`, ErrSecretInitializationOutcomeUnknown},
		{"trailing receipt", 200, `{"data":{"version":1}} {}`, ErrSecretInitializationOutcomeUnknown},
		{"refused", 403, "private-fixture", nil},
		{"transport", 0, "private-fixture", ErrSecretInitializationOutcomeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := NewVaultClient(&VaultConfig{Enabled: true, Address: "https://fixture.invalid"})
			calls := 0
			v.httpClient.Transport = pilotTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				require.Equal(t, http.MethodPost, r.Method)
				require.Equal(t, "/v1/secret/data/forgesight-brand-pilot", r.URL.RequestURI())
				var payload map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
				require.Equal(t, map[string]any{
					"options": map[string]any{"cas": float64(0)},
					"data": map[string]any{
						"forgesight_brands_org_map":         id(1) + ":" + id(2),
						"forgesight_brands_vendor_ids":      id(3),
						"forgesight_brands_staff_ids":       id(4),
						"forgesight_brands_machine_binding": "jnc_" + "Fixture1" + ":" + id(1),
					},
				}, payload)
				if tc.status == 0 {
					return nil, errors.New(tc.response)
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"/unused"}}, Body: io.NopCloser(strings.NewReader(tc.response))}, nil
			})
			_, err := v.InitializeForgeSightBrandPilot(t.Context(), map[string]string{"unrelated": "private-fixture"})
			require.Error(t, err)
			require.Zero(t, calls)
			version, err := v.InitializeForgeSightBrandPilot(t.Context(), values)
			require.Equal(t, 1, calls)
			if tc.name == "new" {
				require.NoError(t, err)
				require.Equal(t, 1, version)
				return
			}
			require.Zero(t, version)
			require.Error(t, err)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			}
			require.NotContains(t, err.Error(), "private-fixture")
		})
	}
}
