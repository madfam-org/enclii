package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

const scopeHoldersOrg = "1a6233ef-185f-43ee-9181-e2591fbb2643"

func scopeHolderItem(id, clientID, name, audience string, scopes ...string) map[string]interface{} {
	return map[string]interface{}{
		"id": id, "client_id": clientID, "name": name, "audience": audience, "organization_id": scopeHoldersOrg,
		"redirect_uris": []string{}, "allowed_scopes": scopes, "grant_types": []string{"client_credentials"},
		"is_confidential": true, "is_active": true,
	}
}

// runScopeHolders runs `secrets provision oidc scope-holders` against a fake
// Janua admin API with the internal API key set in the environment, and
// returns stdout, every request the fake received and the command error.
func runScopeHolders(t *testing.T, clients []map[string]interface{}, args ...string) (string, []string, error) {
	t.Helper()
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path+" internal_key="+r.Header.Get("X-Internal-API-Key")+" auth="+r.Header.Get("Authorization"))
		mu.Unlock()
		if r.URL.Path == "/api/v1/oauth/clients/admin/all" {
			items := []interface{}{}
			for _, c := range clients {
				item := map[string]interface{}{}
				for k, v := range c {
					if k != "organization_id" {
						item[k] = v
					}
				}
				items = append(items, item)
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"clients": items, "total": len(items)})
			return
		}
		for _, c := range clients {
			if r.URL.Path == "/api/v1/oauth/clients/"+c["id"].(string) {
				_ = json.NewEncoder(w).Encode(c)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	t.Setenv("ENCLII_JANUA_API_URL", server.URL)
	t.Setenv("JANUA_INTERNAL_API_KEY", "internal-fixture-must-be-ignored")

	cfg := &config.Config{APIEndpoint: server.URL, APIToken: "fixture-admin"}
	root := newSecretsProvisionCommand(cfg)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"oidc", "scope-holders"}, args...))
	root.SilenceUsage = true
	root.SilenceErrors = true
	err := root.Execute()
	mu.Lock()
	defer mu.Unlock()
	return out.String(), append([]string(nil), requests...), err
}

func requireAdminGETsOnly(t *testing.T, requests []string) {
	t.Helper()
	require.NotEmpty(t, requests)
	for _, req := range requests {
		require.True(t, strings.HasPrefix(req, "GET /api/v1/oauth/clients/"), req)
		require.NotContains(t, req, "/register")
		require.NotContains(t, req, "/internal/")
		require.Contains(t, req, " internal_key= auth=Bearer fixture-admin", "the internal API key in the environment is never sent")
	}
}

func TestScopeHoldersCommandCleanAuditExitsZero(t *testing.T) {
	other := scopeHolderItem("00000000-0000-4000-8000-000000000001", "jnc_other_client", "Other client", "other-api", "other:read")
	out, requests, err := runScopeHolders(t, []map[string]interface{}{other}, "--scope", "nauta-plinth-alerts:publish", "--json")
	require.NoError(t, err)
	require.Equal(t, exitcodes.Success, exitcodes.FromError(err))
	var report map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	keys := make([]string, 0, len(report))
	for k := range report {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	require.Equal(t, []string{"clients", "declared", "holders", "listed", "scope", "undeclared"}, keys)
	require.Equal(t, "nauta-plinth-alerts:publish", report["scope"])
	require.EqualValues(t, 1, report["listed"])
	require.EqualValues(t, 0, report["holders"])
	requireAdminGETsOnly(t, requests)
}

func TestScopeHoldersCommandDeclaredHolderExitsZero(t *testing.T) {
	declared := scopeHolderItem("00000000-0000-4000-8000-000000000002", "jnc_v6ThX057I0lFf8YqLQEeC3gqpSf82ixY", "Karafiel → Nauta Panal (publisher)", "nauta-api", "nauta-plinth-alerts:publish")
	out, requests, err := runScopeHolders(t, []map[string]interface{}{declared}, "--scope", "nauta-plinth-alerts:publish")
	require.NoError(t, err)
	require.Contains(t, out, "holder declared=true platform=karafiel-nauta-panal")
	require.Contains(t, out, "scope=nauta-plinth-alerts:publish listed=1 holders=1 declared=1 undeclared=0\n")
	requireAdminGETsOnly(t, requests)
}

func TestScopeHoldersCommandUndeclaredHolderExitsTwo(t *testing.T) {
	stray := scopeHolderItem("00000000-0000-4000-8000-000000000003", "jnc_stray_publisher", "Stray publisher", "nauta-api", "nauta-plinth-alerts:publish")
	out, requests, err := runScopeHolders(t, []map[string]interface{}{stray}, "--scope", "nauta-plinth-alerts:publish")
	require.Error(t, err)
	require.Equal(t, exitcodes.ReviewRequired, exitcodes.FromError(err))
	require.Contains(t, out, `holder declared=false platform=- id=00000000-0000-4000-8000-000000000003 client_id=jnc_stray_publisher name="Stray publisher" audience=nauta-api organization_id=`+scopeHoldersOrg)
	require.Contains(t, out, "listed=1 holders=1 declared=0 undeclared=1")
	require.NotContains(t, strings.ToLower(out), "secret")
	requireAdminGETsOnly(t, requests)
}

func TestScopeHoldersCommandErrorsExitOneWithNoOutput(t *testing.T) {
	out, _, err := runScopeHolders(t, nil, "--scope", "nauta-plinth-alerts:publish")
	require.ErrorContains(t, err, "listed=0")
	require.Equal(t, 1, exitcodes.FromError(err))
	require.Empty(t, out)
}

func TestScopeHoldersCommandRefusesBadScopeAndMutatingFlagsLocally(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--scope", ""},
		{"--scope", "a:b,c:d"},
		{"--scope", "a:b c:d"},
		{"--scope", "not-a-scope"},
		{"--scope", "nauta-plinth-alerts:publish", "--reason", "x"},
		{"--scope", "nauta-plinth-alerts:publish", "--platform", "karafiel-nauta-panal"},
		{"--scope", "nauta-plinth-alerts:publish", "--registry", "other.yaml"},
		{"--scope", "nauta-plinth-alerts:publish", "--rotate-secret"},
		{"--scope", "nauta-plinth-alerts:publish", "--intake-profile", "default"},
		{"--scope", "nauta-plinth-alerts:publish", "--dry-run"},
		{"--scope", "nauta-plinth-alerts:publish", "--all"},
		{"--scope", "nauta-plinth-alerts:publish", "--organization-id", scopeHoldersOrg},
		{"--scope", "nauta-plinth-alerts:publish", "--keychain"},
		{"--scope", "nauta-plinth-alerts:publish", "--grace-hours", "0"},
	} {
		out, requests, err := runScopeHolders(t, nil, args...)
		require.Error(t, err, "%v accepted", args)
		require.Equal(t, 1, exitcodes.FromError(err))
		require.Empty(t, out)
		require.Empty(t, requests, "%v reached Janua", args)
	}
}
