package cmd

import (
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

const cloudflareEstateReply = `{"operation":"providers.cloudflare.tunnel","status":"succeeded","dry_run":true}`

func TestProviderCloudflare_EstateReadsAreReadOnly(t *testing.T) {
	cloudflare := findSubcommand(NewProvidersCommand(&config.Config{APIEndpoint: "https://api.test.dev"}), "cloudflare")
	require.NotNil(t, cloudflare)
	for _, action := range []string{"tunnel", "r2-bucket", "access"} {
		cmd := findSubcommand(cloudflare, action)
		require.NotNil(t, cmd, "expected providers cloudflare %s", action)
		assert.Nil(t, cmd.Flags().Lookup("apply"), "%s is read-only", action)
	}
}

func TestProviderCloudflare_EstateReadSendsTheTargetAsADryRun(t *testing.T) {
	for _, tc := range []struct{ action, target string }{
		{"tunnel", "00000000-0000-4000-8000-000000000001"},
		{"r2-bucket", "backups-fixture"},
		{"access", "00000000-0000-4000-8000-0000000000a1"},
	} {
		srv, seen, body := captureOperation(t, cloudflareEstateReply)
		root := NewRootCommand(&config.Config{APIEndpoint: srv.URL, APIToken: "tok"})
		root.SetArgs([]string{"providers", "cloudflare", tc.action, tc.target})
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		require.NoError(t, root.Execute(), tc.action)
		assert.Equal(t, "POST /v1/providers/cloudflare/"+tc.action, *seen)
		assert.True(t, body.DryRun, tc.action)
		assert.Equal(t, tc.target, body.Args["target"], tc.action)
	}
}
