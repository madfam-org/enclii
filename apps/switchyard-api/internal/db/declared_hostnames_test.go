package db

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeclaredHostnameCandidatesIncludeParentWildcards(t *testing.T) {
	assert.Equal(t, []string{"old.app.example.com", "*.app.example.com", "*.example.com"},
		declaredHostnameCandidates("Old.App.Example.com."))
	assert.Equal(t, []string{"example.com"}, declaredHostnameCandidates("example.com"))
}

func TestHostnamesAtOrUnderQueriesBothTablesWithTheSameShape(t *testing.T) {
	for _, tc := range []struct {
		table string
		run   func(DBTX) ([]string, error)
	}{
		{"custom_domains", func(conn DBTX) ([]string, error) {
			return NewCustomDomainRepository(conn).HostnamesAtOrUnder(context.Background(), "alias.example", true)
		}},
		{"junctions", func(conn DBTX) ([]string, error) {
			return NewJunctionRepository(conn).DomainsAtOrUnder(context.Background(), "alias.example", true)
		}},
	} {
		t.Run(tc.table, func(t *testing.T) {
			conn, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = conn.Close() }()

			mock.ExpectQuery(`SELECT DISTINCT lower\(domain\) FROM `+tc.table+`\s+WHERE lower\(domain\) = ANY\(\$1\)\s+OR \(\$2 AND right\(lower\(domain\), char_length\(\$3::text\)\) = \$3\)`).
				WithArgs(pq.Array([]string{"alias.example"}), true, ".alias.example").
				WillReturnRows(sqlmock.NewRows([]string{"domain"}).AddRow("alias.example").AddRow("www.alias.example"))

			names, err := tc.run(conn)
			require.NoError(t, err)
			assert.Equal(t, []string{"alias.example", "www.alias.example"}, names)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestHostnamesAtOrUnderSingleHostAndErrors(t *testing.T) {
	conn, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	repo := NewCustomDomainRepository(conn)

	mock.ExpectQuery(`FROM custom_domains`).
		WithArgs(pq.Array([]string{"old.alias.example", "*.alias.example"}), false, ".old.alias.example").
		WillReturnRows(sqlmock.NewRows([]string{"domain"}))
	names, err := repo.HostnamesAtOrUnder(context.Background(), "old.alias.example", false)
	require.NoError(t, err)
	assert.NotNil(t, names, "none is an empty slice, not nil")
	assert.Empty(t, names)

	mock.ExpectQuery(`FROM custom_domains`).WillReturnError(errors.New("connection reset"))
	_, err = repo.HostnamesAtOrUnder(context.Background(), "old.alias.example", false)
	require.Error(t, err, "an unreadable table is an error, never an empty answer")

	_, err = repo.HostnamesAtOrUnder(context.Background(), " ", false)
	require.Error(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDeclaredAmongMapsCandidatesBackToTheirHosts(t *testing.T) {
	for _, tc := range []struct {
		table string
		run   func(DBTX, []string) (map[string][]string, error)
	}{
		{"custom_domains", func(conn DBTX, hosts []string) (map[string][]string, error) {
			return NewCustomDomainRepository(conn).HostnamesDeclaringAmong(context.Background(), hosts)
		}},
		{"junctions", func(conn DBTX, hosts []string) (map[string][]string, error) {
			return NewJunctionRepository(conn).DomainsDeclaringAmong(context.Background(), hosts)
		}},
	} {
		t.Run(tc.table, func(t *testing.T) {
			conn, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = conn.Close() }()

			// One query for every host: each host and its parent wildcards,
			// deduplicated and sorted.
			mock.ExpectQuery(`SELECT DISTINCT lower\(domain\) FROM ` + tc.table + ` WHERE lower\(domain\) = ANY\(\$1\) ORDER BY 1`).
				WithArgs(pq.Array([]string{"*.app.example", "api.app.example", "app.example", "docs.example"})).
				WillReturnRows(sqlmock.NewRows([]string{"domain"}).AddRow("*.app.example").AddRow("docs.example"))

			got, err := tc.run(conn, []string{"API.app.example.", "app.example", "docs.example", " ", "app.example"})
			require.NoError(t, err)
			assert.Equal(t, map[string][]string{
				"api.app.example": {"*.app.example"},
				"docs.example":    {"docs.example"},
			}, got, "app.example is not under its own wildcard, so nothing declares it")
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestDeclaredAmongNoHostsAndErrors(t *testing.T) {
	conn, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	repo := NewJunctionRepository(conn)

	got, err := repo.DomainsDeclaringAmong(context.Background(), nil)
	require.NoError(t, err)
	assert.Empty(t, got, "no hosts, no query")

	mock.ExpectQuery(`FROM junctions`).WillReturnError(errors.New("connection reset"))
	_, err = repo.DomainsDeclaringAmong(context.Background(), []string{"app.example"})
	require.Error(t, err, "an unreadable table is an error, never an empty answer")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDomainsWithAccessApplication(t *testing.T) {
	conn, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	repo := NewCustomDomainRepository(conn)

	mock.ExpectQuery(`SELECT DISTINCT lower\(domain\) FROM custom_domains WHERE access_policy_id = \$1`).
		WithArgs("app-1").
		WillReturnRows(sqlmock.NewRows([]string{"domain"}).AddRow("admin.example"))
	names, err := repo.DomainsWithAccessApplication(context.Background(), " app-1 ")
	require.NoError(t, err)
	assert.Equal(t, []string{"admin.example"}, names)

	_, err = repo.DomainsWithAccessApplication(context.Background(), "")
	require.Error(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
