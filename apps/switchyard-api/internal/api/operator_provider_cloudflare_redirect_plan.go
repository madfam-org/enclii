package api

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

// Planning for providers.cloudflare.redirect-apply (enclii#538).
//
// A redirect is an ordered rule, and the first rule that matches a request
// answers it. So the two questions a plan has to settle before anything is
// written are "is something already answering for this host?" and "what would
// a new rule sit behind?". Both are decided here, by one pure function, from
// one read of the zone. The dry-run prints its answer and the apply executes
// the same answer; they cannot drift, which is the property dns-apply lacked
// before enclii#536.
//
// Two things can already be answering:
//
//   - a Redirect Rule in the same list this operation writes to; or
//   - a Page Rule with a Forwarding URL action. Cloudflare evaluates Redirect
//     Rules before Page Rules, so a new Redirect Rule for a host that a Page
//     Rule serves would quietly take the host over. The plan therefore reads
//     Page Rules too and never adds a rule on top of one: the same redirect is
//     reported as already served, a different one is refused.

// cloudflareRedirectIntent is the redirect a caller asked for.
type cloudflareRedirectIntent struct {
	// Host is the source hostname, lowercased.
	Host string
	// IncludeSubdomains extends the match to every name under Host.
	IncludeSubdomains bool
	// To is the destination origin, with an optional path prefix and no
	// trailing slash, for example https://new.example.com.
	To            string
	StatusCode    int
	PreservePath  bool
	PreserveQuery bool
	// Replace permits overwriting an existing Redirect Rule for this host,
	// when that rule is in one of the two forms this operation writes.
	Replace bool
	// AllowLiveRecords permits a rule that captures DNS records which are not
	// placeholders, that is, names that serve something today.
	AllowLiveRecords bool
	// ParseError is set when an argument was refused. The intent is then not
	// safe to plan from.
	ParseError string
	// DestinationProblem is set when the destination is a well-formed URL
	// that this operation still will not redirect to: not https, a port, or
	// an IP literal. It is refused with a fixed reason code, not as a parse
	// error.
	DestinationProblem string
}

var cloudflareRedirectHostPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// cloudflareRedirectIntentFromRequest parses and validates the arguments.
//
// Validation is strict because both the host and the destination end up
// inside a quoted string of a rule expression. A value that could close that
// string is refused here, not escaped later.
func cloudflareRedirectIntentFromRequest(req operatorOperationRequest) cloudflareRedirectIntent {
	intent := cloudflareRedirectIntent{
		Host:          strings.ToLower(strings.TrimSuffix(operationTarget(req), ".")),
		StatusCode:    301,
		PreservePath:  true,
		PreserveQuery: true,
	}

	if intent.Host != "" && !cloudflareRedirectHostPattern.MatchString(intent.Host) {
		intent.ParseError = fmt.Sprintf("target %q is not a hostname: give the host to redirect, without scheme, path or wildcard (use include_subdomains for the names under it)", intent.Host)
		return intent
	}

	for _, flag := range []struct {
		name string
		dst  *bool
	}{
		{"include_subdomains", &intent.IncludeSubdomains},
		{"preserve_path", &intent.PreservePath},
		{"preserve_query", &intent.PreserveQuery},
		{"replace", &intent.Replace},
		{"allow_live_records", &intent.AllowLiveRecords},
	} {
		raw := strings.TrimSpace(req.Args[flag.name])
		if raw == "" {
			continue
		}
		// Only the two literals. A flag that changes what a redirect does, or
		// permits an overwrite, is never inferred from a truthy-looking value.
		switch strings.ToLower(raw) {
		case "true":
			*flag.dst = true
		case "false":
			*flag.dst = false
		default:
			intent.ParseError = fmt.Sprintf("%s must be \"true\" or \"false\", got %q", flag.name, raw)
			return intent
		}
	}

	if raw := strings.TrimSpace(req.Args["status"]); raw != "" {
		code, err := strconv.Atoi(raw)
		if err != nil || (code != 301 && code != 302) {
			intent.ParseError = fmt.Sprintf("status must be 301 or 302, got %q", raw)
			return intent
		}
		intent.StatusCode = code
	}

	to, err := cloudflareRedirectNormalizeDestination(req.Args["to"])
	if err != nil {
		intent.ParseError = err.Error()
		return intent
	}
	intent.To = to
	intent.DestinationProblem = cloudflareRedirectDestinationProblem(to)

	if intent.Host != "" {
		toHost := cloudflareRedirectDestinationHost(to)
		if toHost == intent.Host || (intent.IncludeSubdomains && strings.HasSuffix(toHost, "."+intent.Host)) {
			intent.ParseError = fmt.Sprintf("the destination %s is matched by the redirect itself, so the rule would loop", to)
			return intent
		}
	}
	return intent
}

// cloudflareRedirectNormalizeDestination checks the destination and returns it
// without a trailing slash.
func cloudflareRedirectNormalizeDestination(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("to is required: the URL the host redirects to, for example https://new.example.com")
	}
	if strings.ContainsAny(raw, "\"\\ \t\r\n") {
		return "", fmt.Errorf("to %q contains a quote, a backslash or whitespace", raw)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("to %q is not a URL: %v", raw, err)
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", fmt.Errorf("to %q must start with https:// or http://", raw)
	}
	if parsed.Host == "" || parsed.User != nil {
		return "", fmt.Errorf("to %q must name a host and carry no credentials", raw)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("to %q must not carry a query string or a fragment: the request's own path and query are appended by the rule", raw)
	}
	return parsed.Scheme + "://" + strings.ToLower(parsed.Host) + strings.TrimSuffix(parsed.EscapedPath(), "/"), nil
}

func cloudflareRedirectDestinationHost(to string) string {
	parsed, err := url.Parse(to)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// cloudflareRedirectExpression is the match expression this operation writes
// for host: the host alone, or the host and every name under it. These two
// forms are the only expressions it ever stores, and so the only ones replace
// may overwrite.
func cloudflareRedirectExpression(host string, includeSubdomains bool) string {
	if includeSubdomains {
		return fmt.Sprintf(`(http.host eq "%s" or ends_with(http.host, ".%s"))`, host, host)
	}
	return fmt.Sprintf(`(http.host eq "%s")`, host)
}

// cloudflareRedirectIsManagedExpression reports whether expression is exactly
// one of the two forms cloudflareRedirectExpression writes for host.
func cloudflareRedirectIsManagedExpression(expression, host string) bool {
	return cloudflareRedirectSameExpression(expression, cloudflareRedirectExpression(host, false)) ||
		cloudflareRedirectSameExpression(expression, cloudflareRedirectExpression(host, true))
}

// cloudflareRedirectDesiredRule renders the intent as the rule to store.
func cloudflareRedirectDesiredRule(intent cloudflareRedirectIntent) cloudflare.RedirectRule {
	expression := cloudflareRedirectExpression(intent.Host, intent.IncludeSubdomains)

	target := cloudflare.RedirectTargetURL{Value: intent.To + "/"}
	if intent.PreservePath {
		target = cloudflare.RedirectTargetURL{
			Expression: fmt.Sprintf(`concat("%s", http.request.uri.path)`, intent.To),
		}
	}

	return cloudflare.RedirectRule{
		Description: fmt.Sprintf("Redirect %s to %s (managed by Enclii)", intent.Host, intent.To),
		Expression:  expression,
		Action:      "redirect",
		ActionParameters: &cloudflare.RedirectActionParameters{
			FromValue: &cloudflare.RedirectFromValue{
				StatusCode:          intent.StatusCode,
				TargetURL:           target,
				PreserveQueryString: intent.PreserveQuery,
			},
		},
		Enabled: true,
	}
}

// cloudflareRedirectPlan is the decision for one redirect-apply.
type cloudflareRedirectPlan struct {
	// Mutation is "noop", "create", "update" or "refuse".
	Mutation string
	// Refusal names why a "refuse" plan will not be applied:
	// "declared_service_hostname", "replace_required",
	// "rule_not_managed_by_enclii", "ambiguous_existing_rules",
	// "shadowed_by_existing_rule", "blocked_by_page_rule" or
	// "live_records_captured".
	Refusal string
	// ServedBy says what already answers on a noop: "redirect_rule" or
	// "page_rule".
	ServedBy string
	// Desired is the rule a create or update would store.
	Desired cloudflare.RedirectRule
	// Match is the Redirect Rule the plan found for this host: the identical
	// rule on a noop, the rule an update overwrites, or the rule a refusal is
	// about. nil when there is none.
	Match *cloudflare.RedirectRule
	// Claimants are the existing Redirect Rules that name this host, when a
	// plan had to choose among them or refuse.
	Claimants []cloudflare.RedirectRule
	// PageRule is the Page Rule that already serves this host, or blocks the
	// plan.
	PageRule *cloudflare.PageRuleForward
	// Position is where the rule sits or would land, counted from 1.
	Position int
	// Capture is what the rule's match would take over: hostnames services
	// declare and the zone's address records.
	Capture  cloudflareRedirectCapture
	Warnings []string
}

// planCloudflareRedirect decides what redirect-apply does, from the intent,
// one read of the zone's Redirect Rules and forwarding Page Rules, and what
// the rule would capture.
//
// Rules, in order:
//  0. A hostname an Enclii service declares under the match is refused
//     outright (declared_service_hostname). No flag overrides it.
//  1. A Redirect Rule with the same match expression is this redirect. Same
//     behaviour is a noop. Different behaviour is an update only with replace;
//     without it the plan is refused and names what would be overwritten.
//  2. Any other Redirect Rule that names the host is a claimant. The plan
//     refuses rather than add a second rule for one host. With replace and
//     exactly one claimant, it overwrites that rule in place only when the
//     claimant's expression is the other form this operation writes for the
//     host; any other claimant (several hosts, a path condition, a
//     hand-written subdomain match) is refused as rule_not_managed_by_enclii,
//     which replace does not override.
//     A rule that matches the host through a parent domain's subdomain
//     suffix shadows anything appended after it, so the plan refuses instead
//     of storing a rule that could never answer.
//  3. A forwarding Page Rule that covers the host and does the same job means
//     the redirect already exists: noop. One that covers the host and does
//     something else blocks the plan, because the new rule would win over it.
//  4. Otherwise the rule is appended. Appending never changes what an existing
//     rule answers for, since earlier rules are evaluated first.
//  5. A create or update that captures an address record which is not a
//     placeholder is refused (live_records_captured) unless the intent allows
//     live records.
func planCloudflareRedirect(intent cloudflareRedirectIntent, rules []cloudflare.RedirectRule, pageRules []cloudflare.PageRuleForward, capture cloudflareRedirectCapture) cloudflareRedirectPlan {
	if len(capture.DeclaredHostnames) > 0 {
		plan := cloudflareRedirectPlan{
			Desired:  cloudflareRedirectDesiredRule(intent),
			Mutation: "refuse",
			Refusal:  cloudflareRedirectRefusalDeclaredHostname,
			Capture:  capture,
		}
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(
			"the rule would capture %s, which Enclii services declare. A redirect at the edge would take them off the air; move a service host by changing the service's domains, not with this operation. No flag overrides this refusal.",
			strings.Join(capture.DeclaredHostnames, ", ")))
		return plan
	}

	plan := planCloudflareRedirectRules(intent, rules, pageRules)
	plan.Capture = capture

	live := capture.LiveRecords()
	if len(live) == 0 {
		return plan
	}
	described := make([]string, 0, len(live))
	for _, record := range live {
		described = append(described, fmt.Sprintf("%s %s", record.Name, record.Type))
	}
	writes := plan.Mutation == "create" || plan.Mutation == "update"
	switch {
	case !writes && plan.Mutation != "noop":
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(
			"the rule would also capture %d DNS record(s) that are not placeholders (%s); an apply would need allow_live_records=\"true\"",
			len(live), strings.Join(described, ", ")))
	case writes && !intent.AllowLiveRecords:
		plan.Mutation = "refuse"
		plan.Refusal = cloudflareRedirectRefusalLiveRecords
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(
			"the rule would capture %d DNS record(s) that are not placeholders and may serve something today: %s. Every request for them would be redirected. Pass allow_live_records=\"true\" if that is intended.",
			len(live), strings.Join(described, ", ")))
	case writes:
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(
			"allow_live_records=true: the rule captures %d DNS record(s) that are not placeholders (%s); every request for them will be redirected",
			len(live), strings.Join(described, ", ")))
	}
	return plan
}

// planCloudflareRedirectRules is steps 1 to 4 of planCloudflareRedirect: the
// decision made from the zone's existing rules alone.
func planCloudflareRedirectRules(intent cloudflareRedirectIntent, rules []cloudflare.RedirectRule, pageRules []cloudflare.PageRuleForward) cloudflareRedirectPlan {
	desired := cloudflareRedirectDesiredRule(intent)
	plan := cloudflareRedirectPlan{Desired: desired, Position: len(rules) + 1}

	// 1. The same match expression.
	for i := range rules {
		if !cloudflareRedirectSameExpression(rules[i].Expression, desired.Expression) {
			continue
		}
		match := rules[i]
		plan.Match = &match
		plan.Position = match.Position
		for j, other := range rules {
			if j != i && cloudflareRedirectRuleNamesHost(other, intent.Host) {
				plan.Claimants = append(plan.Claimants, other)
				plan.Warnings = append(plan.Warnings, fmt.Sprintf(
					"the Redirect Rule at position %d also names %s: %s. Whichever matches first answers.",
					other.Position, intent.Host, cloudflareRedirectDescribeRule(other)))
			}
		}
		if cloudflareRedirectSameBehaviour(match, desired) {
			plan.Mutation = "noop"
			plan.ServedBy = "redirect_rule"
			return plan
		}
		return cloudflareRedirectReplaceOrRefuse(plan, intent, match)
	}

	// 2. Other rules that name this host.
	for _, rule := range rules {
		if cloudflareRedirectRuleNamesHost(rule, intent.Host) {
			plan.Claimants = append(plan.Claimants, rule)
		}
	}
	switch {
	case len(plan.Claimants) > 1:
		plan.Mutation = "refuse"
		plan.Refusal = "ambiguous_existing_rules"
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(
			"%d existing Redirect Rules name %s; this operation will not choose between them. Reduce them to one by hand, then re-run.",
			len(plan.Claimants), intent.Host))
		return plan
	case len(plan.Claimants) == 1:
		match := plan.Claimants[0]
		plan.Match = &match
		plan.Position = match.Position
		if !cloudflareRedirectIsManagedExpression(match.Expression, intent.Host) {
			plan.Mutation = "refuse"
			plan.Refusal = "rule_not_managed_by_enclii"
			plan.Warnings = append(plan.Warnings, fmt.Sprintf(
				"the Redirect Rule at position %d names %s but is not a rule this operation writes for it: %s. Overwriting it would drop whatever else it matches (other hosts, other names, a path condition), so replace does not apply to it. Change it by hand, then re-run.",
				match.Position, intent.Host, cloudflareRedirectDescribeRule(match)))
			return plan
		}
		return cloudflareRedirectReplaceOrRefuse(plan, intent, match)
	}

	// A rule for a parent domain's subdomains already matches this host, and
	// it sits earlier in the list than anything this operation can add.
	for i := range rules {
		if rules[i].Enabled && cloudflareRedirectRuleShadowsHost(rules[i], intent.Host) {
			shadow := rules[i]
			plan.Mutation = "refuse"
			plan.Refusal = "shadowed_by_existing_rule"
			plan.Match = &shadow
			plan.Warnings = append(plan.Warnings, fmt.Sprintf(
				"the Redirect Rule at position %d already matches %s and answers first: %s. This operation only appends, so a new rule for %s would never answer. Narrow that rule, or place an exception above it, by hand.",
				shadow.Position, intent.Host, cloudflareRedirectDescribeRule(shadow), intent.Host))
			return plan
		}
	}

	// 3. Page Rules.
	sameJobCoversAll := false
	for i := range pageRules {
		pageRule := pageRules[i]
		if !pageRule.Active() {
			continue
		}
		coversHost, coversSubdomains, touchesSubdomains := cloudflareRedirectPageRuleCoverage(pageRule, intent.Host)
		if !coversHost && !(intent.IncludeSubdomains && touchesSubdomains) {
			continue
		}
		if !cloudflareRedirectPageRuleSameJob(pageRule, intent) {
			plan.Mutation = "refuse"
			plan.Refusal = "blocked_by_page_rule"
			plan.PageRule = &pageRule
			plan.Warnings = append(plan.Warnings, fmt.Sprintf(
				"Page Rule %q already forwards this host to %s (%d, query string carried). A Redirect Rule is evaluated first and would take the host over. Change or remove the Page Rule by hand, then re-run.",
				pageRule.Pattern, pageRule.ForwardTo, pageRule.StatusCode))
			return plan
		}
		if plan.PageRule == nil {
			plan.PageRule = &pageRule
		}
		if coversHost && (!intent.IncludeSubdomains || coversSubdomains) {
			sameJobCoversAll = true
		}
	}
	if sameJobCoversAll {
		plan.Mutation = "noop"
		plan.ServedBy = "page_rule"
		plan.Position = 0
		return plan
	}
	if plan.PageRule != nil {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(
			"Page Rule %q already sends part of what was asked to the same destination. The new Redirect Rule is evaluated first and answers for those names too; the destination does not change.",
			plan.PageRule.Pattern))
	}

	// 4. Append.
	plan.Mutation = "create"
	if len(rules) > 0 {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(
			"the rule lands at position %d, after %d existing rule(s). A rule above it that also matches %s answers first.",
			plan.Position, len(rules), intent.Host))
	}
	return plan
}

// cloudflareRedirectReplaceOrRefuse decides an existing rule in one of the
// two forms this operation writes for the host: refused without replace,
// updated in place with it.
func cloudflareRedirectReplaceOrRefuse(plan cloudflareRedirectPlan, intent cloudflareRedirectIntent, match cloudflare.RedirectRule) cloudflareRedirectPlan {
	current := cloudflareRedirectDescribeRule(match)
	if !intent.Replace {
		plan.Mutation = "refuse"
		plan.Refusal = "replace_required"
		plan.Warnings = append(plan.Warnings, fmt.Sprintf(
			"a Redirect Rule for %s already exists at position %d and does something else: %s. Pass replace=\"true\" to overwrite it.",
			intent.Host, match.Position, current))
		return plan
	}
	plan.Mutation = "update"
	plan.Desired.ID = match.ID
	plan.Warnings = append(plan.Warnings, fmt.Sprintf(
		"replace=true: the Redirect Rule at position %d (%s) will be OVERWRITTEN and its previous definition is not recoverable through Enclii",
		match.Position, current))
	if !cloudflareRedirectSameExpression(match.Expression, plan.Desired.Expression) {
		change := "it will also match every name under " + intent.Host
		if !intent.IncludeSubdomains {
			change = "it will no longer match the names under " + intent.Host
		}
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("replace=true changes what the rule matches: %s", change))
	}
	return plan
}

func cloudflareRedirectDescribeRule(rule cloudflare.RedirectRule) string {
	state := "enabled"
	if !rule.Enabled {
		state = "disabled"
	}
	if rule.ActionParameters == nil || rule.ActionParameters.FromValue == nil {
		return fmt.Sprintf("%s, %s, no redirect target", rule.Expression, state)
	}
	from := rule.ActionParameters.FromValue
	target := from.TargetURL.Value
	if target == "" {
		target = from.TargetURL.Expression
	}
	return fmt.Sprintf("%s -> %d %s, %s", rule.Expression, from.StatusCode, target, state)
}

var cloudflareRedirectWhitespace = regexp.MustCompile(`\s+`)

func cloudflareRedirectNormalizeExpression(expression string) string {
	return strings.TrimSpace(cloudflareRedirectWhitespace.ReplaceAllString(expression, " "))
}

// cloudflareRedirectSameExpression compares two match expressions ignoring
// whitespace only. It deliberately does not try to prove two differently
// written expressions equivalent: a hand-written rule that means the same
// thing is found by cloudflareRedirectRuleNamesHost and handled as a claimant.
func cloudflareRedirectSameExpression(a, b string) bool {
	return cloudflareRedirectNormalizeExpression(a) == cloudflareRedirectNormalizeExpression(b)
}

func cloudflareRedirectSameBehaviour(live, desired cloudflare.RedirectRule) bool {
	if live.Action != desired.Action || live.Enabled != desired.Enabled {
		return false
	}
	if live.ActionParameters == nil || live.ActionParameters.FromValue == nil {
		return false
	}
	a, b := live.ActionParameters.FromValue, desired.ActionParameters.FromValue
	return a.StatusCode == b.StatusCode &&
		a.PreserveQueryString == b.PreserveQueryString &&
		a.TargetURL.Value == b.TargetURL.Value &&
		cloudflareRedirectSameExpression(a.TargetURL.Expression, b.TargetURL.Expression)
}

// cloudflareRedirectRuleNamesHost reports whether a rule's match expression
// quotes host as a hostname literal, in either form this operation and the
// dashboard's own builder produce: an exact host, or a ".host" suffix.
func cloudflareRedirectRuleNamesHost(rule cloudflare.RedirectRule, host string) bool {
	expression := strings.ToLower(rule.Expression)
	return strings.Contains(expression, `"`+host+`"`) || strings.Contains(expression, `".`+host+`"`)
}

// cloudflareRedirectRuleShadowsHost reports whether a rule matches host
// because host is a name under a domain whose subdomains the rule redirects:
// its expression quotes ".parent" for some parent of host.
func cloudflareRedirectRuleShadowsHost(rule cloudflare.RedirectRule, host string) bool {
	expression := strings.ToLower(rule.Expression)
	for parent := host; ; {
		dot := strings.Index(parent, ".")
		if dot < 0 {
			return false
		}
		parent = parent[dot+1:]
		if !strings.Contains(parent, ".") {
			// A bare top-level label is not a zone a rule could be about.
			return false
		}
		if strings.Contains(expression, `".`+parent+`"`) {
			return true
		}
	}
}

// cloudflareRedirectPageRuleCoverage reads a Page Rule's URL pattern against
// host and reports three things: whether it matches host itself, whether it
// matches every name under host (a wildcard), and whether it matches at least
// one name under host (a wildcard, or one named subdomain such as www).
func cloudflareRedirectPageRuleCoverage(pageRule cloudflare.PageRuleForward, host string) (coversHost, coversAllSubdomains, touchesSubdomains bool) {
	pattern := strings.ToLower(strings.TrimSpace(pageRule.Pattern))
	for _, scheme := range []string{"https://", "http://", "*://"} {
		pattern = strings.TrimPrefix(pattern, scheme)
	}
	if slash := strings.Index(pattern, "/"); slash >= 0 {
		pattern = pattern[:slash]
	}
	if pattern == "" {
		return false, false, false
	}
	glob, err := regexp.Compile("^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*") + "$")
	if err != nil {
		return false, false, false
	}
	coversHost = glob.MatchString(host)
	// Any label stands in for "every name under host": a pattern either
	// admits an arbitrary leading label or it does not.
	coversAllSubdomains = glob.MatchString("sub." + host)
	// A pattern without that wildcard can still name one subdomain.
	literal := strings.ReplaceAll(pattern, "*", "")
	touchesSubdomains = coversAllSubdomains || strings.HasSuffix(literal, "."+host)
	return coversHost, coversAllSubdomains, touchesSubdomains
}

var cloudflareRedirectPageRuleCapture = regexp.MustCompile(`\$[0-9]`)

// cloudflareRedirectPageRuleSameJob reports whether a forwarding Page Rule
// sends visitors where the intent would: same destination origin and path
// prefix, same status, and the same choices about carrying the path and the
// query string over.
//
// A forwarding Page Rule carries the request's query string onto the
// destination, so it does the same job only for an intent that preserves the
// query too.
func cloudflareRedirectPageRuleSameJob(pageRule cloudflare.PageRuleForward, intent cloudflareRedirectIntent) bool {
	if pageRule.StatusCode != intent.StatusCode {
		return false
	}
	if !intent.PreserveQuery {
		return false
	}
	carriesPath := cloudflareRedirectPageRuleCapture.MatchString(pageRule.ForwardTo)
	if carriesPath != intent.PreservePath {
		return false
	}
	bare := cloudflareRedirectPageRuleCapture.ReplaceAllString(pageRule.ForwardTo, "")
	destination, err := cloudflareRedirectNormalizeDestination(bare)
	if err != nil {
		return false
	}
	return destination == intent.To
}
