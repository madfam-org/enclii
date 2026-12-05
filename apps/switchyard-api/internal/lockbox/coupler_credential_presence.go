package lockbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

const couplerSubkeysRoute = "/v1/secret/subkeys/coupler?depth=1"
const maxCouplerSubkeysResponse = 32 * 1024

var errCouplerSubkeysUnavailable = errors.New("unable to check Coupler credential key presence")

// ErrCouplerSubkeysDenied means Vault rejected the current reader identity.
var ErrCouplerSubkeysDenied = errors.New("Vault denied the Coupler subkeys read")

// ErrCouplerSubkeysNotFound means Vault returned no record or route for the fixed read.
var ErrCouplerSubkeysNotFound = errors.New("Vault did not find the Coupler subkeys record or route")

// ErrCouplerSubkeysUnverified means Vault's successful response failed metadata validation.
var ErrCouplerSubkeysUnverified = errors.New("Vault returned unverified Coupler subkeys metadata")

// CouplerCredentialPresence reports key membership in one current Vault version.
// Presence does not show whether a value is populated or usable.
type CouplerCredentialPresence struct {
	VaultVersion           int  `json:"vault_version"`
	ZoomWebhookKeyPresent  bool `json:"zoom_webhook_secret_token_present"`
	NautaServiceKeyPresent bool `json:"nauta_service_token_present"`
}

// ReadCouplerCredentialPresence uses the fixed KV v2 subkeys endpoint. Vault
// replaces every value with null at depth one, before returning the response.
func (v *VaultClient) ReadCouplerCredentialPresence(ctx context.Context) (CouplerCredentialPresence, error) {
	var result CouplerCredentialPresence
	if v == nil || !v.enabled || v.httpClient == nil {
		return result, errCouplerSubkeysUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.address+couplerSubkeysRoute, nil)
	if err != nil {
		return result, errCouplerSubkeysUnavailable
	}
	req.Header.Set("X-Vault-Token", v.token)
	if v.namespace != "" {
		req.Header.Set("X-Vault-Namespace", v.namespace)
	}
	client := *v.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := client.Do(req)
	if err != nil {
		return result, errCouplerSubkeysUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return result, ErrCouplerSubkeysDenied
	case http.StatusNotFound:
		return result, ErrCouplerSubkeysNotFound
	default:
		return result, errCouplerSubkeysUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCouplerSubkeysResponse+1))
	if err != nil || len(body) > maxCouplerSubkeysResponse {
		return result, ErrCouplerSubkeysUnverified
	}
	var envelope struct {
		Data struct {
			Subkeys  map[string]json.RawMessage `json:"subkeys"`
			Values   json.RawMessage            `json:"data"`
			Metadata struct {
				Version      int     `json:"version"`
				Destroyed    *bool   `json:"destroyed"`
				DeletionTime *string `json:"deletion_time"`
			} `json:"metadata"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return result, ErrCouplerSubkeysUnverified
	}
	data := envelope.Data
	if data.Subkeys == nil || len(data.Values) != 0 || data.Metadata.Version <= 0 || data.Metadata.Destroyed == nil ||
		*data.Metadata.Destroyed || data.Metadata.DeletionTime == nil || *data.Metadata.DeletionTime != "" {
		return result, ErrCouplerSubkeysUnverified
	}
	for _, entry := range data.Subkeys {
		if !bytes.Equal(entry, []byte("null")) {
			return result, ErrCouplerSubkeysUnverified
		}
	}
	result.VaultVersion = data.Metadata.Version
	_, result.ZoomWebhookKeyPresent = data.Subkeys["zoom_webhook_secret_token"]
	_, result.NautaServiceKeyPresent = data.Subkeys["nauta_service_token"]
	return result, nil
}
