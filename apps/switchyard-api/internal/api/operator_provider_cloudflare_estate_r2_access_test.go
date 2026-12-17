package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/cloudflare"
)

func TestCloudflareR2BucketListsTheAccountsBuckets(t *testing.T) {
	f := newCFEFixture(t)
	resp, _ := f.call(t, "r2-bucket", "")
	require.Equal(t, "succeeded", resp["status"], resp)
	data := resp["data"].(map[string]any)
	require.EqualValues(t, 2, data["count"])
	require.Equal(t, "assets-fixture", data["buckets"].([]any)[0].(map[string]any)["name"], "sorted by name")
	require.Empty(t, f.fake.graphqlSeen, "the list reads no usage")
}

func TestCloudflareR2BucketReadsOneBucketSectionBySection(t *testing.T) {
	f := newCFEFixture(t)
	f.fake.managedOn = true
	resp, _ := f.call(t, "r2-bucket", cfeBucket)
	require.Equal(t, "succeeded", resp["status"], resp)
	data := resp["data"].(map[string]any)
	require.Equal(t, "enam", data["bucket"].(map[string]any)["location"])

	public := data["public_access"].(map[string]any)
	require.Equal(t, true, public["exposed"])
	require.Equal(t, true, public["managed"].(map[string]any)["enabled"])
	require.EqualValues(t, 1, public["custom_domains"].(map[string]any)["count"])

	usage := data["usage"].(map[string]any)
	require.Equal(t, true, usage["available"], usage)
	month := usage["month"].(map[string]any)
	require.Equal(t, "2026-12-01T00:00:00Z", month["since"], "the calendar month to date, in UTC")
	require.EqualValues(t, 100, month["bucket_operations"].(map[string]any)["class_a"])
	require.EqualValues(t, 1000, month["bucket_operations"].(map[string]any)["class_b"])
	require.EqualValues(t, 5000, month["bucket_storage"].(map[string]any)["payload_bytes"])
	accountStorage := month["account_storage"].(map[string]any)
	require.EqualValues(t, 2, accountStorage["buckets"])
	require.EqualValues(t, 7000, accountStorage["payload_bytes"], "each bucket's latest reading, summed once")
	allowance := usage["account_against_free_allowance"].(map[string]any)
	require.EqualValues(t, 400, allowance["class_a"].(map[string]any)["used"])
	require.EqualValues(t, 1_000_000, allowance["class_a"].(map[string]any)["limit"])
	require.EqualValues(t, 0.25, usage["bucket_share_of_class_a"])
	require.Equal(t, []string{cfeAnalyticsToken, cfeAnalyticsToken, cfeAnalyticsToken, cfeAnalyticsToken}, f.fake.graphqlSeen,
		"usage reads with the read-only analytics token only")

	deps := data["dependents"].(map[string]any)
	require.Equal(t, true, deps["complete"])
	require.EqualValues(t, 3, deps["count"])
	secret := deps["secrets"].(map[string]any)["items"].([]any)[0].(map[string]any)
	require.Equal(t, "tenant-a", secret["namespace"])
	require.Equal(t, true, secret["managed"])
	require.Equal(t, "project-a", secret["provisioned_project"])
	require.Equal(t, "repo1", deps["pgbackrest"].(map[string]any)["items"].([]any)[0].(map[string]any)["repository"])
	require.Equal(t, "longhorn", deps["longhorn"].(map[string]any)["items"].([]any)[0].(map[string]any)["path"])

	warnings, _ := json.Marshal(resp["warnings"])
	require.Contains(t, string(warnings), "r2.dev URL is on")
	require.Nil(t, resp["next"], "the analytics token exists")
}

func TestCloudflareR2BucketWithoutTheAnalyticsTokenStillReadsTheRest(t *testing.T) {
	f := newCFEFixture(t)
	f.vault.data["secret/enclii"] = map[string]any{}
	resp, _ := f.call(t, "r2-bucket", cfeBucket)
	require.Equal(t, "succeeded", resp["status"])
	usage := resp["data"].(map[string]any)["usage"].(map[string]any)
	require.Equal(t, false, usage["configured"])
	require.Equal(t, cloudflareAnalyticsIntakeTarget, usage["intake_target"])
	next, _ := json.Marshal(resp["next"])
	require.Contains(t, string(next), "provision-cloudflare-analytics")
	require.Empty(t, f.fake.graphqlSeen)
	for _, raw := range resp["data"].(map[string]any)["operations"].([]any) {
		require.Equal(t, false, raw.(map[string]any)["available"])
	}
}

func TestCloudflareR2BucketRejectsABadOrUnknownBucket(t *testing.T) {
	f := newCFEFixture(t)
	resp, _ := f.call(t, "r2-bucket", "Bad_Bucket")
	require.Equal(t, "invalid_request", resp["status"])
	resp, _ = f.call(t, "r2-bucket", "missing-fixture")
	require.Equal(t, "invalid_request", resp["status"])
	require.Contains(t, resp["warnings"].([]any)[0], "no R2 bucket")
}

func TestPgBackRestS3BucketsReadsOnlyS3Repositories(t *testing.T) {
	conf := "# repo9-type=s3\n[global]\nrepo1-type=s3\nrepo1-s3-bucket= b1 \nrepo1-path=/p\nrepo2-type=sftp\nrepo2-s3-bucket=b2\nrepo3-type=s3\nrepox-type=s3\n"
	require.Equal(t, map[string][2]string{"1": {"b1", "/p"}}, pgbackrestS3Buckets(conf))
}

func TestCloudflareAccessListsTheApplications(t *testing.T) {
	f := newCFEFixture(t)
	resp, _ := f.call(t, "access", "")
	require.Equal(t, "succeeded", resp["status"], resp)
	data := resp["data"].(map[string]any)
	require.EqualValues(t, 2, data["count"])
	apps := data["applications"].([]any)
	require.Equal(t, "Assets", apps[0].(map[string]any)["name"], "sorted by name")
	ops := apps[1].(map[string]any)
	require.Equal(t, []any{"ops.example.test", "ops.example.test/admin"}, ops["domains"])
	require.EqualValues(t, 1, ops["policies"])
	limit := data["limits"].(map[string]any)["applications_per_account"].(map[string]any)
	require.EqualValues(t, cloudflareAccessAppsPerAccount, limit["limit"])
}

func TestCloudflareAccessReadsOneApplication(t *testing.T) {
	f := newCFEFixture(t)
	resp, _ := f.call(t, "access", cfeAccessApp)
	require.Equal(t, "succeeded", resp["status"], resp)
	data := resp["data"].(map[string]any)

	policies := data["policies"].([]any)
	require.Equal(t, "staff", policies[0].(map[string]any)["name"], "in precedence order")
	require.Equal(t, []any{"email_domain", "group"}, policies[0].(map[string]any)["include_kinds"])
	require.EqualValues(t, 1, policies[0].(map[string]any)["require"])
	health := data["health"].(map[string]any)
	require.Equal(t, true, health["open_to_all"])
	require.EqualValues(t, 1, health["allow_policies"])

	limits := data["limits"].(map[string]any)
	require.EqualValues(t, 2, limits["domains"].(map[string]any)["used"])
	require.EqualValues(t, 4, limits["rules"].(map[string]any)["used"])

	protects := data["protects"].(map[string]any)
	items := protects["items"].([]any)
	app := items[0].(map[string]any)
	require.Equal(t, "app.example.test", app["hostname"])
	require.Equal(t, "tenant-a", app["tunnel_route"].(map[string]any)["backend"].(map[string]any)["namespace"])
	require.Equal(t, []any{"junction"}, app["declared_by"])
	unrouted := items[1].(map[string]any)
	require.Equal(t, "unrouted.example.test", unrouted["hostname"], "the path is not part of the hostname")
	require.Nil(t, unrouted["tunnel_route"])
	require.Equal(t, []any{}, unrouted["declared_by"])

	require.Equal(t, []any{"app.example.test"}, data["enclii_domains"].(map[string]any)["items"])
	warnings, _ := json.Marshal(resp["warnings"])
	require.Contains(t, string(warnings), `policy \"health checks\" has decision bypass for everyone`)
	for _, raw := range data["operations"].([]any) {
		require.Equal(t, false, raw.(map[string]any)["available"], "no Access write is offered yet")
	}
}

func TestCloudflareAccessRejectsABadApplicationID(t *testing.T) {
	f := newCFEFixture(t)
	resp, _ := f.call(t, "access", "ops-console")
	require.Equal(t, "invalid_request", resp["status"])
}

func TestAccessAppDomainsPrefersDestinations(t *testing.T) {
	require.Equal(t, []string{"a.example.test"}, accessAppDomains(cloudflare.AccessApp{
		Domain: "legacy.example.test", Destinations: []cloudflare.AccessDestination{{Type: "public", URI: "a.example.test"}, {Type: "via_mcp_server_portal", URI: "x"}, {Type: "public", URI: "A.example.test"}},
	}))
	require.Equal(t, []string{"s.example.test"}, accessAppDomains(cloudflare.AccessApp{Domain: "d.example.test", SelfHostedDomains: []string{"s.example.test"}}))
	require.Equal(t, []string{"d.example.test"}, accessAppDomains(cloudflare.AccessApp{Domain: "d.example.test"}))
	require.Equal(t, "*.example.test", accessDomainHost("*.Example.test/admin"))
}

func TestAccessPolicyRowsWarnings(t *testing.T) {
	_, warnings, open := accessPolicyRows(cloudflare.AccessApp{})
	require.False(t, open)
	require.Contains(t, warnings[0], "no policy")
	_, warnings, _ = accessPolicyRows(cloudflare.AccessApp{Policies: []cloudflare.AccessAppPolicy{{Name: "block", Decision: "deny"}}})
	require.Contains(t, warnings[0], "no policy allows anyone in")
	everyone := []json.RawMessage{json.RawMessage(`{"everyone":{}}`)}
	_, _, open = accessPolicyRows(cloudflare.AccessApp{Policies: []cloudflare.AccessAppPolicy{
		{Name: "all", Decision: "allow", Include: everyone, Require: []json.RawMessage{json.RawMessage(`{"email_domain":{}}`)}},
	}})
	require.False(t, open, "a requirement narrows everyone")
}

// The Cloudflare estate reads answer to tenant zero only, like the hetzner
// provider; the other Cloudflare actions keep their guards. Invalid JSON
// proves the refusal happens before any parsing.
func TestCloudflareEstateRoutesAnswerToTenantZeroOnly(t *testing.T) {
	const tenantZero = "operating-team"
	cases := []struct {
		name     string
		platform bool
		member   bool
		want     int
	}{
		{name: "tenant-zero operator", platform: true, member: true, want: http.StatusBadRequest},
		{name: "platform rank outside the team", platform: true, member: false, want: http.StatusForbidden},
		{name: "team member without platform rank", platform: false, want: http.StatusForbidden},
	}
	for _, action := range []string{"tunnel", "r2-bucket", "access"} {
		for _, tc := range cases {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				t.Setenv(tenantZeroTeamEnv, tenantZero)
				h, mock, cleanup := setupTenantScopeHandler(t)
				defer cleanup()
				h.auth = &auth.JWTManager{}
				userID := uuid.New()
				mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).
					WithArgs(userID).
					WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(tc.platform))
				if tc.platform {
					mock.ExpectQuery(`SELECT EXISTS \(SELECT 1 FROM team_members tm JOIN teams t`).WithArgs(userID, tenantZero).
						WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(tc.member))
				}
				require.Equal(t, tc.want, cfeRouteStatus(t, h, userID, "/v1/providers/cloudflare/"+action))
				require.NoError(t, mock.ExpectationsWereMet())
			})
		}
	}

	t.Run("unconfigured tenant zero refuses before any lookup", func(t *testing.T) {
		t.Setenv(tenantZeroTeamEnv, "")
		h, mock, cleanup := setupTenantScopeHandler(t)
		defer cleanup()
		h.auth = &auth.JWTManager{}
		require.Equal(t, http.StatusForbidden, cfeRouteStatus(t, h, uuid.New(), "/v1/providers/cloudflare/access"))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	// The admin role guard answers, not the tenant-zero one: this harness
	// sets no user_role, so RequireRole answers 401, where the tenant-zero
	// guard (unconfigured here) would answer 403. No database lookup runs.
	t.Run("the zones read keeps the admin role guard", func(t *testing.T) {
		t.Setenv(tenantZeroTeamEnv, "")
		h, mock, cleanup := setupTenantScopeHandler(t)
		defer cleanup()
		h.auth = &auth.JWTManager{}
		require.Equal(t, http.StatusUnauthorized, cfeRouteStatus(t, h, uuid.New(), "/v1/providers/cloudflare/zones"))
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func cfeRouteStatus(t *testing.T, h *Handler, userID uuid.UUID, path string) int {
	t.Helper()
	engine := gin.New()
	engine.Use(withUserContext(userID, "admin"))
	registerOperatorRoutes(engine.Group("/v1"), h)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{"))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(w, req)
	return w.Code
}
