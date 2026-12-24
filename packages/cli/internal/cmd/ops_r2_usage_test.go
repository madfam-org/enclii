package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

func mustFindCommand(t *testing.T, root *cobra.Command, path ...string) *cobra.Command {
	t.Helper()
	cmd, _, err := root.Find(path)
	require.NoError(t, err)
	require.Equal(t, path[len(path)-1], cmd.Name(), "command %v is registered", path)
	return cmd
}

func TestTheNewReadsAndTheMintAreRegistered(t *testing.T) {
	cfg := &config.Config{}
	ops := NewOpsCommand(cfg)
	mustFindCommand(t, ops, "storage", "backup-target")
	mustFindCommand(t, ops, "secrets", "provision-cloudflare-analytics")
	r2 := mustFindCommand(t, NewProvidersCommand(cfg), "cloudflare", "r2")
	assert.NotNil(t, r2.Flags().Lookup("days"), "the R2 read takes a period")
	assert.Nil(t, r2.Flags().Lookup("apply"), "the R2 read cannot be applied")
}

func TestProvidersCloudflareR2SendsThePeriodAndNeverApplies(t *testing.T) {
	var got []operationRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/providers/cloudflare/r2", r.URL.Path)
		var req operationRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		got = append(got, req)
		_, _ = w.Write([]byte(`{"operation":"providers.cloudflare.r2","status":"succeeded"}`))
	}))
	defer srv.Close()
	run := func(args ...string) error {
		cmd := newProviderCloudflareR2Command(&config.Config{APIEndpoint: srv.URL, APIToken: "synthetic"})
		cmd.SetArgs(append(args, "--json"))
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		return cmd.Execute()
	}
	require.NoError(t, run("backups-fixture"))
	require.NoError(t, run("backups-fixture", "--days", "30", "--prefixes", "backupstore/, pgbackrest/"))
	require.NoError(t, run("--since", "2026-11-28T00:00:00Z", "--until", "2026-12-05T00:00:00Z"))
	require.Len(t, got, 3)
	for _, req := range got {
		assert.True(t, req.DryRun, "a read is always a dry run")
		assert.Equal(t, "providers.cloudflare.r2", req.Operation)
	}
	assert.Equal(t, "backups-fixture", got[0].Args["target"])
	assert.Empty(t, got[0].Args["days"], "the server's default period applies unless --days is passed")
	assert.Equal(t, "30", got[1].Args["days"])
	assert.Equal(t, "backupstore/,pgbackrest/", got[1].Args["prefixes"])
	assert.Empty(t, got[2].Args["target"], "no bucket means the whole account")
	assert.Equal(t, "2026-11-28T00:00:00Z", got[2].Args["since"])
	assert.Equal(t, "2026-12-05T00:00:00Z", got[2].Args["until"])

	assert.Error(t, run("b", "--days", "40"))
	assert.Error(t, run("b", "--days", "3", "--since", "2026-11-28T00:00:00Z"))
	assert.Len(t, got, 3, "an invalid flag set must not reach the API")
}

func TestOpsSecretsProvisionCloudflareAnalyticsRefusesAnUnboundApply(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"operation":"ops.secrets.provision-cloudflare-analytics","status":"succeeded"}`))
	}))
	defer srv.Close()
	for _, args := range [][]string{
		{"--apply", "--reason", "r", "--idempotency-key", "k"},
		{"--apply", "--reason", "r", "--expect-plan", "abc"},
		{"--expect-plan", "abc"},
	} {
		cmd := newOpsSecretsProvisionCloudflareAnalyticsCommand(&config.Config{APIEndpoint: srv.URL, APIToken: "synthetic"})
		cmd.SetArgs(args)
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		assert.Error(t, cmd.Execute(), args)
	}
	assert.Equal(t, 0, calls, "an invalid flag set must not reach the API")
}

func TestOpsSecretsProvisionCloudflareAnalyticsDryRunAndApplyRequests(t *testing.T) {
	var got []operationRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/ops/secrets/provision-cloudflare-analytics", r.URL.Path)
		var req operationRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		got = append(got, req)
		_, _ = w.Write([]byte(`{"operation":"ops.secrets.provision-cloudflare-analytics","status":"ready_to_apply"}`))
	}))
	defer srv.Close()
	run := func(args ...string) {
		cmd := newOpsSecretsProvisionCloudflareAnalyticsCommand(&config.Config{APIEndpoint: srv.URL, APIToken: "synthetic"})
		cmd.SetArgs(append(args, "--json"))
		cmd.SetOut(io.Discard)
		require.NoError(t, cmd.Execute())
	}
	run()
	run("--rotate", "--apply", "--expect-plan", "abc123", "--idempotency-key", "cf-analytics-1", "--reason", "read R2 operations by call type")
	require.Len(t, got, 2)
	assert.True(t, got[0].DryRun)
	assert.Empty(t, got[0].Args["expected_plan"])
	assert.False(t, got[1].DryRun)
	assert.Equal(t, "abc123", got[1].Args["expected_plan"])
	assert.Equal(t, "true", got[1].Args["rotate"])
	assert.Equal(t, "cf-analytics-1", got[1].IdempotencyKey)
}
