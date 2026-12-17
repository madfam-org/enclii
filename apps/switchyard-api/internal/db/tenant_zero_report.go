package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// TenantZeroCandidate is one principal the RFC 0102 IR-3 dry-run report
// looks at: anyone who could reach Dispatch's server surfaces today, any
// Janua service account, and every member of the tenant-zero team. The API
// computes each candidate's reach from these fields; the query only gathers
// them.
type TenantZeroCandidate struct {
	UserID          uuid.UUID
	Email           string
	Role            string
	IsPlatformAdmin bool
	// ServiceAccount is true for a principal created from a Janua
	// client_credentials token (OIDC subject "service-account:<client_id>").
	ServiceAccount   bool
	TenantZeroMember bool
	TeamCount        int
}

// ListTenantZeroCandidates returns the active principals the IR-3 dry-run
// report must account for. listedEmails is the union of the operator
// allow-lists (lower-cased): a principal named there may carry a persisted
// developer role and still be admitted as admin at request time. teamSlug is
// the tenant-zero team; an empty slug matches no team.
func (r *TenantScopeRepository) ListTenantZeroCandidates(ctx context.Context, teamSlug string, listedEmails []string) ([]TenantZeroCandidate, error) {
	if listedEmails == nil {
		listedEmails = []string{}
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT u.id,
		       COALESCE(u.email, ''),
		       COALESCE(u.role, ''),
		       u.is_platform_admin,
		       COALESCE(u.oidc_subject LIKE 'service-account:%', false),
		       EXISTS (SELECT 1 FROM team_members tm JOIN teams t ON t.id = tm.team_id
		                WHERE tm.user_id = u.id AND t.slug = $2),
		       (SELECT COUNT(*)::int FROM team_members tm WHERE tm.user_id = u.id)
		  FROM users u
		 WHERE u.active
		   AND (
		           lower(COALESCE(u.role, '')) IN ('admin', 'superadmin', 'tenant_admin', 'platform_admin')
		        OR u.is_platform_admin
		        OR lower(COALESCE(u.email, '')) = ANY($1)
		        OR COALESCE(u.oidc_subject LIKE 'service-account:%', false)
		        OR EXISTS (SELECT 1 FROM team_members tm JOIN teams t ON t.id = tm.team_id
		                    WHERE tm.user_id = u.id AND t.slug = $2)
		       )
		 ORDER BY lower(COALESCE(u.email, '')), u.id
	`, pq.Array(listedEmails), teamSlug)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]TenantZeroCandidate, 0)
	for rows.Next() {
		var c TenantZeroCandidate
		if err := rows.Scan(&c.UserID, &c.Email, &c.Role, &c.IsPlatformAdmin,
			&c.ServiceAccount, &c.TenantZeroMember, &c.TeamCount); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// LiveAPIToken is an unrevoked, unexpired API token, without its hash.
type LiveAPIToken struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	Name       string
	Prefix     string
	Scopes     []string
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
	CreatedAt  *time.Time
}

// LiveAPITokensForUsers lists the live API tokens owned by the given
// principals. Every API token acts as its owner, so a token reaches what its
// owner reaches, bounded by its scopes.
func (r *TenantScopeRepository) LiveAPITokensForUsers(ctx context.Context, userIDs []uuid.UUID) ([]LiveAPIToken, error) {
	out := make([]LiveAPIToken, 0)
	if len(userIDs) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		ids = append(ids, id.String())
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, user_id, name, prefix, COALESCE(scopes, '{}'), expires_at, last_used_at, created_at
		  FROM api_tokens
		 WHERE user_id = ANY($1::uuid[])
		   AND NOT revoked
		   AND (expires_at IS NULL OR expires_at > NOW())
		 ORDER BY user_id, created_at
	`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var t LiveAPIToken
		var scopes pq.StringArray
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &scopes,
			&t.ExpiresAt, &t.LastUsedAt, &t.CreatedAt); err != nil {
			return nil, err
		}
		t.Scopes = []string(scopes)
		out = append(out, t)
	}
	return out, rows.Err()
}
