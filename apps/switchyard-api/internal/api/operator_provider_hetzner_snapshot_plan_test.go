package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/hetzner"
)

func planArgs(extra map[string]string) map[string]string {
	args := map[string]string{"target": "42", "max_snapshots": "4", "hour": "2", "minute": "30", "day_of_week": "sun"}
	for k, v := range extra {
		if v == "" {
			delete(args, k)
			continue
		}
		args[k] = v
	}
	return args
}

func TestSnapshotPlanApplyEnablesAPlanOnABoxWithoutOne(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, hetznerFixtureWriteToken, pgbackrestR2Only)
	f.fake.plan = "null"

	code, plan, _ := f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{DryRun: true, Args: planArgs(nil)})
	require.Equal(t, http.StatusOK, code, plan)
	require.Equal(t, "ready_to_apply", plan["status"], plan)
	data := plan["data"].(map[string]any)
	require.Equal(t, "enable", data["mutation"])
	require.Equal(t, "weekly on Sunday at 02:30 UTC, keeping 4", data["desired_snapshot_plan_text"])
	require.Contains(t, plan["summary"], "will enable automatic snapshots on backups: weekly on Sunday at 02:30 UTC, keeping 4")
	require.Empty(t, f.fake.posts, "a dry run writes nothing")

	args := planArgs(map[string]string{"expect_plan": data["plan_fingerprint"].(string)})
	code, resp, _ := f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{Reason: "nightly snapshots", Args: args})
	require.Equal(t, http.StatusOK, code, resp)
	require.Equal(t, "succeeded", resp["status"])
	require.Equal(t, []string{"/storage_boxes/42/actions/enable_snapshot_plan"}, f.fake.posts)
	require.Equal(t, map[string]any{"max_snapshots": 4.0, "hour": 2.0, "minute": 30.0, "day_of_week": 7.0, "day_of_month": nil}, f.fake.postBodies[0],
		"the body names every field; null means every day")
	require.Equal(t, "Bearer "+hetznerFixtureWriteToken, f.fake.authSeen[len(f.fake.authSeen)-1])

	// The reviewed plan described a box without a plan; it has one now, so
	// the old fingerprint is stale, and a fresh dry run is a noop.
	code, resp, _ = f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{Reason: "again", Args: args})
	require.Equal(t, http.StatusConflict, code, resp)
	require.Equal(t, "plan_changed", resp["status"])
	_, resp, _ = f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{DryRun: true, Args: planArgs(nil)})
	require.Equal(t, "noop", resp["status"], "the same schedule again is a noop, not a second write")
	require.Contains(t, resp["summary"], "already has this snapshot plan")
	require.Len(t, f.fake.posts, 1)
}

func TestSnapshotPlanApplyChangesAnExistingPlanOnlyWithTheReviewedFingerprint(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, hetznerFixtureWriteToken, pgbackrestR2Only)
	args := planArgs(map[string]string{"max_snapshots": "12", "hour": "4", "minute": "15", "day_of_week": ""})

	_, plan, _ := f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{DryRun: true, Args: args})
	require.Equal(t, "ready_to_apply", plan["status"], plan)
	data := plan["data"].(map[string]any)
	require.Equal(t, "change", data["mutation"])
	require.Contains(t, plan["summary"], "from daily at 03:00 UTC, keeping 10 to daily at 04:15 UTC, keeping 12")

	stale := planArgs(map[string]string{"max_snapshots": "12", "hour": "4", "minute": "15", "day_of_week": "", "expect_plan": "000000000000"})
	code, resp, _ := f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{Reason: "r", Args: stale})
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, "plan_changed", resp["status"])
	require.Empty(t, f.fake.posts)

	// A different schedule than the one reviewed is a different plan.
	other := planArgs(map[string]string{"max_snapshots": "11", "hour": "4", "minute": "15", "day_of_week": "", "expect_plan": data["plan_fingerprint"].(string)})
	code, resp, _ = f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{Reason: "r", Args: other})
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, "plan_changed", resp["status"])
	require.Empty(t, f.fake.posts)

	withPlan := planArgs(map[string]string{"max_snapshots": "12", "hour": "4", "minute": "15", "day_of_week": "", "expect_plan": data["plan_fingerprint"].(string)})
	code, resp, _ = f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{Reason: "keep two weeks", Args: withPlan})
	require.Equal(t, http.StatusOK, code, resp)
	require.Equal(t, "succeeded", resp["status"])
	require.Equal(t, map[string]any{"max_snapshots": 12.0, "hour": 4.0, "minute": 15.0, "day_of_week": nil, "day_of_month": nil}, f.fake.postBodies[0])
}

func TestSnapshotPlanApplyRefusesAPlanThatWouldDeleteExistingSnapshots(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, hetznerFixtureWriteToken, pgbackrestR2Only)
	f.fake.autoSnaps = 5

	code, resp, _ := f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{DryRun: true, Args: planArgs(map[string]string{"max_snapshots": "3"})})
	require.Equal(t, http.StatusOK, code, "a dry run answers 200 with the refusal in its status")
	require.Equal(t, "would_delete_snapshots", resp["status"], resp)
	require.Contains(t, resp["summary"], "holds 5 automatic snapshots; a plan that keeps 3 would make Hetzner delete the oldest 2")
	next, _ := json.Marshal(resp["next"])
	require.Contains(t, string(next), "keep max_snapshots at 5 or more")

	code, resp, _ = f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{Reason: "r", Args: planArgs(map[string]string{"max_snapshots": "3", "expect_plan": "anything"})})
	require.Equal(t, http.StatusConflict, code)
	require.Equal(t, "would_delete_snapshots", resp["status"])
	require.Empty(t, f.fake.posts)

	// Keeping exactly as many as the box holds is allowed, with the rotation said out loud.
	_, resp, _ = f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{DryRun: true, Args: planArgs(map[string]string{"max_snapshots": "5"})})
	require.Equal(t, "ready_to_apply", resp["status"], resp)
	warnings, _ := json.Marshal(resp["warnings"])
	require.Contains(t, string(warnings), "already holds 5 automatic snapshots")
}

func TestSnapshotPlanApplyValidatesTheScheduleBeforeReadingTheBox(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, hetznerFixtureWriteToken, pgbackrestR2Only)

	code, resp, _ := f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{DryRun: true, Args: map[string]string{"target": "42"}})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "invalid_request", resp["status"])
	warnings, _ := json.Marshal(resp["warnings"])
	for _, want := range []string{"args.max_snapshots is required", "args.hour is required", "args.minute is required"} {
		require.Contains(t, string(warnings), want)
	}

	for name, extra := range map[string]map[string]string{
		"hour out of range":   {"hour": "24"},
		"minute out of range": {"minute": "60"},
		"zero snapshots":      {"max_snapshots": "0"},
		"bad weekday":         {"day_of_week": "funday"},
		"weekday eight":       {"day_of_week": "8"},
		"day of month 32":     {"day_of_week": "", "day_of_month": "32"},
		"both days":           {"day_of_month": "1"},
	} {
		_, resp, _ := f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{DryRun: true, Args: planArgs(extra)})
		require.Equal(t, "invalid_request", resp["status"], name)
	}
	require.Empty(t, f.fake.authSeen, "an invalid schedule never reaches Hetzner")

	// Above the box type's automatic snapshot limit (10 in the fixture).
	_, resp, _ = f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{DryRun: true, Args: planArgs(map[string]string{"max_snapshots": "11"})})
	require.Equal(t, "invalid_request", resp["status"])
	require.Contains(t, resp["summary"], "above the 10 automatic snapshots")
}

func TestSnapshotPlanApplyRefusesWithoutTheWriteToken(t *testing.T) {
	f := newHetznerFixture(t, hetznerFixtureReadToken, "", pgbackrestR2Only)
	_, plan, _ := f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{DryRun: true, Args: planArgs(nil)})
	require.Equal(t, "ready_to_apply", plan["status"])
	require.Equal(t, false, plan["data"].(map[string]any)["write_configured"])
	code, resp, _ := f.call(t, "storage-snapshot-plan-apply", operatorOperationRequest{Reason: "r", Args: planArgs(map[string]string{"expect_plan": plan["data"].(map[string]any)["plan_fingerprint"].(string)})})
	require.Equal(t, http.StatusServiceUnavailable, code)
	require.Equal(t, "adapter_unconfigured", resp["status"])
	require.Empty(t, f.fake.posts)
}

func TestDescribeSnapshotPlan(t *testing.T) {
	day := func(n int64) *int64 { return &n }
	require.Equal(t, "no plan (no automatic snapshots)", describeSnapshotPlan(nil))
	require.Equal(t, "daily at 03:05 UTC, keeping 7", describeSnapshotPlan(&hetzner.SnapshotPlan{MaxSnapshots: 7, Hour: 3, Minute: 5}))
	require.Equal(t, "weekly on Monday at 00:00 UTC, keeping 4", describeSnapshotPlan(&hetzner.SnapshotPlan{MaxSnapshots: 4, DayOfWeek: day(1)}))
	require.Equal(t, "monthly on day 15 at 23:59 UTC, keeping 12", describeSnapshotPlan(&hetzner.SnapshotPlan{MaxSnapshots: 12, Hour: 23, Minute: 59, DayOfMonth: day(15)}))
}

func TestParseSnapshotPlanArgsAcceptsWeekdayNamesAndEveryDay(t *testing.T) {
	for raw, want := range map[string]int64{"1": 1, "7": 7, "mon": 1, "Sunday": 7, "THU": 4} {
		plan, problems := parseSnapshotPlanArgs(operatorOperationRequest{Args: map[string]string{"max_snapshots": "1", "hour": "0", "minute": "0", "day_of_week": raw}})
		require.Empty(t, problems, raw)
		require.Equal(t, want, *plan.DayOfWeek, raw)
	}
	for _, raw := range []string{"", "every", "daily", "*"} {
		plan, problems := parseSnapshotPlanArgs(operatorOperationRequest{Args: map[string]string{"max_snapshots": "1", "hour": "0", "minute": "0", "day_of_week": raw, "day_of_month": raw}})
		require.Empty(t, problems, raw)
		require.Nil(t, plan.DayOfWeek)
		require.Nil(t, plan.DayOfMonth)
	}
	_, problems := parseSnapshotPlanArgs(operatorOperationRequest{Args: map[string]string{"max_snapshots": "1", "hour": "0", "minute": "0", "day_of_week": "mo"}})
	require.NotEmpty(t, problems, "two letters are ambiguous enough to refuse")
}
