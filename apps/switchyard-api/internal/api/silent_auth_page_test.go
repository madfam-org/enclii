package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
)

// silentCallback calls the silent callback with a query. A state cookie of
// "st" is sent unless cookie is empty.
func silentCallback(manager auth.AuthManager, query url.Values, cookie string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/v1/auth/callback/silent", (&Handler{auth: manager}).OIDCSilentCallback)
	request := httptest.NewRequest(http.MethodGet, "/v1/auth/callback/silent?"+query.Encode(), nil)
	if cookie != "" {
		request.AddCookie(&http.Cookie{Name: "oauth_state_silent", Value: cookie})
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

// postedMessage is the object the page posts to its parent window.
func postedMessage(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "text/html; charset=utf-8", response.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	_, rest, found := strings.Cut(response.Body.String(), "window.parent.postMessage(")
	require.True(t, found)
	encoded, _, found := strings.Cut(rest, ", window.location.origin);\n")
	require.True(t, found)
	var message map[string]any
	require.NoError(t, json.Unmarshal([]byte(encoded), &message))
	return message
}

// Whatever a value contains, it arrives as that text and nothing else on the
// page changes.
func TestOIDCSilentCallback_ValuesStayData(t *testing.T) {
	const odd = "it's </script><b>\"x\"</b> & \\ \u2028 end"
	response := silentCallback(nil, url.Values{"error": {odd}, "error_description": {odd}}, "")

	body := response.Body.String()
	assert.Equal(t, 1, strings.Count(body, "</script>"), "the page's own closing tag is the only one")
	assert.NotContains(t, body, "<b>")
	assert.NotContains(t, body, "it's </")

	message := postedMessage(t, response)
	assert.Equal(t, odd, message["error"])
	assert.Equal(t, odd, message["error_description"])
}

// The page's own script is the only one its policy runs, and only pages of the
// same origin, the one the result is posted to, may frame it.
func TestOIDCSilentCallback_Policy(t *testing.T) {
	nonces := map[string]bool{}
	for range 2 {
		response := silentCallback(nil, url.Values{"error": {"login_required"}}, "")
		_, rest, found := strings.Cut(response.Body.String(), `<script nonce="`)
		require.True(t, found)
		nonce, _, _ := strings.Cut(rest, `"`)
		require.NotEmpty(t, nonce)
		nonces[nonce] = true
		assert.Equal(t,
			"default-src 'none'; script-src 'nonce-"+nonce+"'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'",
			response.Header().Get("Content-Security-Policy"))
		assert.Equal(t, "SAMEORIGIN", response.Header().Get("X-Frame-Options"))
		assert.Equal(t, 1, strings.Count(response.Body.String(), "<script"))
	}
	assert.Len(t, nonces, 2, "every answer has its own nonce")
}

func TestOIDCSilentCallback_Errors(t *testing.T) {
	provider := newSilentProvider(t, nil)
	for _, tc := range []struct {
		name, cookie, code, description string
		manager                         auth.AuthManager
		query                           url.Values
	}{
		{name: "provider error", code: "login_required", description: "", query: url.Values{"error": {"login_required"}}},
		{name: "no state cookie", code: "state_missing", description: "State cookie not found", query: url.Values{"state": {"st"}, "code": {"x"}}},
		{name: "another state", cookie: "st", code: "state_mismatch", description: "Invalid state parameter", query: url.Values{"state": {"other"}, "code": {"x"}}},
		{name: "no code", cookie: "st", code: "no_code", description: "No authorization code received", query: url.Values{"state": {"st"}}},
		{name: "not an OIDC manager", cookie: "st", code: "config_error", description: "Authentication system misconfigured", manager: &auth.JWTManager{}, query: url.Values{"state": {"st"}, "code": {"x"}}},
		{name: "exchange refused", cookie: "st", code: "token_error", description: "Failed to exchange tokens", manager: provider, query: url.Values{"state": {"st"}, "code": {"refused"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, map[string]any{
				"type": "silent-auth-result", "success": false, "error": tc.code, "error_description": tc.description,
			}, postedMessage(t, silentCallback(tc.manager, tc.query, tc.cookie)))
		})
	}
}

func TestOIDCSilentCallback_Success(t *testing.T) {
	conn, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, mock.ExpectationsWereMet()); conn.Close() })
	mock.ExpectQuery(`FROM users WHERE oidc_issuer = \$1 AND oidc_subject = \$2`).WillReturnRows(
		sqlmock.NewRows([]string{"id", "email", "password_hash", "name", "role", "oidc_subject", "oidc_issuer", "active", "created_at", "updated_at", "last_login_at"}).
			AddRow(uuid.New(), "member@example.test", "", "Member", "developer", "subject", "issuer", true, time.Now(), time.Now(), nil))
	mock.ExpectQuery(`FROM project_access`).WillReturnRows(
		sqlmock.NewRows([]string{"id", "user_id", "project_id", "environment_id", "role", "granted_by", "granted_at", "expires_at"}))
	manager := newSilentProvider(t, &db.Repositories{Users: db.NewUserRepository(conn), ProjectAccess: db.NewProjectAccessRepository(conn)})

	message := postedMessage(t, silentCallback(manager, url.Values{"state": {"st"}, "code": {"good"}}, "st"))
	assert.Equal(t, "silent-auth-result", message["type"])
	assert.Equal(t, true, message["success"])
	assert.NotEmpty(t, message["access_token"])
	assert.NotEmpty(t, message["refresh_token"])
	assert.Equal(t, "Bearer", message["token_type"])
	assert.Equal(t, "provider-access", message["idp_token"])
	for _, key := range []string{"expires_at", "idp_token_expires_at"} {
		assert.Greater(t, message[key], float64(time.Now().Unix()), key)
	}
	assert.Len(t, message, 8)
}

// newSilentProvider is an OIDC manager against a local sign-in service that
// accepts the code "good" and refuses any other.
func newSilentProvider(t *testing.T, repos *db.Repositories) *auth.OIDCManager {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	reply := func(w http.ResponseWriter, status int, body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{
			"issuer": server.URL, "authorization_endpoint": server.URL + "/authorize", "token_endpoint": server.URL + "/token",
			"jwks_uri": server.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		encode := base64.RawURLEncoding.EncodeToString
		reply(w, http.StatusOK, map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "kid": "test", "alg": "RS256", "use": "sig",
			"n": encode(key.N.Bytes()), "e": encode(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("code") != "good" {
			reply(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
			return
		}
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": server.URL, "aud": "test-client", "sub": "subject", "email": "member@example.test", "email_verified": true,
			"name": "Member", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		})
		token.Header["kid"] = "test"
		signed, err := token.SignedString(key)
		if err != nil {
			t.Error(err)
		}
		reply(w, http.StatusOK, map[string]any{"access_token": "provider-access", "token_type": "Bearer", "expires_in": 3600, "id_token": signed})
	})
	manager, err := auth.NewOIDCManager(context.Background(), server.URL, "test-client", "test-secret", server.URL+"/callback", repos, nil, time.Hour, 24*time.Hour)
	require.NoError(t, err)
	return manager
}
