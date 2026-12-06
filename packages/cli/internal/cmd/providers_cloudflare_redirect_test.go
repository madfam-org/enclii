package cmd

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

const redirectApplyReply = `{"operation":"providers.cloudflare.redirect-apply","status":"ready_to_apply","dry_run":true}`

func runRedirectCLI(t *testing.T, cfg *config.Config, args ...string) error {
	t.Helper()
	root := NewRootCommand(cfg)
	root.SetArgs(append([]string{"providers", "cloudflare"}, args...))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

// A redirect changes where visitors land, so the CLI states every choice in
// the request instead of leaving the server to read an absent value: path and
// query are carried over unless the operator says otherwise.
func TestRedirectApply_IsADryRunThatStatesEveryChoice(t *testing.T) {
	srv, seen, body := captureOperation(t, redirectApplyReply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	require.NoError(t, runRedirectCLI(t, cfg, "redirect-apply", "old.example.com", "--to", " https://new.example.com "))
	assert.Equal(t, "POST /v1/providers/cloudflare/redirect-apply", *seen)
	assert.Equal(t, "providers.cloudflare.redirect-apply", body.Operation)
	assert.True(t, body.DryRun, "without --apply the request stays a dry-run")
	assert.Equal(t, "old.example.com", body.Args["target"])
	assert.Equal(t, "https://new.example.com", body.Args["to"])
	assert.Equal(t, "true", body.Args["preserve_path"])
	assert.Equal(t, "true", body.Args["preserve_query"])
	assert.Equal(t, "false", body.Args["include_subdomains"])
	_, hasStatus := body.Args["status"]
	assert.False(t, hasStatus, "an unset --status is left to the server's default")
	_, hasReplace := body.Args["replace"]
	assert.False(t, hasReplace, "an overwrite is never implied")
	_, hasPending := body.Args["allow_pending_zone"]
	assert.False(t, hasPending, "staging in a pending zone is never implied")
	_, hasLive := body.Args["allow_live_records"]
	assert.False(t, hasLive, "capturing live records is never implied")
}

func TestRedirectApply_SendsTheOptionsItWasGiven(t *testing.T) {
	srv, _, body := captureOperation(t, redirectApplyReply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	require.NoError(t, runRedirectCLI(t, cfg, "redirect-apply", "alias.example",
		"--to", "https://canonical.example", "--status", "302", "--include-subdomains",
		"--preserve-path=false", "--preserve-query=false", "--replace", "--allow-pending-zone", "--allow-live-records"))
	assert.Equal(t, "302", body.Args["status"])
	assert.Equal(t, "true", body.Args["include_subdomains"])
	assert.Equal(t, "false", body.Args["preserve_path"])
	assert.Equal(t, "false", body.Args["preserve_query"])
	assert.Equal(t, "true", body.Args["replace"])
	assert.Equal(t, "true", body.Args["allow_pending_zone"])
	assert.Equal(t, "true", body.Args["allow_live_records"])
}

// --allow-live-records belongs to redirect-apply alone.
func TestRedirectApply_AllowLiveRecordsIsOnlyOnRedirectApply(t *testing.T) {
	cloudflare := findSubcommand(NewProvidersCommand(&config.Config{APIEndpoint: "https://api.test.dev"}), "cloudflare")
	for _, sub := range cloudflare.Commands() {
		assert.Equal(t, sub.Name() == "redirect-apply", sub.Flags().Lookup("allow-live-records") != nil,
			"--allow-live-records on cloudflare %s", sub.Name())
	}
}

func TestRedirectApply_RequiresADestinationBeforeCallingTheAPI(t *testing.T) {
	srv, seen, _ := captureOperation(t, redirectApplyReply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	for name, args := range map[string][]string{
		"missing": {"redirect-apply", "old.example.com"},
		"blank":   {"redirect-apply", "old.example.com", "--to", "   "},
	} {
		err := runRedirectCLI(t, cfg, args...)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "--to is required", name)
	}
	assert.Empty(t, *seen, "no request may be sent without a destination")
}

func TestRedirects_IsReadOnly(t *testing.T) {
	cfg := &config.Config{APIEndpoint: "https://api.test.dev"}
	redirects := findSubcommand(findSubcommand(NewProvidersCommand(cfg), "cloudflare"), "redirects")
	require.NotNil(t, redirects)
	assert.NotNil(t, redirects.Flags().Lookup("json"), "expected --json")
	assert.Nil(t, redirects.Flags().Lookup("apply"), "redirects is read-only and must not offer --apply")
	assert.Nil(t, redirects.Flags().Lookup("reason"), "redirects is read-only and must not offer --reason")

	srv, seen, body := captureOperation(t, `{"operation":"providers.cloudflare.redirects","status":"succeeded","dry_run":true}`)
	require.NoError(t, runRedirectCLI(t, &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}, "redirects", "alias.example"))
	assert.Equal(t, "POST /v1/providers/cloudflare/redirects", *seen)
	assert.True(t, body.DryRun)
	assert.Equal(t, "alias.example", body.Args["target"])
}

// dns-apply has always accepted allow_pending_zone on the server. The flag is
// what lets an operator stage records ahead of a nameserver move without
// writing the API request by hand; it must be opt-in and absent otherwise.
func TestDNSApply_AllowPendingZoneIsOptIn(t *testing.T) {
	reply := `{"operation":"providers.cloudflare.dns-apply","status":"ready_to_apply","dry_run":true}`
	srv, _, body := captureOperation(t, reply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	require.NoError(t, runRedirectCLI(t, cfg, "dns-apply", "alias.example", "--type", "A", "--content", "192.0.2.1"))
	_, hasPending := body.Args["allow_pending_zone"]
	assert.False(t, hasPending)

	require.NoError(t, runRedirectCLI(t, cfg, "dns-apply", "alias.example", "--type", "A", "--content", "192.0.2.1", "--allow-pending-zone"))
	assert.Equal(t, "true", body.Args["allow_pending_zone"])

	// The flag belongs to the two verbs that can stage. No other verb grows it.
	cloudflare := findSubcommand(NewProvidersCommand(cfg), "cloudflare")
	for _, sub := range cloudflare.Commands() {
		has := sub.Flags().Lookup("allow-pending-zone") != nil
		want := sub.Name() == "dns-apply" || sub.Name() == "redirect-apply"
		assert.Equal(t, want, has, "--allow-pending-zone on cloudflare %s", sub.Name())
	}
}
