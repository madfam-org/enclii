package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/addons"
)

// ops.addons.memory raises one existing managed-Postgres addon's memory
// (request == limit) on its CNPG Cluster (addons/postgres_memory.go). The
// base backup runs inside the postgres container, so an addon whose memory
// barely holds the database is OOMKilled at every scheduled backup and never
// gets one. Enclii has no plan change, so this is the adapter for that fix.
//
// A CNPG resources change restarts the instance, and a single-instance addon
// is unavailable until the new pod is Ready. So this is an operator action,
// one Cluster per apply, at a time the operator chooses, never a sweep.
//
// Closed request: scope.project (slug), args.target (addon UUID) and
// args.memory (the request and limit to set, e.g. 512Mi); apply adds
// args.expected_plan (the dry-run's plan_hash, which covers the memory), a
// reason and an idempotency key. Refused unless the addon belongs to that
// project, is a managed Postgres and is `ready` (the same refusals as
// cpu-request). Platform rank (operator_routes.go). Apply writes an audit row
// before the mutation and refuses to mutate without it; a second row records
// the result. It writes spec.resources.{requests,limits}.memory on the
// Cluster and nothing else: not CPU, not the addon row.
const opsAddonsMemoryOperation = "ops.addons.memory"

func (h *Handler) handleOpsAddonsMemory(ctx context.Context, req operatorOperationRequest, actor opsActor) (operatorOperationResponse, int) {
	resp := operatorOperationResponse{Operation: opsAddonsMemoryOperation, DryRun: req.DryRun, Status: "failed"}
	slug := strings.TrimSpace(req.Scope["project"])
	addonID, err := uuid.Parse(operationTarget(req))
	memory := strings.TrimSpace(operationArg(req, "memory"))
	if err != nil || slug == "" || memory == "" {
		resp.Summary = "scope.project (slug), args.target (addon UUID) and args.memory (e.g. 512Mi) are required"
		return resp, http.StatusBadRequest
	}
	expected := operationArg(req, "expected_plan", "expected-plan")
	if !req.DryRun && (strings.TrimSpace(req.Reason) == "" || strings.TrimSpace(req.IdempotencyKey) == "" || expected == "") {
		resp.Summary = "apply requires reason, idempotency_key and args.expected_plan from a reviewed dry-run"
		return resp, http.StatusBadRequest
	}
	if h.repos == nil || h.repos.Projects == nil || h.addonService == nil || h.k8sClient == nil || h.k8sClient.DynamicClient == nil {
		resp.Summary = "addon memory adapter is unavailable"
		return resp, http.StatusServiceUnavailable
	}
	if !req.DryRun && h.repos.AuditLogs == nil {
		resp.Summary = "the audit store is not configured; nothing was changed"
		return resp, http.StatusServiceUnavailable
	}
	project, err := h.repos.Projects.GetBySlug(slug)
	if err != nil || project == nil {
		resp.Summary = "project not found"
		return resp, http.StatusNotFound
	}
	addon, err := h.addonService.GetAddonWithBindings(ctx, addonID)
	if err != nil {
		resp.Summary = "addon not found in this project"
		return resp, http.StatusNotFound
	}
	if status, why := addonResourcesRefusal(addon, project.ID); status != 0 {
		resp.Summary = why
		return resp, status
	}
	plan, err := addons.PlanPostgresMemory(ctx, h.k8sClient.DynamicClient, &addon.DatabaseAddon, memory)
	if err != nil {
		resp.Summary = "plan not available: " + err.Error()
		return resp, http.StatusBadGateway
	}
	if req.DryRun || plan.Done() || plan.Blocked != "" {
		resp.Data = plan
		switch {
		case plan.Blocked != "":
			resp.Status, resp.Summary = "blocked", plan.Blocked
			return resp, http.StatusConflict
		case plan.Done():
			resp.Status, resp.Summary = "succeeded", "already done: the Cluster requests and is limited to "+plan.DesiredMemory+" memory"
		default:
			resp.Status, resp.Summary = "ready_to_apply", "review the memory change ("+plan.CurrentLimit+" to "+plan.DesiredMemory+") and the restart it causes ("+plan.Restart+"), then apply with the same memory and args.expected_plan=plan_hash"
		}
		return resp, http.StatusOK
	}
	details := map[string]any{
		"operation": opsAddonsMemoryOperation, "addon_id": addonID.String(), "project": slug,
		"namespace": plan.Namespace, "cluster": plan.Cluster, "plan_hash": plan.PlanHash,
		"memory_request_from": plan.CurrentRequest, "memory_limit_from": plan.CurrentLimit, "memory_to": plan.DesiredMemory,
		"declared_memory": plan.DeclaredMemory,
		"reason":          strings.TrimSpace(req.Reason), "idempotency_key": strings.TrimSpace(req.IdempotencyKey),
	}
	auditID, err := h.writeOpsAudit(ctx, actor, opsAddonsMemoryOperation, "requested", addonID.String(), addon.Name, details)
	if err != nil {
		resp.Summary = "the audit record could not be written, so nothing was changed"
		return resp, http.StatusServiceUnavailable
	}
	resp.AuditID = auditID
	result, applyErr := addons.ApplyPostgresMemory(ctx, h.k8sClient.DynamicClient, &addon.DatabaseAddon, memory, expected)
	outcome := map[string]any{"request_audit_id": auditID}
	for k, v := range details {
		outcome[k] = v
	}
	if result != nil {
		outcome["patched"] = result.Patched
	}
	if applyErr != nil {
		outcome["error"] = applyErr.Error()
		_, _ = h.writeOpsAudit(ctx, actor, opsAddonsMemoryOperation, "failure", addonID.String(), addon.Name, outcome)
		resp.Data = result
		resp.Summary = applyErr.Error()
		switch {
		case errors.Is(applyErr, addons.ErrMemoryPlanChanged):
			return resp, http.StatusConflict
		case errors.Is(applyErr, addons.ErrMemoryBlocked):
			resp.Status = "blocked"
			return resp, http.StatusConflict
		}
		return resp, http.StatusBadGateway
	}
	if _, err := h.writeOpsAudit(ctx, actor, opsAddonsMemoryOperation, "success", addonID.String(), addon.Name, outcome); err != nil {
		resp.Warnings = append(resp.Warnings, "the result audit row was not written (the request row "+auditID+" exists): "+err.Error())
	}
	resp.Status, resp.Data = "succeeded", result
	resp.Summary = "memory set to " + plan.DesiredMemory + " (request and limit); " + plan.Restart + ". Run the dry-run again to follow CNPG's phase"
	return resp, http.StatusOK
}
