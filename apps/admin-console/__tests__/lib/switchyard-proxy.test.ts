/**
 * Tests for lib/switchyard-proxy.ts: the service-token fallback, and its
 * removal once Dispatch enforces tenant zero (RFC 0102 IR-3).
 */
import { switchyardProxy } from '@/lib/switchyard-proxy'

const mockFetch = jest.fn()
global.fetch = mockFetch
const originalEnv = process.env

beforeEach(() => {
  mockFetch.mockReset()
  process.env = { ...originalEnv, NEXT_PUBLIC_API_URL: 'https://api.example.org', SWITCHYARD_API_KEY: 'service-fixture' } // pragma: allowlist secret (synthetic fixture)
  delete process.env.ENCLII_TENANT_ZERO_ENFORCE
})

afterAll(() => {
  process.env = originalEnv
})

function authHeaders() {
  return mockFetch.mock.calls.map((call) => (call[1].headers as Record<string, string>).Authorization)
}

describe('switchyardProxy', () => {
  it('retries a 401 with the service token in report-only mode', async () => {
    mockFetch.mockResolvedValueOnce({ status: 401 }).mockResolvedValueOnce({ status: 200 })
    await switchyardProxy('ops', '/dns/list', { userToken: 'caller' })
    expect(authHeaders()).toEqual(['Bearer caller', 'Bearer service-fixture'])
  })

  it('acts only as the caller once Dispatch enforces tenant zero', async () => {
    process.env.ENCLII_TENANT_ZERO_ENFORCE = 'true'
    mockFetch.mockResolvedValueOnce({ status: 401 })
    const res = await switchyardProxy('providers', '/cloudflare/zones', { userToken: 'caller' })
    expect(res.status).toBe(401)
    expect(authHeaders()).toEqual(['Bearer caller'])
  })

  it('never sends the service token without a caller once Dispatch enforces', async () => {
    process.env.ENCLII_TENANT_ZERO_ENFORCE = 'true'
    mockFetch.mockResolvedValueOnce({ status: 401 })
    await switchyardProxy('ops', '/dns/list')
    expect(authHeaders()).toEqual([undefined])
  })
})
