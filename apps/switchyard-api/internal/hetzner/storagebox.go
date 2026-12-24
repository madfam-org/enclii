// Package hetzner is a small client for the Storage Box part of the Hetzner
// API (https://api.hetzner.com/v1, the API that replaced the Robot webservice
// for Storage Boxes). It covers only what Enclii's Storage Box page and its
// operations use: reading a box, its snapshots, subaccounts and folders,
// creating a manual snapshot, changing delete protection, enabling or
// changing the automatic snapshot plan, and creating a writer's subaccount.
//
// Authentication is a Hetzner Console project API token. Hetzner offers no
// API that mints such a token, so the client never creates one; callers read
// it from Vault at request time.
package hetzner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the Hetzner API base for Storage Boxes.
const DefaultBaseURL = "https://api.hetzner.com/v1"

// maxResponseBytes bounds a response body. A Storage Box listing is a few
// kilobytes; anything near this is not a response this client understands.
const maxResponseBytes = 4 << 20

// Client calls the Hetzner API with one project token.
type Client struct {
	token      string
	baseURL    string
	httpClient *http.Client
}

// NewClient returns a client for baseURL (DefaultBaseURL when empty).
func NewClient(token, baseURL string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		token:      strings.TrimSpace(token),
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

// StorageBoxType is the product a box is (BX11, BX21, ...).
type StorageBoxType struct {
	ID                     int64   `json:"id"`
	Name                   string  `json:"name"`
	Description            string  `json:"description"`
	SnapshotLimit          *int64  `json:"snapshot_limit"`
	AutomaticSnapshotLimit *int64  `json:"automatic_snapshot_limit"`
	SubaccountsLimit       int64   `json:"subaccounts_limit"`
	Size                   int64   `json:"size"`
	Deprecation            *Expiry `json:"deprecation"`
}

// Expiry describes a deprecation.
type Expiry struct {
	Announced        string `json:"announced"`
	UnavailableAfter string `json:"unavailable_after"`
}

// Location is where a box lives.
type Location struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Country     string `json:"country"`
	City        string `json:"city"`
	NetworkZone string `json:"network_zone"`
}

// AccessSettings are the subsystems a box or subaccount exposes.
type AccessSettings struct {
	ReachableExternally bool  `json:"reachable_externally"`
	SambaEnabled        bool  `json:"samba_enabled"`
	SSHEnabled          bool  `json:"ssh_enabled"`
	WebDAVEnabled       bool  `json:"webdav_enabled"`
	ZFSEnabled          *bool `json:"zfs_enabled,omitempty"`
	ReadOnly            *bool `json:"readonly,omitempty"`
}

// SnapshotPlan is the automatic snapshot schedule (UTC).
type SnapshotPlan struct {
	MaxSnapshots int64  `json:"max_snapshots"`
	Minute       int64  `json:"minute"`
	Hour         int64  `json:"hour"`
	DayOfWeek    *int64 `json:"day_of_week"`
	DayOfMonth   *int64 `json:"day_of_month"`
}

// Protection is the delete protection of a box.
type Protection struct {
	Delete bool `json:"delete"`
}

// StorageBoxStats is the box's current disk usage in bytes.
type StorageBoxStats struct {
	Size          int64 `json:"size"`
	SizeData      int64 `json:"size_data"`
	SizeSnapshots int64 `json:"size_snapshots"`
}

// StorageBox is one box as the API returns it.
type StorageBox struct {
	ID             int64             `json:"id"`
	Name           string            `json:"name"`
	StorageBoxType StorageBoxType    `json:"storage_box_type"`
	Location       Location          `json:"location"`
	AccessSettings AccessSettings    `json:"access_settings"`
	SnapshotPlan   *SnapshotPlan     `json:"snapshot_plan"`
	Protection     Protection        `json:"protection"`
	Labels         map[string]string `json:"labels"`
	Status         string            `json:"status"`
	Username       *string           `json:"username"`
	Server         *string           `json:"server"`
	System         *string           `json:"system"`
	Stats          StorageBoxStats   `json:"stats"`
	Created        string            `json:"created"`
}

// SnapshotStats is the storage a snapshot holds.
type SnapshotStats struct {
	Size           int64 `json:"size"`
	SizeFilesystem int64 `json:"size_filesystem"`
}

// Snapshot is one snapshot of a box.
type Snapshot struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Labels      map[string]string `json:"labels"`
	Stats       SnapshotStats     `json:"stats"`
	IsAutomatic bool              `json:"is_automatic"`
	Created     string            `json:"created"`
}

// Subaccount is one subaccount of a box. Server is the subaccount's own FQDN.
type Subaccount struct {
	ID             int64             `json:"id"`
	Name           string            `json:"name"`
	Username       string            `json:"username"`
	Server         string            `json:"server"`
	HomeDirectory  string            `json:"home_directory"`
	AccessSettings AccessSettings    `json:"access_settings"`
	Description    string            `json:"description"`
	Labels         map[string]string `json:"labels"`
	Created        string            `json:"created"`
}

// Action is an asynchronous Hetzner action. Status is running, success or
// error.
type Action struct {
	ID       int64        `json:"id"`
	Command  string       `json:"command"`
	Status   string       `json:"status"`
	Progress int64        `json:"progress"`
	Started  string       `json:"started"`
	Finished string       `json:"finished"`
	Error    *ActionError `json:"error,omitempty"`
}

// ActionError is why an action ended in error.
type ActionError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// APIError is a non-2xx answer from the Hetzner API.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("hetzner API answered HTTP %d (%s): %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("hetzner API answered HTTP %d", e.StatusCode)
}

// Unauthorized reports whether the token was refused or lacks the permission.
func (e *APIError) Unauthorized() bool {
	return e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden
}

// NotFound reports whether the resource does not exist for this token.
func (e *APIError) NotFound() bool {
	return e.StatusCode == http.StatusNotFound
}

// IsUnauthorized reports whether err is an APIError that refused the token.
func IsUnauthorized(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Unauthorized()
}

// IsNotFound reports whether err is an APIError for a missing resource.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.NotFound()
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	if c == nil || c.token == "" {
		return errors.New("hetzner API token is not configured")
	}
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode hetzner request: %w", err)
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return fmt.Errorf("build hetzner request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("hetzner API %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("read hetzner response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{StatusCode: resp.StatusCode}
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &envelope) == nil {
			apiErr.Code = envelope.Error.Code
			apiErr.Message = envelope.Error.Message
		}
		return apiErr
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode hetzner response for %s %s: %w", method, path, err)
	}
	return nil
}

type pagination struct {
	Meta struct {
		Pagination struct {
			NextPage *int `json:"next_page"`
		} `json:"pagination"`
	} `json:"meta"`
}

// maxPages bounds a listing. At 50 per page this is 1,000 boxes or
// snapshots, far past any Storage Box product's limits.
const maxPages = 20

// ListStorageBoxes lists every box the token's project holds.
func (c *Client) ListStorageBoxes(ctx context.Context) ([]StorageBox, error) {
	var all []StorageBox
	page := 1
	for i := 0; i < maxPages; i++ {
		var resp struct {
			pagination
			StorageBoxes []StorageBox `json:"storage_boxes"`
		}
		query := url.Values{"page": {strconv.Itoa(page)}, "per_page": {"50"}}
		if err := c.do(ctx, http.MethodGet, "/storage_boxes", query, nil, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.StorageBoxes...)
		if resp.Meta.Pagination.NextPage == nil {
			return all, nil
		}
		page = *resp.Meta.Pagination.NextPage
	}
	return all, fmt.Errorf("hetzner storage box listing exceeded %d pages", maxPages)
}

// GetStorageBox reads one box.
func (c *Client) GetStorageBox(ctx context.Context, id int64) (*StorageBox, error) {
	var resp struct {
		StorageBox StorageBox `json:"storage_box"`
	}
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/storage_boxes/%d", id), nil, nil, &resp); err != nil {
		return nil, err
	}
	return &resp.StorageBox, nil
}

// ListSnapshots lists a box's snapshots, manual and automatic.
func (c *Client) ListSnapshots(ctx context.Context, id int64) ([]Snapshot, error) {
	var resp struct {
		Snapshots []Snapshot `json:"snapshots"`
	}
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/storage_boxes/%d/snapshots", id), nil, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Snapshots, nil
}

// ListSubaccounts lists a box's subaccounts.
func (c *Client) ListSubaccounts(ctx context.Context, id int64) ([]Subaccount, error) {
	var resp struct {
		Subaccounts []Subaccount `json:"subaccounts"`
	}
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/storage_boxes/%d/subaccounts", id), nil, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Subaccounts, nil
}

// ListFolders lists the folder names under path ("" is the box's root). The
// API returns names only, with no sizes or modification times.
func (c *Client) ListFolders(ctx context.Context, id int64, path string) ([]string, error) {
	var resp struct {
		Folders []string `json:"folders"`
	}
	var query url.Values
	if strings.TrimSpace(path) != "" {
		query = url.Values{"path": {path}}
	}
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/storage_boxes/%d/folders", id), query, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Folders, nil
}

// CreateSnapshot starts a manual snapshot. Hetzner answers with the snapshot
// it is creating and the action doing it.
func (c *Client) CreateSnapshot(ctx context.Context, id int64, description string, labels map[string]string) (*Snapshot, *Action, error) {
	body := map[string]any{}
	if description != "" {
		body["description"] = description
	}
	if len(labels) > 0 {
		body["labels"] = labels
	}
	var resp struct {
		Snapshot *Snapshot `json:"snapshot"`
		Action   *Action   `json:"action"`
	}
	if err := c.do(ctx, http.MethodPost, fmt.Sprintf("/storage_boxes/%d/snapshots", id), nil, body, &resp); err != nil {
		return nil, nil, err
	}
	return resp.Snapshot, resp.Action, nil
}

// EnableSnapshotPlan sets the box's automatic snapshot plan. A box has at most
// one plan: Hetzner deletes the existing plan before it sets up this one, so
// the same call enables a plan or changes it. DayOfWeek and DayOfMonth are
// sent as null when nil (every day). Snapshots already taken are not touched
// by the call itself, but once the plan runs Hetzner deletes the oldest
// automatic snapshots beyond MaxSnapshots.
func (c *Client) EnableSnapshotPlan(ctx context.Context, id int64, plan SnapshotPlan) (*Action, error) {
	var resp struct {
		Action *Action `json:"action"`
	}
	if err := c.do(ctx, http.MethodPost, fmt.Sprintf("/storage_boxes/%d/actions/enable_snapshot_plan", id), nil, plan, &resp); err != nil {
		return nil, err
	}
	return resp.Action, nil
}

// SubaccountAccess is the access settings a subaccount is created with. Every
// field is sent, so nothing is left to Hetzner's defaults.
type SubaccountAccess struct {
	ReachableExternally bool `json:"reachable_externally"`
	SambaEnabled        bool `json:"samba_enabled"`
	SSHEnabled          bool `json:"ssh_enabled"`
	WebDAVEnabled       bool `json:"webdav_enabled"`
	ReadOnly            bool `json:"readonly"`
}

// CreateSubaccountRequest is the body of POST /storage_boxes/{id}/subaccounts.
// HomeDirectory is relative to the box's root (no leading slash) and is
// created if missing. Password must meet Hetzner's password policy.
type CreateSubaccountRequest struct {
	HomeDirectory  string            `json:"home_directory"`
	Password       string            `json:"password"`
	Name           string            `json:"name,omitempty"`
	Description    string            `json:"description,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
	AccessSettings SubaccountAccess  `json:"access_settings"`
}

// CreateSubaccount creates a subaccount. Hetzner answers with the new
// subaccount's id and the action creating it.
func (c *Client) CreateSubaccount(ctx context.Context, boxID int64, req CreateSubaccountRequest) (int64, *Action, error) {
	var resp struct {
		Subaccount struct {
			ID int64 `json:"id"`
		} `json:"subaccount"`
		Action *Action `json:"action"`
	}
	if err := c.do(ctx, http.MethodPost, fmt.Sprintf("/storage_boxes/%d/subaccounts", boxID), nil, req, &resp); err != nil {
		return 0, nil, err
	}
	return resp.Subaccount.ID, resp.Action, nil
}

// GetSubaccount reads one subaccount.
func (c *Client) GetSubaccount(ctx context.Context, boxID, subaccountID int64) (*Subaccount, error) {
	var resp struct {
		Subaccount Subaccount `json:"subaccount"`
	}
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/storage_boxes/%d/subaccounts/%d", boxID, subaccountID), nil, nil, &resp); err != nil {
		return nil, err
	}
	return &resp.Subaccount, nil
}

// GetAction reads a Storage Box action.
func (c *Client) GetAction(ctx context.Context, actionID int64) (*Action, error) {
	var resp struct {
		Action Action `json:"action"`
	}
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/storage_boxes/actions/%d", actionID), nil, nil, &resp); err != nil {
		return nil, err
	}
	return &resp.Action, nil
}

// WaitAction polls an action every interval until it is no longer running or
// ctx ends. A running action when ctx ends is returned without an error.
func (c *Client) WaitAction(ctx context.Context, action *Action, interval time.Duration) (*Action, error) {
	current := action
	for current != nil && current.Status == "running" {
		select {
		case <-ctx.Done():
			return current, nil
		case <-time.After(interval):
		}
		next, err := c.GetAction(ctx, current.ID)
		if err != nil {
			if ctx.Err() != nil {
				return current, nil
			}
			return current, err
		}
		current = next
	}
	return current, nil
}

// ChangeProtection turns delete protection on or off.
func (c *Client) ChangeProtection(ctx context.Context, id int64, deleteProtected bool) (*Action, error) {
	var resp struct {
		Action *Action `json:"action"`
	}
	body := map[string]any{"delete": deleteProtected}
	if err := c.do(ctx, http.MethodPost, fmt.Sprintf("/storage_boxes/%d/actions/change_protection", id), nil, body, &resp); err != nil {
		return nil, err
	}
	return resp.Action, nil
}
