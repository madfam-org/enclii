package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
)

func waSite(tag, zoneTag string, autoInstall bool) WebAnalyticsSite {
	return WebAnalyticsSite{SiteTag: tag, AutoInstall: &autoInstall, Ruleset: &WebAnalyticsSiteRuleset{Enabled: true, ZoneTag: zoneTag}}
}

// TestFindWebAnalyticsSiteForZoneReadsEveryPage pins the account-level path and
// that the match is by the ruleset's zone, across pages: a site on page two must
// be found, or the operation would report "nothing injected" for a zone that is
// still injecting.
func TestFindWebAnalyticsSiteForZoneReadsEveryPage(t *testing.T) {
	var paths []string
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path+"?page="+r.URL.Query().Get("page"))
		if r.URL.Query().Get("page") == "1" {
			writeJSON(t, w, http.StatusOK, APIResponse[[]WebAnalyticsSite]{
				Success: true, Result: []WebAnalyticsSite{waSite("s1", "other", true)},
				ResultInfo: &ResultInfo{Page: 1, PerPage: 50, TotalPages: 2},
			})
			return
		}
		writeJSON(t, w, http.StatusOK, APIResponse[[]WebAnalyticsSite]{
			Success: true, Result: []WebAnalyticsSite{waSite("s2", "zone123", true)},
			ResultInfo: &ResultInfo{Page: 2, PerPage: 50, TotalPages: 2},
		})
	})
	defer done()

	got, err := client.FindWebAnalyticsSiteForZone(context.Background(), "zone123")
	if err != nil {
		t.Fatalf("FindWebAnalyticsSiteForZone() error = %v", err)
	}
	if got.SiteTag != "s2" {
		t.Errorf("site = %q, want s2 (the zone's site, on page two)", got.SiteTag)
	}
	want := []string{"GET /accounts/a/rum/site_info/list?page=1", "GET /accounts/a/rum/site_info/list?page=2"}
	if len(paths) != len(want) || paths[0] != want[0] || paths[1] != want[1] {
		t.Errorf("requests = %v, want %v", paths, want)
	}
}

// Absence is reported only through the sentinel, and only after a complete
// read; two sites for one zone are an error, never a guess.
func TestFindWebAnalyticsSiteForZoneAbsentAndAmbiguous(t *testing.T) {
	sites := []WebAnalyticsSite{waSite("s1", "other", true)}
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusOK, APIResponse[[]WebAnalyticsSite]{Success: true, Result: sites})
	})
	defer done()

	if _, err := client.FindWebAnalyticsSiteForZone(context.Background(), "zone123"); !errors.Is(err, ErrWebAnalyticsSiteNotFound) {
		t.Fatalf("err = %v, want ErrWebAnalyticsSiteNotFound", err)
	}

	sites = []WebAnalyticsSite{waSite("s1", "zone123", true), waSite("s2", "zone123", false)}
	_, err := client.FindWebAnalyticsSiteForZone(context.Background(), "zone123")
	if err == nil || errors.Is(err, ErrWebAnalyticsSiteNotFound) {
		t.Fatalf("err = %v, want a refusal that is not the not-found sentinel", err)
	}
}

// A refused token must come back as an APIError carrying the status, so the
// handler can name the missing permission instead of reporting "absent".
func TestFindWebAnalyticsSiteForZoneRefusedTokenIsNotAbsence(t *testing.T) {
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(t, w, http.StatusForbidden, APIResponse[any]{Errors: []APIError{{Code: 10000, Message: "Authentication error"}}})
	})
	defer done()

	_, err := client.FindWebAnalyticsSiteForZone(context.Background(), "zone123")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.HTTPStatus != http.StatusForbidden {
		t.Fatalf("err = %v, want an APIError with HTTP 403", err)
	}
	if errors.Is(err, ErrWebAnalyticsSiteNotFound) {
		t.Fatal("a refused read must not read as an absent site")
	}
}

// TestSetWebAnalyticsAutoInstallWritesOnlyTheSwitch pins the method, the path
// and the body: PUT, the site's tag, and only auto_install plus the zone it
// belongs to. It also checks that the result is Cloudflare's answer, not the
// input echoed back.
func TestSetWebAnalyticsAutoInstallWritesOnlyTheSwitch(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]any
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		// Cloudflare answers with the site as it now is; here it kept the
		// injection on, to prove the caller sees that and not its own request.
		writeJSON(t, w, http.StatusOK, APIResponse[WebAnalyticsSite]{Success: true, Result: waSite("s2", "zone123", true)})
	})
	defer done()

	got, err := client.SetWebAnalyticsAutoInstall(context.Background(), "s2", "zone123", false)
	if err != nil {
		t.Fatalf("SetWebAnalyticsAutoInstall() error = %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/accounts/a/rum/site_info/s2" {
		t.Errorf("request = %s %s, want PUT /accounts/a/rum/site_info/s2", gotMethod, gotPath)
	}
	if len(gotBody) != 2 || gotBody["auto_install"] != false || gotBody["zone_tag"] != "zone123" {
		t.Errorf("body = %v, want exactly auto_install=false and zone_tag=zone123", gotBody)
	}
	if got.AutoInstall == nil || !*got.AutoInstall {
		t.Error("result must be Cloudflare's reported value (true here), not the requested false")
	}
}

// A listing whose result_info carries total_pages null decodes TotalPages to
// 0. That must not end the listing after page one: the zone's site could be on
// page two, and "not found" would then report the injection already off.
func TestListWebAnalyticsSitesRefusesANullTotalPagesOnAFullPage(t *testing.T) {
	full := make([]WebAnalyticsSite, 50)
	for i := range full {
		full[i] = waSite("s", "other", true)
	}
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := json.Marshal(APIResponse[[]WebAnalyticsSite]{Success: true, Result: full})
		// Splice in result_info with a null total_pages, as the API allows.
		out := append(body[:len(body)-1], []byte(`,"result_info":{"page":1,"per_page":50,"total_pages":null}}`)...)
		_, _ = w.Write(out)
	})
	defer done()

	_, err := client.FindWebAnalyticsSiteForZone(context.Background(), "zone123")
	if err == nil || errors.Is(err, ErrWebAnalyticsSiteNotFound) {
		t.Fatalf("err = %v, want a refusal of the undecidable listing, not the not-found sentinel", err)
	}
}

// With total_pages null but total_count present, the listing still knows it
// has a second page, so an account with more sites than a page holds keeps
// working.
func TestListWebAnalyticsSitesFollowsTotalCountWhenTotalPagesIsNull(t *testing.T) {
	full := make([]WebAnalyticsSite, 50)
	for i := range full {
		full[i] = waSite("s", "other", true)
	}
	client, done := newSettingsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		result := full
		if r.URL.Query().Get("page") == "2" {
			result = []WebAnalyticsSite{waSite("s51", "zone123", true)}
		}
		body, _ := json.Marshal(APIResponse[[]WebAnalyticsSite]{Success: true, Result: result})
		out := append(body[:len(body)-1], []byte(`,"result_info":{"page":1,"per_page":50,"total_pages":null,"total_count":51}}`)...)
		_, _ = w.Write(out)
	})
	defer done()

	got, err := client.FindWebAnalyticsSiteForZone(context.Background(), "zone123")
	if err != nil || got.SiteTag != "s51" {
		t.Fatalf("got %v, %v; want site s51 from page two", got, err)
	}
}

// auto_install left out of a site decodes as unknown (nil), never as false.
func TestWebAnalyticsSiteAutoInstallAbsentIsUnknown(t *testing.T) {
	var s WebAnalyticsSite
	if err := json.Unmarshal([]byte(`{"site_tag":"s1","ruleset":{"zone_tag":"z"}}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.AutoInstall != nil {
		t.Fatalf("AutoInstall = %v, want nil for an absent field", *s.AutoInstall)
	}
}
