'use client'

import { useParams } from 'next/navigation'
import { R2BucketDetailView } from '@/components/providers/cloudflare/r2-bucket-detail'

// One page per R2 bucket, at a stable link: /providers/cloudflare/r2-buckets/<name>,
// where <name> is the bucket's name. The server answers to tenant zero only.
export default function CloudflareR2BucketPage() {
  const params = useParams<{ name: string }>()
  return <R2BucketDetailView bucketName={decodeURIComponent(params.name)} />
}
