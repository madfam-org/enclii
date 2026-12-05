package lockbox

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

const januaCustodyFixtureMetadata = `{"version":3,"destroyed":false,"deletion_time":""}`

func TestReadJanuaStagingCustodyReadiness(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	secretFixture := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	redisEndpoint := url.URL{Scheme: "redis", User: url.UserPassword("", secretFixture), Host: "janua-staging-redis:6379", Path: "/0"}
	complete := map[string]any{
		"jwt_private_key":      string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})),
		"jwt_public_key":       string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})),
		"jwt_secret_key":       secretFixture,
		"secret_key":           secretFixture,
		"field_encryption_key": base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{11}, 32)),
		"redis_password":       secretFixture,
		"redis_url":            redisEndpoint.String(),
	}
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	otherPublicDER, err := x509.MarshalPKIXPublicKey(&otherKey.PublicKey)
	require.NoError(t, err)
	for _, item := range []struct {
		name   string
		values map[string]any
		crypto JanuaStagingCustodyState
		redis  JanuaStagingCustodyState
	}{
		{"groups absent on active version", map[string]any{"unrelated_key": "unchanged-custody"}, januaStagingCustodyAbsent, januaStagingCustodyAbsent},
		{"missing and empty keys", map[string]any{"jwt_secret_key": nil, "redis_password": " "}, januaStagingCustodyPartial, januaStagingCustodyPartial},
		{"full valid groups", complete, januaStagingCustodyComplete, januaStagingCustodyComplete},
		{"invalid typed values", januaCustodyFixtureWith(complete, map[string]any{"secret_key": []string{secretFixture}, "redis_url": "redis://elsewhere"}), januaStagingCustodyPartial, januaStagingCustodyPartial},
		{"RSA keypair mismatch", januaCustodyFixtureWith(complete, map[string]any{"jwt_public_key": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: otherPublicDER}))}), januaStagingCustodyPartial, januaStagingCustodyComplete},
		{"Redis password mismatch", januaCustodyFixtureWith(complete, map[string]any{"redis_password": base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{12}, 32))}), januaStagingCustodyComplete, januaStagingCustodyPartial},
	} {
		t.Run(item.name, func(t *testing.T) {
			values, err := json.Marshal(item.values)
			require.NoError(t, err)
			client, calls := januaCustodyFixtureServer(t, http.StatusOK, fmt.Sprintf(`{"data":{"metadata":%s,"data":%s}}`, januaCustodyFixtureMetadata, values))
			result, err := client.ReadJanuaStagingCustodyReadiness(t.Context())
			require.NoError(t, err)
			require.Equal(t, JanuaStagingCustodyReadiness{Crypto: item.crypto, Redis: item.redis}, result)
			raw, err := json.Marshal(result)
			require.NoError(t, err)
			require.JSONEq(t, fmt.Sprintf(`{"crypto":%q,"redis":%q}`, item.crypto, item.redis), string(raw))
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestReadJanuaStagingCustodyUnverifiedDoesNotRevealUpstream(t *testing.T) {
	for _, item := range []struct {
		name   string
		status int
		body   string
	}{
		{"missing or tombstoned path", http.StatusNotFound, `{"errors":["sensitive-upstream-fixture"]}`},
		{"conflict", http.StatusConflict, `{"errors":["sensitive-upstream-fixture"]}`},
		{"denied", http.StatusForbidden, `{"errors":["sensitive-upstream-fixture"]}`},
		{"redirect", http.StatusTemporaryRedirect, "sensitive-upstream-fixture"},
		{"destroyed", http.StatusOK, `{"data":{"metadata":{"version":3,"destroyed":true,"deletion_time":""},"data":{}}}`},
		{"deletion time", http.StatusOK, `{"data":{"metadata":{"version":3,"destroyed":false,"deletion_time":"2026-12-01T00:00:00Z"},"data":{}}}`},
		{"missing lifecycle", http.StatusOK, `{"data":{"metadata":{"version":3},"data":{}}}`},
		{"conflicting version", http.StatusOK, `{"data":{"metadata":{"version":3,"version":4,"destroyed":false,"deletion_time":""},"data":{}}}`},
		{"conflicting group entry", http.StatusOK, `{"data":{"metadata":` + januaCustodyFixtureMetadata + `,"data":{"redis_password":null,"redis_password":"sensitive-upstream-fixture"}}}`},
		{"nil data", http.StatusOK, `{"data":{"metadata":` + januaCustodyFixtureMetadata + `,"data":null}}`},
		{"trailing data", http.StatusOK, `{"data":{"metadata":` + januaCustodyFixtureMetadata + `,"data":{}}} {}`},
		{"oversized successful response", http.StatusOK, `{"data":{"metadata":` + januaCustodyFixtureMetadata + `,"data":{"other":"` + strings.Repeat("x", maxJanuaStagingCustodyResponse) + `"}}}`},
	} {
		t.Run(item.name, func(t *testing.T) {
			client, calls := januaCustodyFixtureServer(t, item.status, item.body)
			result, err := client.ReadJanuaStagingCustodyReadiness(t.Context())
			require.ErrorIs(t, err, errJanuaStagingCustodyUnverified)
			require.Equal(t, JanuaStagingCustodyReadiness{Crypto: JanuaStagingCustodyUnverified, Redis: JanuaStagingCustodyUnverified}, result)
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func januaCustodyFixtureWith(source, changes map[string]any) map[string]any {
	copy := maps.Clone(source)
	maps.Copy(copy, changes)
	return copy
}

func januaCustodyFixtureServer(t *testing.T, status int, body string) (*VaultClient, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/secret/data/janua-staging" {
			t.Errorf("unexpected custody request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Header.Get("X-Vault-Token") != "fixture-token" || r.Header.Get("X-Vault-Namespace") != "fixture-namespace" {
			t.Error("expected initializer client authorization")
		}
		if status == http.StatusTemporaryRedirect {
			w.Header().Set("Location", "/must-not-follow")
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(endpoint.Close)
	return NewVaultClient(&VaultConfig{Address: endpoint.URL, Token: "fixture-token", Namespace: "fixture-namespace", Enabled: true}), &calls
}
