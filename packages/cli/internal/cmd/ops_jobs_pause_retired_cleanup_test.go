package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/stretchr/testify/require"
)

func TestJobsPauseRetiredCleanupCLI(t *testing.T) {
	for _, apply := range []bool{false, true} {
		requests := make(chan operationRequest, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req operationRequest
			if r.Method != "POST" || r.URL.Path != "/v1/ops/jobs/pause-retired-cleanup" || json.NewDecoder(r.Body).Decode(&req) != nil {
				http.Error(w, "unexpected request", http.StatusBadRequest)
				return
			}
			requests <- req
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"succeeded"}`))
		}))
		t.Cleanup(server.Close)
		cmd := newOpsJobsCommand(&config.Config{APIEndpoint: server.URL, APIToken: "test"})
		args := []string{"pause-retired-cleanup", "--json"}
		if apply {
			args = append(args, "--apply", "--reason", "reviewed retirement", "--expect-uid", "fixture-uid", "--expect-resource-version", "42")
		}
		cmd.SetArgs(args)
		require.NoError(t, cmd.Execute())
		require.Len(t, requests, 1)
		req := <-requests
		require.Equal(t, "ops.jobs.pause-retired-cleanup", req.Operation)
		require.Empty(t, req.Scope)
		require.Equal(t, !apply, req.DryRun)
		if apply {
			require.Equal(t, map[string]string{"expect_uid": "fixture-uid", "expect_resource_version": "42"}, req.Args)
			require.Equal(t, "reviewed retirement", req.Reason)
		} else {
			require.Empty(t, req.Args)
			require.Empty(t, req.Reason)
		}
	}
}

func TestJobsPauseRetiredCleanupCLIRejectsOverrides(t *testing.T) {
	for _, args := range [][]string{
		{"another"}, {"--namespace", "other"}, {"--project", "other"}, {"--service", "other"},
		{"--expect-uid", "x"}, {"--apply", "--reason", "reviewed"},
		{"--apply", "--reason", "reviewed", "--expect-uid", "x"},
		{"--apply", "--expect-uid", "x", "--expect-resource-version", "42"},
	} {
		cmd := newOpsJobsPauseRetiredCleanupCommand(&config.Config{})
		cmd.SilenceUsage = true
		cmd.SetArgs(args)
		require.Error(t, cmd.Execute(), args)
	}
}
