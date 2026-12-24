package cmd

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

func runDriftList(t *testing.T, query, response string, args ...string) (string, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v1/admin/drift", r.URL.Path)
		assert.Equal(t, query, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, response)
	}))
	defer srv.Close()

	cmd := newAdminDriftListCommand(&config.Config{APIEndpoint: srv.URL})
	cmd.SetArgs(args)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SilenceUsage = true
	err := cmd.Execute()
	return out.String(), err
}

func TestAdminDriftListStatus(t *testing.T) {
	// Both rows are returned to exercise servers that ignored a filter.
	const events = `{"events":[
		{"id":"a","resource_type":"Deployment","resource_name":"web","severity":"high","detected_at":"2026-12-12T00:00:00Z","resolved":false,"drift_details":{"example":"hidden"}},
		{"id":"b","resource_type":"Service","resource_name":"api","severity":"low","detected_at":"2026-12-11T00:00:00Z","resolved":true,"status":"open","drift_details":"hidden"}
	]}`
	for _, tc := range []struct {
		status, query, want string
	}{
		{"open", "resolved=false", `[{"id":"a","resource":"Deployment/web","severity":"high","detected_at":"2026-12-12T00:00:00Z","status":"open"}]`},
		{"resolved", "resolved=true", `[{"id":"b","resource":"Service/api","severity":"low","detected_at":"2026-12-11T00:00:00Z","status":"resolved"}]`},
	} {
		t.Run(tc.status, func(t *testing.T) {
			out, err := runDriftList(t, tc.query, events, "--json", "--status", tc.status)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, out)
		})
	}
	out, err := runDriftList(t, "", events, []string{}...)
	require.NoError(t, err)
	assert.Contains(t, out, "Deployment/web")
	assert.Contains(t, out, "Service/api")
	assert.Contains(t, out, "open")
	assert.Contains(t, out, "resolved")
	assert.NotContains(t, out, "hidden")
}

func TestAdminDriftListLegacyAndMissingEvidence(t *testing.T) {
	const legacy = `{"events":[{"id":"a","resource":"original","severity":"medium","detected_at":"date","status":"open"}]}`
	out, err := runDriftList(t, "resolved=false", legacy, "--status=open", "--json")
	require.NoError(t, err)
	assert.JSONEq(t, `[{"id":"a","resource":"original","severity":"medium","detected_at":"date","status":"open"}]`, out)

	const incomplete = `{"events":[{"id":"a","resource_name":"web","resolved":null},{"id":"b"}]}`
	out, err = runDriftList(t, "", incomplete, "--json")
	require.NoError(t, err)
	assert.JSONEq(t, `[{"id":"a","resource":"web","severity":"","detected_at":"","status":"unknown"},{"id":"b","resource":"unknown","severity":"","detected_at":"","status":"unknown"}]`, out)
	out, err = runDriftList(t, "resolved=false", incomplete, "--json", "--status=open")
	require.ErrorContains(t, err, "without resolution status")
	assert.Empty(t, out)
}

func TestAdminDriftListEmptyResponse(t *testing.T) {
	for _, response := range []string{`{"events":null}`, `{"events":[]}`} {
		out, err := runDriftList(t, "", response, "--json")
		require.NoError(t, err)
		assert.JSONEq(t, "[]", out)
	}
	for _, response := range []string{"", `{}`, `{"events":42}`, `{"events":[{"resolved":"false"}]}`} {
		out, err := runDriftList(t, "", response, "--json")
		require.Error(t, err)
		assert.Empty(t, out)
	}
}

func TestAdminDriftListRejectsInvalidFilters(t *testing.T) {
	for _, flag := range []string{"--status=", "--status=closed", "--status=true", "--status=all"} {
		cmd := newAdminDriftListCommand(&config.Config{})
		cmd.SetArgs([]string{flag})
		cmd.SetErr(io.Discard)
		cmd.SetOut(io.Discard)
		var invalid *exitcodes.ValidationError
		require.ErrorAs(t, cmd.Execute(), &invalid)
	}
}
