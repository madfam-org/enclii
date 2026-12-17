'use client'

import { useCallback } from 'react'
import { LockKeyhole } from 'lucide-react'
import { providerApi } from '@/lib/provider-api'
import {
  DataTable,
  formatAge,
  LimitMeter,
  OperationsList,
  ReadStates,
  ResourceHeader,
  Section,
  SourceNote,
  ToneBadge,
  useOperatorRead,
  WarningsPanel,
  type Tone,
} from '@/components/providers/estate-parts'
import { DeclaredBadges, OriginCell } from '@/components/providers/cloudflare/parts'
import type { AccessAppDetail, AccessPolicyRow } from '@/types/cloudflare-estate'

const decisionTone: Record<string, Tone> = {
  allow: 'success',
  deny: 'error',
  bypass: 'warning',
  non_identity: 'info',
}

// A rule's selectors as Cloudflare names them (email_domain, group, ...),
// in words.
function describeKinds(count: number, kinds: string[]): string {
  if (count === 0) return '—'
  const words = kinds.map((k) => k.replace(/_/g, ' '))
  return `${count}: ${words.join(', ')}`
}

export function AccessAppDetailView({ appId }: { appId: string }) {
  const read = useCallback(() => providerApi.cloudflareAccess(appId), [appId])
  const { response, loading, error, load } = useOperatorRead(read, 'Failed to read the Access application')
  const data = response?.status === 'succeeded' ? (response.data as unknown as AccessAppDetail) : null
  const app = data?.application

  return (
    <div className="space-y-6">
      <ResourceHeader
        backHref="/providers/cloudflare"
        backLabel="Cloudflare"
        icon={LockKeyhole}
        title={app?.name || `Access application ${appId}`}
        subtitle={
          <>
            Access application{app?.type && <> · {app.type.replace(/_/g, '-')}</>} ·{' '}
            <span className="font-mono text-xs">{app?.id ?? appId}</span>
          </>
        }
        loading={loading}
        onRefresh={load}
      />

      <ReadStates response={response} loading={loading} error={error} unconfiguredTitle="Enclii cannot read Cloudflare yet" skeleton="h-40" />

      {data && app && (
        <>
          <HealthBand data={data} />
          <WarningsPanel warnings={response?.warnings} />
          <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_320px]">
            <div className="min-w-0 space-y-6">
              <ProtectsSection data={data} />
              <PoliciesSection policies={data.policies} />
            </div>
            <aside className="space-y-6">
              <section aria-labelledby="limits-heading" className="border-border bg-card/50 space-y-4 rounded-lg border p-4">
                <h3 id="limits-heading" className="text-sm font-semibold">
                  Usage against limits
                </h3>
                <LimitMeter label="Domains" row={data.limits.domains} />
                <LimitMeter label="Rules across its policies" row={data.limits.rules} />
                <SourceNote>{data.limits.source}.</SourceNote>
              </section>
              <OperationsList operations={data.operations} />
            </aside>
          </div>
        </>
      )}
    </div>
  )
}

function HealthBand({ data }: { data: AccessAppDetail }) {
  const app = data.application
  const h = data.health
  return (
    <section aria-label="Health" className="border-border bg-card/50 rounded-lg border p-5">
      <div className="grid gap-6 lg:grid-cols-[minmax(0,0.8fr)_minmax(0,1.4fr)]">
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            {h.open_to_all ? (
              <ToneBadge tone="error">Open to everyone</ToneBadge>
            ) : h.allow_policies > 0 ? (
              <ToneBadge tone="success">Restricted</ToneBadge>
            ) : (
              <ToneBadge tone="warning">Nobody allowed in</ToneBadge>
            )}
          </div>
          <p className="text-sm tabular-nums">
            <span className="font-medium">
              {h.policies} {h.policies === 1 ? 'policy' : 'policies'}
            </span>
            <span className="text-muted-foreground">
              {' '}
              · {h.allow_policies} {h.allow_policies === 1 ? 'allows' : 'allow'}
            </span>
          </p>
        </div>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Session</dt>
          <dd>{app.session_duration || '—'}</dd>
          <dt className="text-muted-foreground">Identity providers</dt>
          <dd>
            {app.allowed_idps === 0 ? 'Every one the account has' : <span className="tabular-nums">{app.allowed_idps}</span>}
            {app.auto_redirect_to_identity && <span className="text-muted-foreground"> · redirects straight to it</span>}
          </dd>
          <dt className="text-muted-foreground">App launcher</dt>
          <dd>{app.app_launcher_visible ? 'Listed' : 'Hidden'}</dd>
          <dt className="text-muted-foreground">Changed</dt>
          <dd className="tabular-nums" title={app.updated_at}>
            {formatAge(app.updated_at)}
          </dd>
        </dl>
      </div>
    </section>
  )
}

function ProtectsSection({ data }: { data: AccessAppDetail }) {
  const p = data.protects
  const enclii = data.enclii_domains
  return (
    <Section id="protects" title="Hostnames it secures" aside={`${p.count} of ${data.limits.domains.limit}`}>
      {p.items.length === 0 ? (
        <p className="text-muted-foreground text-sm">The application names no public hostname.</p>
      ) : (
        <DataTable head={['Hostname', 'Served by', 'Declared by']}>
          {p.items.map((host) => (
            <tr key={host.domain} className="border-border border-t align-top">
              <td className="break-all p-3 font-mono text-xs">{host.domain}</td>
              <td className="p-3">
                {!p.routes_available ? (
                  <span className="text-muted-foreground text-xs">Unknown</span>
                ) : host.tunnel_route ? (
                  <OriginCell service={host.tunnel_route.service} backend={host.tunnel_route.backend} />
                ) : (
                  <span className="text-muted-foreground text-xs">Not routed through the platform tunnel</span>
                )}
              </td>
              <td className="p-3">
                <DeclaredBadges declared={p.declared_available ? host.declared_by : undefined} />
              </td>
            </tr>
          ))}
        </DataTable>
      )}
      {p.routes_error && <SourceNote>{p.routes_error}.</SourceNote>}
      {p.declared_error && <SourceNote>Which hostnames Enclii declares is unknown: {p.declared_error}.</SourceNote>}
      <SourceNote>
        {!enclii.available
          ? `Whether an Enclii custom domain created this application is unknown: ${enclii.error}.`
          : (enclii.items ?? []).length === 0
            ? 'No Enclii custom domain created this application: it was made outside Enclii.'
            : `Created by the Zero Trust setting of Enclii custom domain${(enclii.items ?? []).length === 1 ? '' : 's'} ${(enclii.items ?? []).join(', ')}.`}
      </SourceNote>
    </Section>
  )
}

function PoliciesSection({ policies }: { policies: AccessPolicyRow[] }) {
  return (
    <Section id="policies" title="Policies" aside="In the order Access evaluates them">
      {policies.length === 0 ? (
        <p className="text-muted-foreground text-sm">No policy: Access denies every request.</p>
      ) : (
        <DataTable head={['#', 'Policy', 'Decision', 'Include', 'Require', 'Exclude']}>
          {policies.map((p) => (
            <tr key={p.id} className="border-border border-t align-top">
              <td className="text-muted-foreground p-3 tabular-nums">{p.precedence}</td>
              <td className="p-3">
                <div className="font-medium">{p.name}</div>
                {p.reusable && <div className="text-muted-foreground text-xs">Reusable policy</div>}
              </td>
              <td className="p-3">
                <ToneBadge tone={decisionTone[p.decision] ?? 'neutral'}>{p.decision.replace(/_/g, ' ')}</ToneBadge>
              </td>
              <td className="p-3 text-xs">{describeKinds(p.include, p.include_kinds)}</td>
              <td className="p-3 text-xs">{describeKinds(p.require, p.require_kinds)}</td>
              <td className="p-3 text-xs">{describeKinds(p.exclude, p.exclude_kinds)}</td>
            </tr>
          ))}
        </DataTable>
      )}
    </Section>
  )
}
