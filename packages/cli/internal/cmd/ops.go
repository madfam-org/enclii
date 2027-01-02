package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/madfam-org/enclii/packages/cli/internal/config"
)

// NewOpsCommand creates the MADFAM operator command surface. This is the
// plan-first replacement layer for routine kubectl/Argo/Longhorn/Kyverno/ARC
// operations; direct kubectl remains break-glass until every command below is
// backed by a concrete server-side adapter.
func NewOpsCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ops",
		Short: "Operate Kubernetes, Argo, storage, policy, and runner workflows",
		Long: `Operate MADFAM infrastructure through Enclii's audited operator layer.

Mutating commands are dry-run by default. Add --apply --reason "..." to execute
once the server-side adapter supports the operation.`,
	}
	cmd.AddCommand(newOpsCapabilitiesCommand(cfg))
	inventory := &cobra.Command{Use: "inventory", Short: "Read platform inventory"}
	for action, description := range map[string]string{
		"alert-rules":   "Read evaluation health and alert counts for Loki and stalled volume expansions",
		"write-drain":   "Read aggregate write activity and expansion prerequisites without stopping writes",
		"wal-queue":     "Read pending WAL and sampled generation rate",
		"backup-space":  "Read database and spool filesystem samples",
		"backup-policy": "Observe fixed policy rehearsal resources and placement",
		"backup-dns":    "Observe DNS rehearsal resource presence without reading contents",
		"topology":      "Read the existing platform topology for placement review",
	} {
		var evidence operationFlags
		read := &cobra.Command{Use: action, Short: description, Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return runOperation(cmd, cfg, opsPath("inventory", action), "ops.inventory."+action, evidence, nil)
			}}
		addReadFlags(read, &evidence)
		inventory.AddCommand(read)
	}
	cmd.AddCommand(inventory)
	cmd.AddCommand(newOpsCapacityCommand(cfg))
	cmd.AddCommand(newOpsAppsCommand(cfg))
	cmd.AddCommand(newOpsPodsCommand(cfg))
	cmd.AddCommand(newOpsLoggingCommand(cfg))
	cmd.AddCommand(newOpsJobsCommand(cfg))
	cmd.AddCommand(newOpsStorageCommand(cfg))
	cmd.AddCommand(newOpsAddonsCommand(cfg))
	cmd.AddCommand(newOpsSecretsCommand(cfg))
	cmd.AddCommand(newOpsPolicyCommand(cfg))
	cmd.AddCommand(newOpsRunnersCommand(cfg))
	cmd.AddCommand(newOpsDomainsCommand(cfg))
	cmd.AddCommand(newOpsJunctionsCommand(cfg))
	return cmd
}

func newOpsDomainsCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "domains", Short: "Reconcile the hostnames a service declares in enclii.yaml"}
	cmd.AddCommand(newOpsDomainsReconcileCommand(cfg))
	return cmd
}

func newOpsDomainsReconcileCommand(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	var ref string
	var domain string
	cmd := &cobra.Command{
		Use:   "reconcile [service]",
		Short: "Provision every hostname declared in a service's enclii.yaml",
		Long: `Reconcile declared-vs-live hostnames for a service, server-side.

Reads the service's enclii.yaml from GitHub and, for each hostname it declares,
establishes the proxied DNS record, the tunnel route, and TLS. Idempotent: a
hostname that is already provisioned is re-asserted, not duplicated.

Every credential this needs is already held by the control plane. You supply a
service name and a reason; you never supply a Cloudflare token, a zone id, or a
tunnel id, and none is ever returned.

Examples:
  # See what is declared but not provisioned
  enclii ops domains reconcile nauta-web

  # Provision it
  enclii ops domains reconcile nauta-web \
    --apply --reason "crea-erp.madfam.io declared but never provisioned"

  # Reconcile ONE hostname, leaving every other declared hostname untouched
  enclii ops domains reconcile nauta-web --domain crea-erp.madfam.io \
    --apply --reason "route the declared but unprovisioned ERP host"

  # Reconcile against a specific commit rather than the default branch head
  enclii ops domains reconcile nauta-web --ref 1a2b3c4 --apply --reason "..."`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			extra := map[string]string{}
			if len(args) == 1 {
				extra["target"] = args[0]
			}
			if strings.TrimSpace(ref) != "" {
				extra["ref"] = strings.TrimSpace(ref)
			}
			if strings.TrimSpace(domain) != "" {
				extra["domain"] = strings.TrimSpace(domain)
			}
			return runOperation(cmd, cfg, opsPath("domains", "reconcile"), "ops.domains.reconcile", flags, extra)
		},
	}
	addOperationFlags(cmd, &flags)
	cmd.Flags().StringVar(&ref, "ref", "", "Git ref to read enclii.yaml from (default: the repository's default branch head)")
	cmd.Flags().StringVar(&domain, "domain", "", "Reconcile only this hostname; every other declared hostname is left untouched")
	return cmd
}

func newOpsCapabilitiesCommand(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	cmd := &cobra.Command{
		Use:   "capabilities",
		Short: "List server-supported ops capabilities",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCapabilities(cmd, cfg, "/v1/ops/capabilities", flags)
		},
	}
	addReadFlags(cmd, &flags)
	return cmd
}

func newOpsAppsCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "apps", Short: "Argo application workflows"}
	cmd.AddCommand(newOpsReadCommand(cfg, "apps", "status", "List or inspect Argo application status"))
	cmd.AddCommand(newOpsActionCommand(cfg, "apps", "sync", "Sync an Argo application"))
	cmd.AddCommand(newOpsActionCommand(cfg, "apps", "sync-sweep", "Sync all drifted Argo apps except known exclusions (GA O-8)"))
	cmd.AddCommand(newOpsReadCommand(cfg, "apps", "diff", "Inspect desired-vs-live application drift"))
	cmd.AddCommand(newOpsActionCommand(cfg, "apps", "retire", "Retire an Argo application without routine kubectl access"))
	cmd.AddCommand(newOpsActionCommand(cfg, "apps", "rollback", "Rollback an application to a known revision"))
	cmd.AddCommand(newOpsAppsTrackingCommand(cfg))
	cmd.AddCommand(newJanuaStagingIntentCommand(cfg))
	cmd.AddCommand(newJanuaStagingInertCommand(cfg))
	return cmd
}

func newOpsPodsCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "pods", Short: "Pod diagnosis, logs, and restarts"}
	cmd.AddCommand(newOpsReadCommand(cfg, "pods", "diagnose", "Diagnose pod scheduling, probe, image, and event issues"))
	cmd.AddCommand(newOpsPodsLogsCommand(cfg))
	cmd.AddCommand(newOpsPodsRestartCommand(cfg))
	return cmd
}

func newOpsLoggingCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "logging", Short: "Inspect platform log delivery"}
	var flags operationFlags
	delivery := &cobra.Command{
		Use:   "delivery",
		Short: "Read Fluent Bit delivery and buffer telemetry",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runOperation(cmd, cfg, opsPath("logging", "delivery"), "ops.logging.delivery", flags, nil)
		},
	}
	addReadFlags(delivery, &flags)
	cmd.AddCommand(delivery)
	return cmd
}

func newOpsPodsLogsCommand(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	var container string
	var tailLines int64 = 400
	var limitBytes int64 = 262144
	cmd := &cobra.Command{
		Use:   "logs [target]",
		Short: "Fetch pod or workload logs",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			extra := map[string]string{
				"tailLines":  fmt.Sprint(tailLines),
				"limitBytes": fmt.Sprint(limitBytes),
			}
			if len(args) == 1 {
				extra["target"] = args[0]
			}
			if strings.TrimSpace(container) != "" {
				extra["container"] = strings.TrimSpace(container)
			}
			flags.apply = false
			return runOperation(cmd, cfg, opsPath("pods", "logs"), "ops.pods.logs", flags, extra)
		},
	}
	addReadFlags(cmd, &flags)
	cmd.Flags().StringVarP(&flags.namespace, "namespace", "n", "", "Kubernetes namespace scope")
	cmd.Flags().StringVar(&flags.project, "project", "", "Enclii project slug scope")
	cmd.Flags().StringVar(&flags.service, "service", "", "Enclii service name/id scope")
	cmd.Flags().StringVar(&container, "container", "", "Container name when a pod has multiple containers")
	cmd.Flags().Int64Var(&tailLines, "tail", tailLines, "Recent log lines to request; use 0 for all lines within --limit-bytes")
	cmd.Flags().Int64Var(&limitBytes, "limit-bytes", limitBytes, "Maximum log bytes to return")
	return cmd
}

func newOpsJobsCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "jobs", Short: "CronJob inspection and audited triggers"}
	cmd.AddCommand(newOpsReadCommand(cfg, "jobs", "list", "List Kubernetes CronJobs through Enclii"))
	cmd.AddCommand(newOpsJobsSuspendCommand(cfg))
	cmd.AddCommand(newOpsJobsPauseRetiredCleanupCommand(cfg))
	cmd.AddCommand(newOpsGenerationReadCommand(cfg))
	cmd.AddCommand(newOpsActionCommand(cfg, "jobs", "trigger", "Trigger an existing CronJob once from its live template"))
	return cmd
}

func newOpsStorageCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "storage", Short: "PVC, PV, Longhorn, and object-storage workflows"}
	cmd.AddCommand(newOpsReadCommand(cfg, "storage", "volumes", "List storage volumes and health"))
	cmd.AddCommand(newOpsStorageReplicaPlacementCommand(cfg))
	cmd.AddCommand(newOpsStorageLocalDrillCommand())
	cmd.AddCommand(newOpsReadCommand(cfg, "storage", "pvc", "Inspect PVC/PV binding and attach state"))
	cmd.AddCommand(newOpsReadCommand(cfg, "storage", "longhorn", "Inspect Longhorn volume health and scheduling"))
	cmd.AddCommand(newOpsStoragePostgresBackupsCommand(cfg))
	cmd.AddCommand(newOpsReadCommand(cfg, "storage", "backup-target", "Read Longhorn's backup settings (poll interval), the backup volumes in the off-site store and the recurring jobs"))
	cmd.AddCommand(newOpsReadCommand(cfg, "storage", "r2-audit", "Audit R2 credentials: incomplete, shared, or mismatched buckets"))
	cmd.AddCommand(newOpsActionCommand(cfg, "storage", "repair-plan", "Generate or apply a storage repair plan"))
	cmd.AddCommand(newOpsActionCommand(cfg, "storage", "settings-apply", "Apply Longhorn CPU settings from helm values (GA O-5)"))
	cmd.AddCommand(newOpsStoragePruneDetachedCommand(cfg))
	cmd.AddCommand(newOpsActionCommand(cfg, "storage", "storageclass-apply", "Create missing Longhorn StorageClasses (GA storage reconcile)"))
	return cmd
}

func newOpsSecretsCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "secrets", Short: "ExternalSecrets, Vault, and secret readiness workflows"}
	cmd.AddCommand(newOpsReadCommand(cfg, "secrets", "external", "Inspect ExternalSecret readiness and target Secret shape"))
	cmd.AddCommand(newOpsReadCommand(cfg, "secrets", "vault", "Inspect Vault auth, seal, and sync readiness"))
	cmd.AddCommand(newOpsActionCommand(cfg, "secrets", "refresh", "Refresh external secret reconciliation"))
	cmd.AddCommand(newOpsActionCommand(cfg, "secrets", "sync", "Alias for ExternalSecret reconciliation refresh"))
	cmd.AddCommand(newOpsActionCommand(cfg, "secrets", "sync-sweep", "Batch refresh not-ready ExternalSecrets in GA namespaces (O-10)"))
	cmd.AddCommand(newOpsActionCommand(cfg, "secrets", "rotate", "Request an ExternalSecret rotation cutover"))
	cmd.AddCommand(newOpsSecretsVaultBackfillCommand(cfg))
	cmd.AddCommand(newOpsSecretsProvisionKalyaFeedCommand(cfg))
	cmd.AddCommand(newOpsSecretsProvisionCloudflareAnalyticsCommand(cfg))
	return cmd
}

func newOpsSecretsProvisionKalyaFeedCommand(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	var tenant string
	var consumers []string
	var kalyaOrigin string
	var rotate bool
	cmd := &cobra.Command{
		Use:   "provision-kalya-feed",
		Short: "Mint a kalya standing-feed token and file it into its consumers' Vault paths",
		Long: `Provision the kalya occupancy/capacity standing-feed credential, server-side.

Switchyard reads kalya's internal API key from Vault, asks kalya to mint a feed
token for the tenant, and writes the consumer properties into Vault. The token
is never returned by the API, never logged, and never printed here.

Idempotent: a consumer that already carries this tenant's properties is skipped
and nothing is minted. Pass --rotate to deliberately replace a live token.

Examples:
  enclii ops secrets provision-kalya-feed --tenant crea --consumers crea-map,nauta
  enclii ops secrets provision-kalya-feed --tenant crea --consumers crea-map,nauta \
    --apply --reason "wire the crea standing feed without a human handling the token"`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			extra := map[string]string{}
			if strings.TrimSpace(tenant) != "" {
				extra["tenant"] = strings.TrimSpace(tenant)
			}
			if len(consumers) > 0 {
				extra["consumers"] = strings.Join(consumers, ",")
			}
			if strings.TrimSpace(kalyaOrigin) != "" {
				extra["kalya_origin"] = strings.TrimSpace(kalyaOrigin)
			}
			if rotate {
				extra["rotate"] = "true"
			}
			return runOperation(cmd, cfg, opsPath("secrets", "provision-kalya-feed"), "ops.secrets.provision-kalya-feed", flags, extra)
		},
	}
	addOperationFlags(cmd, &flags)
	cmd.Flags().StringVar(&tenant, "tenant", "", "kalya tenant slug (e.g. crea); required")
	cmd.Flags().StringSliceVar(&consumers, "consumers", nil, "Consumers to provision: crea-map, nauta")
	cmd.Flags().StringVar(&kalyaOrigin, "kalya-origin", "", "kalya origin (default: kalya's verified service domain, else https://kalya.app)")
	cmd.Flags().BoolVar(&rotate, "rotate", false, "Mint a replacement token even when the consumers are already provisioned")
	return cmd
}

func newOpsSecretsVaultBackfillCommand(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	var vaultPath string
	cmd := &cobra.Command{
		Use:   "vault-backfill [target]",
		Short: "Backfill Vault from a Kubernetes Secret",
		Long: `Backfill a Vault KV v2 path from a live Kubernetes Secret through Enclii.

The server-side adapter requires the destination Vault path; without
--vault-path the request is dry-run-only and apply is rejected with
"missing args.vault_path".

Example:
  enclii ops secrets vault-backfill rondelio-secrets \
    --namespace rondelio --project rondelio \
    --vault-path secret/rondelio \
    --apply --reason "bootstrap Vault path before enabling ExternalSecret"`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			extra := map[string]string{}
			if len(args) == 1 {
				extra["target"] = args[0]
			}
			if strings.TrimSpace(vaultPath) != "" {
				extra["vault_path"] = strings.TrimSpace(vaultPath)
			}
			return runOperation(cmd, cfg, opsPath("secrets", "vault-backfill"), "ops.secrets.vault-backfill", flags, extra)
		},
	}
	addOperationFlags(cmd, &flags)
	cmd.Flags().StringVar(&vaultPath, "vault-path", "", "Destination Vault KV v2 path (e.g. secret/rondelio); required for --apply")
	return cmd
}

func newOpsPolicyCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "policy", Short: "Kyverno and admission policy workflows"}
	cmd.AddCommand(newOpsReadCommand(cfg, "policy", "violations", "List policy violations by namespace or workload"))
	cmd.AddCommand(newOpsReadCommand(cfg, "policy", "exceptions", "List active PolicyExceptions"))
	cmd.AddCommand(newOpsActionCommand(cfg, "policy", "waiver-plan", "Generate or apply a time-bound policy waiver plan"))
	cmd.AddCommand(newOpsActionCommand(cfg, "policy", "cosign-enable", "Label namespaces for Kyverno cosign enforce (GA O-11)"))
	return cmd
}

func newOpsRunnersCommand(cfg *config.Config) *cobra.Command {
	cmd := &cobra.Command{Use: "runners", Short: "ARC and CI runner workflows"}
	cmd.AddCommand(newOpsReadCommand(cfg, "runners", "arc", "Inspect ARC runner scale sets and ephemeral runners"))
	cmd.AddCommand(newOpsActionCommand(cfg, "runners", "drain", "Drain or pause runner capacity safely"))
	return cmd
}

func newOpsStoragePostgresBackupsCommand(cfg *config.Config) *cobra.Command {
	var flags operationFlags
	cmd := &cobra.Command{
		Use:   "postgres-backups CLUSTER --namespace NAMESPACE",
		Short: "Read CloudNativePG backup timestamps and archiving status for one cluster",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(flags.namespace) == "" || strings.TrimSpace(args[0]) == "" {
				return fmt.Errorf("a namespace and cluster name are required")
			}
			return runOperation(cmd, cfg, opsPath("storage", "postgres-backups"), "ops.storage.postgres-backups", flags, map[string]string{"target": args[0]})
		},
	}
	addReadFlags(cmd, &flags)
	cmd.Flags().StringVarP(&flags.namespace, "namespace", "n", "", "Kubernetes namespace of the database cluster")
	return cmd
}

func newOpsReadCommand(cfg *config.Config, domain, action, short string) *cobra.Command {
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
			return runOperation(cmd, cfg, opsPath(domain, action), fmt.Sprintf("ops.%s.%s", domain, action), flags, extra)
		},
	}
	addReadFlags(cmd, &flags)
	cmd.Flags().StringVarP(&flags.namespace, "namespace", "n", "", "Kubernetes namespace scope")
	cmd.Flags().StringVar(&flags.project, "project", "", "Enclii project slug scope")
	cmd.Flags().StringVar(&flags.service, "service", "", "Enclii service name/id scope")
	return cmd
}

func newOpsActionCommand(cfg *config.Config, domain, action, short string) *cobra.Command {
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
			return runOperation(cmd, cfg, opsPath(domain, action), fmt.Sprintf("ops.%s.%s", domain, action), flags, extra)
		},
	}
	addOperationFlags(cmd, &flags)
	return cmd
}

func opsPath(domain, action string) string {
	return fmt.Sprintf("/v1/ops/%s/%s", domain, strings.ReplaceAll(action, "_", "-"))
}
