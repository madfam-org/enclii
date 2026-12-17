package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/services"
)

const routeDeleteOp = "providers.cloudflare.route-delete"

// fakeRouteZone is one zone (example.com, id z1) and the platform tunnel
// (tun1) as Cloudflare serves them.
type fakeRouteZone struct {
	t        *testing.T
	ingress  []cloudflare.TunnelIngressRule
	version  int
	records  []cloudflare.DNSRecord
	declared []string
	// putIngress is the ingress the last configuration write carried; nil when
	// none was written.
	putIngress []cloudflare.TunnelIngressRule
	deleted    []string
	failDelete bool
}

func (f *fakeRouteZone) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	write := func(status int, body any) {
		w.WriteHeader(status)
		if err := json.NewEncoder(w).Encode(body); err != nil {
			f.t.Fatalf("encode: %v", err)
		}
	}
	const configPath = "/accounts/a/cfd_tunnel/tun1/configurations"
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/zones":
		zones := []cloudflare.Zone{{ID: "z1", Name: "example.com", Status: "active"}}
		write(http.StatusOK, cloudflare.APIResponse[[]cloudflare.Zone]{
			Success: true, Result: zones,
			ResultInfo: &cloudflare.ResultInfo{Page: 1, PerPage: 50, TotalPages: 1, Count: 1, TotalCount: 1},
		})
	case r.Method == http.MethodGet && r.URL.Path == configPath:
		write(http.StatusOK, cloudflare.APIResponse[cloudflare.TunnelConfigurationVersion]{Success: true, Result: cloudflare.TunnelConfigurationVersion{
			TunnelID: "tun1", Version: f.version, Config: cloudflare.TunnelConfigData{Ingress: f.ingress},
		}})
	case r.Method == http.MethodPut && r.URL.Path == configPath:
		var body cloudflare.TunnelConfiguration
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			f.t.Fatalf("decode PUT: %v", err)
		}
		f.putIngress = body.Config.Ingress
		f.ingress = body.Config.Ingress
		f.version++
		write(http.StatusOK, cloudflare.APIResponse[struct{}]{Success: true})
	case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/dns_records":
		name, typ := r.URL.Query().Get("name"), r.URL.Query().Get("type")
		out := []cloudflare.DNSRecord{}
		for _, rec := range f.records {
			if strings.EqualFold(rec.Name, name) && rec.Type == typ {
				out = append(out, rec)
			}
		}
		write(http.StatusOK, cloudflare.APIResponse[[]cloudflare.DNSRecord]{Success: true, Result: out})
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/zones/z1/dns_records/"):
		if f.failDelete {
			write(http.StatusForbidden, cloudflare.APIResponse[any]{Errors: []cloudflare.APIError{{Code: 10000, Message: "Authentication error"}}})
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/zones/z1/dns_records/")
		f.deleted = append(f.deleted, id)
		kept := f.records[:0]
		for _, rec := range f.records {
			if rec.ID != id {
				kept = append(kept, rec)
			}
		}
		f.records = kept
		write(http.StatusOK, cloudflare.APIResponse[struct {
			ID string `json:"id"`
		}]{Success: true})
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeRouteZone) declaredUnder(_ context.Context, host string, _ bool) ([]string, error) {
	out := []string{}
	for _, name := range f.declared {
		if strings.EqualFold(name, host) {
			out = append(out, name)
		}
	}
	return out, nil
}

func newRouteDeleteHandler(t *testing.T, fake *fakeRouteZone) *Handler {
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
	return &Handler{
		domainSyncService:             services.NewDomainSyncService(client, nil, logger),
		redirectDeclaredHostnamesRead: fake.declaredUnder,
		config:                        &config.Config{CloudflareTunnelID: "tun1"},
	}
}

func staleRouteFake() *fakeRouteZone {
	return &fakeRouteZone{
		version: 7,
		ingress: []cloudflare.TunnelIngressRule{
			{Hostname: "keep.example.com", Service: "http://keep.ns.svc.cluster.local:80"},
			{Hostname: "old.example.com", Service: "http://gone.ns.svc.cluster.local:80"},
			{Hostname: "old.example.com", Path: "/ws", Service: "http://gone-ws.ns.svc.cluster.local:80"},
			{Service: "http_status:404"},
		},
		records: []cloudflare.DNSRecord{
			{ID: "r1", Name: "old.example.com", Type: "CNAME", Content: "tun1.cfargotunnel.com"},
			{ID: "r2", Name: "keep.example.com", Type: "CNAME", Content: "tun1.cfargotunnel.com"},
		},
	}
}

func routeData(t *testing.T, resp operatorOperationResponse) gin.H {
	t.Helper()
	data, ok := resp.Data.(gin.H)
	if !ok {
		t.Fatalf("response data is %T, want gin.H", resp.Data)
	}
	return data
}

func routeDeleteReq(target string, args map[string]string) operatorOperationRequest {
	if args == nil {
		args = map[string]string{}
	}
	args["target"] = target
	return operatorOperationRequest{Reason: "test", Args: args}
}

func TestRouteDeletePlansAndAppliesOnlyTheReviewedPlan(t *testing.T) {
	fake := staleRouteFake()
	h := newRouteDeleteHandler(t, fake)

	dry := h.handleProviderCloudflareRouteDeleteDryRun(context.Background(), routeDeleteOp, routeDeleteReq("old.example.com", nil))
	if dry.Status != "ready_to_apply" {
		t.Fatalf("dry run status = %q (%s)", dry.Status, dry.Summary)
	}
	if fake.putIngress != nil || len(fake.deleted) != 0 {
		t.Fatalf("the dry run wrote something")
	}
	fp, _ := routeData(t, dry)["plan_fingerprint"].(string)
	if fp == "" {
		t.Fatalf("dry run has no plan_fingerprint")
	}

	resp, code := h.handleProviderCloudflareRouteDeleteApply(context.Background(), routeDeleteOp, routeDeleteReq("old.example.com", nil))
	if resp.Status != "plan_required" || code != http.StatusBadRequest {
		t.Fatalf("apply without expect_plan = %q/%d, want plan_required/400", resp.Status, code)
	}
	resp, code = h.handleProviderCloudflareRouteDeleteApply(context.Background(), routeDeleteOp, routeDeleteReq("old.example.com", map[string]string{"expect_plan": "deadbeef0000"}))
	if resp.Status != "plan_changed" || code != http.StatusConflict {
		t.Fatalf("apply with a stale plan = %q/%d, want plan_changed/409", resp.Status, code)
	}
	if fake.putIngress != nil || len(fake.deleted) != 0 {
		t.Fatalf("a refused apply wrote something")
	}

	resp, code = h.handleProviderCloudflareRouteDeleteApply(context.Background(), routeDeleteOp, routeDeleteReq("old.example.com", map[string]string{"expect_plan": fp}))
	if resp.Status != "succeeded" || code != http.StatusAccepted {
		t.Fatalf("apply = %q/%d (%s)", resp.Status, code, resp.Summary)
	}
	if len(fake.putIngress) != 2 || fake.putIngress[0].Hostname != "keep.example.com" || fake.putIngress[1].Hostname != "" {
		t.Fatalf("written ingress = %+v, want keep.example.com then the catch-all", fake.putIngress)
	}
	if len(fake.deleted) != 1 || fake.deleted[0] != "r1" {
		t.Fatalf("deleted records = %v, want [r1] only", fake.deleted)
	}

	again := h.handleProviderCloudflareRouteDeleteDryRun(context.Background(), routeDeleteOp, routeDeleteReq("old.example.com", nil))
	if again.Status != "noop" {
		t.Fatalf("dry run after apply = %q, want noop", again.Status)
	}
}

func TestRouteDeleteRefusals(t *testing.T) {
	cases := map[string]struct {
		mutate func(*fakeRouteZone)
		want   string
	}{
		"declared by an Enclii service": {
			mutate: func(f *fakeRouteZone) { f.declared = []string{"old.example.com"} },
			want:   cloudflareRouteDeleteRefusalDeclared,
		},
		"record pointing elsewhere": {
			mutate: func(f *fakeRouteZone) {
				f.records = append(f.records, cloudflare.DNSRecord{ID: "r3", Name: "old.example.com", Type: "A", Content: "203.0.113.7"})
			},
			want: cloudflareRouteDeleteRefusalForeignRecord,
		},
		"CNAME to another tunnel": {
			mutate: func(f *fakeRouteZone) { f.records[0].Content = "other.cfargotunnel.com" },
			want:   cloudflareRouteDeleteRefusalForeignRecord,
		},
		"no catch-all rule": {
			mutate: func(f *fakeRouteZone) { f.ingress = f.ingress[:3] },
			want:   cloudflareRouteDeleteRefusalNoCatchAll,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fake := staleRouteFake()
			tc.mutate(fake)
			h := newRouteDeleteHandler(t, fake)
			dry := h.handleProviderCloudflareRouteDeleteDryRun(context.Background(), routeDeleteOp, routeDeleteReq("old.example.com", nil))
			if dry.Status != tc.want {
				t.Fatalf("dry run status = %q, want %q", dry.Status, tc.want)
			}
			fp, _ := routeData(t, dry)["plan_fingerprint"].(string)
			resp, code := h.handleProviderCloudflareRouteDeleteApply(context.Background(), routeDeleteOp, routeDeleteReq("old.example.com", map[string]string{"expect_plan": fp}))
			if resp.Status != tc.want || code != http.StatusConflict {
				t.Fatalf("apply = %q/%d, want %q/409", resp.Status, code, tc.want)
			}
			if fake.putIngress != nil || len(fake.deleted) != 0 {
				t.Fatalf("a refused apply wrote something")
			}
		})
	}
}

func TestRouteDeleteReportsAPartialApply(t *testing.T) {
	fake := staleRouteFake()
	h := newRouteDeleteHandler(t, fake)
	dry := h.handleProviderCloudflareRouteDeleteDryRun(context.Background(), routeDeleteOp, routeDeleteReq("old.example.com", nil))
	fp, _ := routeData(t, dry)["plan_fingerprint"].(string)
	fake.failDelete = true
	resp, code := h.handleProviderCloudflareRouteDeleteApply(context.Background(), routeDeleteOp, routeDeleteReq("old.example.com", map[string]string{"expect_plan": fp}))
	if resp.Status != "partially_applied" || code != http.StatusBadGateway {
		t.Fatalf("apply = %q/%d, want partially_applied/502", resp.Status, code)
	}
	if removed, _ := routeData(t, resp)["route_removed"].(bool); !removed {
		t.Fatalf("route_removed = %v, want true", routeData(t, resp)["route_removed"])
	}
}

func TestRouteDeleteRejectsANonHostname(t *testing.T) {
	h := newRouteDeleteHandler(t, staleRouteFake())
	for _, target := range []string{"", "*.example.com", "https://old.example.com", "old.example.com/path"} {
		dry := h.handleProviderCloudflareRouteDeleteDryRun(context.Background(), routeDeleteOp, routeDeleteReq(target, nil))
		if dry.Status != "invalid_request" {
			t.Fatalf("target %q: status = %q, want invalid_request", target, dry.Status)
		}
	}
}

func TestRouteDeleteIsWired(t *testing.T) {
	h := newRouteDeleteHandler(t, staleRouteFake())
	if _, ok := h.cloudflareDryRunDispatch(context.Background(), cloudflareRouteDeleteAction, routeDeleteOp, routeDeleteReq("old.example.com", nil)); !ok {
		t.Fatalf("route-delete dry run is not dispatched")
	}
	if isReadOnlyOperatorAction("providers", "cloudflare", cloudflareRouteDeleteAction) {
		t.Fatalf("route-delete must not be registered as a read-only action")
	}
}
