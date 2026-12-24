package api

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/hetzner"
)

// providers.hetzner.storage-snapshot-plan-apply: enable or change a Storage
// Box's automatic snapshot plan (owner ruling IR-5, internal-devops RFC 0102).
//
// Hetzner keeps at most one plan per box and replaces it on every
// enable_snapshot_plan call, so enabling and changing are the same request.
// The plan runs in UTC. It keeps the newest max_snapshots automatic snapshots
// and deletes the oldest beyond that, so the dry run refuses a plan that keeps
// fewer than the box already holds: that change would delete snapshots that
// exist today, and Enclii never deletes snapshots. Disabling the plan is not
// an Enclii operation.

var snapshotPlanWeekdays = []string{"", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// snapshotPlanEveryDay are the values that mean "no day restriction".
var snapshotPlanEveryDay = map[string]bool{"": true, "every": true, "daily": true, "any": true, "*": true, "none": true}

// parseSnapshotPlanArgs reads max_snapshots, hour, minute and the optional
// day_of_week / day_of_month. Every problem is reported, not only the first.
func parseSnapshotPlanArgs(req operatorOperationRequest) (*hetzner.SnapshotPlan, []string) {
	var problems []string
	plan := &hetzner.SnapshotPlan{}

	whole := func(names []string, label string, min, max int64, required bool) (int64, bool) {
		raw := operationArg(req, names...)
		if raw == "" {
			if required {
				problems = append(problems, fmt.Sprintf("args.%s is required", label))
			}
			return 0, false
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < min || (max > 0 && n > max) {
			if max > 0 {
				problems = append(problems, fmt.Sprintf("args.%s must be a whole number from %d to %d", label, min, max))
			} else {
				problems = append(problems, fmt.Sprintf("args.%s must be a whole number of at least %d", label, min))
			}
			return 0, false
		}
		return n, true
	}

	plan.MaxSnapshots, _ = whole([]string{"max_snapshots", "max-snapshots"}, "max_snapshots", 1, 0, true)
	plan.Hour, _ = whole([]string{"hour"}, "hour", 0, 23, true)
	plan.Minute, _ = whole([]string{"minute"}, "minute", 0, 59, true)

	if raw := strings.ToLower(operationArg(req, "day_of_week", "day-of-week")); !snapshotPlanEveryDay[raw] {
		day := weekdayNumber(raw)
		if day == 0 {
			problems = append(problems, "args.day_of_week must be 1 (Monday) to 7 (Sunday), a weekday name, or empty for every day")
		} else {
			plan.DayOfWeek = &day
		}
	}
	if raw := strings.ToLower(operationArg(req, "day_of_month", "day-of-month")); !snapshotPlanEveryDay[raw] {
		day, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || day < 1 || day > 31 {
			problems = append(problems, "args.day_of_month must be 1 to 31, or empty for every day")
		} else {
			plan.DayOfMonth = &day
		}
	}
	if plan.DayOfWeek != nil && plan.DayOfMonth != nil {
		problems = append(problems, "set args.day_of_week or args.day_of_month, not both: a plan runs daily, weekly or monthly")
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return plan, nil
}

func weekdayNumber(raw string) int64 {
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if n >= 1 && n <= 7 {
			return n
		}
		return 0
	}
	for i, name := range snapshotPlanWeekdays {
		if i > 0 && len(raw) >= 3 && strings.HasPrefix(strings.ToLower(name), raw) {
			return int64(i)
		}
	}
	return 0
}

// describeSnapshotPlan says a plan in words, e.g. "weekly on Sunday at 03:00
// UTC, keeping 4".
func describeSnapshotPlan(plan *hetzner.SnapshotPlan) string {
	if plan == nil {
		return "no plan (no automatic snapshots)"
	}
	at := fmt.Sprintf("%02d:%02d UTC", plan.Hour, plan.Minute)
	when := "daily at " + at
	switch {
	case plan.DayOfMonth != nil:
		when = fmt.Sprintf("monthly on day %d at %s", *plan.DayOfMonth, at)
	case plan.DayOfWeek != nil && *plan.DayOfWeek >= 1 && *plan.DayOfWeek <= 7:
		when = fmt.Sprintf("weekly on %s at %s", snapshotPlanWeekdays[*plan.DayOfWeek], at)
	case plan.DayOfWeek != nil:
		when = fmt.Sprintf("weekly on day %d at %s", *plan.DayOfWeek, at)
	}
	return fmt.Sprintf("%s, keeping %d", when, plan.MaxSnapshots)
}

func optionalDay(day *int64) string {
	if day == nil {
		return "*"
	}
	return strconv.FormatInt(*day, 10)
}

// snapshotPlanKey is a plan's canonical form for comparison and fingerprints.
func snapshotPlanKey(plan *hetzner.SnapshotPlan) string {
	if plan == nil {
		return "none"
	}
	return fmt.Sprintf("keep=%d at=%02d:%02d dow=%s dom=%s", plan.MaxSnapshots, plan.Hour, plan.Minute, optionalDay(plan.DayOfWeek), optionalDay(plan.DayOfMonth))
}

func sameSnapshotPlan(a, b hetzner.SnapshotPlan) bool {
	return snapshotPlanKey(&a) == snapshotPlanKey(&b)
}

// snapshotPlanWarnings are what an operator should know before applying.
func snapshotPlanWarnings(plan *hetznerStoragePlan) []string {
	var warnings []string
	schedule := plan.schedule
	if schedule.DayOfMonth != nil && *schedule.DayOfMonth > 28 {
		warnings = append(warnings, fmt.Sprintf("months shorter than %d days get no automatic snapshot", *schedule.DayOfMonth))
	}
	if automatic, ok := plan.data["automatic_snapshots"].(int); ok && int64(automatic) >= schedule.MaxSnapshots {
		warnings = append(warnings, fmt.Sprintf("the box already holds %d automatic snapshots, so from the plan's next run Hetzner deletes the oldest automatic snapshot each time it takes a new one", automatic))
	}
	return warnings
}

func hetznerNoopSummary(plan *hetznerStoragePlan, tail string) string {
	if plan.schedule != nil {
		return fmt.Sprintf("%s already has this snapshot plan (%s); %s", plan.box.Name, describeSnapshotPlan(plan.schedule), tail)
	}
	return fmt.Sprintf("%s already has delete protection %s; %s", plan.box.Name, onOff(plan.protect), tail)
}
