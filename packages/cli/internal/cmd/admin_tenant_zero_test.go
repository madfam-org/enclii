package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func TestPrintTenantZeroDryRunNamesWhoLosesReach(t *testing.T) {
	var out bytes.Buffer
	err := printTenantZeroDryRun(&out, tenantZeroDryRun{
		TenantZeroTeam:          "operating-team",
		TenantZeroConfigured:    true,
		CallerIsTenantZero:      true,
		PrincipalsReachingToday: 2,
		PrincipalsLosingReach:   1,
		APITokensLosingReach:    1,
		TenantZeroOperators:     1,
		Principals: []tenantZeroPrincipal{
			{Email: "owner@example.org", Kind: "person", PlatformRank: true, TenantZeroMember: true, TenantZero: true,
				ReachesToday: []string{"admin", "ops", "providers"}, Loses: []string{}},
			{Email: "operator@example.org", Kind: "person", PlatformRank: true,
				ReachesToday: []string{"admin", "ops", "providers"}, Loses: []string{"admin", "ops", "providers"},
				APITokens: []tenantZeroToken{{Name: "ci", Prefix: "enclii_cd", EffectiveRole: "admin",
					ReachesToday: []string{"ops"}, Loses: []string{"ops"}}}},
		},
		ObservedRefusals: []tenantZeroObservation{{Surface: "ops", UserID: "u1", AuthType: "api_token", APITokenName: "ci",
			Reason: "not_a_tenant_zero_member", Route: "POST /v1/ops/:domain/:action", Count: 3}},
		ObservedSince: "2026-12-16T00:00:00Z",
		Warnings:      []string{"one or more principals lose reach."},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"operating-team", "report-only", "losing reach: 1 principal(s), 1 API token(s)",
		"operator@example.org", "token ci (enclii_cd)", "api_token ci", "would", "WARNING: one or more principals lose reach."} {
		if !strings.Contains(got, want) {
			t.Errorf("dry-run output must contain %q, got:\n%s", want, got)
		}
	}
}
