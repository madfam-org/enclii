package auth

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

// AuthMiddleware supports both Authorization header and query parameter (for WebSocket connections)
func (j *JWTManager) AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Authorization header first, then the `token` query parameter
		// (WebSockets); requestToken records which one was used.
		tokenString := requestToken(c)

		if tokenString == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Authorization required (header or token query param)"})
			c.Abort()
			return
		}

		// Check if this is an API token (starts with "enclii_")
		if strings.HasPrefix(tokenString, "enclii_") {
			j.handleAPITokenAuth(c, tokenString, MatchAdminEmails(j.adminEmails))
			return
		}

		// Try local token validation first
		claims, err := j.ValidateToken(tokenString)
		if err == nil {
			if err := j.requireActiveLocalUser(c.Request.Context(), claims.UserID); err != nil {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Account unavailable"})
				return
			}
			// Local token validated successfully
			c.Set("user_id", claims.UserID.String())
			c.Set("user_email", claims.Email)
			c.Set("user_role", claims.Role)
			c.Set("project_ids", claims.ProjectIDs)
			c.Set("claims", claims)
			c.Next()
			return
		}

		// Local token validation failed - try external JWKS validation if configured
		if j.HasExternalJWKS() {
			externalClaims, externalErr := j.ValidateExternalToken(tokenString)
			if externalErr == nil {
				// Provider subjects are not Switchyard user IDs. Resolve the
				// validated issuer+subject before any local authorization.
				if j.repos == nil || j.repos.Users == nil || externalClaims.Issuer == "" || externalClaims.Subject == "" {
					c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "External identity is not available"})
					return
				}
				user, lookupErr := j.repos.Users.GetByOIDCIdentity(c.Request.Context(), externalClaims.Issuer, externalClaims.Subject)
				if lookupErr != nil || user == nil || !user.Active {
					c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "External identity is not available"})
					return
				}
				userID := user.ID.String()
				userRole := user.Role
				// Preserve the configured role mapping for the linked local
				// account. This does not confer the separate platform rank.
				if j.adminEmails[user.Email] {
					userRole = "admin"
				}

				c.Set("user_id", userID)
				c.Set("user_email", user.Email)
				c.Set("user_role", userRole)
				c.Set("project_ids", []string{})
				c.Set("external_token", true)

				// Extract foundry_tier from external token claims
				if externalClaims.FoundryTier != "" {
					c.Set("foundry_tier", externalClaims.FoundryTier)
				}

				c.Next()
				return
			}
			logrus.WithError(externalErr).Debug("External token validation also failed")
		}

		// Both validations failed
		logrus.Warnf("Token validation failed: %v", err)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired token"})
		c.Abort()
	}
}

// handleAPITokenAuth handles authentication via API tokens (enclii_xxx format).
// isAdminEmail is the admin-email set of the calling manager's session path,
// so a token's owner is bounded by exactly the role a session would give it.
func (j *JWTManager) handleAPITokenAuth(c *gin.Context, tokenString string, isAdminEmail AdminEmailMatcher) {
	if j.apiTokenValidator == nil {
		logrus.WithFields(logrus.Fields{
			"path":   c.Request.URL.Path,
			"method": c.Request.Method,
			"ip":     c.ClientIP(),
		}).Warn("API token authentication not configured")

		c.JSON(http.StatusUnauthorized, gin.H{"error": "API token authentication not available"})
		c.Abort()
		return
	}

	// Validate the API token
	apiToken, err := j.apiTokenValidator.ValidateTokenForAuth(c.Request.Context(), tokenString)
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"path":   c.Request.URL.Path,
			"method": c.Request.Method,
			"ip":     c.ClientIP(),
			"error":  err.Error(),
		}).Warn("Invalid API token")

		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired API token"})
		c.Abort()
		return
	}

	// The request runs with the LOWER of the role the token's scopes name and
	// the role its owner holds now (see api_token_scope.go). The owner is
	// re-read on every request so a demotion takes effect immediately.
	requested := APITokenScopeRole(apiToken.Scopes)
	ceiling, err := ResolveAPITokenOwnerCeiling(c.Request.Context(), j.repos, isAdminEmail, apiToken.UserID, requested)
	if err != nil {
		logrus.WithFields(logrus.Fields{
			"path":     c.Request.URL.Path,
			"method":   c.Request.Method,
			"token_id": apiToken.ID,
			"error":    err.Error(),
		}).Warn("API token owner could not be resolved")

		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired API token"})
		c.Abort()
		return
	}
	userRole := LowerRole(requested, ceiling)

	// Set user context from API token
	c.Set("user_id", apiToken.UserID.String())
	c.Set("auth_type", "api_token")
	c.Set("api_token_id", apiToken.ID)
	c.Set("api_token_name", apiToken.Name)
	c.Set("user_role", string(userRole))

	// Update last used timestamp (async, don't block the request)
	go func() {
		if err := j.apiTokenValidator.UpdateLastUsed(context.Background(), apiToken.ID, c.ClientIP()); err != nil {
			logrus.WithFields(logrus.Fields{
				"token_id": apiToken.ID,
				"error":    err.Error(),
			}).Warn("Failed to update API token last used")
		}
	}()

	logrus.WithFields(logrus.Fields{
		"path":       c.Request.URL.Path,
		"method":     c.Request.Method,
		"user_id":    apiToken.UserID,
		"token_id":   apiToken.ID,
		"token_name": apiToken.Name,
	}).Debug("API token authentication successful")

	c.Next()
}

// RoleSatisfies reports whether a caller holding the role string have passes
// RequireRole(roles...). It is the whole decision RequireRole makes once the
// role is present, extracted so that a caller composing RequireRole with a
// second check (internal/api's project-role gate) can ask the same question
// without running the rest of the handler chain.
//
// Role hierarchy: admin > developer > viewer. admin (and the legacy
// superadmin) pass every requirement; developer passes viewer requirements.
func RoleSatisfies(have string, roles ...string) bool {
	for _, role := range roles {
		if have == role {
			return true
		}
		if have == "superadmin" || have == "admin" {
			return true
		}
		if have == "developer" && role == "viewer" {
			return true
		}
	}
	return false
}

func (j *JWTManager) RequireRole(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		userRole, exists := c.Get("user_role")
		if !exists {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "User role not found"})
			c.Abort()
			return
		}

		roleStr, ok := userRole.(string)
		if !ok {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid role format"})
			c.Abort()
			return
		}

		if !RoleSatisfies(roleStr, roles...) {
			c.JSON(http.StatusForbidden, gin.H{
				"error": fmt.Sprintf("Required role: %v, current role: %s", roles, roleStr),
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

func (j *JWTManager) RequireProjectAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		// Get project slug from URL params
		projectSlug := c.Param("slug")
		if projectSlug == "" {
			// No project in URL, skip check
			c.Next()
			return
		}

		// Get user ID from context (set by AuthMiddleware)
		userID, err := GetUserIDFromContext(c)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
			c.Abort()
			return
		}

		// Get user role from context
		roleStr, exists := c.Get("role")
		if !exists {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "User role not found"})
			c.Abort()
			return
		}

		// Admin users have access to all projects
		if roleStr == "admin" {
			c.Next()
			return
		}

		// Check if repos are available
		if j.repos == nil {
			logrus.Warn("Project access repository not available, allowing request")
			c.Next()
			return
		}

		// Get project by slug
		project, err := j.repos.Projects.GetBySlug(projectSlug)
		if err != nil {
			if err == sql.ErrNoRows {
				c.JSON(http.StatusNotFound, gin.H{"error": "Project not found"})
			} else {
				logrus.WithError(err).Error("Failed to get project by slug")
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve project"})
			}
			c.Abort()
			return
		}

		// Check if user has access to this specific project
		hasAccess, err := j.repos.ProjectAccess.UserHasAccess(ctx, userID, project.ID)
		if err != nil {
			logrus.WithError(err).Error("Failed to check project access")
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify project access"})
			c.Abort()
			return
		}

		if !hasAccess {
			c.JSON(http.StatusForbidden, gin.H{
				"error": fmt.Sprintf("You don't have access to project '%s'", projectSlug),
			})
			c.Abort()
			return
		}

		// User has access, store project ID in context for later use
		c.Set("project_id", project.ID)
		c.Next()
	}
}
