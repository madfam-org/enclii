package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Reads of the account-level resources the estate pages show: the account's
// tunnels and their connectors, its R2 buckets, and its Access applications.
// Every method is a GET; none of them changes the account.

// estateMaxPages bounds every paginated read. At the page sizes below it is
// far beyond any account's limit for the resource, so hitting it means the
// API stopped advancing, not that the account is that large.
const estateMaxPages = 50

// estateLastPage is lastPage for listings whose result_info may carry
// total_count without total_pages (the tunnel and Access listings do): with
// neither, only a short page proves the listing complete.
func estateLastPage(info *ResultInfo, page, perPage, got int, what string) (bool, error) {
	if info != nil {
		switch {
		case info.TotalPages > 0:
			return page >= info.TotalPages, nil
		case info.TotalCount > 0:
			return page*perPage >= info.TotalCount, nil
		}
	}
	return lastPage(nil, page, perPage, got, what)
}

// IsNotFound reports whether err is Cloudflare answering 404 for the resource.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusNotFound
}

// TunnelConnector is one cloudflared process (a replica) running a tunnel, as
// the /connections endpoint returns it: the process, and the connections it
// holds to Cloudflare's edge.
type TunnelConnector struct {
	ID            string                `json:"id"`
	Arch          string                `json:"arch"`
	Version       string                `json:"version"`
	ConfigVersion int                   `json:"config_version"`
	RunAt         *time.Time            `json:"run_at,omitempty"`
	Features      []string              `json:"features,omitempty"`
	Conns         []TunnelConnectorConn `json:"conns"`
}

// TunnelConnectorConn is one connection of a connector to one Cloudflare data
// centre. origin_ip is deliberately not decoded: it is the address of the
// host the connector runs on, which the estate pages do not show.
type TunnelConnectorConn struct {
	ID                 string    `json:"id"`
	ColoName           string    `json:"colo_name"`
	IsPendingReconnect bool      `json:"is_pending_reconnect"`
	OpenedAt           time.Time `json:"opened_at"`
	ClientVersion      string    `json:"client_version"`
}

// TunnelConfigurationVersion is a remotely-managed tunnel's configuration
// together with the version Cloudflare stamps on it, which connectors report
// back as config_version.
type TunnelConfigurationVersion struct {
	TunnelID  string           `json:"tunnel_id"`
	Version   int              `json:"version"`
	Source    string           `json:"source"`
	CreatedAt *time.Time       `json:"created_at,omitempty"`
	Config    TunnelConfigData `json:"config"`
	// Bytes is the size of the configuration object as Cloudflare returned
	// it, which is what Cloudflare's per-tunnel configuration limit measures.
	Bytes int `json:"-"`
}

// ListAccountTunnels lists the account's cloudflared tunnels that are not
// deleted, every page.
func (c *Client) ListAccountTunnels(ctx context.Context) ([]Tunnel, error) {
	path := fmt.Sprintf("/accounts/%s/cfd_tunnel", c.accountID)
	out := []Tunnel{}
	for page := 1; page <= estateMaxPages; page++ {
		query := url.Values{"is_deleted": {"false"}, "per_page": {"100"}, "page": {strconv.Itoa(page)}}
		var resp APIResponse[[]Tunnel]
		if err := c.get(ctx, path, query, &resp); err != nil {
			return nil, fmt.Errorf("list tunnels: %w", err)
		}
		out = append(out, resp.Result...)
		if done, err := estateLastPage(resp.ResultInfo, page, 100, len(resp.Result), "tunnels"); err != nil || done {
			return out, err
		}
	}
	return nil, fmt.Errorf("list tunnels: more than %d pages", estateMaxPages)
}

// GetTunnelByID reads one tunnel of the account. Unlike GetTunnel it never
// falls back to the configured tunnel: an empty id is an error.
func (c *Client) GetTunnelByID(ctx context.Context, tunnelID string) (*Tunnel, error) {
	if tunnelID == "" {
		return nil, fmt.Errorf("cloudflare: tunnel ID is required")
	}
	var resp APIResponse[Tunnel]
	if err := c.get(ctx, fmt.Sprintf("/accounts/%s/cfd_tunnel/%s", c.accountID, url.PathEscape(tunnelID)), nil, &resp); err != nil {
		return nil, fmt.Errorf("get tunnel: %w", err)
	}
	return &resp.Result, nil
}

// ListTunnelConnectors lists the cloudflared processes running a tunnel.
func (c *Client) ListTunnelConnectors(ctx context.Context, tunnelID string) ([]TunnelConnector, error) {
	var resp APIResponse[[]TunnelConnector]
	if err := c.get(ctx, fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/connections", c.accountID, url.PathEscape(tunnelID)), nil, &resp); err != nil {
		return nil, fmt.Errorf("list tunnel connectors: %w", err)
	}
	if resp.Result == nil {
		return []TunnelConnector{}, nil
	}
	return resp.Result, nil
}

// GetTunnelConfigurationVersion reads a remotely-managed tunnel's
// configuration with its version and size.
func (c *Client) GetTunnelConfigurationVersion(ctx context.Context, tunnelID string) (*TunnelConfigurationVersion, error) {
	var resp APIResponse[json.RawMessage]
	if err := c.get(ctx, fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/configurations", c.accountID, url.PathEscape(tunnelID)), nil, &resp); err != nil {
		return nil, fmt.Errorf("get tunnel configuration: %w", err)
	}
	var out TunnelConfigurationVersion
	if len(resp.Result) > 0 && string(resp.Result) != "null" {
		if err := json.Unmarshal(resp.Result, &out); err != nil {
			return nil, fmt.Errorf("decode tunnel configuration: %w", err)
		}
		var config struct {
			Config json.RawMessage `json:"config"`
		}
		if err := json.Unmarshal(resp.Result, &config); err == nil && string(config.Config) != "null" {
			out.Bytes = len(config.Config)
		}
	}
	return &out, nil
}

// R2Bucket is one R2 bucket as the bucket API returns it.
type R2Bucket struct {
	Name         string `json:"name"`
	CreationDate string `json:"creation_date"`
	Location     string `json:"location,omitempty"`
	Jurisdiction string `json:"jurisdiction,omitempty"`
	StorageClass string `json:"storage_class,omitempty"`
}

// R2CustomDomain is a hostname of one of the account's zones that serves a
// bucket publicly.
type R2CustomDomain struct {
	Domain   string `json:"domain"`
	Enabled  bool   `json:"enabled"`
	ZoneName string `json:"zoneName,omitempty"`
	MinTLS   string `json:"minTLS,omitempty"`
	Status   struct {
		Ownership string `json:"ownership,omitempty"`
		SSL       string `json:"ssl,omitempty"`
	} `json:"status"`
}

// R2ManagedDomain is the bucket's r2.dev development URL.
type R2ManagedDomain struct {
	Domain  string `json:"domain"`
	Enabled bool   `json:"enabled"`
}

func (c *Client) r2BucketPath(name string) string {
	return fmt.Sprintf("/accounts/%s/r2/buckets/%s", c.accountID, url.PathEscape(name))
}

// ListR2Buckets lists every bucket of the account. The endpoint pages by
// cursor.
func (c *Client) ListR2Buckets(ctx context.Context) ([]R2Bucket, error) {
	path := fmt.Sprintf("/accounts/%s/r2/buckets", c.accountID)
	out := []R2Bucket{}
	cursor := ""
	for page := 0; page < estateMaxPages; page++ {
		query := url.Values{"per_page": {"1000"}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		var resp struct {
			Result struct {
				Buckets []R2Bucket `json:"buckets"`
			} `json:"result"`
			ResultInfo struct {
				Cursor string `json:"cursor"`
			} `json:"result_info"`
		}
		if err := c.get(ctx, path, query, &resp); err != nil {
			return nil, fmt.Errorf("list R2 buckets: %w", err)
		}
		out = append(out, resp.Result.Buckets...)
		next := resp.ResultInfo.Cursor
		if next == "" || next == cursor || len(resp.Result.Buckets) == 0 {
			return out, nil
		}
		cursor = next
	}
	return nil, fmt.Errorf("list R2 buckets: more than %d pages", estateMaxPages)
}

// GetR2Bucket reads one bucket of the account.
func (c *Client) GetR2Bucket(ctx context.Context, name string) (*R2Bucket, error) {
	var resp APIResponse[R2Bucket]
	if err := c.get(ctx, c.r2BucketPath(name), nil, &resp); err != nil {
		return nil, fmt.Errorf("get R2 bucket: %w", err)
	}
	return &resp.Result, nil
}

// ListR2CustomDomains lists the custom domains that serve a bucket.
func (c *Client) ListR2CustomDomains(ctx context.Context, name string) ([]R2CustomDomain, error) {
	var resp APIResponse[struct {
		Domains []R2CustomDomain `json:"domains"`
	}]
	if err := c.get(ctx, c.r2BucketPath(name)+"/domains/custom", nil, &resp); err != nil {
		return nil, fmt.Errorf("list R2 custom domains: %w", err)
	}
	if resp.Result.Domains == nil {
		return []R2CustomDomain{}, nil
	}
	return resp.Result.Domains, nil
}

// GetR2ManagedDomain reads whether the bucket's r2.dev URL is on.
func (c *Client) GetR2ManagedDomain(ctx context.Context, name string) (*R2ManagedDomain, error) {
	var resp APIResponse[R2ManagedDomain]
	if err := c.get(ctx, c.r2BucketPath(name)+"/domains/managed", nil, &resp); err != nil {
		return nil, fmt.Errorf("read the r2.dev URL: %w", err)
	}
	return &resp.Result, nil
}

// AccessApp is an Access application as the estate pages read it. Rule
// bodies are kept raw: the page counts them and names their kinds, and never
// needs to understand every selector Cloudflare offers.
type AccessApp struct {
	ID                     string              `json:"id"`
	Name                   string              `json:"name"`
	Type                   string              `json:"type"`
	Domain                 string              `json:"domain,omitempty"`
	SelfHostedDomains      []string            `json:"self_hosted_domains,omitempty"`
	Destinations           []AccessDestination `json:"destinations,omitempty"`
	SessionDuration        string              `json:"session_duration,omitempty"`
	AllowedIdPs            []string            `json:"allowed_idps,omitempty"`
	AutoRedirectToIdentity bool                `json:"auto_redirect_to_identity"`
	AppLauncherVisible     bool                `json:"app_launcher_visible"`
	Policies               []AccessAppPolicy   `json:"policies,omitempty"`
	CreatedAt              *time.Time          `json:"created_at,omitempty"`
	UpdatedAt              *time.Time          `json:"updated_at,omitempty"`
}

// AccessDestination is one public hostname (with optional path) an
// application secures.
type AccessDestination struct {
	Type string `json:"type"`
	URI  string `json:"uri,omitempty"`
}

// AccessAppPolicy is one policy attached to an application.
type AccessAppPolicy struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Decision   string            `json:"decision"`
	Precedence int               `json:"precedence"`
	Reusable   bool              `json:"reusable"`
	Include    []json.RawMessage `json:"include,omitempty"`
	Exclude    []json.RawMessage `json:"exclude,omitempty"`
	Require    []json.RawMessage `json:"require,omitempty"`
}

// ListAccessApps lists every Access application of the account.
func (c *Client) ListAccessApps(ctx context.Context) ([]AccessApp, error) {
	path := fmt.Sprintf("/accounts/%s/access/apps", c.accountID)
	out := []AccessApp{}
	for page := 1; page <= estateMaxPages; page++ {
		query := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}
		var resp APIResponse[[]AccessApp]
		if err := c.get(ctx, path, query, &resp); err != nil {
			return nil, fmt.Errorf("list Access applications: %w", err)
		}
		out = append(out, resp.Result...)
		if done, err := estateLastPage(resp.ResultInfo, page, 100, len(resp.Result), "Access applications"); err != nil || done {
			return out, err
		}
	}
	return nil, fmt.Errorf("list Access applications: more than %d pages", estateMaxPages)
}

// GetAccessApp reads one Access application of the account.
func (c *Client) GetAccessApp(ctx context.Context, appID string) (*AccessApp, error) {
	var resp APIResponse[AccessApp]
	if err := c.get(ctx, fmt.Sprintf("/accounts/%s/access/apps/%s", c.accountID, url.PathEscape(appID)), nil, &resp); err != nil {
		return nil, fmt.Errorf("get Access application: %w", err)
	}
	return &resp.Result, nil
}
