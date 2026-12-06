package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func redirectRuleFixture(id, host, to string) RedirectRule {
	return RedirectRule{
		ID:         id,
		Expression: `(http.host eq "` + host + `")`,
		Action:     "redirect",
		ActionParameters: &RedirectActionParameters{FromValue: &RedirectFromValue{
			StatusCode:          301,
			TargetURL:           RedirectTargetURL{Expression: `concat("` + to + `", http.request.uri.path)`},
			PreserveQueryString: true,
		}},
		Enabled: true,
	}
}

// TestGetRedirectRulesetTreatsMissingEntrypointAsNoRules pins the one case
// where an HTTP error is an answer.
//
// A zone that has never had a Redirect Rule has no entrypoint ruleset, and the
// API says so with a 404. Returning that as an error would make the first
// redirect on every zone impossible to plan: the caller would see an
// unreadable zone where there is simply an empty one.
func TestGetRedirectRulesetTreatsMissingEntrypointAsNoRules(t *testing.T) {
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusNotFound, APIResponse[any]{
			Success: false,
			Errors:  []APIError{{Code: 10003, Message: "could not find entrypoint ruleset in the \"http_request_dynamic_redirect\" phase"}},
		})
	})
	defer done()

	ruleset, err := client.GetRedirectRuleset(context.Background(), "zone123")
	if err != nil {
		t.Fatalf("a missing entrypoint must read as no rules, got error %v", err)
	}
	if ruleset != nil {
		t.Fatalf("a missing entrypoint must return a nil ruleset, got %+v", ruleset)
	}
}

// TestGetRedirectRulesetDoesNotSwallowOtherErrors guards the other direction.
// An unreadable zone must never read as an empty one: a plan made from "no
// rules" on the back of a permission error would add a rule blind.
func TestGetRedirectRulesetDoesNotSwallowOtherErrors(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			writeJSON(t, w, status, APIResponse[any]{
				Success: false,
				Errors:  []APIError{{Code: 10000, Message: "Authentication error"}},
			})
		})
		ruleset, err := client.GetRedirectRuleset(context.Background(), "zone123")
		done()
		if err == nil {
			t.Fatalf("HTTP %d must be an error, got ruleset %+v", status, ruleset)
		}
	}
}

func TestGetRedirectRulesetNumbersRulesInListOrder(t *testing.T) {
	var gotPath string
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		writeJSON(t, w, http.StatusOK, APIResponse[RedirectRuleset]{
			Success: true,
			Result: RedirectRuleset{ID: "rs1", Phase: RedirectPhase, Rules: []RedirectRule{
				redirectRuleFixture("a", "one.example.com", "https://a.example"),
				redirectRuleFixture("b", "two.example.com", "https://b.example"),
			}},
		})
	})
	defer done()

	ruleset, err := client.GetRedirectRuleset(context.Background(), "zone123")
	if err != nil {
		t.Fatalf("GetRedirectRuleset() error = %v", err)
	}
	if want := "/zones/zone123/rulesets/phases/http_request_dynamic_redirect/entrypoint"; gotPath != want {
		t.Errorf("path = %s, want %s", gotPath, want)
	}
	if len(ruleset.Rules) != 2 || ruleset.Rules[0].Position != 1 || ruleset.Rules[1].Position != 2 {
		t.Fatalf("rules must be numbered from 1 in list order, got %+v", ruleset.Rules)
	}
}

// TestCreateRedirectRuleOnAZoneWithoutRulesCreatesTheEntrypoint: with no
// entrypoint there is no ruleset id to add a rule to, so the first rule is
// written by creating the entrypoint with that one rule in it.
func TestCreateRedirectRuleOnAZoneWithoutRulesCreatesTheEntrypoint(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]json.RawMessage
	rule := redirectRuleFixture("", "old.example.com", "https://new.example.com")

	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		stored := rule
		stored.ID = "new1"
		writeJSON(t, w, http.StatusOK, APIResponse[RedirectRuleset]{
			Success: true,
			Result:  RedirectRuleset{ID: "rs1", Rules: []RedirectRule{stored}},
		})
	})
	defer done()

	created, err := client.CreateRedirectRule(context.Background(), "zone123", nil, rule)
	if err != nil {
		t.Fatalf("CreateRedirectRule() error = %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/zones/zone123/rulesets/phases/http_request_dynamic_redirect/entrypoint" {
		t.Errorf("request = %s %s, want PUT on the phase entrypoint", gotMethod, gotPath)
	}
	if _, ok := gotBody["rules"]; !ok {
		t.Errorf("the entrypoint body must carry a rules list, got keys %v", gotBody)
	}
	if created.ID != "new1" || created.Position != 1 {
		t.Errorf("created = %+v, want the rule Cloudflare stored, at position 1", created)
	}
}

// TestCreateRedirectRuleAppendsWithoutRewritingTheList pins the endpoint.
//
// The entrypoint also accepts a PUT of the whole list, and that is the obvious
// way to add a rule. It is also a write of every other rule in the zone: a
// rule made by hand a second before would be erased. Adding one rule must use
// the single-rule endpoint, which leaves the rest of the list alone.
func TestCreateRedirectRuleAppendsWithoutRewritingTheList(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]json.RawMessage
	existing := redirectRuleFixture("a", "one.example.com", "https://a.example")
	rule := redirectRuleFixture("", "old.example.com", "https://new.example.com")

	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		stored := rule
		stored.ID = "new1"
		writeJSON(t, w, http.StatusOK, APIResponse[RedirectRuleset]{
			Success: true,
			Result:  RedirectRuleset{ID: "rs1", Rules: []RedirectRule{existing, stored}},
		})
	})
	defer done()

	ruleset := &RedirectRuleset{ID: "rs1", Rules: []RedirectRule{existing}}
	created, err := client.CreateRedirectRule(context.Background(), "zone123", ruleset, rule)
	if err != nil {
		t.Fatalf("CreateRedirectRule() error = %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/zones/zone123/rulesets/rs1/rules" {
		t.Errorf("request = %s %s, want POST /zones/zone123/rulesets/rs1/rules", gotMethod, gotPath)
	}
	if _, ok := gotBody["rules"]; ok {
		t.Error("the body carried a rules list: adding one rule must not send the whole list")
	}
	if _, ok := gotBody["position"]; ok {
		t.Error("the body carried this client's position annotation, which is not an API field")
	}
	if created.ID != "new1" || created.Position != 2 {
		t.Errorf("created = %+v, want the appended rule at position 2", created)
	}
}

func TestUpdateRedirectRuleTargetsTheOneRule(t *testing.T) {
	var gotMethod, gotPath string
	first := redirectRuleFixture("a", "one.example.com", "https://a.example")
	rule := redirectRuleFixture("b", "old.example.com", "https://new.example.com")

	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		writeJSON(t, w, http.StatusOK, APIResponse[RedirectRuleset]{
			Success: true,
			Result:  RedirectRuleset{ID: "rs1", Rules: []RedirectRule{first, rule}},
		})
	})
	defer done()

	updated, err := client.UpdateRedirectRule(context.Background(), "zone123", "rs1", rule)
	if err != nil {
		t.Fatalf("UpdateRedirectRule() error = %v", err)
	}
	if gotMethod != http.MethodPatch || gotPath != "/zones/zone123/rulesets/rs1/rules/b" {
		t.Errorf("request = %s %s, want PATCH /zones/zone123/rulesets/rs1/rules/b", gotMethod, gotPath)
	}
	if updated.ID != "b" || updated.Position != 2 {
		t.Errorf("updated = %+v, want rule b at its own position 2", updated)
	}

	if _, err := client.UpdateRedirectRule(context.Background(), "zone123", "rs1", RedirectRule{}); err == nil {
		t.Error("an update without a rule id must be refused before any request")
	}
}

// TestListForwardingPageRulesKeepsOnlyForwards: a Page Rule's action value is
// an object for a forward and a bare string for most other actions. Decoding
// every action as an object fails on the first cache rule in the zone.
func TestListForwardingPageRulesKeepsOnlyForwards(t *testing.T) {
	const body = `{"success":true,"errors":[],"messages":[],"result":[
	  {"id":"pr1","status":"active","priority":2,
	   "targets":[{"target":"url","constraint":{"operator":"matches","value":"*alias.example/*"}}],
	   "actions":[{"id":"forwarding_url","value":{"url":"https://canonical.example/$2","status_code":301}}]},
	  {"id":"pr2","status":"active","priority":1,
	   "targets":[{"target":"url","constraint":{"operator":"matches","value":"alias.example/assets/*"}}],
	   "actions":[{"id":"cache_level","value":"cache_everything"}]},
	  {"id":"pr3","status":"disabled","priority":3,
	   "targets":[{"target":"url","constraint":{"operator":"matches","value":"old.alias.example/*"}}],
	   "actions":[{"id":"forwarding_url","value":{"url":"https://elsewhere.example/","status_code":302}}]}
	]}`
	var gotPath string
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.Copy(w, strings.NewReader(body))
	})
	defer done()

	forwards, err := client.ListForwardingPageRules(context.Background(), "zone123")
	if err != nil {
		t.Fatalf("ListForwardingPageRules() error = %v", err)
	}
	if gotPath != "/zones/zone123/pagerules" {
		t.Errorf("path = %s, want /zones/zone123/pagerules", gotPath)
	}
	if len(forwards) != 2 {
		t.Fatalf("got %d forwarding rules, want 2 (the cache rule is not a redirect): %+v", len(forwards), forwards)
	}
	first := forwards[0]
	if first.ID != "pr1" || first.Pattern != "*alias.example/*" || first.ForwardTo != "https://canonical.example/$2" || first.StatusCode != 301 || !first.Active() {
		t.Errorf("first forward = %+v", first)
	}
	if forwards[1].ID != "pr3" || forwards[1].Active() {
		t.Errorf("a disabled forward must be listed and report itself inactive, got %+v", forwards[1])
	}
}

// TestAPIErrorCarriesTheHTTPStatus: the status is what lets a caller tell
// "not there" from "not allowed" without matching on message text.
func TestAPIErrorCarriesTheHTTPStatus(t *testing.T) {
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusForbidden, APIResponse[any]{
			Success: false,
			Errors:  []APIError{{Code: 10000, Message: "Authentication error"}},
		})
	})
	defer done()

	_, err := client.ListForwardingPageRules(context.Background(), "zone123")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("want an *APIError in the chain, got %v", err)
	}
	if apiErr.HTTPStatus != http.StatusForbidden || apiErr.Code != 10000 {
		t.Errorf("APIError = %+v, want HTTPStatus 403 and Code 10000", apiErr)
	}
	if rendered := apiErr.Error(); strings.Contains(rendered, "403") {
		t.Errorf("the rendered error text must not change, got %q", rendered)
	}
}
