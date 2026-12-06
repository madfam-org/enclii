package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

// What a redirect may capture, where it may send traffic, and which existing
// rules it may overwrite.

func redirectArgs(pairs ...string) map[string]string {
	args := map[string]string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		args[pairs[i]] = pairs[i+1]
	}
	return args
}

func applyRedirect(t *testing.T, h *Handler, args map[string]string) (operatorOperationResponse, int) {
	t.Helper()
	req := redirectReq(args)
	req.Reason = "test"
	return h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, req)
}

func dryRunRedirect(h *Handler, args map[string]string) operatorOperationResponse {
	return h.handleProviderCloudflareRedirectApplyDryRun(context.Background(), redirectOp, redirectReq(args))
}

func TestRedirectApplyRefusesHostnamesServicesDeclare(t *testing.T) {
	for _, tc := range []struct {
		name     string
		declared []string
		args     map[string]string
		refused  bool
	}{
		{"the host itself", []string{"old.alias.example"},
			redirectArgs("target", "old.alias.example", "to", "https://canonical.example"), true},
		{"a declared wildcard over the host", []string{"*.alias.example"},
			redirectArgs("target", "old.alias.example", "to", "https://canonical.example"), true},
		{"a name under the host with include_subdomains", []string{"app.alias.example"},
			wholeZoneArgs(), true},
		{"a name under the host without include_subdomains", []string{"app.alias.example"},
			redirectArgs("target", "alias.example", "to", "https://canonical.example"), false},
		{"an unrelated name", []string{"app.canonical.example"},
			wholeZoneArgs(), false},
	} {
		for _, allowLive := range []bool{false, true} {
			name := tc.name
			if allowLive {
				name += "/allow_live_records"
			}
			t.Run(name, func(t *testing.T) {
				fake := &fakeRedirectZone{declared: tc.declared}
				h := newRedirectTestHandler(t, fake)
				args := map[string]string{}
				for k, v := range tc.args {
					args[k] = v
				}
				if allowLive {
					args["allow_live_records"] = "true"
				}

				dry := dryRunRedirect(h, args)
				resp, code := applyRedirect(t, h, args)
				if !tc.refused {
					if resp.Status != "succeeded" || code != http.StatusAccepted {
						t.Fatalf("apply = %s (%d): %s %v", resp.Status, code, resp.Summary, resp.Warnings)
					}
					return
				}
				if dry.Status != cloudflareRedirectRefusalDeclaredHostname {
					t.Fatalf("dry-run = %s, want %s", dry.Status, cloudflareRedirectRefusalDeclaredHostname)
				}
				if resp.Status != cloudflareRedirectRefusalDeclaredHostname || code != http.StatusConflict {
					t.Fatalf("apply = %s (%d), want %s with 409", resp.Status, code, cloudflareRedirectRefusalDeclaredHostname)
				}
				if got := resp.Data.(gin.H)["declaredHostnames"].([]string); len(got) != 1 || got[0] != tc.declared[0] {
					t.Fatalf("declaredHostnames = %v, want %v", got, tc.declared)
				}
				if len(fake.writes) != 0 {
					t.Fatalf("a refused apply wrote to the provider: %v", fake.writes)
				}
			})
		}
	}
}

func TestRedirectApplyFailsClosedWhenDeclaredHostnamesAreUnknown(t *testing.T) {
	fake := &fakeRedirectZone{declaredError: true}
	h := newRedirectTestHandler(t, fake)
	resp, code := applyRedirect(t, h, wholeZoneArgs())
	if resp.Status != "declared_hostnames_unreadable" || code != http.StatusServiceUnavailable {
		t.Fatalf("apply = %s (%d), want declared_hostnames_unreadable with 503", resp.Status, code)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("writes = %v, want none", fake.writes)
	}

	// Without the test hook and without repositories, the answer is unknown,
	// never empty.
	h.redirectDeclaredHostnamesRead = nil
	if _, err := h.cloudflareRedirectDeclaredHostnames(context.Background(), "alias.example", true); err == nil {
		t.Fatal("missing repositories must be an error")
	}
}

func TestRedirectApplyNeedsAnOptInForLiveRecords(t *testing.T) {
	live := []cloudflare.DNSRecord{
		{Name: "alias.example", Type: "A", Content: "192.0.2.1", Proxied: true},
		{Name: "www.alias.example", Type: "CNAME", Content: "alias.example", Proxied: true},
		{Name: "alias.example", Type: "MX", Content: "mail.canonical.example"},
	}
	fake := &fakeRedirectZone{records: live}
	h := newRedirectTestHandler(t, fake)

	dry := dryRunRedirect(h, wholeZoneArgs())
	if dry.Status != cloudflareRedirectRefusalLiveRecords {
		t.Fatalf("dry-run = %s, want %s", dry.Status, cloudflareRedirectRefusalLiveRecords)
	}
	data := dry.Data.(gin.H)
	captured := data["capturedRecords"].([]cloudflareRedirectCapturedRecord)
	if len(captured) != 2 || data["liveRecordCount"] != 1 {
		t.Fatalf("captured = %+v (live %v), want the A and the CNAME, the MX left out, one live", captured, data["liveRecordCount"])
	}
	if !strings.Contains(strings.Join(dry.Warnings, " "), "www.alias.example CNAME") ||
		!strings.Contains(strings.Join(dry.Warnings, " "), "allow_live_records") {
		t.Fatalf("the dry-run must name the live record and the flag, got %v", dry.Warnings)
	}

	resp, code := applyRedirect(t, h, wholeZoneArgs())
	if resp.Status != cloudflareRedirectRefusalLiveRecords || code != http.StatusConflict || len(fake.writes) != 0 {
		t.Fatalf("apply = %s (%d) writes %v, want %s with 409 and no write", resp.Status, code, fake.writes, cloudflareRedirectRefusalLiveRecords)
	}

	args := wholeZoneArgs()
	args["allow_live_records"] = "true"
	resp, code = applyRedirect(t, h, args)
	if resp.Status != "succeeded" || code != http.StatusAccepted || len(fake.writes) != 1 {
		t.Fatalf("apply with allow_live_records = %s (%d) writes %v", resp.Status, code, fake.writes)
	}
	if !strings.Contains(strings.Join(resp.Warnings, " "), "allow_live_records=true") {
		t.Fatalf("an allowed capture must still be stated, got %v", resp.Warnings)
	}
}

func TestRedirectApplyPlansWhenOnlyPlaceholdersAreCaptured(t *testing.T) {
	fake := &fakeRedirectZone{records: []cloudflare.DNSRecord{
		{Name: "alias.example", Type: "A", Content: "192.0.2.1", Proxied: true},
		{Name: "alias.example", Type: "AAAA", Content: "100::", Proxied: true},
		{Name: "www.alias.example", Type: "AAAA", Content: "2001:db8::1", Proxied: true},
		// Outside the match: not captured, whatever it points at.
		{Name: "app.canonical.example", Type: "A", Content: "198.18.0.1"},
	}}
	h := newRedirectTestHandler(t, fake)
	resp, code := applyRedirect(t, h, wholeZoneArgs())
	if resp.Status != "succeeded" || code != http.StatusAccepted {
		t.Fatalf("apply = %s (%d): %s %v", resp.Status, code, resp.Summary, resp.Warnings)
	}
	if got := resp.Data.(gin.H)["capturedRecords"].([]cloudflareRedirectCapturedRecord); len(got) != 3 {
		t.Fatalf("captured = %+v, want the three placeholders listed", got)
	}
}

func TestRedirectApplyFailsClosedWhenDNSRecordsCannotBeRead(t *testing.T) {
	fake := &fakeRedirectZone{dnsError: true}
	h := newRedirectTestHandler(t, fake)
	if dry := dryRunRedirect(h, wholeZoneArgs()); dry.Status != "provider_read_failed" {
		t.Fatalf("dry-run = %s, want provider_read_failed", dry.Status)
	}
	resp, code := applyRedirect(t, h, wholeZoneArgs())
	if resp.Status != "provider_read_failed" || code != http.StatusFailedDependency || len(fake.writes) != 0 {
		t.Fatalf("apply = %s (%d) writes %v, want provider_read_failed with 424 and no write", resp.Status, code, fake.writes)
	}
}

func TestRedirectApplyRefusesDestinationsOutsideManagedZones(t *testing.T) {
	for name, to := range map[string]string{
		"http scheme":         "http://canonical.example",
		"a port":              "https://canonical.example:8443",
		"an IPv4 literal":     "https://192.0.2.10",
		"an IPv6 literal":     "https://[2001:db8::1]",
		"an unmanaged zone":   "https://elsewhere.test",
		"a single-label host": "https://canonical",
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeRedirectZone{}
			h := newRedirectTestHandler(t, fake)
			args := redirectArgs("target", "alias.example", "to", to)
			if dry := dryRunRedirect(h, args); dry.Status != cloudflareRedirectRefusalDestination {
				t.Fatalf("dry-run = %s (%v), want %s", dry.Status, dry.Warnings, cloudflareRedirectRefusalDestination)
			}
			resp, code := applyRedirect(t, h, args)
			if resp.Status != cloudflareRedirectRefusalDestination || code != http.StatusConflict {
				t.Fatalf("apply = %s (%d) %v, want %s with 409", resp.Status, code, resp.Warnings, cloudflareRedirectRefusalDestination)
			}
			if len(fake.writes) != 0 {
				t.Fatalf("writes = %v, want none", fake.writes)
			}
		})
	}
}

func TestRedirectApplyFailsClosedWhenTheDestinationZoneCannotBeResolved(t *testing.T) {
	// The source zone resolves on the first listing; the destination's
	// listing fails. Unknown is not "not ours", and not "ours" either.
	fake := &fakeRedirectZone{zoneListsBeforeFailure: 1}
	h := newRedirectTestHandler(t, fake)
	resp, code := applyRedirect(t, h, redirectArgs("target", "alias.example", "to", "https://canonical.example"))
	if resp.Status != "provider_read_failed" || code == http.StatusConflict || code < 400 {
		t.Fatalf("apply = %s (%d), want provider_read_failed and not a destination refusal", resp.Status, code)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("writes = %v, want none", fake.writes)
	}
}

func TestRedirectApplyNeverOverwritesARuleItDidNotWrite(t *testing.T) {
	for name, expression := range map[string]string{
		"several hosts":                    `(http.host in {"alias.example" "other.example"})`,
		"subdomains only":                  `(ends_with(http.host, ".alias.example"))`,
		"a host and a path":                `(http.host eq "alias.example" and starts_with(http.request.uri.path, "/blog"))`,
		"a different host order":           `(ends_with(http.host, ".alias.example") or http.host eq "alias.example")`,
		"the host and one named subdomain": `(http.host eq "alias.example" or http.host eq "www.alias.example")`,
	} {
		t.Run(name, func(t *testing.T) {
			foreign := liveRule(t, "hand", 1, redirectArgs("target", "alias.example", "to", "https://previous.example"))
			foreign.Expression = expression
			fake := &fakeRedirectZone{ruleset: &cloudflare.RedirectRuleset{ID: "rs1", Rules: []cloudflare.RedirectRule{foreign}}}
			h := newRedirectTestHandler(t, fake)

			args := redirectArgs("target", "alias.example", "to", "https://canonical.example", "replace", "true")
			resp, code := applyRedirect(t, h, args)
			if resp.Status != "rule_not_managed_by_enclii" || code != http.StatusConflict {
				t.Fatalf("apply with replace = %s (%d), want rule_not_managed_by_enclii with 409", resp.Status, code)
			}
			if len(fake.writes) != 0 {
				t.Fatalf("writes = %v, want none", fake.writes)
			}
			if !strings.Contains(strings.Join(resp.Warnings, " "), "position 1") {
				t.Fatalf("the refusal must name the rule, got %v", resp.Warnings)
			}
		})
	}
}

func TestPlanRedirectReplacesOnlyTheFormsItWrites(t *testing.T) {
	for _, tc := range []struct {
		name            string
		existingInclude bool
		requestInclude  bool
		wantWarning     string
	}{
		{"same form, new destination", false, false, ""},
		{"whole-zone form narrowed to the host", true, false, "no longer match the names under"},
		{"host form widened to the zone", false, true, "also match every name under"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			existingArgs := redirectArgs("target", "alias.example", "to", "https://previous.example")
			if tc.existingInclude {
				existingArgs["include_subdomains"] = "true"
			}
			existing := liveRule(t, "r1", 1, existingArgs)
			// Written with different spacing: the comparison ignores whitespace.
			existing.Expression = strings.ReplaceAll(existing.Expression, " ", "  ")

			args := redirectArgs("target", "alias.example", "to", "https://canonical.example", "replace", "true")
			if tc.requestInclude {
				args["include_subdomains"] = "true"
			}
			plan := planCloudflareRedirect(mustRedirectIntent(t, args), []cloudflare.RedirectRule{existing}, nil, cloudflareRedirectCapture{})
			if plan.Mutation != "update" || plan.Desired.ID != "r1" {
				t.Fatalf("plan = %+v, want an update of r1", plan)
			}
			if tc.wantWarning != "" && !strings.Contains(strings.Join(plan.Warnings, " "), tc.wantWarning) {
				t.Fatalf("warnings = %v, want %q", plan.Warnings, tc.wantWarning)
			}
		})
	}
}

func TestRedirectApplyReportsARulesetCreatedSinceTheRead(t *testing.T) {
	fake := &fakeRedirectZone{rulesetExists: true}
	h := newRedirectTestHandler(t, fake)
	resp, code := applyRedirect(t, h, wholeZoneArgs())
	if resp.Status != "redirect_ruleset_exists" || code != http.StatusConflict {
		t.Fatalf("apply = %s (%d), want redirect_ruleset_exists with 409", resp.Status, code)
	}
	if len(fake.writes) != 1 || fake.writes[0] != "POST /zones/z1/rulesets" {
		t.Fatalf("writes = %v, want only the refused create", fake.writes)
	}
	if !strings.Contains(strings.Join(resp.Next, " "), "providers.cloudflare.redirects") {
		t.Fatalf("the operator must be told to read again, got %v", resp.Next)
	}
}

// A refused create whose cause is not an existing ruleset is an ordinary
// provider write failure with the provider's message, mapped like any other.
func TestRedirectApplyReportsOtherCreateRefusalsAsProviderFailures(t *testing.T) {
	fake := &fakeRedirectZone{createRefused: true}
	h := newRedirectTestHandler(t, fake)
	resp, code := applyRedirect(t, h, wholeZoneArgs())
	if resp.Status != "provider_apply_failed" || code == http.StatusConflict || code < 400 {
		t.Fatalf("apply = %s (%d), want provider_apply_failed and not a ruleset-exists conflict", resp.Status, code)
	}
	if !strings.Contains(resp.Summary, "filter parsing error") {
		t.Fatalf("the summary must carry the provider's message, got %q", resp.Summary)
	}
	if len(fake.writes) != 1 || fake.writes[0] != "POST /zones/z1/rulesets" {
		t.Fatalf("writes = %v, want only the refused create", fake.writes)
	}
}

func TestPlanRedirectPageRuleCarriesTheQueryString(t *testing.T) {
	pageRules := []cloudflare.PageRuleForward{aliasPageRule("*alias.example/*", "https://canonical.example/$2", 301)}
	args := wholeZoneArgs()
	if plan := planCloudflareRedirect(mustRedirectIntent(t, args), nil, pageRules, cloudflareRedirectCapture{}); plan.Mutation != "noop" {
		t.Fatalf("plan = %+v, want noop: the Page Rule already does this", plan)
	}
	args["preserve_query"] = "false"
	plan := planCloudflareRedirect(mustRedirectIntent(t, args), nil, pageRules, cloudflareRedirectCapture{})
	if plan.Mutation != "refuse" || plan.Refusal != "blocked_by_page_rule" {
		t.Fatalf("plan = %+v, want blocked_by_page_rule: the Page Rule carries the query and the request says not to", plan)
	}
}

func TestRedirectApplyStepsDescribeWhatTheHandlerDoes(t *testing.T) {
	fake := &fakeRedirectZone{}
	h := newRedirectTestHandler(t, fake)
	for _, resp := range []operatorOperationResponse{dryRunRedirect(h, wholeZoneArgs()), func() operatorOperationResponse {
		resp, _ := applyRedirect(t, h, wholeZoneArgs())
		return resp
	}()} {
		for _, step := range resp.Steps {
			if step.Name == "audit" {
				t.Fatalf("dry_run=%v: the handler writes no audit record, so it must not report an audit step: %+v", resp.DryRun, step)
			}
		}
		if !strings.Contains(resp.Steps[0].Detail, "platform operator") {
			t.Fatalf("dry_run=%v: authorize step = %+v, want the platform operator guard named", resp.DryRun, resp.Steps[0])
		}
	}
}

func TestRedirectRecordClassification(t *testing.T) {
	for _, tc := range []struct {
		recordType, content string
		placeholder         bool
	}{
		{"A", "192.0.2.1", true},
		{"A", "198.51.100.200", true},
		{"A", "203.0.113.9", true},
		{"AAAA", "2001:db8::1", true},
		{"AAAA", "100::", true},
		{"AAAA", "100::ffff", true},
		{"AAAA", "100:0:0:1::1", false},
		{"A", "192.0.3.1", false},
		{"A", "198.18.0.1", false},
		{"AAAA", "2001:db9::1", false},
		{"A", "2001:db8::1", false},
		{"AAAA", "192.0.2.1", false},
		{"CNAME", "192.0.2.1", false},
		{"A", "not-an-ip", false},
	} {
		if got := cloudflareRedirectRecordIsPlaceholder(tc.recordType, tc.content); got != tc.placeholder {
			t.Errorf("%s %s placeholder = %v, want %v", tc.recordType, tc.content, got, tc.placeholder)
		}
	}
}

func TestRedirectCapturedRecordNames(t *testing.T) {
	host := mustRedirectIntent(t, redirectArgs("target", "old.alias.example", "to", "https://canonical.example"))
	zone := mustRedirectIntent(t, redirectArgs("target", "alias.example", "to", "https://canonical.example", "include_subdomains", "true"))
	for _, tc := range []struct {
		intent   cloudflareRedirectIntent
		name     string
		captured bool
	}{
		{host, "old.alias.example", true},
		{host, "*.alias.example", true},
		{host, "a.old.alias.example", false},
		{host, "alias.example", false},
		{host, "bold.alias.example", false},
		{zone, "alias.example", true},
		{zone, "deep.www.alias.example", true},
		{zone, "*.alias.example", true},
		{zone, "notalias.example", false},
	} {
		if got := cloudflareRedirectRecordNameCaptured(tc.intent, tc.name); got != tc.captured {
			t.Errorf("host %s include=%v name %s captured = %v, want %v", tc.intent.Host, tc.intent.IncludeSubdomains, tc.name, got, tc.captured)
		}
	}
}
