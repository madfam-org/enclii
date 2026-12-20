package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/errors"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/services"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
	"github.com/sirupsen/logrus"
)

// LoginRequest represents a login request
type LoginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

// LoginResponse represents a successful login response
type LoginResponse struct {
	User         *types.User `json:"user"`
	AccessToken  string      `json:"access_token"`
	RefreshToken string      `json:"refresh_token"`
	ExpiresAt    time.Time   `json:"expires_at"`
	TokenType    string      `json:"token_type"`
	// IDPToken is the access token from the identity provider (e.g., Janua)
	// Used for calling IDP-specific APIs like OAuth account linking
	IDPToken          string     `json:"idp_token,omitempty"`
	IDPTokenExpiresAt *time.Time `json:"idp_token_expires_at,omitempty"`
}

// RefreshRequest represents a token refresh request
type RefreshRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

// RefreshResponse represents a successful token refresh response
type RefreshResponse struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
	TokenType   string    `json:"token_type"`
}

// Login handles user authentication with email and password.
//
// This endpoint authenticates a user using their email and password credentials.
// On success, it returns JWT access and refresh tokens for subsequent API calls.
//
// Request:
//   - Method: POST /api/v1/auth/login
//   - Content-Type: application/json
//   - Body: LoginRequest {email: string, password: string}
//
// Response:
//   - 200 OK: LoginResponse with access_token, refresh_token, expires_at
//   - 400 Bad Request: Invalid request body
//   - 401 Unauthorized: Invalid credentials
//   - 500 Internal Server Error: Server error
func (h *Handler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	ctx := c.Request.Context()

	// Use service layer for authentication
	loginReq := &services.LoginRequest{
		Email:     req.Email,
		Password:  req.Password,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
	}

	resp, err := h.authService.Login(ctx, loginReq)
	if err != nil {
		// Map service errors to HTTP status codes
		if errors.Is(err, errors.ErrInvalidCredentials) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid email or password"})
		} else if errors.Is(err, errors.ErrUnauthorized) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		}
		return
	}

	// Return response
	c.JSON(http.StatusOK, LoginResponse{
		User:         resp.User,
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		ExpiresAt:    resp.ExpiresAt,
		TokenType:    "Bearer",
	})
}

// Logout handles user logout by revoking the session.
//
// This endpoint invalidates the user's current session and access token.
// In OIDC mode, it also returns the IdP logout URL for SSO session termination.
//
// Request:
//   - Method: POST /api/v1/auth/logout
//   - Authorization: Bearer <access_token>
//
// Response:
//   - 200 OK: {message: "Logged out successfully", logout_url?: string}
//   - 400 Bad Request: Missing authorization header
//   - 401 Unauthorized: Invalid or missing user context
//   - 500 Internal Server Error: Failed to logout
func (h *Handler) Logout(c *gin.Context) {
	ctx := c.Request.Context()

	// Get user from context (set by auth middleware)
	userID, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	userEmail, _ := c.Get("user_email")

	// Extract token from Authorization header
	authHeader := c.GetHeader("Authorization")
	if authHeader == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Authorization header required"})
		return
	}

	// Parse Bearer token
	tokenString := ""
	if len(authHeader) > 7 && authHeader[:7] == "Bearer " {
		tokenString = authHeader[7:]
	} else {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid authorization header format"})
		return
	}

	// Use service layer for logout
	logoutReq := &services.LogoutRequest{
		UserID:      userID.(string),
		UserEmail:   userEmail.(string),
		UserRole:    c.GetString("user_role"),
		TokenString: tokenString,
		IP:          c.ClientIP(),
		UserAgent:   c.Request.UserAgent(),
	}

	if err := h.authService.Logout(ctx, logoutReq); err != nil {
		h.logger.Error(ctx, "Logout failed",
			logging.Error("error", err),
			logging.String("user_id", userID.(string)))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to logout"})
		return
	}

	response := gin.H{
		"message": "Logged out successfully",
	}

	// If OIDC mode, include IdP logout URL for browser redirect to terminate SSO session
	if h.config.AuthMode == "oidc" && h.config.OIDCIssuer != "" {
		response["logout_url"] = h.config.OIDCIssuer + "/api/v1/auth/logout"
	}

	c.JSON(http.StatusOK, response)
}

// RefreshToken handles JWT token refresh.
//
// This endpoint exchanges a valid refresh token for a new access token.
// Refresh tokens have longer validity than access tokens.
//
// Request:
//   - Method: POST /api/v1/auth/refresh
//   - Content-Type: application/json
//   - Body: RefreshRequest {refresh_token: string}
//
// Response:
//   - 200 OK: RefreshResponse {access_token, expires_at, token_type}
//   - 400 Bad Request: Invalid request body
//   - 401 Unauthorized: Invalid or expired refresh token
//   - 500 Internal Server Error: Server error
func (h *Handler) RefreshToken(c *gin.Context) {
	var req RefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	ctx := c.Request.Context()

	// Use service layer for token refresh
	refreshReq := &services.RefreshTokenRequest{
		RefreshToken: req.RefreshToken,
	}

	resp, err := h.authService.RefreshToken(ctx, refreshReq)
	if err != nil {
		// Map service errors to HTTP status codes
		if errors.Is(err, errors.ErrTokenInvalid) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired refresh token"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal server error"})
		}
		return
	}

	c.JSON(http.StatusOK, RefreshResponse{
		AccessToken: resp.AccessToken,
		ExpiresAt:   resp.ExpiresAt,
		TokenType:   "Bearer",
	})
}

// Register handles new user registration.
//
// This endpoint creates a new user account and returns authentication tokens.
// Email must be unique across the system.
//
// Request:
//   - Method: POST /api/v1/auth/register
//   - Content-Type: application/json
//   - Body: {email: string, password: string, name: string}
//
// Response:
//   - 201 Created: LoginResponse with tokens and user info
//   - 400 Bad Request: Invalid request or validation error
//   - 409 Conflict: User with email already exists
//   - 500 Internal Server Error: Failed to create user
func (h *Handler) Register(c *gin.Context) {
	type RegisterRequest struct {
		Email    string `json:"email" binding:"required,email"`
		Password string `json:"password" binding:"required"`
		Name     string `json:"name" binding:"required"`
	}

	var req RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request: " + err.Error()})
		return
	}

	ctx := c.Request.Context()

	// Use service layer for registration
	registerReq := &services.RegisterRequest{
		Email:     req.Email,
		Password:  req.Password,
		Name:      req.Name,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
	}

	resp, err := h.authService.Register(ctx, registerReq)
	if err != nil {
		// Map service errors to HTTP status codes
		if errors.Is(err, errors.ErrEmailAlreadyExists) {
			c.JSON(http.StatusConflict, gin.H{"error": "User with this email already exists"})
		} else if errors.Is(err, errors.ErrValidation) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create user"})
		}
		return
	}

	c.JSON(http.StatusCreated, LoginResponse{
		User:         resp.User,
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		ExpiresAt:    resp.ExpiresAt,
		TokenType:    "Bearer",
	})
}

// =============== OIDC Authentication Handlers (Phase C) ===============

// SilentAuthResponse contains the silent auth check URL for the frontend iframe
type SilentAuthResponse struct {
	AuthURL string `json:"auth_url"`
}

// OIDCSilentCheck returns a URL for silent authentication check via iframe
// This endpoint is used by the frontend to check if the user has a valid SSO session
// without showing a login prompt. The frontend opens this URL in a hidden iframe.
// GET /v1/auth/silent-check
func (h *Handler) OIDCSilentCheck(c *gin.Context) {
	// Check if OIDC mode is enabled
	if h.config.AuthMode != "oidc" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "OIDC authentication is not enabled",
		})
		return
	}

	// Cast auth manager to OIDC manager
	oidcMgr, ok := h.auth.(*auth.OIDCManager)
	if !ok {
		logrus.Error("Auth manager is not OIDCManager despite OIDC mode being set")
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Authentication system misconfigured",
		})
		return
	}

	// Generate random state for CSRF protection
	state, err := auth.GenerateState()
	if err != nil {
		logrus.WithError(err).Error("Failed to generate OAuth state for silent check")
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to generate authentication state",
		})
		return
	}

	// Store state in secure cookie with shorter TTL for silent check
	c.SetCookie(
		"oauth_state_silent",
		state,
		60, // 1 minute (shorter for silent check)
		"/",
		"",   // domain
		true, // secure
		true, // httpOnly
	)
	c.SetSameSite(http.SameSiteLaxMode)

	// Build silent callback URL (same as regular callback but with /silent suffix)
	silentCallbackURL := h.config.OIDCRedirectURL
	if silentCallbackURL != "" {
		// Replace /callback with /callback/silent
		silentCallbackURL = silentCallbackURL[:len(silentCallbackURL)-len("/callback")] + "/callback/silent"
	}

	// Get silent auth URL with prompt=none
	authURL := oidcMgr.GetSilentAuthURL(state, silentCallbackURL)

	logrus.WithFields(logrus.Fields{
		"auth_url":        authURL[:50] + "...",
		"silent_callback": silentCallbackURL,
	}).Debug("Generated silent auth URL")

	c.JSON(http.StatusOK, SilentAuthResponse{
		AuthURL: authURL,
	})
}

// OIDCSilentCallback handles the silent OAuth callback from the OIDC provider
// This is called inside an iframe and posts results back to the parent window
// GET /v1/auth/callback/silent
func (h *Handler) OIDCSilentCallback(c *gin.Context) {
	ctx := c.Request.Context()

	// Check for error response from OIDC provider
	// Common errors: login_required, interaction_required, consent_required
	if errorParam := c.Query("error"); errorParam != "" {
		errorDesc := c.Query("error_description")
		logrus.WithFields(logrus.Fields{
			"error":             errorParam,
			"error_description": errorDesc,
		}).Debug("Silent auth returned error (expected for unauthenticated users)")

		writeSilentAuthError(c, errorParam, errorDesc)
		return
	}

	// Verify state parameter (CSRF protection)
	savedState, err := c.Cookie("oauth_state_silent")
	if err != nil {
		logrus.WithError(err).Warn("Missing silent OAuth state cookie")
		writeSilentAuthError(c, "state_missing", "State cookie not found")
		return
	}

	receivedState := c.Query("state")
	if savedState != receivedState {
		logrus.Warn("Silent OAuth state mismatch")
		writeSilentAuthError(c, "state_mismatch", "Invalid state parameter")
		return
	}

	// Clear state cookie
	c.SetCookie("oauth_state_silent", "", -1, "/", "", true, true)

	// Get authorization code
	code := c.Query("code")
	if code == "" {
		writeSilentAuthError(c, "no_code", "No authorization code received")
		return
	}

	// Exchange code for tokens
	oidcMgr, ok := h.auth.(*auth.OIDCManager)
	if !ok {
		writeSilentAuthError(c, "config_error", "Authentication system misconfigured")
		return
	}

	tokens, err := oidcMgr.HandleCallback(ctx, code)
	if err != nil {
		logrus.WithError(err).Error("Silent OIDC callback token exchange failed")
		writeSilentAuthError(c, "token_error", "Failed to exchange tokens")
		return
	}

	// Success! Post tokens to parent window
	logrus.Info("Silent authentication successful")

	result := gin.H{
		"access_token":  tokens.AccessToken,
		"refresh_token": tokens.RefreshToken,
		"expires_at":    tokens.ExpiresAt.Unix(),
		"token_type":    tokens.TokenType,
	}
	if tokens.IDPToken != "" && tokens.IDPTokenExpiresAt != nil {
		result["idp_token"] = tokens.IDPToken
		result["idp_token_expires_at"] = tokens.IDPTokenExpiresAt.Unix()
	}
	writeSilentAuthResult(c, true, result)
}

// OIDCLogin redirects to the OIDC provider (Janua) for authentication
func (h *Handler) OIDCLogin(c *gin.Context) {
	// Check if OIDC mode is enabled
	if h.config.AuthMode != "oidc" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "OIDC authentication is not enabled",
			"hint":  "Set ENCLII_AUTH_MODE=oidc to enable OIDC authentication",
		})
		return
	}

	// Cast auth manager to OIDC manager
	oidcMgr, ok := h.auth.(*auth.OIDCManager)
	if !ok {
		logrus.Error("Auth manager is not OIDCManager despite OIDC mode being set")
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Authentication system misconfigured",
		})
		return
	}

	// Generate random state for CSRF protection
	state, err := auth.GenerateState()
	if err != nil {
		logrus.WithError(err).Error("Failed to generate OAuth state")
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Failed to generate authentication state",
		})
		return
	}

	// Store state in secure cookie (HttpOnly, Secure, SameSite)
	c.SetCookie(
		"oauth_state",
		state,
		300, // 5 minutes
		"/",
		"",   // domain (empty = current domain)
		true, // secure (HTTPS only)
		true, // httpOnly
	)
	c.SetSameSite(http.SameSiteLaxMode)

	// Get authorization URL from OIDC provider
	authURL := oidcMgr.GetAuthURL(state)

	logrus.WithFields(logrus.Fields{
		"auth_url": authURL,
		"state":    state[:10] + "...", // Log only first 10 chars for security
	}).Info("Redirecting to OIDC provider")

	// Redirect to OIDC provider (Janua)
	c.Redirect(http.StatusFound, authURL)
}

// OIDCCallback handles the OAuth callback from the OIDC provider (Janua)
func (h *Handler) OIDCCallback(c *gin.Context) {
	ctx := c.Request.Context()

	// Verify state parameter (CSRF protection)
	savedState, err := c.Cookie("oauth_state")
	if err != nil {
		logrus.WithError(err).Warn("Missing OAuth state cookie")
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid authentication state",
			"hint":  "State cookie not found. Ensure cookies are enabled.",
		})
		return
	}

	receivedState := c.Query("state")
	if savedState != receivedState {
		logrus.WithFields(logrus.Fields{
			"saved_state":    savedState[:10] + "...",
			"received_state": receivedState[:10] + "...",
		}).Warn("OAuth state mismatch")
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid state parameter",
			"hint":  "State mismatch. This could be a CSRF attack or expired session.",
		})
		return
	}

	// Clear state cookie
	c.SetCookie("oauth_state", "", -1, "/", "", true, true)

	// Check for error response from OIDC provider
	if errorParam := c.Query("error"); errorParam != "" {
		errorDesc := c.Query("error_description")
		logrus.WithFields(logrus.Fields{
			"error":             errorParam,
			"error_description": errorDesc,
		}).Warn("OIDC provider returned error")
		c.JSON(http.StatusBadRequest, gin.H{
			"error":       errorParam,
			"description": errorDesc,
		})
		return
	}

	// Get authorization code
	code := c.Query("code")
	if code == "" {
		logrus.Warn("Missing authorization code in OAuth callback")
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Missing authorization code",
			"hint":  "The OAuth provider did not return an authorization code.",
		})
		return
	}

	// Exchange code for tokens
	oidcMgr, ok := h.auth.(*auth.OIDCManager)
	if !ok {
		logrus.Error("Auth manager is not OIDCManager in callback")
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Authentication system misconfigured",
		})
		return
	}

	tokens, err := oidcMgr.HandleCallback(ctx, code)
	if err != nil {
		logrus.WithError(err).WithField("code_length", len(code)).Error("OIDC callback failed")

		// Provide more specific error hints based on the failure type
		hint := "Could not complete OIDC authentication. Please try again."
		errStr := err.Error()

		if strings.Contains(errStr, "exchange token") {
			hint = "Token exchange failed. The authorization code may have expired or the OIDC provider is unavailable."
		} else if strings.Contains(errStr, "no id_token") {
			hint = "OIDC provider did not return an ID token. Check client configuration."
		} else if strings.Contains(errStr, "verify ID token") {
			hint = "ID token signature verification failed. Check JWKS configuration."
		} else if strings.Contains(errStr, "email not verified") {
			hint = "Your email address is not verified. Please verify your email in the identity provider."
		} else if strings.Contains(errStr, "parse claims") {
			hint = "Failed to parse identity claims from the OIDC provider."
		} else if strings.Contains(errStr, "get/create user") {
			hint = "Failed to create or retrieve user account. Database may be unavailable."
		}

		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Authentication failed",
			"hint":  hint,
			"debug": errStr, // Include actual error for debugging (remove in production)
		})
		return
	}

	// If PostLoginRedirectURL is configured, redirect to UI with tokens
	if h.config.PostLoginRedirectURL != "" {
		// Build redirect URL with tokens in query params
		// Using query params because UI's useSearchParams() only reads query params
		redirectURL := fmt.Sprintf("%s?access_token=%s&refresh_token=%s&expires_at=%d&token_type=%s",
			h.config.PostLoginRedirectURL,
			url.QueryEscape(tokens.AccessToken),
			url.QueryEscape(tokens.RefreshToken),
			tokens.ExpiresAt.Unix(),
			tokens.TokenType,
		)

		// Also include IDP token if present
		if tokens.IDPToken != "" {
			redirectURL += fmt.Sprintf("&idp_token=%s&idp_token_expires_at=%d",
				url.QueryEscape(tokens.IDPToken),
				tokens.IDPTokenExpiresAt.Unix(),
			)
		}

		logrus.WithFields(logrus.Fields{
			"redirect_url": h.config.PostLoginRedirectURL,
		}).Info("Redirecting to UI after OIDC authentication")

		c.Redirect(http.StatusFound, redirectURL)
		return
	}

	// Fallback: return JSON (for API clients)
	c.JSON(http.StatusOK, LoginResponse{
		AccessToken:       tokens.AccessToken,
		RefreshToken:      tokens.RefreshToken,
		ExpiresAt:         tokens.ExpiresAt,
		TokenType:         tokens.TokenType,
		IDPToken:          tokens.IDPToken,
		IDPTokenExpiresAt: tokens.IDPTokenExpiresAt,
	})
}

// JWKS returns the JSON Web Key Set for token verification
// This endpoint is used by external services (like Janua) to verify tokens we issue
func (h *Handler) JWKS(c *gin.Context) {
	// JWKS only available in local auth mode
	// In OIDC mode, tokens are verified against the OIDC provider's JWKS
	if h.config.AuthMode != "local" && h.config.AuthMode != "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "JWKS endpoint not available in OIDC mode",
			"hint":  "In OIDC mode, use the OIDC provider's JWKS endpoint for token verification",
		})
		return
	}

	jwtMgr, ok := h.auth.(*auth.JWTManager)
	if !ok {
		logrus.Error("Auth manager is not JWTManager despite local mode")
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Authentication system misconfigured",
		})
		return
	}

	// Get JWKS from JWT manager
	jwks := jwtMgr.GetJWKS()
	c.JSON(http.StatusOK, jwks)
}
