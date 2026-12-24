package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/config"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
)

func pushReceiptRow(ref string, arrived time.Time) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"repo_full_name", "last_ref", "last_push_at"}).AddRow(statusTestRepo, ref, arrived)
}

// receiptHandler is a Handler whose only database is the receipt store.
func receiptHandler(t *testing.T) (*Handler, sqlmock.Sqlmock) {
	t.Helper()
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { database.Close() })
	return &Handler{
		config: newTestConfig(),
		logger: newNopLogger(),
		repos:  &db.Repositories{GitHubPushes: db.NewGitHubPushReceiptRepository(database)},
	}, mock
}

// A push proves delivery whatever Enclii goes on to do with it, and a receipt
// that cannot be written must not cost GitHub its answer.
func TestVerifiedPushLeavesAReceipt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name  string
		body  []byte
		ref   string
		write error
	}{
		{"feature branch", newTestPushEvent("Example-Org/Acme", testSHA(), "feature/x"), "refs/heads/feature/x", nil},
		{"deleted branch", newTestDeleteEvent("Example-Org/Acme", "main"), "refs/heads/main", nil},
		{"receipt cannot be written", newTestPushEvent("Example-Org/Acme", testSHA(), "feature/x"), "refs/heads/feature/x", errors.New("connection refused")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, mock := receiptHandler(t)
			insert := mock.ExpectExec(`INSERT INTO github_push_receipts`).WithArgs("example-org/acme", tc.ref)
			if tc.write != nil {
				insert.WillReturnError(tc.write)
			} else {
				insert.WillReturnResult(sqlmock.NewResult(0, 1))
			}
			engine := gin.New()
			engine.POST("/v1/webhooks/github", h.GitHubWebhook)

			response := sendWebhook(engine, "push", tc.body, testWebhookSecret)

			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// A webhook that signs with another key is refused, so it is not evidence that
// pushes reach Enclii. The write is offered and must stay unused.
func TestRefusedPushLeavesNoReceipt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, mock := receiptHandler(t)
	mock.ExpectExec(`INSERT INTO github_push_receipts`).WillReturnResult(sqlmock.NewResult(0, 1))
	engine := gin.New()
	engine.POST("/v1/webhooks/github", h.GitHubWebhook)

	response := sendWebhook(engine, "push", newTestPushEvent(testRepoFullName, testSHA(), "main"), "another-key")

	require.Equal(t, http.StatusUnauthorized, response.Code)
	require.Error(t, mock.ExpectationsWereMet(), "a refused delivery was recorded")
}

func TestCheckGitHubPushDelivery(t *testing.T) {
	arrived := time.Date(2026, 12, 23, 7, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		answer   func(*sqlmock.ExpectedQuery)
		status   string
		contains []string
	}{
		{"a push has arrived", func(q *sqlmock.ExpectedQuery) { q.WillReturnRows(pushReceiptRow("refs/heads/main", arrived)) },
			"ok", []string{"2026-12-23T07:00:00Z", "refs/heads/main"}},
		{"none has", func(q *sqlmock.ExpectedQuery) { q.WillReturnError(sql.ErrNoRows) },
			"warning", []string{"no push from " + statusTestRepo, githubWebhookURL, githubWebhookGuide}},
		{"the store cannot answer", func(q *sqlmock.ExpectedQuery) { q.WillReturnError(errors.New("connection refused")) },
			"warning", []string{"could not check", "connection refused"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, mock := receiptHandler(t)
			tc.answer(mock.ExpectQuery(`FROM github_push_receipts`).WithArgs(statusTestRepo))

			var steps []stepResult
			detail := h.checkGitHubPushDelivery(context.Background(), &steps, statusTestRepo)

			require.Len(t, steps, 1)
			require.Equal(t, githubPushDeliveryStep, steps[0].Name)
			require.Equal(t, tc.status, steps[0].Status)
			require.Equal(t, detail, steps[0].Detail)
			for _, want := range tc.contains {
				require.Contains(t, detail, want)
			}
			require.Equal(t, "completed", computeOnboardStatus(steps), "a missing webhook is reported, not failed")
		})
	}
}

type onboardingAnswer struct {
	Status      string `json:"status"`
	StepResults []struct {
		Name, Status, Detail string
	} `json:"step_results"`
	NextSteps []string `json:"next_steps"`
}

func (a onboardingAnswer) step(name string) (status, detail string) {
	for _, s := range a.StepResults {
		if s.Name == name {
			return s.Status, s.Detail
		}
	}
	return "", ""
}

// Both ways in must say it: `onboard` for a new repository, `onboard ensure`
// for one registered already. The rest of the run is stubbed to the minimum, so
// ArgoCD registration fails here; only the push-delivery step is under test.
func TestOnboardingReportsWhetherPushesReachEnclii(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name       string
		registered bool
		receipt    bool
		want       string
	}{
		{"onboard, no push has arrived", false, false, "warning"},
		{"onboard, a push has arrived", false, true, "ok"},
		{"ensure, no push has arrived", true, false, "warning"},
		{"ensure, a push has arrived", true, true, "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer database.Close()
			mock.MatchExpectationsInOrder(false)
			projectID, now := uuid.New(), time.Now()

			registration := mock.ExpectQuery(`FROM onboarding_registrations WHERE repo_full_name`)
			if tc.registered {
				registration.WillReturnRows(statusOnboardingRow(projectID, `{"namespace":"acme"}`))
				mock.ExpectExec(`UPDATE onboarding_registrations`).WillReturnResult(sqlmock.NewResult(0, 1))
			} else {
				registration.WillReturnError(sql.ErrNoRows)
				mock.ExpectExec(`INSERT INTO onboarding_registrations`).WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectQuery(`FROM projects WHERE slug`).WillReturnRows(
				sqlmock.NewRows([]string{"id", "name", "slug", "ci_runner_mode", "created_at", "updated_at"}).AddRow(projectID, "acme", "acme", "", now, now))
			receipt := mock.ExpectQuery(`FROM github_push_receipts`).WithArgs(statusTestRepo)
			if tc.receipt {
				receipt.WillReturnRows(pushReceiptRow("refs/heads/main", now))
			} else {
				receipt.WillReturnError(sql.ErrNoRows)
			}

			cluster := ensureTestCluster(t)
			serveManifest(t, func() (int, string, error) { return http.StatusNotFound, "", nil })
			h := &Handler{
				logger: newNopLogger(),
				config: &config.Config{},
				repos: &db.Repositories{
					Onboardings:  db.NewOnboardingRepository(database),
					Projects:     db.NewProjectRepository(database),
					GitHubPushes: db.NewGitHubPushReceiptRepository(database),
				},
				k8sClient: cluster,
			}
			router := gin.New()
			router.POST("/onboard", h.OnboardRepo)
			router.POST("/ensure", h.EnsureOnboarding)
			path := map[bool]string{false: "/onboard", true: "/ensure"}[tc.registered]
			request := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(`{"repo_full_name":"`+statusTestRepo+`","project_name":"acme"}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			var answer onboardingAnswer
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &answer), response.Body.String())
			status, detail := answer.step(githubPushDeliveryStep)
			require.Equal(t, tc.want, status, response.Body.String())
			require.NotEmpty(t, detail)
			if !tc.registered {
				require.Contains(t, answer.NextSteps, "2. "+detail)
			}
		})
	}
}
