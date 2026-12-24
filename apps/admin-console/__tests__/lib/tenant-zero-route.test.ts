/**
 * @jest-environment node
 *
 * The route-level tenant-zero check (RFC 0102 IR-3) on the API routes that
 * call Kubernetes directly.
 */
jest.mock('next/headers', () => ({ cookies: jest.fn() }))

import { cookies } from 'next/headers'
import { requireTenantZero } from '@/lib/tenant-zero-route'
import { resetTenantZeroCache } from '@/lib/tenant-zero'

const mockCookies = jest.mocked(cookies)
const mockFetch = jest.fn()
const originalEnv = process.env
const originalFetch = global.fetch
let warn: jest.SpyInstance

function withSession(token: string | undefined) {
  mockCookies.mockResolvedValue({
    get: (name: string) => (name === 'dispatch_auth' && token ? { name, value: token } : undefined),
  } as never)
}

beforeEach(() => {
  resetTenantZeroCache()
  mockFetch.mockReset()
  global.fetch = mockFetch as unknown as typeof fetch
  process.env = { ...originalEnv }
  delete process.env.ENCLII_TENANT_ZERO_ENFORCE
  warn = jest.spyOn(console, 'warn').mockImplementation(() => {})
})

afterEach(() => warn.mockRestore())

afterAll(() => {
  process.env = originalEnv
  global.fetch = originalFetch
})

describe('requireTenantZero', () => {
  it('lets tenant zero through', async () => {
    withSession('t1')
    mockFetch.mockResolvedValue({ status: 200, json: async () => ({ tenant_zero: true, enforced: true, configured: true }) })
    expect(await requireTenantZero('/api/storage/volumes')).toBeNull()
  })

  it.each([
    ['the API enforces', { tenant_zero: false, enforced: true, configured: true, reason: 'not_a_tenant_zero_member' }, undefined],
    ['Dispatch enforces', { tenant_zero: false, enforced: false, configured: true, reason: 'no_platform_rank' }, 'true'],
  ])('refuses a non-member with 403 when %s', async (_label, body, dispatchSwitch) => {
    if (dispatchSwitch) process.env.ENCLII_TENANT_ZERO_ENFORCE = dispatchSwitch
    withSession('t2')
    mockFetch.mockResolvedValue({ status: 200, json: async () => body })
    const res = await requireTenantZero('/api/storage/volumes')
    expect(res?.status).toBe(403)
    expect(await res?.json()).toEqual(expect.objectContaining({ error: 'Forbidden', reason: body.reason }))
  })

  it('lets a non-member through in report-only mode', async () => {
    withSession('t3')
    mockFetch.mockResolvedValue({ status: 200, json: async () => ({ tenant_zero: false, enforced: false, configured: true }) })
    expect(await requireTenantZero('/api/storage/volumes')).toBeNull()
  })

  it('refuses a request without a session once Dispatch enforces', async () => {
    process.env.ENCLII_TENANT_ZERO_ENFORCE = 'true'
    withSession(undefined)
    const res = await requireTenantZero('/api/argocd/applications')
    expect(res?.status).toBe(403)
    expect(mockFetch).not.toHaveBeenCalled()
  })

  it('treats a missing request scope as no session', async () => {
    mockCookies.mockRejectedValue(new Error('cookies was called outside a request scope'))
    expect(await requireTenantZero('/api/network-policies')).toBeNull()
    process.env.ENCLII_TENANT_ZERO_ENFORCE = 'true'
    expect((await requireTenantZero('/api/network-policies'))?.status).toBe(403)
  })
})
