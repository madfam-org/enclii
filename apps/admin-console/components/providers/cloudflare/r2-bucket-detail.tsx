'use client'

import { useCallback } from 'react'
import { Database } from 'lucide-react'
import { providerApi } from '@/lib/provider-api'
import {
  DataTable,
  formatAge,
  formatBytes,
  formatCount,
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
import type { R2BucketDetail } from '@/types/cloudflare-estate'

export function R2BucketDetailView({ bucketName }: { bucketName: string }) {
  const read = useCallback(() => providerApi.cloudflareR2Bucket(bucketName), [bucketName])
  const { response, loading, error, load } = useOperatorRead(read, 'Failed to read the bucket')
  const data = response?.status === 'succeeded' ? (response.data as unknown as R2BucketDetail) : null
  const bucket = data?.bucket

  return (
    <div className="space-y-6">
      <ResourceHeader
        backHref="/providers/cloudflare"
        backLabel="Cloudflare"
        icon={Database}
        title={bucket?.name ?? bucketName}
        subtitle={
          bucket ? (
            <>
              R2 bucket · {(bucket.location || 'no location hint').toUpperCase()} · {bucket.storage_class || 'Standard'}
              {bucket.jurisdiction && bucket.jurisdiction !== 'default' && <> · {bucket.jurisdiction.toUpperCase()} jurisdiction</>}
            </>
          ) : (
            'R2 bucket'
          )
        }
        loading={loading}
        onRefresh={load}
      />

      <ReadStates response={response} loading={loading} error={error} unconfiguredTitle="Enclii cannot read Cloudflare yet" skeleton="h-40" />

      {data && bucket && (
        <>
          <HealthBand data={data} />
          <WarningsPanel warnings={response?.warnings} />
          <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_320px]">
            <div className="min-w-0 space-y-6">
              <DependentsSection data={data} />
              <PublicHostnamesSection data={data} />
            </div>
            <aside className="space-y-6">
              <UsagePanel data={data} />
              <OperationsList operations={data.operations} />
            </aside>
          </div>
        </>
      )}
    </div>
  )
}

function HealthBand({ data }: { data: R2BucketDetail }) {
  const { managed, custom_domains: custom } = data.public_access
  const storage = data.usage.month?.bucket_storage
  const ops = data.usage.month?.bucket_operations
  const errors = ops?.available ? ops.user_errors + ops.internal_errors : undefined
  return (
    <section aria-label="Health" className="border-border bg-card/50 rounded-lg border p-5">
      <div className="grid gap-6 lg:grid-cols-[minmax(0,0.8fr)_minmax(0,1.4fr)]">
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            {data.public_access.exposed ? (
              <ToneBadge tone="warning">Publicly readable</ToneBadge>
            ) : managed.available && custom.available ? (
              <ToneBadge tone="success">Private</ToneBadge>
            ) : (
              <ToneBadge tone="neutral">Public access unknown</ToneBadge>
            )}
          </div>
          <p className="text-sm tabular-nums">
            {storage?.available ? (
              <>
                <span className="font-medium">{formatBytes(storage.payload_bytes)}</span>
                <span className="text-muted-foreground"> in {formatCount(storage.object_count)} objects</span>
              </>
            ) : (
              <span className="text-muted-foreground">Stored size unread</span>
            )}
          </p>
          {storage?.available && <p className="text-muted-foreground text-xs">Measured {formatAge(storage.at)}</p>}
        </div>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">r2.dev URL</dt>
          <dd>{managed.available ? (managed.enabled ? 'On' : 'Off') : 'Unreadable'}</dd>
          <dt className="text-muted-foreground">Custom domains</dt>
          <dd className="tabular-nums">{custom.available ? custom.count : 'Unreadable'}</dd>
          <dt className="text-muted-foreground">Errors this month</dt>
          <dd className="tabular-nums">
            {errors === undefined ? '—' : formatCount(errors)}
            {ops?.available && ops.requests > 0 && (
              <span className="text-muted-foreground"> of {formatCount(ops.requests)} requests</span>
            )}
          </dd>
          <dt className="text-muted-foreground">Created</dt>
          <dd className="tabular-nums" title={data.bucket.creation_date}>
            {formatAge(data.bucket.creation_date)}
          </dd>
        </dl>
      </div>
    </section>
  )
}

function DependentsSection({ data }: { data: R2BucketDetail }) {
  const deps = data.dependents
  const { secrets, pgbackrest, longhorn } = deps
  return (
    <Section
      id="dependents"
      title="What uses it"
      aside={deps.complete ? `${deps.count} ${deps.count === 1 ? 'user' : 'users'} Enclii can see` : 'Partly unread'}
    >
      <div className="space-y-4">
        <div className="space-y-2">
          <h4 className="text-muted-foreground text-xs font-medium">Secrets that bind the bucket</h4>
          {!secrets.available ? (
            <p className="text-muted-foreground text-sm">Unread: {secrets.error}</p>
          ) : (secrets.items ?? []).length === 0 ? (
            <p className="text-muted-foreground text-sm">No Secret in the cluster names this bucket.</p>
          ) : (
            <DataTable head={['Secret', 'Provisioned', 'Credentials']}>
              {(secrets.items ?? []).map((s) => (
                <tr key={`${s.namespace}/${s.secret_name}`} className="border-border border-t align-top">
                  <td className="p-3 font-mono text-xs">
                    <span className="text-muted-foreground">{s.namespace}/</span>
                    {s.secret_name}
                  </td>
                  <td className="p-3">
                    {s.managed ? (
                      <span className="text-sm">
                        By Enclii{s.provisioned_project && <span className="text-muted-foreground"> for {s.provisioned_project}</span>}
                      </span>
                    ) : (
                      <ToneBadge tone="warning">By hand</ToneBadge>
                    )}
                  </td>
                  <td className="p-3">{s.complete ? 'Complete' : <ToneBadge tone="warning">Incomplete</ToneBadge>}</td>
                </tr>
              ))}
            </DataTable>
          )}
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="space-y-2">
            <h4 className="text-muted-foreground text-xs font-medium">pgBackRest repositories</h4>
            {!pgbackrest.available ? (
              <p className="text-muted-foreground text-sm">Unread: {pgbackrest.error}</p>
            ) : (pgbackrest.items ?? []).length === 0 ? (
              <p className="text-muted-foreground text-sm">None writes here.</p>
            ) : (
              <ul className="space-y-1 text-sm">
                {(pgbackrest.items ?? []).map((r) => (
                  <li key={r.repository}>
                    <span className="font-medium">{r.repository}</span>
                    {r.path && <span className="text-muted-foreground font-mono text-xs"> {r.path}</span>}
                  </li>
                ))}
              </ul>
            )}
          </div>
          <div className="space-y-2">
            <h4 className="text-muted-foreground text-xs font-medium">Longhorn backup targets</h4>
            {!longhorn.available ? (
              <p className="text-muted-foreground text-sm">Unread: {longhorn.error}</p>
            ) : (longhorn.items ?? []).length === 0 ? (
              <p className="text-muted-foreground text-sm">None points here.</p>
            ) : (
              <ul className="space-y-1 text-sm">
                {(longhorn.items ?? []).map((t) => (
                  <li key={t.name}>
                    <span className="font-medium">{t.name}</span>
                    {t.path && <span className="text-muted-foreground font-mono text-xs"> /{t.path}</span>}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>
      </div>
    </Section>
  )
}

function PublicHostnamesSection({ data }: { data: R2BucketDetail }) {
  const { managed, custom_domains: custom } = data.public_access
  return (
    <Section id="public" title="Public hostnames">
      {!custom.available ? (
        <p className="text-muted-foreground text-sm">The custom domains could not be read: {custom.error}</p>
      ) : (custom.items ?? []).length === 0 && !(managed.available && managed.enabled) ? (
        <p className="text-muted-foreground text-sm">No hostname serves this bucket: it is reached only with credentials.</p>
      ) : (
        <DataTable head={['Hostname', 'Kind', 'State']}>
          {managed.available && managed.enabled && (
            <tr className="border-border border-t align-top">
              <td className="break-all p-3 font-mono text-xs">{managed.domain}</td>
              <td className="p-3">r2.dev URL</td>
              <td className="p-3">
                <ToneBadge tone="warning">On</ToneBadge>
              </td>
            </tr>
          )}
          {(custom.items ?? []).map((d) => (
            <tr key={d.domain} className="border-border border-t align-top">
              <td className="break-all p-3 font-mono text-xs">{d.domain}</td>
              <td className="p-3">
                Custom domain{d.zoneName && <span className="text-muted-foreground"> in {d.zoneName}</span>}
              </td>
              <td className="p-3">
                {d.enabled ? (
                  <span className="text-sm">
                    On
                    {(d.status.ownership || d.status.ssl) && (
                      <span className="text-muted-foreground text-xs">
                        {' '}
                        · ownership {d.status.ownership ?? '—'}, TLS {d.status.ssl ?? '—'}
                      </span>
                    )}
                  </span>
                ) : (
                  <ToneBadge tone="neutral">Off</ToneBadge>
                )}
              </td>
            </tr>
          ))}
        </DataTable>
      )}
    </Section>
  )
}

function UsagePanel({ data }: { data: R2BucketDetail }) {
  const usage = data.usage
  const month = usage.month
  const limits = usage.account_against_free_allowance
  return (
    <section aria-labelledby="usage-heading" className="border-border bg-card/50 space-y-4 rounded-lg border p-4">
      <div>
        <h3 id="usage-heading" className="text-sm font-semibold">
          Usage against limits
        </h3>
        <p className="text-muted-foreground mt-1 text-xs">
          This calendar month (UTC), the whole account against R2&apos;s free monthly allowance.
        </p>
      </div>
      {!usage.available ? (
        <div className="space-y-2">
          <p className="text-muted-foreground text-sm">{usage.detail ?? 'Usage could not be read.'}</p>
          {!usage.configured && (
            <p className="text-muted-foreground text-xs">
              Switchyard mints that read-only token itself: run{' '}
              <code className="text-foreground font-mono">enclii ops secrets provision-cloudflare-analytics</code>, review the
              plan and apply it.
            </p>
          )}
        </div>
      ) : (
        <>
          {limits?.class_a && (
            <LimitMeter
              label="Class A operations"
              row={limits.class_a}
              note={month?.bucket_operations.available ? <>this bucket {formatCount(month.bucket_operations.class_a)}</> : undefined}
            />
          )}
          {limits?.class_b && (
            <LimitMeter
              label="Class B operations"
              row={limits.class_b}
              note={month?.bucket_operations.available ? <>this bucket {formatCount(month.bucket_operations.class_b)}</> : undefined}
            />
          )}
          {limits?.storage && (
            <LimitMeter
              label="Storage"
              row={{ ...limits.storage, unit: '' }}
              format={formatDecimalBytes}
              note={
                month?.bucket_storage.available ? <>this bucket {formatDecimalBytes(month.bucket_storage.payload_bytes)}</> : undefined
              }
            />
          )}
          {month?.account_operations.detail && <SourceNote>Operations: {month.account_operations.detail}</SourceNote>}
          {month?.account_storage.detail && <SourceNote>Storage: {month.account_storage.detail}</SourceNote>}
          {month && (
            <ul className="text-muted-foreground list-disc space-y-1 pl-4 text-xs">
              {month.notes.map((note) => (
                <li key={note}>{note}</li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  )
}
