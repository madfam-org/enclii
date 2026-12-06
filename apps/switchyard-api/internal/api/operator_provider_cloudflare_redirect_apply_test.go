package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/services"
)

// fakeRedirectZone is a Cloudflare API for one zone: enough of it to resolve
// the zone, read its Redirect Rules and Page Rules, and record every write.
type fakeRedirectZone struct {
	t          *testing.T
	zoneStatus string
	// ruleset nil means the zone has no redirect entrypoint yet (404).
	ruleset        *cloudflare.RedirectRuleset
	pageRulesJSON  string
	pageRulesError bool
	writes         []string
	lastWriteBody  map[string]json.RawMessage
}

func (f *fakeRedirectZone) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	write := func(status int, body any) {
		w.WriteHeader(status)
		if err := json.NewEncoder(w).Encode(body); err != nil {
			f.t.Fatalf("encode: %v", err)
		}
	}
	const entrypoint = "/zones/z1/rulesets/phases/http_request_dynamic_redirect/entrypoint"

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/zones":
		zones := []cloudflare.Zone{{ID: "z1", Name: "alias.example", Status: f.zoneStatus}}
		if r.URL.Query().Get("status") == "active" && f.zoneStatus != "active" {
			zones = []cloudflare.Zone{}
		}
		write(http.StatusOK, cloudflare.APIResponse[[]cloudflare.Zone]{
			Success: true, Result: zones,
			ResultInfo: &cloudflare.ResultInfo{Page: 1, PerPage: 50, TotalPages: 1, Count: len(zones), TotalCount: len(zones)},
		})
	case r.Method == http.MethodGet && r.URL.Path == entrypoint:
		if f.ruleset == nil {
			write(http.StatusNotFound, cloudflare.APIResponse[any]{
				Errors: []cloudflare.APIError{{Code: 10003, Message: "could not find entrypoint ruleset"}},
			})
			return
		}
		write(http.StatusOK, cloudflare.APIResponse[cloudflare.RedirectRuleset]{Success: true, Result: *f.ruleset})
	case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/pagerules":
		if f.pageRulesError {
			write(http.StatusForbidden, cloudflare.APIResponse[any]{
				Errors: []cloudflare.APIError{{Code: 10000, Message: "Authentication error"}},
			})
			return
		}
		body := f.pageRulesJSON
		if body == "" {
			body = "[]"
		}
		_, _ = io.WriteString(w, `{"success":true,"errors":[],"messages":[],"result":`+body+`}`)
	case r.Method == http.MethodPut || r.Method == http.MethodPost || r.Method == http.MethodPatch:
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
		raw, _ := io.ReadAll(r.Body)
		f.lastWriteBody = map[string]json.RawMessage{}
		_ = json.Unmarshal(raw, &f.lastWriteBody)

		var rule cloudflare.RedirectRule
		if r.Method == http.MethodPut {
			var body struct {
				Rules []cloudflare.RedirectRule `json:"rules"`
			}
			_ = json.Unmarshal(raw, &body)
			rule = body.Rules[0]
		} else {
			_ = json.Unmarshal(raw, &rule)
		}
		stored := cloudflare.RedirectRuleset{ID: "rs1"}
		if f.ruleset != nil {
			stored.Rules = append(stored.Rules, f.ruleset.Rules...)
		}
		if r.Method == http.MethodPatch {
			id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			for i := range stored.Rules {
				if stored.Rules[i].ID == id {
					rule.ID = id
					stored.Rules[i] = rule
				}
			}
		} else {
			rule.ID = "created"
			stored.Rules = append(stored.Rules, rule)
		}
		write(http.StatusOK, cloudflare.APIResponse[cloudflare.RedirectRuleset]{Success: true, Result: stored})
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		write(http.StatusNotImplemented, cloudflare.APIResponse[any]{})
	}
}

func newRedirectTestHandler(t *testing.T, fake *fakeRedirectZone) *Handler {
	t.Helper()
	fake.t = t
	if fake.zoneStatus == "" {
		fake.zoneStatus = "active"
	}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)

	client, err := cloudflare.NewClient(&cloudflare.Config{APIToken: "t", AccountID: "a", ZoneID: "z", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	return &Handler{domainSyncService: services.NewDomainSyncService(client, nil, logger)}
}

const redirectOp = "providers.cloudflare.redirect-apply"

func wholeZoneArgs() map[string]string {
	return map[string]string{"target": "alias.example", "to": "https://canonical.example", "include_subdomains": "true"}
}

// TestRedirectApplyExecutesThePlanTheDryRunShowed is the contract of every
// *-apply verb: the dry-run writes nothing, and the apply does what the
// dry-run said, nothing more.
func TestRedirectApplyExecutesThePlanTheDryRunShowed(t *testing.T) {
	fake := &fakeRedirectZone{}
	h := newRedirectTestHandler(t, fake)
	req := redirectReq(wholeZoneArgs())

	dry := h.handleProviderCloudflareRedirectApplyDryRun(context.Background(), redirectOp, req)
	if dry.Status != "ready_to_apply" || !dry.DryRun {
		t.Fatalf("dry-run = %s (dry_run=%v), want ready_to_apply: %v", dry.Status, dry.DryRun, dry.Warnings)
	}
	data := dry.Data.(gin.H)
	if data["mutation"] != "create" || data["can_apply"] != true || data["position"] != 1 {
		t.Fatalf("dry-run data = %v, want a create at position 1", data)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("a dry-run wrote to the provider: %v", fake.writes)
	}

	resp, code := h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, req)
	if resp.Status != "succeeded" || code != http.StatusAccepted {
		t.Fatalf("apply = %s (%d): %s %v", resp.Status, code, resp.Summary, resp.Warnings)
	}
	// The zone had no entrypoint, so the one write creates it.
	want := "PUT /zones/z1/rulesets/phases/http_request_dynamic_redirect/entrypoint"
	if len(fake.writes) != 1 || fake.writes[0] != want {
		t.Fatalf("writes = %v, want exactly [%s]", fake.writes, want)
	}
	stored := resp.Data.(gin.H)["rule"].(*cloudflare.RedirectRule)
	if stored.ID != "created" || !strings.Contains(stored.Expression, `ends_with(http.host, ".alias.example")`) {
		t.Fatalf("the response must carry the rule the provider stored, got %+v", stored)
	}
}

func TestRedirectApplyIsANoopTheSecondTime(t *testing.T) {
	intent := cloudflareRedirectIntentFromRequest(redirectReq(wholeZoneArgs()))
	existing := cloudflareRedirectDesiredRule(intent)
	existing.ID = "r1"
	fake := &fakeRedirectZone{ruleset: &cloudflare.RedirectRuleset{ID: "rs1", Rules: []cloudflare.RedirectRule{existing}}}
	h := newRedirectTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(wholeZoneArgs()))
	if resp.Status != "noop" || code != http.StatusOK {
		t.Fatalf("apply = %s (%d), want noop: %s", resp.Status, code, resp.Summary)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("a noop wrote to the provider: %v", fake.writes)
	}
}

// TestRedirectApplyRefusesToOverwriteAndThenUpdatesInPlace: without replace a
// different redirect for the same host is a conflict and nothing is written.
// With replace exactly that one rule is patched; the list is never rewritten.
func TestRedirectApplyRefusesToOverwriteAndThenUpdatesInPlace(t *testing.T) {
	other := cloudflareRedirectDesiredRule(cloudflareRedirectIntentFromRequest(redirectReq(map[string]string{
		"target": "unrelated.example", "to": "https://elsewhere.example",
	})))
	other.ID = "keep"
	old := cloudflareRedirectDesiredRule(cloudflareRedirectIntentFromRequest(redirectReq(map[string]string{
		"target": "alias.example", "to": "https://previous.example", "include_subdomains": "true",
	})))
	old.ID = "r2"
	fake := &fakeRedirectZone{ruleset: &cloudflare.RedirectRuleset{ID: "rs1", Rules: []cloudflare.RedirectRule{other, old}}}
	h := newRedirectTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(wholeZoneArgs()))
	if resp.Status != "replace_required" || code != http.StatusConflict {
		t.Fatalf("apply = %s (%d), want replace_required with 409", resp.Status, code)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("a refused apply wrote to the provider: %v", fake.writes)
	}
	if len(resp.Warnings) == 0 || !strings.Contains(strings.Join(resp.Warnings, " "), "https://previous.example") {
		t.Fatalf("the refusal must name what it would overwrite, got %v", resp.Warnings)
	}

	args := wholeZoneArgs()
	args["replace"] = "true"
	resp, code = h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(args))
	if resp.Status != "succeeded" || code != http.StatusAccepted {
		t.Fatalf("apply with replace = %s (%d): %s", resp.Status, code, resp.Summary)
	}
	if len(fake.writes) != 1 || fake.writes[0] != "PATCH /zones/z1/rulesets/rs1/rules/r2" {
		t.Fatalf("writes = %v, want one PATCH of rule r2 and nothing else", fake.writes)
	}
	if position := resp.Data.(gin.H)["position"]; position != 2 {
		t.Fatalf("position = %v, want the rule to stay at 2", position)
	}
}

func TestRedirectApplyAppendsToAnExistingList(t *testing.T) {
	other := cloudflareRedirectDesiredRule(cloudflareRedirectIntentFromRequest(redirectReq(map[string]string{
		"target": "unrelated.example", "to": "https://elsewhere.example",
	})))
	other.ID = "keep"
	fake := &fakeRedirectZone{ruleset: &cloudflare.RedirectRuleset{ID: "rs1", Rules: []cloudflare.RedirectRule{other}}}
	h := newRedirectTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(wholeZoneArgs()))
	if resp.Status != "succeeded" || code != http.StatusAccepted {
		t.Fatalf("apply = %s (%d): %s", resp.Status, code, resp.Summary)
	}
	if len(fake.writes) != 1 || fake.writes[0] != "POST /zones/z1/rulesets/rs1/rules" {
		t.Fatalf("writes = %v, want one single-rule POST", fake.writes)
	}
	if _, sentList := fake.lastWriteBody["rules"]; sentList {
		t.Fatal("the append sent a rules list: the existing rule would have been rewritten")
	}
}

// TestRedirectApplyLeavesAZoneAPageRuleAlreadyServes: the same redirect made
// as a Page Rule is reported, and no second rule is stacked on it.
func TestRedirectApplyLeavesAZoneAPageRuleAlreadyServes(t *testing.T) {
	fake := &fakeRedirectZone{pageRulesJSON: `[{"id":"pr1","status":"active","priority":1,
	  "targets":[{"target":"url","constraint":{"operator":"matches","value":"*alias.example/*"}}],
	  "actions":[{"id":"forwarding_url","value":{"url":"https://canonical.example/$2","status_code":301}}]}]`}
	h := newRedirectTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(wholeZoneArgs()))
	if resp.Status != "noop" || code != http.StatusOK {
		t.Fatalf("apply = %s (%d), want noop: %s", resp.Status, code, resp.Summary)
	}
	if resp.Data.(gin.H)["served_by"] != "page_rule" || !strings.Contains(resp.Summary, "Page Rule") {
		t.Fatalf("the response must say a Page Rule serves the host, got %q %v", resp.Summary, resp.Data)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("writes = %v, want none", fake.writes)
	}
}

// TestRedirectApplyStopsWhenPageRulesCannotBeRead: unreadable is not empty. A
// plan made without the Page Rules could put a rule on top of a redirect that
// already exists, so there is no plan at all.
func TestRedirectApplyStopsWhenPageRulesCannotBeRead(t *testing.T) {
	fake := &fakeRedirectZone{pageRulesError: true}
	h := newRedirectTestHandler(t, fake)

	dry := h.handleProviderCloudflareRedirectApplyDryRun(context.Background(), redirectOp, redirectReq(wholeZoneArgs()))
	if dry.Status != "provider_read_failed" {
		t.Fatalf("dry-run = %s, want provider_read_failed", dry.Status)
	}
	resp, code := h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(wholeZoneArgs()))
	if resp.Status != "provider_read_failed" || code != http.StatusFailedDependency {
		t.Fatalf("apply = %s (%d), want provider_read_failed with 424", resp.Status, code)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("writes = %v, want none", fake.writes)
	}
}

// TestRedirectApplyOnAPendingZoneNeedsTheOptIn mirrors dns-apply: a zone the
// registrar has not delegated yet is refused by default, and staging a rule in
// it is an explicit choice that the response then labels as inert.
func TestRedirectApplyOnAPendingZoneNeedsTheOptIn(t *testing.T) {
	fake := &fakeRedirectZone{zoneStatus: "pending"}
	h := newRedirectTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(wholeZoneArgs()))
	if resp.Status != "blocked_by_dns_authority" || code != http.StatusFailedDependency {
		t.Fatalf("apply = %s (%d), want blocked_by_dns_authority with 424", resp.Status, code)
	}

	args := wholeZoneArgs()
	args["allow_pending_zone"] = "true"
	resp, code = h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(args))
	if resp.Status != "succeeded" || code != http.StatusAccepted {
		t.Fatalf("staged apply = %s (%d): %s %v", resp.Status, code, resp.Summary, resp.Warnings)
	}
	if !strings.Contains(strings.Join(resp.Warnings, " "), "INERT") || !strings.Contains(resp.Next[0], "staged only") {
		t.Fatalf("a staged rule must be labelled inert, got warnings %v next %v", resp.Warnings, resp.Next)
	}
}

func TestRedirectApplyRejectsBadRequestsBeforeAnyProviderCall(t *testing.T) {
	// A nil handler has no client: reaching for one would report
	// adapter_unconfigured, so invalid_request proves validation ran first.
	var h *Handler
	for name, args := range map[string]map[string]string{
		"no target":      {"to": "https://canonical.example"},
		"no destination": {"target": "alias.example"},
		"loop":           {"target": "alias.example", "to": "https://alias.example"},
	} {
		resp, code := h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(args))
		if resp.Status != "invalid_request" || code != http.StatusBadRequest {
			t.Errorf("%s: apply = %s (%d), want invalid_request with 400", name, resp.Status, code)
		}
	}
	resp, code := h.handleProviderCloudflareRedirectApply(context.Background(), redirectOp, redirectReq(wholeZoneArgs()))
	if resp.Status != "adapter_unconfigured" || code != http.StatusServiceUnavailable {
		t.Errorf("unconfigured apply = %s (%d), want adapter_unconfigured with 503", resp.Status, code)
	}
}

func TestRedirectOperationsAreWired(t *testing.T) {
	var h *Handler
	if _, ok := h.cloudflareDryRunDispatch(context.Background(), "redirect-apply", redirectOp, redirectReq(nil)); !ok {
		t.Error("redirect-apply is not dispatched on the dry-run path")
	}
	if _, _, ok := h.cloudflareApplyDispatch(context.Background(), "redirect-apply", redirectOp, redirectReq(nil)); !ok {
		t.Error("redirect-apply is not dispatched on the apply path")
	}
	if !isReadOnlyOperatorAction("providers", "cloudflare", "redirects") {
		t.Error("redirects is not registered as a read-only provider action")
	}
	if isReadOnlyOperatorAction("providers", "cloudflare", "redirect-apply") {
		t.Error("redirect-apply must not be registered as read-only")
	}
	advertised := map[string]bool{}
	for _, capability := range providerCapabilities {
		if capability.Name == "cloudflare" {
			for _, action := range capability.Actions {
				advertised[action] = true
			}
		}
	}
	if !advertised["redirects"] || !advertised["redirect-apply"] {
		t.Errorf("the cloudflare capability must advertise both redirect operations, got %v", advertised)
	}
}

// TestRedirectsReadListsBothMechanisms: the inventory has to show a redirect
// whichever way it was made, and say so when one of the two lists could not be
// read instead of showing it as empty.
func TestRedirectsReadListsBothMechanisms(t *testing.T) {
	existing := cloudflareRedirectDesiredRule(cloudflareRedirectIntentFromRequest(redirectReq(map[string]string{
		"target": "old.alias.example", "to": "https://canonical.example",
	})))
	existing.ID = "r1"
	fake := &fakeRedirectZone{
		ruleset: &cloudflare.RedirectRuleset{ID: "rs1", Rules: []cloudflare.RedirectRule{existing}},
		pageRulesJSON: `[{"id":"pr1","status":"active","priority":1,
		  "targets":[{"target":"url","constraint":{"operator":"matches","value":"*alias.example/*"}}],
		  "actions":[{"id":"forwarding_url","value":{"url":"https://canonical.example/$2","status_code":301}}]}]`,
	}
	h := newRedirectTestHandler(t, fake)
	req := redirectReq(map[string]string{"target": "www.alias.example"})

	resp := h.handleCloudflareRedirectsRead(context.Background(), "cloudflare", "redirects", "providers.cloudflare.redirects", req)
	data, ok := resp.Data.(gin.H)
	if !ok {
		t.Fatalf("read = %s: %s", resp.Status, resp.Summary)
	}
	if data["zone"] != "alias.example" || data["redirectRuleCount"] != 1 || data["forwardingPageRuleCount"] != 1 {
		t.Fatalf("read data = %v, want one rule of each kind in zone alias.example", data)
	}

	fake.pageRulesError = true
	resp = h.handleCloudflareRedirectsRead(context.Background(), "cloudflare", "redirects", "providers.cloudflare.redirects", req)
	data = resp.Data.(gin.H)
	if _, listed := data["forwardingPageRules"]; listed {
		t.Fatal("unreadable Page Rules were listed as if they had been read")
	}
	if data["forwardingPageRulesUnreadable"] == nil || data["redirectRuleCount"] != 1 {
		t.Fatalf("read data = %v, want the Redirect Rules plus an explicit unreadable marker", data)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("a read wrote to the provider: %v", fake.writes)
	}
}
