package api

import (
	"strings"
	"testing"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

func redirectReq(args map[string]string) operatorOperationRequest {
	return operatorOperationRequest{Args: args}
}

func mustRedirectIntent(t *testing.T, args map[string]string) cloudflareRedirectIntent {
	t.Helper()
	intent := cloudflareRedirectIntentFromRequest(redirectReq(args))
	if intent.ParseError != "" {
		t.Fatalf("intent for %v was refused: %s", args, intent.ParseError)
	}
	return intent
}

// liveRule is a rule as the API returns it: the desired rule for args, with an
// id and a position.
func liveRule(t *testing.T, id string, position int, args map[string]string) cloudflare.RedirectRule {
	t.Helper()
	rule := cloudflareRedirectDesiredRule(mustRedirectIntent(t, args))
	rule.ID = id
	rule.Position = position
	return rule
}

func TestRedirectIntentDefaultsCarryPathAndQuery(t *testing.T) {
	intent := mustRedirectIntent(t, map[string]string{
		"target": "Old.Example.com.",
		"to":     "https://New.Example.com/",
	})
	if intent.Host != "old.example.com" {
		t.Errorf("host = %q, want it lowercased without the trailing dot", intent.Host)
	}
	if intent.To != "https://new.example.com" {
		t.Errorf("to = %q, want the origin without a trailing slash", intent.To)
	}
	// A redirect that drops the query looks right in a browser and breaks
	// every deep link. Carrying both over is the default; dropping is a choice.
	if intent.StatusCode != 301 || !intent.PreservePath || !intent.PreserveQuery {
		t.Errorf("defaults = %d path=%v query=%v, want 301 with path and query preserved",
			intent.StatusCode, intent.PreservePath, intent.PreserveQuery)
	}
	if intent.IncludeSubdomains || intent.Replace {
		t.Error("include_subdomains and replace must default to false")
	}
}

// TestRedirectIntentRefusesWhatCouldEscapeTheExpression: host and destination
// are written inside a quoted string of a rule expression. Anything that could
// end that string is refused, never escaped.
func TestRedirectIntentRefusesWhatCouldEscapeTheExpression(t *testing.T) {
	cases := map[string]map[string]string{
		"wildcard host":         {"target": "*.example.com", "to": "https://new.example.com"},
		"host with scheme":      {"target": "https://old.example.com", "to": "https://new.example.com"},
		"host with path":        {"target": "old.example.com/x", "to": "https://new.example.com"},
		"host with quote":       {"target": `old.example.com" or true`, "to": "https://new.example.com"},
		"single label host":     {"target": "localhost", "to": "https://new.example.com"},
		"missing destination":   {"target": "old.example.com"},
		"destination no scheme": {"target": "old.example.com", "to": "new.example.com"},
		"destination ftp":       {"target": "old.example.com", "to": "ftp://new.example.com"},
		"destination quote":     {"target": "old.example.com", "to": `https://new.example.com/"`},
		"destination backslash": {"target": "old.example.com", "to": `https://new.example.com/\x`},
		"destination query":     {"target": "old.example.com", "to": "https://new.example.com/?a=b"},
		"destination fragment":  {"target": "old.example.com", "to": "https://new.example.com/#x"},
		"destination userinfo":  {"target": "old.example.com", "to": "https://user@new.example.com"},
		"status 308":            {"target": "old.example.com", "to": "https://new.example.com", "status": "308"},
		"status text":           {"target": "old.example.com", "to": "https://new.example.com", "status": "permanent"},
		"truthy replace":        {"target": "old.example.com", "to": "https://new.example.com", "replace": "yes"},
		"truthy subdomains":     {"target": "old.example.com", "to": "https://new.example.com", "include_subdomains": "1"},
	}
	for name, args := range cases {
		if intent := cloudflareRedirectIntentFromRequest(redirectReq(args)); intent.ParseError == "" {
			t.Errorf("%s: %v must be refused", name, args)
		}
	}
}

func TestRedirectIntentRefusesALoop(t *testing.T) {
	loops := []map[string]string{
		{"target": "old.example.com", "to": "https://old.example.com/landing"},
		{"target": "example.com", "to": "https://www.example.com", "include_subdomains": "true"},
	}
	for _, args := range loops {
		if intent := cloudflareRedirectIntentFromRequest(redirectReq(args)); !strings.Contains(intent.ParseError, "loop") {
			t.Errorf("%v must be refused as a loop, got %q", args, intent.ParseError)
		}
	}
	// The apex sending to its own www is not a loop when subdomains are not
	// part of the match.
	mustRedirectIntent(t, map[string]string{"target": "example.com", "to": "https://www.example.com"})
}

func TestRedirectDesiredRuleShapes(t *testing.T) {
	oneHost := cloudflareRedirectDesiredRule(mustRedirectIntent(t, map[string]string{
		"target": "old.example.com", "to": "https://new.example.com",
	}))
	if oneHost.Expression != `(http.host eq "old.example.com")` {
		t.Errorf("single-host expression = %s", oneHost.Expression)
	}
	from := oneHost.ActionParameters.FromValue
	if from.TargetURL.Expression != `concat("https://new.example.com", http.request.uri.path)` || from.TargetURL.Value != "" {
		t.Errorf("path-preserving target = %+v", from.TargetURL)
	}
	if !from.PreserveQueryString || from.StatusCode != 301 || !oneHost.Enabled || oneHost.Action != "redirect" {
		t.Errorf("rule = %+v", oneHost)
	}

	zone := cloudflareRedirectDesiredRule(mustRedirectIntent(t, map[string]string{
		"target": "alias.example", "to": "https://canonical.example/base", "include_subdomains": "true",
		"preserve_path": "false", "preserve_query": "false", "status": "302",
	}))
	if zone.Expression != `(http.host eq "alias.example" or ends_with(http.host, ".alias.example"))` {
		t.Errorf("whole-zone expression = %s", zone.Expression)
	}
	from = zone.ActionParameters.FromValue
	if from.TargetURL.Value != "https://canonical.example/base/" || from.TargetURL.Expression != "" {
		t.Errorf("fixed target = %+v, want a value and no expression", from.TargetURL)
	}
	if from.PreserveQueryString || from.StatusCode != 302 {
		t.Errorf("from_value = %+v", from)
	}
}

func TestPlanRedirectCreatesOnAnEmptyZone(t *testing.T) {
	intent := mustRedirectIntent(t, map[string]string{"target": "old.example.com", "to": "https://new.example.com"})
	plan := planCloudflareRedirectRules(intent, nil, nil)
	if plan.Mutation != "create" || plan.Position != 1 || len(plan.Warnings) != 0 {
		t.Fatalf("plan = %+v, want a create at position 1 with nothing to warn about", plan)
	}
}

// TestPlanRedirectIsIdempotent: applying the same redirect twice must change
// nothing the second time, including when the API returns the expression with
// different spacing than it was sent with.
func TestPlanRedirectIsIdempotent(t *testing.T) {
	args := map[string]string{"target": "old.example.com", "to": "https://new.example.com"}
	live := liveRule(t, "r1", 1, args)
	live.Expression = "(http.host  eq \"old.example.com\")\n"

	plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{live}, nil)
	if plan.Mutation != "noop" || plan.ServedBy != "redirect_rule" || plan.Match == nil || plan.Match.ID != "r1" {
		t.Fatalf("plan = %+v, want a noop served by rule r1", plan)
	}
}

// TestPlanRedirectNeverOverwritesWithoutReplace is the enclii#536 lesson
// applied before it bites: a different redirect at the same source is refused,
// and the refusal names what an overwrite would destroy.
func TestPlanRedirectNeverOverwritesWithoutReplace(t *testing.T) {
	live := liveRule(t, "r1", 3, map[string]string{"target": "old.example.com", "to": "https://first.example.com"})
	args := map[string]string{"target": "old.example.com", "to": "https://second.example.com"}

	plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{live}, nil)
	if plan.Mutation != "refuse" || plan.Refusal != "replace_required" {
		t.Fatalf("plan = %+v, want a replace_required refusal", plan)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "https://first.example.com") {
		t.Fatalf("the refusal must name the destination it would destroy, got %v", plan.Warnings)
	}

	args["replace"] = "true"
	plan = planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{live}, nil)
	if plan.Mutation != "update" || plan.Desired.ID != "r1" || plan.Position != 3 {
		t.Fatalf("plan = %+v, want an in-place update of r1 at its own position 3", plan)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "OVERWRITTEN") {
		t.Fatalf("a replace must say what it overwrites, got %v", plan.Warnings)
	}
}

// TestPlanRedirectTreatsAHandMadeRuleAsAClaimant: a rule for the apex only
// does not have this operation's whole-zone expression, but it does answer for
// the host. Adding a second rule beside it would leave two rules for one host,
// so the plan refuses. Its expression is the other form this operation writes,
// so with replace it is widened in place.
func TestPlanRedirectTreatsAHandMadeRuleAsAClaimant(t *testing.T) {
	handMade := liveRule(t, "hand", 1, map[string]string{"target": "alias.example", "to": "https://canonical.example"})
	handMade.Description = "made by hand"
	args := map[string]string{"target": "alias.example", "to": "https://canonical.example", "include_subdomains": "true"}

	plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{handMade}, nil)
	if plan.Mutation != "refuse" || plan.Refusal != "replace_required" || plan.Match == nil || plan.Match.ID != "hand" {
		t.Fatalf("plan = %+v, want a refusal that points at the hand-made rule", plan)
	}

	args["replace"] = "true"
	plan = planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{handMade}, nil)
	if plan.Mutation != "update" || plan.Desired.ID != "hand" || !strings.Contains(plan.Desired.Expression, "ends_with") {
		t.Fatalf("plan = %+v, want the hand-made rule widened in place", plan)
	}
}

func TestPlanRedirectWillNotChooseBetweenSeveralClaimants(t *testing.T) {
	first := liveRule(t, "a", 1, map[string]string{"target": "alias.example", "to": "https://one.example"})
	second := liveRule(t, "b", 2, map[string]string{"target": "www.alias.example", "to": "https://two.example"})
	second.Expression = `(ends_with(http.host, ".alias.example"))`
	args := map[string]string{"target": "alias.example", "to": "https://canonical.example", "include_subdomains": "true", "replace": "true"}

	plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{first, second}, nil)
	if plan.Mutation != "refuse" || plan.Refusal != "ambiguous_existing_rules" || len(plan.Claimants) != 2 {
		t.Fatalf("plan = %+v, want an ambiguous_existing_rules refusal naming both, even with replace", plan)
	}
}

func TestPlanRedirectAppendsBehindUnrelatedRules(t *testing.T) {
	other := liveRule(t, "x", 1, map[string]string{"target": "unrelated.example.com", "to": "https://elsewhere.example"})
	args := map[string]string{"target": "old.example.com", "to": "https://new.example.com"}

	plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{other}, nil)
	if plan.Mutation != "create" || plan.Position != 2 {
		t.Fatalf("plan = %+v, want a create at position 2", plan)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "position 2") {
		t.Fatalf("a rule that joins an ordered list must say where it lands, got %v", plan.Warnings)
	}
}

// TestPlanRedirectRefusesARuleThatCouldNeverAnswer: a whole-zone rule already
// matches every name under the zone and sits first. A rule appended for one of
// those names would be stored, reported as a success, and never answer.
func TestPlanRedirectRefusesARuleThatCouldNeverAnswer(t *testing.T) {
	wholeZone := liveRule(t, "zone", 1, map[string]string{
		"target": "example.com", "to": "https://canonical.example", "include_subdomains": "true",
	})
	args := map[string]string{"target": "docs.old.example.com", "to": "https://docs.example.net"}

	plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{wholeZone}, nil)
	if plan.Mutation != "refuse" || plan.Refusal != "shadowed_by_existing_rule" || plan.Match == nil || plan.Match.ID != "zone" {
		t.Fatalf("plan = %+v, want a shadowed_by_existing_rule refusal pointing at the whole-zone rule", plan)
	}

	// A disabled rule answers nothing, so it shadows nothing.
	wholeZone.Enabled = false
	if plan = planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{wholeZone}, nil); plan.Mutation != "create" {
		t.Fatalf("plan = %+v, want a create behind a disabled rule", plan)
	}

	// A sibling zone's rule is unrelated.
	sibling := liveRule(t, "sib", 1, map[string]string{
		"target": "other.com", "to": "https://canonical.example", "include_subdomains": "true",
	})
	if plan = planCloudflareRedirectRules(mustRedirectIntent(t, args), []cloudflare.RedirectRule{sibling}, nil); plan.Mutation != "create" {
		t.Fatalf("plan = %+v, want a create next to an unrelated zone's rule", plan)
	}
}

func aliasPageRule(pattern, forwardTo string, status int) cloudflare.PageRuleForward {
	return cloudflare.PageRuleForward{ID: "pr1", Pattern: pattern, ForwardTo: forwardTo, StatusCode: status, Status: "active", Priority: 1}
}

// TestPlanRedirectDoesNotDuplicateAPageRule: a zone whose Page Rule already
// does this exact job is reported as served. Adding a Redirect Rule on top of
// it would leave two declarations of one redirect, and the next person to
// change one of them would not know about the other.
func TestPlanRedirectDoesNotDuplicateAPageRule(t *testing.T) {
	pageRules := []cloudflare.PageRuleForward{aliasPageRule("*alias.example/*", "https://canonical.example/$2", 301)}
	args := map[string]string{"target": "alias.example", "to": "https://canonical.example", "include_subdomains": "true"}

	plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), nil, pageRules)
	if plan.Mutation != "noop" || plan.ServedBy != "page_rule" || plan.PageRule == nil || plan.PageRule.ID != "pr1" {
		t.Fatalf("plan = %+v, want a noop served by the Page Rule", plan)
	}

	// A destination with a path prefix is the same job too.
	pageRules = []cloudflare.PageRuleForward{aliasPageRule("*alias.example/*", "https://code.example/org/$2", 301)}
	args["to"] = "https://code.example/org"
	if plan = planCloudflareRedirectRules(mustRedirectIntent(t, args), nil, pageRules); plan.Mutation != "noop" {
		t.Fatalf("plan = %+v, want a noop for a Page Rule with a path prefix", plan)
	}
}

// TestPlanRedirectIsBlockedByAPageRuleThatGoesElsewhere: Redirect Rules are
// evaluated before Page Rules, so creating one here would silently take the
// host away from the Page Rule. That is a behaviour change nobody asked for in
// those words, so it is refused.
func TestPlanRedirectIsBlockedByAPageRuleThatGoesElsewhere(t *testing.T) {
	args := map[string]string{"target": "alias.example", "to": "https://canonical.example"}
	for name, pageRule := range map[string]cloudflare.PageRuleForward{
		"other destination": aliasPageRule("*alias.example/*", "https://somewhere-else.example/$2", 301),
		"other status":      aliasPageRule("*alias.example/*", "https://canonical.example/$2", 302),
		"drops the path":    aliasPageRule("alias.example/*", "https://canonical.example/", 301),
	} {
		plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), nil, []cloudflare.PageRuleForward{pageRule})
		if plan.Mutation != "refuse" || plan.Refusal != "blocked_by_page_rule" || plan.PageRule == nil {
			t.Errorf("%s: plan = %+v, want a blocked_by_page_rule refusal", name, plan)
		}
	}
}

func TestPlanRedirectIgnoresPageRulesThatDoNotServeTheHost(t *testing.T) {
	args := map[string]string{"target": "alias.example", "to": "https://canonical.example"}
	disabled := aliasPageRule("*alias.example/*", "https://somewhere-else.example/$2", 301)
	disabled.Status = "disabled"
	for name, pageRule := range map[string]cloudflare.PageRuleForward{
		"disabled":       disabled,
		"another host":   aliasPageRule("other.example/*", "https://somewhere-else.example/$2", 301),
		"subdomain only": aliasPageRule("www.alias.example/*", "https://somewhere-else.example/$2", 301),
	} {
		plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), nil, []cloudflare.PageRuleForward{pageRule})
		if plan.Mutation != "create" {
			t.Errorf("%s: plan = %+v, want a create", name, plan)
		}
	}
}

// TestPlanRedirectFillsTheGapAPageRuleLeaves: a Page Rule on the apex alone
// does the same job for the apex and nothing for www. Asking for the whole
// zone is then real work, and it does not change where the apex goes.
func TestPlanRedirectFillsTheGapAPageRuleLeaves(t *testing.T) {
	pageRules := []cloudflare.PageRuleForward{aliasPageRule("alias.example/*", "https://canonical.example/$1", 301)}
	args := map[string]string{"target": "alias.example", "to": "https://canonical.example", "include_subdomains": "true"}

	plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), nil, pageRules)
	if plan.Mutation != "create" || plan.PageRule == nil {
		t.Fatalf("plan = %+v, want a create that still reports the Page Rule", plan)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "destination does not change") {
		t.Fatalf("warnings = %v, want the overlap explained", plan.Warnings)
	}
}

// TestPlanRedirectSeesAPageRuleForOneNamedSubdomain: a whole-zone redirect
// would also answer for www. A Page Rule that sends www somewhere else is
// therefore in the way, although its pattern has no wildcard.
func TestPlanRedirectSeesAPageRuleForOneNamedSubdomain(t *testing.T) {
	pageRules := []cloudflare.PageRuleForward{aliasPageRule("www.alias.example/*", "https://somewhere-else.example/$1", 301)}
	args := map[string]string{"target": "alias.example", "to": "https://canonical.example", "include_subdomains": "true"}

	plan := planCloudflareRedirectRules(mustRedirectIntent(t, args), nil, pageRules)
	if plan.Mutation != "refuse" || plan.Refusal != "blocked_by_page_rule" {
		t.Fatalf("plan = %+v, want a blocked_by_page_rule refusal", plan)
	}
}

func TestRedirectPageRuleCoverage(t *testing.T) {
	cases := []struct {
		pattern                     string
		host, allSubdomains, anySub bool
	}{
		{"*alias.example/*", true, true, true},
		{"alias.example/*", true, false, false},
		{"*.alias.example/*", false, true, true},
		{"www.alias.example/*", false, false, true},
		{"https://alias.example/*", true, false, false},
		{"*://*alias.example/*", true, true, true},
		{"other.example/*", false, false, false},
		{"notalias.example/*", false, false, false},
		{"", false, false, false},
	}
	for _, tc := range cases {
		host, all, some := cloudflareRedirectPageRuleCoverage(cloudflare.PageRuleForward{Pattern: tc.pattern}, "alias.example")
		if host != tc.host || all != tc.allSubdomains || some != tc.anySub {
			t.Errorf("pattern %q: host=%v all=%v any=%v, want host=%v all=%v any=%v",
				tc.pattern, host, all, some, tc.host, tc.allSubdomains, tc.anySub)
		}
	}
}
