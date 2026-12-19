package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"github.com/sirupsen/logrus"
)

// Web Analytics (RUM) sites.
//
// WHY THIS FILE EXISTS
// --------------------
// Cloudflare turns Web Analytics on by default for proxied zones and injects its
// beacon (static.cloudflareinsights.com/beacon.min.js) into every HTML response
// a browser receives. A site with a strict Content-Security-Policy blocks the
// script, so every page logs a CSP error and the beacon measures nothing.
// A managed client site hit exactly this on 2026-12-18.
//
// Two fields decide it. The edge follows the ZONE setting `rum`
// (/zones/{id}/settings/rum: on, off or manual), which the generic
// GetZoneSetting/SetZoneSetting read and write. This file covers the other: the
// account's Web Analytics site for the zone, whose `auto_install` is the mode
// the dashboard lists ("Automatic setup" or "JS Snippet installation"):
//
//	GET /accounts/{account_id}/rum/site_info/list      (Account Settings Read)
//	PUT /accounts/{account_id}/rum/site_info/{site_tag} (Account Settings Write)
//
// Writing auto_install alone does NOT stop the injection: on 2026-12-19 it read
// false for 28 minutes while the zone's rum stayed "on" and every page still
// carried the beacon. auto_install is the only field this client writes.

// WebAnalyticsSite is one entry from the account's Web Analytics site list.
//
// The site token and the encoded snippet are deliberately not decoded: nothing
// here needs them, and an operator response that echoes them would copy them
// into audit logs for no reason.
//
// AutoInstall is a pointer because the API marks it optional. Decoded into a
// plain bool, a reply that leaves it out reads as false, which is exactly the
// "off" an operator asked for: a write Cloudflare never confirmed would report
// success.
type WebAnalyticsSite struct {
	SiteTag     string                   `json:"site_tag"`
	AutoInstall *bool                    `json:"auto_install,omitempty"`
	Created     string                   `json:"created,omitempty"`
	Ruleset     *WebAnalyticsSiteRuleset `json:"ruleset,omitempty"`
}

// WebAnalyticsSiteRuleset ties a site to the zone it measures.
type WebAnalyticsSiteRuleset struct {
	ID       string `json:"id,omitempty"`
	Enabled  bool   `json:"enabled"`
	ZoneTag  string `json:"zone_tag,omitempty"`
	ZoneName string `json:"zone_name,omitempty"`
}

// ZoneTag returns the zone the site belongs to, or "" for a site that is not
// tied to a zone (a gray-clouded host measured with a manual snippet).
func (s WebAnalyticsSite) ZoneTag() string {
	if s.Ruleset == nil {
		return ""
	}
	return s.Ruleset.ZoneTag
}

// ErrWebAnalyticsSiteNotFound is returned by FindWebAnalyticsSiteForZone when
// the account's site list, read completely, holds no site for the zone. Like
// ErrZoneNotFound it is the ONLY signal for that case: a read that failed or
// could not be completed is returned as an error, never as "absent".
var ErrWebAnalyticsSiteNotFound = errors.New("cloudflare: no Web Analytics site for zone")

// ListWebAnalyticsSites reads every Web Analytics site of the account.
func (c *Client) ListWebAnalyticsSites(ctx context.Context) ([]WebAnalyticsSite, error) {
	if c.accountID == "" {
		return nil, fmt.Errorf("cloudflare: account id is required to list Web Analytics sites")
	}

	var all []WebAnalyticsSite
	page := 1
	perPage := 50
	path := fmt.Sprintf("/accounts/%s/rum/site_info/list", c.accountID)

	for {
		query := url.Values{}
		query.Set("page", fmt.Sprintf("%d", page))
		query.Set("per_page", fmt.Sprintf("%d", perPage))

		var resp APIResponse[[]WebAnalyticsSite]
		if err := c.get(ctx, path, query, &resp); err != nil {
			return nil, fmt.Errorf("failed to list Web Analytics sites: %w", err)
		}
		if !resp.Success {
			if len(resp.Errors) > 0 {
				return nil, fmt.Errorf("API error listing Web Analytics sites: %s", resp.Errors[0].Message)
			}
			return nil, fmt.Errorf("unknown API error listing Web Analytics sites")
		}

		all = append(all, resp.Result...)

		// estateLastPage, not lastPage: when total_pages is null the list
		// still carries total_count, which proves where the listing ends.
		done, err := estateLastPage(resp.ResultInfo, page, perPage, len(resp.Result), "Web Analytics site listing")
		if err != nil {
			return nil, err
		}
		if done {
			break
		}
		page++
	}

	return all, nil
}

// FindWebAnalyticsSiteForZone returns the account's Web Analytics site for a
// zone. More than one site for the same zone is reported as an error rather
// than resolved by picking one: writing to the wrong site would leave the
// injection on while reporting it off.
func (c *Client) FindWebAnalyticsSiteForZone(ctx context.Context, zoneID string) (*WebAnalyticsSite, error) {
	if zoneID == "" {
		return nil, fmt.Errorf("cloudflare: zone id is required to find a Web Analytics site")
	}
	sites, err := c.ListWebAnalyticsSites(ctx)
	if err != nil {
		return nil, err
	}

	var found []WebAnalyticsSite
	for _, site := range sites {
		if site.ZoneTag() == zoneID {
			found = append(found, site)
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("%w: %s", ErrWebAnalyticsSiteNotFound, zoneID)
	case 1:
		return &found[0], nil
	default:
		return nil, fmt.Errorf("cloudflare: %d Web Analytics sites are tied to zone %s; refusing to choose one", len(found), zoneID)
	}
}

// SetWebAnalyticsAutoInstall turns Cloudflare's automatic beacon injection on
// or off for one site and returns the site as Cloudflare reports it afterwards.
//
// The body names the zone as well as auto_install. The update endpoint is a
// PUT, and sending the zone keeps the site tied to it whatever the endpoint
// does with fields left out. No other field is sent. Cloudflare's docs do not
// say whether a PUT keeps fields it is not sent (the EU exclusion `lite` is
// not even readable from the list), so callers compare what they can read
// before and after.
func (c *Client) SetWebAnalyticsAutoInstall(ctx context.Context, siteTag, zoneID string, autoInstall bool) (*WebAnalyticsSite, error) {
	if c.accountID == "" {
		return nil, fmt.Errorf("cloudflare: account id is required to update a Web Analytics site")
	}
	if siteTag == "" {
		return nil, fmt.Errorf("cloudflare: site tag is required to update a Web Analytics site")
	}
	if zoneID == "" {
		return nil, fmt.Errorf("cloudflare: zone id is required to update a Web Analytics site")
	}

	payload := struct {
		AutoInstall bool   `json:"auto_install"`
		ZoneTag     string `json:"zone_tag"`
	}{AutoInstall: autoInstall, ZoneTag: zoneID}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal Web Analytics site update: %w", err)
	}

	var resp APIResponse[WebAnalyticsSite]
	path := fmt.Sprintf("/accounts/%s/rum/site_info/%s", c.accountID, siteTag)
	if err := c.put(ctx, path, bytes.NewReader(body), &resp); err != nil {
		return nil, fmt.Errorf("failed to update Web Analytics site %s: %w", siteTag, err)
	}
	if !resp.Success {
		if len(resp.Errors) > 0 {
			return nil, fmt.Errorf("API error updating Web Analytics site %s: %s", siteTag, resp.Errors[0].Message)
		}
		return nil, fmt.Errorf("unknown API error updating Web Analytics site %s", siteTag)
	}

	logrus.WithFields(logrus.Fields{
		"site_tag": siteTag,
		"zone_id":  zoneID,
	}).Info("Updated Cloudflare Web Analytics site")

	return &resp.Result, nil
}
