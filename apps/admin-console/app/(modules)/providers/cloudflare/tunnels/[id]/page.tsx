'use client'

import { useParams } from 'next/navigation'
import { TunnelDetailView } from '@/components/providers/cloudflare/tunnel-detail'

// One page per tunnel, at a stable link: /providers/cloudflare/tunnels/<uuid>,
// where <uuid> is the tunnel's Cloudflare id. The server answers to tenant zero only.
export default function CloudflareTunnelPage() {
  const params = useParams<{ id: string }>()
  return <TunnelDetailView tunnelId={params.id} />
}
