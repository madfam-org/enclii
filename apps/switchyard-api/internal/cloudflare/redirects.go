package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/sirupsen/logrus"
)

// Edge redirects.
//
// WHY THIS FILE EXISTS
// --------------------
// A host that has moved must keep answering with a 301 to its new home. That
// answer is neither a DNS record nor a tunnel route: it is a rule the edge
// evaluates before any origin is contacted. This client could write the record
// that brings a request to the edge and had no way to say what the edge should
// do with it, so every redirect was made by hand in the dashboard and declared
// nowhere (enclii#538).
//
// Cloudflare has two mechanisms that produce the same visitor-facing result,
// and a zone may hold either:
//
//   - Redirect Rules: the entrypoint ruleset of the zone's
//     http_request_dynamic_redirect phase. An ordered list; the first rule that
//     matches answers. This is what the client WRITES.
//   - Page Rules with a "Forwarding URL" action: the older mechanism. This
//     client only READS them, so a plan can see a redirect that already exists
//     instead of adding a second one on top of it.

// RedirectPhase is the ruleset phase that holds a zone's Redirect Rules.
const RedirectPhase = "http_request_dynamic_redirect"

// RedirectTargetURL is where a Redirect Rule sends the visitor: a fixed URL
// (Value) or an expression evaluated per request (Expression). Cloudflare
// accepts exactly one of the two.
type RedirectTargetURL struct {
	Value      string `json:"value,omitempty"`
	Expression string `json:"expression,omitempty"`
}

// RedirectFromValue is the body of a redirect action.
type RedirectFromValue struct {
	StatusCode          int               `json:"status_code"`
	TargetURL           RedirectTargetURL `json:"target_url"`
	PreserveQueryString bool              `json:"preserve_query_string"`
}

// RedirectActionParameters wraps RedirectFromValue the way the API nests it.
type RedirectActionParameters struct {
	FromValue *RedirectFromValue `json:"from_value,omitempty"`
}

// RedirectRule is one rule of the redirect phase.
//
// Position is the rule's 1-based place in the ruleset. It is not an API field:
// the API expresses order by the list itself. It is carried because order is
// behaviour here (first match answers), so a plan has to be able to say where
// a rule sits.
type RedirectRule struct {
	ID               string                    `json:"id,omitempty"`
	Description      string                    `json:"description,omitempty"`
	Expression       string                    `json:"expression"`
	Action           string                    `json:"action"`
	ActionParameters *RedirectActionParameters `json:"action_parameters,omitempty"`
	Enabled          bool                      `json:"enabled"`
	Position         int                       `json:"position,omitempty"`
}

// RedirectRuleset is the entrypoint ruleset of the redirect phase.
type RedirectRuleset struct {
	ID    string         `json:"id"`
	Phase string         `json:"phase,omitempty"`
	Rules []RedirectRule `json:"rules"`
}

// redirectRulePayload is what a create or update sends. Position is left out
// on purpose: it is this client's annotation, and the API rejects unknown
// fields on a rule.
type redirectRulePayload struct {
	Description      string                    `json:"description,omitempty"`
	Expression       string                    `json:"expression"`
	Action           string                    `json:"action"`
	ActionParameters *RedirectActionParameters `json:"action_parameters,omitempty"`
	Enabled          bool                      `json:"enabled"`
}

func newRedirectRulePayload(rule RedirectRule) redirectRulePayload {
	return redirectRulePayload{
		Description:      rule.Description,
		Expression:       rule.Expression,
		Action:           rule.Action,
		ActionParameters: rule.ActionParameters,
		Enabled:          rule.Enabled,
	}
}

func numberRedirectRules(ruleset *RedirectRuleset) {
	for i := range ruleset.Rules {
		ruleset.Rules[i].Position = i + 1
	}
}

// redirectRulesetCreateRefused reports whether a failed ruleset create is the
// provider refusing the request (400, 409 or 422), as opposed to a permission,
// rate-limit or server failure. A refusal can mean a ruleset for the phase
// exists already, or something else entirely (an expression the provider does
// not accept); the status does not say which, so it only decides whether the
// zone is read again to find out.
func redirectRulesetCreateRefused(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusConflict || status == http.StatusUnprocessableEntity
}

func redirectEntrypointPath(zoneID string) string {
	return fmt.Sprintf("/zones/%s/rulesets/phases/%s/entrypoint", zoneID, RedirectPhase)
}

// GetRedirectRuleset reads the zone's Redirect Rules.
//
// A zone that has never had a Redirect Rule has no entrypoint ruleset at all,
// and the API answers 404 for it. That is "no rules", not a failure, and it is
// returned as (nil, nil) so a caller cannot confuse it with an unreadable
// zone: every other error is returned as an error.
func (c *Client) GetRedirectRuleset(ctx context.Context, zoneID string) (*RedirectRuleset, error) {
	if zoneID == "" {
		return nil, fmt.Errorf("cloudflare: zone id is required to read redirect rules")
	}

	var resp APIResponse[RedirectRuleset]
	if err := c.get(ctx, redirectEntrypointPath(zoneID), nil, &resp); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read redirect rules: %w", err)
	}
	if !resp.Success {
		if len(resp.Errors) > 0 {
			return nil, fmt.Errorf("API error reading redirect rules: %s", resp.Errors[0].Message)
		}
		return nil, fmt.Errorf("unknown API error reading redirect rules")
	}

	ruleset := resp.Result
	numberRedirectRules(&ruleset)
	return &ruleset, nil
}

// ErrRedirectRulesetExists is returned when the zone was read as having no
// redirect ruleset, the provider refused to create one, and reading the zone
// again shows that a ruleset for the phase now exists: it was created after
// the first read. Nothing was written. The caller must read the zone again and
// plan from that reading.
var ErrRedirectRulesetExists = errors.New("cloudflare: the zone's redirect ruleset could not be created because one now exists that did not when the zone was read; nothing was written, read the zone's redirects again and re-run the dry run")

// redirectRulesetCreatePayload creates the zone's redirect phase ruleset with
// its first rule.
type redirectRulesetCreatePayload struct {
	Name        string                `json:"name"`
	Description string                `json:"description,omitempty"`
	Kind        string                `json:"kind"`
	Phase       string                `json:"phase"`
	Rules       []redirectRulePayload `json:"rules"`
}

// CreateRedirectRule appends rule to the zone's Redirect Rules and returns the
// rule as Cloudflare stored it.
//
// ruleset is what GetRedirectRuleset returned. When it is not nil the rule is
// added to it with the single-rule endpoint, which leaves every existing rule
// exactly where it is. When it is nil the zone had no redirect ruleset at the
// time of the read, and the rule is written by CREATING the phase ruleset with
// a POST to the zone's rulesets. The provider refuses that create when a
// ruleset for the phase already exists, so a stale or mistaken "none" cannot
// replace a list. When the provider refuses the create, the entrypoint is read
// again: only if a ruleset is there now is the answer ErrRedirectRulesetExists;
// otherwise the provider's refusal is returned as it is, since it was about
// something else. The entrypoint is never PUT, because a PUT replaces whatever
// list is there.
func (c *Client) CreateRedirectRule(ctx context.Context, zoneID string, ruleset *RedirectRuleset, rule RedirectRule) (*RedirectRule, error) {
	if zoneID == "" {
		return nil, fmt.Errorf("cloudflare: zone id is required to create a redirect rule")
	}

	var (
		body []byte
		err  error
		resp APIResponse[RedirectRuleset]
	)
	if ruleset == nil {
		body, err = json.Marshal(redirectRulesetCreatePayload{
			Name:        "default",
			Description: "Redirect Rules",
			Kind:        "zone",
			Phase:       RedirectPhase,
			Rules:       []redirectRulePayload{newRedirectRulePayload(rule)},
		})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal redirect ruleset: %w", err)
		}
		err = c.post(ctx, fmt.Sprintf("/zones/%s/rulesets", zoneID), bytes.NewReader(body), &resp)
		var apiErr *APIError
		if err != nil && errors.As(err, &apiErr) && redirectRulesetCreateRefused(apiErr.HTTPStatus) {
			return nil, c.explainRefusedRulesetCreate(ctx, zoneID, apiErr)
		}
	} else {
		if ruleset.ID == "" {
			return nil, fmt.Errorf("cloudflare: the redirect ruleset has no id, so a rule cannot be added to it")
		}
		body, err = json.Marshal(newRedirectRulePayload(rule))
		if err != nil {
			return nil, fmt.Errorf("failed to marshal redirect rule: %w", err)
		}
		path := fmt.Sprintf("/zones/%s/rulesets/%s/rules", zoneID, ruleset.ID)
		err = c.post(ctx, path, bytes.NewReader(body), &resp)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to create redirect rule: %w", err)
	}
	if !resp.Success {
		if len(resp.Errors) > 0 {
			return nil, fmt.Errorf("API error creating redirect rule: %s", resp.Errors[0].Message)
		}
		return nil, fmt.Errorf("unknown API error creating redirect rule")
	}

	stored := resp.Result
	numberRedirectRules(&stored)
	// The response is the whole ruleset. The new rule is the last one with
	// this expression: it was appended, and an identical expression above it
	// would have been found by the caller's plan before any write.
	for i := len(stored.Rules) - 1; i >= 0; i-- {
		if stored.Rules[i].Expression == rule.Expression {
			created := stored.Rules[i]
			logrus.WithFields(logrus.Fields{
				"zone_id":  zoneID,
				"rule_id":  created.ID,
				"position": created.Position,
			}).Info("Created Cloudflare redirect rule")
			return &created, nil
		}
	}
	return nil, fmt.Errorf("cloudflare: the redirect rule was accepted but is not in the ruleset the API returned")
}

// explainRefusedRulesetCreate decides what a refused ruleset create means by
// reading the zone's redirect entrypoint again, instead of guessing from the
// provider's status or error code. The refusal stays wrapped (%w) in every
// answer that is not ErrRedirectRulesetExists, so callers map it like any
// other provider failure.
func (c *Client) explainRefusedRulesetCreate(ctx context.Context, zoneID string, refusal *APIError) error {
	existing, readErr := c.GetRedirectRuleset(ctx, zoneID)
	switch {
	case readErr != nil:
		return fmt.Errorf("failed to create the zone's redirect ruleset: %w; reading the zone's redirect ruleset again, to see whether one now exists, also failed: %v", refusal, readErr)
	case existing != nil:
		return fmt.Errorf("%w (provider said: %s)", ErrRedirectRulesetExists, refusal.Message)
	default:
		return fmt.Errorf("failed to create the zone's redirect ruleset: %w (the zone still has no redirect ruleset, so the refusal is about the request itself)", refusal)
	}
}

// UpdateRedirectRule overwrites one existing rule in place, keeping its
// position, and returns the rule as Cloudflare stored it.
func (c *Client) UpdateRedirectRule(ctx context.Context, zoneID, rulesetID string, rule RedirectRule) (*RedirectRule, error) {
	if zoneID == "" || rulesetID == "" || rule.ID == "" {
		return nil, fmt.Errorf("cloudflare: zone id, ruleset id and rule id are all required to update a redirect rule")
	}

	body, err := json.Marshal(newRedirectRulePayload(rule))
	if err != nil {
		return nil, fmt.Errorf("failed to marshal redirect rule: %w", err)
	}

	var resp APIResponse[RedirectRuleset]
	path := fmt.Sprintf("/zones/%s/rulesets/%s/rules/%s", zoneID, rulesetID, rule.ID)
	if err := c.patch(ctx, path, bytes.NewReader(body), &resp); err != nil {
		return nil, fmt.Errorf("failed to update redirect rule: %w", err)
	}
	if !resp.Success {
		if len(resp.Errors) > 0 {
			return nil, fmt.Errorf("API error updating redirect rule: %s", resp.Errors[0].Message)
		}
		return nil, fmt.Errorf("unknown API error updating redirect rule")
	}

	stored := resp.Result
	numberRedirectRules(&stored)
	for i := range stored.Rules {
		if stored.Rules[i].ID == rule.ID {
			updated := stored.Rules[i]
			logrus.WithFields(logrus.Fields{
				"zone_id":  zoneID,
				"rule_id":  updated.ID,
				"position": updated.Position,
			}).Info("Updated Cloudflare redirect rule")
			return &updated, nil
		}
	}
	return nil, fmt.Errorf("cloudflare: the redirect rule update was accepted but rule %s is not in the ruleset the API returned", rule.ID)
}

// PageRuleForward is a Page Rule whose action is "Forwarding URL", reduced to
// what a redirect plan needs.
type PageRuleForward struct {
	ID         string `json:"id"`
	Pattern    string `json:"pattern"`
	ForwardTo  string `json:"forward_to"`
	StatusCode int    `json:"status_code"`
	Status     string `json:"status"`
	Priority   int    `json:"priority"`
}

// Active reports whether the Page Rule is switched on.
func (p PageRuleForward) Active() bool {
	return p.Status == "active"
}

type pageRule struct {
	ID      string `json:"id"`
	Targets []struct {
		Target     string `json:"target"`
		Constraint struct {
			Operator string `json:"operator"`
			Value    string `json:"value"`
		} `json:"constraint"`
	} `json:"targets"`
	Actions []struct {
		ID string `json:"id"`
		// Value is a string for some actions and an object for others, so it
		// is decoded only once the action is known to be a forwarding URL.
		Value json.RawMessage `json:"value"`
	} `json:"actions"`
	Priority int    `json:"priority"`
	Status   string `json:"status"`
}

// ListForwardingPageRules reads the zone's Page Rules and returns the ones
// that forward to another URL, active or not. Page Rules with any other action
// (cache settings and the like) are left out: they do not redirect.
func (c *Client) ListForwardingPageRules(ctx context.Context, zoneID string) ([]PageRuleForward, error) {
	if zoneID == "" {
		return nil, fmt.Errorf("cloudflare: zone id is required to read page rules")
	}

	var resp APIResponse[[]pageRule]
	if err := c.get(ctx, fmt.Sprintf("/zones/%s/pagerules", zoneID), nil, &resp); err != nil {
		return nil, fmt.Errorf("failed to read page rules: %w", err)
	}
	if !resp.Success {
		if len(resp.Errors) > 0 {
			return nil, fmt.Errorf("API error reading page rules: %s", resp.Errors[0].Message)
		}
		return nil, fmt.Errorf("unknown API error reading page rules")
	}

	forwards := make([]PageRuleForward, 0, len(resp.Result))
	for _, rule := range resp.Result {
		pattern := ""
		for _, target := range rule.Targets {
			if target.Target == "url" {
				pattern = target.Constraint.Value
				break
			}
		}
		for _, action := range rule.Actions {
			if action.ID != "forwarding_url" {
				continue
			}
			var value struct {
				URL        string `json:"url"`
				StatusCode int    `json:"status_code"`
			}
			if err := json.Unmarshal(action.Value, &value); err != nil {
				return nil, fmt.Errorf("failed to decode the forwarding action of page rule %s: %w", rule.ID, err)
			}
			forwards = append(forwards, PageRuleForward{
				ID:         rule.ID,
				Pattern:    pattern,
				ForwardTo:  value.URL,
				StatusCode: value.StatusCode,
				Status:     rule.Status,
				Priority:   rule.Priority,
			})
			break
		}
	}
	return forwards, nil
}
