package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/provisioning"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/r2analytics"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/secretsintake"
)

// ops.secrets.provision-cloudflare-analytics mints the read-only Cloudflare
// analytics token (RFC 0049 D5) that `providers.cloudflare.r2` reads R2 usage
// with, so no human ever holds it.
//
// It follows ops.addons.backup-credential: an ops operation, not an intake
// submit, because minting a Cloudflare token is a provider mutation that needs
// a dry run, a plan hash, an idempotency key and audit rows. The intake target
// `enclii/cloudflare-analytics-read` stays the routing contract: this
// operation writes exactly its Vault path and keys, and the reader reads them.
//
// What it does, in order, on apply:
//  1. audit row (refused without the audit store);
//  2. mint an account-owned token that holds only "Account Analytics Read" on
//     the platform account, through R2Provisioner;
//  3. prove the new token can read R2 analytics; a token that cannot is
//     revoked and nothing is stored;
//  4. merge the token id and value into Vault; if the write fails the new
//     token is revoked;
//  5. on a rotation, revoke the previous token (the reader is its only
//     consumer and reads Vault on every request);
//  6. result audit row.
//
// The token value is never returned, logged or put in an audit row. The token
// id is not sensitive; it is the handle needed to revoke the token.
//
// Idempotent: when Vault already holds both keys the plan is `keep` and an
// apply writes nothing. A new token is minted only with args.rotate=true.
const opsSecretsProvisionCloudflareAnalyticsOperation = "ops.secrets.provision-cloudflare-analytics" // #nosec G101 -- operation name, not a credential // pragma: allowlist secret

// cloudflareAnalyticsIntakeTarget is the intake target whose Vault path and
// keys this operation writes and the R2 reader reads: the token id first, the
// token value second.
const cloudflareAnalyticsIntakeTarget = "enclii/cloudflare-analytics-read"

// cloudflareAnalyticsMu serialises applies in this process, so two concurrent
// applies of the same reviewed plan cannot both mint a token.
var cloudflareAnalyticsMu sync.Mutex

// A token Cloudflare has just created can be refused for a moment while it
// propagates, so the probe is tried a few times before the token is given up.
var (
	cloudflareAnalyticsProbeAttempts = 4
	cloudflareAnalyticsProbeDelay    = 3 * time.Second
)

// cloudflareAnalyticsApplyBudget bounds an apply once it has started. The
// apply runs on a context detached from the request: a caller that times out
// or disconnects after the mint must not leave a live token that is neither
// stored nor revoked.
const cloudflareAnalyticsApplyBudget = 3 * time.Minute

// cloudflareAnalyticsPlan is the deterministic, secret-free plan.
type cloudflareAnalyticsPlan struct {
	TokenAction    string   `json:"token_action"` // mint | rotate | keep
	TokenScope     string   `json:"token_scope"`
	CurrentTokenID string   `json:"current_token_id,omitempty"`
	VaultPath      string   `json:"vault_path"`
	VaultKeys      []string `json:"vault_keys"`
	Rotate         bool     `json:"rotate"`
	PlanHash       string   `json:"plan_hash"`
}

func (p cloudflareAnalyticsPlan) done() bool { return p.TokenAction == "keep" }

func cloudflareAnalyticsPlanHash(p cloudflareAnalyticsPlan) string {
	p.PlanHash = ""
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// cloudflareAnalyticsResult reports what the apply changed. Secret-free.
type cloudflareAnalyticsResult struct {
	Plan            cloudflareAnalyticsPlan `json:"plan"`
	TokenName       string                  `json:"token_name,omitempty"`
	TokenID         string                  `json:"token_id,omitempty"`
	PreviousTokenID string                  `json:"previous_token_id,omitempty"`
	PreviousRevoked bool                    `json:"previous_token_revoked"`
	ReadVerified    bool                    `json:"read_verified"`
	VaultVersion    int                     `json:"vault_version,omitempty"`
}

// cloudflareAnalyticsForbidden renders a TokenMintForbiddenError for the
// operator, naming the permissions this mint needs.
func cloudflareAnalyticsForbidden(err error) (string, bool) {
	var forbidden *provisioning.TokenMintForbiddenError
	if !errors.As(err, &forbidden) {
		return "", false
	}
	return fmt.Sprintf("Cloudflare refused %q (HTTP %d, code %d): the switchyard-api CLOUDFLARE_API_TOKEN needs the account permissions \"API Tokens Write\" (mint account-owned tokens) and %q (a token cannot grant what it does not hold) on the platform account. Grant them, then run the dry run again. Nothing was written to Vault.",
		forbidden.Operation, forbidden.Status, forbidden.CFCode, provisioning.CloudflareAnalyticsReadPermissionGroup), true
}

// planCloudflareAnalytics reads Vault (key presence) and writes nothing.
func (h *Handler) planCloudflareAnalytics(ctx context.Context, rotate bool) (cloudflareAnalyticsPlan, error) {
	var plan cloudflareAnalyticsPlan
	target, err := secretsintake.GetTarget(cloudflareAnalyticsIntakeTarget)
	if err != nil {
		return plan, fmt.Errorf("intake target %s: %w", cloudflareAnalyticsIntakeTarget, err)
	}
	if len(target.Keys) != 2 {
		return plan, fmt.Errorf("intake target %s must declare exactly the token id and token keys", cloudflareAnalyticsIntakeTarget)
	}
	current, err := h.vaultClient.GetSecretData(ctx, target.VaultPath)
	if err != nil {
		return plan, fmt.Errorf("read Vault %s (key presence only): %w", target.VaultPath, err)
	}
	present := true
	for _, key := range target.Keys {
		if v, ok := current[key].(string); !ok || strings.TrimSpace(v) == "" {
			present = false
		}
	}
	plan = cloudflareAnalyticsPlan{
		TokenScope: provisioning.CloudflareAnalyticsReadPermissionGroup + " on the platform account only; it can change nothing",
		VaultPath:  target.VaultPath,
		VaultKeys:  append([]string(nil), target.Keys...),
		Rotate:     rotate,
	}
	if id, ok := current[target.Keys[0]].(string); ok {
		plan.CurrentTokenID = strings.TrimSpace(id) // non-secret: the revocation handle
	}
	switch {
	case present && !rotate:
		plan.TokenAction = "keep"
	case present:
		plan.TokenAction = "rotate"
	default:
		plan.TokenAction = "mint"
	}
	plan.PlanHash = cloudflareAnalyticsPlanHash(plan)
	return plan, nil
}

// probeCloudflareAnalyticsToken proves a token can read R2 analytics.
func (h *Handler) probeCloudflareAnalyticsToken(ctx context.Context, token string) error {
	client := r2analytics.NewClient(token, h.r2Provisioner.AccountID(), h.r2Provisioner.APIBaseURL())
	var err error
	for attempt := 1; attempt <= cloudflareAnalyticsProbeAttempts; attempt++ {
		if err = client.Probe(ctx, time.Now()); err == nil {
			return nil
		}
		if attempt == cloudflareAnalyticsProbeAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(cloudflareAnalyticsProbeDelay):
		}
	}
	return err
}

func (h *Handler) handleOpsSecretsProvisionCloudflareAnalytics(ctx context.Context, req operatorOperationRequest, actor opsActor) (operatorOperationResponse, int) {
	resp := operatorOperationResponse{Operation: opsSecretsProvisionCloudflareAnalyticsOperation, DryRun: req.DryRun, Status: "failed"}
	rotate := strings.EqualFold(operationArg(req, "rotate"), "true")
	expected := operationArg(req, "expected_plan", "expected-plan")
	if !req.DryRun && (strings.TrimSpace(req.Reason) == "" || strings.TrimSpace(req.IdempotencyKey) == "" || expected == "") {
		resp.Summary = "apply requires reason, idempotency_key and args.expected_plan from a reviewed dry-run"
		return resp, http.StatusBadRequest
	}
	if h.r2Provisioner == nil {
		resp.Summary = "Cloudflare provisioning is not configured on switchyard-api (CLOUDFLARE_API_TOKEN and CLOUDFLARE_ACCOUNT_ID)"
		return resp, http.StatusServiceUnavailable
	}
	if h.vaultClient == nil || !h.vaultClient.IsEnabled() {
		resp.Summary = "the Vault writer is disabled (ENCLII_SECRET_ROTATION_ENABLED, ENCLII_VAULT_ADDRESS, ENCLII_VAULT_TOKEN)"
		return resp, http.StatusServiceUnavailable
	}
	if !req.DryRun && (h.repos == nil || h.repos.AuditLogs == nil) {
		resp.Summary = "the audit store is not configured; nothing was changed"
		return resp, http.StatusServiceUnavailable
	}
	if !req.DryRun {
		cloudflareAnalyticsMu.Lock()
		defer cloudflareAnalyticsMu.Unlock()
	}

	plan, err := h.planCloudflareAnalytics(ctx, rotate)
	if err != nil {
		resp.Summary = "plan not available: " + err.Error()
		return resp, http.StatusBadGateway
	}
	resp.Data = plan
	if plan.done() {
		resp.Status = "succeeded"
		resp.Summary = "already provisioned: Vault holds both keys; nothing to do. Pass args.rotate=true to mint a new token"
		return resp, http.StatusOK
	}
	if req.DryRun {
		resp.Status = "ready_to_apply"
		resp.Summary = fmt.Sprintf("will %s a read-only token (%s), prove it can read R2 analytics and merge %s into %s; apply with args.expected_plan=plan_hash",
			plan.TokenAction, provisioning.CloudflareAnalyticsReadPermissionGroup, strings.Join(plan.VaultKeys, " and "), plan.VaultPath)
		resp.Warnings = []string{"the Cloudflare mint permission is only exercised by the apply; a refusal mints nothing and writes nothing to Vault"}
		return resp, http.StatusOK
	}
	if expected != plan.PlanHash {
		resp.Summary = "the live state no longer hashes to the reviewed plan; obtain a new dry-run"
		return resp, http.StatusConflict
	}

	// From here on the work no longer follows the request: see
	// cloudflareAnalyticsApplyBudget.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cloudflareAnalyticsApplyBudget)
	defer cancel()

	const resourceType, resourceID = "cloudflare_api_token", "analytics-read"
	details := map[string]any{
		"operation": opsSecretsProvisionCloudflareAnalyticsOperation, "plan_hash": plan.PlanHash,
		"token_action": plan.TokenAction, "token_scope": plan.TokenScope,
		"vault_path": plan.VaultPath, "vault_keys": plan.VaultKeys,
		"reason": strings.TrimSpace(req.Reason), "idempotency_key": strings.TrimSpace(req.IdempotencyKey),
	}
	if plan.CurrentTokenID != "" {
		details["previous_token_id"] = plan.CurrentTokenID
	}
	auditID, err := h.writeOpsAuditResource(ctx, actor, opsSecretsProvisionCloudflareAnalyticsOperation, "requested", resourceType, resourceID, resourceID, details)
	if err != nil {
		resp.Summary = "the audit record could not be written, so nothing was changed"
		return resp, http.StatusServiceUnavailable
	}
	resp.AuditID = auditID
	outcome := map[string]any{"request_audit_id": auditID}
	for k, v := range details {
		outcome[k] = v
	}
	fail := func(status int, summary string) (operatorOperationResponse, int) {
		outcome["error"] = summary
		_, _ = h.writeOpsAuditResource(ctx, actor, opsSecretsProvisionCloudflareAnalyticsOperation, "failure", resourceType, resourceID, resourceID, outcome)
		resp.Summary = summary
		return resp, status
	}
	// A token nobody holds is a credential nobody tracks: revoke it.
	revokeNew := func(tokenID, why string) string {
		if revokeErr := h.r2Provisioner.RevokeToken(ctx, tokenID); revokeErr != nil {
			return fmt.Sprintf("%s AND revoking the new token %s failed (%v): revoke it in Cloudflare", why, tokenID, revokeErr)
		}
		return why + ", so the new token was revoked and nothing changed"
	}

	result := cloudflareAnalyticsResult{Plan: plan, PreviousTokenID: plan.CurrentTokenID}
	token, err := h.r2Provisioner.MintAnalyticsReadToken(ctx)
	if err != nil {
		if why, ok := cloudflareAnalyticsForbidden(err); ok {
			resp.Status = "blocked"
			return fail(http.StatusFailedDependency, why)
		}
		return fail(http.StatusBadGateway, "mint read-only analytics token: "+err.Error())
	}
	result.TokenName, result.TokenID = token.Name, token.ID
	outcome["token_name"], outcome["token_id"] = token.Name, token.ID

	if probeErr := h.probeCloudflareAnalyticsToken(ctx, token.Value); probeErr != nil {
		token.Value = ""
		return fail(http.StatusBadGateway, revokeNew(token.ID, fmt.Sprintf("the new token could not read R2 analytics (%v)", probeErr)))
	}
	result.ReadVerified = true

	// The mutex only serialises this process. Another replica may have applied
	// the same plan while this one minted and probed: look again before
	// writing, so the loser revokes its own token instead of overwriting.
	if again, planErr := h.planCloudflareAnalytics(ctx, rotate); planErr != nil || again.PlanHash != plan.PlanHash {
		token.Value = ""
		resp.Status = "failed"
		return fail(http.StatusConflict, revokeNew(token.ID, "the stored credential changed while this apply ran (another apply, or Vault could not be read)"))
	}
	version, err := h.vaultClient.MergeSecretData(ctx, plan.VaultPath, map[string]interface{}{
		plan.VaultKeys[0]: token.ID,
		plan.VaultKeys[1]: token.Value,
	})
	token.Value = ""
	if err != nil {
		// A write can commit and still report an error. Revoking a token that
		// Vault now holds would leave a dead credential in place, so read back
		// first and revoke only when the new token is not there.
		stored, readErr := h.vaultClient.GetSecretData(ctx, plan.VaultPath)
		if id, _ := stored[plan.VaultKeys[0]].(string); readErr != nil || strings.TrimSpace(id) != token.ID {
			return fail(http.StatusBadGateway, revokeNew(token.ID, "the Vault write failed"))
		}
		resp.Warnings = append(resp.Warnings, "Vault reported an error on the write ("+err.Error()+") but holds the new token; it was kept")
	}
	result.VaultVersion = version
	outcome["vault_version"], outcome["read_verified"] = version, true

	if result.PreviousTokenID != "" && result.PreviousTokenID != token.ID {
		if revokeErr := h.r2Provisioner.RevokeToken(ctx, result.PreviousTokenID); revokeErr != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("the previous token %s could not be revoked (%v); revoke it in Cloudflare", result.PreviousTokenID, revokeErr))
		} else {
			result.PreviousRevoked = true
		}
		outcome["previous_token_revoked"] = result.PreviousRevoked
	}
	if _, err := h.writeOpsAuditResource(ctx, actor, opsSecretsProvisionCloudflareAnalyticsOperation, "success", resourceType, resourceID, resourceID, outcome); err != nil {
		resp.Warnings = append(resp.Warnings, "the result audit row was not written (the request row "+auditID+" exists): "+err.Error())
	}
	resp.Next = append(resp.Next, "read R2 usage with `enclii providers cloudflare r2 <bucket> --json`")
	resp.Status, resp.Data = "succeeded", result
	resp.Summary = fmt.Sprintf("read-only analytics token %s minted, verified against the R2 dataset and merged into %s (never returned)", token.ID, plan.VaultPath)
	return resp, http.StatusOK
}
