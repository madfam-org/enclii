package api

// GET /v1/admin/tenant-zero/dry-run: who loses access to Dispatch's server
// surfaces when ENCLII_TENANT_ZERO_ENFORCE is turned on (RFC 0102 IR-3).
//
// Like the ADR-003 report (tenant_scope_admin_handlers.go), it is read-only
// and does not depend on the switch, so the owner can run it against
// production before deciding. It answers from two sources:
//
//   - Computed reach. Every active principal that could reach the surfaces
//     today (admin role, platform rank, a listed operator address), every
//     Janua service account, and every member of the tenant-zero team, with
//     the live API tokens each one owns. For each, the surfaces it reaches
//     today and the ones it loses.
//   - Observed refusals. The refusals the staged gate made or, in
//     report-only mode, would have made, since this pod started.

import (
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
)

// TenantZeroTokenReach is one live API token of a reported principal.
type TenantZeroTokenReach struct {
	ID            uuid.UUID  `json:"id"`
	Name          string     `json:"name"`
	Prefix        string     `json:"prefix"`
	Scopes        []string   `json:"scopes"`
	EffectiveRole string     `json:"effective_role"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	ReachesToday  []string   `json:"reaches_today"`
	Loses         []string   `json:"loses"`
}

// TenantZeroPrincipalReach is one row of the report.
type TenantZeroPrincipalReach struct {
	UserID uuid.UUID `json:"user_id"`
	Email  string    `json:"email"`
	// Kind is "person", or "service_account" for a principal created from a
	// Janua client_credentials token.
	Kind string `json:"kind"`
	// Role is the persisted role; SessionRole is the role a session carries
	// after the ENCLII_ADMIN_EMAILS mapping.
	Role             string                 `json:"role"`
	SessionRole      string                 `json:"session_role"`
	PlatformRank     bool                   `json:"platform_rank"`
	TenantZeroMember bool                   `json:"tenant_zero_member"`
	TenantZero       bool                   `json:"tenant_zero"`
	TeamCount        int                    `json:"team_count"`
	ReachesToday     []string               `json:"reaches_today"`
	Loses            []string               `json:"loses"`
	APITokens        []TenantZeroTokenReach `json:"api_tokens"`
}

// TenantZeroDryRunResponse is the owner's answer to «who loses access?».
type TenantZeroDryRunResponse struct {
	// EnforcementActive reports ENCLII_TENANT_ZERO_ENFORCE in this process.
	EnforcementActive    bool   `json:"enforcement_active"`
	TenantZeroTeam       string `json:"tenant_zero_team"`
	TenantZeroConfigured bool   `json:"tenant_zero_configured"`
	// TenantScopeEnforced is ADR-003's switch. With it off, the tenant-admin
	// rank still reaches the /v1/admin/* platform routes.
	TenantScopeEnforced bool `json:"adr003_tenant_scope_enforced"`
	CallerIsTenantZero  bool `json:"caller_is_tenant_zero"`

	// Surfaces names what each surface in the rows below covers.
	Surfaces map[string]string `json:"surfaces"`

	PrincipalsReachingToday int `json:"principals_reaching_today"`
	PrincipalsLosingReach   int `json:"principals_losing_reach"`
	APITokensLosingReach    int `json:"api_tokens_losing_reach"`
	TenantZeroOperators     int `json:"tenant_zero_operators"`
	ServiceAccounts         int `json:"service_accounts"`

	Principals []TenantZeroPrincipalReach `json:"principals"`

	// ObservedRefusals are the gate's refusals (enforced: true) or would-be
	// refusals (enforced: false), seen by the pod that served this report
	// since ObservedSince. The WARN log line covers every replica.
	ObservedRefusals []TenantZeroObservation `json:"observed_refusals"`
	ObservedSince    time.Time               `json:"observed_since"`
	ObservedDropped  int                     `json:"observed_dropped"`

	Warnings []string `json:"warnings"`
}

var tenantZeroSurfaceDescriptions = map[string]string{
	tenantZeroSurfaceAdmin:     "/v1/admin/* platform routes (all but POST /v1/admin/projects/:slug/reconcile-services)",
	tenantZeroSurfaceOps:       "/v1/ops/*",
	tenantZeroSurfaceProviders: "/v1/providers/* other than hetzner, which already answers to tenant zero",
	tenantZeroSurfaceDispatch:  "Dispatch's own gate (admin.enclii.dev pages and the API routes that call Kubernetes directly); observed only, since it admits on Janua token claims this API does not store",
}

// tenantZeroReach computes which surfaces a role reaches today and which it
// keeps once the gate enforces. It mirrors the route guards:
//
//   - /v1/admin/*: RequireRole(admin), then RequirePlatformAdmin, which
//     admits the tenant-admin rank while ADR-003 enforcement is off.
//   - /v1/ops/*, /v1/providers/*: RequireRole(admin) on most actions, the
//     platform rank on the rest; either reaches the surface.
func tenantZeroReach(role string, platformRank, tenantZero, adr003Enforced bool) (today, loses []string) {
	legacyAdmin := role == "admin" || role == "superadmin"
	rank := auth.IsTenantAdminRole(role) && platformRank
	today = []string{}
	if legacyAdmin && (rank || !adr003Enforced) {
		today = append(today, tenantZeroSurfaceAdmin)
	}
	if legacyAdmin || rank {
		today = append(today, tenantZeroSurfaceOps, tenantZeroSurfaceProviders)
	}
	loses = []string{}
	if !tenantZero {
		loses = append(loses, today...)
	}
	return today, loses
}

// listedOperatorEmails is the union of both operator lists, lower-cased.
func listedOperatorEmails() []string {
	seen := map[string]bool{}
	out := make([]string, 0, 4)
	add := func(email string) {
		email = strings.ToLower(strings.TrimSpace(email))
		if email != "" && !seen[email] {
			seen[email] = true
			out = append(out, email)
		}
	}
	for _, email := range auth.PlatformAdminAllowList() {
		add(email)
	}
	for _, email := range strings.Split(os.Getenv("ENCLII_ADMIN_EMAILS"), ",") {
		add(email)
	}
	return out
}

// TenantZeroDryRun implements GET /v1/admin/tenant-zero/dry-run.
func (h *Handler) TenantZeroDryRun(c *gin.Context) {
	ctx := c.Request.Context()
	if h.repos == nil || h.repos.TenantScope == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "tenant-scope repository not initialized"})
		return
	}

	slug, slugErr := tenantZeroTeamSlug()
	candidates, err := h.repos.TenantScope.ListTenantZeroCandidates(ctx, slug, listedOperatorEmails())
	if err != nil {
		h.logTenantZeroReportError(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to compute tenant-zero dry-run report"})
		return
	}
	ids := make([]uuid.UUID, 0, len(candidates))
	for _, cand := range candidates {
		ids = append(ids, cand.UserID)
	}
	tokens, err := h.repos.TenantScope.LiveAPITokensForUsers(ctx, ids)
	if err != nil {
		h.logTenantZeroReportError(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to compute tenant-zero dry-run report"})
		return
	}
	tokensByOwner := map[uuid.UUID][]db.LiveAPIToken{}
	for _, t := range tokens {
		tokensByOwner[t.UserID] = append(tokensByOwner[t.UserID], t)
	}

	observed, since, dropped := tenantZeroObserved.snapshot()
	resp := TenantZeroDryRunResponse{
		EnforcementActive:    TenantZeroEnforced(),
		TenantZeroTeam:       slug,
		TenantZeroConfigured: slugErr == nil,
		TenantScopeEnforced:  auth.TenantScopeEnforced(),
		CallerIsTenantZero:   h.callerIsTenantZeroOperator(c),
		Surfaces:             tenantZeroSurfaceDescriptions,
		Principals:           make([]TenantZeroPrincipalReach, 0, len(candidates)),
		ObservedRefusals:     observed,
		ObservedSince:        since,
		ObservedDropped:      dropped,
		Warnings:             []string{},
	}

	// The ENCLII_ADMIN_EMAILS matcher of the running auth manager
	// (api_token_handlers.go), which maps a session's role to admin.
	matcher := h.adminEmailMatcher()
	isAdminEmail := func(email string) bool { return matcher != nil && matcher(email) }
	membersWithoutRank := 0
	serviceAccountsReaching := 0
	for _, cand := range candidates {
		row := h.tenantZeroPrincipalRow(cand, slugErr == nil, resp.TenantScopeEnforced, isAdminEmail, tokensByOwner[cand.UserID])
		if row.Kind == "service_account" {
			resp.ServiceAccounts++
			if len(row.ReachesToday) > 0 {
				serviceAccountsReaching++
			}
		}
		if row.TenantZero {
			resp.TenantZeroOperators++
		} else if row.TenantZeroMember {
			membersWithoutRank++
		}
		if len(row.ReachesToday) > 0 {
			resp.PrincipalsReachingToday++
		}
		if len(row.Loses) > 0 {
			resp.PrincipalsLosingReach++
		}
		for _, t := range row.APITokens {
			if len(t.Loses) > 0 {
				resp.APITokensLosingReach++
			}
		}
		resp.Principals = append(resp.Principals, row)
	}

	if slugErr != nil {
		resp.Warnings = append(resp.Warnings,
			tenantZeroTeamEnv+" is unset or malformed: with enforcement on, every caller would be refused, the owner included.")
	} else if resp.TenantZeroOperators == 0 {
		resp.Warnings = append(resp.Warnings,
			"no member of the tenant-zero team holds the platform rank: with enforcement on, every caller would be refused, the owner included.")
	}
	if membersWithoutRank > 0 {
		resp.Warnings = append(resp.Warnings,
			"one or more tenant-zero team members lack the platform rank and stay refused. If they operate the estate, add them to ENCLII_PLATFORM_ADMIN_EMAILS and restart the API.")
	}
	if resp.PrincipalsLosingReach > 0 {
		resp.Warnings = append(resp.Warnings,
			"one or more principals lose reach. For each, add it to the tenant-zero team if it operates the estate, or accept the loss.")
	}
	if resp.APITokensLosingReach > 0 {
		resp.Warnings = append(resp.Warnings,
			"one or more live API tokens lose reach with their owner. Re-mint any that automation needs under a tenant-zero operator, and revoke the rest.")
	}
	if serviceAccountsReaching > 0 {
		resp.Warnings = append(resp.Warnings,
			"a Janua service account reaches these surfaces today. The platform rank is granted by email address, so a client_credentials principal cannot be tenant zero: it loses reach.")
	}
	if dropped > 0 {
		resp.Warnings = append(resp.Warnings,
			"the observed-refusal record is full; some callers were counted in the log but not listed here.")
	}

	c.JSON(http.StatusOK, resp)
}

func (h *Handler) tenantZeroPrincipalRow(cand db.TenantZeroCandidate, configured, adr003Enforced bool,
	isAdminEmail func(string) bool, tokens []db.LiveAPIToken) TenantZeroPrincipalReach {
	listed := isAdminEmail(cand.Email)
	sessionRole := cand.Role
	if listed {
		sessionRole = string(auth.RoleAdmin)
	}
	rank := auth.IsTenantAdminRole(sessionRole) && cand.IsPlatformAdmin
	tenantZero := configured && rank && cand.TenantZeroMember
	today, loses := tenantZeroReach(sessionRole, cand.IsPlatformAdmin, tenantZero, adr003Enforced)

	kind := "person"
	if cand.ServiceAccount {
		kind = "service_account"
	}
	row := TenantZeroPrincipalReach{
		UserID:           cand.UserID,
		Email:            cand.Email,
		Kind:             kind,
		Role:             cand.Role,
		SessionRole:      sessionRole,
		PlatformRank:     cand.IsPlatformAdmin,
		TenantZeroMember: cand.TenantZeroMember,
		TenantZero:       tenantZero,
		TeamCount:        cand.TeamCount,
		ReachesToday:     today,
		Loses:            loses,
		APITokens:        make([]TenantZeroTokenReach, 0, len(tokens)),
	}

	// An API token runs with the lower of its scopes' role and its owner's
	// ceiling (api_token_scope.go), and is tenant zero exactly when its
	// owner is.
	ceiling := auth.OwnerRoleCeiling(cand.Role, listed || cand.IsPlatformAdmin)
	for _, t := range tokens {
		effective := string(auth.EffectiveAPITokenRole(t.Scopes, ceiling))
		tokenToday, tokenLoses := tenantZeroReach(effective, cand.IsPlatformAdmin, tenantZero, adr003Enforced)
		scopes := t.Scopes
		if scopes == nil {
			scopes = []string{}
		}
		row.APITokens = append(row.APITokens, TenantZeroTokenReach{
			ID:            t.ID,
			Name:          t.Name,
			Prefix:        t.Prefix,
			Scopes:        scopes,
			EffectiveRole: effective,
			LastUsedAt:    t.LastUsedAt,
			ExpiresAt:     t.ExpiresAt,
			ReachesToday:  tokenToday,
			Loses:         tokenLoses,
		})
	}
	return row
}

func (h *Handler) logTenantZeroReportError(c *gin.Context, err error) {
	if h.logger != nil {
		h.logger.Error(c.Request.Context(), "RFC 0102 IR-3 tenant-zero dry-run report failed", logging.Error("error", err))
	}
}
