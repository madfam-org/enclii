package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

// snapshotPlanFlags are the flags of `enclii providers hetzner
// storage-snapshot-plan-apply`. The server validates the schedule again; the
// checks here only keep an incomplete request from being sent.
type snapshotPlanFlags struct {
	maxSnapshots int
	hour         int
	minute       int
	dayOfWeek    string
	dayOfMonth   int
}

func (f *snapshotPlanFlags) register(cmd *cobra.Command) {
	cmd.Flags().IntVar(&f.maxSnapshots, "max-snapshots", 0, "Automatic snapshots to keep; Hetzner deletes the oldest beyond this (required)")
	cmd.Flags().IntVar(&f.hour, "hour", 0, "Hour the plan runs, 0-23 UTC (required)")
	cmd.Flags().IntVar(&f.minute, "minute", 0, "Minute the plan runs, 0-59 (required)")
	cmd.Flags().StringVar(&f.dayOfWeek, "day-of-week", "", "Run weekly on this day: 1 (Monday) to 7 (Sunday) or a weekday name; omit for every day")
	cmd.Flags().IntVar(&f.dayOfMonth, "day-of-month", 0, "Run monthly on this day, 1-31; omit for every day")
}

func (f *snapshotPlanFlags) addArgs(cmd *cobra.Command, extra map[string]string) error {
	var missing []string
	for _, name := range []string{"max-snapshots", "hour", "minute"} {
		if !cmd.Flags().Changed(name) {
			missing = append(missing, "--"+name)
		}
	}
	if len(missing) > 0 {
		return &exitcodes.ValidationError{Err: fmt.Errorf("%s required: a snapshot plan needs how many to keep and the UTC time it runs", strings.Join(missing, ", "))}
	}
	switch {
	case f.maxSnapshots < 1:
		return &exitcodes.ValidationError{Err: fmt.Errorf("--max-snapshots must be at least 1")}
	case f.hour < 0 || f.hour > 23:
		return &exitcodes.ValidationError{Err: fmt.Errorf("--hour must be 0 to 23 (UTC)")}
	case f.minute < 0 || f.minute > 59:
		return &exitcodes.ValidationError{Err: fmt.Errorf("--minute must be 0 to 59")}
	}
	dayOfWeek := strings.TrimSpace(f.dayOfWeek)
	dayOfMonthSet := cmd.Flags().Changed("day-of-month")
	if dayOfWeek != "" && dayOfMonthSet {
		return &exitcodes.ValidationError{Err: fmt.Errorf("--day-of-week and --day-of-month are exclusive: a plan runs daily, weekly or monthly")}
	}
	if dayOfMonthSet && (f.dayOfMonth < 1 || f.dayOfMonth > 31) {
		return &exitcodes.ValidationError{Err: fmt.Errorf("--day-of-month must be 1 to 31")}
	}
	extra["max_snapshots"] = strconv.Itoa(f.maxSnapshots)
	extra["hour"] = strconv.Itoa(f.hour)
	extra["minute"] = strconv.Itoa(f.minute)
	if dayOfWeek != "" {
		extra["day_of_week"] = dayOfWeek
	}
	if dayOfMonthSet {
		extra["day_of_month"] = strconv.Itoa(f.dayOfMonth)
	}
	return nil
}

const snapshotPlanApplyLong = `Enable or change a Storage Box's automatic snapshot plan (tenant zero only).

A box has at most one plan, in UTC. Hetzner replaces the plan on every change,
keeps the newest --max-snapshots automatic snapshots and deletes the oldest
beyond that. The dry run (the default) reads the box and its snapshots and
prints the plan; the apply sends exactly that plan with the read-and-write
token and is refused without --expect-plan.

  - A plan that keeps fewer automatic snapshots than the box already holds is
    refused: it would delete snapshots that exist today, and Enclii never
    deletes snapshots. Lower it in the Hetzner Console if that is intended.
  - --max-snapshots cannot exceed the box type's automatic snapshot limit.
  - Disabling the plan is not an Enclii operation.

Examples:
  # Plan a daily snapshot at 03:00 UTC, keeping 7 (dry run)
  enclii providers hetzner storage-snapshot-plan-apply <box-id> --max-snapshots 7 --hour 3 --minute 0

  # Plan a weekly snapshot on Sunday at 02:30 UTC, keeping 4, then apply it
  enclii providers hetzner storage-snapshot-plan-apply <box-id> --max-snapshots 4 --hour 2 --minute 30 --day-of-week sunday
  enclii providers hetzner storage-snapshot-plan-apply <box-id> --max-snapshots 4 --hour 2 --minute 30 --day-of-week sunday \
    --apply --expect-plan <plan_fingerprint> --reason "weekly snapshots of the backup box"`

// writerStreams are the streams the server can enroll a writer for.
var writerStreams = []string{"pgbackrest", "cluster-state", "labspace-archives"}

func validateWriterStream(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	for _, stream := range writerStreams {
		if value == stream {
			return value, nil
		}
	}
	return "", &exitcodes.ValidationError{Err: fmt.Errorf("--stream must be %s", strings.Join(writerStreams, " or "))}
}

const writerApplyLong = `Give one backup stream of a Storage Box its own subaccount and an in-cluster
writer (tenant zero only).

The subaccount's home directory is the stream's folder, so the writer can touch
nothing else. Enclii generates its password and the writer's SSH key (and, for
pgbackrest, repo2's cipher passphrase) server-side and keeps them in Vault; no
person sees them and the password is never projected into the cluster. The
apply creates the subaccount with the read-and-write token, logs in once with
the password over SSH (port 23) to install the key, pins the box's host keys,
and syncs any standing ExternalSecrets for the writer.

  - The dry run plans "create", "resume" (a subaccount whose enrollment did not
    finish; Vault holds its credential) or "noop" (already enrolled).
  - A subaccount labelled for the stream whose password Vault does not hold is
    refused: Enclii never resets or deletes a subaccount.
  - cluster-state starts writing at its next run (03:15 UTC). pgbackrest repo2
    is turned on by a separate change that restarts Postgres with it.
  - labspace-archives is for one-off Jobs. Enrollment neither starts a
    transfer nor creates a standing secret projection or schedule.

Examples:
  enclii providers hetzner storage-writer-apply <box-id> --stream cluster-state
  enclii providers hetzner storage-writer-apply <box-id> --stream cluster-state \
    --apply --expect-plan <plan_fingerprint> --reason "IR-10 cluster-state stream"

Runbook: docs/runbooks/STORAGE_BOX_WRITERS.md`
