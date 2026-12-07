package api

// Asking whether a freshly written tunnel rule serves, from where cloudflared
// stands rather than from where switchyard stands.
//
// The post-write canary (domain_tunnel_backend.go) used to dial the backend
// from switchyard's own pod, in namespace `enclii`. On 2026-12-07 that removed
// the rule for ws.ceq.lol, written to ceq-api.ceq.svc:80, with «nothing
// answered … connection refused»: ceq, like asset-shells, has `default-deny`
// and admits only namespace `cloudflare-tunnel`, and no tenant admits
// `enclii`. cloudflared could have used the rule; switchyard could not, and
// the canary believed switchyard.
//
// cloudflared-probe already runs in `cloudflare-tunnel` with cloudflared's
// labels so that a NetworkPolicy that blocks cloudflared blocks it too (its
// README, failure mode 3). With ENCLII_TUNNEL_CANARY_PROBE_URL set, the canary
// asks the probe's on-demand check (infra/cloudflared-probe/reach.py) to make
// the dial, and believes that answer instead.
//
// The fail-safe semantics do not change. Anything short of a completed check
// from the probe — no token, probe down, a refusal, a body that does not parse,
// a check of some other URL — is errTunnelCanaryInconclusive, and the canary
// withdraws or reverts the rule exactly as for a backend that did not answer.
// "Could not check" is never "checked and fine". Nor does an unavailable probe
// fall back to dialling from this pod: that answers a different question, and
// on the tenants that motivated this it answers it wrongly.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/services"
)

const (
	// cloudflaredReachPath is the probe's on-demand check.
	cloudflaredReachPath = "/v1/reach"
	// tunnelCanaryVantageTimeout bounds the whole request to the probe: its
	// TokenReview, plus its own two dial attempts at 2s each, plus slack.
	tunnelCanaryVantageTimeout = 10 * time.Second
	// tunnelCanaryVantageMaxBody caps what is read from the probe's answer.
	tunnelCanaryVantageMaxBody = 16 << 10
)

// errTunnelCanaryInconclusive marks a canary that did not complete. The
// canary treats it as a failure — the rule is withdrawn or reverted — and says
// that the check could not run rather than that the backend is dead.
var errTunnelCanaryInconclusive = errors.New(
	"the canary could not check this route from cloudflared's side, so it is treated as failed")

// cloudflaredReachAnswer is the probe's answer. Pointers distinguish a field
// that is false from a field that is missing; a missing one is not an answer.
type cloudflaredReachAnswer struct {
	Checked   *bool  `json:"checked"`
	Reachable *bool  `json:"reachable"`
	Status    *int   `json:"status"`
	Error     string `json:"error"`
	URL       string `json:"url"`
	Attempts  int    `json:"attempts"`
	Vantage   string `json:"vantage"`
}

// cloudflaredVantageConfigured reports whether the canary asks the probe.
func (h *Handler) cloudflaredVantageConfigured() bool {
	return h != nil && h.config != nil && strings.TrimSpace(h.config.TunnelCanaryProbeURL) != ""
}

// probeFromCloudflaredVantage asks cloudflared-probe whether spec's backend
// answers from namespace `cloudflare-tunnel`.
//
// Return contract, mirrored on resolveTunnelBackend's:
//
//	nil                                        — checked from cloudflared's side, and it answered.
//	err wrapping errTunnelCanaryInconclusive   — the check did not complete.
//	any other err                              — checked, and nothing answered.
func (h *Handler) probeFromCloudflaredVantage(ctx context.Context, spec *services.RouteSpec) error {
	if spec == nil {
		return fmt.Errorf("%w: no route spec", errTunnelCanaryInconclusive)
	}
	want := tunnelRouteServiceURL(spec)
	endpoint := strings.TrimRight(strings.TrimSpace(h.config.TunnelCanaryProbeURL), "/") + cloudflaredReachPath

	token, err := readProbeToken(h.config.TunnelCanaryProbeTokenPath)
	if err != nil {
		return fmt.Errorf("%w: %v", errTunnelCanaryInconclusive, err)
	}

	payload, err := json.Marshal(map[string]any{
		"namespace": spec.ServiceNamespace,
		"service":   spec.ServiceName,
		"port":      spec.ServicePort,
	})
	if err != nil {
		return fmt.Errorf("%w: request could not be encoded: %v", errTunnelCanaryInconclusive, err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, tunnelCanaryVantageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("%w: request to %s could not be built: %v", errTunnelCanaryInconclusive, endpoint, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	client := &http.Client{
		Timeout: tunnelCanaryVantageTimeout,
		// A redirect would carry the bearer token somewhere this code did not
		// choose; the probe never redirects, so one is simply not an answer.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: cloudflared-probe at %s did not answer: %v", errTunnelCanaryInconclusive, endpoint, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, tunnelCanaryVantageMaxBody))
	if err != nil {
		return fmt.Errorf("%w: cloudflared-probe's answer could not be read: %v", errTunnelCanaryInconclusive, err)
	}

	var answer cloudflaredReachAnswer
	decodeErr := json.Unmarshal(raw, &answer)

	if resp.StatusCode != http.StatusOK {
		reason := strings.TrimSpace(answer.Error)
		if decodeErr != nil || reason == "" {
			reason = http.StatusText(resp.StatusCode)
		}
		return fmt.Errorf("%w: cloudflared-probe refused the check (HTTP %d: %s)",
			errTunnelCanaryInconclusive, resp.StatusCode, reason)
	}
	if decodeErr != nil {
		return fmt.Errorf("%w: cloudflared-probe's answer is not JSON: %v", errTunnelCanaryInconclusive, decodeErr)
	}
	if answer.Checked == nil || !*answer.Checked || answer.Reachable == nil {
		return fmt.Errorf("%w: cloudflared-probe answered without a completed check", errTunnelCanaryInconclusive)
	}
	if answer.URL != want {
		// An answer about some other backend is no answer about this one.
		return fmt.Errorf("%w: cloudflared-probe checked %q, not %q", errTunnelCanaryInconclusive, answer.URL, want)
	}

	if !*answer.Reachable {
		vantage := answer.Vantage
		if vantage == "" {
			vantage = "cloudflared-probe"
		}
		detail := strings.TrimSpace(answer.Error)
		if detail == "" {
			detail = "no response"
		}
		return fmt.Errorf("nothing answered at %s from %s (cloudflared's side) after %d attempts: %s",
			want, vantage, answer.Attempts, detail)
	}
	return nil
}

// readProbeToken reads the projected ServiceAccount token the probe verifies.
// Read per call, never cached: the kubelet rotates the file.
func readProbeToken(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("no token path is configured for cloudflared-probe")
	}
	raw, err := os.ReadFile(filepath.Clean(path)) // #nosec G304 -- operator-set ENCLII_TUNNEL_CANARY_PROBE_TOKEN_PATH, never request input
	if err != nil {
		return "", fmt.Errorf("the token for cloudflared-probe could not be read from %s: %v", path, err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", fmt.Errorf("the token file for cloudflared-probe at %s is empty", path)
	}
	return token, nil
}
