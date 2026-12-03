'use client'

import { useCallback, useEffect, useState } from 'react'
import { apiPost, isPlatformRankRefusal } from '@/lib/api'
import { useAuth } from '@/contexts/AuthContext'

/**
 * Map apex domain → Resend verification status. Calls
 * POST /v1/providers/resend/domains (dry run) as the signed-in user; the API
 * answers only platform operators. For anyone else the hook reports
 * `restricted` and the column stays hidden instead of showing empty or
 * cross-tenant data.
 */
export function useResendDomainStatus() {
  const { user } = useAuth()
  const roleAllows = !!user?.roles?.includes('admin')
  const [statusByDomain, setStatusByDomain] = useState<Record<string, string>>({})
  const [loading, setLoading] = useState(false)
  const [restricted, setRestricted] = useState(false)

  const refresh = useCallback(async () => {
    if (!roleAllows) return
    setLoading(true)
    try {
      const resp = await apiPost<{
        data?: { domains?: Array<{ name: string; status: string }> };
      }>('/v1/providers/resend/domains', { dry_run: true })
      const map: Record<string, string> = {}
      for (const d of resp.data?.domains ?? []) {
        map[d.name.toLowerCase()] = d.status
      }
      setStatusByDomain(map)
      setRestricted(false)
    } catch (err) {
      setStatusByDomain({})
      setRestricted(isPlatformRankRefusal(err))
    } finally {
      setLoading(false)
    }
  }, [roleAllows])

  useEffect(() => {
    refresh()
  }, [refresh])

  return {
    statusByDomain,
    loading,
    refresh,
    // Show the Resend column only to callers the API actually answers.
    isAdmin: roleAllows && !restricted,
    restricted,
  }
}
