package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	lokiAvailabilityRule = "LokiUnavailable"
	volumeExpansionRule  = "PersistentVolumeExpansionStalled"
)

// No query, selector or URL from the caller reaches Prometheus. Only the two
// named rules and bounded aggregate fields can leave the platform boundary.
type inventoryRuleResult struct {
	Status string                         `json:"status"`
	Rules  map[string]inventoryRuleStatus `json:"rules,omitempty"`
}

type inventoryRuleStatus struct {
	LastEvaluation time.Time `json:"last_evaluation"`
	Health         string    `json:"health"`
	State          string    `json:"state"`
	HoldSeconds    int64     `json:"hold_seconds"`
	Pending        int       `json:"pending"`
	Firing         int       `json:"firing"`
}

func (h *Handler) inventoryAlertRules(ctx context.Context) inventoryRuleResult {
	unknown := inventoryRuleResult{Status: "unknown"}
	if h.config == nil {
		return unknown
	}
	base, err := url.Parse(strings.TrimSpace(h.config.LoggingDeliveryPrometheusURL))
	if err != nil || base.Hostname() == "" || base.User != nil || (base.Scheme != "http" && base.Scheme != "https") ||
		(base.Path != "" && base.Path != "/") || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return unknown
	}
	base.Path = "/api/v1/rules"
	base.RawQuery = url.Values{"type": {"alert"}, "rule_name[]": {lokiAvailabilityRule, volumeExpansionRule}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return unknown
	}
	resp, err := loggingDeliveryHTTP.Do(req)
	if err != nil {
		return unknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return unknown
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDeliveryBody+1))
	if err != nil || len(body) > maxDeliveryBody {
		return unknown
	}
	return parseInventoryAlertRules(body, time.Now().UTC())
}

type prometheusInventoryRule struct {
	Name, Type, Health, State, LastError string
	Duration                             *int64
	LastEvaluation                       time.Time
	Alerts                               []struct{ State string }
}

func parseInventoryAlertRules(body []byte, now time.Time) inventoryRuleResult {
	unknown := inventoryRuleResult{Status: "unknown"}
	var env struct {
		Status          string
		Warnings, Infos []string
		Data            struct {
			Groups []struct {
				Name  string
				Rules []prometheusInventoryRule
			}
		}
	}
	if json.Unmarshal(body, &env) != nil || env.Status != "success" || len(env.Warnings)+len(env.Infos) != 0 || len(env.Data.Groups) != 2 {
		return unknown
	}
	expected := map[string]string{"logging-delivery": lokiAvailabilityRule, "storage-capacity": volumeExpansionRule}
	out := inventoryRuleResult{Status: "observed", Rules: make(map[string]inventoryRuleStatus, 2)}
	for _, group := range env.Data.Groups {
		name, ok := expected[group.Name]
		if !ok || len(group.Rules) != 1 {
			return unknown
		}
		delete(expected, group.Name)
		rule := group.Rules[0]
		age := now.Sub(rule.LastEvaluation)
		if rule.Name != name || rule.Type != "alerting" || rule.Duration == nil || *rule.Duration < 0 ||
			rule.LastEvaluation.IsZero() || age < 0 || age > 3*time.Minute {
			return unknown
		}
		switch rule.Health {
		case "ok":
			if rule.LastError != "" {
				return unknown
			}
		case "err", "unknown":
		default:
			return unknown
		}
		row := inventoryRuleStatus{LastEvaluation: rule.LastEvaluation.UTC(), Health: rule.Health, State: rule.State, HoldSeconds: *rule.Duration}
		for _, alert := range rule.Alerts {
			switch alert.State {
			case "pending":
				row.Pending++
			case "firing":
				row.Firing++
			default:
				return unknown
			}
		}
		state := "inactive"
		if row.Firing > 0 {
			state = "firing"
		} else if row.Pending > 0 {
			state = "pending"
		}
		if row.State != state {
			return unknown
		}
		out.Rules[name] = row
	}
	return out
}
