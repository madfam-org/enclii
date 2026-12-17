'use client'

import { useParams } from 'next/navigation'
import { AccessAppDetailView } from '@/components/providers/cloudflare/access-app-detail'

// One page per Access application, at a stable link:
// /providers/cloudflare/access-apps/<id>, where <id> is the application's
// Cloudflare id. The server answers to tenant zero only.
export default function CloudflareAccessAppPage() {
  const params = useParams<{ id: string }>()
  return <AccessAppDetailView appId={params.id} />
}
