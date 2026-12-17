'use client'

import { Badge } from '@enclii/ui-components/badge'
import { cn } from '@/lib/utils'
import { formatBytes, NotConfiguredPanel as EstateNotConfiguredPanel } from '@/components/providers/estate-parts'
import type { OperatorResponse } from '@/types/providers'
import type { StorageBoxUsage, StreamFreshness } from '@/types/hetzner'

export { formatAge, formatBytes } from '@/components/providers/estate-parts'

const statusTone: Record<string, string> = {
  active: 'bg-status-success-muted text-status-success-muted-foreground',
  initializing: 'bg-status-info-muted text-status-info-muted-foreground',
  locked: 'bg-status-warning-muted text-status-warning-muted-foreground',
}

export function BoxStatusBadge({ status }: { status: string }) {
  return (
    <Badge className={cn('font-medium', statusTone[status] ?? 'bg-status-neutral-muted text-status-neutral-muted-foreground')}>
      {status}
    </Badge>
  )
}

const freshnessCopy: Record<StreamFreshness, { label: string; tone: string }> = {
  fresh: { label: 'Fresh', tone: 'bg-status-success-muted text-status-success-muted-foreground' },
  stale: { label: 'Stale', tone: 'bg-status-error-muted text-status-error-muted-foreground' },
  no_writer: { label: 'No writer', tone: 'bg-status-warning-muted text-status-warning-muted-foreground' },
  unmeasured: { label: 'Writer, not measured', tone: 'bg-status-info-muted text-status-info-muted-foreground' },
  unknown: { label: 'Unknown', tone: 'bg-status-neutral-muted text-status-neutral-muted-foreground' },
}

export function FreshnessBadge({ status }: { status: StreamFreshness }) {
  const copy = freshnessCopy[status] ?? freshnessCopy.unknown
  return <Badge className={cn('whitespace-nowrap font-medium', copy.tone)}>{copy.label}</Badge>
}

// The share of the quota in use. The bar is the measurement itself, with the
// exact figures beside it, never a decoration in place of them.
export function UsageMeter({ usage, compact = false }: { usage: StorageBoxUsage; compact?: boolean }) {
  const pct = Math.max(0, Math.min(100, usage.used_percent ?? 0))
  const tone = pct >= 90 ? 'bg-status-error' : pct >= 75 ? 'bg-status-warning' : 'bg-primary'
  const dataPct = usage.quota_bytes > 0 ? (usage.data_bytes / usage.quota_bytes) * 100 : 0
  return (
    <div className={compact ? 'min-w-[160px]' : ''}>
      <div
        className="bg-muted relative h-2 overflow-hidden rounded-full"
        role="meter"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Number(pct.toFixed(1))}
        aria-label="Share of the quota in use"
      >
        <div className={cn('absolute inset-y-0 left-0 opacity-50', tone)} style={{ width: `${pct}%` }} />
        <div className={cn('absolute inset-y-0 left-0', tone)} style={{ width: `${Math.min(dataPct, pct)}%` }} />
      </div>
      <div className="text-muted-foreground mt-1.5 text-xs tabular-nums">
        <span className="text-foreground font-medium">{formatBytes(usage.used_bytes)}</span> of{' '}
        {formatBytes(usage.quota_bytes)}
        {usage.used_percent !== undefined && <> · {usage.used_percent.toFixed(1)}%</>}
      </div>
    </div>
  )
}

// What an operator sees until the read token exists: what is missing, who
// creates it, and the one command that stores it. No value is ever typed here.
export function NotConfiguredPanel({ response }: { response: OperatorResponse }) {
  return <EstateNotConfiguredPanel title="Enclii cannot read the Storage Box yet" response={response} />
}

export { ErrorPanel, SkeletonBlock, WarningsPanel } from '@/components/providers/estate-parts'
