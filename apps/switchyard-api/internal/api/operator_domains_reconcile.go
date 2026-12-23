package api

// ops.domains.reconcile — the explicit operator verb for "provision the
// hostnames this service's enclii.yaml declares, now".
//
// Every credential this needs (the GitHub token that reads the manifest, the
// Cloudflare token that writes the DNS record and the tunnel route) is already
// held by the control plane. None of them is a parameter, and none of them is
// ever returned. The operator supplies a service name and a reason; that is the
// whole input surface. That is the point of the verb: an operator should not
// have to know a project id, a zone id, a tunnel id, or a Cloudflare token to
// make a declared hostname real.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/db"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/manifest"
	"github.com/madfam-org/enclii/packages/sdk-go/pkg/types"
)

// declaredDomainSource resolves the manifest to reconcile against. Split out so
// the dry run and the apply read the same manifest the same way, and so a test
// can supply one without GitHub.
type declaredDomainSource struct {
	Service  *types.Service
	Manifest *manifest.EncliiYAML
	// Ref names where the manifest came from, for the audit trail.
	Ref string
	Err error
}

// resolveDeclaredDomainSource loads the service and its enclii.yaml.
//
// `target` is the service NAME, deliberately: the operator knows "nauta-web",
// not a UUID. A git ref may be supplied to reconcile against a specific commit;
// the default branch head is the normal case.
func (h *Handler) resolveDeclaredDomainSource(ctx context.Context, req operatorOperationRequest) declaredDomainSource {
	name := operationTarget(req)
	if name == "" && req.Scope != nil {
		name = strings.TrimSpace(req.Scope["service"])
	}
	if name == "" {
		return declaredDomainSource{Err: fmt.Errorf("missing args.target or scope.service (the service name, e.g. nauta-web)")}
	}

	if h.repos == nil || h.repos.Services == nil {
		return declaredDomainSource{Err: fmt.Errorf("service registry is unavailable")}
	}

	service, err := h.declaredDomainService(req, name)
	if err != nil {
		return declaredDomainSource{Err: err}
	}

	repoFullName := githubRepoFullName(service.GitRepo)
	if repoFullName == "" {
		return declaredDomainSource{
			Service: service,
			Err:     fmt.Errorf("service %q has no GitHub repository on record, so its enclii.yaml cannot be read", name),
		}
	}

	ref := operationArg(req, "ref", "git_ref", "git-ref")
	token := ""
	if h.config != nil {
		token = h.config.GitHubToken
	}

	// The document that declares THIS service, not whichever document happens
	// to be first. `ops domains reconcile telesia-web` read telesia's first
	// document and reported "enclii.yaml declares no domains for this service"
	// while the web document declared three hostnames (enclii#546). A
	// single-document manifest still answers for whatever service asks, so
	// legacy repos (janua, tezca) reconcile exactly as they did.
	parsed := manifest.FetchAndParseForService(ctx, h.logger, token, repoFullName, ref, service.Name)
	if parsed == nil {
		return declaredDomainSource{
			Service: service,
			Ref:     ref,
			Err: fmt.Errorf(
				"could not read a usable enclii.yaml Service document for %q from %s: the file is missing, unreadable, failed to parse, "+
					"or declares no `kind: Service` document whose metadata.name is %q (the switchyard-api log line lists the documents it did find)",
				name, repoFullName, service.Name),
		}
	}

	return declaredDomainSource{Service: service, Manifest: parsed, Ref: ref}
}

// githubRepoFullName reduces a stored git_repo URL to `owner/name`, which is
// the form the GitHub contents API wants. Returns "" for anything that is not
// recognisably a GitHub URL rather than guessing.
func githubRepoFullName(gitRepo string) string {
	trimmed := strings.TrimSpace(gitRepo)
	if trimmed == "" {
		return ""
	}
	trimmed = strings.TrimSuffix(trimmed, "/")
	trimmed = strings.TrimSuffix(trimmed, ".git")

	for _, prefix := range []string{
		"https://github.com/",
		"http://github.com/",
		"git@github.com:",
		"ssh://git@github.com/",
	} {
		if strings.HasPrefix(trimmed, prefix) {
			trimmed = strings.TrimPrefix(trimmed, prefix)
			break
		}
	}

	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

// hostnameScopedDomain returns the single hostname an operator scoped this
// reconcile to, if any.
//
// Hostname scoping matters, and is not a convenience. `cloudflare
// tunnels-apply --project X` reconciles EVERY junction in the project and
// rewrites each one's backend, which on 2026-08-30 clobbered unrelated
// hostnames whose pods live in another namespace. A reconcile aimed at one
// newly declared hostname must touch exactly that hostname.
func hostnameScopedDomain(req operatorOperationRequest) string {
	return canonicalDomain(operationArg(req, "domain", "hostname"))
}

// filterPlanToHostname narrows a plan to one hostname. An empty hostname means
// no narrowing. A hostname the manifest does not declare yields an EMPTY plan,
// never the full one: silently widening a scoped request to everything is the
// exact shape of the clobber this guards against.
func filterPlanToHostname(plan declaredDomainPlan, hostname string) declaredDomainPlan {
	if hostname == "" {
		return plan
	}
	filtered := declaredDomainPlan{Service: plan.Service, Entries: []declaredDomainPlanEntry{}}
	for _, entry := range plan.Entries {
		if entry.Domain == hostname {
			filtered.Entries = append(filtered.Entries, entry)
		}
	}
	return filtered
}

func (h *Handler) handleOpsDomainsReconcileDryRun(ctx context.Context, operation string, req operatorOperationRequest) operatorOperationResponse {
	operationID := fmt.Sprintf("op_%d", time.Now().UTC().UnixNano())
	source := h.resolveDeclaredDomainSource(ctx, req)
	if source.Err != nil {
		return operatorOperationResponse{
			OperationID: operationID,
			Operation:   operation,
			Status:      "invalid_request",
			DryRun:      true,
			Summary:     "ops.domains.reconcile could not resolve the service and its enclii.yaml",
			Warnings:    []string{source.Err.Error()},
		}
	}

	return h.planDeclaredDomainReconcile(ctx, operation, operationID, req, source)
}

// planDeclaredDomainReconcile is the dry run once the service and its manifest
// are in hand: it reads, and changes nothing.
func (h *Handler) planDeclaredDomainReconcile(
	ctx context.Context,
	operation string,
	operationID string,
	req operatorOperationRequest,
	source declaredDomainSource,
) operatorOperationResponse {
	host := selectDomainHostService([]*types.Service{source.Service}, source.Manifest)
	scoped := hostnameScopedDomain(req)
	plan := filterPlanToHostname(
		planDeclaredDomains(ctx, h.customDomainChecker(), serviceNameOf(host), source.Manifest), scoped)
	create, ensure, skip := plan.Counts()

	warnings := []string{}
	if scoped != "" && len(plan.Entries) == 0 {
		warnings = append(warnings, fmt.Sprintf(
			"%s is not declared in this service's enclii.yaml; nothing is planned rather than falling back to every declared hostname", scoped))
	}
	if !h.domainEdgeConfigured() {
		warnings = append(warnings,
			"Cloudflare is not wired into this build, so an apply would create no DNS record; the plan is still accurate about what is declared")
	}
	if len(plan.Entries) == 0 {
		warnings = append(warnings, "enclii.yaml declares no domains for this service")
	}
	warnings = append(warnings, h.missingEnvironmentWarnings(source.Service, plan)...)

	return operatorOperationResponse{
		OperationID: operationID,
		Operation:   operation,
		Status:      "ready_to_apply",
		DryRun:      true,
		Summary: fmt.Sprintf(
			"ops.domains.reconcile dry-run for %s: %d to create, %d to re-assert, %d skipped",
			serviceNameOf(host), create, ensure, skip),
		Data: map[string]any{
			"service":  serviceNameOf(host),
			"scope":    domainReconcileScope(scoped),
			"plan":     plan.Entries,
			"create":   create,
			"ensure":   ensure,
			"skipped":  skip,
			"mutating": plan.Mutating(),
		},
		Steps: []operatorOperationStep{
			{Name: "authorize", Status: "planned", Detail: "verify admin RBAC and audit reason on apply"},
			{Name: "load-state", Status: "completed", Detail: "read enclii.yaml and the existing domain records"},
			{Name: "diff", Status: "completed", Detail: "compared declared hostnames against registered ones"},
			{Name: "provision", Status: "planned", Detail: "create the DNS record, tunnel route, and TLS for each declared hostname using control-plane credentials"},
			{Name: "audit", Status: "planned", Detail: "record operation_id and reason against each domain"},
		},
		Warnings: warnings,
		Next:     []string{"rerun with dry_run=false and a reason to provision the declared hostnames"},
	}
}

func (h *Handler) handleOpsDomainsReconcileApply(ctx context.Context, operation string, req operatorOperationRequest) (operatorOperationResponse, int) {
	operationID := fmt.Sprintf("op_%d", time.Now().UTC().UnixNano())
	source := h.resolveDeclaredDomainSource(ctx, req)
	if source.Err != nil {
		return operatorOperationResponse{
			OperationID: operationID,
			Operation:   operation,
			Status:      "invalid_request",
			DryRun:      false,
			Summary:     "ops.domains.reconcile could not resolve the service and its enclii.yaml",
			Warnings:    []string{source.Err.Error()},
		}, http.StatusBadRequest
	}

	return h.applyDeclaredDomainReconcile(ctx, operation, operationID, req, source)
}

// applyDeclaredDomainReconcile provisions the hostnames a resolved manifest
// declares and reports what the pass left behind. Separate from the handler
// above so the whole apply, response included, can be exercised with a
// manifest supplied directly instead of one read from GitHub.
func (h *Handler) applyDeclaredDomainReconcile(
	ctx context.Context,
	operation string,
	operationID string,
	req operatorOperationRequest,
	source declaredDomainSource,
) (operatorOperationResponse, int) {
	host := selectDomainHostService([]*types.Service{source.Service}, source.Manifest)
	if host == nil {
		return operatorOperationResponse{
			OperationID: operationID,
			Operation:   operation,
			Status:      "invalid_request",
			DryRun:      false,
			Summary:     "ops.domains.reconcile found no service to route the declared hostnames to",
		}, http.StatusBadRequest
	}

	scoped := hostnameScopedDomain(req)

	// The plan is taken BEFORE the mutation so the response reports what this
	// run set out to do. Taking it afterwards would report an all-`ensure`
	// plan every time and make a first provisioning indistinguishable from a
	// no-op re-run.
	plan := filterPlanToHostname(
		planDeclaredDomains(ctx, h.customDomainChecker(), host.Name, source.Manifest), scoped)
	create, ensure, skip := plan.Counts()

	if scoped != "" && len(plan.Entries) == 0 {
		return operatorOperationResponse{
			OperationID: operationID,
			Operation:   operation,
			Status:      "invalid_request",
			DryRun:      false,
			Summary:     fmt.Sprintf("%s is not declared in %s's enclii.yaml", scoped, host.Name),
			Warnings: []string{
				"nothing was provisioned; a scoped reconcile never widens to the other declared hostnames",
			},
		}, http.StatusBadRequest
	}

	// The manifest handed to the provisioner is narrowed to the scope, so a
	// hostname-scoped reconcile touches exactly one hostname's DNS record and
	// exactly one tunnel ingress rule. Passing the whole manifest and relying on
	// idempotency to make the rest no-ops is NOT equivalent: every other
	// declared hostname would have its ingress rule rewritten, which is the
	// project-wide clobber shape.
	target := narrowManifestToHostname(source.Manifest, scoped)

	// Synchronous, unlike the webhook path: an operator who typed --apply is
	// waiting for the answer, and a backgrounded goroutine would return
	// "submitted" before anything had been attempted.
	outcomes := h.provisionDomainsFromYAML(ctx, host, target)

	// Read back so the response reflects reality rather than intent. A hostname
	// still absent here has no domain record, so there is nothing for `enclii
	// domains status` to show: the reason it was left out comes from the
	// provisioner's own outcome and is reported here, per hostname.
	after := filterPlanToHostname(
		planDeclaredDomains(ctx, h.customDomainChecker(), host.Name, source.Manifest), scoped)
	stillMissing := []string{}
	for _, entry := range after.Entries {
		if entry.Action == declaredDomainCreate {
			stillMissing = append(stillMissing, entry.Domain)
		}
	}
	stillMissingReasons := unregisteredDomainReasons(outcomes, stillMissing)

	warnings := []string{
		"secrets and provider credentials were used server-side only; none is returned in this response",
	}
	if !h.domainEdgeConfigured() {
		warnings = append(warnings, "Cloudflare is not wired into this build, so no DNS record was created")
	}
	unexplained := []string{}
	for _, hostname := range stillMissing {
		reason, known := stillMissingReasons[hostname]
		if !known {
			unexplained = append(unexplained, hostname)
			continue
		}
		warnings = append(warnings, fmt.Sprintf("%s has no domain record after this pass: %s", hostname, reason))
	}
	if len(unexplained) > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"still unregistered after this pass: %s — see `enclii domains status` for the per-domain provisioning error",
			strings.Join(unexplained, ", ")))
	}
	// A registered hostname whose edge step failed. When the record is this
	// service's own, the same text is on it for `enclii domains status`; when
	// the record belongs to another project there is no record of this
	// service's to carry it, and this warning is the only place it is said.
	for _, outcome := range outcomes {
		if outcome.EdgeError != "" {
			warnings = append(warnings, fmt.Sprintf(
				"%s was not provisioned at the edge: %s", outcome.Domain, outcome.EdgeError))
		}
	}

	status := "submitted"
	statusCode := http.StatusAccepted
	if len(stillMissing) > 0 {
		status = "partial"
	}

	return operatorOperationResponse{
		OperationID: operationID,
		Operation:   operation,
		Status:      status,
		DryRun:      false,
		Summary: fmt.Sprintf(
			"reconciled %d declared hostname(s) for %s (%d created, %d re-asserted, %d skipped)",
			len(plan.Entries), host.Name, create, ensure, skip),
		Data: map[string]any{
			"service":      host.Name,
			"scope":        domainReconcileScope(scoped),
			"planned":      plan.Entries,
			"observed":     after.Entries,
			"created":      create,
			"reasserted":   ensure,
			"skipped":      skip,
			"stillMissing": stillMissing,
			// Keyed by hostname: why each entry of stillMissing has no
			// record. Empty when every declared hostname was registered.
			"stillMissingReasons": stillMissingReasons,
		},
		Steps: []operatorOperationStep{
			{Name: "authorize", Status: "completed", Detail: "reason supplied and caller passed endpoint authorization"},
			{Name: "load-state", Status: "completed", Detail: "read enclii.yaml and the existing domain records"},
			{Name: "diff", Status: "completed", Detail: "compared declared hostnames against registered ones"},
			{Name: "provision", Status: "completed", Detail: "ran the domain provisioner with control-plane Cloudflare credentials"},
			{Name: "audit", Status: "completed", Detail: "per-domain provisioning outcome persisted on each domain record"},
		},
		Warnings: warnings,
		Next: []string{
			"poll `enclii domains status <hostname>` for DNS, tunnel route, and TLS readiness",
			"re-run this operation freely; it is idempotent and re-asserts rather than duplicates",
		},
	}, statusCode
}

// missingEnvironmentWarnings names, for a dry run, each hostname an apply would
// leave without a record because the environment it declares does not exist.
//
// It mirrors what the apply does with the same declaration
// (environmentForDeclaredDomain): the default environment is created on the
// way, so it is never reported here; any other environment has to exist first.
// Only a lookup that answered "no such environment" is reported. A lookup that
// failed says nothing about the environment, and the plan is not made to.
func (h *Handler) missingEnvironmentWarnings(service *types.Service, plan declaredDomainPlan) []string {
	if h == nil || h.repos == nil || h.repos.Environments == nil || service == nil {
		return nil
	}

	var warnings []string
	missing := map[string]bool{}
	for _, entry := range plan.Entries {
		if entry.Action != declaredDomainCreate || entry.Environment == defaultProductionEnvironmentName {
			continue
		}
		absent, looked := missing[entry.Environment]
		if !looked {
			env, err := h.repos.Environments.GetByProjectAndName(service.ProjectID, entry.Environment)
			absent = env == nil && errors.Is(err, sql.ErrNoRows)
			missing[entry.Environment] = absent
		}
		if absent {
			warnings = append(warnings, fmt.Sprintf(
				"%s declares environment %q, which does not exist in this project: an apply leaves the hostname without a record until the environment is created",
				entry.Domain, entry.Environment))
		}
	}
	return warnings
}

// unregisteredDomainReasons maps each hostname that is still missing to the
// reason the provisioner gave for leaving it without a record.
//
// Only hostnames the read-back confirmed missing are reported: the read-back is
// what says a record is absent, the provisioner's outcome is what says why. A
// missing hostname with no recorded reason is left out, and the caller says so
// separately rather than inventing one.
func unregisteredDomainReasons(outcomes []declaredDomainOutcome, stillMissing []string) map[string]string {
	reasons := map[string]string{}
	if len(stillMissing) == 0 {
		return reasons
	}

	missing := make(map[string]struct{}, len(stillMissing))
	for _, hostname := range stillMissing {
		missing[hostname] = struct{}{}
	}
	for _, outcome := range outcomes {
		if outcome.Registered || outcome.Reason == "" {
			continue
		}
		if _, ok := missing[outcome.Domain]; ok {
			reasons[outcome.Domain] = outcome.Reason
		}
	}
	return reasons
}

// customDomainChecker adapts the repository to the narrow interface the plan
// builder needs, and yields nil when the registry is unavailable so the plan
// degrades to `ensure` rather than panicking.
func (h *Handler) customDomainChecker() domainExistenceChecker {
	if h == nil || h.repos == nil || h.repos.CustomDomains == nil {
		return nil
	}
	return h.repos.CustomDomains
}

// domainEdgeConfigured reports whether a Cloudflare client is actually
// available to this build, so the operator is told plainly when a reconcile
// cannot reach the edge instead of reading a green summary over a no-op.
func (h *Handler) domainEdgeConfigured() bool {
	if h == nil || h.domainSyncService == nil {
		return false
	}
	return h.domainSyncService.GetCloudflareClient() != nil
}

// domainReconcileScope renders what this run was aimed at, so the response says
// plainly whether one hostname or the whole manifest was in scope.
func domainReconcileScope(hostname string) string {
	if hostname == "" {
		return "all declared hostnames"
	}
	return hostname
}

// narrowManifestToHostname returns a copy of the manifest declaring only the
// named hostname, leaving everything else (runtime port, network block) intact
// so the provisioner resolves the same backend it otherwise would.
//
// A copy, not a mutation: the caller's manifest is read again afterwards for
// the read-back plan, and quietly emptying it would make that read-back lie.
func narrowManifestToHostname(config *manifest.EncliiYAML, hostname string) *manifest.EncliiYAML {
	if config == nil || hostname == "" {
		return config
	}
	narrowed := *config
	narrowed.Spec.Domains = nil
	for _, domain := range config.Spec.Domains {
		if canonicalDomain(domain.Name) == hostname {
			narrowed.Spec.Domains = append(narrowed.Spec.Domains, domain)
		}
	}
	return &narrowed
}

// declaredDomainService resolves the operator's service name. With a project
// (scope.project or args.project) the lookup is project-scoped. Without one,
// only a platform-unique name resolves: a name that several projects use is
// refused with the fix spelled out (enclii#404).
func (h *Handler) declaredDomainService(req operatorOperationRequest, name string) (*types.Service, error) {
	projectSlug := strings.TrimSpace(req.Scope["project"])
	if projectSlug == "" {
		projectSlug = operationArg(req, "project")
	}
	if projectSlug != "" {
		if h.repos.Projects == nil {
			return nil, fmt.Errorf("project registry is unavailable")
		}
		project, err := h.repos.Projects.GetBySlug(projectSlug)
		if err != nil {
			return nil, fmt.Errorf("project %q not found: %w", projectSlug, err)
		}
		service, err := h.repos.Services.GetByProjectAndName(project.ID, name)
		if err != nil {
			return nil, fmt.Errorf("service %q not found in project %q: %w", name, projectSlug, err)
		}
		return service, nil
	}
	service, err := h.repos.Services.GetByName(name)
	if errors.Is(err, db.ErrAmbiguousServiceName) {
		return nil, fmt.Errorf("service %q exists in more than one project; pass --project <slug>: %w", name, err)
	}
	if err != nil {
		return nil, fmt.Errorf("service %q not found: %w", name, err)
	}
	return service, nil
}
