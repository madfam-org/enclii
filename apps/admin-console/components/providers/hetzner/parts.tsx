'use client'

import { KeyRound } from 'lucide-react'
import { Badge } from '@enclii/ui-components/badge'
import { cn } from '@/lib/utils'
import type { OperatorResponse } from '@/types/providers'
import type { StorageBoxUsage, StreamFreshness } from '@/types/hetzner'

// Binary units, labelled as such, so a figure here is never mistaken for a
// decimal one from an invoice.
export function formatBytes(bytes: number | undefined | null): string {
  if (bytes === undefined || bytes === null || !Number.isFinite(bytes)) return '—'
  if (bytes < 1024) return `${bytes} B`
  const units = ['KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let value = bytes / 1024
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[unit]}`
}

export function formatAge(iso: string | undefined): string {
  if (!iso) return '—'
  const ms = Date.now() - new Date(iso).getTime()
  if (!Number.isFinite(ms)) return '—'
  const minutes = Math.floor(ms / 60_000)
  if (minutes < 1) return 'just now'
  if (minutes < 60) return `${minutes} min ago`
  const hours = Math.floor(minutes / 60)
  if (hours < 48) return `${hours} h ago`
  return `${Math.floor(hours / 24)} days ago`
}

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
  return (
    <div className="border-border bg-card/50 rounded-lg border p-5">
      <div className="flex items-start gap-3">
        <KeyRound className="text-muted-foreground mt-0.5 size-5 shrink-0" />
        <div className="space-y-2 text-sm">
          <p className="font-medium">Enclii cannot read the Storage Box yet</p>
          {response.warnings?.map((w) => (
            <p key={w} className="text-muted-foreground">
              {w}
            </p>
          ))}
          {response.next && response.next.length > 0 && (
            <ol className="text-muted-foreground list-decimal space-y-1 pl-5">
              {response.next.map((step) => (
                <li key={step}>{step}</li>
              ))}
            </ol>
          )}
        </div>
      </div>
    </div>
  )
}

export function ErrorPanel({ message }: { message: string }) {
  return (
    <div className="border-destructive/30 bg-destructive/10 text-destructive rounded-lg border p-4 text-sm">
      {message}
    </div>
  )
}

export function WarningsPanel({ warnings }: { warnings?: string[] }) {
  if (!warnings || warnings.length === 0) return null
  return (
    <div className="border-status-warning/30 bg-status-warning-muted text-status-warning-muted-foreground rounded-lg border p-4 text-sm">
      <ul className="space-y-1">
        {warnings.map((w) => (
          <li key={w}>{w}</li>
        ))}
      </ul>
    </div>
  )
}

export function SkeletonBlock({ className }: { className?: string }) {
  return <div className={cn('bg-muted/50 animate-pulse rounded-lg', className)} />
}
