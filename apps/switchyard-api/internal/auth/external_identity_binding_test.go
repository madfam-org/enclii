package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// issuerAnswers stands in for the issuer's userinfo answer.
func issuerAnswers(verified bool, err error) func(context.Context, string, *ExternalClaims) (bool, error) {
	return func(context.Context, string, *ExternalClaims) (bool, error) { return verified, err }
}

// accountRow is a users row with the identity columns a case needs. A nil
// subject or issuer is stored as NULL.
func accountRow(id uuid.UUID, subject, issuer any) *sqlmock.Rows {
	return sqlmock.NewRows(externalUserColumns).AddRow(id, "operator@example.org", "", "Fixture", "developer", subject, issuer, true, time.Now(), time.Now(), nil)
}

// A validated bearer token whose identity is not linked yet reaches an
// existing account only when the account was recorded for that subject, or
// has no identity and the issuer confirms the email. The email claim alone
// never ties a token to an account.
func TestOIDCExternalTiesAnExistingAccountBySubjectNotByEmail(t *testing.T) {
	const subject = "token-subject"
	for _, tc := range []struct {
		name          string
		subject       any // what the account row holds
		issuer        any
		issuerAnswer  func(context.Context, string, *ExternalClaims) (bool, error)
		wantLinked    bool
		wantIssuerAsk bool
	}{
		{"belongs to another subject at the same issuer", "someone-else", fixtureIssuer, issuerAnswers(true, nil), false, false},
		{"recorded for another subject, issuer not known yet", "someone-else", nil, issuerAnswers(true, nil), false, false},
		{"belongs to an identity at another issuer", subject, "https://other-issuer.example.org", issuerAnswers(true, nil), false, false},
		{"recorded for this subject at sign-up", subject, nil, issuerAnswers(false, nil), true, false},
		{"no identity, issuer confirms the email", nil, nil, issuerAnswers(true, nil), true, true},
		{"no identity, issuer does not confirm the email", nil, nil, issuerAnswers(false, nil), false, true},
		{"no identity, issuer cannot be asked", nil, nil, issuerAnswers(false, errors.New("userinfo unavailable")), false, true},
		{"no identity, no way to ask the issuer", nil, nil, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, middleware, mock := externalIdentityFixture(t, "oidc")
			asked := 0
			if tc.issuerAnswer != nil {
				middleware.(*OIDCManager).emailVerifiedByIssuer = func(ctx context.Context, raw string, claims *ExternalClaims) (bool, error) {
					asked++
					require.NotEmpty(t, raw, "the issuer is asked with the presented token")
					require.Equal(t, subject, claims.Subject)
					return tc.issuerAnswer(ctx, raw, claims)
				}
			}
			localID := uuid.New()
			token := signedExternalIdentity(t, manager, subject)
			mock.ExpectQuery(identityQuery).WithArgs(fixtureIssuer, subject).WillReturnError(sql.ErrNoRows)
			mock.ExpectQuery(`FROM users WHERE email`).WithArgs("operator@example.org").WillReturnRows(accountRow(localID, tc.subject, tc.issuer))
			// The link is available to the code in every case, so a refusal has
			// to be a decision and cannot be a write the mock turned down. It
			// writes this token's subject and issuer, nothing else's.
			mock.ExpectExec(`UPDATE users`).WithArgs("operator@example.org", "", "Fixture", "developer", subject, fixtureIssuer, true, sqlmock.AnyArg(), sqlmock.AnyArg(), localID).WillReturnResult(sqlmock.NewResult(0, 1))
			expectExternalProjects(mock, localID)
			reached := false
			response := identityRequest(middleware, token, func(c *gin.Context) {
				reached = true
				require.Equal(t, localID.String(), c.GetString("user_id"))
				c.Status(http.StatusNoContent)
			})
			if tc.wantLinked {
				require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
				require.NoError(t, mock.ExpectationsWereMet())
			} else {
				require.Equal(t, http.StatusUnauthorized, response.Code, response.Body.String())
				require.False(t, reached, "a refused identity must not reach the handler, and must not be given the account's role")
				require.ErrorContains(t, mock.ExpectationsWereMet(), "UPDATE users", "the account must not have been written")
			}
			wantAsked := 0
			if tc.wantIssuerAsk {
				wantAsked = 1
			}
			require.Equal(t, wantAsked, asked)
		})
	}
}

// First use creates an account only for an email the issuer confirms.
func TestOIDCExternalFirstUseNeedsTheIssuerToConfirmTheEmail(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer func(context.Context, string, *ExternalClaims) (bool, error)
	}{
		{"issuer does not confirm", issuerAnswers(false, nil)},
		{"issuer cannot be asked", issuerAnswers(false, errors.New("userinfo unavailable"))},
		{"no way to ask the issuer", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, middleware, mock := externalIdentityFixture(t, "oidc")
			middleware.(*OIDCManager).emailVerifiedByIssuer = tc.answer
			subject := "new-provider-subject"
			token := signedExternalIdentity(t, manager, subject)
			mock.ExpectQuery(identityQuery).WithArgs(fixtureIssuer, subject).WillReturnError(sql.ErrNoRows)
			mock.ExpectQuery(`FROM users WHERE email`).WithArgs("operator@example.org").WillReturnError(sql.ErrNoRows)
			// The insert is available: provisioning has to be declined, not failed.
			mock.ExpectExec(`INSERT INTO users`).WithArgs(sqlmock.AnyArg(), "operator@example.org", "", "", "developer", subject, fixtureIssuer, true, sqlmock.AnyArg(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
			expectExternalProjects(mock, sqlmock.AnyArg())
			response := identityRequest(middleware, token, func(c *gin.Context) {
				t.Fatal("an unconfirmed email must not be provisioned, least of all one the admin mapping names")
			})
			require.Equal(t, http.StatusUnauthorized, response.Code, response.Body.String())
			require.ErrorContains(t, mock.ExpectationsWereMet(), "INSERT INTO users", "no account must have been created")
		})
	}
}

// A token with no email names no candidate account and provisions nothing.
func TestOIDCExternalWithoutEmailIsRefused(t *testing.T) {
	_, middleware, mock := externalIdentityFixture(t, "oidc")
	middleware.(*OIDCManager).emailVerifiedByIssuer = issuerAnswers(true, nil)
	subject := "subject-without-email"
	mock.ExpectQuery(identityQuery).WithArgs(fixtureIssuer, subject).WillReturnError(sql.ErrNoRows)
	// Both are available; neither may be used.
	mock.ExpectQuery(`FROM users WHERE email`).WithArgs("").WillReturnError(sql.ErrNoRows)
	mock.ExpectExec(`INSERT INTO users`).WillReturnResult(sqlmock.NewResult(0, 1))
	user, created, err := middleware.(*OIDCManager).getOrCreateUserFromExternalTokenWithStatus(context.Background(), "raw-token",
		&ExternalClaims{RegisteredClaims: jwt.RegisteredClaims{Subject: subject, Issuer: fixtureIssuer}})
	require.Nil(t, user)
	require.False(t, created)
	require.ErrorIs(t, err, errExternalIdentityUnavailable)
	require.ErrorContains(t, mock.ExpectationsWereMet(), "FROM users WHERE email", "an empty email must not even be looked up")
}

// The real question to the issuer: the answer counts only when it is about the
// token's own subject and email, and says the email is verified.
func TestAskIssuerForVerifiedEmail(t *testing.T) {
	const subject = "token-subject"
	claims := &ExternalClaims{Email: "Operator@example.org", RegisteredClaims: jwt.RegisteredClaims{Subject: subject}}
	for _, tc := range []struct {
		name     string
		status   int
		body     map[string]any
		want     bool
		wantErr  bool
		issuer   string // overrides the token's issuer when set
		noServer bool
	}{
		{"verified, same subject and email", http.StatusOK, map[string]any{"sub": subject, "email": "operator@example.org", "email_verified": true}, true, false, "", false},
		{"not verified", http.StatusOK, map[string]any{"sub": subject, "email": "operator@example.org", "email_verified": false}, false, false, "", false},
		{"verification not stated", http.StatusOK, map[string]any{"sub": subject}, false, false, "", false},
		{"another subject", http.StatusOK, map[string]any{"sub": "someone-else", "email": "operator@example.org", "email_verified": true}, false, false, "", false},
		{"another email", http.StatusOK, map[string]any{"sub": subject, "email": "other@example.org", "email_verified": true}, false, false, "", false},
		{"issuer refuses the token", http.StatusUnauthorized, map[string]any{"detail": "invalid_token"}, false, true, "", false},
		{"token from another issuer", http.StatusOK, map[string]any{"sub": subject, "email": "operator@example.org", "email_verified": true}, false, true, "https://other-issuer.example.org", false},
		{"no provider", http.StatusOK, nil, false, true, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked := 0
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/.well-known/openid-configuration" {
					_ = json.NewEncoder(w).Encode(map[string]any{
						"issuer": server.URL, "authorization_endpoint": server.URL + "/authorize", "token_endpoint": server.URL + "/token",
						"jwks_uri": server.URL + "/jwks", "userinfo_endpoint": server.URL + "/userinfo",
						"id_token_signing_alg_values_supported": []string{"RS256"},
					})
					return
				}
				asked++
				require.Equal(t, "/userinfo", r.URL.Path)
				require.Equal(t, "Bearer presented-token", r.Header.Get("Authorization"))
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(tc.body)
			}))
			defer server.Close()
			o := &OIDCManager{issuer: server.URL}
			if !tc.noServer {
				provider, err := oidc.NewProvider(context.Background(), server.URL)
				require.NoError(t, err)
				o.provider = provider
			}
			asking := *claims
			asking.Issuer = server.URL
			if tc.issuer != "" {
				asking.Issuer = tc.issuer
			}
			got, err := o.askIssuerForVerifiedEmail(context.Background(), "presented-token", &asking)
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantErr, err != nil, "%v", err)
			if tc.noServer || tc.issuer != "" {
				require.Zero(t, asked, "a token the provider did not issue is never sent to it")
			} else {
				require.Equal(t, 1, asked)
			}
		})
	}
}
