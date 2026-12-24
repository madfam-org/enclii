package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
	"github.com/sirupsen/logrus"
	"golang.org/x/oauth2"
)

// OIDCManager handles authentication via external OIDC providers (like Janua)
type OIDCManager struct {
	provider     *oidc.Provider
	verifier     *oidc.IDTokenVerifier
	oauth2Config *oauth2.Config
	repos        *db.Repositories
	jwtManager   *JWTManager     // Used for issuing local session tokens AND validating external tokens
	adminEmails  map[string]bool // email -> is admin (for OIDC fallback when tokens don't include roles)

	// issuer is the provider this manager was discovered from. Only its own
	// tokens can be put to its userinfo endpoint.
	issuer string
	// emailVerifiedByIssuer reports whether the issuer itself confirms that the
	// identity behind a bearer token holds the token's email, verified. A token
	// does not carry that fact, so a first tie between a token and an account
	// asks for it. Nil means the confirmation is not available, which refuses.
	emailVerifiedByIssuer func(ctx context.Context, rawToken string, claims *ExternalClaims) (bool, error)
}

// issuerUserInfoTimeout bounds the one userinfo request made when a bearer
// token is tied to an account for the first time.
const issuerUserInfoTimeout = 5 * time.Second

// NewOIDCManager creates a new OIDC authentication manager
func NewOIDCManager(
	ctx context.Context,
	issuer string,
	clientID string,
	clientSecret string,
	redirectURL string,
	repos *db.Repositories,
	cache SessionRevoker,
	accessTokenDuration time.Duration,
	refreshTokenDuration time.Duration,
) (*OIDCManager, error) {
	return NewOIDCManagerWithExternalJWKS(ctx, issuer, clientID, clientSecret, redirectURL, repos, cache, "", "", 0, accessTokenDuration, refreshTokenDuration)
}

// NewOIDCManagerWithExternalJWKS creates an OIDC manager with external JWKS validation support
// This allows CLI/API clients to authenticate directly with external tokens (e.g., Janua)
func NewOIDCManagerWithExternalJWKS(
	ctx context.Context,
	issuer string,
	clientID string,
	clientSecret string,
	redirectURL string,
	repos *db.Repositories,
	cache SessionRevoker,
	externalJWKSURL string,
	externalIssuer string,
	jwksCacheTTL time.Duration,
	accessTokenDuration time.Duration,
	refreshTokenDuration time.Duration,
) (*OIDCManager, error) {
	// Apply defaults if not specified
	if accessTokenDuration == 0 {
		accessTokenDuration = 15 * time.Minute
	}
	if refreshTokenDuration == 0 {
		refreshTokenDuration = 7 * 24 * time.Hour
	}

	// Discover OIDC provider configuration
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("failed to create OIDC provider: %w", err)
	}

	// Create ID token verifier
	verifier := provider.Verifier(&oidc.Config{
		ClientID: clientID,
	})

	// Configure OAuth2 client
	oauth2Config := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  redirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}

	// Create JWT manager with external JWKS support
	var jwtManager *JWTManager
	if externalJWKSURL != "" {
		jwtManager, err = NewJWTManagerWithExternalJWKS(
			accessTokenDuration,
			refreshTokenDuration,
			repos,
			cache,
			externalJWKSURL,
			externalIssuer,
			jwksCacheTTL,
		)
	} else {
		jwtManager, err = NewJWTManager(
			accessTokenDuration,
			refreshTokenDuration,
			repos,
			cache,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to create JWT manager: %w", err)
	}

	// Load admin emails from environment variable (comma-separated)
	// Example: ENCLII_ADMIN_EMAILS=admin@madfam.io,superuser@example.com
	adminEmails := make(map[string]bool)
	if adminEmailsEnv := os.Getenv("ENCLII_ADMIN_EMAILS"); adminEmailsEnv != "" {
		for _, email := range strings.Split(adminEmailsEnv, ",") {
			email = strings.TrimSpace(email)
			if email != "" {
				adminEmails[email] = true
				logrus.WithField("email", email).Info("Registered OIDC admin email")
			}
		}
	}

	manager := &OIDCManager{
		provider:     provider,
		verifier:     verifier,
		oauth2Config: oauth2Config,
		repos:        repos,
		jwtManager:   jwtManager,
		adminEmails:  adminEmails,
		issuer:       issuer,
	}
	manager.emailVerifiedByIssuer = manager.askIssuerForVerifiedEmail
	return manager, nil
}

// GetAuthURL returns the OAuth authorization URL for redirecting users
func (o *OIDCManager) GetAuthURL(state string) string {
	return o.oauth2Config.AuthCodeURL(state, oauth2.AccessTypeOffline)
}

// GetSilentAuthURL returns the OAuth authorization URL with prompt=none for silent authentication
// This is used to check if the user has an active SSO session without user interaction
func (o *OIDCManager) GetSilentAuthURL(state string, redirectURL string) string {
	// Create a copy of oauth2Config with the silent callback URL
	silentConfig := *o.oauth2Config
	if redirectURL != "" {
		silentConfig.RedirectURL = redirectURL
	}
	return silentConfig.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "none"))
}

// GetRedirectURL returns the configured redirect URL
func (o *OIDCManager) GetRedirectURL() string {
	return o.oauth2Config.RedirectURL
}

// loadUserProjectIDs loads the project IDs that a user has access to
func (o *OIDCManager) loadUserProjectIDs(ctx context.Context, userID uuid.UUID) []string {
	access, err := o.repos.ProjectAccess.ListByUser(ctx, userID)
	if err != nil {
		logrus.WithError(err).WithField("user_id", userID).Warn("Failed to load user project access")
		return []string{}
	}

	// Extract unique project IDs
	projectIDSet := make(map[string]bool)
	for _, a := range access {
		projectIDSet[a.ProjectID.String()] = true
	}

	projectIDs := make([]string, 0, len(projectIDSet))
	for id := range projectIDSet {
		projectIDs = append(projectIDs, id)
	}
	return projectIDs
}

// HandleCallback processes the OAuth callback and creates/updates user
func (o *OIDCManager) HandleCallback(ctx context.Context, code string) (*TokenPair, error) {
	// Exchange authorization code for token
	oauth2Token, err := o.oauth2Config.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("failed to exchange token: %w", err)
	}

	// Extract ID token from OAuth2 token
	rawIDToken, ok := oauth2Token.Extra("id_token").(string)
	if !ok {
		return nil, fmt.Errorf("no id_token in token response")
	}

	// Verify ID token signature and claims
	idToken, err := o.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return nil, fmt.Errorf("failed to verify ID token: %w", err)
	}

	// Extract standard claims
	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Sub           string `json:"sub"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("failed to parse claims: %w", err)
	}

	// Require verified email
	if !claims.EmailVerified {
		return nil, fmt.Errorf("email not verified by OIDC provider")
	}

	// Get or create user
	user, err := o.getOrCreateUser(ctx, &claims, idToken.Issuer)
	if err != nil {
		return nil, fmt.Errorf("failed to get/create user: %w", err)
	}

	// Generate local JWT session tokens
	tokens, err := o.jwtManager.GenerateTokenPair(user)
	if err != nil {
		return nil, fmt.Errorf("failed to generate session tokens: %w", err)
	}

	// Preserve the IDP access token for calling IDP-specific APIs
	// (e.g., Janua's OAuth account linking endpoint)
	if oauth2Token.AccessToken != "" {
		tokens.IDPToken = oauth2Token.AccessToken
		if !oauth2Token.Expiry.IsZero() {
			tokens.IDPTokenExpiresAt = &oauth2Token.Expiry
		}
	}

	logrus.WithFields(logrus.Fields{
		"user_id":       user.ID,
		"email":         user.Email,
		"oidc_subject":  claims.Sub,
		"oidc_issuer":   idToken.Issuer,
		"has_idp_token": tokens.IDPToken != "",
	}).Info("User authenticated via OIDC")

	return tokens, nil
}

// getOrCreateUser finds an existing user or creates a new one from OIDC claims
func (o *OIDCManager) getOrCreateUser(ctx context.Context, claims *struct {
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	Sub           string `json:"sub"`
}, issuer string) (*User, error) {
	// Try to find user by OIDC identity (issuer + subject)
	user, err := o.repos.Users.GetByOIDCIdentity(ctx, issuer, claims.Sub)
	if err == nil {
		if !user.Active {
			return nil, fmt.Errorf("account unavailable")
		}
		// User found by OIDC identity
		logrus.WithFields(logrus.Fields{
			"user_id":      user.ID,
			"oidc_subject": claims.Sub,
		}).Debug("Found user by OIDC identity")
		return &User{
			ID:         user.ID,
			Email:      user.Email,
			Name:       user.Name,
			Role:       user.Role,
			ProjectIDs: o.loadUserProjectIDs(ctx, user.ID),
			Active:     user.Active,
		}, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to resolve OIDC identity: %w", err)
	}

	// Try to find user by email (migration from local auth)
	user, err = o.repos.Users.GetByEmail(ctx, claims.Email)
	if err == nil {
		if !user.Active {
			return nil, fmt.Errorf("account unavailable")
		}
		// An account that already belongs to another identity is not handed
		// over because an email matches: one address can sit under more than
		// one subject at the same issuer.
		if tiedToAnotherIdentity(user, issuer, claims.Sub) {
			LogExternalIdentityRefused(claims.Email, issuer, "account belongs to another identity")
			return nil, fmt.Errorf("account unavailable")
		}
		// User exists from local auth - link to OIDC identity
		logrus.WithFields(logrus.Fields{
			"user_id":      user.ID,
			"email":        claims.Email,
			"oidc_subject": claims.Sub,
		}).Info("Linking existing user to OIDC identity")

		// Update user with OIDC identity
		user.OIDCSubject = &claims.Sub
		user.OIDCIssuer = &issuer
		if err := o.repos.Users.Update(ctx, user); err != nil {
			return nil, fmt.Errorf("failed to link OIDC identity: %w", err)
		}

		return &User{
			ID:         user.ID,
			Email:      user.Email,
			Name:       user.Name,
			Role:       user.Role,
			ProjectIDs: o.loadUserProjectIDs(ctx, user.ID),
			Active:     user.Active,
		}, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to resolve local account: %w", err)
	}

	// User doesn't exist - create new user from OIDC claims
	logrus.WithFields(logrus.Fields{
		"email":        claims.Email,
		"oidc_subject": claims.Sub,
	}).Info("Creating new user from OIDC")

	newUser := &types.User{
		ID:           uuid.New(),
		Email:        claims.Email,
		Name:         claims.Name,
		Role:         "developer", // Default role for new OIDC users
		Active:       true,
		OIDCSubject:  &claims.Sub,
		OIDCIssuer:   &issuer,
		PasswordHash: "", // No password for OIDC-only users
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	if err := o.repos.Users.Create(ctx, newUser); err != nil {
		return nil, fmt.Errorf("failed to create user: %w", err)
	}

	return &User{
		ID:         newUser.ID,
		Email:      newUser.Email,
		Name:       newUser.Name,
		Role:       newUser.Role,
		ProjectIDs: o.loadUserProjectIDs(ctx, newUser.ID),
		Active:     newUser.Active,
	}, nil
}

// AuthMiddleware returns a Gin middleware for OIDC authentication
// Implements dual-mode validation: local tokens first, then external tokens
// Supports both Authorization header and query parameter (for WebSocket connections)
func (o *OIDCManager) AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Authorization header first, then the `token` query parameter
		// (WebSockets); requestToken records which one was used, which the
		// WebSocket origin check reads (api/ws_upgrade.go).
		tokenString := requestToken(c)

		if tokenString == "" {
			c.JSON(401, gin.H{"error": "Authorization required (header or token query param)"})
			c.Abort()
			return
		}

		// Check if this is an API token (starts with "enclii_"). Both auth
		// managers share one implementation so the role bound applied to
		// tokens cannot drift between them.
		if strings.HasPrefix(tokenString, "enclii_") {
			o.jwtManager.handleAPITokenAuth(c, tokenString, o.IsAdminEmail)
			return
		}

		// Try local token validation first
		localClaims, localErr := o.jwtManager.ValidateToken(tokenString)
		if localErr == nil {
			if err := o.jwtManager.requireActiveLocalUser(c.Request.Context(), localClaims.UserID); err != nil {
				c.AbortWithStatusJSON(401, gin.H{"error": "Account unavailable"})
				return
			}
			// Local token valid - set context and continue
			c.Set("user_id", localClaims.UserID.String())
			c.Set("user_email", localClaims.Email)
			c.Set("user_role", localClaims.Role)
			c.Set("project_ids", localClaims.ProjectIDs)
			c.Set("claims", localClaims)
			c.Set("token_source", "local")

			// Audit: Log successful local token validation
			LogTokenValidated(localClaims.UserID, localClaims.Email, "local")

			c.Next()
			return
		}

		// Local validation failed - try external JWKS if configured
		if o.jwtManager.HasExternalJWKS() {
			externalClaims, externalErr := o.jwtManager.ValidateExternalToken(tokenString)
			if externalErr == nil {
				// External token valid - get or create user
				user, isNew, err := o.getOrCreateUserFromExternalTokenWithStatus(c.Request.Context(), tokenString, externalClaims)
				if err != nil {
					logrus.WithError(err).Error("Failed to get/create user from external token")
					c.JSON(401, gin.H{"error": "Failed to process external token"})
					c.Abort()
					return
				}

				// Set context with user info from external token
				c.Set("user_id", user.ID.String())
				c.Set("user_email", user.Email)

				// Apply admin email override if user's email is in adminEmails map
				// This enables OIDC providers (like Janua) that don't include roles in tokens
				userRole := user.Role
				if o.adminEmails[user.Email] {
					userRole = "admin"
					logrus.WithFields(logrus.Fields{
						"email":         user.Email,
						"original_role": user.Role,
						"new_role":      "admin",
					}).Info("Applied admin role based on email mapping")
				}
				c.Set("user_role", userRole)
				c.Set("project_ids", user.ProjectIDs)
				c.Set("token_source", "external")
				c.Set("external_issuer", externalClaims.Issuer)

				// Extract foundry_tier from external token claims (set by Janua after Dhanam purchase)
				if externalClaims.FoundryTier != "" {
					c.Set("foundry_tier", externalClaims.FoundryTier)
				}

				// Audit: Log external token validation and user creation/linking
				LogExternalTokenValidated(user.ID, user.Email, externalClaims.Issuer)
				if isNew {
					LogExternalUserCreated(user.ID, user.Email, externalClaims.Issuer)
				}

				logrus.WithFields(logrus.Fields{
					"user_id": user.ID,
					"email":   user.Email,
					"issuer":  externalClaims.Issuer,
				}).Info("User authenticated via external token")

				c.Next()
				return
			}

			logrus.WithFields(logrus.Fields{
				"local_error":    localErr.Error(),
				"external_error": externalErr.Error(),
			}).Debug("Both local and external token validation failed")
		}

		// Both validations failed
		logrus.Warnf("Token validation failed: %v", localErr)
		c.JSON(401, gin.H{"error": "Invalid or expired token"})
		c.Abort()
	}
}

// errExternalIdentityUnavailable is the one answer when a bearer token cannot
// be tied to a local account. It never says why: the reason goes to the audit
// log, not to the caller.
var errExternalIdentityUnavailable = errors.New("external identity is not available")

// tiedToAnotherIdentity reports whether the account already belongs to an
// identity other than (issuer, subject).
func tiedToAnotherIdentity(user *types.User, issuer, subject string) bool {
	if user.OIDCSubject != nil && *user.OIDCSubject != "" && *user.OIDCSubject != subject {
		return true
	}
	if user.OIDCIssuer != nil && *user.OIDCIssuer != "" && *user.OIDCIssuer != issuer {
		return true
	}
	return false
}

// namesSubject reports whether the account was recorded for this subject.
// Sign-up stores the subject before the issuer is known, so such an account
// is found by email on its first sign-in and tied by its subject.
func namesSubject(user *types.User, subject string) bool {
	return subject != "" && user.OIDCSubject != nil && *user.OIDCSubject == subject
}

// askIssuerForVerifiedEmail puts the bearer token to the issuer's userinfo
// endpoint. It answers true only when the issuer returns the token's own
// subject, the token's email, and says that email is verified.
func (o *OIDCManager) askIssuerForVerifiedEmail(ctx context.Context, rawToken string, claims *ExternalClaims) (bool, error) {
	if o.provider == nil {
		return false, fmt.Errorf("issuer userinfo is not available")
	}
	if claims.Issuer != o.issuer {
		return false, fmt.Errorf("token issuer is not the configured provider")
	}
	ctx, cancel := context.WithTimeout(ctx, issuerUserInfoTimeout)
	defer cancel()
	info, err := o.provider.UserInfo(ctx, oauth2.StaticTokenSource(&oauth2.Token{AccessToken: rawToken}))
	if err != nil {
		return false, fmt.Errorf("issuer userinfo request failed: %w", err)
	}
	if info.Subject == "" || info.Subject != claims.Subject {
		return false, nil
	}
	if info.Email == "" || !strings.EqualFold(strings.TrimSpace(info.Email), strings.TrimSpace(claims.Email)) {
		return false, nil
	}
	return info.EmailVerified, nil
}

// requireEmailVerifiedByIssuer refuses unless the issuer confirms the token's
// email as verified for the token's subject.
func (o *OIDCManager) requireEmailVerifiedByIssuer(ctx context.Context, rawToken string, claims *ExternalClaims) error {
	reason := "issuer confirmation is not available"
	if o.emailVerifiedByIssuer != nil {
		verified, err := o.emailVerifiedByIssuer(ctx, rawToken, claims)
		if err == nil && verified {
			return nil
		}
		reason = "issuer does not confirm a verified email"
		if err != nil {
			reason = "issuer could not be asked"
			logrus.WithError(err).WithField("issuer", claims.Issuer).Warn("Could not ask the issuer about an external identity's email")
		}
	}
	LogExternalIdentityRefused(claims.Email, claims.Issuer, reason)
	return errExternalIdentityUnavailable
}

// getOrCreateUserFromExternalTokenWithStatus resolves the local account for a
// validated bearer token. Returns the user, whether a new user was created,
// and any error.
//
// A token is tied to an account by its issuer and subject, which its
// signature proves. Its email claim proves nothing by itself: an issuer may
// issue a token before the address is verified, and may hold one address under
// more than one subject. So the email only finds a candidate account:
//
//   - an account recorded for this very subject is tied to it;
//   - an account that belongs to another identity is never handed over;
//   - an account with no identity yet, and a first-use account, need the
//     issuer to confirm the email as verified.
func (o *OIDCManager) getOrCreateUserFromExternalTokenWithStatus(ctx context.Context, rawToken string, claims *ExternalClaims) (*User, bool, error) {
	if o.repos == nil || o.repos.Users == nil || claims == nil || claims.Issuer == "" || claims.Subject == "" {
		return nil, false, errExternalIdentityUnavailable
	}
	issuer := claims.Issuer

	// Try to find user by OIDC identity
	user, err := o.repos.Users.GetByOIDCIdentity(ctx, issuer, claims.Subject)
	if err == nil {
		if !user.Active {
			return nil, false, errExternalIdentityUnavailable
		}
		return &User{
			ID:         user.ID,
			Email:      user.Email,
			Name:       user.Name,
			Role:       user.Role,
			ProjectIDs: o.loadUserProjectIDs(ctx, user.ID),
			Active:     user.Active,
		}, false, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, fmt.Errorf("external identity lookup failed: %w", err)
	}

	// No account is tied to this identity yet. Without an email there is no
	// candidate account and nothing to provision.
	if strings.TrimSpace(claims.Email) == "" {
		LogExternalIdentityRefused("", issuer, "token carries no email")
		return nil, false, errExternalIdentityUnavailable
	}

	// Try to find by email
	user, err = o.repos.Users.GetByEmail(ctx, claims.Email)
	if err == nil {
		// Do not relink or authenticate a locally disabled account.
		if !user.Active {
			return nil, false, errExternalIdentityUnavailable
		}
		switch {
		case tiedToAnotherIdentity(user, issuer, claims.Subject):
			LogExternalIdentityRefused(claims.Email, issuer, "account belongs to another identity")
			return nil, false, errExternalIdentityUnavailable
		case namesSubject(user, claims.Subject):
			// Recorded for this subject at sign-up: the signature is the proof.
		default:
			if err := o.requireEmailVerifiedByIssuer(ctx, rawToken, claims); err != nil {
				return nil, false, err
			}
		}
		// Link existing user to external identity
		user.OIDCSubject = &claims.Subject
		user.OIDCIssuer = &issuer
		if err := o.repos.Users.Update(ctx, user); err != nil {
			return nil, false, fmt.Errorf("failed to link external identity: %w", err)
		}

		// Audit: Log user linking
		LogExternalUserLinked(user.ID, claims.Email, issuer)

		logrus.WithFields(logrus.Fields{
			"user_id": user.ID,
			"email":   claims.Email,
			"issuer":  issuer,
		}).Info("Linked existing user to external identity")

		return &User{
			ID:         user.ID,
			Email:      user.Email,
			Name:       user.Name,
			Role:       user.Role,
			ProjectIDs: o.loadUserProjectIDs(ctx, user.ID),
			Active:     user.Active,
		}, false, nil
	}

	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, fmt.Errorf("external account lookup failed: %w", err)
	}

	// First use: provision only an identity whose email the issuer confirms.
	if err := o.requireEmailVerifiedByIssuer(ctx, rawToken, claims); err != nil {
		return nil, false, err
	}

	// Create new user
	newUser := &types.User{
		ID:           uuid.New(),
		Email:        claims.Email,
		Name:         claims.Name,
		Role:         "developer",
		Active:       true,
		OIDCSubject:  &claims.Subject,
		OIDCIssuer:   &issuer,
		PasswordHash: "",
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	if err := o.repos.Users.Create(ctx, newUser); err != nil {
		return nil, false, fmt.Errorf("failed to create user: %w", err)
	}

	logrus.WithFields(logrus.Fields{
		"user_id": newUser.ID,
		"email":   claims.Email,
		"issuer":  issuer,
	}).Info("Created user from external token")

	return &User{
		ID:         newUser.ID,
		Email:      newUser.Email,
		Name:       newUser.Name,
		Role:       newUser.Role,
		ProjectIDs: o.loadUserProjectIDs(ctx, newUser.ID),
		Active:     newUser.Active,
	}, true, nil
}

// RequireRole returns a middleware that requires specific roles
func (o *OIDCManager) RequireRole(roles ...string) gin.HandlerFunc {
	return o.jwtManager.RequireRole(roles...)
}

// SetAPITokenValidator sets the API token validator for API token authentication
// This enables authentication via API tokens (enclii_xxx format) in addition to OIDC
func (o *OIDCManager) SetAPITokenValidator(validator APITokenValidator) {
	o.jwtManager.SetAPITokenValidator(validator)
}

// GenerateState generates a cryptographically random state parameter for CSRF protection
func GenerateState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

// Logout revokes the session (same as JWT manager)
func (o *OIDCManager) Logout(ctx context.Context, sessionID string) error {
	return o.jwtManager.RevokeSession(ctx, sessionID)
}

// ValidateToken validates a JWT token (for API access)
func (o *OIDCManager) ValidateToken(tokenString string) (*Claims, error) {
	return o.jwtManager.ValidateToken(tokenString)
}

// RefreshToken refreshes an access token using a refresh token
func (o *OIDCManager) RefreshToken(ctx context.Context, refreshToken string) (*TokenPair, error) {
	return o.jwtManager.RefreshToken(refreshToken)
}
