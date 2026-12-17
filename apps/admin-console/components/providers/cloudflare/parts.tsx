'use client'

import { ToneBadge, type Tone } from '@/components/providers/estate-parts'
import type { ClusterBackend, DeclaredBy } from '@/types/cloudflare-estate'

// Cloudflare reports a tunnel healthy, degraded, down or inactive.
const tunnelTone: Record<string, Tone> = {
  healthy: 'success',
  degraded: 'warning',
  down: 'error',
  inactive: 'neutral',
}

export function TunnelStatusBadge({ status }: { status: string }) {
  return <ToneBadge tone={tunnelTone[status] ?? 'neutral'}>{status || 'unknown'}</ToneBadge>
}

export function PlatformBadge() {
  return <ToneBadge tone="info">Platform tunnel</ToneBadge>
}

// What in Enclii declares a hostname. undefined means the answer is unknown,
// which is shown as such rather than as "none".
export function DeclaredBadges({ declared }: { declared?: DeclaredBy }) {
  if (declared === undefined) return <span className="text-muted-foreground text-xs">Unknown</span>
  if (declared.length === 0) return <ToneBadge tone="warning">Not declared</ToneBadge>
  return (
    <span className="flex flex-wrap gap-1">
      {declared.map((kind) => (
        <ToneBadge key={kind} tone="success">
          {kind === 'junction' ? 'Junction' : 'Custom domain'}
        </ToneBadge>
      ))}
    </span>
  )
}

// An origin: an in-cluster backend as namespace/service:port, anything else
// as the origin URL Cloudflare holds.
export function OriginCell({ service, backend }: { service: string; backend?: ClusterBackend }) {
  if (backend) {
    return (
      <span className="font-mono text-xs">
        <span className="text-muted-foreground">{backend.namespace}/</span>
        {backend.service}
        <span className="text-muted-foreground">:{backend.port}</span>
      </span>
    )
  }
  return <span className="text-muted-foreground break-all font-mono text-xs">{service}</span>
}

export function shortId(id: string): string {
  return id.length > 8 ? id.slice(0, 8) : id
}
