package api

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/provisioning"
)

const (
	caAccount  = "acct-fixture"
	caVault    = "secret/enclii"
	caKeyID    = "cloudflare_analytics_read_token_id"
	caKeyToken = "cloudflare_analytics_read_token"
	caBucket   = "backups-fixture"
)

// caCloudflare answers the token API and the GraphQL analytics endpoint, and
// counts every mutation, so "nothing was minted" is a number, not a hope.
type caCloudflare struct {
	mu            sync.Mutex // the read's sections query concurrently
	server        *httptest.Server
	onMint        func() // runs after a token is minted, before the answer is sent
	onProbe       func() // runs when the new token is probed
	mintNoValue   bool
	mintForbid    bool
	probeRefused  bool
	readForbidden bool
	mints         int
	probes        int
	revokes       []string
	graphqlTokens []string
	lastVariables map[string]any
}

func newCACloudflare(t *testing.T) *caCloudflare {
	t.Helper()
	cf := &caCloudflare{}
	cf.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case r.Method == http.MethodPost && path == "/graphql":
			cf.mu.Lock()
			cf.graphqlTokens = append(cf.graphqlTokens, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			cf.mu.Unlock()
			var body struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			refuse := func(status int, message string) {
				w.WriteHeader(status)
				_, _ = fmt.Fprintf(w, `{"data":null,"errors":[{"message":%q}]}`, message)
			}
			switch {
			case strings.Contains(body.Query, "query Probe"):
				cf.probes++
				if cf.onProbe != nil {
					cf.onProbe()
				}
				if cf.probeRefused {
					refuse(http.StatusForbidden, "not authorized for that account")
					return
				}
				_, _ = w.Write([]byte(`{"data":{"viewer":{"accounts":[{"probe":[{"sum":{"requests":1}}]}]}},"errors":null}`))
			case cf.readForbidden:
				refuse(http.StatusForbidden, "not authorized for that account")
			case strings.Contains(body.Query, "query R2ByAction"):
				cf.mu.Lock()
				cf.lastVariables = body.Variables
				cf.mu.Unlock()
				_, _ = w.Write([]byte(`{"data":{"viewer":{"accounts":[{"g":[
					{"sum":{"requests":940},"dimensions":{"actionType":"ListObjects","actionStatus":"success"}},
					{"sum":{"requests":60},"dimensions":{"actionType":"PutObject","actionStatus":"success"}},
					{"sum":{"requests":500},"dimensions":{"actionType":"HeadObject","actionStatus":"userError"}}
				]}]}},"errors":null}`))
			default:
				_, _ = w.Write([]byte(`{"data":{"viewer":{"accounts":[{}]}},"errors":null}`))
			}
		case strings.HasSuffix(path, "/tokens/permission_groups"):
			if got := r.URL.Query().Get("scope"); got != "com.cloudflare.api.account" {
				t.Errorf("the analytics group is account-scoped, got scope %q", got)
			}
			_, _ = fmt.Fprintf(w, `{"success":true,"errors":[],"result":[{"id":"pg-analytics","name":%q,"scopes":["com.cloudflare.api.account"]}]}`,
				"Account Analytics Read")
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/tokens"):
			if cf.mintForbid {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9109,"message":"Unauthorized to access requested resource"}]}`))
				return
			}
			cf.mints++
			var body struct {
				Name     string `json:"name"`
				Policies []struct {
					Effect           string `json:"effect"`
					PermissionGroups []struct {
						ID string `json:"id"`
					} `json:"permission_groups"`
					Resources map[string]string `json:"resources"`
				} `json:"policies"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			want := "com.cloudflare.api.account." + caAccount
			if len(body.Policies) != 1 || body.Policies[0].Effect != "allow" ||
				len(body.Policies[0].PermissionGroups) != 1 || body.Policies[0].PermissionGroups[0].ID != "pg-analytics" ||
				len(body.Policies[0].Resources) != 1 || body.Policies[0].Resources[want] != "*" {
				t.Errorf("the token must hold only Account Analytics Read on the one account: %+v", body.Policies)
			}
			if !strings.HasPrefix(body.Name, "enclii-analytics-read-") {
				t.Errorf("token name %q is not recognisable", body.Name)
			}
			if cf.onMint != nil {
				cf.onMint()
			}
			if cf.mintNoValue {
				_, _ = fmt.Fprintf(w, `{"success":true,"errors":[],"result":{"id":"tok-%d","value":""}}`, cf.mints)
				return
			}
			_, _ = fmt.Fprintf(w, `{"success":true,"errors":[],"result":{"id":"tok-%d","value":"raw-analytics-token-%d"}}`, cf.mints, cf.mints)
		case r.Method == http.MethodDelete && strings.Contains(path, "/tokens/"):
			cf.revokes = append(cf.revokes, path[strings.LastIndex(path, "/")+1:])
			_, _ = w.Write([]byte(`{"success":true,"errors":[],"result":{}}`))
		default:
			t.Errorf("unexpected Cloudflare request %s %s", r.Method, path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(cf.server.Close)
	return cf
}

type caFixture struct {
	router  *gin.Engine
	handler *Handler
	cf      *caCloudflare
	vault   *fakeVault
	mock    sqlmock.Sqlmock
	logFile string
	// reqCtx, when set, is the context of the next requests: a test cancels it
	// to play a caller that went away.
	reqCtx context.Context
}

// noTokenArg matches any audit_logs argument that does not carry a token
// value, so "the token never reaches an audit row" is asserted, not assumed.
type noTokenArg struct{}

func (noTokenArg) Match(v driver.Value) bool {
	return !strings.Contains(fmt.Sprint(v), "raw-analytics-token") && !strings.Contains(fmt.Sprintf("%s", v), "raw-analytics-token")
}

// commitThenFailVault stores the write and then reports an error, the way a
// timeout after the commit does.
type commitThenFailVault struct{ *fakeVault }

func (v commitThenFailVault) MergeSecretData(ctx context.Context, path string, updates map[string]interface{}) (int, error) {
	_, _ = v.fakeVault.MergeSecretData(ctx, path, updates)
	return 0, errors.New("context deadline exceeded")
}

func newCAFixture(t *testing.T) *caFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	prevAttempts, prevDelay := cloudflareAnalyticsProbeAttempts, cloudflareAnalyticsProbeDelay
	cloudflareAnalyticsProbeAttempts, cloudflareAnalyticsProbeDelay = 2, 0
	t.Cleanup(func() { cloudflareAnalyticsProbeAttempts, cloudflareAnalyticsProbeDelay = prevAttempts, prevDelay })
	logFile := filepath.Join(t.TempDir(), "switchyard.log")
	logger, err := logging.NewStructuredLogger(&logging.LogConfig{Level: "debug", Format: "json", Output: logFile})
	require.NoError(t, err)
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })
	cf := newCACloudflare(t)
	vault := newFakeVault()
	h := &Handler{
		logger:        logger,
		r2Provisioner: provisioning.NewR2ProvisionerWithBaseURL("cf-api-token-fixture", caAccount, cf.server.URL, logger),
		vaultClient:   vault,
		repos:         &db.Repositories{AuditLogs: db.NewAuditLogRepository(database)},
	}
	actor := uuid.New()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_id", actor.String())
		c.Set("user_email", "ops@example.test")
		c.Next()
	})
	router.POST("/v1/ops/:domain/:action", h.HandleOpsOperation)
	router.POST("/v1/providers/:provider/:action", h.HandleProviderOperation)
	return &caFixture{router: router, handler: h, cf: cf, vault: vault, mock: mock, logFile: logFile}
}

func (f *caFixture) send(t *testing.T, path string, req operatorOperationRequest) (int, map[string]any, string) {
	t.Helper()
	body, err := json.Marshal(req)
	require.NoError(t, err)
	httpReq := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	if f.reqCtx != nil {
		httpReq = httpReq.WithContext(f.reqCtx)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, httpReq)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
	return rec.Code, resp, rec.Body.String()
}

func (f *caFixture) post(t *testing.T, req operatorOperationRequest) (int, map[string]any, string) {
	t.Helper()
	req.Operation = opsSecretsProvisionCloudflareAnalyticsOperation
	return f.send(t, "/v1/ops/secrets/provision-cloudflare-analytics", req)
}

func (f *caFixture) dryRun(t *testing.T, args map[string]string) (map[string]any, string) {
	t.Helper()
	code, resp, _ := f.post(t, operatorOperationRequest{DryRun: true, Args: args})
	require.Equal(t, http.StatusOK, code, resp)
	data, ok := resp["data"].(map[string]any)
	require.True(t, ok, resp)
	hash, _ := data["plan_hash"].(string)
	require.Len(t, hash, 64)
	return data, hash
}

func (f *caFixture) apply(t *testing.T, hash string, extra map[string]string) (int, map[string]any, string) {
	t.Helper()
	args := map[string]string{"expected_plan": hash}
	for k, v := range extra {
		args[k] = v
	}
	return f.post(t, operatorOperationRequest{Reason: "read R2 operations by call type", IdempotencyKey: "cf-analytics-1", Args: args})
}

func (f *caFixture) expectAuditRows(n int) {
	args := make([]driver.Value, 16) // the sixteen columns of an audit row
	for i := range args {
		args[i] = noTokenArg{}
	}
	for i := 0; i < n; i++ {
		f.mock.ExpectExec(`INSERT INTO audit_logs`).WithArgs(args...).WillReturnResult(sqlmock.NewResult(1, 1))
	}
}

func TestOpsSecretsProvisionCloudflareAnalyticsIsAnAdvertisedOperation(t *testing.T) {
	require.True(t, operationSupported("secrets", "provision-cloudflare-analytics", opsCapabilities))
}

func TestOpsSecretsProvisionCloudflareAnalyticsDryRunWritesNothing(t *testing.T) {
	f := newCAFixture(t)
	data, _ := f.dryRun(t, nil)
	assert.Equal(t, "mint", data["token_action"])
	assert.Equal(t, caVault, data["vault_path"])
	assert.Equal(t, []any{caKeyID, caKeyToken}, data["vault_keys"])
	assert.Contains(t, data["token_scope"], "Account Analytics Read")
	assert.Zero(t, f.cf.mints)
	assert.Zero(t, f.cf.probes)
	assert.Zero(t, f.vault.writes)
	assert.NoError(t, f.mock.ExpectationsWereMet(), "a dry run writes no audit row")
}

func TestOpsSecretsProvisionCloudflareAnalyticsApplyIsBoundToTheReviewedPlan(t *testing.T) {
	f := newCAFixture(t)
	code, resp, _ := f.post(t, operatorOperationRequest{Reason: "r", IdempotencyKey: "k"})
	assert.Equal(t, http.StatusBadRequest, code, resp)
	code, resp, _ = f.post(t, operatorOperationRequest{Reason: "r", Args: map[string]string{"expected_plan": strings.Repeat("0", 64)}})
	assert.Equal(t, http.StatusBadRequest, code, "an idempotency key is required: %v", resp)

	_, hash := f.dryRun(t, nil)
	// A half-written credential appeared between the review and the apply.
	f.vault.data[caVault] = map[string]interface{}{caKeyID: "tok-stray"}
	code, resp, _ = f.apply(t, hash, nil)
	assert.Equal(t, http.StatusConflict, code, resp)
	assert.Zero(t, f.cf.mints, "a stale plan mints nothing")
	assert.Zero(t, f.vault.writes)
	assert.NoError(t, f.mock.ExpectationsWereMet())
}

func TestOpsSecretsProvisionCloudflareAnalyticsMintsOnceVerifiesAndNeverReturnsOrLogsTheToken(t *testing.T) {
	f := newCAFixture(t)
	_, hash := f.dryRun(t, nil)
	f.expectAuditRows(2)
	code, resp, body := f.apply(t, hash, nil)
	require.Equal(t, http.StatusOK, code, resp)
	assert.Equal(t, "succeeded", resp["status"])
	assert.NoError(t, f.mock.ExpectationsWereMet(), "a request row before the mint and a result row after it")

	assert.Equal(t, 1, f.cf.mints)
	assert.Equal(t, 1, f.cf.probes)
	assert.Equal(t, []string{"raw-analytics-token-1"}, f.cf.graphqlTokens, "the probe reads with the NEW token, not the provisioning token")
	assert.Equal(t, "tok-1", f.vault.str(t, caVault, caKeyID))
	assert.Equal(t, "raw-analytics-token-1", f.vault.str(t, caVault, caKeyToken))
	data := resp["data"].(map[string]any)
	assert.Equal(t, "tok-1", data["token_id"])
	assert.Equal(t, true, data["read_verified"])

	assert.NotContains(t, body, "raw-analytics-token-1", "the token is never returned")
	logs, err := os.ReadFile(f.logFile)
	require.NoError(t, err)
	assert.NotContains(t, string(logs), "raw-analytics-token-1", "the token is never logged")
	assert.Contains(t, string(logs), "tok-1", "the non-secret token id is the revocation handle")

	// Idempotent: the same apply again finds the credential and writes nothing.
	code, resp, _ = f.apply(t, hash, nil)
	require.Equal(t, http.StatusOK, code, resp)
	assert.Contains(t, resp["summary"], "already provisioned")
	assert.Equal(t, 1, f.cf.mints, "no second token")
	assert.Equal(t, 1, f.vault.writes)
	assert.NoError(t, f.mock.ExpectationsWereMet())
}

func TestOpsSecretsProvisionCloudflareAnalyticsRotatesOnlyWhenAskedAndRevokesThePreviousToken(t *testing.T) {
	f := newCAFixture(t)
	f.vault.data[caVault] = map[string]interface{}{caKeyID: "tok-old", caKeyToken: "old-token", "database_url": "kept"}

	data, _ := f.dryRun(t, nil)
	assert.Equal(t, "keep", data["token_action"])

	data, hash := f.dryRun(t, map[string]string{"rotate": "true"})
	assert.Equal(t, "rotate", data["token_action"])
	assert.Equal(t, "tok-old", data["current_token_id"])

	f.expectAuditRows(2)
	code, resp, _ := f.apply(t, hash, map[string]string{"rotate": "true"})
	require.Equal(t, http.StatusOK, code, resp)
	assert.Equal(t, "tok-1", f.vault.str(t, caVault, caKeyID))
	assert.Equal(t, "kept", f.vault.str(t, caVault, "database_url"), "a merge keeps the other enclii properties")
	assert.Equal(t, []string{"tok-old"}, f.cf.revokes, "the reader is the only consumer and reads Vault per request, so the old token goes at once")
	out := resp["data"].(map[string]any)
	assert.Equal(t, "tok-old", out["previous_token_id"])
	assert.Equal(t, true, out["previous_token_revoked"])

	// The rotation's plan is spent: replaying it is refused, never a second mint.
	code, _, _ = f.apply(t, hash, map[string]string{"rotate": "true"})
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, 1, f.cf.mints)
}

func TestOpsSecretsProvisionCloudflareAnalyticsNamesTheMissingCloudflarePermission(t *testing.T) {
	f := newCAFixture(t)
	f.cf.mintForbid = true
	_, hash := f.dryRun(t, nil)
	f.expectAuditRows(2)
	code, resp, _ := f.apply(t, hash, nil)
	assert.Equal(t, http.StatusFailedDependency, code, resp)
	assert.Equal(t, "blocked", resp["status"])
	summary, _ := resp["summary"].(string)
	assert.Contains(t, summary, `"API Tokens Write"`)
	assert.Contains(t, summary, `"Account Analytics Read"`)
	assert.Contains(t, summary, "Nothing was written to Vault")
	assert.Zero(t, f.vault.writes)
	assert.NoError(t, f.mock.ExpectationsWereMet(), "the refusal is recorded as a failure row")
}

func TestOpsSecretsProvisionCloudflareAnalyticsRevokesATokenThatCannotRead(t *testing.T) {
	f := newCAFixture(t)
	f.cf.probeRefused = true
	_, hash := f.dryRun(t, nil)
	f.expectAuditRows(2)
	code, resp, body := f.apply(t, hash, nil)
	assert.Equal(t, http.StatusFailedDependency, code, resp, "an upstream failure is sent as 424 so the summary survives the edge")
	assert.Contains(t, resp["summary"], "could not read R2 analytics")
	assert.Contains(t, resp["summary"], "the new token was revoked")
	assert.Equal(t, 2, f.cf.probes, "the probe is retried while a new token propagates")
	assert.Equal(t, []string{"tok-1"}, f.cf.revokes)
	assert.Zero(t, f.vault.writes, "Vault only ever holds a token that worked once")
	assert.NotContains(t, body, "raw-analytics-token-1")
}

func TestOpsSecretsProvisionCloudflareAnalyticsRevokesTheTokenWhenVaultRefusesTheWrite(t *testing.T) {
	f := newCAFixture(t)
	f.vault.writeErr[caVault] = errors.New("permission denied")
	_, hash := f.dryRun(t, nil)
	f.expectAuditRows(2)
	code, resp, _ := f.apply(t, hash, nil)
	assert.Equal(t, http.StatusFailedDependency, code, resp)
	assert.Contains(t, resp["summary"], "the new token was revoked")
	assert.Equal(t, []string{"tok-1"}, f.cf.revokes, "a token nobody holds is revoked")
}

func TestOpsSecretsProvisionCloudflareAnalyticsMintsNothingWithoutAnAuditRow(t *testing.T) {
	f := newCAFixture(t)
	_, hash := f.dryRun(t, nil)
	f.mock.ExpectExec(`INSERT INTO audit_logs`).WillReturnError(assert.AnError)
	code, resp, _ := f.apply(t, hash, nil)
	assert.Equal(t, http.StatusServiceUnavailable, code, resp)
	assert.Zero(t, f.cf.mints)
}

func TestOpsSecretsProvisionCloudflareAnalyticsFinishesWhenTheCallerGoesAway(t *testing.T) {
	f := newCAFixture(t)
	_, hash := f.dryRun(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	f.reqCtx = ctx
	f.cf.onMint = cancel // the caller times out the moment the token exists
	f.expectAuditRows(2)
	code, resp, _ := f.apply(t, hash, nil)
	require.Equal(t, http.StatusOK, code, resp)
	assert.Equal(t, "tok-1", f.vault.str(t, caVault, caKeyID), "a token that was minted is stored, not orphaned")
	assert.Empty(t, f.cf.revokes)
	assert.NoError(t, f.mock.ExpectationsWereMet(), "both audit rows are written on the detached context")
}

func TestOpsSecretsProvisionCloudflareAnalyticsYieldsToAnotherApplyThatWonTheRace(t *testing.T) {
	f := newCAFixture(t)
	_, hash := f.dryRun(t, nil)
	// Another replica stores its own token while this one is probing.
	f.cf.onProbe = func() {
		f.vault.data[caVault] = map[string]interface{}{caKeyID: "tok-other", caKeyToken: "other-token"}
	}
	f.expectAuditRows(2)
	code, resp, _ := f.apply(t, hash, nil)
	assert.Equal(t, http.StatusConflict, code, resp)
	assert.Equal(t, []string{"tok-1"}, f.cf.revokes, "the loser revokes its own token")
	assert.Equal(t, "tok-other", f.vault.str(t, caVault, caKeyID), "and does not overwrite the winner")
	assert.Zero(t, f.vault.writes)
}

func TestOpsSecretsProvisionCloudflareAnalyticsKeepsATokenVaultHoldsDespiteAWriteError(t *testing.T) {
	f := newCAFixture(t)
	f.handler.vaultClient = commitThenFailVault{f.vault}
	_, hash := f.dryRun(t, nil)
	f.expectAuditRows(2)
	code, resp, _ := f.apply(t, hash, nil)
	require.Equal(t, http.StatusOK, code, resp)
	assert.Empty(t, f.cf.revokes, "revoking a token Vault holds would leave a dead credential in place")
	assert.Equal(t, "tok-1", f.vault.str(t, caVault, caKeyID))
	assert.Contains(t, fmt.Sprint(resp["warnings"]), "holds the new token")
}

func TestOpsSecretsProvisionCloudflareAnalyticsRevokesATokenWhoseValueNeverArrived(t *testing.T) {
	f := newCAFixture(t)
	f.cf.mintNoValue = true
	_, hash := f.dryRun(t, nil)
	f.expectAuditRows(2)
	code, resp, _ := f.apply(t, hash, nil)
	assert.Equal(t, http.StatusFailedDependency, code, resp)
	assert.Equal(t, []string{"tok-1"}, f.cf.revokes, "a token nobody can use is revoked at once")
	assert.Zero(t, f.vault.writes)
}

// The read side: providers.cloudflare.r2.

func (f *caFixture) readR2(t *testing.T, args map[string]string) (int, map[string]any, string) {
	t.Helper()
	return f.send(t, "/v1/providers/cloudflare/r2", operatorOperationRequest{Operation: "providers.cloudflare.r2", DryRun: true, Args: args})
}

func TestProvidersCloudflareR2SaysHowToProvisionTheCredentialWhenItIsMissing(t *testing.T) {
	f := newCAFixture(t)
	code, resp, _ := f.readR2(t, map[string]string{"target": caBucket})
	require.Equal(t, http.StatusOK, code, resp)
	assert.Equal(t, "adapter_unconfigured", resp["status"])
	next := fmt.Sprint(resp["next"])
	assert.Contains(t, next, "enclii ops secrets provision-cloudflare-analytics")
	assert.Empty(t, f.cf.graphqlTokens, "no query is sent without the read-only token; the provisioning token is never used to read")
}

func TestProvidersCloudflareR2ReadsOperationsByCallTypeWithTheReadOnlyToken(t *testing.T) {
	f := newCAFixture(t)
	f.vault.data[caVault] = map[string]interface{}{caKeyID: "tok-7", caKeyToken: "stored-analytics-token"}
	code, resp, body := f.readR2(t, map[string]string{"target": caBucket})
	require.Equal(t, http.StatusOK, code, resp)
	require.Equal(t, "succeeded", resp["status"], resp)
	data := resp["data"].(map[string]any)
	usage := data["usage"].(map[string]any)
	totals := usage["totals"].(map[string]any)
	assert.EqualValues(t, 1000, totals["class_a"])
	assert.EqualValues(t, 940, totals["class_a_list"])
	assert.EqualValues(t, 60, totals["class_a_write"])
	assert.EqualValues(t, 500, totals["class_b"])
	assert.Equal(t, "bucket", usage["scope"])
	assert.EqualValues(t, 168, usage["hours"], "seven days by default")
	assert.Contains(t, resp["summary"], "940 listings")
	cred := data["credential"].(map[string]any)
	assert.Equal(t, "tok-7", cred["token_id"])
	assert.Equal(t, false, cred["secretValuesExposed"])
	assert.NotContains(t, body, "stored-analytics-token", "the token is never returned")
	for _, token := range f.cf.graphqlTokens {
		assert.Equal(t, "stored-analytics-token", token)
	}
	assert.Equal(t, caBucket, f.cf.lastVariables["bucket"])
	assert.Zero(t, f.vault.writes, "a read writes nothing")
}

func TestProvidersCloudflareR2PeriodArguments(t *testing.T) {
	f := newCAFixture(t)
	f.vault.data[caVault] = map[string]interface{}{caKeyID: "tok-7", caKeyToken: "stored-analytics-token"}

	_, resp, _ := f.readR2(t, map[string]string{"days": "2"})
	require.Equal(t, "succeeded", resp["status"], resp)
	usage := resp["data"].(map[string]any)["usage"].(map[string]any)
	assert.EqualValues(t, 48, usage["hours"])
	assert.Equal(t, "account", usage["scope"], "no bucket means the whole account")

	_, resp, _ = f.readR2(t, map[string]string{"since": "2026-11-28T00:00:00Z", "until": "2026-12-05T00:00:00Z"})
	require.Equal(t, "succeeded", resp["status"], resp)
	assert.Equal(t, "2026-11-28T00:00:00Z", f.cf.lastVariables["start"])
	assert.Equal(t, "2026-12-05T00:00:00Z", f.cf.lastVariables["end"])

	sent := len(f.cf.graphqlTokens)
	for name, args := range map[string]map[string]string{
		"days out of range": {"days": "40"},
		"days not a number": {"days": "week"},
		"since and days":    {"since": "2026-11-28T00:00:00Z", "days": "3"},
		"unparseable since": {"since": "yesterday"},
		"range over 31 d":   {"since": "2026-10-01T00:00:00Z", "until": "2026-12-05T00:00:00Z"},
		"bad bucket":        {"target": "Not_A_Bucket"},
		"pattern prefix":    {"prefixes": "cnpg/%"},
	} {
		_, resp, _ = f.readR2(t, args)
		assert.NotEqual(t, "succeeded", resp["status"], name)
	}
	assert.Equal(t, sent, len(f.cf.graphqlTokens), "an invalid request sends nothing to Cloudflare")
}

func TestProvidersCloudflareR2ARefusedTokenPointsAtRotation(t *testing.T) {
	f := newCAFixture(t)
	f.vault.data[caVault] = map[string]interface{}{caKeyID: "tok-7", caKeyToken: "stored-analytics-token"}
	f.cf.readForbidden = true
	_, resp, body := f.readR2(t, map[string]string{"target": caBucket})
	assert.Equal(t, "failed", resp["status"], resp)
	assert.Contains(t, fmt.Sprint(resp["next"]), "--rotate")
	assert.NotContains(t, body, "stored-analytics-token")
}
