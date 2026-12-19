package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

// providers.cloudflare.web-analytics-apply
//
// WHY THIS OPERATION EXISTS
// -------------------------
// Cloudflare enables Web Analytics on proxied zones by default and injects its
// beacon into every HTML page a browser receives. A site whose
// Content-Security-Policy allows only its own scripts blocks that beacon, so
// every page view logs a CSP error and the beacon measures nothing. For a
// managed client site (2026-12-18) the only way to switch it off was the
// dashboard, which is break-glass for a zone Enclii manages.
//
// The switch is the `auto_install` field of the account's Web Analytics site for
// the zone, not a zone setting, so it cannot ride on zone-settings-apply (which
// enclii#877 asks to widen for zone settings). The operation sends that one
// field (and the zone it belongs to) and nothing else: it does not create or
// delete sites. Cloudflare does not document whether its PUT keeps fields it
// is not sent, so the apply compares what it can read (whether the site is
// measuring) before and after and warns on a change; the EU exclusion is not
// readable at all and is named in the response for the operator to check.
//
// args.target    apex domain of the zone (a subdomain is refused: the site,
//                and so the switch, covers the whole zone)
// args.injection "off" (Cloudflare injects nothing) or "on" (automatic injection)

const cloudflareWebAnalyticsWhy = "Cloudflare injects its analytics beacon into every page while automatic setup is on; a strict Content-Security-Policy blocks it, so each page logs an error and nothing is measured"

func (h *Handler) handleProviderCloudflareWebAnalyticsApplyDryRun(ctx context.Context, operation string, req operatorOperationRequest) operatorOperationResponse {
	target := strings.TrimSpace(operationTarget(req))
	injection := strings.ToLower(strings.TrimSpace(req.Args["injection"]))
	data := gin.H{"target": target, "injection": injection}
	steps := []operatorOperationStep{
		{Name: "authorize", Status: "planned", Detail: "verify admin RBAC and audit reason on apply"},
		{Name: "load-state", Status: "planned", Detail: "resolve the zone and read its Web Analytics site"},
		{Name: "diff", Status: "planned", Detail: "compare automatic injection (auto_install) against the requested state"},
		{Name: "audit", Status: "planned", Detail: "record operation_id and reason before mutation"},
	}
	invalid := func(summary string) operatorOperationResponse {
		return operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      "invalid_request",
			DryRun:      true,
			Summary:     summary,
			Data:        data,
			Warnings:    []string{summary},
		}
	}

	if target == "" {
		return invalid("cloudflare.web-analytics-apply requires args.target (apex domain)")
	}
	if injection != "on" && injection != "off" {
		return invalid(`cloudflare.web-analytics-apply requires args.injection "on" or "off"`)
	}
	desired := injection == "on"

	client := h.cloudflareDNSApplyClient()
	if client == nil {
		return operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      "adapter_unconfigured",
			DryRun:      true,
			Summary:     "cloudflare.web-analytics-apply cannot run until Cloudflare credentials are configured",
			Data:        data,
			Steps:       steps,
			Warnings:    []string{"Cloudflare domain sync client is not configured"},
		}
	}

	zone, err := client.FindZoneForDomain(ctx, target)
	if err != nil {
		status := "provider_read_failed"
		summary := fmt.Sprintf("failed to read the Cloudflare zone for %s", target)
		if isZoneNotFound(err) {
			status = "zone_absent"
			summary = fmt.Sprintf("no Cloudflare zone exists for %s", target)
		}
		return operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      status,
			DryRun:      true,
			Summary:     summary,
			Data:        data,
			Steps:       steps,
			Warnings:    []string{err.Error()},
		}
	}
	data["zone_id"] = zone.ID
	data["zone"] = zone.Name
	if !strings.EqualFold(strings.TrimSuffix(zone.Name, "."), strings.TrimSuffix(target, ".")) {
		return invalid(fmt.Sprintf("cloudflare.web-analytics-apply acts on a whole zone: pass its apex %s, not %s", zone.Name, target))
	}

	site, err := client.FindWebAnalyticsSiteForZone(ctx, zone.ID)
	if errors.Is(err, cloudflare.ErrWebAnalyticsSiteNotFound) {
		// No site means Cloudflare has nothing to inject. That is the "off"
		// state already; "on" would need a site created, which this operation
		// does not do.
		data["changes"] = 0
		if !desired {
			return operatorOperationResponse{
				OperationID: newOperationID(),
				Operation:   operation,
				Status:      "ready_to_apply",
				DryRun:      true,
				Summary:     fmt.Sprintf("%s has no Web Analytics site, so Cloudflare injects nothing: 0 change(s)", target),
				Data:        data,
				Steps:       steps,
			}
		}
		return operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      "site_absent",
			DryRun:      true,
			Summary:     fmt.Sprintf("%s has no Web Analytics site to turn on; this operation does not create one", target),
			Data:        data,
			Steps:       steps,
		}
	}
	if err != nil {
		resp := operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      "provider_read_failed",
			DryRun:      true,
			Summary:     fmt.Sprintf("failed to read the Web Analytics site for %s", target),
			Data:        data,
			Steps:       steps,
			Warnings:    []string{err.Error()},
		}
		if cloudflareRefusedToken(err) {
			resp.Next = []string{
				`switchyard-api's Cloudflare token was refused this read: the account holder adds "Account Settings: Read" (and "Account Settings: Edit" to apply) to that token in the Cloudflare dashboard (My Profile, API Tokens)`,
				"rerun the dry run; nothing else changes",
			}
		}
		return resp
	}

	if site.AutoInstall == nil {
		// Unknown is not "off": treating an absent field as false would report
		// the injection already off for a site that may still be injecting.
		return operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      "provider_read_failed",
			DryRun:      true,
			Summary:     fmt.Sprintf("Cloudflare did not report auto_install for the Web Analytics site of %s", target),
			Data:        data,
			Steps:       steps,
			Warnings:    []string{"auto_install missing from the site listing"},
		}
	}

	entry := gin.H{
		"site_tag": site.SiteTag,
		"setting":  "auto_install",
		"current":  *site.AutoInstall,
		"desired":  desired,
		"why":      cloudflareWebAnalyticsWhy,
	}
	if site.Ruleset != nil {
		entry["measuring"] = site.Ruleset.Enabled
		data["measuring"] = site.Ruleset.Enabled
	}
	changes := 0
	if *site.AutoInstall == desired {
		entry["action"] = "noop"
	} else {
		entry["action"] = "set"
		changes = 1
	}
	data["site_tag"] = site.SiteTag
	data["plan"] = []gin.H{entry}
	data["changes"] = changes

	summary := fmt.Sprintf("cloudflare.web-analytics-apply dry-run completed for %s: %d change(s)", target, changes)
	if changes == 0 {
		summary = fmt.Sprintf("automatic Web Analytics injection is already %s for %s", injection, target)
	}

	return operatorOperationResponse{
		OperationID: newOperationID(),
		Operation:   operation,
		Status:      "ready_to_apply",
		DryRun:      true,
		Summary:     summary,
		Data:        data,
		Steps:       steps,
		Next: []string{
			"rerun with --apply and a reason to execute this Enclii operation",
			"verify from outside with a browser user agent: the page HTML should " + cloudflareWebAnalyticsVerifyPhrase(desired),
		},
	}
}

func (h *Handler) handleProviderCloudflareWebAnalyticsApply(ctx context.Context, operation string, req operatorOperationRequest) (operatorOperationResponse, int) {
	dry := h.handleProviderCloudflareWebAnalyticsApplyDryRun(ctx, operation, req)
	switch dry.Status {
	case "invalid_request":
		return dry, http.StatusBadRequest
	case "adapter_unconfigured":
		return dry, http.StatusServiceUnavailable
	case "site_absent":
		return dry, http.StatusConflict
	case "zone_absent", "provider_read_failed":
		return dry, http.StatusBadGateway
	}

	target := operationTarget(req)
	data, _ := dry.Data.(gin.H)
	if changes, _ := data["changes"].(int); changes == 0 {
		return operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      "noop",
			DryRun:      false,
			Summary:     dry.Summary,
			Data:        data,
		}, http.StatusOK
	}

	zoneID, _ := data["zone_id"].(string)
	siteTag, _ := data["site_tag"].(string)
	desired := strings.ToLower(strings.TrimSpace(req.Args["injection"])) == "on"

	result, err := h.cloudflareDNSApplyClient().SetWebAnalyticsAutoInstall(ctx, siteTag, zoneID, desired)
	if err != nil {
		resp := operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      "provider_apply_failed",
			DryRun:      false,
			Summary:     fmt.Sprintf("failed to set automatic Web Analytics injection for %s", target),
			Data:        gin.H{"target": target, "zone_id": zoneID, "site_tag": siteTag},
			Warnings:    []string{err.Error()},
		}
		if cloudflareRefusedToken(err) {
			resp.Next = []string{
				`switchyard-api's Cloudflare token was refused this write: the account holder adds "Account Settings: Edit" to that token in the Cloudflare dashboard (My Profile, API Tokens)`,
			}
		}
		return resp, http.StatusBadGateway
	}

	// Report what Cloudflare says the value IS, never what was asked for: a
	// handler that echoes its own input reports success for a change that did
	// not happen. The reply must name the same site and carry the field; a
	// reply without it confirms nothing.
	status := "succeeded"
	code := http.StatusOK
	var warnings []string
	outData := gin.H{"target": target, "zone_id": zoneID, "site_tag": siteTag}
	switch {
	case result.SiteTag != siteTag || result.AutoInstall == nil:
		status = "provider_apply_unverified"
		code = http.StatusBadGateway
		warnings = append(warnings, "Cloudflare accepted the write but its reply did not report auto_install for this site; rerun the dry run to read the live value")
	case *result.AutoInstall != desired:
		status = "provider_apply_failed"
		code = http.StatusBadGateway
		outData["auto_install"] = *result.AutoInstall
		warnings = append(warnings, fmt.Sprintf(
			"auto_install reads %t after writing %t: Cloudflare did not accept the requested value", *result.AutoInstall, desired))
	default:
		outData["auto_install"] = *result.AutoInstall
	}
	if before, ok := data["measuring"].(bool); ok && result.Ruleset != nil && result.Ruleset.Enabled != before {
		warnings = append(warnings, fmt.Sprintf(
			"the site's measuring flag changed from %t to %t with this write; Cloudflare's PUT did not keep it", before, result.Ruleset.Enabled))
	}

	summary := fmt.Sprintf("automatic Web Analytics injection for %s now reads %s", target, injectionState(result.AutoInstall))
	next := []string{
		"verify from outside with a browser user agent: the page HTML should " + cloudflareWebAnalyticsVerifyPhrase(desired) + " (allow a minute for the edge)",
	}
	if desired {
		next = append(next, "check the site's EU setting in the Cloudflare dashboard (Web Analytics, Manage site): the API cannot read it, and its docs do not say whether this write kept it")
	}
	return operatorOperationResponse{
		OperationID: newOperationID(),
		Operation:   operation,
		Status:      status,
		DryRun:      false,
		Summary:     summary,
		Data:        outData,
		Warnings:    warnings,
		Next:        next,
	}, code
}

func injectionState(v *bool) string {
	if v == nil {
		return "unknown"
	}
	return onOff(*v)
}

func cloudflareWebAnalyticsVerifyPhrase(on bool) string {
	if on {
		return "carry static.cloudflareinsights.com/beacon.min.js"
	}
	return "no longer carry static.cloudflareinsights.com/beacon.min.js"
}
