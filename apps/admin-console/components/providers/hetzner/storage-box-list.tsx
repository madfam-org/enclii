'use client'

import { useCallback, useEffect, useState } from 'react'
import Link from 'next/link'
import { Archive, ShieldCheck, ShieldOff } from 'lucide-react'
import { Button } from '@enclii/ui-components/button'
import { providerApi } from '@/lib/provider-api'
import type { OperatorResponse } from '@/types/providers'
import type { StorageBoxList } from '@/types/hetzner'
import {
  BoxStatusBadge,
  ErrorPanel,
  NotConfiguredPanel,
  SkeletonBlock,
  UsageMeter,
} from '@/components/providers/hetzner/parts'
import { RefreshIcon } from '@/components/refresh-icon'

export function StorageBoxListView() {
  const [response, setResponse] = useState<OperatorResponse | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      setResponse(await providerApi.hetznerStorage())
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to read the Storage Boxes')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  const data = response?.status === 'succeeded' ? (response.data as unknown as StorageBoxList) : null

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold">Hetzner</h2>
          <p className="text-muted-foreground text-sm">
            The estate&apos;s Hetzner resources. Tenant zero only.
          </p>
        </div>
        <Button variant="outline" size="sm" onClick={load} disabled={loading} className="gap-2">
          <RefreshIcon spinning={loading} />
          Refresh
        </Button>
      </div>

      <section aria-labelledby="storage-boxes-heading" className="space-y-3">
        <h3 id="storage-boxes-heading" className="flex items-center gap-2 text-sm font-semibold">
          <Archive className="text-muted-foreground size-4" />
          Storage Boxes
        </h3>

        {error && <ErrorPanel message={error} />}
        {loading && !response && <SkeletonBlock className="h-24" />}
        {response && response.status === 'adapter_unconfigured' && <NotConfiguredPanel response={response} />}
        {response && response.status === 'failed' && (
          <ErrorPanel message={[response.summary, ...(response.warnings ?? [])].filter(Boolean).join(': ')} />
        )}

        {data && data.storage_boxes.length === 0 && (
          <p className="text-muted-foreground text-sm">
            The token&apos;s Hetzner project holds no Storage Box.
          </p>
        )}

        {data && data.storage_boxes.length > 0 && (
          <div className="border-border overflow-x-auto rounded-lg border">
            <table className="w-full text-sm">
              <thead className="bg-muted/40 text-left text-xs">
                <tr>
                  <th className="p-3 font-semibold">Box</th>
                  <th className="p-3 font-semibold">Type</th>
                  <th className="p-3 font-semibold">Location</th>
                  <th className="p-3 font-semibold">Status</th>
                  <th className="p-3 font-semibold">Usage</th>
                  <th className="p-3 font-semibold">Delete protection</th>
                </tr>
              </thead>
              <tbody>
                {data.storage_boxes.map((box) => (
                  <tr key={box.id} className="border-border hover:bg-muted/20 border-t align-top">
                    <td className="p-3">
                      <Link
                        href={`/providers/hetzner/storage-boxes/${box.id}`}
                        className="text-primary font-medium underline-offset-4 hover:underline"
                      >
                        {box.name || `Box ${box.id}`}
                      </Link>
                      <div className="text-muted-foreground font-mono text-xs">#{box.id}</div>
                    </td>
                    <td className="p-3 uppercase">{box.type}</td>
                    <td className="p-3">{box.city || box.location}</td>
                    <td className="p-3">
                      <BoxStatusBadge status={box.status} />
                    </td>
                    <td className="p-3">
                      <UsageMeter usage={box.usage} compact />
                    </td>
                    <td className="p-3">
                      {box.protection.delete ? (
                        <span className="text-status-success-muted-foreground inline-flex items-center gap-1.5">
                          <ShieldCheck className="size-4" /> On
                        </span>
                      ) : (
                        <span className="text-status-warning-muted-foreground inline-flex items-center gap-1.5">
                          <ShieldOff className="size-4" /> Off
                        </span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <p className="text-muted-foreground text-xs">
        Servers, vSwitch, load balancer and firewall pages follow; their adapters are not wired yet.
      </p>
    </div>
  )
}
