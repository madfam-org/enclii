package cmd

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

func newTestAdminCommand(t *testing.T) *cobra.Command {
	t.Helper()
	cfg := &config.Config{APIEndpoint: "https://api.test.dev", APIToken: "test-token"}
	cmd := NewAdminCommand(cfg)
	require.NotNil(t, cmd)
	return cmd
}

func TestNewAdminCommand_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	assert.Equal(t, "admin", cmd.Use)

	expected := []string{"fleet", "topology", "clusters", "drift", "propagation", "governance", "costs", "vclusters", "tenants", "status", "provision", "ga-verify"}
	for _, name := range expected {
		assert.NotNil(t, findSubcommand(cmd, name), "missing top-level admin subcommand: %s", name)
	}
	assert.Len(t, cmd.Commands(), len(expected))
}

func TestAdminFleet_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	fleet := findSubcommand(cmd, "fleet")
	require.NotNil(t, fleet)
	for _, sub := range []string{"list", "get", "register", "firmware", "partition", "wipe", "power"} {
		assert.NotNil(t, findSubcommand(fleet, sub), "missing fleet subcommand: %s", sub)
	}

	register := findSubcommand(fleet, "register")
	require.NotNil(t, register)
	assert.NotNil(t, register.Flags().Lookup("hostname"))
	assert.NotNil(t, register.Flags().Lookup("region"))
	assert.NotNil(t, register.Flags().Lookup("role"))
	assert.NotNil(t, register.Flags().Lookup("force"))

	firmware := findSubcommand(fleet, "firmware")
	require.NotNil(t, firmware)
	assert.NotNil(t, firmware.Flags().Lookup("version"))
	assert.NotNil(t, firmware.Flags().Lookup("force"))

	partition := findSubcommand(fleet, "partition")
	require.NotNil(t, partition)
	assert.NotNil(t, partition.Flags().Lookup("layout"))

	power := findSubcommand(fleet, "power")
	require.NotNil(t, power)
	assert.NotNil(t, power.Flags().Lookup("state"))
}

func TestAdminTopology_Exists(t *testing.T) {
	cmd := newTestAdminCommand(t)
	topo := findSubcommand(cmd, "topology")
	require.NotNil(t, topo)
	assert.Equal(t, "topology", topo.Use)
}

func TestAdminStatus_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	status := findSubcommand(cmd, "status")
	require.NotNil(t, status)
	regenerate := findSubcommand(status, "regenerate")
	require.NotNil(t, regenerate)
	assert.NotNil(t, regenerate.Flags().Lookup("force"))
}

func TestAdminStatusRegenerate_RequiresForce(t *testing.T) {
	cmd := newTestAdminCommand(t)
	cmd.SetArgs([]string{"status", "regenerate"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)

	err := cmd.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--force")
}

func TestAdminStatusRegenerate_CallsEndpoint(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"no_changes","total_count":67}`))
	}))
	defer srv.Close()

	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "test-token"}
	cmd := NewAdminCommand(cfg)
	cmd.SetArgs([]string{"status", "regenerate", "--force"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)

	require.NoError(t, cmd.Execute())
	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/v1/admin/status/regenerate", gotPath)
	assert.Equal(t, "Bearer test-token", gotAuth)
}

func TestAdminClusters_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	clusters := findSubcommand(cmd, "clusters")
	require.NotNil(t, clusters)
	for _, sub := range []string{"list", "get", "register", "update", "deregister"} {
		assert.NotNil(t, findSubcommand(clusters, sub), "missing clusters subcommand: %s", sub)
	}

	register := findSubcommand(clusters, "register")
	require.NotNil(t, register)
	assert.NotNil(t, register.Flags().Lookup("name"))
	assert.NotNil(t, register.Flags().Lookup("kubeconfig-file"))
	assert.NotNil(t, register.Flags().Lookup("force"))

	dereg := findSubcommand(clusters, "deregister")
	require.NotNil(t, dereg)
	assert.NotNil(t, dereg.Flags().Lookup("force"))
}

func TestAdminDrift_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	drift := findSubcommand(cmd, "drift")
	require.NotNil(t, drift)
	for _, sub := range []string{"list", "get", "resolve"} {
		assert.NotNil(t, findSubcommand(drift, sub), "missing drift subcommand: %s", sub)
	}
	list := findSubcommand(drift, "list")
	require.NotNil(t, list)
	assert.NotNil(t, list.Flags().Lookup("status"))
	assert.NotNil(t, list.Flags().Lookup("json"))

	resolve := findSubcommand(drift, "resolve")
	require.NotNil(t, resolve)
	assert.NotNil(t, resolve.Flags().Lookup("reason"))
	assert.NotNil(t, resolve.Flags().Lookup("force"))
}

func TestAdminPropagation_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	prop := findSubcommand(cmd, "propagation")
	require.NotNil(t, prop)
	for _, sub := range []string{"list", "get", "create", "delete"} {
		assert.NotNil(t, findSubcommand(prop, sub), "missing propagation subcommand: %s", sub)
	}
	create := findSubcommand(prop, "create")
	require.NotNil(t, create)
	assert.NotNil(t, create.Flags().Lookup("name"))
	assert.NotNil(t, create.Flags().Lookup("source-cluster"))
	assert.NotNil(t, create.Flags().Lookup("target-clusters"))
	assert.NotNil(t, create.Flags().Lookup("resource-kind"))
	assert.NotNil(t, create.Flags().Lookup("force"))
}

func TestAdminGovernance_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	gov := findSubcommand(cmd, "governance")
	require.NotNil(t, gov)
	for _, sub := range []string{"list-resources", "get-resource", "create-resource", "update-policy", "delete-resource"} {
		assert.NotNil(t, findSubcommand(gov, sub), "missing governance subcommand: %s", sub)
	}
	create := findSubcommand(gov, "create-resource")
	require.NotNil(t, create)
	assert.NotNil(t, create.Flags().Lookup("kind"))
	assert.NotNil(t, create.Flags().Lookup("name"))
	assert.NotNil(t, create.Flags().Lookup("owner"))
	assert.NotNil(t, create.Flags().Lookup("force"))

	update := findSubcommand(gov, "update-policy")
	require.NotNil(t, update)
	assert.NotNil(t, update.Flags().Lookup("policy-file"))
	assert.NotNil(t, update.Flags().Lookup("force"))
}

func TestAdminCosts_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	costs := findSubcommand(cmd, "costs")
	require.NotNil(t, costs)
	for _, sub := range []string{"allocations", "summary", "allocate"} {
		assert.NotNil(t, findSubcommand(costs, sub), "missing costs subcommand: %s", sub)
	}

	allocate := findSubcommand(costs, "allocate")
	require.NotNil(t, allocate)
	assert.NotNil(t, allocate.Flags().Lookup("resource"))
	assert.NotNil(t, allocate.Flags().Lookup("tenant"))
	assert.NotNil(t, allocate.Flags().Lookup("amount-cents"))
	assert.NotNil(t, allocate.Flags().Lookup("force"))

	allocations := findSubcommand(costs, "allocations")
	require.NotNil(t, allocations)
	assert.NotNil(t, allocations.Flags().Lookup("from"))
	assert.NotNil(t, allocations.Flags().Lookup("to"))
}

func TestAdminVClusters_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	vc := findSubcommand(cmd, "vclusters")
	require.NotNil(t, vc)
	for _, sub := range []string{"list", "get", "provision", "teardown", "kubeconfig"} {
		assert.NotNil(t, findSubcommand(vc, sub), "missing vclusters subcommand: %s", sub)
	}

	prov := findSubcommand(vc, "provision")
	require.NotNil(t, prov)
	assert.NotNil(t, prov.Flags().Lookup("name"))
	assert.NotNil(t, prov.Flags().Lookup("node"))
	assert.NotNil(t, prov.Flags().Lookup("force"))

	kc := findSubcommand(vc, "kubeconfig")
	require.NotNil(t, kc)
	assert.NotNil(t, kc.Flags().Lookup("out"))
}

func TestAdminTenants_Subcommands(t *testing.T) {
	cmd := newTestAdminCommand(t)
	tenants := findSubcommand(cmd, "tenants")
	require.NotNil(t, tenants)
	for _, sub := range []string{"list", "active", "enter", "exit"} {
		assert.NotNil(t, findSubcommand(tenants, sub), "missing tenants subcommand: %s", sub)
	}

	enter := findSubcommand(tenants, "enter")
	require.NotNil(t, enter)
	assert.NotNil(t, enter.Flags().Lookup("reason"))
	assert.NotNil(t, enter.Flags().Lookup("duration-seconds"))

	for _, name := range []string{"list", "active", "enter", "exit"} {
		sub := findSubcommand(tenants, name)
		assert.NotNil(t, sub.Flags().Lookup("json"), "tenants %s must support --json", name)
	}
}

func TestAdminCommand_RegisteredOnRoot(t *testing.T) {
	cfg := &config.Config{APIEndpoint: "https://api.test.dev", APIToken: "test-token"}
	root := NewRootCommand(cfg)
	require.NotNil(t, root)

	admin := findSubcommand(root, "admin")
	require.NotNil(t, admin, "admin command must be registered on root")
}

// TestIsPlatformRankPath_ADR003 pins the CLI's idea of "this 403 is a rank
// problem" to the API's route gating. ADR-003 made /v1/admin/* and the
// secret-intake routes require the platform_admin rank; the one exception is
// the slug-addressed reconcile route, which stays gated on the caller's own
// tenant, so a 403 there means something else entirely.
func TestIsPlatformRankPath_ADR003(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"/v1/admin/fleet", true},
		{"/v1/admin/clusters/abc", true},
		{"/v1/admin/costs?tenant_id=x", true},
		{"/v1/admin/tenants", true},
		{"/v1/admin/tenant-scope/dry-run", true},
		{"/v1/secrets/intake/targets", true},
		{"/v1/secrets/intake/abc123", true},
		{"/v1/ops/pods/restart", true},
		{"/v1/ops/pods/diagnose", true},
		{"/v1/ops/capabilities", true},
		{"/v1/providers/cloudflare/dns-apply", true},
		{"/v1/providers/porkbun/nameservers-apply", true},
		{"/v1/providersx", false},
		{"/v1/admin/projects/acme/reconcile-services", false},
		{"/v1/projects/acme", false},
		{"/v1/services/abc/exec", false},
	} {
		if got := isPlatformRankPath(tc.path); got != tc.want {
			t.Errorf("isPlatformRankPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

// TestForbiddenReason_NamesTheRankNotARole: the old message sent an operator
// looking for a role to grant. Post-ADR-003 no role grants this, so the
// message has to name the allow-list instead.
func TestForbiddenReason_NamesTheRankNotARole(t *testing.T) {
	rank := forbiddenReason("/v1/admin/fleet")
	if !strings.Contains(rank, "platform_admin") || !strings.Contains(rank, "ENCLII_PLATFORM_ADMIN_EMAILS") {
		t.Errorf("platform-rank 403 must name the rank and the allow-list, got: %s", rank)
	}
	tenant := forbiddenReason("/v1/projects/acme")
	if strings.Contains(tenant, "platform_admin") {
		t.Errorf("a tenant-scoped 403 must not be explained as a rank problem, got: %s", tenant)
	}
}

// TestAPIRequest_ProjectRoleRefusalNamesRoleAndProject: a per-project role
// refusal is explained with the API's own sentence (role needed, project,
// the caller's role there), not as a generic or platform-rank 403.
func TestAPIRequest_ProjectRoleRefusalNamesRoleAndProject(t *testing.T) {
	body := []byte(`{"error":{"code":"PROJECT_ROLE_REQUIRED","message":"This action needs the \"admin\" role on project \"example\"; your role there is \"developer\".","details":{"project":"example","required_role":"admin","project_role":"developer"}}}`)
	msg, ok := projectRoleRefusal(body)
	if !ok {
		t.Fatal("PROJECT_ROLE_REQUIRED body must be recognised")
	}
	for _, want := range []string{`"admin"`, `"example"`, `"developer"`, "project admin"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "platform_admin") {
		t.Errorf("a project-role refusal is not a rank problem: %s", msg)
	}
	if _, ok := projectRoleRefusal([]byte(`{"error":"Forbidden"}`)); ok {
		t.Error("a flat error body is not a project-role refusal")
	}
}

// TestAPIRequest_403ProjectRoleSurfacesServerMessage drives apiRequest
// against a server that refuses on the project role.
func TestAPIRequest_403ProjectRoleSurfacesServerMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"PROJECT_ROLE_REQUIRED","message":"This action needs the \"developer\" role on project \"example\"; your role there is \"viewer\".","details":{"project":"example","required_role":"developer","project_role":"viewer"}}}`))
	}))
	defer srv.Close()
	cfg := &config.Config{APIEndpoint: srv.URL, APIToken: "test-token"}
	err := apiRequest(context.Background(), cfg, "POST", "/v1/projects/example/environments", map[string]string{}, nil)
	if err == nil || !strings.Contains(err.Error(), `needs the "developer" role on project "example"`) {
		t.Fatalf("want the project-role sentence, got %v", err)
	}
}
