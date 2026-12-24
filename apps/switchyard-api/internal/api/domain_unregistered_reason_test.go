package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// A declared hostname that is left without a domain record has nothing for
// `enclii domains status` to show. The reason has to travel with the answer the
// operator is waiting on: the reconcile's response and the onboarding step.

func reconcileApplyRequest(serviceName string) operatorOperationRequest {
	return operatorOperationRequest{
		Operation: "ops.domains.reconcile",
		Reason:    "test",
		Args:      map[string]string{"target": serviceName},
	}
}

func stringSliceData(t *testing.T, resp operatorOperationResponse, key string) []string {
	t.Helper()
	data, ok := resp.Data.(map[string]any)
	if !ok {
		t.Fatalf("response data is %T, want a map", resp.Data)
	}
	values, ok := data[key].([]string)
	if !ok {
		t.Fatalf("data[%q] is %T, want []string", key, data[key])
	}
	return values
}

func reasonsData(t *testing.T, resp operatorOperationResponse) map[string]string {
	t.Helper()
	data, ok := resp.Data.(map[string]any)
	if !ok {
		t.Fatalf("response data is %T, want a map", resp.Data)
	}
	reasons, ok := data["stillMissingReasons"].(map[string]string)
	if !ok {
		t.Fatalf("data[stillMissingReasons] is %T, want map[string]string", data["stillMissingReasons"])
	}
	return reasons
}

func warningNaming(warnings []string, parts ...string) string {
	for _, warning := range warnings {
		matches := true
		for _, part := range parts {
			if !strings.Contains(warning, part) {
				matches = false
				break
			}
		}
		if matches {
			return warning
		}
	}
	return ""
}

// Only the default production environment is created on demand. A hostname
// declared for any other environment that does not exist is left alone, and
// the outcome says which environment is missing.
func TestRegisterDeclaredDomainNamesAMissingNonDefaultEnvironment(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	projectID := uuid.New()
	const host = "preview.example.com"

	expectDomainRecordExists(mock, host, false)
	expectNoEnvironment(mock, projectID, "staging")
	// Nothing may follow: no project read, no environment insert, no claim.

	outcome, _ := h.registerDeclaredDomain(context.Background(), &types.Service{
		ID:        uuid.New(),
		ProjectID: projectID,
		Name:      "web",
	}, manifest.EncliiYAMLDomain{Name: host, Environment: "staging"})

	if outcome.Registered {
		t.Fatal("the hostname was reported registered with no environment to register it under")
	}
	if outcome.Domain != host || outcome.Environment != "staging" {
		t.Errorf("outcome = %+v, want it to name %s in staging", outcome, host)
	}
	if !strings.Contains(outcome.Reason, `environment "staging" does not exist`) {
		t.Errorf("reason = %q, want it to name the missing environment", outcome.Reason)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unexpected database activity for a hostname that was left alone: %v", err)
	}
}

// A read that failed is reported as that. Nothing is created on it, and the
// operator is not told to create an environment that may exist.
func TestRegisterDeclaredDomainDoesNotCallAFailedReadAMissingEnvironment(t *testing.T) {
	for _, environment := range []string{"staging", "production"} {
		t.Run(environment, func(t *testing.T) {
			h, mock, cleanup := newSQLMockHandler(t)
			defer cleanup()

			projectID := uuid.New()
			const host = "app.example.com"

			expectDomainRecordExists(mock, host, false)
			mock.ExpectQuery(`FROM environments WHERE project_id = \$1 AND name = \$2`).
				WithArgs(projectID, environment).
				WillReturnError(errors.New("connection reset by peer"))
			// Nothing may follow: no project read, no environment insert.

			outcome, _ := h.registerDeclaredDomain(context.Background(), &types.Service{
				ID:        uuid.New(),
				ProjectID: projectID,
				Name:      "web",
			}, manifest.EncliiYAMLDomain{Name: host, Environment: environment})

			if outcome.Registered {
				t.Fatal("the hostname was reported registered although its environment could not be read")
			}
			if !strings.Contains(outcome.Reason, "could not read environment") ||
				strings.Contains(outcome.Reason, "does not exist") {
				t.Errorf("reason = %q, want a failed read, not a missing environment", outcome.Reason)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("unexpected database activity after a failed read: %v", err)
			}
		})
	}
}

// The operator reconcile on a project with no environment row: the hostname is
// registered in the same pass, and the response has nothing left to report.
func TestOpsDomainsReconcileApplyRegistersAHostOfAProjectWithNoEnvironment(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	projectID := uuid.New()
	serviceID := uuid.New()
	const slug = "fixture-app"
	const host = "app.example.com"

	// The plan, taken before anything is written.
	expectDomainRecordExists(mock, host, false)
	// The provisioner.
	var createdEnvironment string
	expectDomainRecordExists(mock, host, false)
	expectNoEnvironment(mock, projectID, "production")
	expectProjectByID(mock, projectID, slug)
	expectNoEnvironment(mock, projectID, "production")
	mock.ExpectExec(`INSERT INTO environments`).
		WithArgs(capturedArg{&createdEnvironment}, projectID, "production", slug, sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	expectDomainRecordClaimed(mock, host, serviceID, sameAsCaptured{&createdEnvironment})
	expectEdgeStepWithoutAnEdge(mock, host, serviceID, projectID)
	// The read-back.
	expectDomainRecordExists(mock, host, true)

	resp, status := h.applyDeclaredDomainReconcile(context.Background(), "ops.domains.reconcile", "op_test",
		reconcileApplyRequest("web"),
		declaredDomainSource{
			Service:  &types.Service{ID: serviceID, ProjectID: projectID, Name: "web"},
			Manifest: serviceManifest("web", manifest.EncliiYAMLDomain{Name: host, Environment: "production"}),
		})

	if status != http.StatusAccepted || resp.Status != "submitted" {
		t.Fatalf("status = %d %q, want %d submitted; warnings = %v", status, resp.Status, http.StatusAccepted, resp.Warnings)
	}
	if missing := stringSliceData(t, resp, "stillMissing"); len(missing) != 0 {
		t.Errorf("stillMissing = %v, want none after the first pass", missing)
	}
	if reasons := reasonsData(t, resp); len(reasons) != 0 {
		t.Errorf("stillMissingReasons = %v, want none", reasons)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// A hostname the pass could not register is named with its reason in the
// response, as data and as a warning, instead of a pointer to a domain record
// that does not exist.
func TestOpsDomainsReconcileApplyNamesWhyAHostHasNoRecord(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	projectID := uuid.New()
	const host = "preview.example.com"

	expectDomainRecordExists(mock, host, false) // the plan
	expectDomainRecordExists(mock, host, false) // the provisioner
	expectNoEnvironment(mock, projectID, "staging")
	expectDomainRecordExists(mock, host, false) // the read-back

	resp, status := h.applyDeclaredDomainReconcile(context.Background(), "ops.domains.reconcile", "op_test",
		reconcileApplyRequest("web"),
		declaredDomainSource{
			Service:  &types.Service{ID: uuid.New(), ProjectID: projectID, Name: "web"},
			Manifest: serviceManifest("web", manifest.EncliiYAMLDomain{Name: host, Environment: "staging"}),
		})

	if status != http.StatusAccepted || resp.Status != "partial" {
		t.Fatalf("status = %d %q, want %d partial", status, resp.Status, http.StatusAccepted)
	}
	if missing := stringSliceData(t, resp, "stillMissing"); len(missing) != 1 || missing[0] != host {
		t.Fatalf("stillMissing = %v, want [%s]", missing, host)
	}
	reason := reasonsData(t, resp)[host]
	if !strings.Contains(reason, `environment "staging" does not exist`) {
		t.Errorf("stillMissingReasons[%s] = %q, want the missing environment named", host, reason)
	}
	if warningNaming(resp.Warnings, host, reason) == "" {
		t.Errorf("warnings = %v, want one naming %s and its reason", resp.Warnings, host)
	}
	if stale := warningNaming(resp.Warnings, "enclii domains status"); stale != "" {
		t.Errorf("warning %q sends the operator to a domain record that does not exist", stale)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// The hostname claim's refusal reaches the operator in the claim's own words.
func TestOpsDomainsReconcileApplyReportsARefusedHostnameClaim(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	projectID := uuid.New()
	holder := uuid.New()
	const host = "app.example.com"

	expectDomainRecordExists(mock, host, false) // the plan
	expectDomainRecordExists(mock, host, false) // the provisioner
	expectEnvironment(mock, projectID, uuid.New(), "production", "fixture-app")
	expectClaimTransaction(mock, host)
	expectHostnameUnclaimedExceptJunction(mock, host, holder)
	mock.ExpectRollback()
	expectDomainRecordExists(mock, host, false) // the read-back

	resp, _ := h.applyDeclaredDomainReconcile(context.Background(), "ops.domains.reconcile", "op_test",
		reconcileApplyRequest("web"),
		declaredDomainSource{
			Service:  &types.Service{ID: uuid.New(), ProjectID: projectID, Name: "web"},
			Manifest: serviceManifest("web", manifest.EncliiYAMLDomain{Name: host, Environment: "production"}),
		})

	want := "refusing to register " + host + " for project " + projectID.String() +
		": it is already registered to project " + holder.String()
	if reason := reasonsData(t, resp)[host]; reason != want {
		t.Errorf("stillMissingReasons[%s] = %q, want the claim's own message %q", host, reason, want)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// A hostname that already has a record is registered as far as the registry
// goes, so it is not in stillMissing. When that record belongs to another
// project the edge step refuses it, and this service has no record of its own
// to carry the refusal: the response's warning is where it is said, in the
// edge step's own words.
func TestOpsDomainsReconcileApplyReportsAnEdgeRefusal(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	projectID, serviceID := uuid.New(), uuid.New()
	holderProject, holderService := uuid.New(), uuid.New()
	const host = "app.example.com"

	expectDomainRecordExists(mock, host, true) // the plan
	expectDomainRecordExists(mock, host, true) // the provisioner
	// The edge step: no junction yet, and none is recorded for a hostname
	// another project holds.
	mock.ExpectQuery(`SELECT EXISTS\(SELECT 1 FROM junctions WHERE lower\(domain\) = lower\(\$1\) AND path = \$2\)`).
		WithArgs(host, "/").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	expectHostnameOwnedBy(mock, host, holderService, holderProject, "")
	// The route is refused for the same reason, and the refusal has no row of
	// this service's to be written to.
	expectHostnameOwnedBy(mock, host, holderService, holderProject, "")
	expectOwnRowLookup(mock, host, serviceID, noCustomDomainRows())
	expectDomainRecordExists(mock, host, true) // the read-back

	resp, status := h.applyDeclaredDomainReconcile(context.Background(), "ops.domains.reconcile", "op_test",
		reconcileApplyRequest("web"),
		declaredDomainSource{
			Service:  &types.Service{ID: serviceID, ProjectID: projectID, Name: "web"},
			Manifest: serviceManifest("web", manifest.EncliiYAMLDomain{Name: host, Environment: "production"}),
		})

	if status != http.StatusAccepted || resp.Status != "submitted" {
		t.Fatalf("status = %d %q, want %d submitted", status, resp.Status, http.StatusAccepted)
	}
	if missing := stringSliceData(t, resp, "stillMissing"); len(missing) != 0 {
		t.Errorf("stillMissing = %v, want none: the hostname has a record", missing)
	}
	want := host + " was not provisioned at the edge: refusing to route " + host + " to project " +
		projectID.String() + ": it is already registered to project " + holderProject.String()
	if warningNaming(resp.Warnings, want) == "" {
		t.Errorf("warnings = %v, want %q", resp.Warnings, want)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// The edge pass that follows a registration is handed only the declarations
// that have a record, so a hostname the response reported as left out is not
// retried behind it.
func TestManifestWithRegisteredDomainsKeepsOnlyRegisteredDeclarations(t *testing.T) {
	doc := serviceManifest("web",
		manifest.EncliiYAMLDomain{Name: "app.example.com", Environment: "production"},
		manifest.EncliiYAMLDomain{Name: "preview.example.com", Environment: "staging"},
	)
	outcomes := []declaredDomainOutcome{
		{Domain: "app.example.com", Environment: "production", Registered: true},
		{Domain: "preview.example.com", Environment: "staging", Reason: "no such environment"},
	}

	narrowed := manifestWithRegisteredDomains(doc, outcomes)
	if narrowed == nil || len(narrowed.Spec.Domains) != 1 || narrowed.Spec.Domains[0].Name != "app.example.com" {
		t.Fatalf("narrowed manifest = %+v, want only app.example.com", narrowed)
	}
	if len(doc.Spec.Domains) != 2 {
		t.Errorf("the caller's manifest was mutated: %d domains left", len(doc.Spec.Domains))
	}
	if got := manifestWithRegisteredDomains(doc, outcomes[1:]); got != nil {
		t.Errorf("narrowed manifest = %+v, want nil when nothing was registered", got)
	}

	// One hostname declared twice: only the declaration that was registered
	// goes on to the edge, not the one left out under the same name.
	twice := serviceManifest("web",
		manifest.EncliiYAMLDomain{Name: "app.example.com", Environment: "staging"},
		manifest.EncliiYAMLDomain{Name: "app.example.com", Environment: "production"},
	)
	kept := manifestWithRegisteredDomains(twice, []declaredDomainOutcome{
		{Domain: "app.example.com", Environment: "staging", Reason: "no such environment"},
		{Domain: "app.example.com", Environment: "production", Registered: true},
	})
	if kept == nil || len(kept.Spec.Domains) != 1 || kept.Spec.Domains[0].Environment != "production" {
		t.Errorf("narrowed manifest = %+v, want only the production declaration", kept)
	}

	err := unregisteredDomainsError(outcomes)
	if err == nil || !strings.Contains(err.Error(), "1 of 2 declared hostname(s) were not provisioned") ||
		!strings.Contains(err.Error(), "preview.example.com (no such environment)") {
		t.Errorf("unregisteredDomainsError() = %v, want the one hostname left out and its reason", err)
	}
	if err := unregisteredDomainsError(outcomes[:1]); err != nil {
		t.Errorf("unregisteredDomainsError() = %v, want nil when every hostname has a record", err)
	}
}

// Registration alone, as onboarding runs it before it answers: a project with
// no environment gets its default one and every declared hostname a record,
// with no call to the edge.
func TestRegisterDeclaredDomainsRegistersWithoutTheEdge(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	projectID, serviceID := uuid.New(), uuid.New()
	const slug = "fixture-app"
	const first, second = "app.example.com", "docs.example.com"

	var createdEnvironment string
	expectDomainRecordExists(mock, first, false)
	expectNoEnvironment(mock, projectID, "production")
	expectProjectByID(mock, projectID, slug)
	expectNoEnvironment(mock, projectID, "production")
	mock.ExpectExec(`INSERT INTO environments`).
		WithArgs(capturedArg{&createdEnvironment}, projectID, "production", slug, sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	expectDomainRecordClaimed(mock, first, serviceID, sameAsCaptured{&createdEnvironment})
	// The second hostname is already registered: nothing to create.
	expectDomainRecordExists(mock, second, true)
	// Nothing may follow: no junction read, no ownership read, no route.

	outcomes := h.registerDeclaredDomains(context.Background(),
		&types.Service{ID: serviceID, ProjectID: projectID, Name: "web"},
		serviceManifest("web",
			manifest.EncliiYAMLDomain{Name: first, Environment: "production"},
			manifest.EncliiYAMLDomain{Name: second, Environment: "production"},
		))

	if len(outcomes) != 2 || !outcomes[0].Registered || !outcomes[1].Registered {
		t.Fatalf("outcomes = %+v, want both hostnames registered", outcomes)
	}
	if err := unregisteredDomainsError(outcomes); err != nil {
		t.Errorf("unregisteredDomainsError() = %v, want nil", err)
	}
	if line := onboardingDomainLine(outcomes[0], ""); line != first+" (provisioning)" {
		t.Errorf("line = %q, want %q", line, first+" (provisioning)")
	}
	if line := onboardingDomainLine(outcomes[1], "web"); line != second+" → web (provisioning)" {
		t.Errorf("line = %q, want %q", line, second+" → web (provisioning)")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// A dry run says what an apply would do. A hostname whose declared environment
// does not exist is one the apply leaves without a record, so the plan warns
// about it; the default environment is created on the way and is not reported.
func TestOpsDomainsReconcileDryRunWarnsAboutAnEnvironmentThatDoesNotExist(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	projectID, serviceID := uuid.New(), uuid.New()
	const preview, live = "preview.example.com", "app.example.com"

	expectDomainRecordExists(mock, live, false)
	expectDomainRecordExists(mock, preview, false)
	expectNoEnvironment(mock, projectID, "staging")

	resp := h.planDeclaredDomainReconcile(context.Background(), "ops.domains.reconcile", "op_test",
		operatorOperationRequest{DryRun: true},
		declaredDomainSource{
			Service: &types.Service{ID: serviceID, ProjectID: projectID, Name: "web"},
			Manifest: serviceManifest("web",
				manifest.EncliiYAMLDomain{Name: live, Environment: "production"},
				manifest.EncliiYAMLDomain{Name: preview, Environment: "staging"}),
		})

	if !resp.DryRun || resp.Status != "ready_to_apply" {
		t.Fatalf("response = dry_run %v %q, want a dry run ready to apply", resp.DryRun, resp.Status)
	}
	want := preview + ` declares environment "staging", which does not exist in this project`
	if warningNaming(resp.Warnings, want) == "" {
		t.Errorf("warnings = %v, want one naming %q", resp.Warnings, want)
	}
	if got := warningNaming(resp.Warnings, live); got != "" {
		t.Errorf("warnings name %s (%q), want none: its environment is the default one, which the apply creates", live, got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

// A lookup that failed is not an environment that is missing: the plan says
// nothing about it.
func TestOpsDomainsReconcileDryRunDoesNotCallAFailedReadAMissingEnvironment(t *testing.T) {
	h, mock, cleanup := newSQLMockHandler(t)
	defer cleanup()

	projectID, serviceID := uuid.New(), uuid.New()
	const preview = "preview.example.com"

	expectDomainRecordExists(mock, preview, false)
	mock.ExpectQuery(`FROM environments WHERE project_id = \$1 AND name = \$2`).
		WithArgs(projectID, "staging").
		WillReturnError(errors.New("connection reset"))

	resp := h.planDeclaredDomainReconcile(context.Background(), "ops.domains.reconcile", "op_test",
		operatorOperationRequest{DryRun: true},
		declaredDomainSource{
			Service:  &types.Service{ID: serviceID, ProjectID: projectID, Name: "web"},
			Manifest: serviceManifest("web", manifest.EncliiYAMLDomain{Name: preview, Environment: "staging"}),
		})

	if got := warningNaming(resp.Warnings, "does not exist"); got != "" {
		t.Errorf("warnings = %v, want none about a missing environment", resp.Warnings)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}
