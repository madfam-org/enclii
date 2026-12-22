package auth

import (
	"context"
	"crypto"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// The sign-in callback proves a verified email, and still does not hand over
// an account that belongs to another identity.
func TestOIDCCallbackDoesNotRetieAnAccountByEmail(t *testing.T) {
	const issuer = "https://issuer.example.test"
	for _, tc := range []struct {
		name       string
		subject    any
		issuer     any
		wantLinked bool
	}{
		{"belongs to another subject", "someone-else", issuer, false},
		{"recorded for another subject, issuer not known yet", "someone-else", nil, false},
		{"belongs to an identity at another issuer", "provider-subject", "https://other-issuer.example.test", false},
		{"recorded for this subject at sign-up", "provider-subject", nil, true},
		{"no identity yet", nil, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, mock, conn := accountTestManagerDB(t)
			writes := &callbackWriteRecorder{DBTX: conn}
			manager.repos.Users = db.NewUserRepository(writes)
			id := uuid.New()
			raw, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": issuer, "aud": "test-client", "sub": "provider-subject", "email": "member@example.test", "email_verified": true, "name": "Member", "exp": time.Now().Add(time.Hour).Unix()}).SignedString(manager.privateKey)
			require.NoError(t, err)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "provider-access", "token_type": "Bearer", "id_token": raw})
			}))
			defer server.Close()
			o := &OIDCManager{repos: manager.repos, jwtManager: manager,
				verifier:     oidc.NewVerifier(issuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{manager.publicKey}}, &oidc.Config{ClientID: "test-client"}),
				oauth2Config: &oauth2.Config{ClientID: "test-client", Endpoint: oauth2.Endpoint{TokenURL: server.URL, AuthStyle: oauth2.AuthStyleInParams}}}
			mock.ExpectQuery(`FROM users WHERE oidc_issuer = \$1 AND oidc_subject = \$2`).WithArgs(issuer, "provider-subject").WillReturnError(sql.ErrNoRows)
			mock.ExpectQuery(`FROM users WHERE email = \$1`).WithArgs("member@example.test").WillReturnRows(
				sqlmock.NewRows(externalUserColumns).AddRow(id, "member@example.test", "", "Member", "developer", tc.subject, tc.issuer, true, time.Now(), time.Now(), nil))
			if tc.wantLinked {
				mock.ExpectExec(`UPDATE users`).WithArgs("member@example.test", "", "Member", "developer", "provider-subject", issuer, true, sqlmock.AnyArg(), sqlmock.AnyArg(), id).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectQuery(`FROM project_access`).WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "project_id", "environment_id", "role", "granted_by", "granted_at", "expires_at"}))
			}
			pair, err := o.HandleCallback(context.Background(), "test-code")
			if !tc.wantLinked {
				require.Error(t, err)
				require.Nil(t, pair)
				require.Zero(t, writes.count, "a refused callback must not link or provision a user")
				return
			}
			require.NoError(t, err)
			claims, err := manager.ValidateToken(pair.AccessToken)
			require.NoError(t, err)
			require.Equal(t, id, claims.UserID)
		})
	}
}
