package cmd

import (
	"fmt"
	"strings"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/spf13/cobra"
)

func newOpsJobsPauseRetiredCleanupCommand(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	var uid, version string
	cmd := &cobra.Command{
		Use:   "pause-retired-cleanup",
		Short: "Plan a pause of the retired enclii/replicaset-cleanup schedule only",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var args map[string]string
			if flags.apply {
				if strings.TrimSpace(uid) == "" || strings.TrimSpace(version) == "" {
					return fmt.Errorf("apply requires --expect-uid and --expect-resource-version from the reviewed plan")
				}
				args = map[string]string{"expect_uid": uid, "expect_resource_version": version}
			} else if uid != "" || version != "" || flags.reason != "" {
				return fmt.Errorf("review flags and reason are only valid with --apply")
			}
			return runOperation(cmd, cfg, opsPath("jobs", "pause-retired-cleanup"), "ops.jobs.pause-retired-cleanup", flags, args)
		},
	}
	// No target, project, namespace, or service can be supplied.
	cmd.Flags().BoolVar(&flags.jsonOut, "json", false, "Emit machine-readable JSON")
	cmd.Flags().BoolVar(&flags.apply, "apply", false, "Pause only the reviewed schedule (default is a read-only plan)")
	cmd.Flags().StringVar(&flags.reason, "reason", "", "Audit reason required with --apply")
	cmd.Flags().StringVar(&uid, "expect-uid", "", "CronJob UID from the reviewed plan")
	cmd.Flags().StringVar(&version, "expect-resource-version", "", "CronJob resourceVersion from the reviewed plan")
	return cmd
}
