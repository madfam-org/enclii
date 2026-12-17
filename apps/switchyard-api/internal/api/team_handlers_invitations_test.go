package api

// The dashboard's Accept and Decline buttons send the invitation's ID, which
// is all GET /v1/invitations gives the invitee. The routes looked the path
// segment up as the secret token only, so every click answered "Invitation
// not found or expired". These tests drive both routes over sqlmock with an
// ID and with a token.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	invitationTestUserColumns = []string{
		"id", "email", "password_hash", "name", "role", "oidc_subject", "oidc_issuer",
		"active", "created_at", "updated_at", "last_login_at",
	}
	invitationTestColumns = []string{
		"id", "team_id", "email", "role", "invited_by", "token", "status", "expires_at",
		"accepted_at", "declined_at", "created_at", "updated_at",
	}
	invitationTestTeamColumns = []string{
		"id", "name", "slug", "description", "avatar_url", "billing_email", "owner_id",
		"settings", "created_at", "updated_at",
	}
)

type invitationFixture struct {
	id, teamID, userID, inviterID uuid.UUID
	token                         string
	invitedEmail                  string
	callerEmail                   string
	status                        string
	expiresAt                     time.Time
}

func newInvitationFixture() invitationFixture {
	return invitationFixture{
		id: uuid.New(), teamID: uuid.New(), userID: uuid.New(), inviterID: uuid.New(),
		token:        strings.Repeat("ab", 32), // 64 hex characters, like generateToken
		invitedEmail: "invitee@example.test",
		callerEmail:  "Invitee@Example.test", // the match ignores case
		status:       "pending",
		expiresAt:    time.Now().Add(24 * time.Hour),
	}
}

func (f invitationFixture) expectCaller(mock sqlmock.Sqlmock) {
	now := time.Now()
	mock.ExpectQuery(`FROM users WHERE id = \$1`).
		WithArgs(f.userID).
		WillReturnRows(sqlmock.NewRows(invitationTestUserColumns).AddRow(
			f.userID, f.callerEmail, "", "Invitee", "developer", nil, nil, true, now, now, nil,
		))
}

func (f invitationFixture) row() *sqlmock.Rows {
	now := time.Now()
	return sqlmock.NewRows(invitationTestColumns).AddRow(
		f.id, f.teamID, f.invitedEmail, "member", f.inviterID, f.token, f.status, f.expiresAt,
		nil, nil, now, now,
	)
}

func (f invitationFixture) expectLookupByID(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`FROM team_invitations WHERE id = \$1`).WithArgs(f.id).WillReturnRows(f.row())
}

func (f invitationFixture) expectLookupByToken(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`FROM team_invitations WHERE token = \$1`).WithArgs(f.token).WillReturnRows(f.row())
}

func (f invitationFixture) expectJoin(mock sqlmock.Sqlmock) {
	now := time.Now()
	mock.ExpectExec(`INSERT INTO team_members`).
		WithArgs(sqlmock.AnyArg(), f.teamID, f.userID, "member", f.inviterID, sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE team_invitations SET status = 'accepted'`).
		WithArgs(sqlmock.AnyArg(), f.id).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`FROM teams WHERE id = \$1`).
		WithArgs(f.teamID).
		WillReturnRows(sqlmock.NewRows(invitationTestTeamColumns).AddRow(
			f.teamID, "Infra", "infra", nil, nil, nil, nil, []byte(`{}`), now, now,
		))
}

func (f invitationFixture) expectDecline(mock sqlmock.Sqlmock) {
	mock.ExpectExec(`UPDATE team_invitations SET status = 'declined'`).
		WithArgs(sqlmock.AnyArg(), f.id).
		WillReturnResult(sqlmock.NewResult(0, 1))
}

// postInvitation calls POST /v1/invitations/<ref>/<action> as the fixture's
// user and returns the response.
func postInvitation(t *testing.T, h *Handler, userID uuid.UUID, ref, action string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	_, engine := gin.CreateTestContext(w)
	engine.Use(func(c *gin.Context) { c.Set("user_id", userID); c.Next() })
	engine.POST("/v1/invitations/:token/accept", h.AcceptInvitation)
	engine.POST("/v1/invitations/:token/decline", h.DeclineInvitation)
	req, err := http.NewRequest(http.MethodPost, "/v1/invitations/"+ref+"/"+action, strings.NewReader(`{}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(w, req)
	return w
}

func TestAcceptInvitation_ByIDJoinsTheTeam(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()
	f := newInvitationFixture()
	f.expectCaller(mock)
	f.expectLookupByID(mock)
	f.expectJoin(mock)

	w := postInvitation(t, h, f.userID, f.id.String(), "accept")

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"team_slug":"infra"`)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestAcceptInvitation_ByTokenStillJoinsTheTeam(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()
	f := newInvitationFixture()
	f.expectCaller(mock)
	f.expectLookupByToken(mock)
	f.expectJoin(mock)

	w := postInvitation(t, h, f.userID, f.token, "accept")

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestDeclineInvitation_ByID(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()
	f := newInvitationFixture()
	f.expectCaller(mock)
	f.expectLookupByID(mock)
	f.expectDecline(mock)

	w := postInvitation(t, h, f.userID, f.id.String(), "decline")

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NoError(t, mock.ExpectationsWereMet())
}

// An ID is not a secret: team admins see it. Someone else's invitation looked
// up by ID answers exactly like a missing one, and nothing is written.
func TestAcceptInvitation_ByIDForAnotherEmailIsNotFound(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()
	f := newInvitationFixture()
	f.callerEmail = "someone-else@example.test"
	f.expectCaller(mock)
	f.expectLookupByID(mock)

	w := postInvitation(t, h, f.userID, f.id.String(), "accept")

	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	assert.NoError(t, mock.ExpectationsWereMet())
}

// The token path keeps its existing answer for the wrong account.
func TestAcceptInvitation_ByTokenForAnotherEmailIsForbidden(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()
	f := newInvitationFixture()
	f.callerEmail = "someone-else@example.test"
	f.expectCaller(mock)
	f.expectLookupByToken(mock)

	w := postInvitation(t, h, f.userID, f.token, "accept")

	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.NoError(t, mock.ExpectationsWereMet())
}

// Neither lookup filters on expires_at, so the handler has to: an expired
// pending invitation used to be accepted.
func TestInvitation_ExpiredIsNotFound(t *testing.T) {
	for _, action := range []string{"accept", "decline"} {
		for _, byID := range []bool{true, false} {
			h, mock, cleanup := newSQLMockHandler(t)
			f := newInvitationFixture()
			f.expiresAt = time.Now().Add(-time.Minute)
			f.expectCaller(mock)
			ref := f.token
			if byID {
				ref = f.id.String()
				f.expectLookupByID(mock)
			} else {
				f.expectLookupByToken(mock)
			}

			w := postInvitation(t, h, f.userID, ref, action)

			assert.Equal(t, http.StatusNotFound, w.Code, "%s byID=%v: %s", action, byID, w.Body.String())
			assert.NoError(t, mock.ExpectationsWereMet())
			cleanup()
		}
	}
}

func TestAcceptInvitation_NoLongerPending(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()
	f := newInvitationFixture()
	f.status = "accepted"
	f.expectCaller(mock)
	f.expectLookupByID(mock)

	w := postInvitation(t, h, f.userID, f.id.String(), "accept")

	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestAcceptInvitation_UnknownIDIsNotFound(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()
	f := newInvitationFixture()
	f.expectCaller(mock)
	mock.ExpectQuery(`FROM team_invitations WHERE id = \$1`).WithArgs(f.id).
		WillReturnRows(sqlmock.NewRows(invitationTestColumns))

	w := postInvitation(t, h, f.userID, f.id.String(), "accept")

	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	assert.NoError(t, mock.ExpectationsWereMet())
}
