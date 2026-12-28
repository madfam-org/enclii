package lockbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/secretsintake"
)

var ErrSecretInitializationConflict = errors.New("secret initialization conflict")
var ErrSecretInitializationOutcomeUnknown = errors.New("secret initialization outcome unknown")

// InitializeSecretData adds a wholly absent group to a KV v2 path with CAS.
// Any existing group key (even empty) refuses, unrelated keys are retained, and
// a concurrent write refuses without retry. No value is returned or logged.
func (v *VaultClient) InitializeSecretData(ctx context.Context, path string, updates map[string]interface{}) (int, error) {
	if !v.enabled || strings.TrimSpace(path) == "" || len(updates) == 0 {
		return 0, fmt.Errorf("invalid secret initialization request")
	}
	for key := range updates {
		if strings.TrimSpace(key) == "" {
			return 0, fmt.Errorf("empty secret initialization key")
		}
	}
	endpoint := fmt.Sprintf("%s/v1/%s", v.address, vaultKVv2DataPath(path))
	client := v.initializationHTTPClient()
	resp, err := v.readInitializationCustody(ctx, client, endpoint)
	if err != nil {
		return 0, fmt.Errorf("read initialization custody")
	}
	var snapshot VaultSecretData
	switch resp.StatusCode {
	case http.StatusNotFound:
		// CAS 0 means create only. A deleted/destroyed existing version refuses.
		snapshot.Data.Data = make(map[string]interface{})
	case http.StatusOK:
		err = decodeInitializationJSON(resp.Body, &snapshot)
		if err != nil || snapshot.Data.Data == nil || snapshot.Data.Metadata.Version <= 0 || snapshot.Data.Metadata.Destroyed {
			_ = resp.Body.Close()
			return 0, fmt.Errorf("invalid initialization custody snapshot")
		}
	default:
		_ = resp.Body.Close()
		return 0, fmt.Errorf("initialization custody read refused")
	}
	_ = resp.Body.Close()
	for key, value := range updates {
		if _, exists := snapshot.Data.Data[key]; exists {
			return 0, ErrSecretInitializationConflict
		}
		snapshot.Data.Data[key] = value
	}
	return v.writeInitialization(ctx, client, endpoint, snapshot.Data.Data, snapshot.Data.Metadata.Version)
}

// InitializeForgeSightBrandPilot is a one-time, whole-document create. The
// dedicated grant cannot read existing values. An existing document (including
// unrelated or deleted custody) must never be merged, updated or retried.
func (v *VaultClient) InitializeForgeSightBrandPilot(ctx context.Context, values map[string]string) (int, error) {
	if v == nil || !v.enabled || v.httpClient == nil {
		return 0, errors.New("pilot initialization unavailable")
	}
	data, err := secretsintake.ForgeSightBrandPilotProperties(values)
	if err != nil {
		return 0, err
	}
	endpoint := v.address + "/v1/" + vaultKVv2DataPath(secretsintake.ForgeSightBrandPilotPath)
	return v.writeInitialization(ctx, v.initializationHTTPClient(), endpoint, data, 0)
}

func (v *VaultClient) writeInitialization(ctx context.Context, client *http.Client, endpoint string, data map[string]any, version int) (int, error) {
	payload, err := json.Marshal(map[string]interface{}{
		"data": data, "options": map[string]int{"cas": version},
	})
	if err != nil {
		return 0, fmt.Errorf("encode initialization request")
	}
	write, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, fmt.Errorf("create initialization write request")
	}
	v.setInitializationHeaders(write)
	resp, err := client.Do(write)
	if err != nil {
		return 0, ErrSecretInitializationOutcomeUnknown
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusConflict {
		return 0, ErrSecretInitializationConflict
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return 0, fmt.Errorf("initialization write refused")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Gateway/server failures may arrive after Vault committed the CAS.
		return 0, ErrSecretInitializationOutcomeUnknown
	}
	var written vaultKVWriteResponse
	if err := decodeInitializationJSON(resp.Body, &written); err != nil || written.Data.Version != version+1 {
		return 0, ErrSecretInitializationOutcomeUnknown
	}
	return written.Data.Version, nil
}

// A complete snapshot is one JSON value. UseNumber keeps unrelated KV numbers
// exact when the whole map is encoded for CAS; float64 would silently round them.
func decodeInitializationJSON(body io.Reader, value interface{}) error {
	decoder := json.NewDecoder(body)
	decoder.UseNumber()
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("invalid initialization JSON")
	}
	var trailing interface{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("invalid initialization JSON")
	}
	return nil
}

// Never forward Vault custody credentials or replay a write to a redirect.
func (v *VaultClient) initializationHTTPClient() *http.Client {
	client := *v.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func (v *VaultClient) readInitializationCustody(ctx context.Context, client *http.Client, endpoint string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	v.setInitializationHeaders(req)
	return client.Do(req)
}

func (v *VaultClient) setInitializationHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Vault-Token", v.token)
	if v.namespace != "" {
		req.Header.Set("X-Vault-Namespace", v.namespace)
	}
}
