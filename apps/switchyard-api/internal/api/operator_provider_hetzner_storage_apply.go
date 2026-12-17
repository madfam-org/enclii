package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/hetzner"
)

// The Storage Box applies: providers.hetzner.storage-snapshot-apply,
// providers.hetzner.storage-protection-apply and
// providers.hetzner.storage-snapshot-plan-apply. See
// operator_provider_hetzner_storage.go for the read, the credentials and the
// tenant-zero rule that covers them all.
//
// What Enclii may change on a box is the owner's ruling IR-5 of internal-devops
// RFC 0102 (2026-12-16): a manual snapshot, delete protection, and enabling or
// changing the automatic snapshot plan. Never a rollback, a snapshot delete, a
// type change, access settings or a box delete; those stay in the Hetzner
// Console as break-glass.

// hetznerStorageApplies are the apply actions the hetzner provider serves.
var hetznerStorageApplies = map[string]bool{
	"storage-snapshot-apply":      true,
	"storage-protection-apply":    true,
	"storage-snapshot-plan-apply": true,
	storageWriterAction:           true,
}

func isHetznerStorageApply(action string) bool { return hetznerStorageApplies[action] }

// hetznerStoragePlan is one reading of a box and the change planned from it.
// The dry run and the apply both build it, so the apply executes exactly the
// plan whose fingerprint it was given.
type hetznerStoragePlan struct {
	id          int64
	box         *hetzner.StorageBox
	data        gin.H
	fingerprint string
	mutation    string // "create", "enable", "disable", "change" or "noop"
	description string
	protect     bool
	// schedule is the snapshot plan storage-snapshot-plan-apply sets.
	schedule *hetzner.SnapshotPlan
}

func hetznerFingerprint(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])[:12]
}

func hetznerStorageSteps(dryRun bool) []operatorOperationStep {
	authorize := operatorOperationStep{Name: "authorize", Status: "planned", Detail: "tenant zero (platform rank and operating-team membership) and an audit reason are required on apply"}
	if !dryRun {
		authorize = operatorOperationStep{Name: "authorize", Status: "completed", Detail: "reason supplied and caller passed the tenant-zero guard"}
	}
	return []operatorOperationStep{
		authorize,
		{Name: "load-state", Status: "planned", Detail: "read the box (and its snapshots) with the read-only token"},
		{Name: "diff", Status: "planned", Detail: "decide the change from that one read and fingerprint it"},
		{Name: "apply", Status: "planned", Detail: "call Hetzner with the read-and-write token only if the fingerprint still matches"},
	}
}

// hetznerStorageLoad parses the request, reads the box and plans. When it
// cannot produce a plan it returns the response to send instead.
func (h *Handler) hetznerStorageLoad(ctx context.Context, action, operation string, req operatorOperationRequest, dryRun bool) (*hetznerStoragePlan, *operatorOperationResponse, int) {
	steps := hetznerStorageSteps(dryRun)
	data := gin.H{"can_apply": false}
	fail := func(status, summary string, code int, warnings, next []string) (*hetznerStoragePlan, *operatorOperationResponse, int) {
		return nil, &operatorOperationResponse{
			OperationID: newOperationID(), Operation: operation, Status: status, DryRun: dryRun,
			Summary: summary, Data: data, Steps: steps, Warnings: warnings, Next: next,
		}, code
	}

	id, err := parseStorageBoxID(operationTarget(req))
	if err != nil {
		return fail("invalid_request", "hetzner."+action+" requires args.target, the Storage Box id", http.StatusBadRequest, []string{err.Error()}, nil)
	}
	data["target"] = id

	plan := &hetznerStoragePlan{id: id, data: data}
	switch action {
	case "storage-snapshot-apply":
		description := strings.TrimSpace(operationArg(req, "description"))
		if description == "" {
			description = hetznerSnapshotDefaultDescription
		}
		if problem := validateSnapshotDescription(description); problem != "" {
			return fail("invalid_request", "hetzner.storage-snapshot-apply rejected the description", http.StatusBadRequest, []string{problem}, nil)
		}
		plan.description = description
		data["description"] = description
	case "storage-protection-apply":
		switch strings.ToLower(operationArg(req, "delete_protection", "delete-protection")) {
		case "on", "true", "enable", "enabled":
			plan.protect = true
		case "off", "false", "disable", "disabled":
			plan.protect = false
		default:
			return fail("invalid_request", "hetzner.storage-protection-apply requires args.delete_protection, on or off", http.StatusBadRequest, []string{"args.delete_protection must be on or off"}, nil)
		}
		data["desired_delete_protection"] = plan.protect
	case "storage-snapshot-plan-apply":
		schedule, problems := parseSnapshotPlanArgs(req)
		if len(problems) > 0 {
			return fail("invalid_request", "hetzner.storage-snapshot-plan-apply rejected the plan", http.StatusBadRequest, problems,
				[]string{"pass max_snapshots, hour and minute (UTC), and at most one of day_of_week (1 Monday to 7 Sunday) or day_of_month (1 to 31); neither means every day"})
		}
		plan.schedule = schedule
		data["desired_snapshot_plan"] = schedule
		data["desired_snapshot_plan_text"] = describeSnapshotPlan(schedule)
	}

	token, err := h.hetznerToken(ctx, hetznerStorageReadIntakeTarget)
	if err != nil {
		return fail("adapter_unconfigured", "hetzner."+action+" cannot read the box", http.StatusServiceUnavailable, []string{err.Error()}, nil)
	}
	if token == "" {
		return fail("adapter_unconfigured", "hetzner."+action+" cannot run until the read-only Hetzner token is entered",
			http.StatusServiceUnavailable, []string{hetznerStorageReadIntakeTarget + " is empty"}, hetznerTokenMissingNext(hetznerStorageReadIntakeTarget, "Read"))
	}
	ctx, cancel := context.WithTimeout(ctx, hetznerStorageReadBudget)
	defer cancel()
	client := h.hetznerClient(token)
	box, err := client.GetStorageBox(ctx, id)
	if err != nil {
		if hetzner.IsNotFound(err) {
			return fail("target_not_found", fmt.Sprintf("no Storage Box %d in the token's project; nothing was planned", id), http.StatusNotFound, []string{err.Error()}, nil)
		}
		return fail("provider_read_failed", fmt.Sprintf("Storage Box %d could not be read, so nothing was planned", id), http.StatusBadGateway, []string{err.Error()}, nil)
	}
	plan.box = box
	data["storage_box"] = storageBoxSummary(box)
	steps[1].Status = "completed"

	if box.Status != "active" {
		data["refusal"] = "box_not_active"
		return fail("box_not_active", fmt.Sprintf("Storage Box %d is %s, not active; nothing was planned", id, box.Status), http.StatusConflict, nil, []string{"rerun once the box is active"})
	}

	switch action {
	case "storage-snapshot-apply":
		snapshots, err := client.ListSnapshots(ctx, id)
		if err != nil {
			return fail("provider_read_failed", fmt.Sprintf("the snapshots of Storage Box %d could not be read, so the snapshot limit is unknown and nothing was planned", id),
				http.StatusBadGateway, []string{err.Error()}, nil)
		}
		manualIDs := []string{}
		for _, snap := range snapshots {
			if !snap.IsAutomatic {
				manualIDs = append(manualIDs, strconv.FormatInt(snap.ID, 10))
			}
		}
		sort.Strings(manualIDs)
		data["manual_snapshots"] = len(manualIDs)
		data["manual_snapshot_limit"] = box.StorageBoxType.SnapshotLimit
		if limit := box.StorageBoxType.SnapshotLimit; limit != nil && int64(len(manualIDs)) >= *limit {
			data["refusal"] = "snapshot_limit_reached"
			return fail("snapshot_limit_reached", fmt.Sprintf("Storage Box %d already holds %d of %d manual snapshots; nothing was planned", id, len(manualIDs), *limit),
				http.StatusConflict, nil, []string{"Enclii does not delete snapshots: remove one in the Hetzner Console first, then rerun the dry run"})
		}
		plan.mutation = "create"
		plan.fingerprint = hetznerFingerprint(strconv.FormatInt(id, 10), "snapshot", plan.description, strings.Join(manualIDs, ","))
	case "storage-protection-apply":
		data["current_delete_protection"] = box.Protection.Delete
		switch {
		case box.Protection.Delete == plan.protect:
			plan.mutation = "noop"
		case plan.protect:
			plan.mutation = "enable"
		default:
			plan.mutation = "disable"
		}
		plan.fingerprint = hetznerFingerprint(strconv.FormatInt(id, 10), "protection", strconv.FormatBool(box.Protection.Delete), strconv.FormatBool(plan.protect))
	case "storage-snapshot-plan-apply":
		data["current_snapshot_plan"] = box.SnapshotPlan
		data["current_snapshot_plan_text"] = describeSnapshotPlan(box.SnapshotPlan)
		limit := box.StorageBoxType.AutomaticSnapshotLimit
		data["automatic_snapshot_limit"] = limit
		if limit != nil && plan.schedule.MaxSnapshots > *limit {
			return fail("invalid_request", fmt.Sprintf("max_snapshots %d is above the %d automatic snapshots a %s box keeps; nothing was planned", plan.schedule.MaxSnapshots, *limit, box.StorageBoxType.Name),
				http.StatusBadRequest, []string{fmt.Sprintf("args.max_snapshots must be between 1 and %d for this box", *limit)}, nil)
		}
		snapshots, err := client.ListSnapshots(ctx, id)
		if err != nil {
			return fail("provider_read_failed", fmt.Sprintf("the snapshots of Storage Box %d could not be read, so what the plan would rotate out is unknown and nothing was planned", id),
				http.StatusBadGateway, []string{err.Error()}, nil)
		}
		automatic := 0
		for _, snap := range snapshots {
			if snap.IsAutomatic {
				automatic++
			}
		}
		data["automatic_snapshots"] = automatic
		// A plan keeps the newest max_snapshots automatic snapshots and
		// Hetzner deletes the rest. One that keeps fewer than the box already
		// holds would delete snapshots that exist today because of this
		// change, and Enclii never deletes snapshots (IR-5).
		if int64(automatic) > plan.schedule.MaxSnapshots {
			data["refusal"] = "would_delete_snapshots"
			excess := int64(automatic) - plan.schedule.MaxSnapshots
			return fail("would_delete_snapshots",
				fmt.Sprintf("Storage Box %d holds %d automatic snapshots; a plan that keeps %d would make Hetzner delete the oldest %d, and Enclii never deletes snapshots. Nothing was planned",
					id, automatic, plan.schedule.MaxSnapshots, excess),
				http.StatusConflict, nil, []string{
					fmt.Sprintf("keep max_snapshots at %d or more, then rerun the dry run", automatic),
					"or lower it in the Hetzner Console, where deleting those snapshots is a person's decision",
				})
		}
		switch {
		case box.SnapshotPlan == nil:
			plan.mutation = "enable"
		case sameSnapshotPlan(*box.SnapshotPlan, *plan.schedule):
			plan.mutation = "noop"
		default:
			plan.mutation = "change"
		}
		plan.fingerprint = hetznerFingerprint(strconv.FormatInt(id, 10), "snapshot-plan",
			snapshotPlanKey(box.SnapshotPlan), snapshotPlanKey(plan.schedule), strconv.Itoa(automatic))
	}
	steps[2].Status = "completed"
	data["mutation"] = plan.mutation
	data["plan_fingerprint"] = plan.fingerprint
	data["can_apply"] = plan.mutation != "noop"
	return plan, nil, http.StatusOK
}

func validateSnapshotDescription(description string) string {
	if len(description) > hetznerSnapshotDescriptionMax {
		return fmt.Sprintf("args.description is longer than %d characters", hetznerSnapshotDescriptionMax)
	}
	for _, r := range description {
		if !unicode.IsPrint(r) {
			return "args.description must be printable text on one line"
		}
	}
	return ""
}

func (h *Handler) handleHetznerStorageApplyDryRun(ctx context.Context, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	if action == storageWriterAction {
		return h.handleStorageWriterDryRun(ctx, operation, req)
	}
	plan, failed, _ := h.hetznerStorageLoad(ctx, action, operation, req, true)
	if failed != nil {
		return *failed
	}
	steps := hetznerStorageSteps(true)
	steps[1].Status, steps[2].Status = "completed", "completed"
	resp := operatorOperationResponse{
		OperationID: newOperationID(), Operation: operation, Status: "ready_to_apply", DryRun: true,
		Data: plan.data, Steps: steps,
	}
	write, err := h.hetznerToken(ctx, hetznerStorageWriteIntakeTarget)
	writeConfigured := err == nil && write != ""
	plan.data["write_configured"] = writeConfigured
	switch {
	case plan.mutation == "noop":
		resp.Status = "noop"
		resp.Summary = hetznerNoopSummary(plan, "nothing to apply")
		return resp
	case action == "storage-snapshot-plan-apply" && plan.mutation == "enable":
		resp.Summary = fmt.Sprintf("will enable automatic snapshots on %s: %s", plan.box.Name, describeSnapshotPlan(plan.schedule))
		resp.Warnings = append(resp.Warnings, snapshotPlanWarnings(plan)...)
	case action == "storage-snapshot-plan-apply":
		resp.Summary = fmt.Sprintf("will change the snapshot plan of %s from %s to %s", plan.box.Name, describeSnapshotPlan(plan.box.SnapshotPlan), describeSnapshotPlan(plan.schedule))
		resp.Warnings = append(resp.Warnings, snapshotPlanWarnings(plan)...)
	case plan.mutation == "create":
		resp.Summary = fmt.Sprintf("will create a manual snapshot of %s (%q)", plan.box.Name, plan.description)
	case plan.mutation == "enable":
		resp.Summary = fmt.Sprintf("will turn delete protection ON for %s", plan.box.Name)
	case plan.mutation == "disable":
		resp.Summary = fmt.Sprintf("will turn delete protection OFF for %s", plan.box.Name)
		resp.Warnings = append(resp.Warnings, "with protection off, the box can be deleted from the Hetzner Console or API")
	}
	if !writeConfigured {
		resp.Warnings = append(resp.Warnings, "the read-and-write token ("+hetznerStorageWriteIntakeTarget+") has not been entered, so the apply will be refused")
		resp.Next = hetznerTokenMissingNext(hetznerStorageWriteIntakeTarget, "Read & Write")
		return resp
	}
	resp.Next = []string{fmt.Sprintf("apply with --apply --expect-plan %s --reason \"...\"", plan.fingerprint)}
	return resp
}

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func (h *Handler) handleHetznerStorageApply(ctx context.Context, action, operation string, req operatorOperationRequest) (operatorOperationResponse, int) {
	if action == storageWriterAction {
		return h.handleStorageWriterApply(ctx, operation, req)
	}
	expected := operationArg(req, "expect_plan", "expect-plan")
	plan, failed, code := h.hetznerStorageLoad(ctx, action, operation, req, false)
	if failed != nil {
		return *failed, code
	}
	steps := hetznerStorageSteps(false)
	steps[1].Status, steps[2].Status = "completed", "completed"
	resp := operatorOperationResponse{
		OperationID: newOperationID(), Operation: operation, DryRun: false, Data: plan.data, Steps: steps,
	}
	if expected == "" {
		resp.Status = "plan_required"
		resp.Summary = "REFUSED: run the dry run first and pass its plan_fingerprint as args.expect_plan. Nothing was applied."
		return resp, http.StatusBadRequest
	}
	if expected != plan.fingerprint {
		resp.Status = "plan_changed"
		resp.Summary = fmt.Sprintf("REFUSED: the plan is %q now, not the reviewed %q. Nothing was applied; re-run the dry run.", plan.fingerprint, expected)
		return resp, http.StatusConflict
	}
	if plan.mutation == "noop" {
		resp.Status = "noop"
		resp.Summary = hetznerNoopSummary(plan, "nothing was applied")
		steps[3].Status = "skipped"
		return resp, http.StatusOK
	}
	token, err := h.hetznerToken(ctx, hetznerStorageWriteIntakeTarget)
	if err != nil || token == "" {
		resp.Status = "adapter_unconfigured"
		resp.Summary = "REFUSED: the read-and-write Hetzner token has not been entered. Nothing was applied."
		if err != nil {
			resp.Warnings = []string{err.Error()}
		}
		resp.Next = hetznerTokenMissingNext(hetznerStorageWriteIntakeTarget, "Read & Write")
		return resp, http.StatusServiceUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, hetznerStorageReadBudget)
	defer cancel()
	client := h.hetznerClient(token)

	applyFailed := func(err error) (operatorOperationResponse, int) {
		steps[3].Status = "failed"
		resp.Status = "provider_apply_failed"
		resp.Summary = fmt.Sprintf("Hetzner refused the change to %s; nothing is known to have changed", plan.box.Name)
		resp.Warnings = []string{err.Error()}
		if hetzner.IsUnauthorized(err) {
			resp.Next = []string{"the stored read-and-write token was refused: create a new Read & Write token in the Hetzner Console and enter it with `enclii secrets intake " + hetznerStorageWriteIntakeTarget + "`"}
		}
		return resp, http.StatusBadGateway
	}

	switch {
	case action == "storage-snapshot-plan-apply":
		hAction, err := client.EnableSnapshotPlan(ctx, plan.id, *plan.schedule)
		if err != nil {
			return applyFailed(err)
		}
		plan.data["hetzner_action"] = hAction
		resp.Summary = fmt.Sprintf("snapshot plan of %s set through Enclii: %s", plan.box.Name, describeSnapshotPlan(plan.schedule))
	case plan.mutation == "create":
		labels := map[string]string{"managed-by": "enclii"}
		snapshot, hAction, err := client.CreateSnapshot(ctx, plan.id, plan.description, labels)
		if err != nil {
			return applyFailed(err)
		}
		plan.data["snapshot"] = snapshot
		plan.data["hetzner_action"] = hAction
		resp.Summary = fmt.Sprintf("snapshot of %s requested through Enclii", plan.box.Name)
	case plan.mutation == "enable" || plan.mutation == "disable":
		hAction, err := client.ChangeProtection(ctx, plan.id, plan.protect)
		if err != nil {
			return applyFailed(err)
		}
		plan.data["hetzner_action"] = hAction
		resp.Summary = fmt.Sprintf("delete protection of %s set %s through Enclii", plan.box.Name, onOff(plan.protect))
	}
	steps[3].Status = "completed"
	resp.Status = "succeeded"
	return resp, http.StatusOK
}
