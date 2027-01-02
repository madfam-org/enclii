package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

var opsCapabilities = []operatorCapability{
	{Name: "inventory", Status: "implemented", Description: "Live cluster inventory for the operator console, authorized by platform rank", Actions: []string{"topology", "applications", "volumes", "network-policies", "backup-policy", "backup-dns", "backup-space", "wal-queue", "write-drain", "alert-rules"}},
	{Name: "logging", Status: "implemented", Description: "Read fixed Fluent Bit delivery and buffer telemetry as a platform operator", Actions: []string{"delivery"}},
	{
		Name:        "apps",
		Status:      "partial",
		Description: "Argo application reads and lifecycle contracts; bind-target is an operator-only immutable target plan/apply with no Kubernetes effect; tracking declares the Argo CD 3.x annotation tracking default once in argocd-cm",
		Actions:     []string{"status", "sync", "diff", "retire", "rollback", "sync-sweep", "bind-target", "tracking"},
		Scopes:      []string{"namespace", "project", "service", "environment", "target"},
	},
	{
		Name:        "addons",
		Status:      "partial",
		Description: "Hibernate a retired, unbound managed-Postgres addon: CNPG hibernation annotation, instance pods stopped, exporter at zero; plan-hash guarded, audited, never deletes data. delete-retired offers a hibernated, unbound managed-Postgres addon to the retention-hold delete (pending_deletion; cluster and PVCs kept for the hold, never forced); plan-hash guarded, audited before the delete, idempotent. backup-credential ensures the addon backup bucket and mints a token scoped to it only, merged into Vault and never returned; plan-hash guarded, audited, idempotent. cpu-request lowers one ready managed-Postgres Cluster's CPU request to the provisioning default and keeps its plan CPU as the limit; CNPG restarts the instance; plan-hash and resourceVersion guarded, audited. memory raises one ready managed-Postgres Cluster's memory (request == limit, up to the largest plan's) so its in-container base backup is not OOMKilled; raise only, CNPG restarts the instance; plan-hash and resourceVersion guarded, audited (platform rank)",
		Actions:     []string{"hibernate", "delete-retired", "backup-credential", "cpu-request", "memory"},
		Scopes:      []string{"project", "target"},
	},
	{
		Name:        "pods",
		Status:      "partial",
		Description: "Pod diagnosis and logs reads; restart is an audited rollout restart of a Deployment, StatefulSet or DaemonSet, or the recreation of one controller-owned pod, in allowlisted namespaces only; in Enclii project namespaces only the recreation of one CloudNativePG instance pod (platform rank)",
		Actions:     []string{"diagnose", "logs", "restart"},
		Scopes:      []string{"namespace", "service", "target"},
	},
	{
		Name:        "jobs",
		Status:      "partial",
		Description: "Kubernetes CronJob reads, audited triggers, durable service-job suspension, a fixed pause for the retired ReplicaSet cleanup, and independent operator Jobs from verified runtime targets (closed API request)",
		Actions:     []string{"list", "trigger", "suspend", "run-target", "pause-retired-cleanup"},
		Scopes:      []string{"namespace", "project", "service", "environment", "target"},
	},
	{
		Name:        "storage",
		Status:      "partial",
		Description: "PVC/PV/Longhorn reads, single-cluster CloudNativePG backup observations, the Longhorn backup-target read (backup settings with the poll interval, backup volumes in the off-site store with their backup counts, recurring jobs; read-only), object-storage credential drift audit, plus attach-state and repair planning contracts",
		Actions:     []string{"volumes", "pvc", "longhorn", "backup-target", "postgres-backups", "r2-audit", "repair-plan", "settings-apply", "prune-detached", "storageclass-apply"},
		Scopes:      []string{"namespace", "target"},
	},
	{
		Name:        "secrets",
		Status:      "partial",
		Description: "ExternalSecrets and Vault readiness reads plus audited sync, rotation cutover, Vault backfill, and server-side ecosystem credential provisioning (kalya feed tokens). provision-cloudflare-analytics mints the read-only Cloudflare analytics token the R2 usage read needs, proves it can read and merges it into Vault, never returned; plan-hash guarded, audited, idempotent (platform rank)",
		Actions:     []string{"external", "vault", "refresh", "sync", "sync-sweep", "rotate", "vault-backfill", "provision-kalya-feed", "provision-cloudflare-analytics"},
		Scopes:      []string{"namespace", "project", "service", "target", "tenant"},
	},
	{
		Name:        "policy",
		Status:      "partial",
		Description: "Kyverno report and exception reads plus waiver planning contracts",
		Actions:     []string{"violations", "exceptions", "waiver-plan", "cosign-enable"},
		Scopes:      []string{"namespace", "target"},
	},
	{
		Name:        "runners",
		Status:      "partial",
		Description: "ARC runner scale-set reads plus runner drain contracts",
		Actions:     []string{"arc", "drain"},
		Scopes:      []string{"namespace", "target"},
	},
	{
		Name:        "domains",
		Status:      "partial",
		Description: "Reconcile the hostnames a service declares in enclii.yaml: DNS record, tunnel route, and TLS, idempotently and server-side with the control plane's own Cloudflare credentials",
		Actions:     []string{"reconcile"},
		Scopes:      []string{"project", "service", "target"},
	},
	{
		Name:        "junctions",
		Status:      "partial",
		Description: "Rebind a hostname's junction to the service and environment that serve it: dry-run plan by default, data only (the tunnel route follows through tunnels-apply and its repoint guard)",
		Actions:     []string{"rebind"},
		Scopes:      []string{"project", "target"},
	},
	{
		Name:        "quote-flow",
		Status:      "partial",
		Description: "Enclii-first doctor for the Selva -> Yantra4D -> Cotiza -> ForgeSight quote path",
		Actions:     []string{"verify"},
		Scopes:      []string{"project", "target"},
	},
}

var providerCapabilities = []operatorCapability{
	{
		Name:        "github",
		Status:      "partial",
		Description: "GitHub App is live; Actions, secrets, GHCR, and protection ops are contract-first",
		Actions:     []string{"runs", "rerun", "cancel", "secrets", "packages", "protection"},
		Scopes:      []string{"project", "service", "target"},
	},
	{
		Name:        "cloudflare",
		Status:      "partial",
		Description: "Tunnel/domain sync exists; r2 reads R2 usage for a bucket or the account (operations by call type and billing class, hourly shape, status codes, storage) with a read-only analytics token; redirects lists a zone's Redirect Rules and forwarding Page Rules, and redirect-apply plans and applies one Redirect Rule for one host. web-analytics-apply turns Cloudflare's Web Analytics beacon injection on or off for a zone (the zone's rum setting, then the Web Analytics site's auto_install to match; needs Zone Settings and Account Settings on the token). route-delete retires one hostname from the platform tunnel: it removes that hostname's ingress rules and deletes its tunnel DNS records, refusing names an Enclii service declares or that carry records pointing elsewhere, with the apply bound to the dry run's plan_fingerprint. The estate reads answer to tenant zero only: tunnel lists the account's tunnels or reads one by UUID (connectors, configuration, routes and what declares them), r2-bucket lists the buckets or reads one by name (public access, month-to-date usage against the free allowance, what uses it), and access lists the Access applications or reads one by id (policies, the hostnames it secures and what serves them), each against Cloudflare's published limits. DNS, SaaS hostname, and credential-readiness ops are contract-first",
		Actions:     []string{"zones", "zone-add-apply", "zone-settings-apply", "web-analytics-apply", "dns", "dns-apply", "redirects", "redirect-apply", "tunnels", "tunnel", "tunnels-apply", "route-delete", "access", "r2", "r2-bucket", "hostnames", "credentials"},
		Scopes:      []string{"project", "service", "target"},
	},
	{
		Name:        "porkbun",
		Status:      "partial",
		Description: "Domain inventory, DNS fallback create, renewals, auto-renew, and nameserver ops — per-tenant or MADFAM registrar account",
		Actions:     []string{"ping", "credentials", "domains", "dns", "dns-apply", "renewals", "nameservers", "nameservers-apply", "auto-renew-apply"},
		// tenant/project select WHICH Porkbun account the operation
		// authenticates against; see porkbun_credential_scope.go.
		Scopes: []string{"target", "tenant", "project"},
	},
	{
		Name:        "resend",
		Status:      "partial",
		Description: "Transactional email domains, DNS orchestration via Cloudflare, and send-test",
		Actions:     []string{"credentials", "domains", "domain", "emails", "domain-add-apply", "domain-verify-apply", "domain-dns-apply", "send-test-apply"},
		Scopes:      []string{"project", "service", "target", "tenant"},
	},
	{
		Name:        "hetzner",
		Status:      "partial",
		Description: "The operating organization's own estate, answering to tenant zero only (platform rank and membership of the operating team). storage reads the Storage Boxes of the token's project, or one box by id (usage against quota, snapshots, subaccounts, top-level folders, and per backup stream whether a writer points at the box), with a read-only Hetzner token from Vault; storage-snapshot-apply takes a manual snapshot, storage-protection-apply turns delete protection on or off and storage-snapshot-plan-apply enables or changes the automatic snapshot plan (never one that would delete existing snapshots) and storage-writer-apply gives a backup stream (pgbackrest, cluster-state, labspace-archives) its own subaccount with a server-generated password and key kept in Vault, each plan-fingerprint guarded and run with a separate read-and-write token. Robot/Cloud nodes, load balancers, vSwitch and firewall ops are contract-first",
		Actions:     []string{"nodes", "lb", "vswitch", "storage", "storage-snapshot-apply", "storage-protection-apply", "storage-snapshot-plan-apply", "storage-writer-apply", "firewall"},
		Scopes:      []string{"target"},
	},
}

// GetOpsCapabilities returns the operator workflow contract supported by this
// Switchyard API build. Capability status is explicit so Selva can distinguish
// live adapters from contract-only surfaces.
func (h *Handler) GetOpsCapabilities(c *gin.Context) {
	c.JSON(http.StatusOK, operatorCapabilitiesResponse{Capabilities: opsCapabilities})
}

// GetProviderCapabilities returns the external-provider workflow contract.
func (h *Handler) GetProviderCapabilities(c *gin.Context) {
	c.JSON(http.StatusOK, operatorCapabilitiesResponse{Capabilities: providerCapabilities})
}
