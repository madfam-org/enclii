package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

// providers.cloudflare.redirect-apply and providers.cloudflare.redirects
//
// WHY THESE OPERATIONS EXIST
// --------------------------
// When a host moves, the old name has to keep answering with a redirect to the
// new one. Enclii could write the DNS record that brings such a request to the
// edge and had no way to tell the edge what to answer, so every redirect was a
// dashboard edit: no plan to read first, no reason in the audit trail, nothing
// that notices when the rule is deleted, and nothing in any repository that
// says the redirect exists (enclii#538).
//
// redirect-apply creates or overwrites one Redirect Rule for one host, with
// the same contract as every other *-apply: a dry-run plan by default, and an
// apply that executes exactly that plan. redirects is the read: it lists what
// a zone already redirects, by either mechanism, so rules made by hand can be
// inventoried before anything is changed.

// cloudflareRedirectState is one read of a zone, and the plan made from it.
type cloudflareRedirectState struct {
	intent  cloudflareRedirectIntent
	zone    *cloudflare.Zone
	ruleset *cloudflare.RedirectRuleset
	plan    cloudflareRedirectPlan
	data    gin.H
	steps   []operatorOperationStep
	// pendingWarnings are set when the zone is not active yet.
	pendingWarnings []string
}

// cloudflareRedirectLoad parses the request, reads the zone once and plans.
//
// The dry-run and the apply both call it, so the apply cannot act on a
// different reading of the zone than the plan it is executing. When it cannot
// produce a plan it returns the response to send instead, with its HTTP
// status for the apply path.
func (h *Handler) cloudflareRedirectLoad(ctx context.Context, operation string, req operatorOperationRequest, dryRun bool) (*cloudflareRedirectState, *operatorOperationResponse, int) {
	intent := cloudflareRedirectIntentFromRequest(req)
	allowPending := cloudflareDNSApplyAllowPending(req)
	data := gin.H{
		"target":             intent.Host,
		"to":                 intent.To,
		"status_code":        intent.StatusCode,
		"include_subdomains": intent.IncludeSubdomains,
		"preserve_path":      intent.PreservePath,
		"preserve_query":     intent.PreserveQuery,
		"replace":            intent.Replace,
		"allow_pending_zone": allowPending,
		"can_apply":          false,
	}
	authorize := operatorOperationStep{Name: "authorize", Status: "planned", Detail: "verify admin RBAC and audit reason on apply"}
	if !dryRun {
		authorize = operatorOperationStep{Name: "authorize", Status: "completed", Detail: "reason supplied and caller passed endpoint authorization"}
	}
	steps := []operatorOperationStep{
		authorize,
		{Name: "load-state", Status: "planned", Detail: "resolve the zone and read its Redirect Rules and forwarding Page Rules"},
		{Name: "diff", Status: "planned", Detail: "decide noop, create, update or refuse from that one read"},
		{Name: "audit", Status: "planned", Detail: "record operation_id and reason before mutation"},
	}
	fail := func(status, summary string, code int, warnings, next []string) (*cloudflareRedirectState, *operatorOperationResponse, int) {
		return nil, &operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      status,
			DryRun:      dryRun,
			Summary:     summary,
			Data:        data,
			Steps:       steps,
			Warnings:    warnings,
			Next:        next,
		}, code
	}

	if intent.Host == "" {
		return fail("invalid_request", "cloudflare.redirect-apply requires args.target (the host to redirect)",
			http.StatusBadRequest, []string{"missing args.target"}, nil)
	}
	if intent.ParseError != "" {
		return fail("invalid_request", fmt.Sprintf("cloudflare.redirect-apply rejected the request: %s", intent.ParseError),
			http.StatusBadRequest, []string{intent.ParseError}, []string{"correct the argument and re-run the dry-run"})
	}

	client := h.cloudflareDNSApplyClient()
	if client == nil {
		return fail("adapter_unconfigured", "cloudflare.redirect-apply cannot run until Cloudflare credentials are configured",
			http.StatusServiceUnavailable, []string{"Cloudflare domain sync client is not configured"}, nil)
	}

	zone, err := cloudflareDNSApplyFindZone(ctx, client, intent.Host, allowPending)
	if err != nil {
		return fail("blocked_by_dns_authority", fmt.Sprintf("Cloudflare zone authority is not available for %s", intent.Host),
			http.StatusFailedDependency, []string{err.Error()}, []string{
				"create the zone with providers.cloudflare.zone-add-apply, or delegate it to the Enclii-managed account",
				"pass args.allow_pending_zone=\"true\" to stage the rule in a created-but-not-yet-delegated zone",
			})
	}
	data["zone_id"] = zone.ID
	data["zone"] = zone.Name
	data["zone_status"] = zone.Status

	ruleset, err := client.GetRedirectRuleset(ctx, zone.ID)
	if err != nil {
		return fail("provider_read_failed", fmt.Sprintf("failed to read the Redirect Rules of %s", zone.Name),
			cloudflareDNSApplyStatusForError(err), []string{err.Error()}, []string{
				"check that the Cloudflare API token can read and edit the zone's Redirect Rules",
			})
	}
	// Unreadable Page Rules are not "no Page Rules". Planning without them
	// could add a rule on top of a redirect that already exists, so the plan
	// stops here instead.
	pageRules, err := client.ListForwardingPageRules(ctx, zone.ID)
	if err != nil {
		return fail("provider_read_failed", fmt.Sprintf("failed to read the Page Rules of %s", zone.Name),
			cloudflareDNSApplyStatusForError(err), []string{err.Error()}, []string{
				"check that the Cloudflare API token can read the zone's Page Rules",
			})
	}
	steps[1].Status = "completed"

	var rules []cloudflare.RedirectRule
	if ruleset != nil {
		rules = ruleset.Rules
	}
	plan := planCloudflareRedirect(intent, rules, pageRules)

	data["mutation"] = plan.Mutation
	data["rule"] = plan.Desired
	data["existingRedirectRules"] = rules
	data["existingRedirectRuleCount"] = len(rules)
	data["forwardingPageRules"] = pageRules
	if plan.Position > 0 {
		data["position"] = plan.Position
	}
	if plan.Match != nil {
		data["existingRule"] = plan.Match
	}
	if len(plan.Claimants) > 0 {
		data["rulesNamingThisHost"] = plan.Claimants
	}
	if plan.PageRule != nil {
		data["pageRule"] = plan.PageRule
	}
	if plan.ServedBy != "" {
		data["served_by"] = plan.ServedBy
	}
	if plan.Refusal != "" {
		data["refusal"] = plan.Refusal
	}
	data["can_apply"] = plan.Mutation == "create" || plan.Mutation == "update"

	return &cloudflareRedirectState{
		intent:          intent,
		zone:            zone,
		ruleset:         ruleset,
		plan:            plan,
		data:            data,
		steps:           steps,
		pendingWarnings: cloudflareRedirectPendingWarnings(zone),
	}, nil, http.StatusOK
}

// cloudflareRedirectPendingWarnings makes a staged rule impossible to mistake
// for a live one: in a zone the registrar has not delegated yet, the rule is
// stored and answers nothing.
func cloudflareRedirectPendingWarnings(zone *cloudflare.Zone) []string {
	if zone == nil || strings.EqualFold(zone.Status, "active") {
		return nil
	}
	return []string{fmt.Sprintf(
		"zone %s is %q, not active: this rule is INERT until the registrar delegates to the zone's nameservers",
		zone.Name, zone.Status,
	)}
}

func cloudflareRedirectVerifyNext(intent cloudflareRedirectIntent) []string {
	return []string{
		fmt.Sprintf("the host must keep a proxied DNS record: a rule only answers a request that reaches the edge (check providers.cloudflare.dns %s)", intent.Host),
		fmt.Sprintf("verify from outside and read the Location header: curl -sSI \"https://%s/some/path?x=1\"", intent.Host),
	}
}

func cloudflareRedirectNoopSummary(state *cloudflareRedirectState) string {
	if state.plan.ServedBy == "page_rule" {
		return fmt.Sprintf("%s is already redirected to %s by Page Rule %q; no Redirect Rule was added",
			state.intent.Host, state.intent.To, state.plan.PageRule.Pattern)
	}
	return fmt.Sprintf("%s is already redirected to %s by the Redirect Rule at position %d",
		state.intent.Host, state.intent.To, state.plan.Position)
}

func cloudflareRedirectRefusalSummary(state *cloudflareRedirectState) string {
	switch state.plan.Refusal {
	case "replace_required":
		return fmt.Sprintf("a different Redirect Rule already answers for %s; nothing was changed", state.intent.Host)
	case "ambiguous_existing_rules":
		return fmt.Sprintf("several Redirect Rules already name %s; nothing was changed", state.intent.Host)
	case "shadowed_by_existing_rule":
		return fmt.Sprintf("an earlier Redirect Rule already answers for %s; nothing was changed", state.intent.Host)
	default:
		return fmt.Sprintf("a Page Rule already forwards %s somewhere else; nothing was changed", state.intent.Host)
	}
}

func (h *Handler) handleProviderCloudflareRedirectApplyDryRun(ctx context.Context, operation string, req operatorOperationRequest) operatorOperationResponse {
	state, failure, _ := h.cloudflareRedirectLoad(ctx, operation, req, true)
	if failure != nil {
		return *failure
	}

	warnings := append(append([]string{}, state.pendingWarnings...), state.plan.Warnings...)
	resp := operatorOperationResponse{
		OperationID: newOperationID(),
		Operation:   operation,
		DryRun:      true,
		Data:        state.data,
		Steps:       state.steps,
		Warnings:    warnings,
	}
	switch state.plan.Mutation {
	case "noop":
		resp.Status = "noop"
		resp.Summary = cloudflareRedirectNoopSummary(state)
		resp.Next = cloudflareRedirectVerifyNext(state.intent)
	case "refuse":
		resp.Status = state.plan.Refusal
		resp.Summary = cloudflareRedirectRefusalSummary(state)
		resp.Next = []string{"read the existing rules in this response, then re-run the dry-run"}
	default:
		resp.Status = "ready_to_apply"
		resp.Summary = fmt.Sprintf("cloudflare.redirect-apply dry-run completed for %s: %s", state.intent.Host, state.plan.Mutation)
		resp.Next = append([]string{"rerun with --apply and a reason to execute this Enclii operation"},
			cloudflareRedirectVerifyNext(state.intent)...)
	}
	return resp
}

func (h *Handler) handleProviderCloudflareRedirectApply(ctx context.Context, operation string, req operatorOperationRequest) (operatorOperationResponse, int) {
	state, failure, code := h.cloudflareRedirectLoad(ctx, operation, req, false)
	if failure != nil {
		return *failure, code
	}

	warnings := append(append([]string{}, state.pendingWarnings...), state.plan.Warnings...)
	resp := operatorOperationResponse{
		OperationID: newOperationID(),
		Operation:   operation,
		DryRun:      false,
		Data:        state.data,
		Steps:       state.steps,
		Warnings:    warnings,
	}

	switch state.plan.Mutation {
	case "noop":
		state.steps[2].Status = "completed"
		state.steps[2].Detail = "the redirect already exists"
		state.steps[3].Status = "completed"
		resp.Status = "noop"
		resp.Summary = cloudflareRedirectNoopSummary(state)
		resp.Next = cloudflareRedirectVerifyNext(state.intent)
		return resp, http.StatusOK
	case "refuse":
		resp.Status = state.plan.Refusal
		resp.Summary = cloudflareRedirectRefusalSummary(state)
		resp.Next = []string{"read the existing rules in this response, then re-run the dry-run"}
		return resp, http.StatusConflict
	}

	client := h.cloudflareDNSApplyClient()
	var (
		stored *cloudflare.RedirectRule
		err    error
	)
	if state.plan.Mutation == "update" {
		stored, err = client.UpdateRedirectRule(ctx, state.zone.ID, state.ruleset.ID, state.plan.Desired)
	} else {
		stored, err = client.CreateRedirectRule(ctx, state.zone.ID, state.ruleset, state.plan.Desired)
	}
	if err != nil {
		resp.Status = "provider_apply_failed"
		resp.Summary = fmt.Sprintf("failed to %s the Redirect Rule for %s: %s", state.plan.Mutation, state.intent.Host, err.Error())
		resp.Warnings = append(resp.Warnings, err.Error())
		resp.Next = []string{
			"the message above is Cloudflare's own; re-run the dry-run to read the zone's current rules before retrying",
			"a timeout does not say whether the write landed: read providers.cloudflare.redirects first",
		}
		return resp, cloudflareDNSApplyStatusForError(err)
	}

	// Report what Cloudflare stored, never what was sent. A handler that
	// echoes its own input reports success for a change that did not happen.
	state.data["rule"] = stored
	state.data["position"] = stored.Position
	if !cloudflareRedirectSameBehaviour(*stored, state.plan.Desired) ||
		!cloudflareRedirectSameExpression(stored.Expression, state.plan.Desired.Expression) {
		resp.Warnings = append(resp.Warnings,
			"the rule Cloudflare stored differs from the rule that was sent; read it in this response before relying on it")
	}
	state.steps[2].Status = "completed"
	state.steps[2].Detail = fmt.Sprintf("%s Redirect Rule at position %d", state.plan.Mutation, stored.Position)
	state.steps[3].Status = "completed"

	resp.Status = "succeeded"
	resp.Summary = fmt.Sprintf("%sd the Redirect Rule for %s through Enclii: %d to %s",
		state.plan.Mutation, state.intent.Host, state.intent.StatusCode, state.intent.To)
	resp.Next = cloudflareRedirectVerifyNext(state.intent)
	if len(state.pendingWarnings) > 0 {
		resp.Next = append([]string{
			"the rule is staged only: it answers nothing until the registrar delegates to this zone's nameservers",
		}, resp.Next...)
	}
	return resp, http.StatusAccepted
}

// handleCloudflareRedirectsRead lists what a zone already redirects, by either
// mechanism. target is any name in the zone.
func (h *Handler) handleCloudflareRedirectsRead(ctx context.Context, provider, action, operation string, req operatorOperationRequest) operatorOperationResponse {
	client := h.cloudflareDNSApplyClient()
	if client == nil {
		return operatorReadUnavailable(operation, provider, action, "cloudflare API client is not configured")
	}
	target := operationTarget(req)
	if target == "" {
		return operatorReadFailed(operation, provider, action,
			fmt.Errorf("a target is required: any hostname in the zone whose redirects should be listed"))
	}

	// Pending zones are read too: a rule can be staged before delegation, and
	// an inventory that hid it would be wrong.
	zone, err := client.FindZoneForDomainIncludingPending(ctx, target)
	if err != nil {
		return operatorReadFailed(operation, provider, action, err)
	}
	ruleset, err := client.GetRedirectRuleset(ctx, zone.ID)
	if err != nil {
		return operatorReadFailed(operation, provider, action, err)
	}
	rules := []cloudflare.RedirectRule{}
	if ruleset != nil {
		rules = ruleset.Rules
	}

	data := gin.H{
		"target":            target,
		"zone":              zone.Name,
		"zone_id":           zone.ID,
		"zone_status":       zone.Status,
		"redirectRules":     rules,
		"redirectRuleCount": len(rules),
	}
	// The two lists are read separately, and one being unreadable does not
	// make the other untrue. It is reported as unreadable, never as empty.
	pageRules, err := client.ListForwardingPageRules(ctx, zone.ID)
	if err != nil {
		data["forwardingPageRulesUnreadable"] = err.Error()
	} else {
		data["forwardingPageRules"] = pageRules
		data["forwardingPageRuleCount"] = len(pageRules)
	}
	return operatorReadSuccess(operation, provider, action, data)
}
