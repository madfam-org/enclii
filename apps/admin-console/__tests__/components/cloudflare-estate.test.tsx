/**
 * Tests for components/providers/cloudflare/*: the Cloudflare estate lists and
 * the tunnel, R2 bucket and Access application pages.
 *
 * Fixture data only (no real resource): ids, names and hosts are placeholders.
 */

import React from 'react'
import { render, screen, within } from '@testing-library/react'

jest.mock('@/lib/provider-api', () => ({
  providerApi: {
    cloudflareTunnel: jest.fn(),
    cloudflareR2Bucket: jest.fn(),
    cloudflareAccess: jest.fn(),
    operation: jest.fn(),
  },
  opsApi: { operation: jest.fn() },
}))

jest.mock('lucide-react', () => {
  const icon = (name: string) => {
    const Component = (props: Record<string, unknown>) => <span data-testid={`icon-${name}`} {...props} />
    Component.displayName = name
    return Component
  }
  const names = ['ArrowLeft', 'Cable', 'Database', 'KeyRound', 'LockKeyhole', 'RefreshCw', 'Terminal']
  return Object.fromEntries(names.map((name) => [name, icon(name)]))
})

import { providerApi } from '@/lib/provider-api'
import { CloudflareEstateOverview } from '@/components/providers/cloudflare/estate-overview'
import { TunnelDetailView } from '@/components/providers/cloudflare/tunnel-detail'
import { R2BucketDetailView } from '@/components/providers/cloudflare/r2-bucket-detail'
import { AccessAppDetailView } from '@/components/providers/cloudflare/access-app-detail'

const mocked = providerApi as jest.Mocked<typeof providerApi>

const TUNNEL = '00000000-0000-4000-8000-000000000001'
const APP = '00000000-0000-4000-8000-0000000000a1'
const source = "Cloudflare's published account limits (fixture)"

function ok(operation: string, data: Record<string, unknown>, warnings?: string[]) {
  return { operation, status: 'succeeded', dry_run: true, data, warnings }
}

const operations = [
  {
    action: 'tunnels-apply',
    label: "Reconcile a project's junction routes",
    mode: 'cli',
    available: true,
    detail: 'Dry run, review every row, then apply with --expect-plan.',
    command: 'enclii providers cloudflare tunnels-apply --project <slug>',
  },
  { action: 'access-policy-change', label: 'Change the application or its policies', mode: 'none', available: false, detail: 'Not an Enclii operation yet.' },
]

beforeEach(() => {
  jest.clearAllMocks()
})

describe('CloudflareEstateOverview', () => {
  it('links every tunnel, bucket and application to its own page', async () => {
    mocked.cloudflareTunnel.mockResolvedValue(
      ok('providers.cloudflare.tunnel', {
        count: 1,
        platform_tunnel_configured: true,
        limits: { tunnels_per_account: { used: 1, limit: 1000, unit: 'tunnels', used_percent: 0.1 }, source },
        tunnels: [{ id: TUNNEL, name: 'edge-a', status: 'healthy', remote_config: true, connectors: 2, colos: ['AAA'], platform: true }],
      })
    )
    mocked.cloudflareR2Bucket.mockResolvedValue(
      ok('providers.cloudflare.r2-bucket', { count: 1, buckets: [{ name: 'backups-fixture', location: 'enam', storage_class: 'Standard' }] })
    )
    mocked.cloudflareAccess.mockResolvedValue(
      ok('providers.cloudflare.access', {
        count: 1,
        limits: { applications_per_account: { used: 1, limit: 500, unit: 'applications', used_percent: 0.2 }, source },
        applications: [{ id: APP, name: 'Ops console', type: 'self_hosted', domains: ['ops.example.test'], policies: 2 }],
      })
    )
    render(<CloudflareEstateOverview />)
    expect(await screen.findByRole('link', { name: 'edge-a' })).toHaveAttribute('href', `/providers/cloudflare/tunnels/${TUNNEL}`)
    expect(await screen.findByRole('link', { name: 'backups-fixture' })).toHaveAttribute(
      'href',
      '/providers/cloudflare/r2-buckets/backups-fixture'
    )
    expect(await screen.findByRole('link', { name: 'Ops console' })).toHaveAttribute('href', `/providers/cloudflare/access-apps/${APP}`)
    expect(screen.getByText('Platform tunnel')).toBeInTheDocument()
    expect(screen.getByRole('meter', { name: 'Tunnels in the account' })).toHaveAttribute('aria-valuenow', '0.1')
    expect(mocked.cloudflareTunnel).toHaveBeenCalledWith()
  })

  it('keeps the other lists when one is refused', async () => {
    mocked.cloudflareTunnel.mockRejectedValue(new Error('the estate surfaces answer to tenant zero only'))
    mocked.cloudflareR2Bucket.mockResolvedValue({
      operation: 'providers.cloudflare.r2-bucket',
      status: 'failed',
      dry_run: true,
      summary: 'cloudflare.r2-bucket read failed',
      warnings: ['cloudflare: API error 10000: Authentication error'],
      next: ['the account holder adds "Account > Workers R2 Storage > Read" to that token'],
    })
    mocked.cloudflareAccess.mockResolvedValue(
      ok('providers.cloudflare.access', {
        count: 0,
        applications: [],
        limits: { applications_per_account: { used: 0, limit: 500, unit: 'applications', used_percent: 0 }, source },
      })
    )
    render(<CloudflareEstateOverview />)
    expect(await screen.findByText('the estate surfaces answer to tenant zero only')).toBeInTheDocument()
    expect(await screen.findByText(/Workers R2 Storage > Read/)).toBeInTheDocument()
    expect(await screen.findByText('The account has no Access application.')).toBeInTheDocument()
  })
})

function tunnelDetail(overrides: Record<string, unknown> = {}) {
  return ok(
    'providers.cloudflare.tunnel',
    {
      tunnel: { id: TUNNEL, name: 'edge-a', status: 'healthy', remote_config: true, connectors: 2, colos: ['AAA'], platform: true },
      platform: true,
      health: {
        status: 'healthy',
        connectors: 2,
        connections: 3,
        pending_reconnect: 1,
        colos: ['AAA', 'BBB'],
        cloudflared_versions: ['2026.1.0'],
        connectors_behind_config: 1,
      },
      connectors: {
        available: true,
        items: [
          { id: 'client-1-fixture', version: '2026.1.0', arch: 'linux_amd64', config_version: 7, connections: 2, pending_reconnect: 0, colos: ['AAA', 'BBB'], behind_config: false },
          { id: 'client-2-fixture', version: '2026.1.0', arch: 'linux_arm64', config_version: 6, connections: 1, pending_reconnect: 1, colos: ['AAA'], behind_config: true },
        ],
      },
      configuration: { available: true, remote_config: true, version: 7, bytes: 2500, updated_at: '2026-12-14T00:00:00Z' },
      limits: {
        replicas: { used: 2, limit: 25, unit: 'connectors', used_percent: 8 },
        configuration_bytes: { used: 2500, limit: 1000000, unit: 'bytes', used_percent: 0.25 },
        source,
      },
      routes: {
        available: true,
        count: 2,
        catch_all: 'http_status:404',
        declared_count: 1,
        undeclared_count: 1,
        by_namespace: [{ namespace: 'tenant-a', routes: 2 }],
        items: [
          { hostname: 'app.example.test', service: 'http://web.tenant-a.svc.cluster.local:8080', backend: { service: 'web', namespace: 'tenant-a', port: 8080 }, declared_by: ['junction'] },
          { hostname: 'old.example.test', service: 'https://origin.example.test', declared_by: [] },
        ],
      },
      operations,
      ...overrides,
    },
    ['1 connector(s) run an older configuration than version 7: their routes are not current']
  )
}

describe('TunnelDetailView', () => {
  it('leads with health and shows what each route serves', async () => {
    mocked.cloudflareTunnel.mockResolvedValue(tunnelDetail())
    render(<TunnelDetailView tunnelId={TUNNEL} />)
    expect(await screen.findByRole('heading', { name: 'edge-a' })).toBeInTheDocument()
    expect(mocked.cloudflareTunnel).toHaveBeenCalledWith(TUNNEL)
    const health = screen.getByRole('region', { name: 'Health' })
    expect(within(health).getByText('healthy')).toBeInTheDocument()
    expect(within(health).getByText('1 behind its configuration')).toBeInTheDocument()
    expect(within(health).getByText('2 connectors')).toBeInTheDocument()
    expect(screen.getByText(/older configuration than version 7/)).toBeInTheDocument()

    expect(screen.getByText('Junction')).toBeInTheDocument()
    expect(screen.getByText('Not declared')).toBeInTheDocument()
    expect(screen.getByText('https://origin.example.test')).toBeInTheDocument()
    expect(screen.getByText('2 routes · 1 declared by Enclii · 1 not declared')).toBeInTheDocument()
    expect(screen.getByText('Version 6, behind')).toBeInTheDocument()

    expect(screen.getByRole('meter', { name: 'Connectors (replicas)' })).toHaveAttribute('aria-valuenow', '8')
    expect(screen.getByText('2.5 kB')).toBeInTheDocument()
    expect(screen.getByText('enclii providers cloudflare tunnels-apply --project <slug>')).toBeInTheDocument()
    expect(screen.getByText('Not in Enclii')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Apply/ })).not.toBeInTheDocument()
  })

  it('says routes are unknowable for a locally managed tunnel', async () => {
    mocked.cloudflareTunnel.mockResolvedValue(
      tunnelDetail({
        configuration: { available: false, remote_config: false, detail: 'the tunnel is locally managed: its routes live in a config file' },
        routes: { available: false },
        limits: { replicas: { used: 2, limit: 25, unit: 'connectors', used_percent: 8 }, source },
      })
    )
    render(<TunnelDetailView tunnelId={TUNNEL} />)
    expect(await screen.findAllByText(/locally managed: its routes live in a config file/)).not.toHaveLength(0)
    expect(screen.queryByRole('meter', { name: 'Configuration size' })).not.toBeInTheDocument()
  })

  it('shows the refusal for a bad tunnel id', async () => {
    mocked.cloudflareTunnel.mockResolvedValue({
      operation: 'providers.cloudflare.tunnel',
      status: 'invalid_request',
      dry_run: true,
      summary: 'cloudflare.tunnel could not be read as requested',
      warnings: ["args.target must be a tunnel's UUID"],
    })
    render(<TunnelDetailView tunnelId="edge-a" />)
    expect(await screen.findByText(/must be a tunnel's UUID/)).toBeInTheDocument()
  })
})

function bucketDetail(usage: Record<string, unknown>) {
  return ok(
    'providers.cloudflare.r2-bucket',
    {
      bucket: { name: 'backups-fixture', location: 'enam', storage_class: 'Standard', creation_date: '2026-01-01T00:00:00Z' },
      public_access: {
        exposed: true,
        managed: { available: true, enabled: true, domain: 'pub-fixture.r2.dev' },
        custom_domains: {
          available: true,
          count: 1,
          items: [{ domain: 'files.example.test', enabled: true, zoneName: 'example.test', status: { ownership: 'active', ssl: 'active' } }],
        },
      },
      usage,
      dependents: {
        count: 2,
        complete: true,
        secrets: { available: true, count: 1, items: [{ namespace: 'tenant-a', secret_name: 'app-r2', managed: false, complete: true }] }, // pragma: allowlist secret
        pgbackrest: { available: true, count: 1, items: [{ repository: 'repo1', path: '/pgbackrest/main' }] },
        longhorn: { available: true, count: 0, items: [] },
      },
      operations: [],
    },
    ["the bucket's r2.dev URL is on: anyone can read any object whose key they know"]
  )
}

describe('R2BucketDetailView', () => {
  it('shows public access, what uses the bucket, and the month against the free allowance', async () => {
    mocked.cloudflareR2Bucket.mockResolvedValue(
      bucketDetail({
        available: true,
        configured: true,
        month: {
          bucket: 'backups-fixture',
          since: '2026-12-01T00:00:00Z',
          until: '2026-12-16T10:00:00Z',
          bucket_operations: { available: true, requests: 1100, class_a: 100, class_b: 1000, user_errors: 4, internal_errors: 1 },
          account_operations: { available: true, requests: 4400, class_a: 400, class_b: 4000, user_errors: 0, internal_errors: 0 },
          bucket_storage: { available: true, at: '2026-12-16T09:00:00Z', object_count: 12, payload_bytes: 5000 },
          account_storage: { available: true, buckets: 2, payload_bytes: 7000, object_count: 15 },
          free_allowance: { storage_bytes_month: 10e9, class_a: 1e6, class_b: 1e7, source: 'fixture' },
          notes: ['the period is the calendar month in UTC'],
        },
        account_against_free_allowance: {
          class_a: { used: 400, limit: 1000000, unit: 'operations', used_percent: 0.04 },
          class_b: { used: 4000, limit: 10000000, unit: 'operations', used_percent: 0.04 },
          storage: { used: 7000, limit: 10000000000, unit: 'bytes', used_percent: 0 },
        },
      })
    )
    render(<R2BucketDetailView bucketName="backups-fixture" />)
    expect(await screen.findByText('Publicly readable')).toBeInTheDocument()
    expect(mocked.cloudflareR2Bucket).toHaveBeenCalledWith('backups-fixture')
    expect(screen.getByText('pub-fixture.r2.dev')).toBeInTheDocument()
    expect(screen.getByText('files.example.test')).toBeInTheDocument()
    expect(screen.getByText('By hand')).toBeInTheDocument()
    expect(screen.getByText('repo1')).toBeInTheDocument()
    expect(screen.getByText('None points here.')).toBeInTheDocument()
    expect(screen.getByRole('meter', { name: 'Class A operations' })).toBeInTheDocument()
    expect(screen.getByText('this bucket 100', { exact: false })).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: 'Health' })).getByText('5')).toBeInTheDocument()
  })

  it('names the token the usage read needs and still shows the rest', async () => {
    mocked.cloudflareR2Bucket.mockResolvedValue(
      bucketDetail({
        available: false,
        configured: false,
        intake_target: 'enclii/cloudflare-analytics-read',
        detail: 'the read-only Cloudflare analytics credential (enclii/cloudflare-analytics-read) has not been provisioned',
      })
    )
    render(<R2BucketDetailView bucketName="backups-fixture" />)
    expect(await screen.findByText(/has not been provisioned/)).toBeInTheDocument()
    expect(screen.getByText('enclii ops secrets provision-cloudflare-analytics')).toBeInTheDocument()
    expect(screen.getByText('repo1')).toBeInTheDocument()
    expect(screen.queryByRole('meter')).not.toBeInTheDocument()
  })
})

describe('AccessAppDetailView', () => {
  it('flags an application open to everyone and shows what serves each hostname', async () => {
    mocked.cloudflareAccess.mockResolvedValue(
      ok(
        'providers.cloudflare.access',
        {
          application: {
            id: APP,
            name: 'Ops console',
            type: 'self_hosted',
            domains: ['app.example.test', 'unrouted.example.test/admin'],
            policies: 2,
            session_duration: '24h',
            allowed_idps: 0,
            auto_redirect_to_identity: false,
            app_launcher_visible: true,
            updated_at: '2026-12-01T00:00:00Z',
          },
          health: { policies: 2, allow_policies: 1, open_to_all: true },
          policies: [
            { id: 'p1', name: 'staff', decision: 'allow', precedence: 1, reusable: true, include: 2, exclude: 0, require: 1, include_kinds: ['email_domain', 'group'], exclude_kinds: [], require_kinds: ['login_method'] },
            { id: 'p2', name: 'health checks', decision: 'bypass', precedence: 2, reusable: false, include: 1, exclude: 0, require: 0, include_kinds: ['everyone'], exclude_kinds: [], require_kinds: [] },
          ],
          limits: {
            domains: { used: 2, limit: 50, unit: 'domains', used_percent: 4 },
            rules: { used: 4, limit: 1000, unit: 'rules', used_percent: 0.4 },
            source,
          },
          protects: {
            count: 2,
            routes_available: true,
            declared_available: true,
            items: [
              {
                domain: 'app.example.test',
                hostname: 'app.example.test',
                tunnel_route: { service: 'http://web.tenant-a.svc.cluster.local:8080', backend: { service: 'web', namespace: 'tenant-a', port: 8080 } },
                declared_by: ['junction'],
              },
              { domain: 'unrouted.example.test/admin', hostname: 'unrouted.example.test', declared_by: [] },
            ],
          },
          enclii_domains: { available: true, count: 1, items: ['app.example.test'] },
          operations,
        },
        ['policy "health checks" has decision bypass for everyone, with no requirement: the application is open to the internet']
      )
    )
    render(<AccessAppDetailView appId={APP} />)
    expect(await screen.findByText('Open to everyone')).toBeInTheDocument()
    expect(mocked.cloudflareAccess).toHaveBeenCalledWith(APP)
    expect(screen.getByText(/open to the internet/)).toBeInTheDocument()
    expect(screen.getByText('Not routed through the platform tunnel')).toBeInTheDocument()
    expect(screen.getByText('2: email domain, group')).toBeInTheDocument()
    expect(screen.getByText('Reusable policy')).toBeInTheDocument()
    expect(screen.getByText('Every one the account has')).toBeInTheDocument()
    expect(screen.getByText('Created by the Zero Trust setting of Enclii custom domain app.example.test.')).toBeInTheDocument()
    expect(screen.getByRole('meter', { name: 'Domains' })).toHaveAttribute('aria-valuenow', '4')
  })
})
