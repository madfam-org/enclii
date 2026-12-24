package db

import (
	"context"
	"strings"
	"time"
)

// GitHubPushReceipt is the last push GitHub delivered for one repository.
type GitHubPushReceipt struct {
	RepoFullName string
	LastRef      string
	LastPushAt   time.Time
}

// GitHubPushReceiptRepository keeps one receipt per repository. See migration
// 054 for why Enclii has to remember this itself.
type GitHubPushReceiptRepository struct {
	db DBTX
}

func NewGitHubPushReceiptRepository(db DBTX) *GitHubPushReceiptRepository {
	return &GitHubPushReceiptRepository{db: db}
}

// Record notes that a push for repoFullName arrived now. Callers verify the
// webhook signature first: a receipt is evidence only because of that.
func (r *GitHubPushReceiptRepository) Record(ctx context.Context, repoFullName, ref string) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO github_push_receipts (repo_full_name, last_ref, last_push_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (repo_full_name) DO UPDATE
		SET last_ref = EXCLUDED.last_ref, last_push_at = EXCLUDED.last_push_at
	`, strings.ToLower(repoFullName), ref)
	return err
}

// Get returns the last receipt for repoFullName, or sql.ErrNoRows when no push
// for it has arrived.
func (r *GitHubPushReceiptRepository) Get(ctx context.Context, repoFullName string) (*GitHubPushReceipt, error) {
	receipt := &GitHubPushReceipt{}
	err := r.db.QueryRowContext(ctx, `
		SELECT repo_full_name, last_ref, last_push_at
		FROM github_push_receipts WHERE repo_full_name = $1
	`, strings.ToLower(repoFullName)).Scan(&receipt.RepoFullName, &receipt.LastRef, &receipt.LastPushAt)
	if err != nil {
		return nil, err
	}
	return receipt, nil
}
