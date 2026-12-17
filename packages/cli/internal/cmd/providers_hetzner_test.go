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
	for _, want := range []string{"nodes", "lb", "vswitch", "storage", "storage-snapshot-apply", "storage-protection-apply", "firewall"} {
		assert.NotNil(t, findSubcommand(hetzner, want), "expected providers hetzner %s", want)
	}
	storage := findSubcommand(hetzner, "storage")
	assert.Nil(t, storage.Flags().Lookup("apply"), "storage is read-only")
	for _, action := range []string{"storage-snapshot-apply", "storage-protection-apply"} {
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
