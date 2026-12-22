package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/stretchr/testify/require"
)

// memoryRevoker remembers which sessions were revoked, as the cache does.
type memoryRevoker struct{ revoked map[string]bool }

func (m *memoryRevoker) RevokeSession(_ context.Context, sessionID string, _ time.Duration) error {
	m.revoked[sessionID] = true
	return nil
}

func (m *memoryRevoker) IsSessionRevoked(_ context.Context, sessionID string) (bool, error) {
	return m.revoked[sessionID], nil
}

// refreshFixture is a manager over a mock database that the test inspects
// itself. In every refusal below the account lookup is made available, so the
// refresh would succeed unless the token is turned down first: a refusal has
// to come from the rule, not from a lookup the mock rejects.
func refreshFixture(t *testing.T) (*JWTManager, sqlmock.Sqlmock) {
	t.Helper()
	conn, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return &JWTManager{privateKey: key, publicKey: &key.PublicKey, tokenDuration: time.Hour, refreshDuration: 24 * time.Hour,
		repos: &db.Repositories{Users: db.NewUserRepository(conn), ProjectAccess: db.NewProjectAccessRepository(conn)}}, mock
}

func expectActiveAccount(mock sqlmock.Sqlmock, id uuid.UUID) {
	mock.ExpectQuery(`FROM users WHERE id = \$1`).WithArgs(id).WillReturnRows(accountRows(id, true))
}

// requireRefusedAsRevoked asserts the refresh was turned down because its
// session is revoked, before any account lookup.
func requireRefusedAsRevoked(t *testing.T, mock sqlmock.Sqlmock, pair *TokenPair, err error) {
	t.Helper()
	require.ErrorContains(t, err, "session has been revoked")
	require.Nil(t, pair)
	require.ErrorContains(t, mock.ExpectationsWereMet(), "FROM users WHERE id", "a revoked refresh token must be refused before the account is looked up")
}

// Logout revokes the session. The session's refresh token must end with it.
func TestRefreshTokenEndsAtLogout(t *testing.T) {
	manager, mock := refreshFixture(t)
	manager.cache = &memoryRevoker{revoked: map[string]bool{}}
	user := &User{ID: uuid.New(), Email: "member@example.test", Role: "developer"}
	pair, err := manager.GenerateTokenPair(user)
	require.NoError(t, err)

	require.NoError(t, manager.RevokeSessionFromToken(context.Background(), pair.AccessToken))

	expectActiveAccount(mock, user.ID)
	refreshed, err := manager.RefreshToken(pair.RefreshToken)
	requireRefusedAsRevoked(t, mock, refreshed, err)
}

// A refresh token works once. Using it revokes its session, so the same token
// is refused afterwards, while the token it produced carries on.
func TestRefreshTokenWorksOnce(t *testing.T) {
	manager, mock := refreshFixture(t)
	manager.cache = &memoryRevoker{revoked: map[string]bool{}}
	user := &User{ID: uuid.New(), Email: "member@example.test", Role: "developer"}
	pair, err := manager.GenerateTokenPair(user)
	require.NoError(t, err)

	expectActiveAccount(mock, user.ID)
	second, err := manager.RefreshToken(pair.RefreshToken)
	require.NoError(t, err)
	require.NotEmpty(t, second.RefreshToken)
	require.NoError(t, mock.ExpectationsWereMet())

	// The token the first refresh produced carries on.
	expectActiveAccount(mock, user.ID)
	third, err := manager.RefreshToken(second.RefreshToken)
	require.NoError(t, err)
	require.NotEmpty(t, third.AccessToken)
	require.NoError(t, mock.ExpectationsWereMet())

	// The first token, used again, is refused.
	expectActiveAccount(mock, user.ID)
	replayed, err := manager.RefreshToken(pair.RefreshToken)
	requireRefusedAsRevoked(t, mock, replayed, err)
}

// Refresh follows the cache's own decision when the cache cannot be read, as
// access-token validation does.
func TestRefreshPreservesCacheDecision(t *testing.T) {
	for _, tc := range []struct {
		name    string
		revoked bool
		err     error
	}{
		{"allowed", false, nil},
		{"revoked", true, nil},
		{"fail closed", true, errors.New("cache unavailable")},
		{"explicit fail open", false, errors.New("cache unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, mock := refreshFixture(t)
			user := &User{ID: uuid.New(), Email: "member@example.test", Role: "developer"}
			pair, err := manager.GenerateTokenPair(user)
			require.NoError(t, err)
			manager.cache = &decisionRevoker{revoked: tc.revoked, err: tc.err}
			expectActiveAccount(mock, user.ID)
			refreshed, err := manager.RefreshToken(pair.RefreshToken)
			if tc.revoked {
				requireRefusedAsRevoked(t, mock, refreshed, err)
				return
			}
			require.NoError(t, err)
			require.NotEmpty(t, refreshed.AccessToken)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// Without a revocation cache there is nothing to consult, and refresh works
// as it did.
func TestRefreshWithoutARevocationCache(t *testing.T) {
	manager, mock := refreshFixture(t)
	user := &User{ID: uuid.New(), Email: "member@example.test", Role: "developer"}
	pair, err := manager.GenerateTokenPair(user)
	require.NoError(t, err)
	expectActiveAccount(mock, user.ID)
	refreshed, err := manager.RefreshToken(pair.RefreshToken)
	require.NoError(t, err)
	require.NotEmpty(t, refreshed.AccessToken)
	require.NoError(t, mock.ExpectationsWereMet())
}
