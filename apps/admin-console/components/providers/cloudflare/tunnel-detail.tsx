'use client'

import { useCallback } from 'react'
import { Cable } from 'lucide-react'
import { providerApi } from '@/lib/provider-api'
import {
  DataTable,
  formatAge,
  formatDecimalBytes,
  LimitMeter,
  OperationsList,
  ReadStates,
  ResourceHeader,
  Section,
  SourceNote,
  ToneBadge,
  useOperatorRead,
  WarningsPanel,
} from '@/components/providers/estate-parts'
import { DeclaredBadges, OriginCell, PlatformBadge, shortId, TunnelStatusBadge } from '@/components/providers/cloudflare/parts'
import type { TunnelDetail } from '@/types/cloudflare-estate'

export function TunnelDetailView({ tunnelId }: { tunnelId: string }) {
  const read = useCallback(() => providerApi.cloudflareTunnel(tunnelId), [tunnelId])
  const { response, loading, error, load } = useOperatorRead(read, 'Failed to read the tunnel')
  const data = response?.status === 'succeeded' ? (response.data as unknown as TunnelDetail) : null
  const tunnel = data?.tunnel

  return (
    <div className="space-y-6">
      <ResourceHeader
        backHref="/providers/cloudflare"
        backLabel="Cloudflare"
        icon={Cable}
        title={tunnel?.name || `Tunnel ${tunnelId}`}
        badges={data?.platform ? <PlatformBadge /> : undefined}
        subtitle={
          <>
            Cloudflare Tunnel · {tunnel ? (tunnel.remote_config ? 'remotely managed' : 'locally managed') : 'cloudflared'} ·{' '}
            <span className="font-mono text-xs">{tunnel?.id ?? tunnelId}</span>
          </>
        }
        loading={loading}
        onRefresh={load}
      />

      <ReadStates
        response={response}
        loading={loading}
        error={error}
        unconfiguredTitle="Enclii cannot read Cloudflare yet"
        skeleton="h-40"
      />

      {data && tunnel && (
        <>
          <HealthBand data={data} />
          <WarningsPanel warnings={response?.warnings} />
          <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_320px]">
            <div className="min-w-0 space-y-6">
              <RoutesSection data={data} />
              <ConnectorsSection data={data} />
            </div>
            <aside className="space-y-6">
              <LimitsPanel data={data} />
              <OperationsList operations={data.operations} />
            </aside>
          </div>
        </>
      )}
    </div>
  )
}

// Health: what an operator checks first, in one band.
function HealthBand({ data }: { data: TunnelDetail }) {
  const h = data.health
  const connectorsKnown = data.connectors.available
  return (
    <section aria-label="Health" className="border-border bg-card/50 rounded-lg border p-5">
      <div className="grid gap-6 lg:grid-cols-[minmax(0,0.8fr)_minmax(0,1.4fr)]">
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <TunnelStatusBadge status={h.status} />
            {connectorsKnown && (h.connectors_behind_config ?? 0) > 0 && (
              <ToneBadge tone="warning">{h.connectors_behind_config} behind its configuration</ToneBadge>
            )}
          </div>
          <p className="text-sm tabular-nums">
            {connectorsKnown ? (
              <>
                <span className="font-medium">
                  {h.connectors} {h.connectors === 1 ? 'connector' : 'connectors'}
                </span>
                <span className="text-muted-foreground"> · {h.connections} edge connections</span>
              </>
            ) : (
              <span className="text-muted-foreground">Connectors unreadable</span>
            )}
          </p>
          {(h.pending_reconnect ?? 0) > 0 && (
            <p className="text-status-warning-muted-foreground text-xs">{h.pending_reconnect} reconnecting</p>
          )}
        </div>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Data centres</dt>
          <dd className="font-mono text-xs leading-5">{h.colos && h.colos.length > 0 ? h.colos.join(' ') : '—'}</dd>
          <dt className="text-muted-foreground">cloudflared</dt>
          <dd className="font-mono text-xs leading-5">
            {h.cloudflared_versions && h.cloudflared_versions.length > 0 ? h.cloudflared_versions.join(', ') : '—'}
          </dd>
          <dt className="text-muted-foreground">Configuration</dt>
          <dd>
            {data.configuration.available ? (
              <>
                Version <span className="tabular-nums">{data.configuration.version}</span>, changed{' '}
                {formatAge(data.configuration.updated_at)}
              </>
            ) : (
              <span className="text-muted-foreground">{data.configuration.detail ?? data.configuration.error ?? 'Unreadable'}</span>
            )}
          </dd>
          <dt className="text-muted-foreground">Last connected</dt>
          <dd className="tabular-nums">{formatAge(h.conns_active_at)}</dd>
        </dl>
      </div>
    </section>
  )
}

function RoutesSection({ data }: { data: TunnelDetail }) {
  const routes = data.routes
  const summary =
    routes.available && routes.count !== undefined
      ? [
          `${routes.count} ${routes.count === 1 ? 'route' : 'routes'}`,
          routes.declared_count !== undefined && `${routes.declared_count} declared by Enclii`,
          routes.undeclared_count ? `${routes.undeclared_count} not declared` : null,
        ]
          .filter(Boolean)
          .join(' · ')
      : undefined
  return (
    <Section id="routes" title="Routes it serves" aside={summary}>
      {!routes.available ? (
        <p className="text-muted-foreground text-sm">
          {data.configuration.detail ?? `The routes could not be read: ${data.configuration.error ?? 'unknown error'}`}
        </p>
      ) : (routes.items ?? []).length === 0 ? (
        <p className="text-muted-foreground text-sm">No hostname is routed through this tunnel.</p>
      ) : (
        <>
          {routes.by_namespace && routes.by_namespace.length > 0 && (
            <ul className="flex flex-wrap gap-1.5" aria-label="Routes by namespace">
              {routes.by_namespace.map((ns) => (
                <li key={ns.namespace} className="bg-muted/40 rounded px-2 py-0.5 text-xs">
                  <span className="font-mono">{ns.namespace}</span>{' '}
                  <span className="text-muted-foreground tabular-nums">{ns.routes}</span>
                </li>
              ))}
            </ul>
          )}
          <DataTable head={['Hostname', 'Origin', 'Declared by']}>
            {(routes.items ?? []).map((route) => (
              <tr key={`${route.hostname}${route.path ?? ''}`} className="border-border border-t align-top">
                <td className="p-3">
                  <span className="break-all font-mono text-xs">{route.hostname}</span>
                  {route.path && <span className="text-muted-foreground font-mono text-xs">{route.path}</span>}
                </td>
                <td className="p-3">
                  <OriginCell service={route.service} backend={route.backend} />
                </td>
                <td className="p-3">
                  <DeclaredBadges declared={routes.declared_error ? undefined : route.declared_by} />
                </td>
              </tr>
            ))}
          </DataTable>
          {routes.catch_all && (
            <SourceNote>
              Anything else on this tunnel answers <code className="text-foreground font-mono">{routes.catch_all}</code>.
            </SourceNote>
          )}
        </>
      )}
    </Section>
  )
}

function ConnectorsSection({ data }: { data: TunnelDetail }) {
  const section = data.connectors
  return (
    <Section id="connectors" title="Connectors">
      {!section.available ? (
        <p className="text-muted-foreground text-sm">The connectors could not be read: {section.error ?? 'unknown error'}</p>
      ) : (section.items ?? []).length === 0 ? (
        <p className="text-muted-foreground text-sm">No cloudflared process runs this tunnel: nothing it routes is reachable.</p>
      ) : (
        <DataTable head={['Connector', 'cloudflared', 'Connections', 'Data centres', 'Configuration', 'Started']}>
          {(section.items ?? []).map((c) => (
            <tr key={c.id} className="border-border border-t align-top">
              <td className="p-3 font-mono text-xs" title={c.id}>
                {shortId(c.id)}
              </td>
              <td className="p-3 text-xs">
                <div className="font-mono">{c.version || '—'}</div>
                <div className="text-muted-foreground">{c.arch}</div>
              </td>
              <td className="p-3 tabular-nums">
                {c.connections}
                {c.pending_reconnect > 0 && (
                  <span className="text-status-warning-muted-foreground text-xs"> · {c.pending_reconnect} reconnecting</span>
                )}
              </td>
              <td className="p-3 font-mono text-xs">{c.colos.length > 0 ? c.colos.join(' ') : '—'}</td>
              <td className="p-3">
                {c.behind_config ? (
                  <ToneBadge tone="warning">Version {c.config_version}, behind</ToneBadge>
                ) : (
                  <span className="tabular-nums">Version {c.config_version}</span>
                )}
              </td>
              <td className="text-muted-foreground p-3 tabular-nums">{formatAge(c.run_at)}</td>
            </tr>
          ))}
        </DataTable>
      )}
    </Section>
  )
}

function LimitsPanel({ data }: { data: TunnelDetail }) {
  const { replicas, configuration_bytes: bytes } = data.limits
  return (
    <section aria-labelledby="limits-heading" className="border-border bg-card/50 space-y-4 rounded-lg border p-4">
      <h3 id="limits-heading" className="text-sm font-semibold">
        Usage against limits
      </h3>
      {replicas && <LimitMeter label="Connectors (replicas)" row={replicas} />}
      {bytes && <LimitMeter label="Configuration size" row={{ ...bytes, unit: '' }} format={formatDecimalBytes} />}
      {!replicas && !bytes && <p className="text-muted-foreground text-sm">Neither the connectors nor the configuration could be read.</p>}
      <SourceNote>{data.limits.source}.</SourceNote>
    </section>
  )
}
