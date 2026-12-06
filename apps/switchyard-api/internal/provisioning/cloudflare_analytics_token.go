package provisioning

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
)

// Read-only Cloudflare analytics token (RFC 0049 D5).
//
// Cloudflare's GraphQL Analytics API answers account-scoped datasets, the R2
// operation and storage counts among them, to a token that holds the
// account-scoped permission group "Account Analytics Read"
// (https://developers.cloudflare.com/analytics/graphql-api/getting-started/authentication/api-token-auth/,
// https://developers.cloudflare.com/fundamentals/api/reference/permissions/).
// The token minted here holds that one group on this one account and nothing
// else: it can read usage figures and can change nothing.
const (
	// CloudflareAnalyticsReadPermissionGroup is the permission group the minted
	// token holds, and therefore the one the switchyard-api token must hold
	// too (Cloudflare will not let a token grant what it does not hold).
	CloudflareAnalyticsReadPermissionGroup = "Account Analytics Read"

	// cfAccountScope is the permission-group scope of account-level groups and
	// the prefix of the per-account resource key.
	cfAccountScope = "com.cloudflare.api.account"

	// analyticsTokenNamePrefix marks the tokens minted here.
	analyticsTokenNamePrefix = "enclii-analytics-read" // #nosec G101 -- token NAME prefix, not a token
)

// AnalyticsToken is a freshly minted read-only analytics token. Value is
// sensitive; it goes to Vault and nowhere else, and is never logged.
type AnalyticsToken struct {
	ID    string
	Name  string
	Value string
}

// AccountID returns the Cloudflare account this provisioner works in.
func (p *R2Provisioner) AccountID() string { return p.accountID }

// APIBaseURL returns the Cloudflare API root this provisioner calls, so a
// reader built beside it talks to the same API (and to the same stub in tests).
func (p *R2Provisioner) APIBaseURL() string { return p.baseURL }

// accountResourceKey scopes a policy to this account only.
func (p *R2Provisioner) accountResourceKey() string {
	return fmt.Sprintf("%s.%s", cfAccountScope, p.accountID)
}

// MintAnalyticsReadToken creates an account-owned API token that holds only
// "Account Analytics Read" on this account.
func (p *R2Provisioner) MintAnalyticsReadToken(ctx context.Context) (*AnalyticsToken, error) {
	if err := p.checkConfigured(); err != nil {
		return nil, err
	}
	pgID, err := p.lookupPermissionGroupInScope(ctx, CloudflareAnalyticsReadPermissionGroup, cfAccountScope)
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("%s-%s", analyticsTokenNamePrefix, time.Now().UTC().Format("20060102150405"))
	reqBody, err := json.Marshal(cfTokenRequest{
		Name: name,
		Policies: []cfTokenPolicy{{
			Effect:           "allow",
			PermissionGroups: []cfPermissionGroup{{ID: pgID, Name: CloudflareAnalyticsReadPermissionGroup}},
			Resources:        map[string]string{p.accountResourceKey(): "*"},
		}},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal token request: %w", err)
	}
	status, respBody, err := p.do(ctx, http.MethodPost,
		fmt.Sprintf("/accounts/%s/tokens", p.accountID), bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("cloudflare token API call failed: %w", err)
	}
	if status >= 300 {
		return nil, p.apiError("mint analytics read token", status, respBody)
	}
	var wrapper r2APIResponse
	if err := json.Unmarshal(respBody, &wrapper); err != nil {
		return nil, fmt.Errorf("decode token response: %w", err)
	}
	var result cfTokenResult
	if err := json.Unmarshal(wrapper.Result, &result); err != nil {
		return nil, fmt.Errorf("decode token result: %w", err)
	}
	if result.ID == "" || result.Value == "" {
		// A token that exists but whose value never arrived can be used by
		// nobody and tracked by nobody: revoke it before reporting.
		revoked := "no token id was returned, so there is nothing to revoke"
		if result.ID != "" {
			revoked = "the token " + result.ID + " was revoked"
			if revokeErr := p.RevokeToken(ctx, result.ID); revokeErr != nil {
				revoked = fmt.Sprintf("revoking the token %s failed (%v): revoke it in Cloudflare", result.ID, revokeErr)
			}
		}
		return nil, fmt.Errorf("cloudflare returned an incomplete analytics token (id present: %t, value present: %t); %s",
			result.ID != "", result.Value != "", revoked)
	}
	// token_id is the non-secret handle needed to revoke the token. The value
	// is never logged.
	p.logger.Info(ctx, "Minted read-only Cloudflare analytics token",
		logging.String("token_name", name),
		logging.String("token_id", result.ID))
	return &AnalyticsToken{ID: result.ID, Name: name, Value: result.Value}, nil
}
