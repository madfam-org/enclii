package config

import (
	"reflect"
	"testing"
)

func TestLoad_MCP_OffByDefault(t *testing.T) {
	t.Setenv("ENCLII_DATABASE_URL", "postgres://user:pass@localhost:5432/test?sslmode=disable")
	t.Setenv("ENCLII_ENVIRONMENT", "development")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := MCPConfig{Enabled: false, RatePerMinute: 60, Burst: 10}
	if !reflect.DeepEqual(cfg.MCP, want) {
		t.Fatalf("MCP = %+v, want %+v", cfg.MCP, want)
	}
}

func TestLoad_MCP_Override(t *testing.T) {
	t.Setenv("ENCLII_DATABASE_URL", "postgres://user:pass@localhost:5432/test?sslmode=disable")
	t.Setenv("ENCLII_ENVIRONMENT", "development")
	t.Setenv("ENCLII_MCP_ENABLED", "true")
	t.Setenv("ENCLII_MCP_READ_CLIENTS", " jnc_fixture1@8f141dc1-30c8-46bf-ab55-d9ecdb742c70, jnc_fixture2@8f141dc1-30c8-46bf-ab55-d9ecdb742c70 ")
	t.Setenv("ENCLII_MCP_RATE_PER_MINUTE", "30")
	t.Setenv("ENCLII_MCP_BURST", "5")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := MCPConfig{Enabled: true, ReadClients: " jnc_fixture1@8f141dc1-30c8-46bf-ab55-d9ecdb742c70, jnc_fixture2@8f141dc1-30c8-46bf-ab55-d9ecdb742c70 ", RatePerMinute: 30, Burst: 5}
	if !reflect.DeepEqual(cfg.MCP, want) {
		t.Fatalf("MCP = %+v, want %+v", cfg.MCP, want)
	}
}
func TestMCPClientBindingsValidateEveryPair(t *testing.T) {
	const org = "8f141dc1-30c8-46bf-ab55-d9ecdb742c70"
	const binding = "jnc_fixture1@" + org
	bindings, err := (MCPConfig{ReadClients: binding}).ClientBindings()
	if err != nil || !reflect.DeepEqual(bindings, map[string]string{"jnc_fixture1": org}) {
		t.Fatalf("unexpected bindings: %v, %v", bindings, err)
	}
	for _, value := range []string{
		"", org, "jnc_fixture1@wrong-organization", "registry-label@" + org,
		binding + ",", binding + "," + binding, binding + ",jnc_fixture2@00000000-0000-0000-0000-000000000000",
	} {
		bindings, err := (MCPConfig{ReadClients: value}).ClientBindings()
		if err == nil || bindings != nil {
			t.Fatalf("malformed list did not fail closed: %q", value)
		}
	}
}
