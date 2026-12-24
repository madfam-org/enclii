// Package waybillmcp holds Enclii's cost-ledger tools for the native MCP
// (RFC 0051, wave A2): reads of Waybill's daily resource ledger
// (RFC 0049 Phase 2), usage and requests only, never money.
//
// Waybill has no route of its own on the internet and no Janua verification;
// switchyard-api already reaches it in-cluster for the billing proxy. Each
// tool therefore calls the Waybill HTTP route it covers (coverage.go) with
// the same base URL and service key as the billing proxy, and Waybill's own
// handler parses and validates the request: one implementation, no back
// door. The tool's output is a projection of that route's JSON, field by
// field as the output schema lists it, so a field Waybill adds later does not
// reach MCP callers until the drift guard and this file say so.
package waybillmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/mcp"
)

// MCP tool names. Anthropic tool names allow no dots, so the RFC 0051
// catalog names (usage.resource_daily, usage.node_daily) are the titles.
const (
	ToolResourceDaily = "usage_resource_daily"
	ToolNodeDaily     = "usage_node_daily"
)

// The Waybill routes the tools read.
const (
	PathResourceDaily = "/api/v1/resource-usage/daily"
	PathNodeDaily     = "/api/v1/resource-usage/nodes/daily"
)

// MaxUpstreamBytes caps one Waybill answer the MCP returns. A day of every
// namespace is a few hundred KiB; a long range of every namespace is not an
// MCP answer, so the caller narrows it.
const MaxUpstreamBytes = 4 << 20

// upstreamTimeout matches the billing proxy's.
const upstreamTimeout = 15 * time.Second

var (
	resourceDailyParams = []string{"from", "to", "namespace", "cluster"}
	nodeDailyParams     = []string{"from", "to", "cluster"}
	civilDate           = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// Client reaches Waybill the way the billing proxy does.
type Client struct {
	// BaseURL is ENCLII_WAYBILL_BASE_URL (e.g. http://waybill).
	BaseURL string
	// APIKey is ENCLII_WAYBILL_INTERNAL_API_KEY, sent as X-API-Key when set.
	APIKey string
	// HTTP defaults to a client with the billing proxy's timeout.
	HTTP *http.Client
}

// Tools returns the read tools over c.
func Tools(c *Client) []mcp.Tool {
	return []mcp.Tool{
		{
			Name:  ToolResourceDaily,
			Title: "usage.resource_daily: daily workload usage and requests",
			Description: "Waybill's daily resource ledger per workload: CPU core-hours and memory GiB-hours used and " +
				"requested, limits, p95 and max, pod count and sample coverage, per civil day, node, namespace, workload " +
				"and container. Usage and requests only, no money. Same rows and filters as GET " +
				PathResourceDaily + ": from and to are civil dates (YYYY-MM-DD, both inclusive, at most 62 days) in the " +
				"ledger's time zone. captures says how much of each day Prometheus held; uncaptured_dates are days with " +
				"no capture yet, not zeros. CI runner namespaces are one row per namespace.",
			InputSchema:  resourceDailyInputSchema(),
			OutputSchema: resourceDailyOutputSchema(),
			Call: func(ctx context.Context, req mcp.Request) (any, error) {
				return c.read(ctx, req, PathResourceDaily, resourceDailyParams, resourceDailyOutputSchema())
			},
		},
		{
			Name:  ToolNodeDaily,
			Title: "usage.node_daily: daily node capacity, usage and requests",
			Description: "Waybill's daily resource ledger per node: allocatable CPU core-hours and memory GiB-hours, " +
				"what workloads requested and used, p95 and max, pod count and sample coverage, per civil day. Usage and " +
				"requests only, no money (there is no node cost yet). Same rows and filters as GET " + PathNodeDaily +
				": from and to are civil dates (YYYY-MM-DD, both inclusive, at most 62 days) in the ledger's time zone.",
			InputSchema:  nodeDailyInputSchema(),
			OutputSchema: nodeDailyOutputSchema(),
			Call: func(ctx context.Context, req mcp.Request) (any, error) {
				return c.read(ctx, req, PathNodeDaily, nodeDailyParams, nodeDailyOutputSchema())
			},
		},
	}
}

// errUpstream is a Waybill failure the caller cannot fix.
var errUpstream = errors.New("waybill read failed")

func (c *Client) read(ctx context.Context, req mcp.Request, path string, params []string, out map[string]any) (any, error) {
	if err := req.OnlyArgs(params...); err != nil {
		return nil, err
	}
	q := url.Values{}
	for _, name := range params {
		v, ok, err := req.String(name)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if len(v) > 253 {
			return nil, mcp.Invalid("%s is longer than 253 characters", name)
		}
		q.Set(name, v)
	}
	for _, name := range []string{"from", "to"} {
		if !civilDate.MatchString(q.Get(name)) {
			return nil, mcp.Invalid("from and to are required civil dates (YYYY-MM-DD, both inclusive)")
		}
	}

	status, body, err := c.get(ctx, path, q)
	if err != nil {
		return nil, err
	}
	switch {
	case status == http.StatusOK:
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, errUpstream
		}
		var trailing any
		if err := dec.Decode(&trailing); err != io.EOF {
			return nil, errUpstream
		}
		return project(v, out)
	case status == http.StatusBadRequest:
		return nil, mcp.Invalid("Waybill refused the date range or filters")
	default:
		return nil, errUpstream
	}
}

func (c *Client) get(ctx context.Context, path string, q url.Values) (int, []byte, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		return 0, nil, errUpstream
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path+"?"+q.Encode(), nil)
	if err != nil {
		return 0, nil, errUpstream
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "switchyard-mcp/1.0")
	if c.APIKey != "" {
		req.Header.Set("X-API-Key", c.APIKey)
	}
	httpClient := http.Client{Timeout: upstreamTimeout}
	if c.HTTP != nil {
		httpClient = *c.HTTP
	}
	// A redirected request must not carry the internal Waybill key to another route.
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, errUpstream
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxUpstreamBytes+1))
	if err != nil {
		return 0, nil, errUpstream
	}
	if len(body) > MaxUpstreamBytes {
		return 0, nil, mcp.Invalid("the answer is larger than %d MiB: narrow from and to, or pass namespace", MaxUpstreamBytes>>20)
	}
	return resp.StatusCode, body, nil
}

// project accepts only the schema's expected shapes and strips unknown keys
// recursively. A mismatch anywhere discards the entire Waybill answer.
func project(value any, schema map[string]any) (any, error) {
	switch kind := schema["type"].(type) {
	case []string:
		for _, option := range kind {
			if scalarMatches(value, option) {
				return value, nil
			}
		}
	case string:
		switch kind {
		case "object":
			input, ok := value.(map[string]any)
			if !ok {
				return nil, errUpstream
			}
			required, _ := schema["required"].([]string)
			for _, name := range required {
				if _, present := input[name]; !present {
					return nil, errUpstream
				}
			}
			props := schema["properties"].(map[string]any)
			out := make(map[string]any, len(props))
			for name, prop := range props {
				if field, present := input[name]; present {
					var err error
					out[name], err = project(field, prop.(map[string]any))
					if err != nil {
						return nil, err
					}
				}
			}
			return out, nil
		case "array":
			input, ok := value.([]any)
			if !ok {
				return nil, errUpstream
			}
			item := schema["items"].(map[string]any)
			out := make([]any, len(input))
			for i, v := range input {
				var err error
				out[i], err = project(v, item)
				if err != nil {
					return nil, err
				}
			}
			return out, nil
		default:
			if scalarMatches(value, kind) {
				return value, nil
			}
		}
	}
	return nil, errUpstream
}

func scalarMatches(value any, kind string) bool {
	switch kind {
	case "string":
		_, ok := value.(string)
		return ok
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "integer":
		n, ok := value.(json.Number)
		if !ok {
			return false
		}
		_, err := n.Int64()
		return err == nil
	case "null":
		return value == nil
	default:
		return false
	}
}
