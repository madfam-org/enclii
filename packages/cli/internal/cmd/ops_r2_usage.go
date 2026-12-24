package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

// newProviderCloudflareR2Command reads R2 usage: operations by call type and
// billing class, the hourly shape, response status codes and storage, for one
// bucket or for the whole account. Read-only.
func newProviderCloudflareR2Command(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	var days int
	var since, until string
	var prefixes []string
	cmd := &cobra.Command{
		Use:   "r2 [bucket]",
		Short: "Read R2 usage: operations by call type and class, hourly shape, storage",
		Long: `Read Cloudflare R2 usage through Enclii, for one bucket or (with no argument)
for the whole account. Read-only.

The answer splits Class A operations into listings and writes, lists every call
type with its billing class, gives the hourly shape and the response status
codes, and the latest storage reading. Cloudflare's dataset has no storage-class
or key-prefix dimension in its documentation: the read tries both and says so
when Cloudflare refuses. --prefixes filters on the object name of each operation
and is partial by nature (a listing may carry no object name).

The default period is the last 7 days, ending at the last whole UTC hour.
Cloudflare answers at most 31 days per read.

It reads with a read-only analytics token that Switchyard mints and stores
itself; until that exists the answer is adapter_unconfigured and names
"enclii ops secrets provision-cloudflare-analytics".

Examples:
  enclii providers cloudflare r2 my-bucket --json
  enclii providers cloudflare r2 my-bucket --days 30 --json
  enclii providers cloudflare r2 my-bucket --since 2026-11-28T00:00:00Z --until 2026-12-05T00:00:00Z
  enclii providers cloudflare r2 my-bucket --prefixes backupstore/,pgbackrest/ --json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			extra := map[string]string{}
			if len(args) == 1 {
				extra["target"] = strings.TrimSpace(args[0])
			}
			since, until = strings.TrimSpace(since), strings.TrimSpace(until)
			if cmd.Flags().Changed("days") {
				if since != "" {
					return &exitcodes.ValidationError{Err: fmt.Errorf("pass --days or --since, not both")}
				}
				if days < 1 || days > 31 {
					return &exitcodes.ValidationError{Err: fmt.Errorf("--days must be from 1 to 31")}
				}
				extra["days"] = fmt.Sprint(days)
			}
			if since != "" {
				extra["since"] = since
			}
			if until != "" {
				extra["until"] = until
			}
			var cleaned []string
			for _, prefix := range prefixes {
				if prefix = strings.TrimSpace(prefix); prefix != "" {
					cleaned = append(cleaned, prefix)
				}
			}
			if len(cleaned) > 0 {
				extra["prefixes"] = strings.Join(cleaned, ",")
			}
			flags.apply = false
			return runOperation(cmd, cfg, providerPath("cloudflare", "r2"), "providers.cloudflare.r2", flags, extra)
		},
	}
	addReadFlags(cmd, &flags)
	cmd.Flags().IntVar(&days, "days", 7, "Days to read, ending at the last whole UTC hour (1 to 31)")
	cmd.Flags().StringVar(&since, "since", "", "Start of the period as an RFC 3339 instant (instead of --days)")
	cmd.Flags().StringVar(&until, "until", "", "End of the period as an RFC 3339 instant (default: the last whole UTC hour)")
	cmd.Flags().StringSliceVar(&prefixes, "prefixes", nil, "Literal key prefixes for the optional by_prefix section (comma-separated, at most 12)")
	return cmd
}

// newOpsSecretsProvisionCloudflareAnalyticsCommand mints the read-only
// Cloudflare analytics token the R2 usage read needs. Switchyard mints it,
// proves it can read and merges it into Vault; no value is ever printed, and
// no human ever holds it.
func newOpsSecretsProvisionCloudflareAnalyticsCommand(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	var expected string
	var rotate bool
	cmd := &cobra.Command{
		Use:   "provision-cloudflare-analytics",
		Short: "Mint the read-only Cloudflare analytics token for R2 usage reads into Vault",
		Long: `Provision the read-only Cloudflare analytics credential, server-side.

Switchyard mints an account-owned Cloudflare token that holds only "Account
Analytics Read" on the platform account (it can change nothing), proves the new
token can read R2 analytics, and merges its id and value into the Vault path of
the intake target enclii/cloudflare-analytics-read. "enclii providers cloudflare
r2" reads with it. The token is never returned or printed.

Without --apply this is a dry run: it prints the plan (mint, rotate or keep,
the Vault keys) and a plan_hash, and writes nothing. Apply with the reviewed
plan, a reason and an idempotency key:

  enclii ops secrets provision-cloudflare-analytics --apply --expect-plan <plan_hash> \
    --idempotency-key <key> --reason "..."

When Vault already holds the credential the plan is "keep" and an apply writes
nothing. --rotate mints a new token and revokes the previous one once the new
one is stored. A token that cannot read is revoked and nothing is stored.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			expected = strings.TrimSpace(expected)
			if flags.apply && expected == "" {
				return &exitcodes.ValidationError{Err: fmt.Errorf("--apply requires --expect-plan with the plan_hash of the reviewed dry run")}
			}
			if !flags.apply && expected != "" {
				return &exitcodes.ValidationError{Err: fmt.Errorf("--expect-plan requires --apply")}
			}
			if flags.apply && strings.TrimSpace(flags.idempotencyKey) == "" {
				return &exitcodes.ValidationError{Err: fmt.Errorf("--apply requires --idempotency-key")}
			}
			extra := map[string]string{}
			if expected != "" {
				extra["expected_plan"] = expected
			}
			if rotate {
				extra["rotate"] = "true"
			}
			return runOperation(cmd, cfg, opsPath("secrets", "provision-cloudflare-analytics"), "ops.secrets.provision-cloudflare-analytics", flags, extra)
		},
	}
	addOperationFlags(cmd, &flags)
	cmd.Flags().StringVar(&expected, "expect-plan", "", "plan_hash returned by the reviewed dry run (required with --apply)")
	cmd.Flags().BoolVar(&rotate, "rotate", false, "Mint a new token even though Vault already holds one (the dry run and the apply must both pass it)")
	return cmd
}
