'use client'

import { useCallback, useEffect, useState } from 'react'
import Link from 'next/link'
import { ArrowLeft, KeyRound, RefreshCw, Terminal } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { Badge } from '@enclii/ui-components/badge'
import { Button } from '@enclii/ui-components/button'
import { cn } from '@/lib/utils'
import type { OperatorResponse } from '@/types/providers'

// Building blocks shared by the estate-resource pages (one page per resource
// the operating organization runs: a Storage Box, a tunnel, a bucket, an Access
// application). Every figure comes from the Switchyard API at runtime.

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

// Decimal units, for limits a provider states in them (Cloudflare's "1 MB"
// tunnel configuration, R2's "10 GB-month").
export function formatDecimalBytes(bytes: number | undefined | null): string {
  if (bytes === undefined || bytes === null || !Number.isFinite(bytes)) return '—'
  if (bytes < 1000) return `${bytes} B`
  const units = ['kB', 'MB', 'GB', 'TB', 'PB']
  let value = bytes / 1000
  let unit = 0
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000
    unit++
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[unit]}`
}

export function formatCount(n: number | undefined | null): string {
  if (n === undefined || n === null || !Number.isFinite(n)) return '—'
  return n.toLocaleString('en-US')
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

// What an operator sees until a credential exists: what is missing, who
// creates it, and the command that stores it. No value is ever typed here.
export function NotConfiguredPanel({ title, response }: { title: string; response: OperatorResponse }) {
  return (
    <div className="border-border bg-card/50 rounded-lg border p-5">
      <div className="flex items-start gap-3">
        <KeyRound className="text-muted-foreground mt-0.5 size-5 shrink-0" />
        <div className="space-y-2 text-sm">
          <p className="font-medium">{title}</p>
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

// One read of a provider operation, with refresh. A thrown error is the
// server's refusal or a transport failure; a returned response carries its
// own status.
export function useOperatorRead(read: () => Promise<OperatorResponse>, failure: string, refreshKey = 0) {
  const [response, setResponse] = useState<OperatorResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      setResponse(await read())
    } catch (err) {
      setError(err instanceof Error ? err.message : failure)
    } finally {
      setLoading(false)
    }
  }, [read, failure])

  useEffect(() => {
    load()
  }, [load, refreshKey])

  return { response, loading, error, load }
}

// Every state of a read other than success: loading, refusal, unconfigured,
// failed or invalid. Renders nothing once data has arrived.
export function ReadStates({
  response,
  loading,
  error,
  unconfiguredTitle,
  skeleton = 'h-24',
}: {
  response: OperatorResponse | null
  loading: boolean
  error: string | null
  unconfiguredTitle: string
  skeleton?: string
}) {
  return (
    <>
      {error && <ErrorPanel message={error} />}
      {loading && !response && !error && <SkeletonBlock className={skeleton} />}
      {response?.status === 'adapter_unconfigured' && <NotConfiguredPanel title={unconfiguredTitle} response={response} />}
      {response && (response.status === 'failed' || response.status === 'invalid_request') && (
        <div className="space-y-2">
          <ErrorPanel message={[response.summary, ...(response.warnings ?? [])].filter(Boolean).join(': ')} />
          {response.next && response.next.length > 0 && (
            <ol className="text-muted-foreground list-decimal space-y-1 pl-5 text-sm">
              {response.next.map((step) => (
                <li key={step}>{step}</li>
              ))}
            </ol>
          )}
        </div>
      )}
    </>
  )
}

export function RefreshButton({ loading, onClick }: { loading: boolean; onClick: () => void }) {
  return (
    <Button variant="outline" size="sm" onClick={onClick} disabled={loading} className="gap-2">
      <RefreshCw className={`size-4 ${loading ? 'animate-spin' : ''}`} />
      Refresh
    </Button>
  )
}

// The head of a resource page: the way back, what the resource is, and its
// identity as the provider names it.
export function ResourceHeader({
  backHref,
  backLabel,
  icon: Icon,
  title,
  subtitle,
  badges,
  loading,
  onRefresh,
}: {
  backHref: string
  backLabel: string
  icon: LucideIcon
  title: string
  subtitle: React.ReactNode
  badges?: React.ReactNode
  loading: boolean
  onRefresh: () => void
}) {
  return (
    <>
      <Link href={backHref} className="text-muted-foreground hover:text-foreground inline-flex items-center gap-1.5 text-sm">
        <ArrowLeft className="size-4" />
        {backLabel}
      </Link>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          <div className="bg-primary/10 border-primary/20 rounded-lg border p-2">
            <Icon className="text-primary size-5" />
          </div>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="break-all text-lg font-semibold">{title}</h2>
              {badges}
            </div>
            <p className="text-muted-foreground text-sm">{subtitle}</p>
          </div>
        </div>
        <RefreshButton loading={loading} onClick={onRefresh} />
      </div>
    </>
  )
}

export type Tone = 'success' | 'warning' | 'error' | 'info' | 'neutral'

const toneClass: Record<Tone, string> = {
  success: 'bg-status-success-muted text-status-success-muted-foreground',
  warning: 'bg-status-warning-muted text-status-warning-muted-foreground',
  error: 'bg-status-error-muted text-status-error-muted-foreground',
  info: 'bg-status-info-muted text-status-info-muted-foreground',
  neutral: 'bg-status-neutral-muted text-status-neutral-muted-foreground',
}

export function ToneBadge({ tone, children }: { tone: Tone; children: React.ReactNode }) {
  return <Badge className={cn('whitespace-nowrap font-medium', toneClass[tone])}>{children}</Badge>
}

export type LimitRow = { used: number; limit: number; unit: string; used_percent?: number }

// One measurement against a published limit: the bar is the share used, the
// exact figures sit beside it.
export function LimitMeter({
  label,
  row,
  format = formatCount,
  note,
}: {
  label: string
  row: LimitRow
  format?: (n: number) => string
  note?: React.ReactNode
}) {
  const pct = Math.max(0, Math.min(100, row.used_percent ?? (row.limit > 0 ? (row.used / row.limit) * 100 : 0)))
  const tone = pct >= 90 ? 'bg-status-error' : pct >= 75 ? 'bg-status-warning' : 'bg-primary'
  return (
    <div className="space-y-1.5">
      <div className="flex items-baseline justify-between gap-3 text-sm">
        <span>{label}</span>
        <span className="text-muted-foreground text-xs tabular-nums">{pct < 0.1 && row.used > 0 ? '<0.1' : pct.toFixed(pct < 10 ? 1 : 0)}%</span>
      </div>
      <div
        className="bg-muted relative h-2 overflow-hidden rounded-full"
        role="meter"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Number(pct.toFixed(1))}
      >
        <div className={cn('absolute inset-y-0 left-0', tone)} style={{ width: `${Math.max(pct, row.used > 0 ? 0.5 : 0)}%` }} />
      </div>
      <p className="text-muted-foreground text-xs tabular-nums">
        <span className="text-foreground font-medium">{format(row.used)}</span> of {format(row.limit)} {row.unit}
        {note && <> · {note}</>}
      </p>
    </div>
  )
}

export type EstateOperation = {
  action: string
  label: string
  mode: 'cli' | 'none'
  available: boolean
  detail: string
  command?: string
}

// The operations a resource supports, as the server lists them. These pages
// are read-only: an operation that exists runs from the CLI, which plans
// first and applies only the reviewed plan with a reason.
export function OperationsList({ operations }: { operations: EstateOperation[] }) {
  return (
    <section aria-labelledby="operations-heading" className="border-border bg-card/50 rounded-lg border p-4">
      <h3 id="operations-heading" className="text-sm font-semibold">
        Operations
      </h3>
      <p className="text-muted-foreground mt-1 text-xs">
        Read-only page. Each operation plans first and applies only the reviewed plan, with a reason.
      </p>
      <ul className="mt-4 space-y-4">
        {operations.map((op) => (
          <li key={op.action} className="space-y-1.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-sm font-medium">{op.label}</span>
              {op.mode === 'none' ? (
                <ToneBadge tone="neutral">Not in Enclii</ToneBadge>
              ) : op.available ? (
                <ToneBadge tone="info">CLI</ToneBadge>
              ) : (
                <ToneBadge tone="warning">Unavailable</ToneBadge>
              )}
            </div>
            <p className="text-muted-foreground text-xs">{op.detail}</p>
            {op.command && op.mode === 'cli' && (
              <div className="bg-muted/40 flex items-start gap-2 rounded px-2 py-1.5">
                <Terminal className="text-muted-foreground mt-0.5 size-3.5 shrink-0" />
                <code className="break-all font-mono text-xs leading-5">{op.command}</code>
              </div>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}

export function SourceNote({ children }: { children: React.ReactNode }) {
  return <p className="text-muted-foreground text-xs">{children}</p>
}

// A section with a heading and an optional count line on the right.
export function Section({
  id,
  title,
  aside,
  children,
}: {
  id: string
  title: string
  aside?: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <section aria-labelledby={`${id}-heading`} className="space-y-2">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h3 id={`${id}-heading`} className="text-sm font-semibold">
          {title}
        </h3>
        {aside && <p className="text-muted-foreground text-xs tabular-nums">{aside}</p>}
      </div>
      {children}
    </section>
  )
}

export function DataTable({ head, children }: { head: string[]; children: React.ReactNode }) {
  return (
    <div className="border-border overflow-x-auto rounded-lg border">
      <table className="w-full text-sm">
        <thead className="bg-muted/40 text-left text-xs">
          <tr>
            {head.map((h) => (
              <th key={h} className="p-3 font-semibold">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  )
}
