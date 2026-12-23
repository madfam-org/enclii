package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// What onboarding records for the hostnames a manifest declares. The step is
// the operator's only report of it, so it must not read ok when no declared
// hostname ended up with a domain record.

var serviceListTestColumns = []string{
	"id", "project_id", "name", "git_repo", "app_path", "build_config",
	"auto_deploy", "auto_deploy_branch", "auto_deploy_env",
	"k8s_namespace", "health", "status",
	"desired_replicas", "ready_replicas", "rollout_blocked_reason", "last_health_check",
	"last_deployment", "last_commit_message", "last_commit_branch",
	"current_image_uri", "current_release_id", "current_release_created_at", "framework", "recent_releases",
	"created_at", "updated_at", "jobs", "type", "region",
}

func expectProjectServices(mock sqlmock.Sqlmock, projectID uuid.UUID, services map[uuid.UUID]string) {
	now := time.Now()
	rows := sqlmock.NewRows(serviceListTestColumns)
	for id, name := range services {
		rows.AddRow(id, projectID, name, "https://github.com/example/fixture-app", "", []byte(`{}`),
			true, "main", "production",
			nil, "healthy", "running",
			1, 1, "", nil,
			nil, nil, nil,
			nil, nil, nil, nil, []byte("[]"),
			now, now, []byte("[]"), "web", "default")
	}
	mock.ExpectQuery(`FROM services s WHERE s.project_id = \$1`).
		WithArgs(projectID).
		WillReturnRows(rows)
}

func onlyStep(t *testing.T, steps []stepResult, name string) stepResult {
	t.Helper()
	if len(steps) != 1 || steps[0].Name != name {
		t.Fatalf("steps = %+v, want exactly one %q step", steps, name)
	}
	return steps[0]
}

// Onboarding settles each hostname's record before it answers. When none could
// be registered the step fails and names each hostname with its reason; it does
// not report ok with every hostname listed as provisioning.
func TestProvisionDomainsFromManifestFailsTheStepWhenNoHostWasRegistered(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	project := &types.Project{ID: uuid.New(), Name: "fixture-app", Slug: "fixture-app"}
	const host = "preview.example.com"

	expectProjectServices(mock, project.ID, map[uuid.UUID]string{uuid.New(): "web"})
	expectDomainRecordExists(mock, host, false)
	expectNoEnvironment(mock, project.ID, "staging")

	var steps []stepResult
	lines := h.provisionDomainsFromManifest(context.Background(), &steps, project, "fixture-app",
		"example/fixture-app",
		[]*manifest.EncliiYAML{
			serviceManifest("web", manifest.EncliiYAMLDomain{Name: host, Environment: "staging"}),
		})

	step := onlyStep(t, steps, "domain_provisioning")
	if step.Status != "failed" || step.Critical {
		t.Fatalf("step = %+v, want a failed, non-critical step", step)
	}
	if !strings.Contains(step.Detail, host) || !strings.Contains(step.Detail, `environment "staging" does not exist`) {
		t.Errorf("step detail = %q, want the hostname and its reason", step.Detail)
	}
	if computeOnboardStatus(steps) != "partial" {
		t.Errorf("onboarding status = %q, want partial", computeOnboardStatus(steps))
	}
	if len(lines) != 1 || !strings.HasPrefix(lines[0], host+" (not provisioned: ") {
		t.Errorf("domain lines = %v, want %s reported as not provisioned", lines, host)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// With no service on record there is nothing to bind a hostname to. That is a
// failed step naming the hostnames, not an ok step with an empty list.
func TestProvisionDomainsFromManifestFailsTheStepWhenNoServiceIsRegistered(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	project := &types.Project{ID: uuid.New(), Name: "fixture-app", Slug: "fixture-app"}
	const host = "app.example.com"

	expectProjectServices(mock, project.ID, nil)

	var steps []stepResult
	lines := h.provisionDomainsFromManifest(context.Background(), &steps, project, "fixture-app",
		"example/fixture-app",
		[]*manifest.EncliiYAML{
			serviceManifest("web", manifest.EncliiYAMLDomain{Name: host, Environment: "production"}),
		})

	step := onlyStep(t, steps, "domain_provisioning")
	if step.Status != "failed" || !strings.Contains(step.Detail, host) {
		t.Errorf("step = %+v, want a failed step naming %s", step, host)
	}
	if len(lines) != 0 {
		t.Errorf("domain lines = %v, want none", lines)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

var serviceByNameTestColumns = []string{
	"id", "project_id", "name", "git_repo", "app_path", "build_config",
	"auto_deploy", "auto_deploy_branch", "auto_deploy_env", "k8s_namespace",
	"created_at", "updated_at", "jobs", "type", "region",
}

func expectProjectServiceByName(mock sqlmock.Sqlmock, projectID, serviceID uuid.UUID, name string) {
	now := time.Now()
	mock.ExpectQuery(`FROM services WHERE project_id = \$1 AND name = \$2`).
		WithArgs(projectID, name).
		WillReturnRows(sqlmock.NewRows(serviceByNameTestColumns).AddRow(
			serviceID, projectID, name, "https://github.com/example/fixture-app", "", []byte(`{}`),
			true, "main", "production", nil, now, now, []byte("[]"), "web", "default"))
}

// A manifest with one Service document per surface: each document's hostnames
// are settled against the service that document names, and one failed step
// names every hostname left out, with the service it was declared for.
func TestProvisionDomainsFromManifestNamesHostsLeftOutOfEachDocument(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	project := &types.Project{ID: uuid.New(), Name: "fixture-app", Slug: "fixture-app"}
	webID, apiID := uuid.New(), uuid.New()
	const webHost, apiHost = "preview.example.com", "preview-api.example.com"

	// Each document is bound to its service first: one lookup for the
	// dead-name guard, one to resolve the service the hostnames bind to.
	expectProjectServiceByName(mock, project.ID, webID, "web")
	expectProjectServiceByName(mock, project.ID, webID, "web")
	expectProjectServiceByName(mock, project.ID, apiID, "api")
	expectProjectServiceByName(mock, project.ID, apiID, "api")
	// Then each binding's hostnames are registered.
	expectDomainRecordExists(mock, webHost, false)
	expectNoEnvironment(mock, project.ID, "staging")
	expectDomainRecordExists(mock, apiHost, false)
	expectNoEnvironment(mock, project.ID, "staging")

	var steps []stepResult
	lines := h.provisionDomainsFromManifest(context.Background(), &steps, project, "fixture-app",
		"example/fixture-app",
		[]*manifest.EncliiYAML{
			serviceManifest("web", manifest.EncliiYAMLDomain{Name: webHost, Environment: "staging"}),
			serviceManifest("api", manifest.EncliiYAMLDomain{Name: apiHost, Environment: "staging"}),
		})

	step := onlyStep(t, steps, "domain_provisioning")
	if step.Status != "failed" {
		t.Fatalf("step = %+v, want a failed step", step)
	}
	for _, want := range []string{"2 of 2 declared hostname(s) were not provisioned", webHost, apiHost} {
		if !strings.Contains(step.Detail, want) {
			t.Errorf("step detail = %q, want it to contain %q", step.Detail, want)
		}
	}
	if len(lines) != 2 ||
		!strings.HasPrefix(lines[0], webHost+" → web (not provisioned: ") ||
		!strings.HasPrefix(lines[1], apiHost+" → api (not provisioned: ") {
		t.Errorf("domain lines = %v, want each hostname reported as not provisioned for its own service", lines)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// A service list that could not be read is said to be that, not "no service".
func TestProvisionDomainsFromManifestSaysWhenTheServicesCouldNotBeRead(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	project := &types.Project{ID: uuid.New(), Name: "fixture-app", Slug: "fixture-app"}
	mock.ExpectQuery(`FROM services s WHERE s.project_id = \$1`).
		WithArgs(project.ID).
		WillReturnError(errors.New("connection reset by peer"))

	var steps []stepResult
	h.provisionDomainsFromManifest(context.Background(), &steps, project, "fixture-app",
		"example/fixture-app",
		[]*manifest.EncliiYAML{
			serviceManifest("web", manifest.EncliiYAMLDomain{Name: "app.example.com", Environment: "production"}),
		})

	step := onlyStep(t, steps, "domain_provisioning")
	if step.Status != "failed" || !strings.Contains(step.Detail, "could not be read") ||
		strings.Contains(step.Detail, "no service is registered") {
		t.Errorf("step = %+v, want a failed step saying the services could not be read", step)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// A record existing for a declared hostname does not make it this project's.
// When the record is another project's the edge step refuses the hostname, and
// that step runs after onboarding has answered: the response must say so
// itself, not list the hostname as provisioning under a step recorded ok.
func TestProvisionDomainsFromManifestFailsTheStepForAHostAnotherProjectHolds(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	project := &types.Project{ID: uuid.New(), Name: "fixture-app", Slug: "fixture-app"}
	holderProject, holderService := uuid.New(), uuid.New()
	const host = "app.example.com"

	expectProjectServices(mock, project.ID, map[uuid.UUID]string{uuid.New(): "web"})
	expectDomainRecordExists(mock, host, true)
	expectHostnameOwnedBy(mock, host, holderService, holderProject, "")

	var steps []stepResult
	lines := h.provisionDomainsFromManifest(context.Background(), &steps, project, "fixture-app",
		"example/fixture-app",
		[]*manifest.EncliiYAML{
			serviceManifest("web", manifest.EncliiYAMLDomain{Name: host, Environment: "production"}),
		})

	refusal := "refusing to route " + host + " to project " + project.ID.String() +
		": it is already registered to project " + holderProject.String()
	step := onlyStep(t, steps, "domain_provisioning")
	if step.Status != "failed" || step.Critical {
		t.Fatalf("step = %+v, want a failed, non-critical step", step)
	}
	if !strings.Contains(step.Detail, refusal) {
		t.Errorf("step detail = %q, want %q", step.Detail, refusal)
	}
	if want := host + " (not provisioned: " + refusal + ")"; len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %q, want [%q]", lines, want)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// The hostnames that do have a record are handed to the edge pass, which runs
// after onboarding has answered. This follows that pass to its end: it starts,
// it is given the registered hostname, and it reaches the edge step.
func TestProvisionDomainsFromManifestRunsTheEdgePassForARegisteredHost(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	project := &types.Project{ID: uuid.New(), Name: "fixture-app", Slug: "fixture-app"}
	serviceID := uuid.New()
	const host = "app.example.com"

	expectProjectServices(mock, project.ID, map[uuid.UUID]string{serviceID: "web"})
	expectDomainRecordExists(mock, host, true)
	expectHostnameOwnedBy(mock, host, serviceID, project.ID, "")
	// The edge pass, in the background.
	expectDomainRecordExists(mock, host, true)
	expectEdgeStepWithoutAnEdge(mock, host, serviceID, project.ID)

	var steps []stepResult
	lines := h.provisionDomainsFromManifest(context.Background(), &steps, project, "fixture-app",
		"example/fixture-app",
		[]*manifest.EncliiYAML{
			serviceManifest("web", manifest.EncliiYAMLDomain{Name: host, Environment: "production"}),
		})

	if step := onlyStep(t, steps, "domain_provisioning"); step.Status != "ok" {
		t.Fatalf("step = %+v, want ok: the hostname has a record of this project's", step)
	}
	if want := host + " (provisioning)"; len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %q, want [%q]", lines, want)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		err := mock.ExpectationsWereMet()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the edge pass did not reach the edge step for the registered hostname: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
