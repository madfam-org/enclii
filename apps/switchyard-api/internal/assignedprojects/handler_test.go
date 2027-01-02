package assignedprojects

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	origin  = "https://api.example.test"
	issuer  = "https://identity.example.test"
	subject = "10000000-0000-4000-8000-000000000001"
	team    = "20000000-0000-4000-8000-000000000002"
	first   = "30000000-0000-4000-8000-000000000003"
	second  = "40000000-0000-4000-8000-000000000004"
	web     = "50000000-0000-4000-8000-000000000005"
	worker  = "60000000-0000-4000-8000-000000000006"
)

type replayStore struct {
	sync.Mutex
	used map[string]bool
	err  error
}

func (s *replayStore) ClaimAssignmentNonce(_ context.Context, id string, ttl time.Duration) (bool, error) {
	s.Lock()
	defer s.Unlock()
	if s.err != nil || s.used[id] || ttl < maxLifetime {
		return false, s.err
	}
	s.used[id] = true
	return true, nil
}

type fixture struct {
	db         *sql.DB
	mock       sqlmock.Sqlmock
	cfg        Config
	signingKey ed25519.PrivateKey
	store      *replayStore
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
		_ = db.Close()
	})
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{
		db: db, mock: mock, signingKey: priv, store: &replayStore{used: map[string]bool{}},
		cfg: Config{
			Origin: origin, Issuer: issuer, TeamID: team, ProjectIDs: first + "," + second,
			PublicKey:      base64.RawURLEncoding.EncodeToString(pub),
			TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")},
		},
	}
}

func (f *fixture) handler(t *testing.T) http.Handler {
	t.Helper()
	h, err := New(f.cfg, f.db, f.store)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (f *fixture) query() *sqlmock.ExpectedQuery {
	return f.mock.ExpectQuery(inventoryQuery).WithArgs(issuer, subject, team, "{"+first+","+second+"}")
}

func rows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "name", "id", "name", "type"})
}

func (f *fixture) request(t *testing.T, change func(*jwt.Token, jwt.MapClaims)) *http.Request {
	t.Helper()
	now := time.Now().Unix()
	data := jwt.MapClaims{
		"iss": issuer, "sub": subject, "aud": origin + Path,
		"htm": "GET", "iat": now, "exp": now + 15, "jti": uuid.NewString(),
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, data)
	tok.Header["typ"] = "assigned-projects+jwt"
	if change != nil {
		change(tok, data)
	}
	signed, err := tok.SignedString(f.signingKey)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", origin+Path, nil)
	r.Header.Set("Authorization", "Assignment "+signed)
	return r
}

func serve(t *testing.T, h http.Handler, r *http.Request, status int) string {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("wanted %d without caching, got %d", status, w.Code)
	}
	if status != http.StatusOK && w.Body.Len() != 0 {
		t.Fatal("refusal exposed response details")
	}
	return strings.TrimSpace(w.Body.String())
}

func TestRequiresExplicitBindings(t *testing.T) {
	f := setup(t)
	for name, mutate := range map[string]func(*Config){
		"missing verification key": func(c *Config) { c.PublicKey = "" },
		"zero key":                 func(c *Config) { c.PublicKey = base64.RawURLEncoding.EncodeToString(make([]byte, 32)) },
		"unusable key":             func(c *Config) { c.PublicKey = "malformed" },
		"no team":                  func(c *Config) { c.TeamID = "" },
		"zero team":                func(c *Config) { c.TeamID = uuid.Nil.String() },
		"no projects":              func(c *Config) { c.ProjectIDs = "" },
		"repeated project":         func(c *Config) { c.ProjectIDs = first + "," + first },
		"wildcard":                 func(c *Config) { c.ProjectIDs += ",*" },
		"trailing delimiter":       func(c *Config) { c.ProjectIDs += "," },
		"http origin":              func(c *Config) { c.Origin = "http://api.example.test" },
		"origin path":              func(c *Config) { c.Origin = origin + "/" },
		"origin credentials":       func(c *Config) { c.Origin = "https://user@api.example.test" },
		"no issuer":                func(c *Config) { c.Issuer = "" },
		"issuer query":             func(c *Config) { c.Issuer = issuer + "?a=1" },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := f.cfg
			mutate(&cfg)
			if h, err := New(cfg, f.db, f.store); h != nil || err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
	if h, err := New(f.cfg, nil, f.store); h != nil || err == nil {
		t.Fatal("missing database accepted")
	}
	if h, err := New(f.cfg, f.db, nil); h != nil || err == nil {
		t.Fatal("missing replay store accepted")
	}
}

func TestSignedInventoryIsMinimalAndSingleUseAcrossReaders(t *testing.T) {
	f := setup(t)
	a, b := f.handler(t), f.handler(t)
	r := f.request(t, nil)
	f.query().WillReturnRows(rows().
		AddRow(first, "Alpha", web, "API", "web").
		AddRow(first, "Alpha", worker, "Jobs", "worker").
		AddRow(second, "Beta", nil, nil, nil)).RowsWillBeClosed()
	got := serve(t, a, r, 200)
	want := `{"projects":[{"id":"` + first + `","name":"Alpha","service_count":2,"services":[{"id":"` + web + `","name":"API","type":"web"},{"id":"` + worker + `","name":"Jobs","type":"worker"}]},{"id":"` + second + `","name":"Beta","service_count":0,"services":[]}]}`
	if got != want {
		t.Fatalf("unexpected inventory %s", got)
	}
	serve(t, b, r, 401)
}

func TestNoAssignmentsAndLookupErrorsDoNotReturnInventories(t *testing.T) {
	f := setup(t)
	h := f.handler(t)
	f.query().WillReturnRows(rows())
	serve(t, h, f.request(t, nil), 403)
	f.query().WillReturnError(errors.New("private query failure"))
	serve(t, h, f.request(t, nil), 503)
	f.query().WillReturnRows(rows().AddRow(nil, "Missing project ID", nil, nil, nil))
	serve(t, h, f.request(t, nil), 503)
	f.query().WillReturnRows(rows().AddRow(first, "Alpha", nil, nil, nil).
		AddRow(second, "Beta", nil, nil, nil).RowError(1, errors.New("stream failed")))
	serve(t, h, f.request(t, nil), 503)
	f.store.err = errors.New("replay store unavailable")
	serve(t, h, f.request(t, nil), 503)
}

func TestAssertionLifetimeAndQueryDeadline(t *testing.T) {
	f := setup(t)
	h := f.handler(t)
	r := f.request(t, func(_ *jwt.Token, c jwt.MapClaims) {
		c["exp"] = c["iat"].(int64) + 20
	})
	f.query().WillReturnRows(rows().AddRow(first, "Alpha", nil, nil, nil))
	serve(t, h, r, 200)

	expires := time.Now().Add(time.Second)
	if !minDeadline(expires).Equal(expires) {
		t.Fatal("an inventory request outlived its signed assertion")
	}
}

func TestRejectsInvalidAssertionsBeforeClaimingNonce(t *testing.T) {
	f := setup(t)
	h := f.handler(t)
	for name, mutate := range map[string]func(*jwt.Token, jwt.MapClaims){
		"token type":         func(tok *jwt.Token, _ jwt.MapClaims) { tok.Header["typ"] = "JWT" },
		"extra key header":   func(tok *jwt.Token, _ jwt.MapClaims) { tok.Header["kid"] = "other" },
		"issuer":             func(_ *jwt.Token, c jwt.MapClaims) { c["iss"] = origin },
		"origin":             func(_ *jwt.Token, c jwt.MapClaims) { c["aud"] = issuer + Path },
		"path":               func(_ *jwt.Token, c jwt.MapClaims) { c["aud"] = origin + "/v1/projects" },
		"multiple audiences": func(_ *jwt.Token, c jwt.MapClaims) { c["aud"] = []string{origin + Path, origin} },
		"method":             func(_ *jwt.Token, c jwt.MapClaims) { c["htm"] = "POST" },
		"machine":            func(_ *jwt.Token, c jwt.MapClaims) { c["sub"] = "service-account:example" },
		"nil subject":        func(_ *jwt.Token, c jwt.MapClaims) { c["sub"] = uuid.Nil.String() },
		"no subject":         func(_ *jwt.Token, c jwt.MapClaims) { delete(c, "sub") },
		"no jti":             func(_ *jwt.Token, c jwt.MapClaims) { delete(c, "jti") },
		"invalid jti":        func(_ *jwt.Token, c jwt.MapClaims) { c["jti"] = "x" },
		"no expiration":      func(_ *jwt.Token, c jwt.MapClaims) { delete(c, "exp") },
		"expired":            func(_ *jwt.Token, c jwt.MapClaims) { c["exp"] = time.Now().Unix() - 1 },
		"too long":           func(_ *jwt.Token, c jwt.MapClaims) { c["exp"] = c["iat"].(int64) + 21 },
		"no issued time":     func(_ *jwt.Token, c jwt.MapClaims) { delete(c, "iat") },
		"future":             func(_ *jwt.Token, c jwt.MapClaims) { c["iat"] = time.Now().Unix() + 10 },
	} {
		t.Run(name, func(t *testing.T) { serve(t, h, f.request(t, mutate), 401) })
	}
	other := setup(t)
	serve(t, h, other.request(t, nil), 401)
	bearer := f.request(t, nil)
	bearer.Header.Set("Authorization", strings.Replace(bearer.Header.Get("Authorization"), "Assignment ", "Bearer ", 1))
	serve(t, h, bearer, 401)
	for _, auth := range []string{"", "Bearer abc", "Assignment abc", "Assignment " + strings.Repeat("x", 2050)} {
		r := f.request(t, nil)
		r.Header.Set("Authorization", auth)
		serve(t, h, r, 401)
	}
	duplicate := f.request(t, nil)
	duplicate.Header.Add("Authorization", "Assignment abc")
	serve(t, h, duplicate, 401)
	if len(f.store.used) != 0 {
		t.Fatal("rejected request reached replay cache")
	}
}

func TestOnlyExactServerToServerRequests(t *testing.T) {
	f := setup(t)
	h := f.handler(t)
	for name, change := range map[string]func(*http.Request){
		"host":       func(r *http.Request) { r.Host = "other.example.test" },
		"path":       func(r *http.Request) { r.URL.Path = "/v1/projects" },
		"query":      func(r *http.Request) { r.URL.RawQuery = "project=other" },
		"method":     func(r *http.Request) { r.Method = "POST" },
		"body":       func(r *http.Request) { r.ContentLength = 1 },
		"origin":     func(r *http.Request) { r.Header.Set("Origin", issuer) },
		"cookies":    func(r *http.Request) { r.Header.Set("Cookie", "test=1") },
		"plain http": func(r *http.Request) { r.TLS = nil },
		"untrusted proxy": func(r *http.Request) {
			r.TLS = nil
			r.RemoteAddr = "198.51.100.3:123"
			r.Header.Set("X-Forwarded-Proto", "https")
		},
		"conflicting protocol": func(r *http.Request) { r.TLS = nil; r.Header.Set("X-Forwarded-Proto", "http,https") },
	} {
		t.Run(name, func(t *testing.T) {
			r := f.request(t, nil)
			change(r)
			serve(t, h, r, 404)
		})
	}
	if len(f.store.used) != 0 {
		t.Fatal("unexpected transport reached replay cache")
	}
	r := f.request(t, nil)
	r.TLS = nil
	r.RemoteAddr = "192.0.2.1:123"
	r.Header.Set("X-Forwarded-Proto", "https")
	f.query().WillReturnRows(rows())
	serve(t, h, r, 403)
}
