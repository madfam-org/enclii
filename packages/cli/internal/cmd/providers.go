package cmd

import (
	"fmt"
	"net/mail"
	"strings"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
	"github.com/madfam-org/enclii/packages/cli/internal/exitcodes"
)

// NewProvidersCommand creates the provider control surface that will replace
// direct gh/cloudflare/porkbun/hetzner tooling for MADFAM operations.
func NewProvidersCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "providers",
		Short: "Operate GitHub, Cloudflare, Porkbun, and Hetzner integrations",
		Long: `Operate external providers through Enclii's audited provider layer.

Mutating commands are dry-run by default. Add --apply --reason "..." to execute
once the server-side provider adapter supports the operation.`,
	}
	cmd.AddCommand(newProvidersCapabilitiesCommand(cfg))
	cmd.AddCommand(newProviderCommand(cfg, "github", "GitHub Actions, secrets, packages, and protection", []providerAction{
		{name: "runs", short: "Inspect workflow runs and jobs", readOnly: true},
		{name: "rerun", short: "Rerun a workflow run", readOnly: false},
		{name: "cancel", short: "Cancel a workflow run", readOnly: false},
		{name: "secrets", short: "Inspect or plan repository/org secret changes", readOnly: true},
		{name: "packages", short: "Inspect GHCR package ownership and permissions", readOnly: true},
		{name: "protection", short: "Inspect or plan branch protection changes", readOnly: true},
	}))
	cmd.AddCommand(newProviderCommand(cfg, "cloudflare", "Cloudflare zones, DNS, tunnels, Access, R2, and SaaS hostnames", []providerAction{
		{name: "zones", short: "Inspect the account's Cloudflare zone inventory", readOnly: true},
		{name: "zone-add-apply", short: "Create the Cloudflare zone for an apex domain", readOnly: false},
		{name: "zone-settings-apply", short: "Apply Enclii's HTTPS posture to a zone", readOnly: false},
		{name: "web-analytics-apply", short: "Turn Cloudflare's automatic Web Analytics beacon injection on or off for a zone", readOnly: false},
		{name: "dns", short: "Inspect or plan DNS record changes", readOnly: true},
		{name: "dns-apply", short: "Apply DNS record changes", readOnly: false},
		{name: "redirects", short: "Inspect a zone's Redirect Rules and forwarding Page Rules", readOnly: true},
		{name: "redirect-apply", short: "Create or replace the Redirect Rule for one host", readOnly: false},
		{name: "tunnels", short: "Inspect tunnel route inventory", readOnly: true},
		// tunnel, r2-bucket and access are the estate pages (tenant zero only):
		// with no argument each lists the account's resources of its kind.
		{name: "tunnel", short: "List the account's tunnels, or read one by UUID: connectors, configuration, routes (tenant zero only)", readOnly: true},
		{name: "tunnels-apply", short: "Reconcile junction tunnel routes to correct K8s backends", readOnly: false},
		{name: "route-delete", short: "Retire one hostname: remove its platform tunnel route and its tunnel DNS record", readOnly: false},
		{name: "access", short: "List Access applications, or read one by id: policies and the hostnames it secures (tenant zero only)", readOnly: true},
		{name: "r2", short: "Read R2 usage: operations by call type and class, hourly shape, storage", readOnly: true},
		{name: "r2-bucket", short: "List R2 buckets, or read one by name: public access, month-to-date usage, what uses it (tenant zero only)", readOnly: true},
		{name: "hostnames", short: "Inspect custom hostname verification", readOnly: true},
		{name: "credentials", short: "Inspect Cloudflare provider credential readiness", readOnly: true},
	}))
	// Porkbun credentials are per Porkbun ACCOUNT, so every command below takes
	// --tenant/--project to select which account it authenticates against. A
	// client that keeps its own registrar account (CTM/creatumundo.mx) is
	// unreachable with the estate's global key — see
	// docs/infrastructure/porkbun-tenant-credentials.md.
	cmd.AddCommand(newProviderCommand(cfg, "porkbun", "Porkbun domains, DNS fallback, renewals, and per-tenant registrar accounts", []providerAction{
		{name: "credentials", short: "Inspect which Porkbun account a scope resolves to and whether it is usable", readOnly: true},
		{name: "ping", short: "Verify the scope's Porkbun credentials against the live API", readOnly: true},
		{name: "domains", short: "Inspect domain inventory and registration state", readOnly: true},
		{name: "dns", short: "Inspect or plan Porkbun DNS fallback changes", readOnly: true},
		{name: "dns-apply", short: "Apply Porkbun DNS fallback record changes", readOnly: false},
		{name: "renewals", short: "Inspect expiry, auto-renew, and per-domain API access", readOnly: true},
		{name: "nameservers", short: "Inspect or plan nameserver changes", readOnly: true},
		{name: "nameservers-apply", short: "Apply registrar nameserver changes", readOnly: false},
		{name: "auto-renew-apply", short: "Turn registrar auto-renew on or off for a domain", readOnly: false},
	}))
	cmd.AddCommand(newProviderCommand(cfg, "resend", "Resend transactional email domains and send-test", []providerAction{
		{name: "credentials", short: "Inspect Resend API key and sender readiness", readOnly: true},
		{name: "domains", short: "List Resend domains (filter by tenant scope)", readOnly: true},
		{name: "domain", short: "Inspect a single Resend domain and DNS records", readOnly: true},
		{name: "emails", short: "List recent sent emails", readOnly: true},
		{name: "domain-add-apply", short: "Register a domain in Resend", readOnly: false},
		{name: "domain-verify-apply", short: "Trigger Resend domain verification", readOnly: false},
		{name: "domain-dns-apply", short: "Apply Resend DNS records via Cloudflare", readOnly: false},
		{name: "send-test-apply", short: "Send a test email via Resend", readOnly: false},
	}))
	// The hetzner provider is the operating organization's own estate: the
	// server answers it to tenant zero only (platform rank and membership of
	// the operating team).
	cmd.AddCommand(newProviderCommand(cfg, "hetzner", "Hetzner Robot/Cloud nodes, LB, vSwitch, and Storage Boxes (tenant zero only)", []providerAction{
		{name: "nodes", short: "Inspect server inventory, labels, taints, and capacity", readOnly: true},
		{name: "lb", short: "Inspect or plan DR load balancer fallback", readOnly: true},
		{name: "vswitch", short: "Inspect or plan vSwitch/private network changes", readOnly: true},
		{name: "storage", short: "List Storage Boxes, or read one by id: usage, snapshots, subaccounts, folders, backup streams", readOnly: true},
		{name: "storage-snapshot-apply", short: "Take a manual snapshot of a Storage Box", readOnly: false},
		{name: "storage-protection-apply", short: "Turn a Storage Box's delete protection on or off", readOnly: false},
		{name: "storage-snapshot-plan-apply", short: "Enable or change a Storage Box's automatic snapshot plan", readOnly: false},
		{name: "storage-writer-apply", short: "Give a backup stream its own Storage Box subaccount and in-cluster writer", readOnly: false},
		{name: "firewall", short: "Inspect or plan firewall changes", readOnly: true},
	}))
	return cmd
}

type providerAction struct {
	name     string
	short    string
	readOnly bool
}

func newProvidersCapabilitiesCommand(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	cmd := &cobra.Command{
		Use:   "capabilities",
		Short: "List server-supported provider capabilities",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCapabilities(cmd, cfg, "/v1/providers/capabilities", flags)
		},
	}
	addReadFlags(cmd, &flags)
	return cmd
}

func newProviderCommand(cfg *config.Config, provider, short string, actions []providerAction) *cobra.Command {
	cmd := &cobra.Command{
		Use:   provider,
		Short: short,
	}
	for _, action := range actions {
		if provider == "cloudflare" && action.name == "r2" {
			cmd.AddCommand(newProviderCloudflareR2Command(cfg))
			continue
		}
		if action.readOnly {
			cmd.AddCommand(newProviderReadCommand(cfg, provider, action.name, action.short))
		} else {
			cmd.AddCommand(newProviderActionCommand(cfg, provider, action.name, action.short))
		}
	}
	return cmd
}

func newProviderReadCommand(cfg *config.Config, provider, action, short string) *cobra.Command {
	var flags operationFlags
	cmd := &cobra.Command{
		Use:   action + " [target]",
		Short: short,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			extra := map[string]string{}
			if len(args) == 1 {
				extra["target"] = args[0]
			}
			flags.apply = false
			return runOperation(cmd, cfg, providerPath(provider, action), fmt.Sprintf("providers.%s.%s", provider, action), flags, extra)
		},
	}
	addReadFlags(cmd, &flags)
	cmd.Flags().StringVar(&flags.project, "project", "", "Enclii project slug scope")
	cmd.Flags().StringVar(&flags.service, "service", "", "Enclii service name/id scope")
	addTenantScopeFlag(cmd, &flags)
	return cmd
}

func newProviderActionCommand(cfg *config.Config, provider, action, short string) *cobra.Command {
	var flags operationFlags
	var recordType string
	var content string
	var ttl string
	var zoneDomain string
	var recordName string
	var nameservers string
	var proxied string
	var autoRenew string
	var priority string
	var replace bool
	var recipient string
	var allowRepoint []string
	var expectPlan string
	var allowPendingZone bool
	var redirectTo string
	var redirectStatus string
	var preservePath bool
	var preserveQuery bool
	var includeSubdomains bool
	var allowLiveRecords bool
	var snapshotDescription string
	var deleteProtection string
	var injection string
	var snapshotPlan snapshotPlanFlags
	var stream string
	cmd := &cobra.Command{
		Use:   action + " [target]",
		Short: short,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			extra := map[string]string{}
			if len(args) == 1 {
				extra["target"] = args[0]
			}
			if recordType != "" {
				extra["type"] = recordType
			}
			if content != "" {
				extra["content"] = content
			}
			if ttl != "" {
				extra["ttl"] = ttl
			}
			if zoneDomain != "" {
				extra["domain"] = zoneDomain
			}
			if recordName != "" {
				extra["name"] = recordName
			}
			if nameservers != "" {
				extra["nameservers"] = nameservers
			}
			if proxied != "" {
				extra["proxied"] = proxied
			}
			if autoRenew != "" {
				extra["auto_renew"] = autoRenew
			}
			if priority != "" {
				extra["priority"] = priority
			}
			if replace {
				extra["replace"] = "true"
			}
			if len(allowRepoint) > 0 {
				extra["allow_repoint"] = strings.Join(allowRepoint, ",")
			}
			if strings.TrimSpace(expectPlan) != "" {
				extra["expect_plan"] = strings.TrimSpace(expectPlan)
			}
			if allowPendingZone {
				extra["allow_pending_zone"] = "true"
			}
			if provider == "cloudflare" && action == "redirect-apply" {
				if strings.TrimSpace(redirectTo) == "" {
					return &exitcodes.ValidationError{Err: fmt.Errorf("--to is required: redirect-apply needs the URL the host redirects to, e.g. https://new.example.com")}
				}
				extra["to"] = strings.TrimSpace(redirectTo)
				if redirectStatus != "" {
					extra["status"] = redirectStatus
				}
				// Always sent, so the server never has to guess what an
				// absent value meant for a rule that changes where visitors go.
				extra["preserve_path"] = fmt.Sprintf("%t", preservePath)
				extra["preserve_query"] = fmt.Sprintf("%t", preserveQuery)
				extra["include_subdomains"] = fmt.Sprintf("%t", includeSubdomains)
				if allowLiveRecords {
					extra["allow_live_records"] = "true"
				}
			}
			if provider == "hetzner" && action == "storage-snapshot-apply" && strings.TrimSpace(snapshotDescription) != "" {
				extra["description"] = strings.TrimSpace(snapshotDescription)
			}
			if provider == "cloudflare" && action == "web-analytics-apply" {
				switch strings.ToLower(strings.TrimSpace(injection)) {
				case "on", "off":
					extra["injection"] = strings.ToLower(strings.TrimSpace(injection))
				default:
					return &exitcodes.ValidationError{Err: fmt.Errorf("--injection must be on or off")}
				}
			}
			if provider == "hetzner" && action == "storage-protection-apply" {
				switch strings.ToLower(strings.TrimSpace(deleteProtection)) {
				case "on", "off":
					extra["delete_protection"] = strings.ToLower(strings.TrimSpace(deleteProtection))
				default:
					return &exitcodes.ValidationError{Err: fmt.Errorf("--delete-protection must be on or off")}
				}
			}
			if provider == "hetzner" && action == "storage-snapshot-plan-apply" {
				if err := snapshotPlan.addArgs(cmd, extra); err != nil {
					return err
				}
			}
			if provider == "hetzner" && action == "storage-writer-apply" {
				value, err := validateWriterStream(stream)
				if err != nil {
					return err
				}
				extra["stream"] = value
			}
			if provider == "resend" && action == "send-test-apply" {
				to, err := validateSendTestRecipient(recipient)
				if err != nil {
					return err
				}
				extra["to"] = to
			}
			return runOperation(cmd, cfg, providerPath(provider, action), fmt.Sprintf("providers.%s.%s", provider, action), flags, extra)
		},
	}
	addOperationFlags(cmd, &flags)
	addTenantScopeFlag(cmd, &flags)
	if provider == "cloudflare" && action == "dns-apply" {
		cmd.Flags().StringVar(&recordType, "type", "", "DNS record type (default: CNAME)")
		cmd.Flags().StringVar(&content, "content", "", "DNS record content (default: Enclii tunnel CNAME)")
		cmd.Flags().StringVar(&proxied, "proxied", "", "Whether Cloudflare should proxy the record: true/false (default by record type)")
		// MX/SRV preference as its own field. The pre-#530 form — the number
		// typed into --content as "10 mail.example.com" — still works and is
		// still what the runbooks say; the server splits it back out. This
		// flag wins when both are given.
		cmd.Flags().StringVar(&priority, "priority", "", "MX/SRV preference, e.g. 10 (also accepted inside --content as \"10 host\"; default 10)")
		// Multiple TXT/MX/NS/SRV at one name is the normal shape, so an apply
		// that would collide ADDS a record by default. --replace is the
		// explicit, auditable way to overwrite one instead.
		cmd.Flags().BoolVar(&replace, "replace", false, "Overwrite an existing record of this type at this name instead of adding another (TXT/MX/NS/SRV)")
	}
	if provider == "cloudflare" && (action == "dns-apply" || action == "redirect-apply") {
		// The server has always accepted allow_pending_zone; without a flag
		// the only way to send it was a hand-written API request. Staging
		// ahead of a nameserver move is the case that needs it.
		cmd.Flags().BoolVar(&allowPendingZone, "allow-pending-zone", false,
			"Stage the change in a zone the registrar has not delegated yet; it stays inert until the nameservers move")
	}
	if provider == "cloudflare" && action == "redirect-apply" {
		cmd.Long = redirectApplyLong
		cmd.Flags().StringVar(&redirectTo, "to", "", "URL the host redirects to, e.g. https://new.example.com (required)")
		cmd.Flags().StringVar(&redirectStatus, "status", "", "Redirect status: 301 (default) or 302")
		cmd.Flags().BoolVar(&preservePath, "preserve-path", true, "Append the request path to the destination")
		cmd.Flags().BoolVar(&preserveQuery, "preserve-query", true, "Carry the request query string onto the destination")
		cmd.Flags().BoolVar(&includeSubdomains, "include-subdomains", false, "Also redirect every name under the host (www and the rest)")
		cmd.Flags().BoolVar(&replace, "replace", false, "Overwrite the Redirect Rule this operation wrote for this host (never a rule in another form)")
		cmd.Flags().BoolVar(&allowLiveRecords, "allow-live-records", false,
			"Allow a rule that captures DNS records which are not placeholders (names that may serve something today)")
	}
	if provider == "cloudflare" && action == "tunnels-apply" {
		cmd.Long = tunnelsApplyLong
		// Repeatable and per hostname on purpose: there is no project-wide
		// override for the repoint guard.
		cmd.Flags().StringArrayVar(&allowRepoint, "allow-repoint", nil,
			"Permit repointing this hostname away from the backend serving it now (repeat per hostname)")
		cmd.Flags().StringVar(&expectPlan, "expect-plan", "",
			"Refuse the apply unless the current plan's fingerprint matches this one (from the dry run)")
	}
	if provider == "cloudflare" && action == "route-delete" {
		cmd.Long = routeDeleteLong
		// The apply executes only the reviewed plan: it is refused without --expect-plan.
		cmd.Flags().StringVar(&expectPlan, "expect-plan", "",
			"Refuse the apply unless the current plan's fingerprint matches this one (from the dry run; required to apply)")
	}
	if provider == "hetzner" && strings.HasPrefix(action, "storage-") && strings.HasSuffix(action, "-apply") {
		// Every Storage Box apply takes the box id as the target and executes
		// only the reviewed plan: the apply is refused without --expect-plan.
		cmd.Flags().StringVar(&expectPlan, "expect-plan", "",
			"Refuse the apply unless the current plan's fingerprint matches this one (from the dry run; required to apply)")
	}
	if provider == "hetzner" && action == "storage-snapshot-apply" {
		cmd.Flags().StringVar(&snapshotDescription, "description", "", "Snapshot description (default: Enclii manual snapshot)")
	}
	if provider == "hetzner" && action == "storage-protection-apply" {
		cmd.Flags().StringVar(&deleteProtection, "delete-protection", "", "Desired delete protection: on or off (required)")
	}
	if provider == "cloudflare" && action == "web-analytics-apply" {
		cmd.Flags().StringVar(&injection, "injection", "", "Cloudflare's automatic Web Analytics beacon injection: on or off (required)")
	}
	if provider == "hetzner" && action == "storage-snapshot-plan-apply" {
		cmd.Long = snapshotPlanApplyLong
		snapshotPlan.register(cmd)
	}
	if provider == "hetzner" && action == "storage-writer-apply" {
		cmd.Long = writerApplyLong
		cmd.Flags().StringVar(&stream, "stream", "", "Backup stream to enroll: "+strings.Join(writerStreams, " or ")+" (required)")
	}
	if provider == "porkbun" && action == "dns-apply" {
		cmd.Flags().StringVar(&recordType, "type", "", "DNS record type (default: CNAME)")
		cmd.Flags().StringVar(&content, "content", "", "DNS record content (default: Enclii tunnel CNAME)")
		cmd.Flags().StringVar(&ttl, "ttl", "", "DNS TTL in seconds")
		cmd.Flags().StringVar(&zoneDomain, "domain", "", "Apex domain managed by Porkbun (derived from target if omitted)")
		cmd.Flags().StringVar(&recordName, "name", "", "Record host/subdomain (derived from target if omitted)")
	}
	if provider == "porkbun" && action == "nameservers-apply" {
		cmd.Flags().StringVar(&nameservers, "nameservers", "", "Comma or space separated authoritative nameservers")
		cmd.Flags().StringVar(&zoneDomain, "domain", "", "Apex domain managed by Porkbun (derived from target if omitted)")
	}
	if provider == "porkbun" && action == "auto-renew-apply" {
		cmd.Flags().StringVar(&autoRenew, "auto-renew", "", "Desired registrar auto-renew state: on or off (required)")
		cmd.Flags().StringVar(&zoneDomain, "domain", "", "Apex domain managed by Porkbun (derived from target if omitted)")
	}
	if provider == "resend" && action == "send-test-apply" {
		// The server reads the recipient from args.to on both the dry-run and
		// the apply path (operator_provider_resend_dns.go) and answers
		// invalid_request without it, so the CLI requires it up front.
		cmd.Flags().StringVar(&recipient, "to", "", "Recipient email address for the test message (required)")
	}
	return cmd
}

// validateSendTestRecipient checks the --to value for resend send-test-apply
// before any API call: exactly one bare address, e.g. ops@example.com. A
// display-name form or a comma-separated list is rejected rather than passed
// through, because the server sends to args.to as a single recipient.
func validateSendTestRecipient(raw string) (string, error) {
	to := strings.TrimSpace(raw)
	if to == "" {
		return "", &exitcodes.ValidationError{Err: fmt.Errorf("--to is required: send-test-apply needs a recipient email address")}
	}
	addr, err := mail.ParseAddress(to)
	if err != nil || addr.Name != "" || addr.Address != to {
		return "", &exitcodes.ValidationError{Err: fmt.Errorf("--to %q is not a single bare email address (e.g. ops@example.com)", raw)}
	}
	return to, nil
}

const tunnelsApplyLong = `Reconcile a project's junction tunnel routes against the live tunnel ingress.

Each junction's backend is derived from its service AND environment: a staging
junction targets the staging environment's namespace, never the production one.

The dry run (the default) prints the plan. Rows the repoint guard refuses are
labelled "REPOINT (blocked)" and the summary says so first:

  - an UPDATE that changes the target service or namespace of a hostname whose
    live backend is serving is a repoint, not a drift fix;
  - a route is never moved between production and another environment's
    namespace by inference.

An apply is all-or-nothing: while any row is blocked, nothing is written. Fix
the junction with "enclii ops junctions rebind" (dry run first), or permit one
intended move with --allow-repoint <hostname>. --expect-plan makes the apply
refuse unless the plan is still the one the dry run showed.

Examples:
  # Plan for a whole project (dry run)
  enclii providers cloudflare tunnels-apply --project my-project

  # Plan for one hostname (dry run)
  enclii providers cloudflare tunnels-apply app.example.com --project my-project`

const routeDeleteLong = `Retire one public hostname from the platform tunnel.

Removes every ingress rule for the hostname from the tunnel switchyard-api
routes through, and deletes the hostname's DNS records that point at that
tunnel. The catch-all rule is never touched; TXT, MX and other record types at
the name are not read or changed. Needs the platform operator rank, for the dry
run too.

The dry run (the default) prints the plan: the rules it would remove, the
records it would delete and a plan_fingerprint. The apply re-reads the same
state and executes only that plan:

  - a hostname an Enclii service or junction declares is refused: retire it
    there instead;
  - an A, AAAA or CNAME record at the name that does not point at the platform
    tunnel is refused (it serves something this operation does not own);
  - a tunnel configuration without a catch-all rule last is refused;
  - --expect-plan is required, and the apply is refused if the plan changed.

Examples:
  # Plan (dry run)
  enclii providers cloudflare route-delete old.example.com

  # Apply the reviewed plan
  enclii providers cloudflare route-delete old.example.com --apply \
    --expect-plan <plan_fingerprint> --reason "retired with the product"`

const redirectApplyLong = `Create or replace the Redirect Rule that answers for one host.

The target is the host that should redirect. The rule answers at the edge, so
the host must keep a proxied DNS record; no origin is contacted. Needs the
platform operator rank, for the dry run too.

The dry run (the default) reads the zone once and prints the plan: every
Redirect Rule already in the zone, where the new rule would land in that
ordered list, any Page Rule that already forwards the host, and the DNS
records the rule would capture. The apply executes that same plan.

  - A hostname an Enclii service declares (the host, or with
    --include-subdomains any name under it) is refused. No flag overrides it.
  - A captured A, AAAA or CNAME record that is not a placeholder (an A/AAAA
    in a documentation range or the discard prefix) is refused unless
    --allow-live-records is given.
  - The destination must be https, with a hostname (no port, no IP address)
    in a zone the platform manages.
  - The same redirect already in place is a noop, whether it is a Redirect Rule
    or a Page Rule: a second rule is never stacked on the first.
  - A different Redirect Rule for the same host is refused unless --replace is
    given, and the refusal names what would be overwritten. --replace only
    overwrites a rule in one of the two forms this operation writes; any other
    rule that names the host is refused.
  - A Page Rule that forwards the host somewhere else blocks the plan. Redirect
    Rules are evaluated first, so a new one would take the host over.

Examples:
  # Plan a redirect for one host (dry run)
  enclii providers cloudflare redirect-apply old.example.com --to https://new.example.com

  # Plan a redirect for a whole alias domain: the apex and every subdomain
  enclii providers cloudflare redirect-apply alias.example --to https://canonical.example --include-subdomains`

func providerPath(provider, action string) string {
	return fmt.Sprintf("/v1/providers/%s/%s", provider, strings.ReplaceAll(action, "_", "-"))
}
