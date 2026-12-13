package lockbox

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/secretsintake"
	strictjson "sigs.k8s.io/json"
)

const januaStagingCustodyPath = "secret/janua-staging"
const maxJanuaStagingCustodyResponse = 64 * 1024

var errJanuaStagingCustodyUnverified = errors.New("Janua staging custody unverified")

type JanuaStagingCustodyState string

const (
	JanuaStagingCustodyUnverified JanuaStagingCustodyState = "unverified"
	januaStagingCustodyAbsent     JanuaStagingCustodyState = "absent"
	januaStagingCustodyPartial    JanuaStagingCustodyState = "partial"
	januaStagingCustodyComplete   JanuaStagingCustodyState = "complete"
)

// JanuaStagingCustodyReadiness only describes the shape of two staging groups.
// It does not establish their origin, ownership, or delivery to a workload.
type JanuaStagingCustodyReadiness struct {
	Crypto JanuaStagingCustodyState `json:"crypto"`
	Redis  JanuaStagingCustodyState `json:"redis"`
}

// ReadJanuaStagingCustodyReadiness makes one fixed read using the initializer's
// existing authority. Values stay inside this adapter and are never returned.
func (v *VaultClient) ReadJanuaStagingCustodyReadiness(ctx context.Context) (JanuaStagingCustodyReadiness, error) {
	unverified := JanuaStagingCustodyReadiness{Crypto: JanuaStagingCustodyUnverified, Redis: JanuaStagingCustodyUnverified}
	if v == nil || !v.enabled || v.httpClient == nil {
		return unverified, errJanuaStagingCustodyUnverified
	}
	cryptoGroup, cryptoErr := secretsintake.GetTarget("janua-staging/runtime-crypto")
	redisGroup, redisErr := secretsintake.GetTarget("janua-staging/redis")
	if cryptoErr != nil || redisErr != nil || cryptoGroup.VaultPath != januaStagingCustodyPath || redisGroup.VaultPath != januaStagingCustodyPath {
		return unverified, errJanuaStagingCustodyUnverified
	}

	endpoint := v.address + "/v1/" + vaultKVv2DataPath(januaStagingCustodyPath)
	resp, err := v.readInitializationCustody(ctx, v.initializationHTTPClient(), endpoint)
	if err != nil {
		return unverified, errJanuaStagingCustodyUnverified
	}
	defer func() { _ = resp.Body.Close() }()
	// A 404 could be a missing path, a tombstone, or an unavailable route.
	if resp.StatusCode != http.StatusOK {
		return unverified, errJanuaStagingCustodyUnverified
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxJanuaStagingCustodyResponse+1))
	if err != nil || len(raw) > maxJanuaStagingCustodyResponse || !utf8.Valid(raw) {
		return unverified, errJanuaStagingCustodyUnverified
	}
	var snapshot struct {
		Data struct {
			Values   map[string]any `json:"data"`
			Metadata struct {
				Version      int     `json:"version"`
				Destroyed    *bool   `json:"destroyed"`
				DeletionTime *string `json:"deletion_time"`
			} `json:"metadata"`
		} `json:"data"`
	}
	strictErrors, err := strictjson.UnmarshalStrict(raw, &snapshot, strictjson.DisallowDuplicateFields)
	data := snapshot.Data
	if err != nil || len(strictErrors) != 0 || data.Values == nil || data.Metadata.Version <= 0 ||
		data.Metadata.Destroyed == nil || *data.Metadata.Destroyed || data.Metadata.DeletionTime == nil || *data.Metadata.DeletionTime != "" {
		return unverified, errJanuaStagingCustodyUnverified
	}

	return JanuaStagingCustodyReadiness{
		Crypto: januaStagingGroupReadiness(data.Values, cryptoGroup.Keys, validJanuaStagingCrypto),
		Redis:  januaStagingGroupReadiness(data.Values, redisGroup.Keys, validJanuaStagingRedis),
	}, nil
}

func januaStagingGroupReadiness(snapshot map[string]any, keys []string, valid func(map[string]string) bool) JanuaStagingCustodyState {
	values := make(map[string]string, len(keys))
	present := 0
	for _, key := range keys {
		entry, exists := snapshot[key]
		if !exists {
			continue
		}
		present++
		value, ok := entry.(string)
		if ok && strings.TrimSpace(value) != "" {
			values[key] = value
		}
	}
	if present == 0 {
		return januaStagingCustodyAbsent
	}
	if len(values) == len(keys) && valid(values) {
		return januaStagingCustodyComplete
	}
	return januaStagingCustodyPartial
}

// Match the types minted by the closed staging initialization profiles.
func validJanuaStagingCrypto(values map[string]string) bool {
	decode := func(key string, encoding *base64.Encoding) bool {
		value := values[key]
		if len(value) != encoding.EncodedLen(32) {
			return false
		}
		decoded, err := encoding.Strict().DecodeString(value)
		return err == nil && len(decoded) == 32
	}
	if !decode("jwt_secret_key", base64.RawURLEncoding) || !decode("secret_key", base64.RawURLEncoding) ||
		!decode("field_encryption_key", base64.URLEncoding) {
		return false
	}
	privatePEM, publicPEM := strings.TrimSpace(values["jwt_private_key"]), strings.TrimSpace(values["jwt_public_key"])
	privateBlock := singleJanuaStagingPEM(privatePEM, "PRIVATE KEY", 4096)
	publicBlock := singleJanuaStagingPEM(publicPEM, "PUBLIC KEY", 1024)
	if privateBlock == nil || publicBlock == nil {
		return false
	}
	private, privateErr := x509.ParsePKCS8PrivateKey(privateBlock.Bytes)
	public, publicErr := x509.ParsePKIXPublicKey(publicBlock.Bytes)
	privateKey, privateOK := private.(*rsa.PrivateKey)
	publicKey, publicOK := public.(*rsa.PublicKey)
	return privateErr == nil && publicErr == nil && privateOK && publicOK && privateKey.N.BitLen() == 2048 && privateKey.PublicKey.Equal(publicKey)
}

// pem.Decode can skip leading content. Require the first line to be the
// decoded block's header so this check recognizes only the minted format.
func singleJanuaStagingPEM(value, blockType string, maxBytes int) *pem.Block {
	if len(value) > maxBytes {
		return nil
	}
	block, rest := pem.Decode([]byte(value))
	firstLine, _, _ := strings.Cut(value, "\n")
	if block == nil || block.Type != blockType || len(rest) != 0 ||
		strings.TrimSuffix(firstLine, "\r") != "-----BEGIN "+block.Type+"-----" {
		return nil
	}
	return block
}

func validJanuaStagingRedis(values map[string]string) bool {
	password := values["redis_password"]
	if len(password) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(password)
	if err != nil || len(decoded) != 32 {
		return false
	}
	endpoint := url.URL{Scheme: "redis", User: url.UserPassword("", password), Host: "janua-staging-redis:6379", Path: "/0"}
	return endpoint.String() == values["redis_url"]
}
