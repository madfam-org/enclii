// Shapes of the Cloudflare estate reads (providers.cloudflare.tunnel,
// r2-bucket and access) as Switchyard returns them
// (apps/switchyard-api/internal/api/operator_provider_cloudflare_estate*.go).
// Every field comes from the API at runtime; nothing here names a resource.

import type { EstateOperation, LimitRow } from '@/components/providers/estate-parts'

export type Section<T> = { available: boolean; error?: string } & Partial<T>

// --- Tunnels ---------------------------------------------------------------

export type TunnelSummary = {
  id: string
  name: string
  status: string
  created_at?: string
  conns_active_at?: string
  remote_config: boolean
  type?: string
  connectors: number
  colos: string[]
  platform: boolean
}

export type TunnelList = {
  tunnels: TunnelSummary[]
  count: number
  limits: { tunnels_per_account: LimitRow; source: string }
  platform_tunnel_configured: boolean
}

export type TunnelConnectorRow = {
  id: string
  arch?: string
  version?: string
  config_version: number
  connections: number
  pending_reconnect: number
  colos: string[]
  behind_config: boolean
  run_at?: string
}

export type ClusterBackend = { service: string; namespace: string; port: number }

export type DeclaredBy = Array<'junction' | 'custom_domain'>

export type TunnelRoute = {
  hostname: string
  path?: string
  service: string
  backend?: ClusterBackend
  declared_by?: DeclaredBy
}

export type TunnelDetail = {
  tunnel: TunnelSummary
  platform: boolean
  health: {
    status: string
    conns_active_at?: string
    connectors?: number
    connections?: number
    pending_reconnect?: number
    colos?: string[]
    cloudflared_versions?: string[]
    connectors_behind_config?: number
  }
  connectors: Section<{ items: TunnelConnectorRow[] }>
  configuration: Section<{ remote_config: boolean; version: number; bytes: number; source: string; updated_at: string; detail: string }>
  limits: { replicas?: LimitRow; configuration_bytes?: LimitRow; source: string }
  routes: Section<{
    items: TunnelRoute[]
    count: number
    catch_all: string
    by_namespace: Array<{ namespace: string; routes: number }>
    declared_count: number
    undeclared_count: number
    declared_error: string
  }>
  operations: EstateOperation[]
}

// --- R2 buckets ------------------------------------------------------------

export type R2Bucket = {
  name: string
  creation_date?: string
  location?: string
  jurisdiction?: string
  storage_class?: string
}

export type R2BucketList = { buckets: R2Bucket[]; count: number }

export type R2CustomDomain = {
  domain: string
  enabled: boolean
  zoneName?: string
  minTLS?: string
  status: { ownership?: string; ssl?: string }
}

export type ClassCounts = {
  available: boolean
  detail?: string
  requests: number
  class_a: number
  class_b: number
  user_errors: number
  internal_errors: number
}

export type R2MonthUsage = {
  bucket: string
  since: string
  until: string
  bucket_operations: ClassCounts
  account_operations: ClassCounts
  bucket_storage: { available: boolean; detail?: string; at?: string; object_count?: number; payload_bytes?: number }
  account_storage: { available: boolean; detail?: string; buckets: number; payload_bytes: number; object_count: number }
  free_allowance: { storage_bytes_month: number; class_a: number; class_b: number; source: string }
  notes: string[]
}

export type R2BucketDetail = {
  bucket: R2Bucket
  public_access: {
    exposed: boolean
    managed: Section<{ enabled: boolean; domain: string }>
    custom_domains: Section<{ items: R2CustomDomain[]; count: number }>
  }
  usage: {
    available: boolean
    configured: boolean
    detail?: string
    intake_target?: string
    month?: R2MonthUsage
    account_against_free_allowance?: { class_a?: LimitRow; class_b?: LimitRow; storage?: LimitRow }
    bucket_share_of_class_a?: number
  }
  dependents: {
    count: number
    complete: boolean
    secrets: Section<{
      items: Array<{ namespace: string; secret_name: string; managed: boolean; complete: boolean; provisioned_project?: string }>
      count: number
    }>
    pgbackrest: Section<{ items: Array<{ repository: string; path?: string }>; count: number; source: string }>
    longhorn: Section<{ items: Array<{ name: string; path?: string }>; count: number }>
  }
  operations: EstateOperation[]
}

// --- Access ----------------------------------------------------------------

export type AccessAppSummary = {
  id: string
  name: string
  type: string
  domains: string[]
  policies: number
  session_duration?: string
  updated_at?: string
}

export type AccessAppList = {
  applications: AccessAppSummary[]
  count: number
  limits: { applications_per_account: LimitRow; source: string }
}

export type AccessPolicyRow = {
  id: string
  name: string
  decision: string
  precedence: number
  reusable: boolean
  include: number
  exclude: number
  require: number
  include_kinds: string[]
  exclude_kinds: string[]
  require_kinds: string[]
}

export type AccessProtectedHost = {
  domain: string
  hostname: string
  wildcard?: boolean
  tunnel_route?: { service: string; path?: string; backend?: ClusterBackend }
  declared_by?: DeclaredBy
}

export type AccessAppDetail = {
  application: AccessAppSummary & {
    allowed_idps: number
    auto_redirect_to_identity: boolean
    app_launcher_visible: boolean
    created_at?: string
  }
  health: { policies: number; allow_policies: number; open_to_all: boolean }
  policies: AccessPolicyRow[]
  limits: { domains: LimitRow; rules: LimitRow; source: string }
  protects: {
    items: AccessProtectedHost[]
    count: number
    routes_available: boolean
    routes_error?: string
    declared_available: boolean
    declared_error?: string
  }
  enclii_domains: Section<{ items: string[]; count: number }>
  operations: EstateOperation[]
}
