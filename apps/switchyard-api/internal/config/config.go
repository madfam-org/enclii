package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

type Config struct {
	Environment string
	Port        string
	DatabaseURL string
	LogLevel    logrus.Level

	// Container Registry
	Registry         string
	RegistryUsername string
	RegistryPassword string

	// Authentication Mode
	AuthMode string // "local" (default) or "oidc"

	// OIDC Configuration
	OIDCIssuer           string
	OIDCClientID         string
	OIDCClientSecret     string
	OIDCRedirectURL      string
	PostLoginRedirectURL string // URL to redirect to after successful OIDC login (e.g., UI callback)

	// External Token Validation (for CLI/API direct access)
	ExternalJWKSURL      string // JWKS URL for validating external tokens (e.g., Janua)
	ExternalIssuer       string // Expected issuer for external tokens
	ExternalJWKSCacheTTL int    // Cache TTL in seconds for external JWKS

	// Token Expiration Settings
	AccessTokenExpireMinutes int // Access token lifetime in minutes (default: 15, set to 480 for 8 hours)
	RefreshTokenExpireDays   int // Refresh token lifetime in days (default: 7)

	// Janua Integration (for OAuth token retrieval)
	JanuaAPIURL string // Base URL for Janua API (e.g., https://api.janua.dev)

	// Consolidated Audit Surface (P1.5)
	// JanuaAdminToken: machine token used to pull session audit rows from
	// Janua's /api/v1/audit-logs endpoint (admin-only). When empty the
	// audit aggregator skips the Janua source and the UI shows a gap.
	//
	// Also required by self-serve signup (P3.2) when SignupEnabled is true:
	// the GitHub-link step calls Janua's admin-authenticated on-behalf OAuth
	// endpoints with this token. Load() fails fast if SignupEnabled=true and
	// this is unset — see the SignupEnabled validation below.
	JanuaAdminToken string
	// NexusAPIURL: base URL for selva-office nexus-api. Used by the
	// audit aggregator to pull the 4 Selva RFC ledgers.
	NexusAPIURL string
	// NexusAPIToken: shared-secret worker token for nexus-api (matches
	// selva-office's WORKER_API_TOKEN). When empty, aggregator skips nexus.
	NexusAPIToken string

	// Kubernetes
	KubeConfig  string
	KubeContext string

	// Build Configuration
	BuildkitAddr  string
	BuildTimeout  int
	BuildWorkDir  string // Directory for cloning repositories during builds
	BuildCacheDir string // Directory for buildpack layer cache

	// Build Mode (in-process vs roundhouse worker)
	BuildMode        string // "in-process" (default) or "roundhouse"
	RoundhouseURL    string // URL of roundhouse worker (e.g., http://roundhouse:8080)
	RoundhouseAPIKey string // API key for authenticating with roundhouse
	SelfURL          string // This service's URL for callbacks (e.g., http://switchyard-api:4200)

	// Billing Proxy (Switchyard -> Waybill)
	WaybillBaseURL        string // Base URL of the Waybill service, e.g. http://waybill:8080
	WaybillInternalAPIKey string // Optional internal API key forwarded as X-API-Key

	// Native MCP (RFC 0051): POST /mcp, off unless ENCLII_MCP_ENABLED (mcp.go).
	MCP MCPConfig

	// The signed project inventory is unmounted by default.
	AssignedProjects AssignedProjectsConfig

	// Dhanam Billing Federation (checkout relay — mirrors janua#453)
	DhanamFederationURL string // ENCLII_DHANAM_FEDERATION_URL — Dhanam federation API origin (e.g. https://api.dhan.am). Empty disables the relay (fails closed 503).
	FederationAPIToken  string // FEDERATION_API_TOKEN — ecosystem-shared bearer for Dhanam customer-federation calls. Empty disables the relay (fails closed 503).

	// Provenance / PR Approval
	GitHubToken                string // GitHub API token for PR verification
	GitHubWebhookSecret        string // Secret for verifying GitHub webhook signatures
	GitHubWebhookBuildsEnabled bool   // Allow GitHub push webhooks to create Roundhouse builds

	// ArgoCD Integration
	ArgocdWebhookSecret           string
	ArgocdRegistrationMode        string // "runtime" (default zero-touch reconciliation) or "gitops" (legacy Enclii config write)
	AllowLegacyGitOpsRegistration bool   // Explicit break-glass gate for legacy Enclii repo ArgoCD writes
	ArgocdNamespace               string // Namespace containing ArgoCD Application CRs (default: argocd)

	// ArgoCD Application poller (GitOps deploy-tracking fallback, enclii#324).
	// Ships dark: disabled unless ArgocdPollerEnabled is set. When enabled the
	// poller lists ArgoCD Applications every ArgocdPollInterval and reconciles
	// release/deployment/activity records from status.sync.revision +
	// status.summary.images, independent of the notifications webhook, so
	// GitOps services keep reporting even when the push channel goes quiet.
	ArgocdPollerEnabled bool   // ENCLII_ARGOCD_POLLER_ENABLED (default false)
	ArgocdPollInterval  string // ENCLII_ARGOCD_POLL_INTERVAL — Go duration (default "3m")

	// Timetable reconciler (cron + one-off jobs created via `enclii jobs`).
	// Reconciles cron_jobs/one_off_jobs DB records into k8s CronJob/Job resources
	// on a 30s loop. Defaults ON — without it, `enclii jobs create` persists a row
	// that nothing ever executes. Flag exists only as a break-glass off switch.
	TimetableReconcilerEnabled bool // ENCLII_TIMETABLE_RECONCILER_ENABLED (default true)

	// Pgbouncer userlist drift checker (availability remediation Tier 0.6).
	// Runs the read-only ReconcileUserlist detector (enclii#436) every 5
	// minutes and exports enclii_pgbouncer_userlist_* metrics for alerting.
	// Defaults ON — without it, a hand-applied userlist edit silently drops
	// login roles from the pooler with no page, the exact 2026-08-24 outage
	// class (fortuna/bloom-scroll/ceq hard-down for days). Flag exists only
	// as a break-glass off switch.
	PgbouncerDriftCheckEnabled bool // ENCLII_PGBOUNCER_DRIFT_CHECK_ENABLED (default true)

	// Tunnel-route post-write canary. After the domain provisioner writes or
	// changes a cloudflared ingress rule, it dials the backend it just pointed
	// the hostname at and reverts the rule if nothing answers. Defaults ON —
	// without it, a rule rewritten onto a dead backend stays live and silent,
	// the 2026-08-27 janua outage class (eight hostnames including
	// auth.madfam.io repointed at a Service that does not exist; all ecosystem
	// SSO down). The probe only runs when a rule is actually written, which in
	// steady state is close to never. Flag exists as a break-glass off switch
	// and so unit tests can write rules without dialing anything.
	TunnelRouteCanaryEnabled bool // ENCLII_TUNNEL_ROUTE_CANARY_ENABLED (default true)

	// Where the canary asks its question from. Set, the canary does not dial
	// the backend itself: it asks cloudflared-probe's on-demand check
	// (infra/cloudflared-probe/reach.py), which runs in cloudflared's
	// namespace under cloudflared's NetworkPolicy identity, so its answer is
	// the one cloudflared would get. Empty, the canary dials from this pod,
	// which a tenant that admits only `cloudflare-tunnel` refuses (ceq and
	// asset-shells, 2026-12-07: rules withdrawn that cloudflared could use).
	// The token file is a projected ServiceAccount token whose audience is the
	// probe's; it is read on every check because the kubelet rotates it.
	TunnelCanaryProbeURL       string // ENCLII_TUNNEL_CANARY_PROBE_URL (default empty: dial from this pod)
	TunnelCanaryProbeTokenPath string // ENCLII_TUNNEL_CANARY_PROBE_TOKEN_PATH

	// Status ConfigMap Projection
	StatusProjectionMode              string // "runtime" (default zero-touch ConfigMap projection) or "gitops" (legacy Enclii config commit)
	AllowLegacyGitOpsStatusProjection bool   // Explicit break-glass gate for legacy Enclii repo status commits
	StatusConfigNamespace             string // Namespace containing status-config-{enclii,madfam} (default: enclii)

	// Compliance Webhooks
	ComplianceWebhooksEnabled bool
	VantaWebhookURL           string
	DrataWebhookURL           string

	// Secret Rotation (Vault)
	SecretRotationEnabled bool
	VaultAddress          string
	VaultToken            string
	VaultNamespace        string
	VaultPollInterval     int // Seconds

	// Redis Cache (for session revocation)
	RedisHost     string
	RedisPort     int
	RedisPassword string

	// Session Revocation Fail Mode (SOC 2 compliance)
	// "closed" = deny access when Redis unavailable (secure default for production)
	// "open" = allow access when Redis unavailable (for development/availability)
	SessionRevocationFailMode string

	// Redis Sentinel (for HA failover - activate when multi-node cluster is deployed)
	RedisSentinelEnabled    bool     // Enable Sentinel failover mode
	RedisSentinelAddrs      []string // Sentinel addresses (e.g., ["redis-0:26379", "redis-1:26379", "redis-2:26379"])
	RedisSentinelMasterName string   // Sentinel master name (default: "enclii-master")

	// Cloudflare Integration (for domain status sync)
	CloudflareAPIToken  string
	CloudflareAccountID string
	CloudflareZoneID    string
	CloudflareTunnelID  string

	// Cloudflare for SaaS (client-owned domains that do NOT delegate their
	// nameservers to us). Both must be set to enable the custom-hostname
	// provisioning path; when empty, domain provisioning keeps using the
	// zone+CNAME path exactly as before.
	//
	// CloudflareFallbackOriginZoneID is the zone id of a zone we own that is
	// configured with a Cloudflare for SaaS fallback origin.
	// CloudflareFallbackOriginHostname is the hostname clients CNAME to
	// (e.g. "proxy.enclii.dev"); it must resolve inside that zone.
	CloudflareFallbackOriginZoneID   string
	CloudflareFallbackOriginHostname string

	PorkbunAPIKey       string
	PorkbunSecretAPIKey string
	PorkbunAPIBaseURL   string

	// Provisioning (for onboarding pipeline)
	PostgresAdminURL string // Superuser connection string for provisioning databases

	// Serverless Functions
	FunctionBaseDomain string // Base domain for functions (default: fn.enclii.dev)

	// Data API (auto-generated REST over managed Postgres, PostgREST)
	DataAPIBaseDomain string // Base domain for addon data-APIs (default: data.enclii.dev)

	// Database Pool Configuration
	DBPoolSize int // Maximum number of database connections (default: 25)

	// Cache Configuration
	CacheTTLSeconds int // Cache TTL in seconds (default: 3600)

	// Rate Limiting Configuration
	RateLimitRequestsPerMinute int  // Max requests per minute (default: 1000)
	RateLimitEnabled           bool // Enable rate limiting (default: true)

	// Request Size Limits
	MaxRequestSizeBytes int64 // Maximum request body size in bytes (default: 10MB)

	// WebSocket Configuration
	WebSocketAllowedOrigins []string // Allowed origins for WebSocket connections (comma-separated)

	// Profiling
	ProfilingEnabled bool // Enable pprof profiling endpoints (default: false)

	// Admin Configuration
	AdminEmails []string // Comma-separated list of admin email addresses

	// Email Configuration (for transactional emails like invitations)
	EmailAPIKey      string // RESEND_API_KEY - Resend API key for sending emails
	EmailFromAddress string // EMAIL_FROM_ADDRESS - From email address (default: noreply@enclii.dev)
	EmailFromName    string // EMAIL_FROM_NAME - From name (default: Enclii)
	AppBaseURL       string // APP_BASE_URL - Base URL for app links in emails (default: https://app.enclii.dev)

	// Enclii Repo Coordinates (legacy ArgoCD registration write path)
	EncliiRepoOwner string // ENCLII_ENCLII_REPO_OWNER - GitHub owner for Enclii repo (default: madfam-org)
	EncliiRepoName  string // ENCLII_ENCLII_REPO_NAME - GitHub repo name (default: enclii)

	// Loki — P2.1 in-UI log tail source. Defaults to the in-cluster
	// DNS name at loki.monitoring.svc.cluster.local:3100 (installed by
	// Fluent Bit → Loki Helm stack). Empty disables the /v1/services/:id/logs
	// endpoints; UI degrades cleanly to a "logs unavailable" state.
	LokiURL string
	// LokiQueryBudgetPerMinute — per-caller token bucket rate for Loki
	// query_range calls. Default 32/min matches Vercel/Railway parity.
	LokiQueryBudgetPerMinute int
	LokiQueryBudgetBurst     int
	// LoggingDeliveryPrometheusURL is empty unless the operator delivery readback is wired.
	LoggingDeliveryPrometheusURL string

	// Outbound Lifecycle Webhooks (P2.3)
	// WebhookMasterKeyB64 is a base64-encoded 32-byte key used to
	// AES-256-GCM encrypt per-subscription signing secrets at rest.
	// When unset, the entire outbound-webhook feature is disabled.
	WebhookMasterKeyB64 string
	// WebhookWorkerPool sizes the background delivery goroutine pool
	// (default 5).
	WebhookWorkerPool int

	// Tenant Data Export (P3.6)
	// R2 storage client credentials. Shared with the backups stream but
	// segregated by bucket + prefix. When any of these are empty the
	// tenant export service is left unwired and the /exports endpoints
	// return 503 — consistent with how other optional surfaces degrade.
	TenantExportR2AccountID       string
	TenantExportR2AccessKeyID     string
	TenantExportR2AccessKeySecret string
	TenantExportR2Bucket          string // default "enclii-backups"
	TenantExportR2Prefix          string // default "tenant-exports"

	// Self-Serve Signup (P3.2 Sprint 1)
	// SignupEnabled gates the entire /v1/signup surface. Default false
	// so the feature is invisible until an operator explicitly flips it.
	// When false, all /v1/signup endpoints return 404. When true, also
	// requires ENCLII_JANUA_ADMIN_TOKEN (Load() fails fast otherwise) —
	// see JanuaAdminToken.
	SignupEnabled bool
	// SelfServiceAPIBaseURL is the public-facing URL the OAuth callback
	// bounces to (e.g. https://api.enclii.dev). Defaults to SelfURL.
	SelfServiceAPIBaseURL string
}

func Load() (*Config, error) {
	viper.AutomaticEnv()
	viper.SetEnvPrefix("ENCLII")
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))

	// Set defaults for development ONLY
	// SECURITY WARNING: These defaults are for local development only.
	// Production deployments MUST override these via environment variables.
	// Port 4200 per PORT_ALLOCATION.md in solarpunk-foundry (Enclii block: 4200-4299)
	viper.SetDefault("environment", "development")
	viper.SetDefault("port", "4200")
	// SEC-001: No hardcoded credentials - DATABASE_URL must be provided via environment
	// For development, set: ENCLII_DATABASE_URL=postgres://user:pass@localhost:5432/enclii_dev?sslmode=disable
	// For production, use: ENCLII_DATABASE_URL=postgres://user:pass@host:5432/enclii?sslmode=require
	viper.SetDefault("database-url", "")
	viper.SetDefault("log-level", "info")
	viper.SetDefault("registry", "ghcr.io/madfam-org")
	viper.SetDefault("registry-username", "")
	viper.SetDefault("registry-password", "")
	viper.SetDefault("auth-mode", "local") // Default to local bootstrap mode
	viper.SetDefault("oidc-issuer", "http://localhost:5556")
	viper.SetDefault("oidc-client-id", "enclii")
	viper.SetDefault("oidc-client-secret", "")
	viper.SetDefault("oidc-redirect-url", "http://localhost:4200/v1/auth/callback")
	viper.SetDefault("post-login-redirect-url", "")            // Empty = return JSON (for API clients)
	viper.SetDefault("external-jwks-url", "")                  // Empty = disabled
	viper.SetDefault("external-issuer", "")                    // Expected issuer for external tokens
	viper.SetDefault("external-jwks-cache-ttl", 300)           // 5 minutes default
	viper.SetDefault("access-token-expire-minutes", 15)        // 15 minutes default (set to 480 for 8 hours)
	viper.SetDefault("refresh-token-expire-days", 7)           // 7 days default
	viper.SetDefault("janua-api-url", "https://api.janua.dev") // Janua API for OAuth tokens
	viper.SetDefault("janua-admin-token", "")                  // ENCLII_JANUA_ADMIN_TOKEN — audit aggregator; REQUIRED when signup-enabled=true
	viper.SetDefault("nexus-api-url", "")                      // NEXUS_API_URL — audit aggregator only
	viper.SetDefault("nexus-api-token", "")                    // NEXUS_API_TOKEN — audit aggregator only
	viper.SetDefault("kube-config", os.Getenv("HOME")+"/.kube/config")
	viper.SetDefault("kube-context", "kind-enclii")
	viper.SetDefault("buildkit-addr", "docker://")
	viper.SetDefault("build-timeout", 1800) // 30 minutes
	viper.SetDefault("build-work-dir", "/tmp/enclii-builds")
	viper.SetDefault("build-cache-dir", "/var/cache/enclii-buildpacks")
	viper.SetDefault("build-mode", "in-process")               // "in-process" or "roundhouse"
	viper.SetDefault("roundhouse-url", "http://roundhouse")    // Roundhouse worker URL (K8s service on port 80)
	viper.SetDefault("roundhouse-api-key", "")                 // API key for roundhouse
	viper.SetDefault("self-url", "http://switchyard-api:4200") // This service's URL for callbacks
	viper.SetDefault("waybill-base-url", "")                   // Empty disables the billing proxy
	viper.SetDefault("waybill-internal-api-key", "")           // Optional Waybill internal API key
	viper.SetDefault("dhanam-federation-url", "")              // Empty disables the Dhanam checkout relay (fails closed 503)
	viper.SetDefault("federation-api-token", "")               // FEDERATION_API_TOKEN — ecosystem-shared bearer (fails closed when empty)
	// FEDERATION_API_TOKEN is the ecosystem-shared secret name (no ENCLII_ prefix),
	// so bind it explicitly; AutomaticEnv's prefix would otherwise look for
	// ENCLII_FEDERATION_API_TOKEN. Both names are accepted, FEDERATION_API_TOKEN first.
	_ = viper.BindEnv("federation-api-token", "FEDERATION_API_TOKEN", "ENCLII_FEDERATION_API_TOKEN")
	viper.SetDefault("github-webhook-secret", "")            // Webhook disabled until secret configured
	viper.SetDefault("github-webhook-builds-enabled", false) // Roundhouse push-builds are opt-in
	viper.SetDefault("argocd-webhook-secret", "")
	viper.SetDefault("argocd-registration-mode", "runtime") // "runtime" or legacy "gitops"
	viper.SetDefault("allow-legacy-gitops-registration", false)
	viper.SetDefault("argocd-namespace", "argocd")
	viper.SetDefault("argocd-poller-enabled", false)        // ENCLII_ARGOCD_POLLER_ENABLED — ships dark
	viper.SetDefault("argocd-poll-interval", "3m")          // ENCLII_ARGOCD_POLL_INTERVAL — Go duration
	viper.SetDefault("timetable-reconciler-enabled", true)  // ENCLII_TIMETABLE_RECONCILER_ENABLED — jobs runner, on by default
	viper.SetDefault("pgbouncer-drift-check-enabled", true) // ENCLII_PGBOUNCER_DRIFT_CHECK_ENABLED — userlist drift checker, on by default
	viper.SetDefault("tunnel-route-canary-enabled", true)   // ENCLII_TUNNEL_ROUTE_CANARY_ENABLED — post-write tunnel-route probe + revert, on by default
	viper.SetDefault("tunnel-canary-probe-url", "")         // ENCLII_TUNNEL_CANARY_PROBE_URL — ask cloudflared-probe instead of dialling from this pod
	viper.SetDefault("tunnel-canary-probe-token-path", "/var/run/secrets/tokens/cloudflared-probe/token")
	viper.SetDefault("status-projection-mode", "runtime") // "runtime" or legacy "gitops"
	viper.SetDefault("allow-legacy-gitops-status-projection", false)
	viper.SetDefault("status-config-namespace", "enclii")
	viper.SetDefault("compliance-webhooks-enabled", false)
	viper.SetDefault("secret-rotation-enabled", false)
	viper.SetDefault("vault-poll-interval", 60) // Poll every 60 seconds
	viper.SetDefault("redis-host", "localhost")
	viper.SetDefault("redis-port", 6379)
	viper.SetDefault("redis-password", "")
	viper.SetDefault("session-revocation-fail-mode", "closed") // SOC 2: fail-closed by default
	viper.SetDefault("redis-sentinel-enabled", false)
	viper.SetDefault("redis-sentinel-addrs", "") // Comma-separated: "redis-0:26379,redis-1:26379,redis-2:26379"
	viper.SetDefault("redis-sentinel-master-name", "enclii-master")
	viper.SetDefault("cloudflare-api-token", "")
	viper.SetDefault("cloudflare-account-id", "")
	viper.SetDefault("cloudflare-zone-id", "")
	viper.SetDefault("cloudflare-tunnel-id", "")
	// ENCLII_CLOUDFLARE_FALLBACK_ORIGIN_ZONE_ID / _HOSTNAME — Cloudflare for
	// SaaS. Empty disables the custom-hostname path cleanly.
	viper.SetDefault("cloudflare-fallback-origin-zone-id", "")
	viper.SetDefault("cloudflare-fallback-origin-hostname", "")
	viper.SetDefault("porkbun-api-key", "")
	viper.SetDefault("porkbun-secret-api-key", "")
	viper.SetDefault("porkbun-api-base-url", "https://api.porkbun.com/api/json/v3")
	viper.SetDefault("function-base-domain", "fn.enclii.dev")
	viper.SetDefault("data-api-base-domain", "data.enclii.dev")

	// K8s environment variable defaults (wired from infra/k8s docs)
	viper.SetDefault("db-pool-size", 25)                                                                                // DB_POOL_SIZE
	viper.SetDefault("cache-ttl-seconds", 3600)                                                                         // CACHE_TTL_SECONDS (1 hour)
	viper.SetDefault("rate-limit-requests-per-minute", 1000)                                                            // RATE_LIMIT_REQUESTS_PER_MINUTE
	viper.SetDefault("rate-limit-enabled", true)                                                                        // RATE_LIMIT_ENABLED
	viper.SetDefault("max-request-size-bytes", int64(10485760))                                                         // MAX_REQUEST_SIZE (10MB)
	viper.SetDefault("websocket-allowed-origins", "http://localhost:3000,http://localhost:4201,https://app.enclii.dev") // WS_ALLOWED_ORIGINS (comma-separated)
	viper.SetDefault("profiling-enabled", false)                                                                        // ENABLE_PROFILING
	viper.SetDefault("admin-emails", "")                                                                                // ADMIN_EMAILS (comma-separated)

	// Email configuration
	viper.SetDefault("resend-api-key", "")                       // RESEND_API_KEY
	viper.SetDefault("email-from-address", "noreply@enclii.dev") // EMAIL_FROM_ADDRESS
	viper.SetDefault("email-from-name", "Enclii")                // EMAIL_FROM_NAME
	viper.SetDefault("app-base-url", "https://app.enclii.dev")   // APP_BASE_URL

	// Enclii repo coordinates (legacy ArgoCD registration write path)
	viper.SetDefault("enclii-repo-owner", "madfam-org") // ENCLII_ENCLII_REPO_OWNER
	viper.SetDefault("enclii-repo-name", "enclii")      // ENCLII_ENCLII_REPO_NAME

	// Loki (P2.1 in-UI log tail). Empty disables the feature cleanly.
	viper.SetDefault("loki-url", "http://loki.monitoring.svc.cluster.local:3100")
	viper.SetDefault("loki-query-budget-per-minute", 32) // per-caller
	viper.SetDefault("loki-query-budget-burst", 8)
	viper.SetDefault("logging-delivery-prometheus-url", "")

	// Outbound lifecycle webhooks (P2.3)
	viper.SetDefault("webhook-master-key", "") // ENCLII_WEBHOOK_MASTER_KEY — base64 32-byte; empty disables feature
	viper.SetDefault("webhook-worker-pool", 5) // ENCLII_WEBHOOK_WORKER_POOL — goroutine count

	// Self-serve signup (P3.2 Sprint 1). Disabled by default — operator
	// flips ENCLII_SIGNUP_ENABLED=true once the companion Janua changes
	// and Resend templates are live.
	viper.SetDefault("signup-enabled", false)
	viper.SetDefault("self-service-api-base-url", "") // empty => fall back to self-url

	// Parse log level
	logLevelStr := viper.GetString("log-level")
	logLevel, err := logrus.ParseLevel(logLevelStr)
	if err != nil {
		return nil, err
	}

	config := &Config{
		Environment:                       viper.GetString("environment"),
		Port:                              viper.GetString("port"),
		DatabaseURL:                       viper.GetString("database-url"),
		LogLevel:                          logLevel,
		Registry:                          viper.GetString("registry"),
		RegistryUsername:                  viper.GetString("registry-username"),
		RegistryPassword:                  viper.GetString("registry-password"),
		AuthMode:                          viper.GetString("auth-mode"),
		OIDCIssuer:                        viper.GetString("oidc-issuer"),
		OIDCClientID:                      viper.GetString("oidc-client-id"),
		OIDCClientSecret:                  viper.GetString("oidc-client-secret"),
		OIDCRedirectURL:                   viper.GetString("oidc-redirect-url"),
		PostLoginRedirectURL:              viper.GetString("post-login-redirect-url"),
		ExternalJWKSURL:                   viper.GetString("external-jwks-url"),
		ExternalIssuer:                    viper.GetString("external-issuer"),
		ExternalJWKSCacheTTL:              viper.GetInt("external-jwks-cache-ttl"),
		AccessTokenExpireMinutes:          viper.GetInt("access-token-expire-minutes"),
		RefreshTokenExpireDays:            viper.GetInt("refresh-token-expire-days"),
		JanuaAPIURL:                       viper.GetString("janua-api-url"),
		JanuaAdminToken:                   viper.GetString("janua-admin-token"),
		NexusAPIURL:                       viper.GetString("nexus-api-url"),
		NexusAPIToken:                     viper.GetString("nexus-api-token"),
		KubeConfig:                        viper.GetString("kube-config"),
		KubeContext:                       viper.GetString("kube-context"),
		BuildkitAddr:                      viper.GetString("buildkit-addr"),
		BuildTimeout:                      viper.GetInt("build-timeout"),
		BuildWorkDir:                      viper.GetString("build-work-dir"),
		BuildCacheDir:                     viper.GetString("build-cache-dir"),
		BuildMode:                         viper.GetString("build-mode"),
		RoundhouseURL:                     viper.GetString("roundhouse-url"),
		RoundhouseAPIKey:                  viper.GetString("roundhouse-api-key"),
		SelfURL:                           viper.GetString("self-url"),
		WaybillBaseURL:                    viper.GetString("waybill-base-url"),
		WaybillInternalAPIKey:             viper.GetString("waybill-internal-api-key"),
		DhanamFederationURL:               viper.GetString("dhanam-federation-url"),
		FederationAPIToken:                viper.GetString("federation-api-token"),
		GitHubToken:                       viper.GetString("github-token"),
		GitHubWebhookSecret:               viper.GetString("github-webhook-secret"),
		GitHubWebhookBuildsEnabled:        viper.GetBool("github-webhook-builds-enabled"),
		ArgocdWebhookSecret:               viper.GetString("argocd-webhook-secret"),
		ArgocdRegistrationMode:            viper.GetString("argocd-registration-mode"),
		AllowLegacyGitOpsRegistration:     viper.GetBool("allow-legacy-gitops-registration"),
		ArgocdNamespace:                   viper.GetString("argocd-namespace"),
		ArgocdPollerEnabled:               viper.GetBool("argocd-poller-enabled"),
		TimetableReconcilerEnabled:        viper.GetBool("timetable-reconciler-enabled"),
		PgbouncerDriftCheckEnabled:        viper.GetBool("pgbouncer-drift-check-enabled"),
		TunnelRouteCanaryEnabled:          viper.GetBool("tunnel-route-canary-enabled"),
		TunnelCanaryProbeURL:              viper.GetString("tunnel-canary-probe-url"),
		TunnelCanaryProbeTokenPath:        viper.GetString("tunnel-canary-probe-token-path"),
		ArgocdPollInterval:                viper.GetString("argocd-poll-interval"),
		StatusProjectionMode:              viper.GetString("status-projection-mode"),
		AllowLegacyGitOpsStatusProjection: viper.GetBool("allow-legacy-gitops-status-projection"),
		StatusConfigNamespace:             viper.GetString("status-config-namespace"),
		ComplianceWebhooksEnabled:         viper.GetBool("compliance-webhooks-enabled"),
		VantaWebhookURL:                   viper.GetString("vanta-webhook-url"),
		DrataWebhookURL:                   viper.GetString("drata-webhook-url"),
		SecretRotationEnabled:             viper.GetBool("secret-rotation-enabled"),
		VaultAddress:                      viper.GetString("vault-address"),
		VaultToken:                        viper.GetString("vault-token"),
		VaultNamespace:                    viper.GetString("vault-namespace"),
		VaultPollInterval:                 viper.GetInt("vault-poll-interval"),
		RedisHost:                         viper.GetString("redis-host"),
		RedisPort:                         viper.GetInt("redis-port"),
		RedisPassword:                     viper.GetString("redis-password"),
		SessionRevocationFailMode:         viper.GetString("session-revocation-fail-mode"),
		RedisSentinelEnabled:              viper.GetBool("redis-sentinel-enabled"),
		RedisSentinelAddrs:                parseCommaSeparatedList(viper.GetString("redis-sentinel-addrs")),
		RedisSentinelMasterName:           viper.GetString("redis-sentinel-master-name"),
		CloudflareAPIToken:                viper.GetString("cloudflare-api-token"),
		CloudflareAccountID:               viper.GetString("cloudflare-account-id"),
		CloudflareZoneID:                  viper.GetString("cloudflare-zone-id"),
		CloudflareTunnelID:                viper.GetString("cloudflare-tunnel-id"),
		CloudflareFallbackOriginZoneID:    viper.GetString("cloudflare-fallback-origin-zone-id"),
		CloudflareFallbackOriginHostname:  viper.GetString("cloudflare-fallback-origin-hostname"),
		PorkbunAPIKey:                     viper.GetString("porkbun-api-key"),
		PorkbunSecretAPIKey:               viper.GetString("porkbun-secret-api-key"),
		PorkbunAPIBaseURL:                 viper.GetString("porkbun-api-base-url"),
		PostgresAdminURL:                  viper.GetString("postgres-admin-url"),
		FunctionBaseDomain:                viper.GetString("function-base-domain"),
		DataAPIBaseDomain:                 viper.GetString("data-api-base-domain"),
		DBPoolSize:                        viper.GetInt("db-pool-size"),
		CacheTTLSeconds:                   viper.GetInt("cache-ttl-seconds"),
		RateLimitRequestsPerMinute:        viper.GetInt("rate-limit-requests-per-minute"),
		RateLimitEnabled:                  viper.GetBool("rate-limit-enabled"),
		MaxRequestSizeBytes:               viper.GetInt64("max-request-size-bytes"),
		WebSocketAllowedOrigins:           parseCommaSeparatedList(viper.GetString("websocket-allowed-origins")),
		ProfilingEnabled:                  viper.GetBool("profiling-enabled"),
		AdminEmails:                       parseAdminEmails(viper.GetString("admin-emails")),
		EmailAPIKey:                       viper.GetString("resend-api-key"),
		EmailFromAddress:                  viper.GetString("email-from-address"),
		EmailFromName:                     viper.GetString("email-from-name"),
		AppBaseURL:                        viper.GetString("app-base-url"),
		EncliiRepoOwner:                   viper.GetString("enclii-repo-owner"),
		EncliiRepoName:                    viper.GetString("enclii-repo-name"),
		LokiURL:                           viper.GetString("loki-url"),
		LokiQueryBudgetPerMinute:          viper.GetInt("loki-query-budget-per-minute"),
		LokiQueryBudgetBurst:              viper.GetInt("loki-query-budget-burst"),
		LoggingDeliveryPrometheusURL:      viper.GetString("logging-delivery-prometheus-url"),
		WebhookMasterKeyB64:               viper.GetString("webhook-master-key"),
		WebhookWorkerPool:                 viper.GetInt("webhook-worker-pool"),

		// P3.6 Tenant data export — R2 credentials for the export tarball
		// store. Left empty by default; wiring is optional.
		TenantExportR2AccountID:       viper.GetString("tenant-export-r2-account-id"),
		TenantExportR2AccessKeyID:     viper.GetString("tenant-export-r2-access-key-id"),
		TenantExportR2AccessKeySecret: viper.GetString("tenant-export-r2-access-key-secret"),
		TenantExportR2Bucket:          viper.GetString("tenant-export-r2-bucket"),
		TenantExportR2Prefix:          viper.GetString("tenant-export-r2-prefix"),

		// P3.2 Self-serve signup — disabled by default so the surface is
		// invisible until an operator explicitly enables it.
		SignupEnabled:         viper.GetBool("signup-enabled"),
		SelfServiceAPIBaseURL: viper.GetString("self-service-api-base-url"),
	}

	config.MCP = loadMCPConfig()
	config.AssignedProjects = loadAssignedProjectsConfig()

	// SEC-001: Validate required configuration
	if config.DatabaseURL == "" {
		return nil, fmt.Errorf("ENCLII_DATABASE_URL is required. Set it in your environment:\n" +
			"  Development: export ENCLII_DATABASE_URL='postgres://user:pass@localhost:5432/enclii_dev?sslmode=disable'\n" +
			"  Production:  export ENCLII_DATABASE_URL='postgres://user:pass@host:5432/enclii?sslmode=require'")
	}

	// SEC-003: Require explicit CORS origins in production
	if config.Environment == "production" && os.Getenv("ENCLII_ALLOWED_ORIGINS") == "" {
		return nil, fmt.Errorf("SEC-003: ENCLII_ALLOWED_ORIGINS is required in production.\n" +
			"  Set a comma-separated list of allowed origins, e.g.:\n" +
			"  export ENCLII_ALLOWED_ORIGINS='https://app.enclii.dev,https://admin.enclii.dev'")
	}

	// SEC-002: Warn about insecure SSL mode in production
	if config.Environment == "production" && strings.Contains(config.DatabaseURL, "sslmode=disable") {
		logrus.Warn("SEC-002: Database SSL is disabled in production. This is a security risk. " +
			"Update DATABASE_URL to use sslmode=require or sslmode=verify-full")
	}

	// P3.2 signup: the GitHub-link step (AuthorizeGithub/LinkGithub) calls
	// Janua's admin-authenticated on-behalf OAuth endpoints
	// (/oauth/link/github/on-behalf, /oauth/link/github/complete). Without
	// ENCLII_JANUA_ADMIN_TOKEN those calls go out unauthenticated and Janua
	// rejects them — the wizard silently dead-ends at "connect_github" with
	// no indication of why. Fail fast at startup instead, same as the other
	// SEC-00x checks above.
	if config.SignupEnabled && config.JanuaAdminToken == "" {
		return nil, fmt.Errorf("ENCLII_SIGNUP_ENABLED=true requires ENCLII_JANUA_ADMIN_TOKEN.\n" +
			"  The signup wizard's GitHub-link step calls Janua's admin-authenticated\n" +
			"  on-behalf OAuth endpoints; without a token those calls are unauthenticated\n" +
			"  and the wizard cannot complete the connect_github step.\n" +
			"  Set the operator-provisioned token (Janua's JANUA_SERVICE_TOKEN):\n" +
			"  export ENCLII_JANUA_ADMIN_TOKEN='<token>'")
	}

	return config, nil
}

// parseCommaSeparatedList parses a comma-separated list of strings
func parseCommaSeparatedList(value string) []string {
	if value == "" {
		return []string{}
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

// parseAdminEmails parses a comma-separated list of admin email addresses
func parseAdminEmails(emails string) []string {
	return parseCommaSeparatedList(emails)
}
