package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// A project created by the GitOps onboarding has no environment row. The first
// provisioning pass over its manifest has to create the default production
// environment itself and then register every declared hostname against it,
// instead of skipping each one until some unrelated call happens to create the
// row.

var environmentTestColumns = []string{
	"id", "project_id", "name", "kube_namespace", "created_at", "updated_at",
}

// capturedArg records the SQL argument it is matched against, so a later
// expectation can require the same value. Ids generated inside a repository
// cannot be known when the expectations are staged.
type capturedArg struct{ value *string }

func (c capturedArg) Match(v driver.Value) bool {
	text, ok := v.(string)
	if ok {
		*c.value = text
	}
	return ok
}

// sameAsCaptured matches only the value an earlier capturedArg recorded.
type sameAsCaptured struct{ value *string }

func (s sameAsCaptured) Match(v driver.Value) bool {
	text, ok := v.(string)
	return ok && *s.value != "" && text == *s.value
}

func serviceManifest(name string, domains ...manifest.EncliiYAMLDomain) *manifest.EncliiYAML {
	return &manifest.EncliiYAML{
		Kind:     manifest.KindService,
		Metadata: manifest.EncliiYAMLMeta{Name: name},
		Spec:     manifest.EncliiYAMLSpec{Domains: domains},
	}
}

func expectDomainRecordExists(mock sqlmock.Sqlmock, domain string, exists bool) {
	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM custom_domains WHERE lower\(domain\) = lower\(\$1\)\)`).
		WithArgs(domain).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(exists))
}

func expectNoEnvironment(mock sqlmock.Sqlmock, projectID uuid.UUID, name string) {
	mock.ExpectQuery(`FROM environments WHERE project_id = \$1 AND name = \$2`).
		WithArgs(projectID, name).
		WillReturnError(sql.ErrNoRows)
}

func expectEnvironment(mock sqlmock.Sqlmock, projectID, environmentID uuid.UUID, name, namespace string) {
	now := time.Now()
	mock.ExpectQuery(`FROM environments WHERE project_id = \$1 AND name = \$2`).
		WithArgs(projectID, name).
		WillReturnRows(sqlmock.NewRows(environmentTestColumns).
			AddRow(environmentID, projectID, name, namespace, now, now))
}

func expectProjectByID(mock sqlmock.Sqlmock, projectID uuid.UUID, slug string) {
	now := time.Now()
	mock.ExpectQuery(`FROM projects WHERE id = \$1`).
		WithArgs(projectID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "name", "slug", "ci_runner_mode", "created_at", "updated_at",
		}).AddRow(projectID, slug, slug, "shared", now, now))
}

// expectDomainRecordClaimed stages the locked check-and-insert that registers a
// hostname, requiring the record to be written for this service and under the
// given environment.
func expectDomainRecordClaimed(mock sqlmock.Sqlmock, domain string, serviceID uuid.UUID, environment interface{}) {
	expectClaimTransaction(mock, domain)
	expectHostnameUnclaimed(mock, domain)
	mock.ExpectQuery(`INSERT INTO custom_domains`).
		WithArgs(
			sqlmock.AnyArg(), serviceID, environment, domain,
			false, true, "letsencrypt-prod",
			sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
			sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
		).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).
			AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()
}

// expectEdgeStepWithoutAnEdge stages what the edge half of provisioning reads
// when neither Cloudflare nor the tunnel is wired into the handler: the
// hostname's junction (present) and who holds the hostname (this project).
func expectEdgeStepWithoutAnEdge(mock sqlmock.Sqlmock, domain string, serviceID, projectID uuid.UUID) {
	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM junctions WHERE lower\(domain\) = lower\(\$1\) AND path = \$2\)`).
		WithArgs(domain, "/").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	expectHostnameOwnedBy(mock, domain, serviceID, projectID, "")
}

func TestProvisionDomainsFromYAMLRegistersTheHostsOfAProjectWithNoEnvironment(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	projectID := uuid.New()
	serviceID := uuid.New()
	const slug = "fixture-app"
	const first, second = "app.example.com", "docs.example.com"

	// First hostname: no record, no environment. The default production
	// environment is created under the project's slug, and the record is
	// written against exactly that environment.
	var createdEnvironment string
	expectDomainRecordExists(mock, first, false)
	expectNoEnvironment(mock, projectID, "production")
	expectProjectByID(mock, projectID, slug)
	expectNoEnvironment(mock, projectID, "production")
	mock.ExpectExec(`INSERT INTO environments`).
		WithArgs(capturedArg{&createdEnvironment}, projectID, "production", slug, sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	expectDomainRecordClaimed(mock, first, serviceID, sameAsCaptured{&createdEnvironment})
	expectEdgeStepWithoutAnEdge(mock, first, serviceID, projectID)

	// Second hostname: the environment is there now, so it is read and not
	// created a second time. (The mock cannot echo the id the insert generated,
	// so this read answers with an id of its own; the record must use it.)
	existingEnvironment := uuid.New()
	expectDomainRecordExists(mock, second, false)
	expectEnvironment(mock, projectID, existingEnvironment, "production", slug)
	expectDomainRecordClaimed(mock, second, serviceID, existingEnvironment)
	expectEdgeStepWithoutAnEdge(mock, second, serviceID, projectID)

	h.provisionDomainsFromYAML(context.Background(), &types.Service{
		ID:        serviceID,
		ProjectID: projectID,
		Name:      "web",
	}, &manifest.EncliiYAML{
		Kind:     manifest.KindService,
		Metadata: manifest.EncliiYAMLMeta{Name: "web"},
		Spec: manifest.EncliiYAMLSpec{
			Domains: []manifest.EncliiYAMLDomain{
				{Name: first, Environment: "production"},
				{Name: second, Environment: "production"},
			},
		},
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("the declared hostnames were not all registered on the first pass: %v", err)
	}
	if createdEnvironment == "" {
		t.Fatal("no default production environment was created for the project")
	}
}
