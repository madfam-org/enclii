package api

// RFC 0102, owner ruling IR-3 (accepted 2026-12-16): every server surface
// Dispatch uses answers to tenant zero only. Those surfaces are the
// /v1/admin/* platform routes, /v1/ops/* and /v1/providers/*. Before this
// change they checked the platform rank or the legacy admin role. Only the
// hetzner provider answered to tenant zero (tenant_zero.go).
//
// The ruling removes access from principals that have it today: anyone with
// the platform rank who is not in the tenant-zero team, and any machine
// caller acting as such a principal. So it ships staged, like the ADR-003
// rollout (docs/runbooks/TENANT_SCOPE_ENFORCEMENT_ROLLOUT.md):
//
//  1. Report-only, the default. The gate runs after the route's existing
//     check. A caller that passes that check but is not tenant zero is let
//     through, logged at WARN and recorded for the dry-run report.
//  2. The owner reads GET /v1/admin/tenant-zero/dry-run and settles every
//     principal it lists.
//  3. The owner sets ENCLII_TENANT_ZERO_ENFORCE=true. The gate then refuses
//     with 403.
//
// The gate is additive. It never admits a caller the route's own check
// refused, and it never relaxes the hetzner provider, which enforces tenant
// zero unconditionally.
//
// Runbook: docs/runbooks/TENANT_ZERO_DISPATCH_ROLLOUT.md.

import (
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
)

const tenantZeroEnforceEnv = "ENCLII_TENANT_ZERO_ENFORCE"

// The Dispatch surfaces the staged gate covers, as named in its log lines,
// refusals and the dry-run report.
const (
	tenantZeroSurfaceAdmin     = "admin"     // /v1/admin/* platform routes
	tenantZeroSurfaceOps       = "ops"       // /v1/ops/*
	tenantZeroSurfaceProviders = "providers" // /v1/providers/* except hetzner
	tenantZeroSurfaceDispatch  = "dispatch"  // Dispatch's own gate, via GET /v1/tenant-zero/caller
)

// TenantZeroEnforced reports whether the staged gate refuses. Only an
// explicit true value turns it on: an unset, empty or unrecognised value
// leaves the gate in report-only mode, the state the owner has not yet
// changed.
func TenantZeroEnforced() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(tenantZeroEnforceEnv))) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}

// RequireTenantZeroStaged gates one Dispatch surface on tenant zero, staged
// by ENCLII_TENANT_ZERO_ENFORCE. Register it after the route's existing
// check.
func (h *Handler) RequireTenantZeroStaged(surface string) gin.HandlerFunc {
	return func(c *gin.Context) {
		verdict := h.resolveTenantZero(c)
		if verdict.Operator {
			c.Next()
			return
		}
		enforced := TenantZeroEnforced()
		h.noteTenantZeroRefusal(c, surface, verdict.Reason, enforced)
		if enforced {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error":   "Forbidden",
				"message": "Dispatch's surfaces answer to tenant zero only (RFC 0102 IR-3): the platform rank and membership of the operating team are both required",
				"reason":  verdict.Reason,
			})
			return
		}
		c.Next()
	}
}

// noteTenantZeroRefusal records a refusal, made or (in report-only mode)
// one the gate would have made, for the dry-run report. The first time a
// principal meets a surface for a given reason the pod logs it, at WARN in
// report-only mode; after that only the count in the report grows. That keeps
// a polling agent from flooding the log while every principal still appears
// in it at least once per pod.
func (h *Handler) noteTenantZeroRefusal(c *gin.Context, surface, reason string, enforced bool) {
	obs := tenantZeroObservationFromRequest(c, surface, reason)
	obs.Enforced = enforced
	if !tenantZeroObserved.record(obs) || h.logger == nil {
		return
	}
	msg := "tenant-zero gate (RFC 0102 IR-3) is report-only: this caller would be refused once ENCLII_TENANT_ZERO_ENFORCE=true"
	logf := h.logger.Warn
	if enforced {
		msg = "tenant-zero gate (RFC 0102 IR-3) refused a caller"
		logf = h.logger.Info
	}
	logf(c.Request.Context(), msg,
		logging.String("surface", surface),
		logging.String("reason", reason),
		logging.String("route", obs.Route),
		logging.String("user_id", obs.UserID),
		logging.String("auth_type", obs.AuthType),
		logging.String("api_token_id", obs.APITokenID))
}

// TenantZeroObservation is one principal meeting one surface for one reason,
// aggregated over every request since the pod started.
type TenantZeroObservation struct {
	Surface string `json:"surface"`
	Reason  string `json:"reason"`
	// Enforced is true when the request was refused, false when the gate
	// was report-only and let it through.
	Enforced     bool      `json:"enforced"`
	UserID       string    `json:"user_id,omitempty"`
	Email        string    `json:"email,omitempty"`
	AuthType     string    `json:"auth_type"`
	APITokenID   string    `json:"api_token_id,omitempty"`
	APITokenName string    `json:"api_token_name,omitempty"`
	Route        string    `json:"route"`
	LastPath     string    `json:"last_path"`
	Count        int       `json:"count"`
	FirstSeen    time.Time `json:"first_seen"`
	LastSeen     time.Time `json:"last_seen"`
}

func tenantZeroObservationFromRequest(c *gin.Context, surface, reason string) TenantZeroObservation {
	authType := c.GetString("auth_type")
	if authType == "" {
		authType = c.GetString("token_source")
	}
	if authType == "" {
		authType = "session"
	}
	tokenID := ""
	if v, ok := c.Get("api_token_id"); ok && v != nil {
		tokenID = toString(v)
	}
	route := c.FullPath()
	if route == "" {
		route = "(unmatched)"
	}
	now := time.Now().UTC()
	return TenantZeroObservation{
		Surface:      surface,
		Reason:       reason,
		UserID:       c.GetString("user_id"),
		Email:        c.GetString("user_email"),
		AuthType:     authType,
		APITokenID:   tokenID,
		APITokenName: c.GetString("api_token_name"),
		Route:        c.Request.Method + " " + route,
		LastPath:     c.Request.URL.Path,
		Count:        1,
		FirstSeen:    now,
		LastSeen:     now,
	}
}

func boolKey(b bool) string {
	if b {
		return "enforced"
	}
	return "report-only"
}

func toString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case interface{ String() string }:
		return t.String()
	default:
		return ""
	}
}

// tenantZeroObservations is a bounded, per-pod record of would-be refusals.
// It is not durable: it starts empty with the pod, and the WARN log line is
// the record that survives restarts and spans every replica.
type tenantZeroObservations struct {
	mu    sync.Mutex
	limit int
	since time.Time
	byKey map[string]*TenantZeroObservation
	// dropped counts observations of new keys refused once the limit was
	// reached, so the report can say it is incomplete.
	dropped int
}

const tenantZeroObservationLimit = 256

var tenantZeroObserved = newTenantZeroObservations(tenantZeroObservationLimit)

func newTenantZeroObservations(limit int) *tenantZeroObservations {
	return &tenantZeroObservations{limit: limit, since: time.Now().UTC(), byKey: map[string]*TenantZeroObservation{}}
}

// record adds one observation and reports whether its key is new.
func (o *tenantZeroObservations) record(obs TenantZeroObservation) bool {
	key := strings.Join([]string{obs.Surface, obs.Reason, obs.UserID, obs.AuthType, obs.APITokenID, obs.Route, boolKey(obs.Enforced)}, "|")
	o.mu.Lock()
	defer o.mu.Unlock()
	if existing, ok := o.byKey[key]; ok {
		existing.Count++
		existing.LastSeen = obs.LastSeen
		existing.LastPath = obs.LastPath
		if existing.Email == "" {
			existing.Email = obs.Email
		}
		return false
	}
	if len(o.byKey) >= o.limit {
		o.dropped++
		return true
	}
	copied := obs
	o.byKey[key] = &copied
	return true
}

// snapshot returns the observations, most recent first.
func (o *tenantZeroObservations) snapshot() ([]TenantZeroObservation, time.Time, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]TenantZeroObservation, 0, len(o.byKey))
	for _, obs := range o.byKey {
		out = append(out, *obs)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastSeen.Equal(out[j].LastSeen) {
			return out[i].LastSeen.After(out[j].LastSeen)
		}
		return out[i].Route < out[j].Route
	})
	return out, o.since, o.dropped
}

// TenantZeroCallerResponse answers GET /v1/tenant-zero/caller.
type TenantZeroCallerResponse struct {
	// TenantZero is true when the caller holds the platform rank and belongs
	// to the tenant-zero team.
	TenantZero bool `json:"tenant_zero"`
	// Enforced reports ENCLII_TENANT_ZERO_ENFORCE on this API. When it is
	// false, the API's own gate is report-only.
	Enforced bool `json:"enforced"`
	// Configured is false when ENCLII_TENANT_ZERO_TEAM is unset or
	// malformed, in which case no caller is tenant zero.
	Configured bool `json:"configured"`
	// Reason names the missing half when TenantZero is false.
	Reason string `json:"reason,omitempty"`
}

// TenantZeroCaller implements GET /v1/tenant-zero/caller: is the calling
// principal tenant zero? Any authenticated principal may ask about itself.
// Dispatch asks it on every request (with ?surface=dispatch), because the
// routes that call Kubernetes directly are behind Dispatch's own gate and
// not behind this API's. When Dispatch asks and the answer is no, the call
// is recorded against the "dispatch" surface, so the dry-run report covers
// Dispatch's own gate too.
func (h *Handler) TenantZeroCaller(c *gin.Context) {
	_, slugErr := tenantZeroTeamSlug()
	verdict := h.resolveTenantZero(c)
	resp := TenantZeroCallerResponse{
		TenantZero: verdict.Operator,
		Enforced:   TenantZeroEnforced(),
		Configured: slugErr == nil,
		Reason:     verdict.Reason,
	}
	if !verdict.Operator && c.Query("surface") == tenantZeroSurfaceDispatch {
		h.noteTenantZeroRefusal(c, tenantZeroSurfaceDispatch, verdict.Reason, resp.Enforced)
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, resp)
}
