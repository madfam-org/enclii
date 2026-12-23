//go:build integration

package db

// The receipt queries against a real Postgres: sqlmock proves the SQL text, not
// that a second push updates the row instead of adding one.
//
// Run with:
//
//	TEST_DATABASE_URL=postgres://... go test -tags integration -run GitHubPushReceipts ./internal/db/...

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestGitHubPushReceiptsOnPostgres(t *testing.T) {
	conn, _ := freshDatabase(t)
	if err := migrateTo(t, conn, 54); err != nil {
		t.Fatalf("migrate to 054: %v", err)
	}
	ctx := context.Background()
	receipts := NewGitHubPushReceiptRepository(conn)

	if _, err := receipts.Get(ctx, "example-org/acme"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("no push yet: got %v, want sql.ErrNoRows", err)
	}

	if err := receipts.Record(ctx, "Example-Org/Acme", "refs/heads/feature"); err != nil {
		t.Fatalf("first push: %v", err)
	}
	mustExec(t, conn, `UPDATE github_push_receipts SET last_push_at = NOW() - INTERVAL '1 day'`)
	if err := receipts.Record(ctx, "example-org/acme", "refs/heads/main"); err != nil {
		t.Fatalf("second push: %v", err)
	}

	got, err := receipts.Get(ctx, "example-org/ACME")
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if got.LastRef != "refs/heads/main" || time.Since(got.LastPushAt) > time.Hour {
		t.Fatalf("the second push did not replace the first: %+v", got)
	}
	var rows int
	if err := conn.QueryRow(`SELECT count(*) FROM github_push_receipts`).Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 1 {
		t.Fatalf("got %d rows for one repository, want 1", rows)
	}

	if err := migrateTo(t, conn, 53); err != nil {
		t.Fatalf("migrate back to 053: %v", err)
	}
}
