/**
 * @jest-environment node
 *
 * Dispatch's middleware asks Switchyard whether the caller is tenant zero
 * (RFC 0102 IR-3) after its own domain and role checks, and refuses once
 * enforcement is on.
 */
jest.mock('jose', () => ({
  createRemoteJWKSet: jest.fn(() => jest.fn()),
  jwtVerify: jest.fn(),
}))

import { NextRequest } from 'next/server'
import { jwtVerify } from 'jose'
import { middleware } from '@/middleware'
import { resetTenantZeroCache } from '@/lib/tenant-zero'

const mockVerify = jest.mocked(jwtVerify)
const mockFetch = jest.fn()
const originalEnv = process.env
const originalFetch = global.fetch

function request(path: string, token = 'session-token') {
  return new NextRequest(new URL(path, 'https://admin.example.org'), {
    headers: { cookie: `dispatch_auth=${token}` },
  })
}

function switchyardSays(body: Record<string, unknown>, status = 200) {
  mockFetch.mockResolvedValue({ status, json: async () => body })
}

let warn: jest.SpyInstance

beforeEach(() => {
  resetTenantZeroCache()
  mockFetch.mockReset()
  global.fetch = mockFetch as unknown as typeof fetch
  process.env = { ...originalEnv, NEXT_PUBLIC_API_URL: 'https://api.example.org' }
  delete process.env.ENCLII_TENANT_ZERO_ENFORCE
  mockVerify.mockResolvedValue({ payload: { email: 'operator@example.org', roles: ['admin'] } } as never)
  warn = jest.spyOn(console, 'warn').mockImplementation(() => {})
})

afterEach(() => warn.mockRestore())

afterAll(() => {
  process.env = originalEnv
  global.fetch = originalFetch
})

describe('middleware tenant-zero gate', () => {
  it('admits tenant zero', async () => {
    switchyardSays({ tenant_zero: true, enforced: true, configured: true })
    const res = await middleware(request('/fleet'))
    expect(res.headers.get('x-middleware-next')).toBe('1')
    expect(mockFetch).toHaveBeenCalledWith(
      'https://api.example.org/v1/tenant-zero/caller?surface=dispatch',
      expect.objectContaining({ headers: expect.objectContaining({ Authorization: 'Bearer session-token' }) })
    )
  })

  it('admits a non-member while nothing enforces, and warns', async () => {
    switchyardSays({ tenant_zero: false, enforced: false, configured: true, reason: 'not_a_tenant_zero_member' })
    const res = await middleware(request('/api/argocd/applications'))
    expect(res.headers.get('x-middleware-next')).toBe('1')
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('report-only'))
  })

  it('refuses a non-member page with a redirect naming the reason once the API enforces', async () => {
    switchyardSays({ tenant_zero: false, enforced: true, configured: true, reason: 'not_a_tenant_zero_member' })
    const res = await middleware(request('/fleet'))
    expect(res.status).toBe(307)
    const location = new URL(res.headers.get('location') ?? '')
    expect(location.pathname).toBe('/access-denied')
    expect(location.searchParams.get('reason')).toBe('not_a_tenant_zero_member')
  })

  it('refuses a non-member API call with 403 once Dispatch enforces', async () => {
    process.env.ENCLII_TENANT_ZERO_ENFORCE = 'true'
    switchyardSays({ tenant_zero: false, enforced: false, configured: true, reason: 'no_platform_rank' })
    const res = await middleware(request('/api/storage/volumes'))
    expect(res.status).toBe(403)
    expect(await res.json()).toEqual(expect.objectContaining({ error: 'Forbidden', reason: 'no_platform_rank' }))
  })

  it('fails closed when Switchyard cannot answer and Dispatch enforces', async () => {
    process.env.ENCLII_TENANT_ZERO_ENFORCE = 'true'
    switchyardSays({}, 503)
    const res = await middleware(request('/api/network-policies'))
    expect(res.status).toBe(403)
    expect(await res.json()).toEqual(expect.objectContaining({ reason: 'tenant_zero_unverified' }))
  })

  it('stays open when Switchyard cannot answer in report-only mode', async () => {
    switchyardSays({}, 401)
    const res = await middleware(request('/fleet'))
    expect(res.headers.get('x-middleware-next')).toBe('1')
  })

  it('refuses on the domain list before asking Switchyard', async () => {
    mockVerify.mockResolvedValue({ payload: { email: 'someone@elsewhere.test', roles: ['admin'] } } as never)
    const res = await middleware(request('/fleet'))
    expect(res.status).toBe(307)
    expect(new URL(res.headers.get('location') ?? '').searchParams.get('reason')).toBeNull()
    expect(mockFetch).not.toHaveBeenCalled()
  })

  it('does not gate public paths', async () => {
    const res = await middleware(request('/access-denied'))
    expect(res.headers.get('x-middleware-next')).toBe('1')
    expect(mockFetch).not.toHaveBeenCalled()
  })
})
