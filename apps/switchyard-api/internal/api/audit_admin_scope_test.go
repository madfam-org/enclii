package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/audit"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/auth"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
)

// actorFilteringSource is an audit.Source that honours the actor filter the
// way the production sources do, so a response shows what a caller really gets.
type actorFilteringSource struct{ events []audit.AuditEvent }

func (actorFilteringSource) Name() string { return audit.SourceSwitchyard }

func (s actorFilteringSource) Fetch(_ context.Context, q audit.Query) ([]audit.AuditEvent, error) {
	var out []audit.AuditEvent
	for _, ev := range s.events {
		if q.Actor == "" || ev.Actor == q.Actor {
			out = append(out, ev)
		}
	}
	return out, nil
}

// scopedTokenValidator authenticates every API token as owner with scopes.
type scopedTokenValidator struct {
	owner  uuid.UUID
	scopes []string
}

func (v scopedTokenValidator) ValidateTokenForAuth(context.Context, string) (*db.APITokenInfo, error) {
	return &db.APITokenInfo{ID: uuid.New(), UserID: v.owner, Name: "fixture", Scopes: v.scopes}, nil
}

func (scopedTokenValidator) UpdateLastUsed(context.Context, uuid.UUID, string) error { return nil }

// TestAuditSurface_AdminViewFollowsThePlatformRank drives /v1/audit and
// /v1/audit/export through the real auth middleware, so the authorization reads
// exactly the context keys that middleware sets. The administrator view covers
// every team: only the platform rank opens it.
func TestAuditSurface_AdminViewFollowsThePlatformRank(t *testing.T) {
	gin.SetMode(gin.TestMode)

	caller, otherTeam := uuid.New(), uuid.New()
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	source := actorFilteringSource{events: []audit.AuditEvent{
		{Timestamp: now, Actor: caller.String(), Source: audit.SourceSwitchyard, Category: audit.CategoryDeploy, Action: "deploy", Outcome: audit.OutcomeSuccess},
		{Timestamp: now.Add(-time.Minute), Actor: otherTeam.String(), Source: audit.SourceSwitchyard, Category: audit.CategoryDeploy, Action: "deploy", Outcome: audit.OutcomeSuccess},
	}}
	ownRows := []string{caller.String()}
	allRows := []string{caller.String(), otherTeam.String()}

	granted, refused := true, false
	for _, tc := range []struct {
		name string
		role string
		// tokenScopes makes the caller use an API token instead of a session.
		tokenScopes []string
		// rank is users.is_platform_admin; nil means it must not be read.
		rank    *bool
		rankErr error
		admin   bool
	}{
		{name: "platform administrator", role: "admin", rank: &granted, admin: true},
		{name: "team administrator without the platform rank", role: "admin", rank: &refused},
		{name: "developer", role: "developer"},
		{name: "viewer", role: "viewer"},
		{name: "rank that cannot be read", role: "admin", rankErr: errors.New("database unavailable")},
		{name: "platform administrator's admin token", role: "admin", tokenScopes: []string{"admin"}, rank: &granted, admin: true},
		{name: "platform administrator's viewer token", role: "admin", tokenScopes: []string{"viewer"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// One database behind both the auth middleware and the handler.
			database, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = database.Close() }()
			repos := &db.Repositories{
				Users:       db.NewUserRepository(database),
				TenantScope: db.NewTenantScopeRepository(database),
			}
			h := &Handler{repos: repos, logger: testLogger(t)}
			manager, err := auth.NewJWTManager(15*time.Minute, time.Hour, repos, nil)
			require.NoError(t, err)

			credential := "enclii_fixture"
			if tc.tokenScopes != nil {
				manager.SetAPITokenValidator(scopedTokenValidator{owner: caller, scopes: tc.tokenScopes})
			} else {
				pair, err := manager.GenerateTokenPair(&auth.User{ID: caller, Email: "caller@example.org", Role: tc.role})
				require.NoError(t, err)
				credential = pair.AccessToken
			}

			h.SetAuditHandler(audit.NewHandler(
				audit.NewAggregator(logrus.New(), source),
				audit.NewGinAuthz(h.CallerIsPlatformAdmin),
				logrus.New(),
			))
			engine := gin.New()
			protected := engine.Group("/v1", manager.AuthMiddleware())
			protected.GET("/audit", h.AuditList)
			protected.GET("/audit/export", h.AuditExport)

			get := func(path string) *httptest.ResponseRecorder {
				t.Helper()
				mock.ExpectQuery(`FROM users WHERE id = \$1`).WithArgs(caller).
					WillReturnRows(sqlmock.NewRows([]string{
						"id", "email", "password_hash", "name", "role", "oidc_subject", "oidc_issuer",
						"active", "created_at", "updated_at", "last_login_at",
					}).AddRow(caller, "caller@example.org", "", "Caller", tc.role, nil, nil, true, now, now, nil))
				switch {
				case tc.rankErr != nil:
					mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(caller).WillReturnError(tc.rankErr)
				case tc.rank != nil:
					mock.ExpectQuery(`SELECT is_platform_admin FROM users WHERE id`).WithArgs(caller).
						WillReturnRows(sqlmock.NewRows([]string{"is_platform_admin"}).AddRow(*tc.rank))
				}
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.Header.Set("Authorization", "Bearer "+credential)
				w := httptest.NewRecorder()
				engine.ServeHTTP(w, req)
				assert.NoError(t, mock.ExpectationsWereMet())
				return w
			}

			wantList, wantOther := ownRows, ownRows
			if tc.admin {
				wantList, wantOther = allRows, []string{otherTeam.String()}
			}
			assert.ElementsMatch(t, wantList, listedActors(t, get("/v1/audit")))
			assert.ElementsMatch(t, wantOther, listedActors(t, get("/v1/audit?actor="+otherTeam.String())),
				"only the platform rank may choose whose rows to read")

			export := get("/v1/audit/export")
			if !tc.admin {
				assert.Equal(t, http.StatusForbidden, export.Code)
				assert.NotContains(t, export.Body.String(), otherTeam.String())
				return
			}
			require.Equal(t, http.StatusOK, export.Code)
			assert.ElementsMatch(t, allRows, exportedActors(t, export))
		})
	}
}

func listedActors(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Events []audit.AuditEvent `json:"events"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	actors := make([]string, 0, len(body.Events))
	for _, ev := range body.Events {
		actors = append(actors, ev.Actor)
	}
	return actors
}

func exportedActors(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	rows, err := csv.NewReader(w.Body).ReadAll()
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	require.Equal(t, "actor", rows[0][1])
	actors := make([]string, 0, len(rows)-1)
	for _, row := range rows[1:] {
		actors = append(actors, row[1])
	}
	return actors
}
