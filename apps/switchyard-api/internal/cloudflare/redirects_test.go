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

// TestCreateRedirectRuleOnAZoneWithoutRulesCreatesThePhaseRuleset: with no
// ruleset there is no id to add a rule to, so the first rule is written by
// creating the phase ruleset with that one rule in it. The create is a POST to
// the zone's rulesets, which the provider refuses when a ruleset for the phase
// exists; a PUT of the entrypoint would replace one.
func TestCreateRedirectRuleOnAZoneWithoutRulesCreatesThePhaseRuleset(t *testing.T) {
	var requests []string
	var gotBody map[string]json.RawMessage
	rule := redirectRuleFixture("", "old.example.com", "https://new.example.com")

	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		stored := rule
		stored.ID = "new1"
		writeJSON(t, w, http.StatusOK, APIResponse[RedirectRuleset]{
			Success: true,
			Result:  RedirectRuleset{ID: "rs1", Phase: RedirectPhase, Rules: []RedirectRule{stored}},
		})
	})
	defer done()

	created, err := client.CreateRedirectRule(context.Background(), "zone123", nil, rule)
	if err != nil {
		t.Fatalf("CreateRedirectRule() error = %v", err)
	}
	if len(requests) != 1 || requests[0] != "POST /zones/zone123/rulesets" {
		t.Fatalf("requests = %v, want exactly one POST /zones/zone123/rulesets", requests)
	}
	for field, want := range map[string]string{"kind": `"zone"`, "phase": `"http_request_dynamic_redirect"`, "name": `"default"`} {
		if got := string(gotBody[field]); got != want {
			t.Errorf("body %s = %s, want %s", field, got, want)
		}
	}
	var rules []map[string]json.RawMessage
	if err := json.Unmarshal(gotBody["rules"], &rules); err != nil || len(rules) != 1 {
		t.Fatalf("the create must carry exactly the one new rule, got %s (%v)", gotBody["rules"], err)
	}
	if string(rules[0]["expression"]) != `"(http.host eq \"old.example.com\")"` {
		t.Errorf("rule expression = %s", rules[0]["expression"])
	}
	if _, sentPosition := rules[0]["position"]; sentPosition {
		t.Error("the rule payload must not carry the client-side position")
	}
	if created.ID != "new1" || created.Position != 1 {
		t.Errorf("created = %+v, want the rule Cloudflare stored, at position 1", created)
	}
}

// TestCreateRedirectRuleExplainsARefusedCreateByReadingAgain: a refused
// create can mean a ruleset was made since the read, or something else (an
// expression the provider does not accept). The status does not say which, so
// the client reads the entrypoint again and answers from what it finds. It
// never falls back to a write that would replace the list.
func TestCreateRedirectRuleExplainsARefusedCreateByReadingAgain(t *testing.T) {
	const entrypoint = "/zones/zone123/rulesets/phases/http_request_dynamic_redirect/entrypoint"
	for _, tc := range []struct {
		name         string
		createStatus int
		reread       int // status of the second read of the entrypoint
		wantExists   bool
		wantInError  []string
	}{
		{"ruleset now present after a 400", http.StatusBadRequest, http.StatusOK, true,
			[]string{"read the zone's redirects again"}},
		{"ruleset now present after a 409", http.StatusConflict, http.StatusOK, true,
			[]string{"read the zone's redirects again"}},
		{"ruleset still absent", http.StatusBadRequest, http.StatusNotFound, false,
			[]string{"expression not supported", "still has no redirect ruleset"}},
		{"second read fails", http.StatusBadRequest, http.StatusInternalServerError, false,
			[]string{"expression not supported", "reading the zone's redirect ruleset again", "internal error"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []string
			client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				requests = append(requests, r.Method+" "+r.URL.Path)
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/zones/zone123/rulesets":
					writeJSON(t, w, tc.createStatus, APIResponse[any]{
						Errors: []APIError{{Code: 20021, Message: "expression not supported"}},
					})
				case r.Method == http.MethodGet && r.URL.Path == entrypoint && tc.reread == http.StatusOK:
					writeJSON(t, w, http.StatusOK, APIResponse[RedirectRuleset]{Success: true, Result: RedirectRuleset{
						ID: "rs-new", Rules: []RedirectRule{redirectRuleFixture("other", "other.example.com", "https://x.example")},
					}})
				case r.Method == http.MethodGet && r.URL.Path == entrypoint && tc.reread == http.StatusNotFound:
					writeJSON(t, w, http.StatusNotFound, APIResponse[any]{
						Errors: []APIError{{Code: 10003, Message: "could not find entrypoint ruleset"}},
					})
				case r.Method == http.MethodGet && r.URL.Path == entrypoint:
					writeJSON(t, w, tc.reread, APIResponse[any]{
						Errors: []APIError{{Code: 1000, Message: "internal error"}},
					})
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					writeJSON(t, w, http.StatusNotImplemented, APIResponse[any]{})
				}
			})
			defer done()

			created, err := client.CreateRedirectRule(context.Background(), "zone123",
				nil, redirectRuleFixture("", "old.example.com", "https://new.example.com"))
			if err == nil {
				t.Fatalf("a refused create must be an error, got %+v", created)
			}
			if got := errors.Is(err, ErrRedirectRulesetExists); got != tc.wantExists {
				t.Fatalf("errors.Is(err, ErrRedirectRulesetExists) = %v, want %v: %v", got, tc.wantExists, err)
			}
			var apiErr *APIError
			if !tc.wantExists && (!errors.As(err, &apiErr) || apiErr.HTTPStatus != tc.createStatus) {
				t.Fatalf("the provider's refusal must stay mappable as an APIError, got %v", err)
			}
			for _, want := range tc.wantInError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not state %q", err.Error(), want)
				}
			}
			want := []string{"POST /zones/zone123/rulesets", "GET " + entrypoint}
			if strings.Join(requests, ",") != strings.Join(want, ",") {
				t.Fatalf("requests = %v, want the refused create and one read, nothing else", requests)
			}
		})
	}
}

// TestCreateRedirectRuleReportsOtherCreateFailuresAsThemselves: a permission
// or server error is not dressed up as "the ruleset exists".
func TestCreateRedirectRuleReportsOtherCreateFailuresAsThemselves(t *testing.T) {
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			t.Errorf("unexpected PUT %s", r.URL.Path)
		}
		writeJSON(t, w, http.StatusForbidden, APIResponse[any]{
			Success: false,
			Errors:  []APIError{{Code: 10000, Message: "Authentication error"}},
		})
	})
	defer done()
	_, err := client.CreateRedirectRule(context.Background(), "zone123",
		nil, redirectRuleFixture("", "old.example.com", "https://new.example.com"))
	if err == nil || errors.Is(err, ErrRedirectRulesetExists) {
		t.Fatalf("err = %v, want a plain create failure", err)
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

// TestListDNSRecordsForZoneRefusesAnUndecidableListing: the redirect plan
// lists the names a rule would capture from this listing, so a full page with
// no pagination metadata is an error, never a complete zone.
func TestListDNSRecordsForZoneRefusesAnUndecidableListing(t *testing.T) {
	page := make([]DNSRecord, 100)
	for i := range page {
		page[i] = DNSRecord{ID: "r", Name: "a.example.com", Type: "A", Content: "192.0.2.1"}
	}
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, APIResponse[[]DNSRecord]{Success: true, Result: page})
	})
	defer done()
	if records, err := client.ListDNSRecordsForZone(context.Background(), "zone123"); err == nil {
		t.Fatalf("a full page with no result_info must be an error, got %d records", len(records))
	}

	short, doneShort := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, APIResponse[[]DNSRecord]{Success: true, Result: page[:3]})
	})
	defer doneShort()
	records, err := short.ListDNSRecordsForZone(context.Background(), "zone123")
	if err != nil || len(records) != 3 {
		t.Fatalf("a short page is a complete listing, got %d records, err %v", len(records), err)
	}
}
