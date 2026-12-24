package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

const waybillRegistryFixture = `{"targets":[{"id":"enclii/waybill-internal-api-key","keys":["waybill_internal_api_key"],"initialization_only":true}]}`

func submitIntakeFixture(t *testing.T, registry string, status int, reply string, args ...string) ([]string, string, error) {
	t.Helper()
	var posts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/secrets/intake/targets":
			_, _ = io.WriteString(w, registry)
		case "POST /v1/secrets/intake":
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			posts = append(posts, string(body))
			w.WriteHeader(status)
			_, _ = io.WriteString(w, reply)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cmd := newSecretsIntakeSubmitCommand(&config.Config{APIEndpoint: server.URL})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.SetArgs(append([]string{"--reason", "fixture"}, args...))
	var err error
	output := captureStdoutStderr(t, func() { err = cmd.Execute() })
	return posts, output, err
}

func TestWaybillIntakeRejectsInputsBeforePromptOrPost(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"missing generation", nil},
		{"unknown", []string{"--generate", "unrecognized"}},
		{"extra", []string{"--generate", waybillIntakeKey + ",another"}},
		{"duplicate", []string{"--generate", waybillIntakeKey + "," + waybillIntakeKey}},
		{"stdin", []string{"--generate", waybillIntakeKey, "--stdin"}},
		{"file", []string{"--generate", waybillIntakeKey, "--value-file", "/does-not-exist"}},
		{"empty file flag", []string{"--generate", waybillIntakeKey, "--value-file="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			posts, output, err := submitIntakeFixture(t, waybillRegistryFixture, http.StatusAccepted, "{}", append([]string{waybillIntakeTarget}, tc.flags...)...)
			require.ErrorContains(t, err, "--generate waybill_internal_api_key")
			require.Empty(t, posts)
			require.Empty(t, output)
		})
	}
}

func TestWaybillIntakeRejectsLegacyOrUnexpectedRegistry(t *testing.T) {
	for _, registry := range []string{
		`{"targets":[]}`,
		strings.Replace(waybillRegistryFixture, `,"initialization_only":true`, "", 1),
		strings.Replace(waybillRegistryFixture, "true", "false", 1),
		strings.Replace(waybillRegistryFixture, waybillIntakeKey, "other", 1),
		strings.Replace(waybillRegistryFixture, `"waybill_internal_api_key"`, `"waybill_internal_api_key","extra"`, 1),
	} {
		posts, output, err := submitIntakeFixture(t, registry, http.StatusAccepted, "{}", waybillIntakeTarget, "--generate", waybillIntakeKey)
		require.Error(t, err)
		require.Empty(t, posts)
		require.Empty(t, output)
	}
}

func TestWaybillIntakeExclusiveWireFormatAndRedactedReceipt(t *testing.T) {
	for _, tc := range []struct{ name, receipt, want, refreshed string }{
		{"projection pending", `"status":"initialized","external_secret_refreshed":false`, "Projection sync required", "false"},
		{"refresh requested", `"status":"initialized","external_secret_refreshed":true`, "Refresh requested. Verify projection sync", "true"},
		{"legacy", `"status":"ready"`, "legacy receipt, initialization unverified", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := `{"intake_id":"int_123","message":"ready, retry","reason":"private fixture",` + tc.receipt + "}"
			posts, output, err := submitIntakeFixture(t, waybillRegistryFixture, http.StatusAccepted, reply, waybillIntakeTarget, "--generate", waybillIntakeKey)
			require.NoError(t, err)
			require.Len(t, posts, 1)
			require.JSONEq(t, `{"target":"enclii/waybill-internal-api-key","reason":"fixture","waybill_initialize":true}`, posts[0])
			require.Contains(t, output, "intake_id: int_123")
			require.Contains(t, output, "external_secret_refreshed: "+tc.refreshed)
			require.Contains(t, output, tc.want)
			require.Contains(t, output, "Do not resubmit")
			for _, forbidden := range []string{"ready", "retry", "private fixture", "enter value"} {
				require.NotContains(t, strings.ToLower(output), forbidden)
			}
		})
	}
}

func TestWaybillIntakeMixedVersionFailureNeverReplays(t *testing.T) {
	posts, output, err := submitIntakeFixture(t, waybillRegistryFixture, http.StatusBadRequest, `{"error":"legacy rejection"}`, waybillIntakeTarget, "--generate", waybillIntakeKey)
	require.ErrorContains(t, err, "inspect custody")
	require.NotContains(t, err.Error(), "legacy rejection")
	require.Len(t, posts, 1)
	require.Empty(t, output)
}

func TestWaybillIntakePreservesJSONAndUnrelatedGeneration(t *testing.T) {
	const receipt = `{"intake_id":"int_123","status":"initialized","external_secret_refreshed":false}`
	posts, output, err := submitIntakeFixture(t, waybillRegistryFixture, http.StatusAccepted, receipt, waybillIntakeTarget, "--generate", waybillIntakeKey, "--json")
	require.NoError(t, err)
	require.Len(t, posts, 1)
	require.Equal(t, receipt+"\n", output)

	posts, output, err = submitIntakeFixture(t, `{"targets":[{"id":"fixture/other","keys":["other"]}]}`, http.StatusAccepted,
		`{"intake_id":"int_234","status":"ready"}`, "fixture/other", "--generate", "other")
	require.NoError(t, err)
	require.Len(t, posts, 1)
	require.JSONEq(t, `{"target":"fixture/other","reason":"fixture","values":{},"generate":["other"]}`, posts[0])
	require.Contains(t, output, "intake int_234 is ready")
}
