package depotidentity

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v5"
)

var errIdentity = errors.New("invalid Janua data API identity")

// One bounded, issuer-owned JWKS fetch per minute per listener. Expired keys
// are never reused after a failed refresh. Unknown IDs cannot trigger a fetch
// storm and a newly rotated key can be used after at most one cache interval.
type keySet struct {
	mu     sync.Mutex
	client *http.Client
	url    string
	until  time.Time
	keys   map[string]*rsa.PublicKey
}

func (s *keySet) lookup(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !time.Now().Before(s.until) {
		s.keys = nil
		s.until = time.Now().Add(time.Minute)
		req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, s.url, nil)
		if err != nil {
			return nil, errIdentity
		}
		resp, err := s.client.Do(req)
		if err != nil {
			return nil, errIdentity
		}
		defer func() { _ = resp.Body.Close() }()
		const limit = 64 << 10
		if resp.StatusCode != http.StatusOK {
			return nil, errIdentity
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil || len(body) > limit {
			return nil, errIdentity
		}
		var jwks jose.JSONWebKeySet
		if json.Unmarshal(body, &jwks) != nil {
			return nil, errIdentity
		}
		keys := map[string]*rsa.PublicKey{}
		for _, j := range jwks.Keys {
			key, ok := j.Key.(*rsa.PublicKey)
			if !ok || key.N.BitLen() < 2048 || j.KeyID == "" || j.Use != "sig" || j.Algorithm != "RS256" {
				continue
			}
			if _, duplicate := keys[j.KeyID]; duplicate {
				return nil, errIdentity
			}
			keys[j.KeyID] = key
		}
		s.keys = keys
	}
	if k := s.keys[kid]; k != nil {
		return k, nil
	}
	return nil, errIdentity
}

type userClaims struct {
	jwt.RegisteredClaims
	Type           string `json:"type"`
	ClientID       string `json:"client_id"`
	TenantID       string `json:"tenant_id"`
	Scope          string `json:"scope"`
	Role           string `json:"role"`
	TokenUse       string `json:"token_use"`
	ActorType      string `json:"actor_type"`
	ServiceAccount bool   `json:"is_service_account"`
}

func (s *keySet) verify(ctx context.Context, raw, issuer string, b Binding) (*userClaims, error) {
	claims := &userClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		kid, ok := t.Header["kid"].(string)
		if !ok || kid == "" {
			return nil, errIdentity
		}
		return s.lookup(ctx, kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(issuer), jwt.WithAudience(b.Audience()), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !token.Valid || claims.IssuedAt == nil || len(claims.Audience) != 1 {
		return nil, errIdentity
	}
	human := canonicalID(claims.Subject) && !claims.ServiceAccount && claims.ActorType == "" && claims.TokenUse == ""
	bound := claims.ClientID == b.ClientID && claims.TenantID == b.TenantID
	scoped := claims.Type == "access" && claims.Role == "authenticated" && slices.Contains(strings.Fields(claims.Scope), "data-api")
	if !human || !bound || !scoped {
		return nil, errIdentity
	}
	return claims, nil
}
