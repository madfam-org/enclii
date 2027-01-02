// Package assignedprojects serves a single, explicitly bounded project inventory.
// The reader never establishes a console session or links a local account.
package assignedprojects

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	Path        = "/v1/me/assigned-projects"
	maxLifetime = 20 * time.Second
)

// Config is fixed at startup. The public key belongs only to the trusted
// backend that verifies the user's live OIDC session before each request.
type Config struct {
	Issuer         string
	Origin         string
	PublicKey      string
	TeamID         string
	ProjectIDs     string
	TrustedProxies []netip.Prefix
}

// NonceStore reserves an assertion ID atomically across API replicas.
type NonceStore interface {
	ClaimAssignmentNonce(context.Context, string, time.Duration) (bool, error)
}

type reader struct {
	issuer, host, team, projects string
	key                          ed25519.PublicKey
	proxies                      []netip.Prefix
	db                           *sql.DB
	nonces                       NonceStore
}

var dnsName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

func validUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func httpsURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.User == nil && len(u.Host) <= 253 &&
		dnsName.MatchString(u.Host) && value == "https://"+u.Host+u.EscapedPath()
}

// New refuses partial or ambiguous bindings. In particular, an empty ceiling
// must never turn into a query for all projects.
func New(cfg Config, db *sql.DB, nonces NonceStore) (http.Handler, error) {
	host := strings.TrimPrefix(cfg.Origin, "https://")
	if !httpsURL(cfg.Issuer) || !httpsURL(cfg.Origin) || !dnsName.MatchString(host) ||
		db == nil || nonces == nil || !validUUID(cfg.TeamID) {
		return nil, errors.New("incomplete assignment reader binding")
	}
	key, err := base64.RawURLEncoding.Strict().DecodeString(cfg.PublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize || base64.RawURLEncoding.EncodeToString(key) != cfg.PublicKey ||
		!slices.ContainsFunc(key, func(b byte) bool { return b != 0 }) {
		return nil, errors.New("invalid assignment verification key")
	}
	seen := make(map[string]bool)
	for _, id := range strings.Split(cfg.ProjectIDs, ",") {
		if !validUUID(id) || seen[id] {
			return nil, errors.New("invalid assignment project list")
		}
		seen[id] = true
	}
	return &reader{
		issuer: cfg.Issuer, host: host, team: cfg.TeamID, projects: "{" + cfg.ProjectIDs + "}",
		key: key, proxies: slices.Clone(cfg.TrustedProxies), db: db, nonces: nonces,
	}, nil
}

func (s *reader) secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	// Trust the immediately connected ingress only. It must overwrite this
	// header and preserve the external Host.
	proto := r.Header.Values("X-Forwarded-Proto")
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || len(proto) != 1 || proto[0] != "https" {
		return false
	}
	for _, prefix := range s.proxies {
		if prefix.Bits() > 0 && prefix.Contains(peer.Addr().Unmap()) {
			return true
		}
	}
	return false
}

type assertion struct {
	jwt.RegisteredClaims
	Method string `json:"htm"`
}

func (s *reader) authenticate(r *http.Request) (*assertion, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 || len(values[0]) > 2048 {
		return nil, false
	}
	raw, ok := strings.CutPrefix(values[0], "Assignment ")
	if !ok {
		return nil, false
	}
	claims := new(assertion)
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodEdDSA || len(t.Header) != 2 ||
			t.Header["typ"] != "assigned-projects+jwt" {
			return nil, errors.New("unexpected assignment signature profile")
		}
		return s.key, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}), jwt.WithStrictDecoding(),
		jwt.WithIssuer(s.issuer), jwt.WithAudience("https://"+s.host+Path),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !token.Valid || len(claims.Audience) != 1 || claims.Method != http.MethodGet ||
		claims.IssuedAt == nil || !validUUID(claims.Subject) || !validUUID(claims.ID) {
		return nil, false
	}
	id, _ := uuid.Parse(claims.ID)
	lifetime := claims.ExpiresAt.Sub(claims.IssuedAt.Time)
	return claims, id.Version() == 4 && id.Variant() == uuid.RFC4122 && lifetime > 0 && lifetime <= maxLifetime
}

func (s *reader) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet || r.Host != s.host || r.URL.RequestURI() != Path ||
		r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(r.Header.Values("Origin")) != 0 ||
		len(r.Header.Values("Cookie")) != 0 || !s.secure(r) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	claims, ok := s.authenticate(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", "Assignment")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), minDeadline(claims.ExpiresAt.Time))
	defer cancel()
	claimed, err := s.nonces.ClaimAssignmentNonce(ctx, claims.ID, time.Minute)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !claimed {
		w.Header().Set("WWW-Authenticate", "Assignment")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	projects, err := s.load(ctx, claims.Subject)
	if err != nil || ctx.Err() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if len(projects) == 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Projects []project `json:"projects"`
	}{Projects: projects})
}

func minDeadline(expires time.Time) time.Time {
	if deadline := time.Now().Add(3 * time.Second); deadline.Before(expires) {
		return deadline
	}
	return expires
}
