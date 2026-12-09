package depotidentity

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"time"

	"github.com/go-jose/go-jose/v4"
)

func issuerClient() *http.Client {
	return &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// PublicKeys returns a canonical public-only key set for the second, native
// PostgREST verifier. No issuer-provided private or symmetric key is exported.
func PublicKeys(ctx context.Context, issuer string) (string, error) {
	if !validIssuer(issuer) {
		return "", errIdentity
	}
	keys, err := readKeys(ctx, issuerClient(), issuer+"/.well-known/jwks.json")
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(keys)
	return string(data), err
}

func readKeys(ctx context.Context, c *http.Client, endpoint string) (jose.JSONWebKeySet, error) {
	var result jose.JSONWebKeySet
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return result, errIdentity
	}
	resp, err := c.Do(req)
	if err != nil {
		return result, errIdentity
	}
	defer func() { _ = resp.Body.Close() }()
	const limit = 64 << 10
	if resp.StatusCode != http.StatusOK {
		return result, errIdentity
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit {
		return result, errIdentity
	}
	var src jose.JSONWebKeySet
	if json.Unmarshal(body, &src) != nil {
		return result, errIdentity
	}
	seen := map[string]bool{}
	for _, j := range src.Keys {
		key, ok := j.Key.(*rsa.PublicKey)
		if !ok || key.N.BitLen() < 2048 || j.KeyID == "" || j.Use != "sig" || j.Algorithm != "RS256" {
			continue
		}
		if seen[j.KeyID] {
			return jose.JSONWebKeySet{}, errIdentity
		}
		seen[j.KeyID] = true
		result.Keys = append(result.Keys, jose.JSONWebKey{Key: key, KeyID: j.KeyID, Use: "sig", Algorithm: "RS256"})
	}
	if len(result.Keys) == 0 {
		return result, errIdentity
	}
	sort.Slice(result.Keys, func(i, j int) bool { return result.Keys[i].KeyID < result.Keys[j].KeyID })
	return result, nil
}
