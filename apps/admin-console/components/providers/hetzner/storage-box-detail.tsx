'use client'

import { useCallback, useEffect, useState } from 'react'
import Link from 'next/link'
import { ArrowLeft, Archive, CalendarClock, Camera, KeyRound, RefreshCw, ShieldCheck, UserPlus } from 'lucide-react'
import { Button } from '@enclii/ui-components/button'
import { Badge } from '@enclii/ui-components/badge'
import { providerApi } from '@/lib/provider-api'
import { OperationPlanDialog } from '@/components/providers/operation-plan-dialog'
import type { OperatorResponse } from '@/types/providers'
import type { HetznerAccessSettings, StorageBoxDetail } from '@/types/hetzner'
import {
  BoxStatusBadge,
  ErrorPanel,
  formatAge,
  formatBytes,
  FreshnessBadge,
  NotConfiguredPanel,
  SkeletonBlock,
  UsageMeter,
  WarningsPanel,
} from '@/components/providers/hetzner/parts'
import {
  describePlan,
  draftFromPlan,
  draftProblems,
  draftToArgs,
  SnapshotPlanForm,
  type SnapshotPlanDraft,
} from '@/components/providers/hetzner/snapshot-plan-form'

function describeAccess(access: HetznerAccessSettings): string {
  const on = [
    'SFTP',
    access.ssh_enabled && 'SSH',
    access.samba_enabled && 'Samba',
    access.webdav_enabled && 'WebDAV',
  ].filter(Boolean)
  return `${on.join(', ')}${access.reachable_externally ? ' · reachable from outside Hetzner' : ' · Hetzner network only'}`
}

function countOf(count: number | undefined, limit: number | null | undefined): string {
  if (count === undefined) return '—'
  return limit === null || limit === undefined ? String(count) : `${count} of ${limit}`
}

type Operation = 'snapshot' | 'protection' | 'snapshot-plan' | 'writer'

export function StorageBoxDetailView({ boxId }: { boxId: string }) {
  const [response, setResponse] = useState<OperatorResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [operation, setOperation] = useState<Operation | null>(null)
  const [planDraft, setPlanDraft] = useState<SnapshotPlanDraft | null>(null)
  const [writerStream, setWriterStream] = useState<string | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      setResponse(await providerApi.hetznerStorage(boxId))
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to read the Storage Box')
    } finally {
      setLoading(false)
    }
  }, [boxId])

  useEffect(() => {
    load()
  }, [load])

  const data = response?.status === 'succeeded' ? (response.data as unknown as StorageBoxDetail) : null
  const box = data?.storage_box
  const automaticLimit = box?.storage_box_type.automatic_snapshot_limit ?? null

  const startOperation = (next: Operation) => {
    if (next === 'snapshot-plan' && box) setPlanDraft(draftFromPlan(box.snapshot_plan, automaticLimit))
    setOperation(next)
  }
  const planArgs = planDraft ? draftToArgs(planDraft) : {}

  return (
    <div className="space-y-6">
      <Link
        href="/providers/hetzner"
        className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5 text-sm"
      >
        <ArrowLeft className="size-4" />
        Hetzner
      </Link>

      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex items-start gap-3">
          <div className="bg-primary/10 border-primary/20 rounded-lg border p-2">
            <Archive className="text-primary size-5" />
          </div>
          <div>
            <h2 className="text-lg font-semibold">{box ? box.name || `Storage Box ${box.id}` : `Storage Box ${boxId}`}</h2>
            <p className="text-muted-foreground text-sm">
              {box ? (
                <>
                  Storage Box · {box.storage_box_type.name.toUpperCase()} · {box.location.city || box.location.name} ·{' '}
                  <span className="font-mono">#{box.id}</span>
                </>
              ) : (
                'Hetzner Storage Box'
              )}
            </p>
          </div>
        </div>
        <Button variant="outline" size="sm" onClick={load} disabled={loading} className="gap-2">
          <RefreshCw className={`size-4 ${loading ? 'animate-spin' : ''}`} />
          Refresh
        </Button>
      </div>

      {error && <ErrorPanel message={error} />}
      {loading && !response && (
        <div className="space-y-4">
          <SkeletonBlock className="h-28" />
          <SkeletonBlock className="h-48" />
        </div>
      )}
      {response?.status === 'adapter_unconfigured' && <NotConfiguredPanel response={response} />}
      {response && (response.status === 'failed' || response.status === 'invalid_request') && (
        <ErrorPanel message={[response.summary, ...(response.warnings ?? [])].filter(Boolean).join(': ')} />
      )}

      {data && box && (
        <>
          <HealthBand data={data} />

          <WarningsPanel warnings={response?.warnings} />

          <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_320px]">
            <div className="min-w-0 space-y-6">
              <StreamsSection
                data={data}
                onEnroll={(stream) => {
                  setWriterStream(stream)
                  setOperation('writer')
                }}
              />
              <SnapshotsSection data={data} />
              <SubaccountsSection data={data} />
            </div>
            <aside className="space-y-6">
              <OperationsPanel data={data} onOperation={startOperation} />
              <FoldersAndKeys data={data} />
            </aside>
          </div>

          <OperationPlanDialog
            open={operation === 'snapshot'}
            onOpenChange={(open) => !open && setOperation(null)}
            title="Take a manual snapshot"
            description={`A snapshot of ${box.name} as it stands now. Enclii never deletes snapshots.`}
            provider="hetzner"
            action="storage-snapshot-apply"
            requestBody={{ args: { target: String(box.id) } }}
            canApply={(plan) => plan.status === 'ready_to_apply'}
            applyBodyFromPlan={(plan) => ({
              args: { target: String(box.id), expect_plan: String(plan.data?.plan_fingerprint ?? '') },
            })}
            onSuccess={() => load()}
          />
          <OperationPlanDialog
            open={operation === 'protection'}
            onOpenChange={(open) => !open && setOperation(null)}
            title={box.protection.delete ? 'Turn delete protection off' : 'Turn delete protection on'}
            description={
              box.protection.delete
                ? 'With protection off, the box can be deleted from the Hetzner Console or API.'
                : 'With protection on, the box cannot be deleted until protection is turned off again.'
            }
            provider="hetzner"
            action="storage-protection-apply"
            requestBody={{ args: { target: String(box.id), delete_protection: box.protection.delete ? 'off' : 'on' } }}
            canApply={(plan) => plan.status === 'ready_to_apply'}
            applyBodyFromPlan={(plan) => ({
              args: {
                target: String(box.id),
                delete_protection: box.protection.delete ? 'off' : 'on',
                expect_plan: String(plan.data?.plan_fingerprint ?? ''),
              },
            })}
            onSuccess={() => load()}
          />
          <OperationPlanDialog
            open={operation === 'snapshot-plan'}
            onOpenChange={(open) => !open && setOperation(null)}
            title={box.snapshot_plan ? 'Change the snapshot plan' : 'Enable automatic snapshots'}
            description={`Hetzner keeps one plan per box and runs it in UTC. Current plan: ${describePlan(box.snapshot_plan)}.`}
            provider="hetzner"
            action="storage-snapshot-plan-apply"
            requestBody={{ args: { target: String(box.id), ...planArgs } }}
            canPlan={planDraft !== null && draftProblems(planDraft, automaticLimit).length === 0}
            canApply={(plan) => plan.status === 'ready_to_apply'}
            applyBodyFromPlan={(plan) => ({
              args: { target: String(box.id), ...planArgs, expect_plan: String(plan.data?.plan_fingerprint ?? '') },
            })}
            onSuccess={() => load()}
          >
            {planDraft && (
              <SnapshotPlanForm
                draft={planDraft}
                onChange={setPlanDraft}
                automaticLimit={automaticLimit}
                automaticCount={data.snapshots.automatic_count}
              />
            )}
          </OperationPlanDialog>
          <OperationPlanDialog
            open={operation === 'writer' && writerStream !== null}
            onOpenChange={(open) => !open && setOperation(null)}
            title={`Enroll the ${writerStream ?? ''} writer`}
            description={`Creates a subaccount whose home is the stream's folder, with a password and key Enclii generates and keeps in Vault, and installs the key on the box. Nobody sees the credentials.`}
            provider="hetzner"
            action="storage-writer-apply"
            requestBody={{ args: { target: String(box.id), stream: writerStream ?? '' } }}
            canApply={(plan) => plan.status === 'ready_to_apply'}
            applyBodyFromPlan={(plan) => ({
              args: { target: String(box.id), stream: writerStream ?? '', expect_plan: String(plan.data?.plan_fingerprint ?? '') },
            })}
            onSuccess={() => load()}
          />
        </>
      )}
    </div>
  )
}

// Health: everything an operator checks first, in one band.
function HealthBand({ data }: { data: StorageBoxDetail }) {
  const box = data.storage_box
  return (
    <section aria-label="Health" className="border-border bg-card/50 rounded-lg border p-5">
      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)]">
        <div className="space-y-3">
          <div className="flex items-center gap-2">
            <BoxStatusBadge status={box.status} />
            {box.protection.delete ? (
              <Badge className="bg-status-success-muted text-status-success-muted-foreground font-medium">Delete protection on</Badge>
            ) : (
              <Badge className="bg-status-warning-muted text-status-warning-muted-foreground font-medium">Delete protection off</Badge>
            )}
          </div>
          <UsageMeter usage={data.usage} />
          <p className="text-muted-foreground text-xs tabular-nums">
            Data {formatBytes(data.usage.data_bytes)} · snapshots {formatBytes(data.usage.snapshot_bytes)}
          </p>
        </div>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Latest snapshot</dt>
          <dd className="tabular-nums">
            {data.snapshots.latest_at ? formatAge(data.snapshots.latest_at) : data.snapshots.available ? 'None' : 'Unreadable'}
          </dd>
          <dt className="text-muted-foreground">Snapshot plan</dt>
          <dd>{describePlan(box.snapshot_plan)}</dd>
          <dt className="text-muted-foreground">Access</dt>
          <dd>{describeAccess(box.access_settings)}</dd>
          <dt className="text-muted-foreground">Server</dt>
          <dd className="break-all font-mono text-xs leading-5">
            {box.username && box.server ? `${box.username}@${box.server}` : '—'}
          </dd>
        </dl>
      </div>
    </section>
  )
}

function StreamFreshnessCell({ stream }: { stream: StorageBoxDetail['streams'][number] }) {
  const { freshness } = stream
  return (
    <div className="space-y-1">
      <FreshnessBadge status={freshness.status} />
      {freshness.last_write_at ? (
        <p className="text-muted-foreground text-xs tabular-nums" title={freshness.last_write_at}>
          Last write {formatAge(freshness.last_write_at)}
        </p>
      ) : null}
      {freshness.last_run && !freshness.last_run.succeeded && (
        <p className="text-status-warning-muted-foreground text-xs">Newest run failed</p>
      )}
    </div>
  )
}

function StreamsSection({ data, onEnroll }: { data: StorageBoxDetail; onEnroll: (stream: string) => void }) {
  const writeReady = data.credential.write_configured && data.storage_box.status === 'active'
  return (
    <section aria-labelledby="streams-heading" className="space-y-2">
      <h3 id="streams-heading" className="text-sm font-semibold">
        Backup streams
      </h3>
      <div className="border-border overflow-x-auto rounded-lg border">
        <table className="w-full text-sm">
          <thead className="bg-muted/40 text-left text-xs">
            <tr>
              <th className="p-3 font-semibold">Stream</th>
              <th className="p-3 font-semibold">On the box</th>
              <th className="p-3 font-semibold">Writer</th>
              <th className="p-3 font-semibold">Freshness</th>
            </tr>
          </thead>
          <tbody>
            {data.streams.map((stream) => {
              const enrollment = stream.enrollment
              const canEnroll = enrollment?.enrollable && !enrollment.enrolled
              return (
                <tr key={stream.name} className="border-border border-t align-top">
                  <td className="p-3">
                    <div className="font-medium">{stream.name}</div>
                    <div className="text-muted-foreground font-mono text-xs">{stream.folder}</div>
                  </td>
                  <td className="p-3">
                    {stream.present_on_box === undefined ? '—' : stream.present_on_box ? 'Yes' : 'No'}
                  </td>
                  <td className="text-muted-foreground max-w-sm space-y-2 p-3 text-xs">
                    <p>{stream.writer.detail ?? '—'}</p>
                    {canEnroll && (
                      <Button
                        variant="outline"
                        size="sm"
                        className="gap-1.5"
                        disabled={!writeReady}
                        onClick={() => onEnroll(stream.name)}
                        aria-label={`Enroll the ${stream.name} writer`}
                      >
                        <UserPlus className="size-3.5" />
                        Enroll writer
                      </Button>
                    )}
                  </td>
                  <td className="p-3">
                    <StreamFreshnessCell stream={stream} />
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </section>
  )
}

function SnapshotsSection({ data }: { data: StorageBoxDetail }) {
  return (
    <section aria-labelledby="snapshots-heading" className="space-y-2">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h3 id="snapshots-heading" className="text-sm font-semibold">
          Snapshots
        </h3>
        {data.snapshots.available && (
          <p className="text-muted-foreground text-xs tabular-nums">
            Manual {countOf(data.snapshots.manual_count, data.snapshots.manual_limit)} · automatic{' '}
            {countOf(data.snapshots.automatic_count, data.snapshots.automatic_limit)}
          </p>
        )}
      </div>
      {!data.snapshots.available ? (
        <ErrorPanel message={`Snapshots could not be read: ${data.snapshots.error ?? 'unknown error'}`} />
      ) : (data.snapshots.items ?? []).length === 0 ? (
        <p className="text-muted-foreground text-sm">No snapshots.</p>
      ) : (
        <div className="border-border overflow-x-auto rounded-lg border">
          <table className="w-full text-sm">
            <thead className="bg-muted/40 text-left text-xs">
              <tr>
                <th className="p-3 font-semibold">Taken</th>
                <th className="p-3 font-semibold">Name</th>
                <th className="p-3 font-semibold">Kind</th>
                <th className="p-3 text-right font-semibold">Size</th>
              </tr>
            </thead>
            <tbody>
              {(data.snapshots.items ?? []).map((snap) => (
                <tr key={snap.id} className="border-border border-t align-top">
                  <td className="whitespace-nowrap p-3 tabular-nums" title={snap.created}>
                    {formatAge(snap.created)}
                  </td>
                  <td className="p-3">
                    <div className="font-mono text-xs">{snap.name}</div>
                    {snap.description && <div className="text-muted-foreground text-xs">{snap.description}</div>}
                  </td>
                  <td className="p-3">{snap.is_automatic ? 'Automatic' : 'Manual'}</td>
                  <td className="p-3 text-right tabular-nums">{formatBytes(snap.stats.size)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

function SubaccountsSection({ data }: { data: StorageBoxDetail }) {
  return (
    <section aria-labelledby="subaccounts-heading" className="space-y-2">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h3 id="subaccounts-heading" className="text-sm font-semibold">
          Subaccounts
        </h3>
        {data.subaccounts.available && (
          <p className="text-muted-foreground text-xs tabular-nums">
            {countOf(data.subaccounts.count, data.subaccounts.limit)}
          </p>
        )}
      </div>
      {!data.subaccounts.available ? (
        <ErrorPanel message={`Subaccounts could not be read: ${data.subaccounts.error ?? 'unknown error'}`} />
      ) : (data.subaccounts.items ?? []).length === 0 ? (
        <p className="text-muted-foreground text-sm">
          No subaccounts: every writer uses the box&apos;s main account.
        </p>
      ) : (
        <div className="border-border overflow-x-auto rounded-lg border">
          <table className="w-full text-sm">
            <thead className="bg-muted/40 text-left text-xs">
              <tr>
                <th className="p-3 font-semibold">Username</th>
                <th className="p-3 font-semibold">Home directory</th>
                <th className="p-3 font-semibold">Access</th>
              </tr>
            </thead>
            <tbody>
              {(data.subaccounts.items ?? []).map((sub) => (
                <tr key={sub.id} className="border-border border-t align-top">
                  <td className="p-3">
                    <div className="font-mono text-xs">{sub.username}</div>
                    {sub.description && <div className="text-muted-foreground text-xs">{sub.description}</div>}
                  </td>
                  <td className="p-3 font-mono text-xs">/{sub.home_directory.replace(/^\//, '')}</td>
                  <td className="p-3 text-xs">
                    {sub.access_settings.readonly ? 'Read-only' : 'Read-write'} ·{' '}
                    {describeAccess(sub.access_settings)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

function OperationsPanel({ data, onOperation }: { data: StorageBoxDetail; onOperation: (operation: Operation) => void }) {
  const box = data.storage_box
  const writeReady = data.credential.write_configured
  return (
    <section aria-labelledby="operations-heading" className="border-border bg-card/50 rounded-lg border p-4">
      <h3 id="operations-heading" className="text-sm font-semibold">
        Operations
      </h3>
      <p className="text-muted-foreground mt-1 text-xs">
        Each runs a dry-run plan first, then applies exactly that plan with an audit reason.
      </p>
      <div className="mt-4 space-y-3">
        <Button
          variant="outline"
          className="w-full justify-start gap-2"
          disabled={!writeReady || box.status !== 'active'}
          onClick={() => onOperation('snapshot')}
        >
          <Camera className="size-4" />
          Take a manual snapshot
        </Button>
        <Button
          variant="outline"
          className="w-full justify-start gap-2"
          disabled={!writeReady || box.status !== 'active'}
          onClick={() => onOperation('protection')}
        >
          <ShieldCheck className="size-4" />
          {box.protection.delete ? 'Turn delete protection off' : 'Turn delete protection on'}
        </Button>
        <Button
          variant="outline"
          className="w-full justify-start gap-2"
          disabled={!writeReady || box.status !== 'active'}
          onClick={() => onOperation('snapshot-plan')}
        >
          <CalendarClock className="size-4" />
          {box.snapshot_plan ? 'Change the snapshot plan' : 'Enable automatic snapshots'}
        </Button>
      </div>
      {!writeReady && (
        <p className="text-muted-foreground mt-3 text-xs">
          Unavailable until the read-and-write token is stored with{' '}
          <code className="text-foreground">enclii secrets intake {data.credential.write_intake_target}</code>.
        </p>
      )}
    </section>
  )
}

function FoldersAndKeys({ data }: { data: StorageBoxDetail }) {
  return (
    <>
      <section aria-labelledby="folders-heading" className="space-y-2">
        <h3 id="folders-heading" className="text-sm font-semibold">
          Top-level folders
        </h3>
        {!data.folders.available ? (
          <p className="text-muted-foreground text-xs">Unreadable: {data.folders.error}</p>
        ) : (data.folders.root ?? []).length === 0 ? (
          <p className="text-muted-foreground text-sm">The box is empty.</p>
        ) : (
          <ul className="flex flex-wrap gap-1.5">
            {(data.folders.root ?? []).map((name) => (
              <li key={name} className="bg-muted/40 rounded px-2 py-0.5 font-mono text-xs">
                /{name}
              </li>
            ))}
          </ul>
        )}
        <p className="text-muted-foreground text-xs">Hetzner lists names only, without sizes or dates.</p>
      </section>

      <section aria-labelledby="keys-heading" className="space-y-2">
        <h3 id="keys-heading" className="flex items-center gap-2 text-sm font-semibold">
          <KeyRound className="text-muted-foreground size-4" />
          Authorized SSH keys
        </h3>
        <p className="text-muted-foreground text-xs">{data.ssh_keys.detail}</p>
      </section>
    </>
  )
}
