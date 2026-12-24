'use client'

import Link from 'next/link'
import { DomainMatrix } from '@/components/domain-matrix'
import { CloudflareEstateOverview } from '@/components/providers/cloudflare/estate-overview'

export default function ProvidersCloudflarePage() {
  return (
    <div className="space-y-10">
      <CloudflareEstateOverview />
      <section aria-labelledby="zones-heading" className="space-y-4">
        <div>
          <h3 id="zones-heading" className="text-sm font-semibold">
            Zones and domains
          </h3>
          <p className="text-muted-foreground text-sm">
            Cloudflare zones are loaded via Switchyard provider APIs.{' '}
            <Link href="/domains" className="text-primary hover:underline">
              Open full domain matrix
            </Link>
          </p>
        </div>
        <DomainMatrix />
      </section>
    </div>
  )
}
