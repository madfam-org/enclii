package api

// The canary asking from cloudflared's side, and every way that can fail.
//
// The 2026-12-07 case: ws.ceq.lol written to ceq-api.ceq.svc:80, then
// withdrawn because switchyard's own pod could not reach a namespace that
// admits only `cloudflare-tunnel`. With ENCLII_TUNNEL_CANARY_PROBE_URL set the
// canary asks cloudflared-probe instead. These tests pin two things:
//
//   - the probe's answer is believed, in both directions;
//   - anything short of a completed check is errTunnelCanaryInconclusive and
//     the rule is withdrawn or reverted: "could not check" is never "fine".

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	route "github.com/madfam-org/enclii/apps/switchyard-api/internal/services"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

const (
	ceqHost    = "ws.ceq.lol"
	ceqBackend = "http://ceq-api.ceq.svc.cluster.local:80"
	probeToken = "projected-token-for-cloudflared-probe"
)

func ceqSpec() *route.RouteSpec {
	return &route.RouteSpec{Hostname: ceqHost, ServiceName: "ceq-api", ServiceNamespace: "ceq", ServicePort: 80}
}

// fakeProbe is cloudflared-probe's /v1/reach, recording what it was asked.
type fakeProbe struct {
	mu       sync.Mutex
	requests []map[string]any
	auth     []string
	paths    []string
	methods  []string
	answer   func(req map[string]any) (int, any)
}

func (p *fakeProbe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req map[string]any
	_ = json.Unmarshal(raw, &req)

	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.auth = append(p.auth, r.Header.Get("Authorization"))
	p.paths = append(p.paths, r.URL.Path)
	p.methods = append(p.methods, r.Method)
	p.mu.Unlock()

	status, body := p.answer(req)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	switch b := body.(type) {
	case string:
		_, _ = io.WriteString(w, b)
	default:
		_ = json.NewEncoder(w).Encode(b)
	}
}

// completedCheck answers like the real probe after a completed dial.
func completedCheck(reachable bool, errText string) func(map[string]any) (int, any) {
	return func(req map[string]any) (int, any) {
		url := "http://" + req["service"].(string) + "." + req["namespace"].(string) +
			".svc.cluster.local:" + jsonPort(req["port"])
		var status any
		var errField any
		if reachable {
			status = 404
		} else {
			errField = errText
		}
		return http.StatusOK, map[string]any{
			"checked":   true,
			"reachable": reachable,
			"status":    status,
			"error":     errField,
			"url":       url,
			"attempts":  2,
			"vantage":   "cloudflare-tunnel",
		}
	}
}

func jsonPort(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func writeProbeToken(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	return path
}

func vantageHandler(t *testing.T, probeURL, tokenPath string) *Handler {
	t.Helper()
	return &Handler{
		logger: newNopLogger(),
		config: &config.Config{
			TunnelRouteCanaryEnabled:   true,
			TunnelCanaryProbeURL:       probeURL,
			TunnelCanaryProbeTokenPath: tokenPath,
		},
	}
}

func TestCloudflaredVantage_ReachableIsAPass(t *testing.T) {
	probe := &fakeProbe{answer: completedCheck(true, "")}
	srv := httptest.NewServer(probe)
	defer srv.Close()

	h := vantageHandler(t, srv.URL+"/", writeProbeToken(t, probeToken+"\n"))
	if err := h.probeTunnelBackend(context.Background(), ceqSpec()); err != nil {
		t.Fatalf("a completed, reachable check must pass the canary, got %v", err)
	}

	if len(probe.requests) != 1 {
		t.Fatalf("probe asked %d times, want 1", len(probe.requests))
	}
	if probe.methods[0] != http.MethodPost || probe.paths[0] != "/v1/reach" {
		t.Fatalf("asked %s %s, want POST /v1/reach", probe.methods[0], probe.paths[0])
	}
	if probe.auth[0] != "Bearer "+probeToken {
		t.Fatalf("Authorization = %q, want the trimmed projected token", probe.auth[0])
	}
	want := map[string]any{"namespace": "ceq", "service": "ceq-api", "port": float64(80)}
	for key, value := range want {
		if probe.requests[0][key] != value {
			t.Fatalf("request %s = %v, want %v (full: %v)", key, probe.requests[0][key], value, probe.requests[0])
		}
	}
}

// The probe completed its dial and nothing answered: a definite failure, not
// an inconclusive one, and the message says from where.
func TestCloudflaredVantage_UnreachableIsADefiniteFailure(t *testing.T) {
	srv := httptest.NewServer(&fakeProbe{answer: completedCheck(false, "ConnectionError: refused")})
	defer srv.Close()

	h := vantageHandler(t, srv.URL, writeProbeToken(t, probeToken))
	err := h.probeTunnelBackend(context.Background(), ceqSpec())
	if err == nil {
		t.Fatal("an unreachable backend must fail the canary")
	}
	if errors.Is(err, errTunnelCanaryInconclusive) {
		t.Fatalf("a completed check is not inconclusive: %v", err)
	}
	for _, want := range []string{ceqBackend, "cloudflare-tunnel", "cloudflared's side", "refused"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
}

// Every way the check can fail to complete. Each must be inconclusive, and
// none may pass.
func TestCloudflaredVantage_CouldNotCheckIsNeverFine(t *testing.T) {
	answer := func(status int, body any) func(map[string]any) (int, any) {
		return func(map[string]any) (int, any) { return status, body }
	}
	completed := completedCheck(true, "")

	cases := []struct {
		name   string
		answer func(map[string]any) (int, any)
		token  *string // nil: a valid token file
		closed bool    // probe not listening at all
		want   string
	}{
		{name: "probe not listening", closed: true, want: "did not answer"},
		{name: "probe refuses the caller", answer: answer(401, map[string]any{"checked": false, "error": "token not accepted"}), want: "HTTP 401: token not accepted"},
		{name: "probe forbids the caller", answer: answer(403, map[string]any{"checked": false, "error": "caller is not allowed"}), want: "HTTP 403"},
		{name: "probe cannot verify the caller", answer: answer(503, map[string]any{"checked": false, "error": "the caller could not be verified"}), want: "HTTP 503"},
		{name: "probe busy", answer: answer(429, map[string]any{"checked": false}), want: "HTTP 429"},
		{name: "probe crashes with non-JSON", answer: answer(500, "<html>oops</html>"), want: "HTTP 500: Internal Server Error"},
		{name: "old probe image without the endpoint", answer: answer(404, "not found"), want: "HTTP 404"},
		{name: "200 that is not JSON", answer: answer(200, "ok"), want: "not JSON"},
		{name: "200 with checked false", answer: answer(200, map[string]any{"checked": false, "reachable": true, "url": ceqBackend}), want: "without a completed check"},
		{name: "200 without checked", answer: answer(200, map[string]any{"reachable": true, "url": ceqBackend}), want: "without a completed check"},
		{name: "200 without reachable", answer: answer(200, map[string]any{"checked": true, "url": ceqBackend}), want: "without a completed check"},
		{
			name: "200 about some other backend",
			answer: answer(200, map[string]any{
				"checked": true, "reachable": true, "url": "http://other.ceq.svc.cluster.local:80",
			}),
			want: "not \"" + ceqBackend + "\"",
		},
		{name: "token file missing", answer: completed, token: strPtr("<missing>"), want: "could not be read"},
		{name: "token file empty", answer: completed, token: strPtr("  \n"), want: "is empty"},
		{name: "no token path configured", answer: completed, token: strPtr(""), want: "no token path"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe := &fakeProbe{answer: tc.answer}
			srv := httptest.NewServer(probe)
			url := srv.URL
			if tc.closed {
				srv.Close()
			} else {
				defer srv.Close()
			}

			tokenPath := writeProbeToken(t, probeToken)
			if tc.token != nil {
				switch *tc.token {
				case "<missing>":
					tokenPath = filepath.Join(t.TempDir(), "absent")
				case "":
					tokenPath = ""
				default:
					tokenPath = writeProbeToken(t, *tc.token)
				}
			}

			h := vantageHandler(t, url, tokenPath)
			err := h.probeTunnelBackend(context.Background(), ceqSpec())
			if err == nil {
				t.Fatal("a check that did not complete passed the canary")
			}
			if !errors.Is(err, errTunnelCanaryInconclusive) {
				t.Fatalf("want errTunnelCanaryInconclusive, got %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err, tc.want)
			}
			if tc.token != nil && len(probe.requests) != 0 {
				t.Fatalf("the probe was asked without a usable token")
			}
		})
	}
}

func strPtr(s string) *string { return &s }

// A redirect is not followed: it would carry the bearer token to a place this
// code did not choose.
func TestCloudflaredVantage_RedirectIsNotFollowed(t *testing.T) {
	var elsewhere int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere++
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/v1/reach", http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	h := vantageHandler(t, redirector.URL, writeProbeToken(t, probeToken))
	err := h.probeTunnelBackend(context.Background(), ceqSpec())
	if !errors.Is(err, errTunnelCanaryInconclusive) {
		t.Fatalf("a redirect must be inconclusive, got %v", err)
	}
	if elsewhere != 0 {
		t.Fatal("the redirect was followed")
	}
}

// The canary's reaction to the probe, end to end: rule kept, withdrawn, or
// reverted.
func TestCanaryTunnelRoute_FromCloudflaredVantage(t *testing.T) {
	t.Run("reachable from cloudflared keeps the new rule", func(t *testing.T) {
		srv := httptest.NewServer(&fakeProbe{answer: completedCheck(true, "")})
		defer srv.Close()

		tunnel := newGuardedTunnelRoutes()
		tunnel.seed(ceqHost, ceqBackend)
		h := vantageHandler(t, srv.URL, writeProbeToken(t, probeToken))
		h.tunnelRoutesService = tunnel

		h.canaryTunnelRoute(context.Background(), ceqSpec(), nil, false, nil)

		if got := tunnel.backend(ceqHost); got != ceqBackend {
			t.Fatalf("rule = %q, want it kept at %q", got, ceqBackend)
		}
		if tunnel.removes != 0 || tunnel.adds != 0 {
			t.Fatalf("a passing canary wrote: adds=%d removes=%d", tunnel.adds, tunnel.removes)
		}
	})

	t.Run("unreachable from cloudflared withdraws the new rule", func(t *testing.T) {
		srv := httptest.NewServer(&fakeProbe{answer: completedCheck(false, "ConnectionError: refused")})
		defer srv.Close()

		tunnel := newGuardedTunnelRoutes()
		tunnel.seed(ceqHost, ceqBackend)
		logger := &recordingLogger{}
		h := vantageHandler(t, srv.URL, writeProbeToken(t, probeToken))
		h.tunnelRoutesService = tunnel
		h.logger = logger

		h.canaryTunnelRoute(context.Background(), ceqSpec(), nil, false, nil)

		if got := tunnel.backend(ceqHost); got != "" {
			t.Fatalf("rule survived: %q", got)
		}
		if !logger.sawError("newly added rule withdrawn") {
			t.Fatalf("withdrawal not logged; errors=%v", logger.errors)
		}
		if len(logger.warns) != 0 {
			t.Fatalf("a completed check was reported as not run: %v", logger.warns)
		}
	})

	t.Run("probe unavailable withdraws the new rule and says the check did not run", func(t *testing.T) {
		srv := httptest.NewServer(&fakeProbe{answer: func(map[string]any) (int, any) {
			return http.StatusServiceUnavailable, map[string]any{"checked": false, "error": "the caller could not be verified"}
		}})
		defer srv.Close()

		tunnel := newGuardedTunnelRoutes()
		tunnel.seed(ceqHost, ceqBackend)
		logger := &recordingLogger{}
		h := vantageHandler(t, srv.URL, writeProbeToken(t, probeToken))
		h.tunnelRoutesService = tunnel
		h.logger = logger

		h.canaryTunnelRoute(context.Background(), ceqSpec(), nil, false, nil)

		if got := tunnel.backend(ceqHost); got != "" {
			t.Fatalf("an unchecked rule was kept: %q", got)
		}
		sawWarn := false
		for _, msg := range logger.warns {
			if strings.Contains(msg, "could not run") {
				sawWarn = true
			}
		}
		if !sawWarn {
			t.Fatalf("inconclusive canary not called out; warns=%v", logger.warns)
		}
	})

	t.Run("probe unavailable on an update reverts to the previous rule", func(t *testing.T) {
		srv := httptest.NewServer(&fakeProbe{answer: func(map[string]any) (int, any) {
			return http.StatusTooManyRequests, map[string]any{"checked": false}
		}})
		defer srv.Close()

		previous := &route.IngressRule{Hostname: ceqHost, Service: "http://ceq-api.ceq.svc.cluster.local:8080"}
		tunnel := newGuardedTunnelRoutes()
		tunnel.seed(ceqHost, ceqBackend)
		h := vantageHandler(t, srv.URL, writeProbeToken(t, probeToken))
		h.tunnelRoutesService = tunnel

		h.canaryTunnelRoute(context.Background(), ceqSpec(), previous, true, nil)

		if got := tunnel.backend(ceqHost); got != previous.Service {
			t.Fatalf("rule = %q, want reverted to %q", got, previous.Service)
		}
	})
}

// The whole of the 2026-12-07 case through ensureTunnelRoute: ceq's own
// Service publishes 80 in front of container port 5800, enclii.yaml declares
// `runtime.port: 5800` with no domain `port:`, the tenant admits only
// cloudflared. The rule lands on :80 and stays.
func TestEnsureTunnelRoute_CeqFromCloudflaredVantage(t *testing.T) {
	ceqNamespace := "ceq"
	ceqService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "ceq-api", Namespace: ceqNamespace},
		Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{
			Name: "http", Port: 80, Protocol: corev1.ProtocolTCP, TargetPort: intstr.FromInt32(5800),
		}}},
	}

	probe := &fakeProbe{answer: completedCheck(true, "")}
	srv := httptest.NewServer(probe)
	defer srv.Close()

	tunnel := newGuardedTunnelRoutes()
	h := vantageHandler(t, srv.URL, writeProbeToken(t, probeToken))
	h.tunnelRoutesService = tunnel
	h.k8sClient = fakeKubeWithServices(ceqService)

	service := &types.Service{Name: "ceq-api", K8sNamespace: &ceqNamespace}
	h.ensureTunnelRoute(context.Background(), ceqHost, service, "production", 5800, nil)

	if got := tunnel.backend(ceqHost); got != ceqBackend {
		t.Fatalf("rule = %q, want %q", got, ceqBackend)
	}
	if tunnel.adds != 1 || tunnel.removes != 0 {
		t.Fatalf("adds=%d removes=%d, want one write and no withdrawal", tunnel.adds, tunnel.removes)
	}
	if len(probe.requests) != 1 || probe.requests[0]["port"] != float64(80) {
		t.Fatalf("probe asked %v, want one check of port 80", probe.requests)
	}

	// A second reconcile with the same manifest reads the rule as already
	// right: no write, no second check.
	h.ensureTunnelRoute(context.Background(), ceqHost, service, "production", 5800, nil)
	if tunnel.adds != 1 || len(probe.requests) != 1 {
		t.Fatalf("an unchanged manifest wrote again: adds=%d checks=%d", tunnel.adds, len(probe.requests))
	}
}
