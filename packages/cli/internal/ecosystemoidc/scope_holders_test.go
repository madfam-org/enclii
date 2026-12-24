package ecosystemoidc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	panalScope      = "nauta-plinth-alerts:publish"
	madfamOrgUUID   = "1a6233ef-185f-43ee-9181-e2591fbb2643"
	scopeAuditToken = "fixture-admin-session"
)

// scopeInventory is a fake Janua admin API: it serves the paged inventory and
// per-client detail, and records every request so a test can prove the audit
// issued admin GETs only.
type scopeInventory struct {
	t        *testing.T
	clients  []remoteOAuthClient
	total    int                                            // reported total; len(clients) when zero
	endless  bool                                           // every page is full and the total never ends
	noTotal  bool                                           // pages carry no total field
	totalOn  map[int]int                                    // page number -> reported total, overriding total
	status   map[int]int                                    // page number -> HTTP status
	mutate   func(path string, wire map[string]interface{}) // edit an item or detail on the wire
	mu       sync.Mutex
	requests []string
}

func (f *scopeInventory) serve() *JanuaClient {
	f.t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+scopeAuditToken || r.Header.Get("X-Internal-API-Key") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		wire := func(c remoteOAuthClient, path string) map[string]interface{} {
			out := map[string]interface{}{}
			raw, _ := json.Marshal(c)
			_ = json.Unmarshal(raw, &out)
			delete(out, "client_secret")
			if strings.HasSuffix(path, "/all") {
				delete(out, "organization_id") // native admin lists omit it
			}
			if f.mutate != nil {
				f.mutate(path, out)
			}
			return out
		}
		if r.URL.Path == "/api/v1/oauth/clients/admin/all" {
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if code, ok := f.status[page]; ok {
				w.WriteHeader(code)
				return
			}
			items := []interface{}{}
			total := f.total
			if total == 0 {
				total = len(f.clients)
			}
			if f.endless {
				total = 1_000_000
				for i := 0; i < inventoryPageSize; i++ {
					items = append(items, wire(numberedClient(page*inventoryPageSize+i), r.URL.Path))
				}
			} else {
				for i := (page - 1) * inventoryPageSize; i < page*inventoryPageSize && i < len(f.clients); i++ {
					items = append(items, wire(f.clients[i], r.URL.Path))
				}
			}
			if t, ok := f.totalOn[page]; ok {
				total = t
			}
			body := map[string]interface{}{"clients": items, "total": total}
			if f.noTotal {
				delete(body, "total")
			}
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		for _, c := range f.clients {
			if r.URL.Path == "/api/v1/oauth/clients/"+c.ID {
				_ = json.NewEncoder(w).Encode(wire(c, r.URL.Path))
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	f.t.Cleanup(server.Close)
	return &JanuaClient{BaseURL: server.URL, AdminToken: scopeAuditToken, InternalAPIKey: "internal-fixture-must-not-be-used", HTTP: server.Client()}
}

// assertReadOnly fails unless every request was an admin GET on the inventory
// or one client's detail.
func (f *scopeInventory) assertReadOnly() {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(f.t, f.requests)
	for _, req := range f.requests {
		require.True(f.t, strings.HasPrefix(req, "GET /api/v1/oauth/clients/"), req)
		require.NotContains(f.t, req, "/register")
		require.NotContains(f.t, req, "/internal/")
		require.NotContains(f.t, req, "/rotate")
	}
}

func (f *scopeInventory) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, req := range f.requests {
		if strings.HasPrefix(req, prefix) {
			n++
		}
	}
	return n
}

func numberedClient(n int) remoteOAuthClient {
	return remoteOAuthClient{
		ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", n+1), ClientID: fmt.Sprintf("jnc_fixture_%06d", n), Name: fmt.Sprintf("fixture-client-%d", n),
		Audience: pointer("fixture-api"), OrganizationID: pointer(madfamOrgUUID), RedirectURIs: []string{},
		AllowedScopes: []string{"fixture:read"}, GrantTypes: []string{"client_credentials"}, IsConfidential: true, IsActive: true,
	}
}

func panalHolder(n int, name string) remoteOAuthClient {
	c := numberedClient(n)
	c.Name = name
	c.Audience = pointer("nauta-api")
	c.AllowedScopes = []string{panalScope}
	return c
}

func auditRegistry(t *testing.T) *Registry {
	t.Helper()
	reg, err := LoadRegistry("")
	require.NoError(t, err)
	return reg
}

// unpinnedAuditRegistry is the embedded registry with the three Panal
// publishers' pinned client ids cleared, so a test can exercise matching an
// unpinned platform by exact name (the state before their first provision run).
func unpinnedAuditRegistry(t *testing.T) *Registry {
	t.Helper()
	reg := auditRegistry(t)
	for _, id := range []string{"karafiel-nauta-panal", "avala-nauta-panal", "dhanam-nauta-panal"} {
		platform := reg.Platforms[id]
		platform.JanuaClient.ClientID = ""
		reg.Platforms[id] = platform
	}
	return reg
}

func TestScopeHoldersZeroHoldersIsClean(t *testing.T) {
	f := &scopeInventory{t: t, clients: []remoteOAuthClient{numberedClient(0), numberedClient(1)}}
	report, err := f.serve().ScopeHolders(context.Background(), auditRegistry(t), panalScope)
	require.NoError(t, err)
	require.Equal(t, ScopeHoldersReport{Scope: panalScope, Listed: 2, Clients: []ScopeHolder{}}, report)
	require.Equal(t, "scope="+panalScope+" listed=2 holders=0 declared=0 undeclared=0\n", FormatScopeHoldersHuman(report))
	require.Equal(t, 0, f.count("GET /api/v1/oauth/clients/0"), "no detail read without a holder")
	f.assertReadOnly()
}

func TestScopeHoldersReportsUndeclaredHolderMetadata(t *testing.T) {
	stray := panalHolder(1, "Unreviewed publisher")
	f := &scopeInventory{t: t, clients: []remoteOAuthClient{numberedClient(0), stray}}
	report, err := f.serve().ScopeHolders(context.Background(), auditRegistry(t), panalScope)
	require.NoError(t, err)
	require.Equal(t, 2, report.Listed)
	require.Equal(t, 1, report.Holders)
	require.Equal(t, 0, report.Declared)
	require.Equal(t, 1, report.Undeclared)
	require.Equal(t, ScopeHolder{
		ID: stray.ID, ClientID: stray.ClientID, Name: stray.Name, Audience: pointer("nauta-api"),
		OrganizationID: pointer(madfamOrgUUID), GrantTypes: []string{"client_credentials"}, IsConfidential: true, IsActive: true,
	}, report.Clients[0], "organization_id comes from the detail read")
	human := FormatScopeHoldersHuman(report)
	require.Contains(t, human, "holder declared=false platform=- id="+stray.ID+" client_id="+stray.ClientID+` name="Unreviewed publisher" audience=nauta-api organization_id=`+madfamOrgUUID)
	require.Contains(t, human, "listed=2 holders=1 declared=0 undeclared=1")
	f.assertReadOnly()
}

func TestScopeHoldersDeclaredByUnpinnedName(t *testing.T) {
	reg := unpinnedAuditRegistry(t)
	declared := panalHolder(0, reg.Platforms["karafiel-nauta-panal"].JanuaClient.Name)
	// Same name but a different organization: a lookalike, never declared.
	lookalike := panalHolder(1, reg.Platforms["avala-nauta-panal"].JanuaClient.Name)
	lookalike.OrganizationID = pointer("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")
	f := &scopeInventory{t: t, clients: []remoteOAuthClient{declared, lookalike, numberedClient(2)}}
	report, err := f.serve().ScopeHolders(context.Background(), reg, panalScope)
	require.NoError(t, err)
	require.Equal(t, 3, report.Listed)
	require.Equal(t, 2, report.Holders)
	require.Equal(t, 1, report.Declared)
	require.Equal(t, 1, report.Undeclared)
	require.True(t, report.Clients[0].Declared)
	require.Equal(t, "karafiel-nauta-panal", report.Clients[0].Platform)
	require.False(t, report.Clients[1].Declared)
	require.Empty(t, report.Clients[1].Platform)

	// The declared holder alone is a clean audit.
	f = &scopeInventory{t: t, clients: []remoteOAuthClient{declared}}
	report, err = f.serve().ScopeHolders(context.Background(), reg, panalScope)
	require.NoError(t, err)
	require.Equal(t, 0, report.Undeclared)
	require.Contains(t, FormatScopeHoldersHuman(report), "holder declared=true platform=karafiel-nauta-panal")
	f.assertReadOnly()
}

func TestScopeHoldersPinnedMismatchIsUndeclared(t *testing.T) {
	reg := &Registry{Issuer: "https://issuer.example.test", Platforms: map[string]Platform{
		"pinned-publisher": {IntakeTarget: "fixture/target", JanuaClient: JanuaClientSpec{
			Name: "Pinned publisher", ClientKey: "pinned-publisher", ClientID: "jnc_reviewed_pin", Audience: "nauta-api",
			IsConfidential: truePtr(), OrganizationID: madfamOrgUUID, AllowedScopes: []string{panalScope}, GrantTypes: []string{"client_credentials"},
		}},
	}}
	// Same name, audience, organization and grants, but not the pinned id.
	holder := panalHolder(0, "Pinned publisher")
	f := &scopeInventory{t: t, clients: []remoteOAuthClient{holder}}
	report, err := f.serve().ScopeHolders(context.Background(), reg, panalScope)
	require.NoError(t, err)
	require.Equal(t, 1, report.Undeclared)
	require.False(t, report.Clients[0].Declared)

	// The pinned id itself is declared.
	holder.ClientID = "jnc_reviewed_pin"
	f = &scopeInventory{t: t, clients: []remoteOAuthClient{holder}}
	report, err = f.serve().ScopeHolders(context.Background(), reg, panalScope)
	require.NoError(t, err)
	require.Equal(t, 1, report.Declared)
	require.Equal(t, "pinned-publisher", report.Clients[0].Platform)
}

func TestScopeHoldersPagesTheWholeInventory(t *testing.T) {
	var clients []remoteOAuthClient
	for i := 0; i < 250; i++ {
		clients = append(clients, numberedClient(i))
	}
	clients[180] = panalHolder(180, "Second-page publisher")
	f := &scopeInventory{t: t, clients: clients}
	report, err := f.serve().ScopeHolders(context.Background(), auditRegistry(t), panalScope)
	require.NoError(t, err)
	require.Equal(t, 250, report.Listed)
	require.Equal(t, 1, report.Holders)
	require.Equal(t, "Second-page publisher", report.Clients[0].Name)
	require.Equal(t, 3, f.count("GET /api/v1/oauth/clients/admin/all"))
	f.assertReadOnly()
}

func TestScopeHoldersRefusesWithoutPartialResult(t *testing.T) {
	holder := panalHolder(0, "Some publisher")
	var twoPages []remoteOAuthClient
	for i := 0; i < 150; i++ {
		twoPages = append(twoPages, numberedClient(i))
	}
	cases := map[string]*scopeInventory{
		"empty inventory":       {clients: nil},
		"non-200 first page":    {clients: []remoteOAuthClient{holder}, status: map[int]int{1: http.StatusForbidden}},
		"non-200 later page":    {clients: twoPages, status: map[int]int{2: http.StatusBadGateway}},
		"page limit exceeded":   {endless: true},
		"credential in an item": {clients: []remoteOAuthClient{holder}, mutate: func(path string, w map[string]interface{}) { w["client_secret"] = "sensitive-fixture" }},
		"credential in a detail": {clients: []remoteOAuthClient{holder}, mutate: func(path string, w map[string]interface{}) {
			if !strings.HasSuffix(path, "/all") {
				w["refresh_token"] = "sensitive-fixture"
			}
		}},
		"detail missing": {clients: []remoteOAuthClient{holder}},
		"detail differs from row": {clients: []remoteOAuthClient{holder}, mutate: func(path string, w map[string]interface{}) {
			if !strings.HasSuffix(path, "/all") {
				w["name"] = "renamed"
			}
		}},
		"detail drops the scope": {clients: []remoteOAuthClient{holder}, mutate: func(path string, w map[string]interface{}) {
			if !strings.HasSuffix(path, "/all") {
				w["allowed_scopes"] = []string{"other:scope"}
			}
		}},
		"malformed inventory field": {clients: []remoteOAuthClient{holder}, mutate: func(path string, w map[string]interface{}) {
			if strings.HasSuffix(path, "/all") {
				delete(w, "allowed_scopes")
			}
		}},
	}
	for label, f := range cases {
		t.Run(label, func(t *testing.T) {
			f.t = t
			reader := f.serve()
			if label == "detail missing" {
				// The inventory lists the holder; its detail answers 404.
				reader.BaseURL = serveListOnly(t, holder)
			}
			report, err := reader.ScopeHolders(context.Background(), auditRegistry(t), panalScope)
			require.Error(t, err)
			require.Contains(t, err.Error(), "scope audit refused")
			require.NotContains(t, err.Error(), "sensitive")
			require.Equal(t, ScopeHoldersReport{}, report, "no partial result")
			if label == "page limit exceeded" {
				require.Equal(t, inventoryPageLimit, f.count("GET /api/v1/oauth/clients/admin/all"))
				require.Contains(t, err.Error(), "page limit")
			}
			if label == "empty inventory" {
				require.Contains(t, err.Error(), "listed=0")
			}
		})
	}
}

// serveListOnly lists one client and answers 404 for every detail read.
func serveListOnly(t *testing.T, c remoteOAuthClient) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		if r.URL.Path == "/api/v1/oauth/clients/admin/all" {
			raw, _ := json.Marshal(c)
			item := map[string]interface{}{}
			_ = json.Unmarshal(raw, &item)
			delete(item, "client_secret")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"clients": []interface{}{item}, "total": 1})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestScopeHoldersNeedsManagedSessionAndValidScope(t *testing.T) {
	f := &scopeInventory{t: t, clients: []remoteOAuthClient{numberedClient(0)}}
	reader := f.serve()
	reader.AdminToken = ""
	_, err := reader.ScopeHolders(context.Background(), auditRegistry(t), panalScope)
	require.ErrorContains(t, err, "managed Janua admin session")
	reader.AdminToken = scopeAuditToken
	for _, bad := range []string{"", " nauta-plinth-alerts:publish", "nauta-plinth-alerts:publish ", "a:b c:d", "a:b,c:d", "nauta-plinth-alerts", "NAUTA:publish", "a:b\n"} {
		_, err := reader.ScopeHolders(context.Background(), auditRegistry(t), bad)
		require.Error(t, err, "scope %q accepted", bad)
	}
	require.Equal(t, 0, f.count(""), "refusals happen before any request")
	require.NoError(t, ValidateAuditScope("openid"))
	require.NoError(t, ValidateAuditScope(panalScope))
}

func truePtr() *bool { v := true; return &v }

// The right name holding more than the platform declares, or two live clients
// matching one platform, is never counted as declared.
func TestScopeHoldersDeclaredNeedsExactScopesAndOneMatch(t *testing.T) {
	reg := unpinnedAuditRegistry(t)
	name := reg.Platforms["karafiel-nauta-panal"].JanuaClient.Name

	broader := panalHolder(0, name)
	broader.AllowedScopes = []string{panalScope, "nauta-engagements:read"}
	f := &scopeInventory{t: t, clients: []remoteOAuthClient{broader}}
	report, err := f.serve().ScopeHolders(context.Background(), reg, panalScope)
	require.NoError(t, err)
	require.Equal(t, 1, report.Undeclared)
	require.False(t, report.Clients[0].Declared)

	withCallback := panalHolder(0, name)
	withCallback.RedirectURIs = []string{"https://app.example.test/callback"}
	f = &scopeInventory{t: t, clients: []remoteOAuthClient{withCallback}}
	report, err = f.serve().ScopeHolders(context.Background(), reg, panalScope)
	require.NoError(t, err)
	require.Equal(t, 1, report.Undeclared)

	twin := panalHolder(1, name)
	f = &scopeInventory{t: t, clients: []remoteOAuthClient{panalHolder(0, name), twin}}
	report, err = f.serve().ScopeHolders(context.Background(), reg, panalScope)
	require.NoError(t, err)
	require.Equal(t, 2, report.Holders)
	require.Equal(t, 0, report.Declared)
	require.Equal(t, 2, report.Undeclared)
	for _, h := range report.Clients {
		require.Empty(t, h.Platform)
		require.Contains(t, h.Reason, "more than one live client matches platform karafiel-nauta-panal")
	}
	require.Contains(t, FormatScopeHoldersHuman(report), "reason=")
	f.assertReadOnly()
}

// A read that cannot be proven complete is refused, never reported clean.
func TestScopeHoldersRefusesAnUnprovenCompleteRead(t *testing.T) {
	reg := auditRegistry(t)
	many := func(n int) []remoteOAuthClient {
		out := make([]remoteOAuthClient, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, numberedClient(i))
		}
		return out
	}
	cases := map[string]*scopeInventory{
		// No total: the walk stops after page 1 and cannot know it is partial.
		"no total field": {t: t, clients: many(150), noTotal: true},
		// The total moved between pages: a row may have shifted past the walk.
		"total changed between pages": {t: t, clients: many(150), totalOn: map[int]int{2: 151}},
		// The pages ended before the reported total was reached.
		"fewer clients than the total": {t: t, clients: many(150), total: 160},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			f.t = t
			report, err := f.serve().ScopeHolders(context.Background(), reg, panalScope)
			require.Error(t, err)
			require.Contains(t, err.Error(), "no partial result")
			require.Empty(t, report.Clients)
			require.Zero(t, report.Listed)
		})
	}
}

// Pinned platforms match only by their pinned client id, never by name.
func TestScopeHoldersPinnedPublishersMatchByID(t *testing.T) {
	reg := auditRegistry(t)
	pinned := reg.Platforms["karafiel-nauta-panal"].JanuaClient
	require.NotEmpty(t, pinned.ClientID)
	holder := panalHolder(0, pinned.Name)
	f := &scopeInventory{t: t, clients: []remoteOAuthClient{holder}}
	report, err := f.serve().ScopeHolders(context.Background(), reg, panalScope)
	require.NoError(t, err)
	require.Equal(t, 1, report.Undeclared, "the right name with another id is not the pinned client")

	holder.ClientID = pinned.ClientID
	f = &scopeInventory{t: t, clients: []remoteOAuthClient{holder}}
	report, err = f.serve().ScopeHolders(context.Background(), reg, panalScope)
	require.NoError(t, err)
	require.Equal(t, 1, report.Declared)
	require.Equal(t, "karafiel-nauta-panal", report.Clients[0].Platform)
}
