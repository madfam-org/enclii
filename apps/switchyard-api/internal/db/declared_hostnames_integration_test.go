//go:build integration

package db

// The declared-hostname queries behind redirect-apply's capture check, against
// a real Postgres: sqlmock proves the SQL text and arguments, not what the
// server answers for them.
//
// Run with:
//
//	TEST_DATABASE_URL=postgres://... go test -tags integration -run DeclaredHostnames ./internal/db/...

import (
	"context"
	"reflect"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	migratepostgres "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
)

func TestDeclaredHostnamesQueriesOnPostgres(t *testing.T) {
	conn, _ := freshDatabase(t)

	driver, err := migratepostgres.WithInstance(conn, &migratepostgres.Config{})
	if err != nil {
		t.Fatalf("migration driver: %v", err)
	}
	source, err := iofs.New(migrationFS, "migrations")
	if err != nil {
		t.Fatalf("migration source: %v", err)
	}
	m, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		t.Fatalf("migration instance: %v", err)
	}
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up: %v", err)
	}

	projectID, envID, serviceID := seedService(t, conn, "declared")
	stored := []string{
		"example.com",
		"evil-example.com",
		"WWW.Example.com", // a mixed-case value, stored as written
		"*.wild.example.com",
		"a_b.example.org",
		"axb.example.org",
		"x%y.example.org",
	}
	for _, domain := range stored {
		mustExec(t, conn, `INSERT INTO custom_domains (service_id, environment_id, domain, verified) VALUES ($1, $2, $3, true)`,
			serviceID, envID, domain)
		mustExec(t, conn, `INSERT INTO junctions (id, project_id, service_id, domain) VALUES ($1, $2, $3, $4)`,
			uuid.New(), projectID, serviceID, domain)
	}

	ctx := context.Background()
	customDomains := NewCustomDomainRepository(conn)
	junctions := NewJunctionRepository(conn)

	for _, tc := range []struct {
		name    string
		host    string
		include bool
		want    []string
	}{
		{"exact host", "example.com", false, []string{"example.com"}},
		{"names under the host, not a lookalike", "example.com", true,
			[]string{"*.wild.example.com", "example.com", "www.example.com"}},
		{"a declared wildcard over the host", "api.wild.example.com", false, []string{"*.wild.example.com"}},
		{"mixed-case stored value", "www.example.com", false, []string{"www.example.com"}},
		{"lookalike host is its own name only", "evil-example.com", true, []string{"evil-example.com"}},
		{"underscore is literal", "a_b.example.org", false, []string{"a_b.example.org"}},
		{"underscore is literal under include", "b.example.org", true, []string{}},
		{"percent is literal", "xzy.example.org", true, []string{}},
		{"percent in the host matches nothing", "%.example.org", true, []string{}},
		{"underscore in the host matches nothing", "_.example.org", true, []string{}},
		{"a parent includes the literal names", "example.org", true,
			[]string{"a_b.example.org", "axb.example.org", "x%y.example.org"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for table, read := range map[string]func(context.Context, string, bool) ([]string, error){
				"custom_domains": customDomains.HostnamesAtOrUnder,
				"junctions":      junctions.DomainsAtOrUnder,
			} {
				got, err := read(ctx, tc.host, tc.include)
				if err != nil {
					t.Fatalf("%s: %v", table, err)
				}
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("%s host=%s include=%v: got %q, want %q", table, tc.host, tc.include, got, tc.want)
				}
				t.Logf("%s host=%s include=%v -> %q", table, tc.host, tc.include, got)
			}
		})
	}
}
