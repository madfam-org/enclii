'use client'

import { useParams } from 'next/navigation'
import { StorageBoxDetailView } from '@/components/providers/hetzner/storage-box-detail'

// One page per Storage Box, at a stable link: /providers/hetzner/storage-boxes/<id>,
// where <id> is the box's Hetzner id. The server answers to tenant zero only.
export default function StorageBoxPage() {
  const params = useParams<{ id: string }>()
  return <StorageBoxDetailView boxId={params.id} />
}
