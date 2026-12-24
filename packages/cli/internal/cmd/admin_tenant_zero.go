package cmd

// `enclii admin tenant-zero ...` — RFC 0102 IR-3. Every server surface
// Dispatch uses (/v1/admin/*, /v1/ops/*, /v1/providers/*) answers to tenant
// zero only: the platform rank AND membership of the team the API names in
// ENCLII_TENANT_ZERO_TEAM. The guard is staged behind
// ENCLII_TENANT_ZERO_ENFORCE; these commands are the CLI side of its dry run.

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

type tenantZeroCaller struct {
	TenantZero bool   `json:"tenant_zero"`
	Enforced   bool   `json:"enforced"`
	Configured bool   `json:"configured"`
	Reason     string `json:"reason,omitempty"`
}

type tenantZeroToken struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Prefix        string   `json:"prefix"`
	Scopes        []string `json:"scopes"`
	EffectiveRole string   `json:"effective_role"`
	LastUsedAt    *string  `json:"last_used_at,omitempty"`
	ReachesToday  []string `json:"reaches_today"`
	Loses         []string `json:"loses"`
}

type tenantZeroPrincipal struct {
	UserID           string            `json:"user_id"`
	Email            string            `json:"email"`
	Kind             string            `json:"kind"`
	Role             string            `json:"role"`
	SessionRole      string            `json:"session_role"`
	PlatformRank     bool              `json:"platform_rank"`
	TenantZeroMember bool              `json:"tenant_zero_member"`
	TenantZero       bool              `json:"tenant_zero"`
	ReachesToday     []string          `json:"reaches_today"`
	Loses            []string          `json:"loses"`
	APITokens        []tenantZeroToken `json:"api_tokens"`
}

type tenantZeroObservation struct {
	Surface      string `json:"surface"`
	Reason       string `json:"reason"`
	Enforced     bool   `json:"enforced"`
	UserID       string `json:"user_id"`
	Email        string `json:"email"`
	AuthType     string `json:"auth_type"`
	APITokenID   string `json:"api_token_id"`
	APITokenName string `json:"api_token_name"`
	Route        string `json:"route"`
	Count        int    `json:"count"`
	LastSeen     string `json:"last_seen"`
}

type tenantZeroDryRun struct {
	EnforcementActive       bool                    `json:"enforcement_active"`
	TenantZeroTeam          string                  `json:"tenant_zero_team"`
	TenantZeroConfigured    bool                    `json:"tenant_zero_configured"`
	CallerIsTenantZero      bool                    `json:"caller_is_tenant_zero"`
	PrincipalsReachingToday int                     `json:"principals_reaching_today"`
	PrincipalsLosingReach   int                     `json:"principals_losing_reach"`
	APITokensLosingReach    int                     `json:"api_tokens_losing_reach"`
	TenantZeroOperators     int                     `json:"tenant_zero_operators"`
	ServiceAccounts         int                     `json:"service_accounts"`
	Principals              []tenantZeroPrincipal   `json:"principals"`
	ObservedRefusals        []tenantZeroObservation `json:"observed_refusals"`
	ObservedSince           string                  `json:"observed_since"`
	Warnings                []string                `json:"warnings"`
}

func newAdminTenantZeroCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tenant-zero",
		Short: "Tenant-zero guard on Dispatch's surfaces (RFC 0102 IR-3)",
		Long: `Every server surface Dispatch uses (/v1/admin/*, /v1/ops/*,
/v1/providers/*) answers to tenant zero only: the platform rank AND
membership of the team the API names in ENCLII_TENANT_ZERO_TEAM. The guard
is report-only until the owner sets ENCLII_TENANT_ZERO_ENFORCE=true.

  whoami    whether the current credential is tenant zero, and if not, why
  dry-run   every principal and API token that loses reach when it enforces`,
	}
	cmd.AddCommand(newAdminTenantZeroWhoamiCommand(cfg))
	cmd.AddCommand(newAdminTenantZeroDryRunCommand(cfg))
	return cmd
}

func newAdminTenantZeroWhoamiCommand(cfg *config.Config) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "whoami",
		Short: "Show whether the current credential is tenant zero",
		RunE: func(cmd *cobra.Command, _ []string) error {
			var resp tenantZeroCaller
			if err := apiRequest(context.Background(), cfg, "GET", "/v1/tenant-zero/caller", nil, &resp); err != nil {
				return fmt.Errorf("tenant-zero whoami: %w", err)
			}
			if jsonOut {
				return emitJSON(resp)
			}
			out := cmd.OutOrStdout()
			if resp.TenantZero {
				fmt.Fprintln(out, "Tenant zero: yes")
			} else {
				fmt.Fprintf(out, "Tenant zero: no (%s)\n", resp.Reason)
			}
			fmt.Fprintf(out, "Enforced:    %s\n", yesNo(resp.Enforced))
			if !resp.Configured {
				fmt.Fprintln(out, "The API names no tenant-zero team (ENCLII_TENANT_ZERO_TEAM is unset).")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit machine-readable JSON")
	return cmd
}

func newAdminTenantZeroDryRunCommand(cfg *config.Config) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "dry-run",
		Short: "List who loses Dispatch's surfaces when tenant zero is enforced",
		Long: `Read-only. Lists every principal that reaches /v1/admin/*, /v1/ops/* or
/v1/providers/* today, every Janua service account and every member of the
tenant-zero team, with the live API tokens each owns, and marks what each
loses once ENCLII_TENANT_ZERO_ENFORCE=true. Also lists the refusals the
guard made or would have made, as seen by the API pod that answered.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var resp tenantZeroDryRun
			if err := apiRequest(context.Background(), cfg, "GET", "/v1/admin/tenant-zero/dry-run", nil, &resp); err != nil {
				return fmt.Errorf("tenant-zero dry-run: %w", err)
			}
			if jsonOut {
				return emitJSON(resp)
			}
			return printTenantZeroDryRun(cmd.OutOrStdout(), resp)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit machine-readable JSON")
	return cmd
}

func printTenantZeroDryRun(out io.Writer, r tenantZeroDryRun) error {
	team := r.TenantZeroTeam
	if !r.TenantZeroConfigured {
		team = "(not configured)"
	}
	fmt.Fprintf(out, "Tenant-zero team:   %s\n", team)
	fmt.Fprintf(out, "Enforcement:        %s\n", map[bool]string{true: "ON", false: "report-only"}[r.EnforcementActive])
	fmt.Fprintf(out, "You are tenant zero: %s\n", yesNo(r.CallerIsTenantZero))
	fmt.Fprintf(out, "Reaching today: %d principal(s); tenant zero: %d; losing reach: %d principal(s), %d API token(s)\n\n",
		r.PrincipalsReachingToday, r.TenantZeroOperators, r.PrincipalsLosingReach, r.APITokensLosingReach)

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PRINCIPAL\tKIND\tRANK\tTEAM\tREACHES TODAY\tLOSES")
	for _, p := range r.Principals {
		name := p.Email
		if name == "" {
			name = p.UserID
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", name, p.Kind, yesNo(p.PlatformRank), yesNo(p.TenantZeroMember),
			listOrDash(p.ReachesToday), listOrDash(p.Loses))
		for _, t := range p.APITokens {
			fmt.Fprintf(tw, "  token %s (%s)\t%s\t\t\t%s\t%s\n", t.Name, t.Prefix, t.EffectiveRole,
				listOrDash(t.ReachesToday), listOrDash(t.Loses))
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	if len(r.ObservedRefusals) > 0 {
		fmt.Fprintf(out, "\nObserved refusals since %s (this API pod):\n", r.ObservedSince)
		tw = tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "SURFACE\tCALLER\tAUTH\tREASON\tROUTE\tCOUNT\tREFUSED")
		for _, o := range r.ObservedRefusals {
			caller := o.Email
			if caller == "" {
				caller = o.UserID
			}
			auth := o.AuthType
			if o.APITokenName != "" {
				auth += " " + o.APITokenName
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", o.Surface, caller, auth, o.Reason, o.Route, o.Count,
				map[bool]string{true: "yes", false: "would"}[o.Enforced])
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(out, "\nWARNING: %s\n", w)
	}
	return nil
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func listOrDash(items []string) string {
	if len(items) == 0 {
		return "-"
	}
	return strings.Join(items, ",")
}
