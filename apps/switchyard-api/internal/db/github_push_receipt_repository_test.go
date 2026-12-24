package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

// GitHub matches repository names case-insensitively, so a receipt and the
// question about it must meet whatever case each was written in.
func TestGitHubPushReceiptsIgnoreTheCaseOfTheRepositoryName(t *testing.T) {
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer database.Close()
	receipts := NewGitHubPushReceiptRepository(database)
	arrived := time.Date(2026, 12, 23, 7, 0, 0, 0, time.UTC)

	mock.ExpectExec(`INSERT INTO github_push_receipts .* ON CONFLICT \(repo_full_name\) DO UPDATE`).
		WithArgs("example-org/acme", "refs/heads/main").
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, receipts.Record(context.Background(), "Example-Org/Acme", "refs/heads/main"))

	mock.ExpectQuery(`FROM github_push_receipts WHERE repo_full_name = \$1`).
		WithArgs("example-org/acme").
		WillReturnRows(sqlmock.NewRows([]string{"repo_full_name", "last_ref", "last_push_at"}).
			AddRow("example-org/acme", "refs/heads/main", arrived))
	receipt, err := receipts.Get(context.Background(), "example-org/ACME")
	require.NoError(t, err)
	require.Equal(t, &GitHubPushReceipt{RepoFullName: "example-org/acme", LastRef: "refs/heads/main", LastPushAt: arrived}, receipt)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGitHubPushReceiptGetTellsAbsentFromUnreadable(t *testing.T) {
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer database.Close()
	receipts := NewGitHubPushReceiptRepository(database)

	mock.ExpectQuery(`FROM github_push_receipts`).WillReturnError(sql.ErrNoRows)
	_, err = receipts.Get(context.Background(), "example-org/acme")
	require.ErrorIs(t, err, sql.ErrNoRows)

	unreachable := errors.New("connection refused")
	mock.ExpectQuery(`FROM github_push_receipts`).WillReturnError(unreachable)
	_, err = receipts.Get(context.Background(), "example-org/acme")
	require.ErrorIs(t, err, unreachable)
	require.NotErrorIs(t, err, sql.ErrNoRows)
}
