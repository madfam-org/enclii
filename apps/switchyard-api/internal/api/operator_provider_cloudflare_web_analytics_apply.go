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
// managed client site (found 2026-12-18) the only way to switch it off was the
// dashboard, which is break-glass for a zone Enclii manages.
//
// TWO FIELDS DECIDE IT, and the first version of this operation wrote only one.
//   - The zone setting `rum` (/zones/{id}/settings/rum: on, off or manual) is
//     the switch the edge follows. Writing only the site's auto_install left it
//     "on", and the beacon was still injected 28 minutes later (2026-12-19 UTC).
//   - The account's Web Analytics site for the zone carries `auto_install`, the
//     mode the dashboard lists ("Automatic setup" or "JS Snippet
//     installation").
// The operation sets the zone setting first, then auto_install to match, and
// writes nothing else: it does not create or delete sites. Cloudflare does not
// document whether the site PUT keeps fields it is not sent, so the apply
// compares what it can read (whether the site is measuring) before and after
// and warns on a change; the EU exclusion is not readable at all and is named
// in the response for the operator to check.
//
// args.target    apex domain of the zone (a subdomain is refused: both fields
//                cover the whole zone)
// args.injection "off" (Cloudflare injects nothing) or "on" (automatic injection)

const cloudflareWebAnalyticsWhy = "Cloudflare injects its analytics beacon into every page while RUM is on for the zone; a strict Content-Security-Policy blocks it, so each page logs an error and nothing is measured"

// cloudflareRUMSetting is the zone setting the edge's injection follows.
const cloudflareRUMSetting = "rum"

func (h *Handler) handleProviderCloudflareWebAnalyticsApplyDryRun(ctx context.Context, operation string, req operatorOperationRequest) operatorOperationResponse {
	target := strings.TrimSpace(operationTarget(req))
	injection := strings.ToLower(strings.TrimSpace(req.Args["injection"]))
	data := gin.H{"target": target, "injection": injection}
	steps := []operatorOperationStep{
		{Name: "authorize", Status: "planned", Detail: "verify admin RBAC and audit reason on apply"},
		{Name: "load-state", Status: "planned", Detail: "resolve the zone, read its rum setting and its Web Analytics site"},
		{Name: "diff", Status: "planned", Detail: "compare rum and auto_install against the requested state"},
		{Name: "audit", Status: "planned", Detail: "record operation_id and reason before mutation"},
	}
	respond := func(status, summary string, warnings []string) operatorOperationResponse {
		return operatorOperationResponse{
			OperationID: newOperationID(),
			Operation:   operation,
			Status:      status,
			DryRun:      true,
			Summary:     summary,
			Data:        data,
			Steps:       steps,
			Warnings:    warnings,
		}
	}
	invalid := func(summary string) operatorOperationResponse {
		resp := respond("invalid_request", summary, []string{summary})
		resp.Steps = nil
		return resp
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
		return respond("adapter_unconfigured", "cloudflare.web-analytics-apply cannot run until Cloudflare credentials are configured",
			[]string{"Cloudflare domain sync client is not configured"})
	}

	zone, err := client.FindZoneForDomain(ctx, target)
	if err != nil {
		if isZoneNotFound(err) {
			return respond("zone_absent", fmt.Sprintf("no Cloudflare zone exists for %s", target), []string{err.Error()})
		}
		return respond("provider_read_failed", fmt.Sprintf("failed to read the Cloudflare zone for %s", target), []string{err.Error()})
	}
	data["zone_id"] = zone.ID
	data["zone"] = zone.Name
	if !strings.EqualFold(strings.TrimSuffix(zone.Name, "."), strings.TrimSuffix(target, ".")) {
		return invalid(fmt.Sprintf("cloudflare.web-analytics-apply acts on a whole zone: pass its apex %s, not %s", zone.Name, target))
	}

	// 1. The zone's rum setting: the switch the edge follows.
	rum, err := client.GetZoneSetting(ctx, zone.ID, cloudflareRUMSetting)
	if err != nil {
		resp := respond("provider_read_failed", fmt.Sprintf("failed to read the rum setting of %s", target), []string{err.Error()})
		if cloudflareRefusedToken(err) {
			resp.Next = []string{
				`switchyard-api's Cloudflare token was refused this read: the account holder adds "Zone Settings: Read" (and "Zone Settings: Edit" to apply) to that token in the Cloudflare dashboard (My Profile, API Tokens)`,
			}
		}
		return resp
	}
	rumCurrent := strings.ToLower(rum.StringValue())
	if rumCurrent != "on" && rumCurrent != "off" && rumCurrent != "manual" {
		// Unknown is not "off", the same as a missing auto_install.
		return respond("provider_read_failed", fmt.Sprintf("the rum setting of %s reads %q, which is not on, off or manual", target, rumCurrent),
			[]string{"unrecognised rum value"})
	}
	rumDesired := onOff(desired)
	rumEntry := gin.H{
		"setting":  "rum",
		"scope":    "zone",
		"current":  rumCurrent,
		"desired":  rumDesired,
		"editable": rum.Editable,
		"why":      cloudflareWebAnalyticsWhy,
	}
	changes := 0
	var warnings []string
	if rumCurrent == "manual" && desired {
		warnings = append(warnings, `rum reads "manual": the site is set for a hand-installed snippet, and this operation replaces that mode with automatic injection`)
	}
	switch {
	case rumSatisfies(rumCurrent, desired):
		rumEntry["action"] = "noop"
	case !rum.Editable:
		rumEntry["action"] = "not-editable"
	default:
		rumEntry["action"] = "set"
		changes++
	}
	plan := []gin.H{rumEntry}
	if rumEntry["action"] == "not-editable" {
		data["plan"] = plan
		data["changes"] = 0
		return respond("not_editable", fmt.Sprintf("the rum setting of %s reads %q and is not editable on this zone", target, rumCurrent),
			append(warnings, "rum is not editable on this zone's plan"))
	}

	// 2. The Web Analytics site: the mode the dashboard lists.
	site, err := client.FindWebAnalyticsSiteForZone(ctx, zone.ID)
	switch {
	case errors.Is(err, cloudflare.ErrWebAnalyticsSiteNotFound):
		if desired {
			data["plan"] = plan
			data["changes"] = 0
			return respond("site_absent", fmt.Sprintf("%s has no Web Analytics site to turn on; this operation does not create one", target), nil)
		}
		// No site: only the zone setting can carry beacons; nothing else to set.
	case err != nil:
		resp := respond("provider_read_failed", fmt.Sprintf("failed to read the Web Analytics site for %s", target), []string{err.Error()})
		if cloudflareRefusedToken(err) {
			resp.Next = []string{
				`switchyard-api's Cloudflare token was refused this read: the account holder adds "Account Settings: Read" (and "Account Settings: Edit" to apply) to that token in the Cloudflare dashboard (My Profile, API Tokens)`,
				"rerun the dry run; nothing else changes",
			}
		}
		return resp
	case site.AutoInstall == nil:
		// Unknown is not "off": treating an absent field as false would plan
		// nothing for a site that may still be in automatic setup.
		return respond("provider_read_failed", fmt.Sprintf("Cloudflare did not report auto_install for the Web Analytics site of %s", target),
			[]string{"auto_install missing from the site listing"})
	default:
		siteEntry := gin.H{
			"setting":  "auto_install",
			"scope":    "web-analytics-site",
			"site_tag": site.SiteTag,
			"current":  *site.AutoInstall,
			"desired":  desired,
		}
		if site.Ruleset != nil {
			siteEntry["measuring"] = site.Ruleset.Enabled
			data["measuring"] = site.Ruleset.Enabled
			if desired && !site.Ruleset.Enabled {
				warnings = append(warnings, "the Web Analytics site is not measuring (disabled): turning injection on would serve a beacon that records nothing; enable the site in the dashboard first")
			}
		}
		if *site.AutoInstall == desired {
			siteEntry["action"] = "noop"
		} else {
			siteEntry["action"] = "set"
			changes++
		}
		data["site_tag"] = site.SiteTag
		plan = append(plan, siteEntry)
	}

	data["plan"] = plan
	data["changes"] = changes
	summary := fmt.Sprintf("cloudflare.web-analytics-apply dry-run completed for %s: %d change(s)", target, changes)
	if changes == 0 {
		summary = fmt.Sprintf("Web Analytics injection is already %s for %s", injection, target)
	}
	resp := respond("ready_to_apply", summary, warnings)
	resp.Next = []string{
		"rerun with --apply and a reason to execute this Enclii operation",
		"verify from outside with a browser user agent: the page HTML should " + cloudflareWebAnalyticsVerifyPhrase(desired),
	}
	return resp
}

func (h *Handler) handleProviderCloudflareWebAnalyticsApply(ctx context.Context, operation string, req operatorOperationRequest) (operatorOperationResponse, int) {
	dry := h.handleProviderCloudflareWebAnalyticsApplyDryRun(ctx, operation, req)
	switch dry.Status {
	case "invalid_request":
		return dry, http.StatusBadRequest
	case "adapter_unconfigured":
		return dry, http.StatusServiceUnavailable
	case "site_absent", "not_editable":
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
			Next:        []string{"verify from outside with a browser user agent: the page HTML should " + cloudflareWebAnalyticsVerifyPhrase(strings.ToLower(strings.TrimSpace(req.Args["injection"])) == "on")},
		}, http.StatusOK
	}

	client := h.cloudflareDNSApplyClient()
	zoneID, _ := data["zone_id"].(string)
	siteTag, _ := data["site_tag"].(string)
	desired := strings.ToLower(strings.TrimSpace(req.Args["injection"])) == "on"
	plan, _ := data["plan"].([]gin.H)

	applied := []gin.H{}
	var warnings []string
	failed, unverified := 0, 0
	outData := gin.H{"target": target, "zone_id": zoneID}
	var next []string
	planned, _ := data["changes"].(int)
	sets := 0
	for _, entry := range plan {
		if entry["action"] == "set" {
			sets++
		}
	}
	if sets != planned {
		// A plan that cannot be read back must not turn into "nothing written,
		// succeeded".
		return h.webAnalyticsApplyResult(operation, target, outData, nil,
			[]string{fmt.Sprintf("the dry run planned %d change(s) but %d could be read back; nothing was written", planned, sets)}, nil, 1, 0, desired)
	}

	for _, entry := range plan {
		if entry["action"] != "set" {
			continue
		}
		switch entry["setting"] {
		case "rum":
			// Report what Cloudflare says the value IS, never what was asked
			// for: a handler that echoes its own input reports success for a
			// change that did not happen.
			result, err := client.SetZoneSetting(ctx, zoneID, cloudflareRUMSetting, onOff(desired))
			if err != nil {
				failed++
				warnings = append(warnings, fmt.Sprintf("rum: %v", err))
				applied = append(applied, gin.H{"setting": "rum", "status": "failed", "error": err.Error()})
				if cloudflareRefusedToken(err) {
					next = append(next, `switchyard-api's Cloudflare token was refused this write: the account holder adds "Zone Settings: Edit" to that token`)
				}
				// The switch the edge follows did not move; do not go on to
				// the site and report half a change.
				return h.webAnalyticsApplyResult(operation, target, outData, applied, warnings, next, failed, unverified, desired)
			}
			got := strings.ToLower(result.StringValue())
			outData["rum"] = got
			if rumSatisfies(got, desired) {
				applied = append(applied, gin.H{"setting": "rum", "value": got, "status": "applied"})
			} else {
				failed++
				applied = append(applied, gin.H{"setting": "rum", "value": got, "status": "diverged"})
				warnings = append(warnings, fmt.Sprintf("rum reads %q after writing %q: Cloudflare did not accept the requested value", got, onOff(desired)))
				// Same as a failed write: the edge's switch did not move.
				return h.webAnalyticsApplyResult(operation, target, outData, applied, warnings, next, failed, unverified, desired)
			}
		case "auto_install":
			outData["site_tag"] = siteTag
			result, err := client.SetWebAnalyticsAutoInstall(ctx, siteTag, zoneID, desired)
			if err != nil {
				failed++
				warnings = append(warnings, fmt.Sprintf("auto_install: %v", err))
				applied = append(applied, gin.H{"setting": "auto_install", "status": "failed", "error": err.Error()})
				if cloudflareRefusedToken(err) {
					next = append(next, `switchyard-api's Cloudflare token was refused this write: the account holder adds "Account Settings: Edit" to that token in the Cloudflare dashboard (My Profile, API Tokens)`)
				}
				continue
			}
			switch {
			case result.SiteTag != siteTag || result.AutoInstall == nil:
				unverified++
				applied = append(applied, gin.H{"setting": "auto_install", "status": "unverified"})
				warnings = append(warnings, "Cloudflare accepted the auto_install write but its reply did not report the field for this site; rerun the dry run to read the live value")
			case *result.AutoInstall != desired:
				failed++
				outData["auto_install"] = *result.AutoInstall
				applied = append(applied, gin.H{"setting": "auto_install", "value": *result.AutoInstall, "status": "diverged"})
				warnings = append(warnings, fmt.Sprintf("auto_install reads %t after writing %t: Cloudflare did not accept the requested value", *result.AutoInstall, desired))
			default:
				outData["auto_install"] = *result.AutoInstall
				applied = append(applied, gin.H{"setting": "auto_install", "value": *result.AutoInstall, "status": "applied"})
			}
			if before, ok := data["measuring"].(bool); ok && result.Ruleset != nil && result.Ruleset.Enabled != before {
				warnings = append(warnings, fmt.Sprintf(
					"the site's measuring flag changed from %t to %t with this write; Cloudflare's PUT did not keep it", before, result.Ruleset.Enabled))
			}
			// Cloudflare couples the two fields. Read the zone switch again:
			// a site write that moved it back must not report success.
			after, err := client.GetZoneSetting(ctx, zoneID, cloudflareRUMSetting)
			switch {
			case err != nil:
				unverified++
				warnings = append(warnings, fmt.Sprintf("rum could not be read again after the site write: %v", err))
			case !rumSatisfies(strings.ToLower(after.StringValue()), desired):
				failed++
				outData["rum"] = strings.ToLower(after.StringValue())
				applied = append(applied, gin.H{"setting": "rum", "value": strings.ToLower(after.StringValue()), "status": "diverged", "check": true})
				warnings = append(warnings, fmt.Sprintf("rum reads %q after the site write: the site update moved the zone switch", strings.ToLower(after.StringValue())))
			default:
				outData["rum"] = strings.ToLower(after.StringValue())
			}
		}
	}
	return h.webAnalyticsApplyResult(operation, target, outData, applied, warnings, next, failed, unverified, desired)
}

func (h *Handler) webAnalyticsApplyResult(operation, target string, outData gin.H, applied []gin.H, warnings, next []string, failed, unverified int, desired bool) (operatorOperationResponse, int) {
	status, code := "succeeded", http.StatusOK
	switch {
	case failed > 0:
		status, code = "provider_apply_failed", http.StatusBadGateway
	case unverified > 0:
		status, code = "provider_apply_unverified", http.StatusBadGateway
	}
	outData["settings"] = applied
	next = append(next, "verify from outside with a browser user agent: the page HTML should "+cloudflareWebAnalyticsVerifyPhrase(desired)+" (allow a few minutes for the edge)")
	if desired {
		next = append(next, "check the site's EU setting in the Cloudflare dashboard (Web Analytics, Manage site): the API cannot read it, and its docs do not say whether this write kept it")
	}
	return operatorOperationResponse{
		OperationID: newOperationID(),
		Operation:   operation,
		Status:      status,
		DryRun:      false,
		Summary:     fmt.Sprintf("Web Analytics injection for %s: %d write(s) attempted, %d failed, %d unverified", target, writesAttempted(applied), failed, unverified),
		Data:        outData,
		Warnings:    warnings,
		Next:        next,
	}, code
}

func cloudflareWebAnalyticsVerifyPhrase(on bool) string {
	if on {
		return "carry static.cloudflareinsights.com/beacon.min.js"
	}
	return "no longer carry static.cloudflareinsights.com/beacon.min.js"
}

// writesAttempted counts the writes the apply made, not the read-back checks
// it records alongside them.
func writesAttempted(applied []gin.H) int {
	n := 0
	for _, a := range applied {
		if a["check"] != true {
			n++
		}
	}
	return n
}

// rumSatisfies reports whether a zone rum value already gives the requested
// injection state. Cloudflare's API lists "manual" without defining it; its
// Web Analytics docs map the matching dashboard mode ("Enable with JS Snippet
// installation") to a snippet that must be installed by hand, and a live zone
// whose rum read "manual" served no beacon (checked with a browser user agent,
// 2026-12-19 UTC). So "manual" is taken to satisfy "off"; the operation's
// verify step (a browser-UA fetch of the page) stays the proof. Treating it as
// "not off" made the dry run propose a change with no effect, forever, and the
// checks after the writes flag a correct apply as failed.
func rumSatisfies(value string, injectionOn bool) bool {
	if injectionOn {
		return value == "on"
	}
	return value == "off" || value == "manual"
}
