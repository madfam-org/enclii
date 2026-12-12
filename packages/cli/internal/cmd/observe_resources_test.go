package cmd

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

const resourceServiceID = "12345678-1234-4234-8234-123456789abc"

func runObserveResources(t *testing.T, status int, body string, jsonOut bool) (string, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v1/services/"+resourceServiceID+"/metrics", r.URL.RequestURI())
		assert.Equal(t, "Bearer fixture-token", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	cmd := NewObserveCommand(&config.Config{APIEndpoint: srv.URL, APIToken: "fixture-token"})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceUsage = true
	args := []string{"resources", "--service", strings.ToUpper(resourceServiceID)}
	if jsonOut {
		args = append(args, "--json")
	}
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestObserveResourcesMeasured(t *testing.T) {
	const body = `{"service_id":"` + resourceServiceID + `","service_name":"demo","namespace":"sample","status":"running","pod_count":2,"cpu_usage_millicores":17,"memory_usage_mb":30.125,"extra":"private-field"}`
	out, err := runObserveResources(t, http.StatusOK, body, false)
	require.NoError(t, err)
	assert.Contains(t, out, "17 millicores")
	assert.Contains(t, out, "30.125 MiB")
	assert.Contains(t, out, "sampled pods")
	assert.NotContains(t, out, "private-field")
	out, err = runObserveResources(t, http.StatusOK, body, true)
	require.NoError(t, err)
	assert.JSONEq(t, `{"service_id":"`+resourceServiceID+`","status":"running","pod_count":2,"cpu_usage_millicores":17,"memory_usage_mb":30.125,"measured":true}`, out)
}

func TestObserveResourcesZeroAndUnavailable(t *testing.T) {
	for _, tc := range []struct {
		status               string
		count                int
		expectedCount, usage string
		measured             bool
	}{
		{"running", 2, "2", "0", true},
		{"running", 0, "0", "null", false},
		{"unknown", 0, "null", "null", false},
		{"metrics_unavailable", 0, "null", "null", false},
	} {
		t.Run(fmt.Sprintf("%s/%d", tc.status, tc.count), func(t *testing.T) {
			// Ignore an unexpected server-supplied measured flag.
			body := fmt.Sprintf(`{"service_id":%q,"status":%q,"pod_count":%d,"cpu_usage_millicores":0,"memory_usage_mb":0,"measured":%t}`, resourceServiceID, tc.status, tc.count, !tc.measured)
			out, err := runObserveResources(t, http.StatusOK, body, true)
			require.NoError(t, err)
			want := fmt.Sprintf(`{"service_id":%q,"status":%q,"pod_count":%s,"cpu_usage_millicores":%s,"memory_usage_mb":%s,"measured":%t}`, resourceServiceID, tc.status, tc.expectedCount, tc.usage, tc.usage, tc.measured)
			assert.JSONEq(t, want, out)
			out, err = runObserveResources(t, http.StatusOK, body, false)
			require.NoError(t, err)
			if tc.measured {
				assert.Contains(t, out, "0 millicores")
				assert.Contains(t, out, "0 MiB")
			} else {
				assert.Contains(t, out, "unavailable")
				assert.NotContains(t, out, "millicores")
				assert.NotContains(t, out, "MiB")
			}
		})
	}
}

func TestObserveResourcesInvalidAndSensitiveResponses(t *testing.T) {
	const start = `{"service_id":"` + resourceServiceID + `","status":"running",`
	for name, body := range map[string]string{
		"empty":             "",
		"invalid JSON":      "private-field",
		"wrong service":     `{"service_id":"private-field","status":"running","pod_count":0}`,
		"missing service":   `{"status":"running","pod_count":0}`,
		"missing status":    `{"service_id":"` + resourceServiceID + `"}`,
		"unexpected status": `{"service_id":"` + resourceServiceID + `","status":"private-field"}`,
		"missing pods":      start + `"cpu_usage_millicores":1,"memory_usage_mb":2}`,
		"negative pods":     start + `"pod_count":-1}`,
		"missing cpu":       start + `"pod_count":1,"memory_usage_mb":1}`,
		"null memory":       start + `"pod_count":1,"cpu_usage_millicores":0,"memory_usage_mb":null}`,
		"negative usage":    start + `"pod_count":1,"cpu_usage_millicores":-1,"memory_usage_mb":1}`,
		"invalid type":      start + `"pod_count":1,"cpu_usage_millicores":"private-field","memory_usage_mb":1}`,
		"too large":         start + `"pod_count":0,"extra":"` + strings.Repeat("a", 65536) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			out, err := runObserveResources(t, http.StatusOK, body, true)
			require.Error(t, err)
			assert.NotContains(t, out+err.Error(), "private-field")
			assert.NotContains(t, out, "measured")
		})
	}
	for _, code := range []int{401, 403, 404, 500} {
		out, err := runObserveResources(t, code, `{"error":"private-field fixture-token"}`, true)
		require.Error(t, err)
		assert.NotContains(t, out+err.Error(), "private-field")
		assert.NotContains(t, out+err.Error(), "fixture-token")
	}
}

func TestObserveResourcesRequiresUUID(t *testing.T) {
	for _, id := range []string{"", "../other?token=private-field", "00000000-0000-0000-0000-000000000000"} {
		cmd := newObserveResourcesCommand(&config.Config{})
		cmd.SetArgs([]string{"--service", id})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		err := cmd.Execute()
		require.Error(t, err)
		assert.Equal(t, exitcodes.Validation, exitcodes.FromError(err))
		assert.NotContains(t, err.Error(), "private-field")
	}
}

func TestObserveHistoryHelpDescribesScope(t *testing.T) {
	cmd := newObserveHistoryCommand(&config.Config{})
	assert.Contains(t, cmd.Short, "switchyard-api replica")
	assert.Contains(t, cmd.Long, "ignores the service filter")
}
