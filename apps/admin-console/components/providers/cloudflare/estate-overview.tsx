'use client'

import { useCallback, useState } from 'react'
import Link from 'next/link'
import { Cable, Database, LockKeyhole } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { providerApi } from '@/lib/provider-api'
import {
  DataTable,
  formatAge,
  LimitMeter,
  ReadStates,
  RefreshButton,
  useOperatorRead,
} from '@/components/providers/estate-parts'
import { PlatformBadge, TunnelStatusBadge } from '@/components/providers/cloudflare/parts'
import type { AccessAppList, R2BucketList, TunnelList } from '@/types/cloudflare-estate'

// The Cloudflare account's estate: every tunnel, bucket and Access
// application, each linking to its own page. Each list reads on its own, so a
// refusal or failure of one leaves the others.

function EstateList({
  id,
  icon: Icon,
  title,
  children,
}: {
  id: string
  icon: LucideIcon
  title: string
  children: React.ReactNode
}) {
  return (
    <section aria-labelledby={`${id}-heading`} className="space-y-3">
      <h3 id={`${id}-heading`} className="flex items-center gap-2 text-sm font-semibold">
        <Icon className="text-muted-foreground size-4" />
        {title}
      </h3>
      {children}
    </section>
  )
}

const linkClass = 'text-primary font-medium underline-offset-4 hover:underline'

function TunnelsList({ nonce }: { nonce: number }) {
  const read = useCallback(() => providerApi.cloudflareTunnel(), [])
  const { response, loading, error } = useOperatorRead(read, 'Failed to read the tunnels', nonce)
  const data = response?.status === 'succeeded' ? (response.data as unknown as TunnelList) : null
  return (
    <EstateList id="tunnels" icon={Cable} title="Tunnels">
      <ReadStates response={response} loading={loading} error={error} unconfiguredTitle="Enclii cannot read the tunnels yet" />
      {data && data.count === 0 && <p className="text-muted-foreground text-sm">The account has no tunnel.</p>}
      {data && data.count > 0 && (
        <DataTable head={['Tunnel', 'Status', 'Connectors', 'Data centres', 'Last connected']}>
          {data.tunnels.map((t) => (
            <tr key={t.id} className="border-border hover:bg-muted/20 border-t align-top">
              <td className="p-3">
                <div className="flex flex-wrap items-center gap-2">
                  <Link href={`/providers/cloudflare/tunnels/${t.id}`} className={linkClass}>
                    {t.name || t.id}
                  </Link>
                  {t.platform && <PlatformBadge />}
                </div>
                <div className="text-muted-foreground font-mono text-xs">{t.id}</div>
              </td>
              <td className="p-3">
                <TunnelStatusBadge status={t.status} />
              </td>
              <td className="p-3 tabular-nums">{t.connectors}</td>
              <td className="p-3 font-mono text-xs">{t.colos.length > 0 ? t.colos.join(' ') : '—'}</td>
              <td className="text-muted-foreground p-3 tabular-nums">{formatAge(t.conns_active_at)}</td>
            </tr>
          ))}
        </DataTable>
      )}
      {data && (
        <div className="max-w-sm">
          <LimitMeter label="Tunnels in the account" row={data.limits.tunnels_per_account} />
        </div>
      )}
    </EstateList>
  )
}

function BucketsList({ nonce }: { nonce: number }) {
  const read = useCallback(() => providerApi.cloudflareR2Bucket(), [])
  const { response, loading, error } = useOperatorRead(read, 'Failed to read the R2 buckets', nonce)
  const data = response?.status === 'succeeded' ? (response.data as unknown as R2BucketList) : null
  return (
    <EstateList id="buckets" icon={Database} title="R2 buckets">
      <ReadStates response={response} loading={loading} error={error} unconfiguredTitle="Enclii cannot read the R2 buckets yet" />
      {data && data.count === 0 && <p className="text-muted-foreground text-sm">The account has no R2 bucket.</p>}
      {data && data.count > 0 && (
        <DataTable head={['Bucket', 'Location', 'Storage class', 'Created']}>
          {data.buckets.map((b) => (
            <tr key={b.name} className="border-border hover:bg-muted/20 border-t align-top">
              <td className="p-3">
                <Link href={`/providers/cloudflare/r2-buckets/${encodeURIComponent(b.name)}`} className={`${linkClass} font-mono text-xs`}>
                  {b.name}
                </Link>
              </td>
              <td className="p-3 uppercase">{b.location || '—'}</td>
              <td className="p-3">{b.storage_class || '—'}</td>
              <td className="text-muted-foreground p-3 tabular-nums" title={b.creation_date}>
                {formatAge(b.creation_date)}
              </td>
            </tr>
          ))}
        </DataTable>
      )}
    </EstateList>
  )
}

function AccessList({ nonce }: { nonce: number }) {
  const read = useCallback(() => providerApi.cloudflareAccess(), [])
  const { response, loading, error } = useOperatorRead(read, 'Failed to read the Access applications', nonce)
  const data = response?.status === 'succeeded' ? (response.data as unknown as AccessAppList) : null
  return (
    <EstateList id="access" icon={LockKeyhole} title="Access applications">
      <ReadStates
        response={response}
        loading={loading}
        error={error}
        unconfiguredTitle="Enclii cannot read the Access applications yet"
      />
      {data && data.count === 0 && <p className="text-muted-foreground text-sm">The account has no Access application.</p>}
      {data && data.count > 0 && (
        <DataTable head={['Application', 'Secures', 'Policies', 'Session']}>
          {data.applications.map((app) => (
            <tr key={app.id} className="border-border hover:bg-muted/20 border-t align-top">
              <td className="p-3">
                <Link href={`/providers/cloudflare/access-apps/${app.id}`} className={linkClass}>
                  {app.name || app.id}
                </Link>
                <div className="text-muted-foreground text-xs">{app.type}</div>
              </td>
              <td className="p-3">
                <ul className="space-y-0.5 font-mono text-xs">
                  {app.domains.slice(0, 3).map((d) => (
                    <li key={d} className="break-all">
                      {d}
                    </li>
                  ))}
                  {app.domains.length > 3 && <li className="text-muted-foreground">and {app.domains.length - 3} more</li>}
                </ul>
              </td>
              <td className="p-3 tabular-nums">{app.policies}</td>
              <td className="p-3">{app.session_duration || '—'}</td>
            </tr>
          ))}
        </DataTable>
      )}
      {data && (
        <div className="max-w-sm">
          <LimitMeter label="Applications in the account" row={data.limits.applications_per_account} />
        </div>
      )}
    </EstateList>
  )
}

export function CloudflareEstateOverview() {
  const [nonce, setNonce] = useState(0)
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold">Cloudflare</h2>
          <p className="text-muted-foreground text-sm">
            The account&apos;s tunnels, R2 buckets and Access applications, each with its own page. Tenant zero only.
          </p>
        </div>
        <RefreshButton loading={false} onClick={() => setNonce((n) => n + 1)} />
      </div>
      <TunnelsList nonce={nonce} />
      <BucketsList nonce={nonce} />
      <AccessList nonce={nonce} />
      <p className="text-muted-foreground text-xs">
        Limits are Cloudflare&apos;s published account defaults; Cloudflare can raise them for an account, which its API does not
        report.
      </p>
    </div>
  )
}
