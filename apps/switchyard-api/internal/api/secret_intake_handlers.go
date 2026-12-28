package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/lockbox"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/secretsintake"
)

const secretIntakeCachePrefix = "secretsintake:status:"

// intakeStatusFallback holds metadata when Redis is unavailable (single-process / tests).
var intakeStatusFallback sync.Map

// secretIntakeStatus is persisted metadata — never secret values.
type secretIntakeStatus struct {
	IntakeID                string    `json:"intake_id"`
	TargetID                string    `json:"target_id"`
	TargetLabel             string    `json:"target_label"`
	Status                  string    `json:"status"`
	VaultPath               string    `json:"vault_path"`
	Namespace               string    `json:"namespace"`
	ExternalSecret          string    `json:"external_secret,omitempty"`
	KeysWritten             []string  `json:"keys_written"`
	KeysGenerated           []string  `json:"keys_generated,omitempty"`
	VaultVersion            int       `json:"vault_version,omitempty"`
	ExternalSecretRefreshed bool      `json:"external_secret_refreshed"`
	Reason                  string    `json:"reason,omitempty"`
	ActorSub                string    `json:"actor_sub,omitempty"`
	CreatedAt               time.Time `json:"created_at"`
	ExpiresAt               time.Time `json:"expires_at"`
	Message                 string    `json:"message,omitempty"`
	// Shared-group runs only: whether the value was generated, kept or
	// rotated, and what happened at each member. Never the value itself.
	ValueSource string                    `json:"value_source,omitempty"`
	Members     []sharedGroupMemberStatus `json:"members,omitempty"`
}

// ListSecretIntakeTargets GET /v1/secrets/intake/targets
func (h *Handler) ListSecretIntakeTargets(c *gin.Context) {
	targets, err := secretsintake.ListTargets()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load intake registry"})
		return
	}
	// Public-safe fields only
	type row struct {
		InitializationOnly bool                          `json:"initialization_only,omitempty"`
		ID                 string                        `json:"id"`
		Label              string                        `json:"label"`
		Description        string                        `json:"description"`
		VaultPath          string                        `json:"vault_path"`
		Namespace          string                        `json:"namespace"`
		Keys               []string                      `json:"keys"`
		Generation         *secretsintake.GeneratePolicy `json:"generation,omitempty"`
	}
	groups, err := secretsintake.ListGroups()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load intake registry"})
		return
	}
	out := make([]row, 0, len(targets))
	for _, t := range targets {
		out = append(out, row{
			InitializationOnly: t.ID == waybillIntakeTarget || t.ID == secretsintake.ForgeSightBrandPilotTarget,
			ID:                 t.ID,
			Label:              t.Label,
			Description:        t.Description,
			VaultPath:          t.VaultPath,
			Namespace:          t.Namespace,
			Keys:               t.Keys,
			Generation:         t.Generate,
		})
	}
	c.JSON(http.StatusOK, gin.H{"targets": out, "groups": groups})
}

// SubmitSecretIntake POST /v1/secrets/intake — write-only; values never returned.
func (h *Handler) SubmitSecretIntake(c *gin.Context) {
	if h.vaultClient == nil || !h.vaultClient.IsEnabled() {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error":   "vault_writer_disabled",
			"message": "Enable ENCLII_SECRET_ROTATION_ENABLED with ENCLII_VAULT_ADDRESS and ENCLII_VAULT_TOKEN",
		})
		return
	}

	var req secretIntakeSubmitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "message": err.Error()})
		return
	}
	req.Target = strings.TrimSpace(req.Target)
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Target == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "message": "target is required"})
		return
	}
	// Older servers reject this dedicated request because it intentionally
	// omits the generic values and generate fields. Older clients cannot
	// accidentally initialize or rotate this target on an upgraded server.
	waybill := req.Target == waybillIntakeTarget
	if waybill != req.WaybillInitialize || (waybill && (len(req.Values) != 0 || len(req.Generate) != 0)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_waybill_initialization", "message": "Use the dedicated Waybill initialization request without values or generate."})
		return
	}
	if waybill {
		req.Generate = []string{"waybill_internal_api_key"}
	}
	if len(req.Values) == 0 && len(req.Generate) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "message": "values or generate is required"})
		return
	}
	if req.Reason == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "message": "reason is required"})
		return
	}

	target, err := secretsintake.GetTarget(req.Target)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown_target", "message": err.Error()})
		return
	}

	// A shared-group member holds the value its group minted for every member;
	// a single-target write, generated or supplied, would split the copies.
	if target.Generate != nil && target.Generate.Group != "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "shared_group_member",
			"message": fmt.Sprintf("target %q is written only by its shared group: enclii secrets intake group %s", target.ID, target.Generate.Group),
		})
		return
	}

	updates, keysWritten, err := validateIntakeValues(target, req.Values)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_values", "message": err.Error()})
		return
	}
	if err := secretsintake.ValidatePanalEnrollment(target.ID, updates); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_values", "message": err.Error()})
		return
	}

	keysGenerated, err := applyGeneratedIntakeValues(target, req.Generate, updates)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_generate", "message": err.Error()})
		return
	}
	if len(keysGenerated) > 0 {
		keysWritten = append(keysWritten, keysGenerated...)
		sort.Strings(keysWritten)
	}

	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_values", "message": "no values supplied"})
		return
	}

	ctx := c.Request.Context()
	if err := appendKarafielIntakeOrigin(target, updates); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_staging_origin"})
		return
	}
	var vaultVersion int
	signingAuthority := target.ID == "karafiel/hcm-signing-bindings" || target.ID == "symbiosis-hcm/signing-bindings"
	telesiaSessionBootstrap := target.ID == "telesia/web-session" && len(keysGenerated) == 1
	var projectionVersion string
	if waybill {
		projectionVersion = h.waybillProjectionVersion(ctx, target)
		if projectionVersion == "" {
			c.JSON(http.StatusPreconditionFailed, gin.H{"error": "waybill_projection_unverified", "message": "verify the dedicated projection before initializing Waybill"})
			return
		}
	}
	pilot := target.ID == secretsintake.ForgeSightBrandPilotTarget
	if pilot {
		initializer, ok := h.vaultClient.(forgeSightBrandPilotInitializer)
		if !ok || target.VaultPath != secretsintake.ForgeSightBrandPilotPath {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "vault_initializer_disabled"})
			return
		}
		vaultVersion, err = initializeForgeSightPilot(ctx, initializer, req.Values)
	} else if waybill || signingAuthority || telesiaSessionBootstrap || (target.Generate != nil && target.Generate.Profile != "") {
		initializer, ok := h.vaultClient.(vaultSecretInitializer)
		if !ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "vault_initializer_disabled", "message": "atomic secret initialization is unavailable"})
			return
		}
		vaultVersion, err = initializer.InitializeSecretData(ctx, target.VaultPath, updates)
	} else {
		vaultVersion, err = h.vaultClient.MergeSecretData(ctx, target.VaultPath, updates)
	}
	if err != nil {
		if errors.Is(err, lockbox.ErrSecretInitializationOutcomeUnknown) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "vault_initialization_outcome_unknown", "message": "initialization receipt unavailable; inspect custody before proceeding, do not retry"})
			return
		}
		if pilot {
			reportForgeSightPilotFailure(c, err)
			return
		}
		if errors.Is(err, lockbox.ErrSecretInitializationConflict) {
			if waybill {
				c.JSON(http.StatusConflict, gin.H{"error": "vault_initialization_conflict", "message": "Waybill custody exists or changed. Inspect the existing binding before proceeding. No rotation was attempted."})
				return
			}
			if signingAuthority {
				c.JSON(http.StatusConflict, gin.H{"error": "vault_initialization_conflict", "message": "signing authority already exists or changed; inspect and review the existing binding, do not retry blindly"})
				return
			}
			if telesiaSessionBootstrap {
				c.JSON(http.StatusConflict, gin.H{"error": "vault_initialization_conflict", "message": "Telesia session signing custody already exists or changed. Inspect the existing custody before retrying."})
				return
			}
			c.JSON(http.StatusConflict, gin.H{"error": "vault_initialization_conflict", "message": "staging custody already exists or changed; no retry or rotation was performed"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "vault_merge_failed", "message": "failed to write to Vault"})
		return
	}

	now := time.Now().UTC()
	intakeID := fmt.Sprintf("int_%d", now.UnixNano())
	refreshed := false
	if !pilot && target.ExternalSecret != "" && target.Namespace != "" && h.k8sClient != nil && h.k8sClient.DynamicClient != nil {
		_, refreshErr := h.patchExternalSecretAnnotationsAtVersion(ctx, target.Namespace, target.ExternalSecret, map[string]string{
			"force-sync":                      fmt.Sprintf("%d", now.Unix()),
			"enclii.dev/last-ops-operation":   "ops.secrets.intake",
			"enclii.dev/last-ops-reason":      req.Reason,
			"enclii.dev/last-ops-requested":   now.Format(time.RFC3339),
			"enclii.dev/secret-intake-id":     intakeID,
			"enclii.dev/secret-intake-target": target.ID,
			"enclii.dev/secret-intake-source": intakeSourceLabel(keysWritten, keysGenerated),
		}, projectionVersion)
		refreshed = refreshErr == nil
	}

	actorSub, _ := c.Get("user_id")
	actorStr, _ := actorSub.(string)

	status := secretIntakeStatus{
		IntakeID:                intakeID,
		TargetID:                target.ID,
		TargetLabel:             target.Label,
		Status:                  "ready",
		VaultPath:               target.VaultPath,
		Namespace:               target.Namespace,
		ExternalSecret:          target.ExternalSecret,
		KeysWritten:             keysWritten,
		KeysGenerated:           keysGenerated,
		VaultVersion:            vaultVersion,
		ExternalSecretRefreshed: refreshed,
		Reason:                  req.Reason,
		ActorSub:                actorStr,
		CreatedAt:               now,
		ExpiresAt:               now.Add(24 * time.Hour),
		Message:                 intakeStatusMessage(keysGenerated),
	}

	if waybill {
		// This receipt is immutable. Even a successful patch only requests sync.
		status.Status = "initialized"
		status.Message = "Waybill custody initialized. Verify a fresh Ready=True and SecretSynced before caller rollout. Do not resubmit."
	}
	if pilot {
		status.Status = "initialized"
		status.Message = "Pilot custody initialized. No refresh requested. Keep marks off until separately approved and verified. Do not resubmit."
	}
	if err := h.saveIntakeStatus(ctx, status); err != nil {
		// Vault write succeeded; status cache failure is non-fatal
		if waybill || pilot {
			status.Message += " Status cache unavailable."
		} else {
			status.Message = "Secret merged into Vault; status cache unavailable"
		}
	}

	c.JSON(http.StatusAccepted, status.receipt())
}

// Neither a merge nor a group initializer can establish a new, whole document.
// Require the dedicated writer and the first version receipt.
func initializeForgeSightPilot(ctx context.Context, writer forgeSightBrandPilotInitializer, values map[string]string) (int, error) {
	version, err := writer.InitializeForgeSightBrandPilot(ctx, values)
	if err == nil && version != 1 {
		return 0, lockbox.ErrSecretInitializationOutcomeUnknown
	}
	return version, err
}

func reportForgeSightPilotFailure(c *gin.Context, err error) {
	if errors.Is(err, lockbox.ErrSecretInitializationConflict) {
		c.JSON(http.StatusConflict, gin.H{"error": "vault_initialization_conflict", "message": "Pilot custody exists or changed. Stop and request owner review."})
		return
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "vault_initialization_failed", "message": "Pilot creation refused. Check custody and policy before proceeding."})
}

// Preserve authenticated operator attribution in the internal journal. The
// same person may be on the pilot roster, so omit it from both receipt views.
func (s secretIntakeStatus) receipt() secretIntakeStatus {
	if s.TargetID == secretsintake.ForgeSightBrandPilotTarget {
		s.ActorSub = ""
	}
	return s
}

// GetSecretIntakeStatus GET /v1/secrets/intake/:id
func (h *Handler) GetSecretIntakeStatus(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	status, err := h.loadIntakeStatus(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found", "message": "intake id not found or expired"})
		return
	}
	c.JSON(http.StatusOK, status.receipt())
}

func validateIntakeValues(target secretsintake.Target, values map[string]string) (map[string]interface{}, []string, error) {
	if target.ID == secretsintake.ForgeSightBrandPilotTarget {
		if _, err := secretsintake.ForgeSightBrandPilotProperties(values); err != nil {
			return nil, nil, err
		}
	}
	if err := secretsintake.ValidateNautaInternationalDetails(target.ID, values); err != nil {
		return nil, nil, err
	}
	allowed := make(map[string]struct{}, len(target.Keys))
	for _, k := range target.Keys {
		allowed[strings.ToUpper(strings.TrimSpace(k))] = struct{}{}
	}
	updates := make(map[string]interface{})
	var keysWritten []string
	for rawKey, rawVal := range values {
		key := strings.ToUpper(strings.TrimSpace(rawKey))
		val := strings.TrimSpace(rawVal)
		if key == "" || val == "" {
			return nil, nil, fmt.Errorf("empty key or value")
		}
		if _, ok := allowed[key]; !ok {
			return nil, nil, fmt.Errorf("key %q is not allowed for target %q (allowed: %v)", key, target.ID, target.Keys)
		}
		normalized := normalizeVaultSecretKey(key)
		if normalized == "" {
			return nil, nil, fmt.Errorf("key %q normalizes to empty Vault key", key)
		}
		if _, exists := updates[normalized]; exists {
			return nil, nil, fmt.Errorf("duplicate key after normalization: %q", normalized)
		}
		updates[normalized] = val
		keysWritten = append(keysWritten, key)
	}
	sort.Strings(keysWritten)
	return updates, keysWritten, nil
}

// applyGeneratedIntakeValues mints values for the requested keys and merges them
// into updates. Generated values are returned to nobody: they go into the Vault
// merge map and the key NAMES come back for the audit record.
func applyGeneratedIntakeValues(target secretsintake.Target, generate []string, updates map[string]interface{}) ([]string, error) {
	if target.Generate != nil && target.Generate.Profile != "" {
		values, keys, err := generatedProfileValues(target, generate, updates)
		if err != nil {
			return nil, err
		}
		for key, value := range values {
			updates[key] = value
		}
		return keys, nil
	}
	if len(generate) == 0 {
		return nil, nil
	}
	if target.Generate != nil && target.Generate.Disabled {
		return nil, fmt.Errorf("target %q is supplied-only; generation is disabled", target.ID)
	}
	allowed := make(map[string]struct{}, len(target.Keys))
	for _, k := range target.Keys {
		allowed[strings.ToUpper(strings.TrimSpace(k))] = struct{}{}
	}
	var keysGenerated []string
	seen := make(map[string]struct{}, len(generate))
	for _, rawKey := range generate {
		key := strings.ToUpper(strings.TrimSpace(rawKey))
		if key == "" {
			return nil, fmt.Errorf("empty key in generate list")
		}
		if _, ok := allowed[key]; !ok {
			return nil, fmt.Errorf("key %q is not allowed for target %q (allowed: %v)", key, target.ID, target.Keys)
		}
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("key %q requested twice in generate", key)
		}
		seen[key] = struct{}{}
		normalized := normalizeVaultSecretKey(key)
		if normalized == "" {
			return nil, fmt.Errorf("key %q normalizes to empty Vault key", key)
		}
		// A key cannot be both supplied and generated: silently preferring one
		// would leave the operator unsure which value actually landed in Vault.
		if _, exists := updates[normalized]; exists {
			return nil, fmt.Errorf("key %q was both supplied and requested for generation", key)
		}
		value, err := generateSecretValue(target.GenerateBytes())
		if err != nil {
			return nil, fmt.Errorf("generate value for %q: %w", key, err)
		}
		updates[normalized] = value
		keysGenerated = append(keysGenerated, key)
	}
	sort.Strings(keysGenerated)
	return keysGenerated, nil
}

// generateSecretValue returns n bytes of crypto/rand as unpadded base64url —
// URL- and env-var-safe, so a generated key can travel in a feed URL or a
// container environment without re-encoding.
func generateSecretValue(n int) (string, error) {
	if n <= 0 {
		n = secretsintake.DefaultGenerateBytes
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (h *Handler) saveIntakeStatus(ctx context.Context, status secretIntakeStatus) error {
	data, err := json.Marshal(status)
	if err != nil {
		return err
	}
	intakeStatusFallback.Store(status.IntakeID, data)
	if h.cache == nil {
		return nil
	}
	ttl := time.Until(status.ExpiresAt)
	if ttl < time.Minute {
		ttl = 24 * time.Hour
	}
	if err := h.cache.Set(ctx, secretIntakeCachePrefix+status.IntakeID, data, ttl); err != nil {
		return err
	}
	return nil
}

func (h *Handler) loadIntakeStatus(ctx context.Context, id string) (secretIntakeStatus, error) {
	var zero secretIntakeStatus
	if raw, ok := intakeStatusFallback.Load(id); ok {
		if data, ok := raw.([]byte); ok {
			var status secretIntakeStatus
			if err := json.Unmarshal(data, &status); err == nil {
				return status, nil
			}
		}
	}
	if h.cache == nil {
		return zero, fmt.Errorf("not found")
	}
	data, err := h.cache.Get(ctx, secretIntakeCachePrefix+id)
	if err != nil || len(data) == 0 {
		return zero, fmt.Errorf("not found")
	}
	var status secretIntakeStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return zero, err
	}
	return status, nil
}

// intakeSourceLabel describes, for the audit annotation, whether the keys in
// this intake were supplied by the operator, generated by Switchyard, or both.
// It records key PROVENANCE, never key values.
func intakeSourceLabel(keysWritten, keysGenerated []string) string {
	switch {
	case len(keysGenerated) == 0:
		return "supplied"
	case len(keysGenerated) == len(keysWritten):
		return "generated"
	default:
		return "mixed"
	}
}

func intakeStatusMessage(keysGenerated []string) string {
	if len(keysGenerated) > 0 {
		return fmt.Sprintf("Secret merged into Vault; %d key(s) generated server-side and never returned by this API", len(keysGenerated))
	}
	return "Secret merged into Vault; values are not retrievable via this API"
}
