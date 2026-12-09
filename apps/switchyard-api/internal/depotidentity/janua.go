package depotidentity

import (
	"context"
	"crypto/rsa"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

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
		verified, err := readKeys(context.WithoutCancel(ctx), s.client, s.url)
		if err != nil {
			return nil, err
		}
		keys := make(map[string]*rsa.PublicKey, len(verified.Keys))
		for _, j := range verified.Keys {
			keys[j.KeyID] = j.Key.(*rsa.PublicKey)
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
	GrantType      string `json:"grant_type"`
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
	human := canonicalID(claims.Subject) && !claims.ServiceAccount && claims.ActorType == "" && claims.TokenUse == "" && claims.GrantType != "client_credentials"
	bound := claims.ClientID == b.ClientID && claims.TenantID == b.TenantID
	scoped := claims.Type == "access" && claims.Role == "authenticated" && slices.Contains(strings.Fields(claims.Scope), "data-api")
	if !human || !bound || !scoped {
		return nil, errIdentity
	}
	return claims, nil
}
