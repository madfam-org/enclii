package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
)

func ruleInventoryFixture(now time.Time) string {
	return fmt.Sprintf(`{"status":"success","data":{"groups":[
		{"name":"logging-delivery","rules":[{"name":"LokiUnavailable","type":"alerting","health":"ok","state":"inactive",
		"query":"private-expression","duration":600,"lastEvaluation":%[1]q,"alerts":[]}]},
		{"name":"storage-capacity","rules":[{"name":"PersistentVolumeExpansionStalled","type":"alerting","health":"ok",
		"state":"firing","duration":3600,"lastEvaluation":%[1]q,"alerts":[
		{"state":"pending","labels":{"instance":"private-label"}},{"state":"firing","annotations":{"summary":"private-message"}}]}]}
	]}}`, now.Format(time.RFC3339Nano))
}

func TestInventoryAlertRulesProjection(t *testing.T) {
	now := time.Now().UTC()
	fixture := ruleInventoryFixture(now.Add(-time.Minute))
	result := parseInventoryAlertRules([]byte(fixture), now)
	require.Equal(t, "observed", result.Status)
	require.Len(t, result.Rules, 2)
	loki := result.Rules[lokiAvailabilityRule]
	require.Equal(t, int64(600), loki.HoldSeconds)
	require.Equal(t, "inactive", loki.State)
	require.Equal(t, now.Add(-time.Minute), loki.LastEvaluation)
	volume := result.Rules[volumeExpansionRule]
	require.Equal(t, "ok", volume.Health)
	require.Equal(t, 1, volume.Firing)
	require.Equal(t, 1, volume.Pending)
	require.Equal(t, int64(3600), volume.HoldSeconds)
	body, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(body), "private-")

	errRule := strings.Replace(fixture, `"health":"ok"`, `"health":"err","lastError":"private-evaluation-error"`, 1)
	result = parseInventoryAlertRules([]byte(errRule), now)
	require.Equal(t, "err", result.Rules[lokiAvailabilityRule].Health)
	body, err = json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(body), "private-")

	pending := strings.ReplaceAll(fixture, `"state":"firing"`, `"state":"pending"`)
	result = parseInventoryAlertRules([]byte(pending), now)
	require.Equal(t, 2, result.Rules[volumeExpansionRule].Pending)
	require.Equal(t, "pending", result.Rules[volumeExpansionRule].State)
}

func TestInventoryAlertRulesUnknown(t *testing.T) {
	now := time.Now().UTC()
	fixture := ruleInventoryFixture(now)
	for name, raw := range map[string]string{
		"missing":             "{}",
		"malformed":           "{",
		"failed":              strings.Replace(fixture, "success", "error", 1),
		"partial":             strings.Replace(fixture, `"data"`, `"warnings":["partial"],"data"`, 1),
		"duplicate group":     strings.Replace(fixture, "storage-capacity", "logging-delivery", 1),
		"wrong rule":          strings.Replace(fixture, lokiAvailabilityRule, volumeExpansionRule, 1),
		"wrong type":          strings.Replace(fixture, "alerting", "recording", 1),
		"wrong health":        strings.Replace(fixture, `"ok"`, `"other"`, 1),
		"inconsistent health": strings.Replace(fixture, `"health":"ok"`, `"health":"ok","lastError":"stale"`, 1),
		"inconsistent state":  strings.Replace(fixture, "inactive", "firing", 1),
		"unknown alert":       strings.Replace(fixture, "pending", "unknown", 1),
		"missing duration":    strings.Replace(fixture, `"duration":600,`, "", 1),
		"negative duration":   strings.Replace(fixture, `"duration":600`, `"duration":-1`, 1),
		"stale":               ruleInventoryFixture(now.Add(-3*time.Minute - time.Second)),
		"future":              ruleInventoryFixture(now.Add(time.Second)),
	} {
		t.Run(name, func(t *testing.T) {
			got := parseInventoryAlertRules([]byte(raw), now)
			require.Equal(t, "unknown", got.Status)
			require.Nil(t, got.Rules)
		})
	}
}

func TestInventoryAlertRulesFixedRead(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := calls.Add(1)
		requirements := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/api/v1/rules" || len(requirements) != 2 || requirements.Get("type") != "alert" ||
			strings.Join(requirements["rule_name[]"], ",") != "LokiUnavailable,PersistentVolumeExpansionStalled" {
			t.Error("unexpected upstream request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch count {
		case 1:
			_, _ = w.Write([]byte(ruleInventoryFixture(time.Now())))
		case 2:
			http.Redirect(w, r, "/never", http.StatusFound)
		case 3:
			_, _ = w.Write([]byte(ruleInventoryFixture(time.Now()) + strings.Repeat(" ", maxDeliveryBody)))
		default:
			http.Error(w, "private-error", http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	h := &Handler{}
	require.Equal(t, "unknown", h.inventoryAlertRules(t.Context()).Status)
	h.config = &config.Config{LoggingDeliveryPrometheusURL: srv.URL + "/"}
	require.Equal(t, "observed", h.inventoryAlertRules(t.Context()).Status)
	for range 3 {
		require.Equal(t, "unknown", h.inventoryAlertRules(t.Context()).Status)
	}
	for _, base := range []string{"", srv.URL + "/other", srv.URL + "?query=other", srv.URL + "#other", strings.Replace(srv.URL, "://", "://user@", 1)} {
		h.config.LoggingDeliveryPrometheusURL = base
		require.Equal(t, "unknown", h.inventoryAlertRules(t.Context()).Status)
	}
	srv.Close()
	require.Equal(t, int32(4), calls.Load())
}

func TestInventoryAlertRulesRefusesOtherOperations(t *testing.T) {
	h := &Handler{}
	for _, req := range []operatorOperationRequest{{}, {DryRun: true, Args: map[string]string{"query": "other"}}} {
		resp := h.readPlatformInventory(t.Context(), "alert-rules", "ops.inventory.alert-rules", req)
		require.Equal(t, "failed", resp.Status)
		require.Nil(t, resp.Data)
	}
	got := h.readPlatformInventory(t.Context(), "alert-rules", "ops.inventory.other", operatorOperationRequest{DryRun: true})
	require.Equal(t, "failed", got.Status)
	require.Nil(t, got.Data)
}

func TestInventoryAlertRulesPlatformRoute(t *testing.T) {
	h, mock, cleanup := setupTenantScopeHandler(t)
	defer cleanup()
	h.auth = &auth.JWTManager{}
	h.config = &config.Config{}
	id := uuid.New()
	engine := gin.New()
	engine.Use(withUserContext(id, "admin"))
	registerOperatorRoutes(engine.Group("/v1"), h)
	for _, body := range []string{`{"dry_run":true}`, `{"dry_run":true,"scope":{"namespace":"other"}}`, `{"dry_run":true,"args":{"target":"other"}}`} {
		mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(true))
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/ops/inventory/alert-rules", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, req)
		var got operatorOperationResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		if body == `{"dry_run":true}` {
			require.Equal(t, "succeeded", got.Status)
			require.True(t, got.DryRun)
		} else {
			require.Equal(t, "failed", got.Status)
			require.Nil(t, got.Data)
		}
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
