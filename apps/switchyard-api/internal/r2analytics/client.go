// Package r2analytics reads Cloudflare R2 usage (operations by call type,
// hourly shape, storage) from Cloudflare's GraphQL Analytics API.
//
// Dataset and field names come from Cloudflare's documentation, read on
// 2026-12-05:
//
//   - https://developers.cloudflare.com/r2/platform/metrics-analytics/
//     documents r2OperationsAdaptiveGroups (fields actionType, actionStatus,
//     bucketName, objectName, responseStatusCode, datetime; sum { requests })
//     and r2StorageAdaptiveGroups (max { objectCount uploadCount payloadSize
//     metadataSize }), and a maximum range of 31 days.
//   - https://developers.cloudflare.com/r2/pricing/ lists which operations are
//     Class A, Class B and free.
//
// What the documentation does NOT offer, and this package therefore only
// tries: a storage-class dimension, an hour-truncated time dimension and a
// key-prefix dimension on the operations dataset. Each of those is asked for
// separately and reported as unavailable, with Cloudflare's own answer, when
// the API refuses it. Nothing is guessed.
package r2analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultAPIBase is the Cloudflare v4 API root; the GraphQL endpoint is
// <base>/graphql.
const DefaultAPIBase = "https://api.cloudflare.com/client/v4"

const requestTimeout = 30 * time.Second

// Client queries the GraphQL Analytics API for one account with a read-only
// token. The token is sent as a bearer header and never logged or returned.
type Client struct {
	token     string
	accountID string
	endpoint  string
	http      *http.Client
}

// NewClient builds a client. An empty apiBase means DefaultAPIBase.
func NewClient(token, accountID, apiBase string) *Client {
	base := strings.TrimSuffix(strings.TrimSpace(apiBase), "/")
	if base == "" {
		base = DefaultAPIBase
	}
	return &Client{
		token:     strings.TrimSpace(token),
		accountID: strings.TrimSpace(accountID),
		endpoint:  base + "/graphql",
		http:      &http.Client{Timeout: requestTimeout},
	}
}

// errNoAccount is the message of a 2xx answer that names no account.
const errNoAccount = "the answer named no account: the token does not have access to this account's analytics"

// QueryError is a refusal from the API: an HTTP error, or a GraphQL `errors`
// array. It carries Cloudflare's messages and never the token.
type QueryError struct {
	Status   int
	Messages []string
}

func (e *QueryError) Error() string {
	detail := strings.Join(e.Messages, "; ")
	if detail == "" {
		detail = "no message"
	}
	return fmt.Sprintf("cloudflare analytics API refused the query (HTTP %d): %s", e.Status, detail)
}

// Unsupported reports a refusal of the query itself (an unknown field or
// argument), as opposed to a rejected token, a rate limit or a server fault.
func (e *QueryError) Unsupported() bool {
	return !e.Unauthorized() && e.Status < http.StatusTooManyRequests && e.Status != http.StatusRequestTimeout
}

// Unauthorized reports that the token was rejected or lacks the permission,
// as opposed to a query the dataset does not support.
func (e *QueryError) Unauthorized() bool {
	if e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden {
		return true
	}
	for _, m := range e.Messages {
		l := strings.ToLower(m)
		if strings.Contains(l, "not authorized") || strings.Contains(l, "unauthorized") ||
			strings.Contains(l, "authentication") || strings.Contains(l, "does not have access") {
			return true
		}
	}
	return false
}

type gqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

type gqlResponse struct {
	Data *struct {
		Viewer struct {
			Accounts []map[string]json.RawMessage `json:"accounts"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// query runs one GraphQL document and returns the aliased result lists of the
// single account. accountTag is always supplied as a variable.
func (c *Client) query(ctx context.Context, doc string, vars map[string]any) (map[string]json.RawMessage, error) {
	if c.token == "" || c.accountID == "" {
		return nil, fmt.Errorf("cloudflare analytics client is not configured")
	}
	if vars == nil {
		vars = map[string]any{}
	}
	vars["accountTag"] = c.accountID
	body, err := json.Marshal(gqlRequest{Query: doc, Variables: vars})
	if err != nil {
		return nil, fmt.Errorf("marshal query: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "enclii-switchyard/1.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cloudflare analytics API call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("read analytics response: %w", err)
	}
	var parsed gqlResponse
	decodeErr := json.Unmarshal(raw, &parsed)
	if resp.StatusCode >= 300 || len(parsed.Errors) > 0 {
		qe := &QueryError{Status: resp.StatusCode}
		for _, e := range parsed.Errors {
			if m := strings.TrimSpace(e.Message); m != "" {
				qe.Messages = append(qe.Messages, m)
			}
		}
		return nil, qe
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("decode analytics response: %w", decodeErr)
	}
	if parsed.Data == nil || len(parsed.Data.Viewer.Accounts) == 0 {
		// An account with no traffic still answers with one (empty) account
		// entry. No entry at all means the token does not see this account,
		// and reading that as "zero operations" would be a false measurement.
		return nil, &QueryError{Status: resp.StatusCode, Messages: []string{errNoAccount}}
	}
	return parsed.Data.Viewer.Accounts[0], nil
}

// Probe asks for one row of the operations dataset. It proves the token can
// read R2 analytics on this account, which is the only thing it is for.
func (c *Client) Probe(ctx context.Context, now time.Time) error {
	doc := `query Probe($accountTag: string!, $start: Time, $end: Time) {
  viewer { accounts(filter: {accountTag: $accountTag}) {
    probe: r2OperationsAdaptiveGroups(limit: 1, filter: {datetime_geq: $start, datetime_lt: $end}) { sum { requests } }
  } }
}`
	end := now.UTC().Truncate(time.Hour)
	_, err := c.query(ctx, doc, map[string]any{
		"start": end.Add(-24 * time.Hour).Format(time.RFC3339),
		"end":   end.Format(time.RFC3339),
	})
	return err
}
