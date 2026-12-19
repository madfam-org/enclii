package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/services"
)

// fakeWebAnalytics is a Cloudflare API holding one zone (site.example) and the
// account's Web Analytics sites. It records every write.
type fakeWebAnalytics struct {
	t        *testing.T
	sites    []cloudflare.WebAnalyticsSite
	refuse   bool // answer the site list with 403 / code 10000
	keepOn   bool // accept the PUT but leave auto_install on
	emptyPut bool // accept the PUT and answer with an empty result
	writes   []string
	lastBody map[string]any
}

func (f *fakeWebAnalytics) serve(w http.ResponseWriter, r *http.Request) {
	write := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/zones":
		zones := []cloudflare.Zone{{ID: "z1", Name: "site.example", Status: "active"}}
		write(http.StatusOK, cloudflare.APIResponse[[]cloudflare.Zone]{
			Success: true, Result: zones,
			ResultInfo: &cloudflare.ResultInfo{Page: 1, PerPage: 50, TotalPages: 1, Count: 1, TotalCount: 1},
		})
	case r.Method == http.MethodGet && r.URL.Path == "/accounts/a/rum/site_info/list":
		if f.refuse {
			write(http.StatusForbidden, cloudflare.APIResponse[any]{Errors: []cloudflare.APIError{{Code: 10000, Message: "Authentication error"}}})
			return
		}
		write(http.StatusOK, cloudflare.APIResponse[[]cloudflare.WebAnalyticsSite]{Success: true, Result: f.sites})
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/accounts/a/rum/site_info/"):
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		f.lastBody = map[string]any{}
		_ = json.Unmarshal(body, &f.lastBody)
		tag := strings.TrimPrefix(r.URL.Path, "/accounts/a/rum/site_info/")
		if f.emptyPut {
			write(http.StatusOK, map[string]any{"success": true, "errors": []any{}, "messages": []any{}, "result": map[string]any{}})
			return
		}
		for i := range f.sites {
			if f.sites[i].SiteTag == tag {
				if v, ok := f.lastBody["auto_install"].(bool); ok && !f.keepOn {
					f.sites[i].AutoInstall = &v
				}
				write(http.StatusOK, cloudflare.APIResponse[cloudflare.WebAnalyticsSite]{Success: true, Result: f.sites[i]})
				return
			}
		}
		write(http.StatusNotFound, cloudflare.APIResponse[any]{Errors: []cloudflare.APIError{{Code: 1001, Message: "site not found"}}})
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		write(http.StatusNotImplemented, cloudflare.APIResponse[any]{})
	}
}

func newWebAnalyticsTestHandler(t *testing.T, fake *fakeWebAnalytics) *Handler {
	t.Helper()
	fake.t = t
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := cloudflare.NewClient(&cloudflare.Config{APIToken: "t", AccountID: "a", ZoneID: "z", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	return &Handler{domainSyncService: services.NewDomainSyncService(client, nil, logger)}
}

const webAnalyticsOp = "providers.cloudflare.web-analytics-apply"

func injectingSite() []cloudflare.WebAnalyticsSite {
	return []cloudflare.WebAnalyticsSite{
		{SiteTag: "other", AutoInstall: boolPtr(true), Ruleset: &cloudflare.WebAnalyticsSiteRuleset{Enabled: true, ZoneTag: "elsewhere"}},
		{SiteTag: "s1", AutoInstall: boolPtr(true), Ruleset: &cloudflare.WebAnalyticsSiteRuleset{Enabled: true, ZoneTag: "z1"}},
	}
}

func webAnalyticsReq(injection string) operatorOperationRequest {
	return operatorOperationRequest{Args: map[string]string{"target": "site.example", "injection": injection}}
}

// TestWebAnalyticsApplyExecutesThePlanTheDryRunShowed is the contract of every
// *-apply verb: the dry run writes nothing, and the apply writes exactly the
// one field the dry run planned, on the zone's own site.
func TestWebAnalyticsApplyExecutesThePlanTheDryRunShowed(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite()}
	h := newWebAnalyticsTestHandler(t, fake)

	dry := h.handleProviderCloudflareWebAnalyticsApplyDryRun(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if dry.Status != "ready_to_apply" {
		t.Fatalf("dry-run status = %q (%s), want ready_to_apply", dry.Status, dry.Summary)
	}
	data := dry.Data.(gin.H)
	if data["changes"] != 1 || data["site_tag"] != "s1" {
		t.Fatalf("dry-run data = %v, want one change on site s1", data)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("the dry run wrote %v", fake.writes)
	}

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || resp.Status != "succeeded" {
		t.Fatalf("apply = %d %q (%s, %v), want 200 succeeded", code, resp.Status, resp.Summary, resp.Warnings)
	}
	if len(fake.writes) != 1 || fake.writes[0] != "PUT /accounts/a/rum/site_info/s1" {
		t.Fatalf("writes = %v, want one PUT to site s1", fake.writes)
	}
	if fake.lastBody["auto_install"] != false || fake.lastBody["zone_tag"] != "z1" || len(fake.lastBody) != 2 {
		t.Fatalf("body = %v, want only auto_install=false and zone_tag=z1", fake.lastBody)
	}

	// Run again: nothing left to do, nothing written.
	again, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || again.Status != "noop" || len(fake.writes) != 1 {
		t.Fatalf("second apply = %d %q with writes %v, want 200 noop and no new write", code, again.Status, fake.writes)
	}
}

// Cloudflare accepting the request but keeping the value is a failure, not a
// success: the operation reports what Cloudflare says, not what it asked for.
func TestWebAnalyticsApplyReportsADivergedWrite(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite(), keepOn: true}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusBadGateway || resp.Status != "provider_apply_failed" || len(resp.Warnings) == 0 {
		t.Fatalf("apply = %d %q %v, want 502 provider_apply_failed with a warning", code, resp.Status, resp.Warnings)
	}
}

// A token without Account Settings is refused by Cloudflare. That must read as
// a failed read naming the permission, never as "no site, nothing injected".
func TestWebAnalyticsApplyRefusedTokenNamesThePermission(t *testing.T) {
	fake := &fakeWebAnalytics{refuse: true}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusBadGateway || resp.Status != "provider_read_failed" {
		t.Fatalf("apply = %d %q, want 502 provider_read_failed", code, resp.Status)
	}
	if len(resp.Next) == 0 || !strings.Contains(resp.Next[0], "Account Settings") {
		t.Fatalf("next = %v, want the missing Account Settings permission named", resp.Next)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("a refused read must not lead to a write: %v", fake.writes)
	}
}

// No site for the zone: "off" is already true; "on" is refused because this
// operation does not create sites.
func TestWebAnalyticsApplyWithoutASite(t *testing.T) {
	fake := &fakeWebAnalytics{sites: []cloudflare.WebAnalyticsSite{}}
	h := newWebAnalyticsTestHandler(t, fake)

	off, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || off.Status != "noop" {
		t.Fatalf("off without a site = %d %q, want 200 noop", code, off.Status)
	}
	on, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("on"))
	if code != http.StatusConflict || on.Status != "site_absent" {
		t.Fatalf("on without a site = %d %q, want 409 site_absent", code, on.Status)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("writes = %v, want none", fake.writes)
	}
}

// A 200 whose result does not carry auto_install confirms nothing. Decoded
// into a plain bool it would read as false, the "off" asked for, and the
// apply would report a success Cloudflare never stated.
func TestWebAnalyticsApplyAnUnconfirmedWriteIsNotASuccess(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite(), emptyPut: true}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusBadGateway || resp.Status != "provider_apply_unverified" {
		t.Fatalf("apply = %d %q, want 502 provider_apply_unverified", code, resp.Status)
	}
}

// A site listed without auto_install is unknown, not off: no plan, no write.
func TestWebAnalyticsApplyUnknownStateIsAReadFailure(t *testing.T) {
	sites := injectingSite()
	sites[1].AutoInstall = nil
	fake := &fakeWebAnalytics{sites: sites}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusBadGateway || resp.Status != "provider_read_failed" || len(fake.writes) != 0 {
		t.Fatalf("apply = %d %q with writes %v, want 502 provider_read_failed and no write", code, resp.Status, fake.writes)
	}
}

// The switch covers the whole zone, so a subdomain target is refused rather
// than silently widened to its zone.
func TestWebAnalyticsApplyRefusesASubdomain(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite()}
	h := newWebAnalyticsTestHandler(t, fake)

	req := operatorOperationRequest{Args: map[string]string{"target": "www.site.example", "injection": "off"}}
	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, req)
	if code != http.StatusBadRequest || resp.Status != "invalid_request" || len(fake.writes) != 0 {
		t.Fatalf("apply = %d %q with writes %v, want 400 invalid_request and no write", code, resp.Status, fake.writes)
	}
}

func TestWebAnalyticsApplyValidatesArgs(t *testing.T) {
	h := newWebAnalyticsTestHandler(t, &fakeWebAnalytics{sites: injectingSite()})
	for name, req := range map[string]operatorOperationRequest{
		"no target":    {Args: map[string]string{"injection": "off"}},
		"no injection": {Args: map[string]string{"target": "site.example"}},
		"bad value":    {Args: map[string]string{"target": "site.example", "injection": "disabled"}},
	} {
		resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, req)
		if code != http.StatusBadRequest || resp.Status != "invalid_request" {
			t.Errorf("%s: %d %q, want 400 invalid_request", name, code, resp.Status)
		}
	}
}
