package cmd

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

const hetznerApplyReply = `{"operation":"providers.hetzner.storage-snapshot-apply","status":"ready_to_apply","dry_run":true}`

func runHetznerCLI(t *testing.T, cfg *config.Config, args ...string) error {
	t.Helper()
	root := NewRootCommand(cfg)
	root.SetArgs(append([]string{"providers", "hetzner"}, args...))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

func TestProviderHetzner_Subcommands(t *testing.T) {
	hetzner := findSubcommand(NewProvidersCommand(&config.Config{APIEndpoint: "https://api.test.dev"}), "hetzner")
	require.NotNil(t, hetzner)
	for _, want := range []string{"nodes", "lb", "vswitch", "storage", "storage-snapshot-apply", "storage-protection-apply", "storage-snapshot-plan-apply", "storage-writer-apply", "firewall"} {
		assert.NotNil(t, findSubcommand(hetzner, want), "expected providers hetzner %s", want)
	}
	storage := findSubcommand(hetzner, "storage")
	assert.Nil(t, storage.Flags().Lookup("apply"), "storage is read-only")
	for _, action := range []string{"storage-snapshot-apply", "storage-protection-apply", "storage-snapshot-plan-apply", "storage-writer-apply"} {
		cmd := findSubcommand(hetzner, action)
		assert.NotNil(t, cmd.Flags().Lookup("apply"), action)
		assert.NotNil(t, cmd.Flags().Lookup("expect-plan"), action)
	}
}

func TestHetznerSnapshotApply_SendsTheBoxTheDescriptionAndThePlan(t *testing.T) {
	srv, seen, body := captureOperation(t, hetznerApplyReply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	require.NoError(t, runHetznerCLI(t, cfg, "storage-snapshot-apply", "42", "--description", " before the drill ", "--expect-plan", "plan-fixture-1"))
	assert.Equal(t, "POST /v1/providers/hetzner/storage-snapshot-apply", *seen)
	assert.True(t, body.DryRun, "without --apply the request stays a dry-run")
	assert.Equal(t, "42", body.Args["target"])
	assert.Equal(t, "before the drill", body.Args["description"])
	assert.Equal(t, "plan-fixture-1", body.Args["expect_plan"])
}

func TestHetznerProtectionApply_RequiresOnOrOffBeforeCallingTheAPI(t *testing.T) {
	srv, seen, body := captureOperation(t, hetznerApplyReply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	for name, args := range map[string][]string{
		"missing": {"storage-protection-apply", "42"},
		"bad":     {"storage-protection-apply", "42", "--delete-protection", "maybe"},
	} {
		err := runHetznerCLI(t, cfg, args...)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "--delete-protection must be on or off", name)
	}
	assert.Empty(t, *seen, "no request may be sent without a desired state")

	require.NoError(t, runHetznerCLI(t, cfg, "storage-protection-apply", "42", "--delete-protection", "ON"))
	assert.Equal(t, "on", body.Args["delete_protection"])
}

func TestHetznerSnapshotPlanApply_SendsTheScheduleAndThePlan(t *testing.T) {
	srv, seen, body := captureOperation(t, hetznerApplyReply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	require.NoError(t, runHetznerCLI(t, cfg, "storage-snapshot-plan-apply", "42",
		"--max-snapshots", "4", "--hour", "2", "--minute", "0", "--day-of-week", "sunday", "--expect-plan", "plan-fixture-2"))
	assert.Equal(t, "POST /v1/providers/hetzner/storage-snapshot-plan-apply", *seen)
	assert.True(t, body.DryRun, "without --apply the request stays a dry-run")
	assert.Equal(t, map[string]string{
		"target": "42", "max_snapshots": "4", "hour": "2", "minute": "0", "day_of_week": "sunday", "expect_plan": "plan-fixture-2",
	}, body.Args, "minute 0 is sent, not dropped; no day_of_month means every day of the month")
}

func TestHetznerSnapshotPlanApply_RefusesAnIncompleteScheduleBeforeCallingTheAPI(t *testing.T) {
	srv, seen, _ := captureOperation(t, hetznerApplyReply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no schedule":    {[]string{"42"}, "--max-snapshots, --hour, --minute required"},
		"no minute":      {[]string{"42", "--max-snapshots", "3", "--hour", "1"}, "--minute required"},
		"zero snapshots": {[]string{"42", "--max-snapshots", "0", "--hour", "1", "--minute", "0"}, "--max-snapshots must be at least 1"},
		"hour 24":        {[]string{"42", "--max-snapshots", "3", "--hour", "24", "--minute", "0"}, "--hour must be 0 to 23"},
		"both days":      {[]string{"42", "--max-snapshots", "3", "--hour", "1", "--minute", "0", "--day-of-week", "1", "--day-of-month", "1"}, "exclusive"},
		"day 32":         {[]string{"42", "--max-snapshots", "3", "--hour", "1", "--minute", "0", "--day-of-month", "32"}, "--day-of-month must be 1 to 31"},
	} {
		err := runHetznerCLI(t, cfg, append([]string{"storage-snapshot-plan-apply"}, tc.args...)...)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), tc.want, name)
	}
	assert.Empty(t, *seen, "no request may be sent without a complete schedule")
}

func TestHetznerWriterApply_SendsTheStreamAndRefusesAnUnknownOne(t *testing.T) {
	srv, seen, body := captureOperation(t, hetznerApplyReply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	for _, args := range [][]string{{"42"}, {"42", "--stream", "longhorn"}} {
		err := runHetznerCLI(t, cfg, append([]string{"storage-writer-apply"}, args...)...)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--stream must be pgbackrest or cluster-state or labspace-archives")
	}
	assert.Empty(t, *seen, "no request without a stream Enclii can enroll")

	require.NoError(t, runHetznerCLI(t, cfg, "storage-writer-apply", "42", "--stream", "Cluster-State", "--expect-plan", "plan-fixture-4"))
	assert.Equal(t, "POST /v1/providers/hetzner/storage-writer-apply", *seen)
	assert.True(t, body.DryRun)
	assert.Equal(t, map[string]string{"target": "42", "stream": "cluster-state", "expect_plan": "plan-fixture-4"}, body.Args)
	require.NoError(t, runHetznerCLI(t, cfg, "storage-writer-apply", "42", "--stream", "labspace-archives"))
	assert.True(t, body.DryRun)
	assert.Equal(t, "labspace-archives", body.Args["stream"])
}
