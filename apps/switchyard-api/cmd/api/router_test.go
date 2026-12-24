package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/api"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/middleware"
)

// testRouter is the production router with the production routes. Nothing
// behind the routes is connected, so only answers that need none are asked for.
func testRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	gin.DefaultWriter = io.Discard
	t.Setenv("ENCLII_ALLOWED_ORIGINS", "https://app.example.test")

	logger, err := logging.NewStructuredLogger(&logging.LogConfig{Level: "error", Format: "json", Output: os.DevNull})
	require.NoError(t, err)
	manager, err := auth.NewJWTManager(time.Hour, 24*time.Hour, &db.Repositories{}, nil)
	require.NoError(t, err)
	router, securityMiddleware, err := newRouter(logger, nil)
	require.NoError(t, err)
	t.Cleanup(securityMiddleware.Stop)
	api.SetupRoutes(router, api.NewHandler(&db.Repositories{}, &config.Config{AuthMode: "oidc"}, manager, nil, nil, nil, nil, nil, nil,
		logger, nil, nil, nil, nil, nil, nil, nil, nil, nil))
	return router
}

func ask(router http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func assertDataHeaders(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	for name, value := range map[string]string{
		"Content-Security-Policy":   middleware.APIContentSecurityPolicy,
		"Strict-Transport-Security": "max-age=31536000",
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"Referrer-Policy":           "strict-origin-when-cross-origin",
		"Permissions-Policy":        "geolocation=(), microphone=(), camera=()",
	} {
		assert.Equal(t, []string{value}, response.Header().Values(name), name)
	}
	assert.Empty(t, response.Header().Values("X-XSS-Protection"))
}

func TestRouter_EveryAnswerCarriesTheSecurityHeaders(t *testing.T) {
	router := testRouter(t)
	router.GET("/panics", func(*gin.Context) { panic("for the test") })
	origin := map[string]string{"Origin": "https://app.example.test", "Access-Control-Request-Method": "GET"}

	for _, tc := range []struct {
		name, method, target string
		headers              map[string]string
		status               int
	}{
		{"an unknown path", http.MethodGet, "/nothing-here", nil, http.StatusNotFound},
		{"a route that needs a session", http.MethodGet, "/v1/projects", nil, http.StatusUnauthorized},
		{"a preflight", http.MethodOptions, "/v1/projects", origin, http.StatusNoContent},
		{"a panic", http.MethodGet, "/panics", nil, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := ask(router, tc.method, tc.target, tc.headers)
			assert.Equal(t, tc.status, response.Code)
			assertDataHeaders(t, response)
		})
	}

	t.Run("the dashboard may still read an answer", func(t *testing.T) {
		response := ask(router, http.MethodGet, "/v1/projects", origin)
		assert.Equal(t, "https://app.example.test", response.Header().Get("Access-Control-Allow-Origin"))
		assertDataHeaders(t, response)
	})

	t.Run("a refusal for too many requests", func(t *testing.T) {
		for range 1000 {
			if response := ask(router, http.MethodGet, "/nothing-here", nil); response.Code == http.StatusTooManyRequests {
				assertDataHeaders(t, response)
				return
			}
		}
		t.Fatal("the limit was not reached")
	})
}

// The one page of the API keeps its own policy, or its script would not run.
func TestRouter_TheSilentSignInPageKeepsItsOwnPolicy(t *testing.T) {
	response := ask(testRouter(t), http.MethodGet, "/v1/auth/callback/silent?error=login_required", nil)
	require.Equal(t, http.StatusOK, response.Code)

	policies := response.Header().Values("Content-Security-Policy")
	require.Len(t, policies, 1, "two policies would both apply")
	_, rest, found := strings.Cut(policies[0], "script-src 'nonce-")
	require.True(t, found)
	nonce, _, _ := strings.Cut(rest, "'")
	assert.Contains(t, response.Body.String(), `<script nonce="`+nonce+`">`)
	assert.Contains(t, policies[0], "frame-ancestors 'self'")
	assert.Equal(t, []string{"SAMEORIGIN"}, response.Header().Values("X-Frame-Options"))
	assert.Equal(t, "nosniff", response.Header().Get("X-Content-Type-Options"))
}
