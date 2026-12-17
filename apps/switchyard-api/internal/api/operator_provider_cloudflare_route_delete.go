package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

// providers.cloudflare.route-delete retires ONE public hostname from the
// platform tunnel: it removes every ingress rule for that hostname from the
// tunnel switchyard-api routes through (ENCLII_CLOUDFLARE_TUNNEL_ID) and deletes
// the hostname's DNS records that point at that tunnel. It closes the adapter
// gap "Cloudflare tunnel route and DNS deletion" (docs/ADAPTER_GAPS.md): until
// now a retired hostname's route and record were left to the dashboard.
//
// The dry run reads the tunnel configuration, the zone's records for the name
// and the hostnames Enclii services declare, and prints a plan with a
// plan_fingerprint. The apply re-reads the same state, refuses unless the
// fingerprint is still the reviewed one, then writes the tunnel configuration
// without the hostname's rules and deletes the planned records.
//
// It refuses, and changes nothing, when:
//   - an Enclii service or junction declares the hostname (retire it there);
//   - the name has an A, AAAA or CNAME record that does not point at the
//     platform tunnel (it serves something this operation does not own);
//   - the tunnel configuration has no catch-all rule last (writing it back
//     would not be a configuration Cloudflare accepts).
//
// The catch-all rule is never touched. TXT, MX and other record types at the
// name are not read or changed.
//
// There is no audit step of its own: like redirect-apply and the Hetzner
// storage applies, the API's audit middleware records the request, its reason
// and its outcome.

const cloudflareRouteDeleteAction = "route-delete"

const (
	cloudflareRouteDeleteRefusalDeclared      = "refused_declared_hostname"
	cloudflareRouteDeleteRefusalForeignRecord = "refused_foreign_record"
	cloudflareRouteDeleteRefusalNoCatchAll    = "refused_no_catch_all"
)

type cloudflareRouteDeletePlan struct {
	host        string
	tunnelID    string
	zoneID      string
	version     int
	warp        *cloudflare.WarpRoutingConfig
	remaining   []cloudflare.TunnelIngressRule
	removed     []cloudflare.TunnelIngressRule
	records     []cloudflare.DNSRecord
	mutation    string // noop | delete | refuse
	refusal     string
	fingerprint string
	data        gin.H
	steps       []operatorOperationStep
}

func cloudflareRouteDeleteSteps(dryRun bool) []operatorOperationStep {
	authorize := operatorOperationStep{Name: "authorize", Status: "planned", Detail: "platform operator rank, an audit reason and the reviewed plan_fingerprint are required on apply"}
	if !dryRun {
		authorize = operatorOperationStep{Name: "authorize", Status: "completed", Detail: "reason supplied and caller passed the platform operator guard"}
	}
	return []operatorOperationStep{
		authorize,
		{Name: "load-state", Status: "planned", Detail: "read the platform tunnel's configuration, the zone's A/AAAA/CNAME records for the hostname, and the hostnames Enclii services declare"},
		{Name: "diff", Status: "planned", Detail: "decide noop, delete or refuse from that one read"},
		{Name: "apply", Status: "planned", Detail: "write the tunnel configuration without the hostname's rules, then delete the planned DNS records"},
	}
}

// cloudflareTunnelCNAMETarget is the content of a DNS record that routes a
// name to a tunnel.
func cloudflareTunnelCNAMETarget(tunnelID string) string {
	return strings.ToLower(tunnelID) + ".cfargotunnel.com"
}

func cloudflareRouteHostMatches(ruleHost, host string) bool {
	return strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(ruleHost), "."), host)
}

func cloudflareRouteDeleteRules(rules []cloudflare.TunnelIngressRule) []gin.H {
	out := make([]gin.H, 0, len(rules))
	for _, rule := range rules {
		entry := gin.H{"hostname": rule.Hostname, "service": rule.Service}
		if rule.Path != "" {
			entry["path"] = rule.Path
		}
		out = append(out, entry)
	}
	return out
}

func cloudflareRouteDeleteRecords(records []cloudflare.DNSRecord) []gin.H {
	out := make([]gin.H, 0, len(records))
	for _, record := range records {
		out = append(out, gin.H{"id": record.ID, "type": record.Type, "name": record.Name, "content": record.Content})
	}
	return out
}

func cloudflareRouteDeleteFingerprint(p *cloudflareRouteDeletePlan) string {
	rules := make([]string, 0, len(p.removed))
	for _, rule := range p.removed {
		rules = append(rules, strings.ToLower(rule.Hostname)+"|"+rule.Path+"|"+rule.Service)
	}
	sort.Strings(rules)
	records := make([]string, 0, len(p.records))
	for _, record := range p.records {
		records = append(records, record.ID+"|"+record.Type+"|"+strings.ToLower(record.Content))
	}
	sort.Strings(records)
	return hetznerFingerprint(p.host, p.tunnelID, p.zoneID, strconv.Itoa(p.version),
		strings.Join(rules, ","), strings.Join(records, ","), p.mutation, p.refusal)
}

// cloudflareRouteDeleteLoad reads everything the plan depends on. The dry run
// and the apply both call it, so the apply decides from a fresh read.
func (h *Handler) cloudflareRouteDeleteLoad(ctx context.Context, operation string, req operatorOperationRequest, dryRun bool) (*cloudflareRouteDeletePlan, *operatorOperationResponse, int) {
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(operationTarget(req)), "."))
	data := gin.H{"target": host, "can_apply": false}
	steps := cloudflareRouteDeleteSteps(dryRun)
	fail := func(status, summary string, code int, warnings, next []string) (*cloudflareRouteDeletePlan, *operatorOperationResponse, int) {
		return nil, &operatorOperationResponse{
			OperationID: newOperationID(), Operation: operation, Status: status, DryRun: dryRun,
			Summary: summary, Data: data, Steps: steps, Warnings: warnings, Next: next,
		}, code
	}

	if host == "" {
		return fail("invalid_request", "cloudflare.route-delete requires args.target (the hostname to retire)",
			http.StatusBadRequest, []string{"missing args.target"}, nil)
	}
	if !cloudflareRedirectHostPattern.MatchString(host) {
		return fail("invalid_request", fmt.Sprintf("cloudflare.route-delete rejected target %q: give one hostname, without scheme, path or wildcard", host),
			http.StatusBadRequest, []string{"target is not a hostname"}, []string{"correct the target and re-run the dry run"})
	}

	client := h.cloudflareDNSApplyClient()
	tunnelID := h.platformTunnelID()
	if client == nil || tunnelID == "" {
		return fail("adapter_unconfigured", "cloudflare.route-delete cannot run until Cloudflare credentials and ENCLII_CLOUDFLARE_TUNNEL_ID are configured",
			http.StatusServiceUnavailable, []string{"Cloudflare client or platform tunnel id is not configured"}, nil)
	}
	data["tunnel_id"] = tunnelID

	declared, err := h.cloudflareRedirectDeclaredHostnames(ctx, host, false)
	if err != nil {
		return fail("declared_hostnames_unreadable", fmt.Sprintf("could not establish whether an Enclii service declares %s, so nothing was planned", host),
			http.StatusServiceUnavailable, []string{err.Error()}, []string{"retry when the API's database is reachable"})
	}

	zone, err := cloudflareDNSApplyFindZone(ctx, client, host, false)
	if err != nil {
		return fail("blocked_by_dns_authority", fmt.Sprintf("Cloudflare zone authority is not available for %s", host),
			http.StatusFailedDependency, []string{err.Error()}, nil)
	}
	data["zone"] = zone.Name
	data["zone_id"] = zone.ID

	version, err := client.GetTunnelConfigurationVersion(ctx, tunnelID)
	if err != nil {
		return fail("provider_read_failed", fmt.Sprintf("failed to read the configuration of tunnel %s", tunnelID),
			cloudflareDNSApplyStatusForError(err), []string{err.Error()}, nil)
	}

	plan := &cloudflareRouteDeletePlan{
		host: host, tunnelID: tunnelID, zoneID: zone.ID, version: version.Version,
		warp: version.Config.WarpRouting, data: data, steps: steps,
	}
	for _, rule := range version.Config.Ingress {
		if rule.Hostname != "" && cloudflareRouteHostMatches(rule.Hostname, host) {
			plan.removed = append(plan.removed, rule)
			continue
		}
		plan.remaining = append(plan.remaining, rule)
	}

	var foreign []cloudflare.DNSRecord
	tunnelTarget := cloudflareTunnelCNAMETarget(tunnelID)
	for _, recordType := range []string{"CNAME", "A", "AAAA"} {
		records, err := client.ListDNSRecordsByTypeInZone(ctx, zone.ID, host, recordType)
		if err != nil {
			return fail("provider_read_failed", fmt.Sprintf("failed to read the %s records for %s", recordType, host),
				cloudflareDNSApplyStatusForError(err), []string{err.Error()}, nil)
		}
		for _, record := range records {
			if !cloudflareRouteHostMatches(record.Name, host) {
				continue
			}
			if record.Type == "CNAME" && strings.EqualFold(strings.TrimSuffix(record.Content, "."), tunnelTarget) {
				plan.records = append(plan.records, record)
				continue
			}
			foreign = append(foreign, record)
		}
	}

	data["config_version"] = plan.version
	data["routes_to_remove"] = cloudflareRouteDeleteRules(plan.removed)
	data["records_to_delete"] = cloudflareRouteDeleteRecords(plan.records)
	data["ingress_rules_before"] = len(version.Config.Ingress)
	data["ingress_rules_after"] = len(plan.remaining)

	last := len(plan.remaining) - 1
	switch {
	case len(declared) > 0:
		plan.mutation, plan.refusal = "refuse", cloudflareRouteDeleteRefusalDeclared
		data["declared_by"] = declared
	case len(foreign) > 0:
		plan.mutation, plan.refusal = "refuse", cloudflareRouteDeleteRefusalForeignRecord
		data["foreign_records"] = cloudflareRouteDeleteRecords(foreign)
	case len(plan.removed) == 0 && len(plan.records) == 0:
		plan.mutation = "noop"
	case len(plan.removed) > 0 && (last < 0 || plan.remaining[last].Hostname != ""):
		plan.mutation, plan.refusal = "refuse", cloudflareRouteDeleteRefusalNoCatchAll
	default:
		plan.mutation = "delete"
	}
	plan.fingerprint = cloudflareRouteDeleteFingerprint(plan)
	data["plan_fingerprint"] = plan.fingerprint
	data["mutation"] = plan.mutation
	if plan.refusal != "" {
		data["refusal"] = plan.refusal
	}
	data["can_apply"] = plan.mutation == "delete"
	steps[1].Status, steps[2].Status = "completed", "completed"
	return plan, nil, 0
}

func cloudflareRouteDeleteRefusalSummary(p *cloudflareRouteDeletePlan) (string, []string) {
	switch p.refusal {
	case cloudflareRouteDeleteRefusalDeclared:
		return fmt.Sprintf("REFUSED: an Enclii service or junction declares %s; retire it there, not here. Nothing was changed.", p.host),
			[]string{"remove the domain from the service or junction that declares it, then re-run the dry run"}
	case cloudflareRouteDeleteRefusalForeignRecord:
		return fmt.Sprintf("REFUSED: %s has DNS records that do not point at the platform tunnel (data.foreign_records); this operation only deletes tunnel routes. Nothing was changed.", p.host),
			[]string{"decide what the other records are for before retiring the name"}
	case cloudflareRouteDeleteRefusalNoCatchAll:
		return fmt.Sprintf("REFUSED: the configuration of tunnel %s does not end with a catch-all rule, so writing it back would not be valid. Nothing was changed.", p.tunnelID),
			[]string{"repair the tunnel configuration first (its last rule must have no hostname)"}
	}
	return "REFUSED", nil
}

func (h *Handler) handleProviderCloudflareRouteDeleteDryRun(ctx context.Context, operation string, req operatorOperationRequest) operatorOperationResponse {
	plan, failed, _ := h.cloudflareRouteDeleteLoad(ctx, operation, req, true)
	if failed != nil {
		return *failed
	}
	resp := operatorOperationResponse{
		OperationID: newOperationID(), Operation: operation, DryRun: true, Data: plan.data, Steps: plan.steps,
	}
	switch plan.mutation {
	case "refuse":
		resp.Status = plan.refusal
		resp.Summary, resp.Next = cloudflareRouteDeleteRefusalSummary(plan)
	case "noop":
		resp.Status = "noop"
		resp.Summary = fmt.Sprintf("%s has no route on tunnel %s and no record pointing at it; there is nothing to delete", plan.host, plan.tunnelID)
	default:
		resp.Status = "ready_to_apply"
		resp.Summary = fmt.Sprintf("review: remove %d tunnel rule(s) and delete %d DNS record(s) for %s; then apply with args.expect_plan=%s",
			len(plan.removed), len(plan.records), plan.host, plan.fingerprint)
		resp.Next = []string{"rerun with --apply, --reason and --expect-plan " + plan.fingerprint}
	}
	return resp
}

func (h *Handler) handleProviderCloudflareRouteDeleteApply(ctx context.Context, operation string, req operatorOperationRequest) (operatorOperationResponse, int) {
	expected := operationArg(req, "expect_plan", "expect-plan")
	plan, failed, code := h.cloudflareRouteDeleteLoad(ctx, operation, req, false)
	if failed != nil {
		return *failed, code
	}
	resp := operatorOperationResponse{
		OperationID: newOperationID(), Operation: operation, DryRun: false, Data: plan.data, Steps: plan.steps,
	}
	if plan.mutation == "refuse" {
		resp.Status = plan.refusal
		resp.Summary, resp.Next = cloudflareRouteDeleteRefusalSummary(plan)
		resp.Steps[3].Status = "skipped"
		return resp, http.StatusConflict
	}
	if expected == "" {
		resp.Status = "plan_required"
		resp.Summary = "REFUSED: run the dry run first and pass its plan_fingerprint as args.expect_plan. Nothing was changed."
		resp.Steps[3].Status = "skipped"
		return resp, http.StatusBadRequest
	}
	if expected != plan.fingerprint {
		resp.Status = "plan_changed"
		resp.Summary = fmt.Sprintf("REFUSED: the plan is %q now, not the reviewed %q. Nothing was changed; re-run the dry run.", plan.fingerprint, expected)
		resp.Steps[3].Status = "skipped"
		return resp, http.StatusConflict
	}
	if plan.mutation == "noop" {
		resp.Status = "noop"
		resp.Summary = fmt.Sprintf("%s has no route or tunnel record left; nothing was changed", plan.host)
		resp.Steps[3].Status = "skipped"
		return resp, http.StatusOK
	}

	client := h.cloudflareDNSApplyClient()
	removedRoute := false
	if len(plan.removed) > 0 {
		config := &cloudflare.TunnelConfiguration{Config: cloudflare.TunnelConfigData{Ingress: plan.remaining, WarpRouting: plan.warp}}
		if err := client.UpdateTunnelConfiguration(ctx, plan.tunnelID, config); err != nil {
			resp.Steps[3].Status = "failed"
			resp.Status = "provider_apply_failed"
			resp.Summary = fmt.Sprintf("Cloudflare refused the tunnel configuration without %s; nothing is known to have changed", plan.host)
			resp.Warnings = []string{err.Error()}
			return resp, cloudflareDNSApplyStatusForError(err)
		}
		removedRoute = true
	}
	deleted := []string{}
	for _, record := range plan.records {
		if err := client.DeleteDNSRecordInZone(ctx, plan.zoneID, record.ID); err != nil {
			resp.Steps[3].Status = "failed"
			resp.Status = "partially_applied"
			resp.Summary = fmt.Sprintf("%s: tunnel rules removed=%t, DNS records deleted %d of %d; Cloudflare refused record %s. Re-run the dry run to plan what is left.",
				plan.host, removedRoute, len(deleted), len(plan.records), record.ID)
			resp.Warnings = []string{err.Error()}
			plan.data["records_deleted"] = deleted
			plan.data["route_removed"] = removedRoute
			return resp, http.StatusBadGateway
		}
		deleted = append(deleted, record.ID)
	}
	resp.Steps[3].Status = "completed"
	resp.Status = "succeeded"
	resp.Summary = fmt.Sprintf("retired %s: removed %d tunnel rule(s) from tunnel %s and deleted %d DNS record(s)",
		plan.host, len(plan.removed), plan.tunnelID, len(deleted))
	plan.data["records_deleted"] = deleted
	plan.data["route_removed"] = removedRoute
	resp.Next = []string{"re-run the dry run: it reports noop once the hostname is fully retired"}
	return resp, http.StatusAccepted
}
