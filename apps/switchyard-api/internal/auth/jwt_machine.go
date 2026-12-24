package auth

import (
	"errors"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

// Janua's client_credentials grant emits these three identity markers alongside
// its explicit client_id and, for organization-bound clients, both tenant
// claims. Session authorization continues through ValidateExternalToken.
const (
	TokenUseClientCredentials   = "client_credentials"
	ActorTypeServiceAccount     = "service_account"
	ServiceAccountSubjectPrefix = "service-account:"
)

// MachineClaims describes the Janua claims needed by the native MCP route.
type MachineClaims struct {
	ClientID  string `json:"client_id,omitempty"`
	Scope     string `json:"scope,omitempty"`
	TokenUse  string `json:"token_use,omitempty"`
	ActorType string `json:"actor_type,omitempty"`
	Type      string `json:"type,omitempty"`
	TenantID  string `json:"tenant_id,omitempty"`
	OrgID     string `json:"org_id,omitempty"`
	jwt.RegisteredClaims
}

func (c *MachineClaims) IsMachine() bool {
	return c != nil && c.Type == "access" && c.ClientID != "" &&
		c.TokenUse == TokenUseClientCredentials &&
		c.ActorType == ActorTypeServiceAccount &&
		c.Subject == ServiceAccountSubjectPrefix+c.ClientID
}

// HasScope checks for an exact entry in Janua's space-delimited scope claim.
func (c *MachineClaims) HasScope(want string) bool {
	for _, scope := range strings.Fields(c.Scope) {
		if scope == want {
			return true
		}
	}
	return false
}

// ExternalMachineValidationConfigured reports whether signature, issuer and
// audience checks are all available for the MCP route.
func (j *JWTManager) ExternalMachineValidationConfigured() bool {
	return j.externalJWKSCache != nil && j.externalJWKSURL != "" &&
		j.externalIssuer != "" && j.externalAudience != ""
}

// ValidateExternalMachineClaims verifies the configured Janua signature,
// registered time claims, issuer and audience. The MCP checks the returned
// machine identity against its explicit client/organization binding.
func (j *JWTManager) ValidateExternalMachineClaims(tokenString string) (*MachineClaims, error) {
	if !j.ExternalMachineValidationConfigured() {
		return nil, errors.New("machine tokens need configured external JWKS, issuer and audience")
	}
	claims := &MachineClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (any, error) {
		kid, ok := token.Header["kid"].(string)
		if !ok || kid == "" {
			return nil, errors.New("machine token key identifier is required")
		}
		return j.getExternalPublicKey(kid, false)
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}),
		jwt.WithIssuer(j.externalIssuer),
		jwt.WithAudience(j.externalAudience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil || !token.Valid {
		return nil, errors.New("invalid external machine bearer")
	}
	return claims, nil
}

func (o *OIDCManager) ExternalMachineValidationConfigured() bool {
	return o.jwtManager != nil && o.jwtManager.ExternalMachineValidationConfigured()
}

// ValidateExternalMachineClaims delegates to the JWT manager in OIDC mode.
func (o *OIDCManager) ValidateExternalMachineClaims(tokenString string) (*MachineClaims, error) {
	if o.jwtManager == nil {
		return nil, errors.New("external JWKS validation not configured")
	}
	return o.jwtManager.ValidateExternalMachineClaims(tokenString)
}
