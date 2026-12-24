package cmd

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

const cloudflareWebAnalyticsReply = `{"operation":"providers.cloudflare.web-analytics-apply","status":"ready_to_apply","dry_run":true}`

func runCloudflareCLI(t *testing.T, cfg *config.Config, args ...string) error {
	t.Helper()
	root := NewRootCommand(cfg)
	root.SetArgs(append([]string{"providers", "cloudflare"}, args...))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

// web-analytics-apply writes one switch on a live zone, so the CLI refuses to
// send a request that does not say which way to set it.
func TestCloudflareWebAnalyticsApply_RequiresOnOrOffBeforeCallingTheAPI(t *testing.T) {
	srv, seen, body := captureOperation(t, cloudflareWebAnalyticsReply)
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "tok"}

	for name, args := range map[string][]string{
		"missing": {"web-analytics-apply", "example.com"},
		"bad":     {"web-analytics-apply", "example.com", "--injection", "disabled"},
	} {
		err := runCloudflareCLI(t, cfg, args...)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "--injection must be on or off", name)
	}
	assert.Empty(t, *seen, "no request may be sent without a desired state")

	require.NoError(t, runCloudflareCLI(t, cfg, "web-analytics-apply", "example.com", "--injection", "OFF"))
	assert.Equal(t, "POST /v1/providers/cloudflare/web-analytics-apply", *seen)
	assert.True(t, body.DryRun, "without --apply the request stays a dry-run")
	assert.Equal(t, map[string]string{"target": "example.com", "injection": "off"}, body.Args)
}

func TestCloudflareWebAnalyticsApply_IsMutating(t *testing.T) {
	cmd := findSubcommand(findSubcommand(NewProvidersCommand(&config.Config{APIEndpoint: "https://api.test.dev"}), "cloudflare"), "web-analytics-apply")
	require.NotNil(t, cmd)
	for _, want := range []string{"apply", "reason", "json", "injection"} {
		assert.NotNil(t, cmd.Flags().Lookup(want), "expected --%s", want)
	}
	assert.Equal(t, "web-analytics-apply [target]", cmd.Use)
}
