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
	t *testing.T
	// rum is the zone's rum setting ("on" when empty); rumLocked makes it
	// not editable; rumKeep accepts a PATCH but keeps the old value.
	rum       string
	rumLocked bool
	rumKeep   bool
	// rumRefuse answers the rum read with 403; rumWriteError fails the PATCH;
	// rumWriteReturns makes the PATCH store and answer that value instead of
	// the one sent; siteSetsRum makes a site PUT move rum to that value.
	rumRefuse       bool
	rumWriteError   bool
	rumWriteReturns string
	siteSetsRum     string
	sites           []cloudflare.WebAnalyticsSite
	refuse          bool // answer the site list with 403 / code 10000
	keepOn          bool // accept the PUT but leave auto_install on
	emptyPut        bool // accept the PUT and answer with an empty result
	writes          []string
	lastBody        map[string]any
}

func (f *fakeWebAnalytics) serve(w http.ResponseWriter, r *http.Request) {
	write := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	if f.rum == "" {
		f.rum = "on"
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/settings/rum":
		if f.rumRefuse {
			write(http.StatusForbidden, cloudflare.APIResponse[any]{Errors: []cloudflare.APIError{{Code: 10000, Message: "Authentication error"}}})
			return
		}
		write(http.StatusOK, cloudflare.APIResponse[cloudflare.ZoneSetting]{Success: true,
			Result: cloudflare.ZoneSetting{ID: "rum", Value: f.rum, Editable: !f.rumLocked}})
	case r.Method == http.MethodPatch && r.URL.Path == "/zones/z1/settings/rum":
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
		if f.rumWriteError {
			write(http.StatusInternalServerError, cloudflare.APIResponse[any]{Errors: []cloudflare.APIError{{Code: 1000, Message: "internal error"}}})
			return
		}
		var body struct {
			Value string `json:"value"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		switch {
		case f.rumWriteReturns != "":
			f.rum = f.rumWriteReturns
		case !f.rumKeep:
			f.rum = body.Value
		}
		write(http.StatusOK, cloudflare.APIResponse[cloudflare.ZoneSetting]{Success: true,
			Result: cloudflare.ZoneSetting{ID: "rum", Value: f.rum, Editable: true}})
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
		if f.siteSetsRum != "" {
			f.rum = f.siteSetsRum
		}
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
	if data["changes"] != 2 || data["site_tag"] != "s1" {
		t.Fatalf("dry-run data = %v, want two changes (rum and site s1's auto_install)", data)
	}
	if len(fake.writes) != 0 {
		t.Fatalf("the dry run wrote %v", fake.writes)
	}

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || resp.Status != "succeeded" {
		t.Fatalf("apply = %d %q (%s, %v), want 200 succeeded", code, resp.Status, resp.Summary, resp.Warnings)
	}
	want := []string{"PATCH /zones/z1/settings/rum", "PUT /accounts/a/rum/site_info/s1"}
	if len(fake.writes) != 2 || fake.writes[0] != want[0] || fake.writes[1] != want[1] {
		t.Fatalf("writes = %v, want %v: the zone switch first, then the site", fake.writes, want)
	}
	if fake.rum != "off" {
		t.Fatalf("rum = %q after the apply, want off", fake.rum)
	}
	if fake.lastBody["auto_install"] != false || fake.lastBody["zone_tag"] != "z1" || len(fake.lastBody) != 2 {
		t.Fatalf("body = %v, want only auto_install=false and zone_tag=z1", fake.lastBody)
	}

	// Run again: nothing left to do, nothing written.
	again, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || again.Status != "noop" || len(fake.writes) != 2 {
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

	// "on" first: rum is already on, and there is no site to set.
	on, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("on"))
	if code != http.StatusConflict || on.Status != "site_absent" || len(fake.writes) != 0 {
		t.Fatalf("on without a site = %d %q with writes %v, want 409 site_absent and no write", code, on.Status, fake.writes)
	}
	// "off" still switches the zone's rum: that is what the edge follows.
	off, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || off.Status != "succeeded" || len(fake.writes) != 1 || fake.writes[0] != "PATCH /zones/z1/settings/rum" {
		t.Fatalf("off without a site = %d %q with writes %v, want 200 succeeded and one rum PATCH", code, off.Status, fake.writes)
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

// The zone switch is the one the edge follows. If Cloudflare keeps it on, the
// apply fails and does not go on to write the site: half a change reported as
// done is the failure this operation first shipped with.
func TestWebAnalyticsApplyStopsWhenTheZoneSwitchDoesNotMove(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite(), rumKeep: true}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusBadGateway || resp.Status != "provider_apply_failed" {
		t.Fatalf("apply = %d %q, want 502 provider_apply_failed", code, resp.Status)
	}
	if len(fake.writes) != 1 || fake.writes[0] != "PATCH /zones/z1/settings/rum" {
		t.Fatalf("writes = %v, want only the rum PATCH: no site write after the switch did not move", fake.writes)
	}
}

func TestWebAnalyticsApplyRefusesANonEditableZoneSwitch(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite(), rumLocked: true}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusConflict || resp.Status != "not_editable" || len(fake.writes) != 0 {
		t.Fatalf("apply = %d %q with writes %v, want 409 not_editable and no write", code, resp.Status, fake.writes)
	}
}

// The state the first version left behind on the live zone: auto_install
// already off, rum still on. The dry run must plan the rum change.
func TestWebAnalyticsApplyPlansRumWhenOnlyTheSiteIsOff(t *testing.T) {
	sites := injectingSite()
	sites[1].AutoInstall = boolPtr(false)
	fake := &fakeWebAnalytics{sites: sites}
	h := newWebAnalyticsTestHandler(t, fake)

	dry := h.handleProviderCloudflareWebAnalyticsApplyDryRun(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	data := dry.Data.(gin.H)
	if dry.Status != "ready_to_apply" || data["changes"] != 1 {
		t.Fatalf("dry run = %q with %v changes, want ready_to_apply with one change (rum)", dry.Status, data["changes"])
	}
	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || resp.Status != "succeeded" || len(fake.writes) != 1 || fake.rum != "off" {
		t.Fatalf("apply = %d %q with writes %v and rum %q, want 200 succeeded, one write, rum off", code, resp.Status, fake.writes, fake.rum)
	}
}

// A refused rum read names the zone permission, and writes nothing.
func TestWebAnalyticsApplyRefusedRumReadNamesZoneSettings(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite(), rumRefuse: true}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusBadGateway || resp.Status != "provider_read_failed" || len(fake.writes) != 0 {
		t.Fatalf("apply = %d %q with writes %v, want 502 provider_read_failed and no write", code, resp.Status, fake.writes)
	}
	if len(resp.Next) == 0 || !strings.Contains(resp.Next[0], "Zone Settings") {
		t.Fatalf("next = %v, want the Zone Settings permission named", resp.Next)
	}
}

// A rum PATCH that errors stops the apply before the site.
func TestWebAnalyticsApplyRumWriteErrorStopsBeforeTheSite(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite(), rumWriteError: true}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusBadGateway || resp.Status != "provider_apply_failed" || len(fake.writes) != 1 {
		t.Fatalf("apply = %d %q with writes %v, want 502 provider_apply_failed after the rum PATCH only", code, resp.Status, fake.writes)
	}
}

// Cloudflare couples the fields: a site write that moves rum away from "on"
// must not read as success when injection was asked for.
func TestWebAnalyticsApplyReadsRumAgainAfterTheSiteWrite(t *testing.T) {
	sites := injectingSite()
	sites[1].AutoInstall = boolPtr(false)
	fake := &fakeWebAnalytics{sites: sites, rum: "off", siteSetsRum: "manual"}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("on"))
	if code != http.StatusBadGateway || resp.Status != "provider_apply_failed" {
		t.Fatalf("apply = %d %q, want 502 provider_apply_failed when the site write moved rum off \"on\"", code, resp.Status)
	}
}

// The live case of 2026-12-19: switching off, the site write leaves rum at
// "manual". Nothing is injected then, so the apply succeeded.
func TestWebAnalyticsApplyManualAfterTheSiteWriteIsOff(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite(), siteSetsRum: "manual"}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || resp.Status != "succeeded" {
		t.Fatalf("apply = %d %q %v, want 200 succeeded: manual means nothing is injected", code, resp.Status, resp.Warnings)
	}
}

// Cloudflare may answer the rum PATCH itself with "manual" (its API lists
// Manual as a reply). Switching off, that is success.
func TestWebAnalyticsApplyRumWriteAnsweringManualIsOff(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite(), rumWriteReturns: "manual"}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || resp.Status != "succeeded" || len(fake.writes) != 2 {
		t.Fatalf("apply = %d %q with writes %v, want 200 succeeded with both writes", code, resp.Status, fake.writes)
	}
}

// The re-read guard on the off path: a site write that moves rum back to "on"
// fails the apply.
func TestWebAnalyticsApplyOffFailsWhenTheSiteWriteTurnsRumOn(t *testing.T) {
	fake := &fakeWebAnalytics{sites: injectingSite(), siteSetsRum: "on"}
	h := newWebAnalyticsTestHandler(t, fake)

	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusBadGateway || resp.Status != "provider_apply_failed" {
		t.Fatalf("apply = %d %q, want 502 provider_apply_failed when the site write turned rum back on", code, resp.Status)
	}
}

// The state left live after the fix: rum "manual", auto_install off. "off"
// has nothing to do; the dry run must say so instead of proposing manual→off.
func TestWebAnalyticsApplyManualAndSnippetModeIsAlreadyOff(t *testing.T) {
	sites := injectingSite()
	sites[1].AutoInstall = boolPtr(false)
	fake := &fakeWebAnalytics{sites: sites, rum: "Manual"}
	h := newWebAnalyticsTestHandler(t, fake)

	dry := h.handleProviderCloudflareWebAnalyticsApplyDryRun(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if dry.Status != "ready_to_apply" || dry.Data.(gin.H)["changes"] != 0 || len(dry.Warnings) != 0 {
		t.Fatalf("dry run = %q, %v change(s), warnings %v; want ready_to_apply with 0 changes and no warning", dry.Status, dry.Data.(gin.H)["changes"], dry.Warnings)
	}
	resp, code := h.handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusOK || resp.Status != "noop" || len(fake.writes) != 0 {
		t.Fatalf("apply = %d %q with writes %v, want 200 noop and no write", code, resp.Status, fake.writes)
	}
}

// "manual" is named, and a value outside on/off/manual is a read failure.
func TestWebAnalyticsApplyRumValues(t *testing.T) {
	manual := &fakeWebAnalytics{sites: injectingSite(), rum: "Manual"}
	dry := newWebAnalyticsTestHandler(t, manual).handleProviderCloudflareWebAnalyticsApplyDryRun(t.Context(), webAnalyticsOp, webAnalyticsReq("on"))
	if dry.Status != "ready_to_apply" || len(dry.Warnings) == 0 || !strings.Contains(dry.Warnings[0], "manual") {
		t.Fatalf("manual, on: %q %v, want ready_to_apply with a warning naming manual", dry.Status, dry.Warnings)
	}
	odd := &fakeWebAnalytics{sites: injectingSite(), rum: "maybe"}
	resp, code := newWebAnalyticsTestHandler(t, odd).handleProviderCloudflareWebAnalyticsApply(t.Context(), webAnalyticsOp, webAnalyticsReq("off"))
	if code != http.StatusBadGateway || resp.Status != "provider_read_failed" || len(odd.writes) != 0 {
		t.Fatalf("unrecognised rum = %d %q with writes %v, want 502 provider_read_failed and no write", code, resp.Status, odd.writes)
	}
}

// Turning injection on for a site that is not measuring is warned about.
func TestWebAnalyticsApplyWarnsOnForASiteNotMeasuring(t *testing.T) {
	sites := injectingSite()
	sites[1].Ruleset.Enabled = false
	fake := &fakeWebAnalytics{sites: sites, rum: "off"}
	dry := newWebAnalyticsTestHandler(t, fake).handleProviderCloudflareWebAnalyticsApplyDryRun(t.Context(), webAnalyticsOp, webAnalyticsReq("on"))
	if dry.Status != "ready_to_apply" || len(dry.Warnings) == 0 || !strings.Contains(dry.Warnings[0], "not measuring") {
		t.Fatalf("dry run = %q %v, want a warning that the site is not measuring", dry.Status, dry.Warnings)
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
