'use client'

import { cn } from '@/lib/utils'
import type { ServiceStatus } from '@/lib/types'
import { STATUS_CONFIG } from '@/lib/status-config'
import { AsciiLamp } from './ascii-art/ascii-lamp'
import { AsciiScene } from './ascii-art/ascii-scene'

interface StatusBadgeProps {
  status: ServiceStatus
  showLabel?: boolean
  size?: 'sm' | 'md' | 'lg'
}

const sizeConfig = { sm: 'text-xs', md: 'text-sm', lg: 'text-base' }

/** A status: a lamp, lit or dark, and its name. */
export function StatusBadge({ status, showLabel = true, size = 'md' }: StatusBadgeProps) {
  const config = STATUS_CONFIG[status]

  return (
    <div
      role="status"
      aria-label={`Status: ${config.label}`}
      className={cn(
        'inline-flex items-center gap-[0.5ch] whitespace-nowrap font-medium',
        config.textClass,
        sizeConfig[size]
      )}
    >
      <AsciiLamp show={status === 'unknown' ? 'dark' : 'lit'} />
      {showLabel && <span>{config.label}</span>}
    </div>
  )
}

// What the signal over the page shows: clear, wait or stop. Nothing is lit
// when nothing is known.
const SIGNALS = {
  operational: 'green',
  maintenance: 'amber',
  degraded: 'amber',
  outage: 'red',
  unknown: 'dark',
} as const satisfies Record<ServiceStatus, string>

interface OverallStatusBadgeProps {
  status: ServiceStatus
  totalServices?: number
  affectedServices?: number
}

function getOverallLabel(status: ServiceStatus, total?: number, affected?: number): string {
  if (status === 'operational') return 'All Systems Operational'
  if (status === 'maintenance') return 'Scheduled Maintenance in Progress'

  const hasContext = total !== undefined && affected !== undefined && total > 0
  const affectedPct = hasContext ? affected! / total! : 1

  if (status === 'outage') {
    if (hasContext && affectedPct < 0.5) return 'Partial System Outage'
    return 'Major System Outage'
  }

  if (status === 'degraded') {
    if (hasContext && affectedPct < 0.5) return 'Some Systems Experiencing Issues'
    return 'Major Performance Issues'
  }

  return 'Unknown'
}

export function OverallStatusBadge({ status, totalServices, affectedServices }: OverallStatusBadgeProps) {
  const config = STATUS_CONFIG[status]
  const label = getOverallLabel(status, totalServices, affectedServices)
  const hasContext = totalServices !== undefined && affectedServices !== undefined && affectedServices > 0 && status !== 'operational'

  return (
    <div role="status" aria-label={`Overall status: ${label}`}>
      <AsciiScene show={SIGNALS[status]} train className="mb-6" />
      <p className={cn('text-2xl font-bold', config.textClass)}>{label}</p>
      {hasContext && (
        <p className="text-sm text-muted-foreground">
          ({affectedServices} of {totalServices} affected)
        </p>
      )}
    </div>
  )
}
