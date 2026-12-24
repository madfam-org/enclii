/**
 * @jest-environment node
 *
 * Tests for lib/tenant-zero.ts: Dispatch's tenant-zero gate (RFC 0102 IR-3).
 * Every row of the decision table, with Dispatch's switch on and off.
 */
import {
  askSwitchyardTenantZero,
  checkTenantZero,
  decideTenantZero,
  dispatchEnforcesTenantZero,
  resetTenantZeroCache,
  TENANT_ZERO_UNVERIFIED,
  type TenantZeroAnswer,
} from '@/lib/tenant-zero'

function answer(tenantZero: boolean, enforced: boolean, reason: string | null = null): TenantZeroAnswer {
  return { kind: 'answer', tenantZero, enforced, configured: true, reason }
}

function reply(status: number, body: unknown) {
  return jest.fn().mockResolvedValue({ status, json: async () => body } as Response)
}

const originalEnv = process.env

beforeEach(() => {
  resetTenantZeroCache()
  process.env = { ...originalEnv }
  delete process.env.ENCLII_TENANT_ZERO_ENFORCE
})

afterAll(() => {
  process.env = originalEnv
})

describe('dispatchEnforcesTenantZero', () => {
  it.each([
    [undefined, false],
    ['', false],
    ['false', false],
    ['enforce', false],
    ['true', true],
    [' TRUE ', true],
    ['1', true],
    ['on', true],
  ])('reads %p as %p', (value, want) => {
    expect(dispatchEnforcesTenantZero(value)).toBe(want)
  })
})

describe('decideTenantZero', () => {
  it.each([false, true])('admits tenant zero (Dispatch switch %p)', (dispatchEnforces) => {
    expect(decideTenantZero(answer(true, false), dispatchEnforces)).toEqual({ admit: true, reportOnly: false, reason: null })
    expect(decideTenantZero(answer(true, true), dispatchEnforces)).toEqual({ admit: true, reportOnly: false, reason: null })
  })

  it.each([false, true])('refuses a non-member when the API enforces (Dispatch switch %p)', (dispatchEnforces) => {
    expect(decideTenantZero(answer(false, true, 'not_a_tenant_zero_member'), dispatchEnforces)).toEqual({
      admit: false,
      reportOnly: false,
      reason: 'not_a_tenant_zero_member',
    })
  })

  it('refuses a non-member when only Dispatch enforces', () => {
    expect(decideTenantZero(answer(false, false, 'no_platform_rank'), true)).toEqual({
      admit: false,
      reportOnly: false,
      reason: 'no_platform_rank',
    })
  })

  it('admits a non-member in report-only mode, flagged', () => {
    expect(decideTenantZero(answer(false, false, 'no_platform_rank'), false)).toEqual({
      admit: true,
      reportOnly: true,
      reason: 'no_platform_rank',
    })
  })

  it('fails closed without an answer only when Dispatch enforces', () => {
    const none: TenantZeroAnswer = { kind: 'unavailable', detail: 'Switchyard answered HTTP 503' }
    expect(decideTenantZero(none, true)).toEqual({ admit: false, reportOnly: false, reason: TENANT_ZERO_UNVERIFIED })
    expect(decideTenantZero(none, false)).toEqual({ admit: true, reportOnly: true, reason: TENANT_ZERO_UNVERIFIED })
  })
})

describe('askSwitchyardTenantZero', () => {
  it('asks as the caller, for the dispatch surface', async () => {
    const fetchImpl = reply(200, { tenant_zero: true, enforced: false, configured: true })
    const got = await askSwitchyardTenantZero('caller-token', { fetchImpl, apiBase: 'https://api.example.org' })
    expect(got).toEqual({ kind: 'answer', tenantZero: true, enforced: false, configured: true, reason: null })
    expect(fetchImpl).toHaveBeenCalledWith(
      'https://api.example.org/v1/tenant-zero/caller?surface=dispatch',
      expect.objectContaining({ headers: expect.objectContaining({ Authorization: 'Bearer caller-token' }), cache: 'no-store' })
    )
  })

  it('never asks without a token', async () => {
    const fetchImpl = reply(200, {})
    expect(await askSwitchyardTenantZero(undefined, { fetchImpl })).toEqual({ kind: 'unavailable', detail: 'no session token' })
    expect(fetchImpl).not.toHaveBeenCalled()
  })

  it.each([
    [401, { error: 'Invalid or expired token' }],
    [403, { error: 'Forbidden' }],
    [503, {}],
    [200, { tenant_zero: 'yes', enforced: false, configured: true }],
    [200, null],
  ])('treats HTTP %p with %p as no answer', async (status, body) => {
    const got = await askSwitchyardTenantZero('t', { fetchImpl: reply(status, body) })
    expect(got.kind).toBe('unavailable')
  })

  it('treats a network failure as no answer', async () => {
    const fetchImpl = jest.fn().mockRejectedValue(new Error('connection refused'))
    const got = await askSwitchyardTenantZero('t', { fetchImpl })
    expect(got).toEqual({ kind: 'unavailable', detail: 'Switchyard is unreachable: connection refused' })
  })

  it('caches answers per token for 30 seconds, and never caches no answer', async () => {
    let now = 1_000
    const fetchImpl = jest
      .fn()
      .mockResolvedValueOnce({ status: 503, json: async () => ({}) })
      .mockResolvedValue({ status: 200, json: async () => ({ tenant_zero: false, enforced: true, configured: true, reason: 'not_a_tenant_zero_member' }) })
    const opts = { fetchImpl, now: () => now }

    expect((await askSwitchyardTenantZero('a', opts)).kind).toBe('unavailable')
    expect((await askSwitchyardTenantZero('a', opts)).kind).toBe('answer')
    expect((await askSwitchyardTenantZero('a', opts)).kind).toBe('answer')
    expect(fetchImpl).toHaveBeenCalledTimes(2)

    await askSwitchyardTenantZero('b', opts)
    expect(fetchImpl).toHaveBeenCalledTimes(3)

    now += 30_001
    await askSwitchyardTenantZero('a', opts)
    expect(fetchImpl).toHaveBeenCalledTimes(4)
  })
})

describe('checkTenantZero', () => {
  let warn: jest.SpyInstance
  beforeEach(() => {
    warn = jest.spyOn(console, 'warn').mockImplementation(() => {})
  })
  afterEach(() => warn.mockRestore())

  it('logs a report-only admission', async () => {
    const fetchImpl = reply(200, { tenant_zero: false, enforced: false, configured: true, reason: 'not_a_tenant_zero_member' })
    const got = await checkTenantZero('t', '/fleet', { fetchImpl })
    expect(got.admit).toBe(true)
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('report-only'))
  })

  it('refuses once Dispatch enforces, and says so', async () => {
    process.env.ENCLII_TENANT_ZERO_ENFORCE = 'true'
    const fetchImpl = reply(200, { tenant_zero: false, enforced: false, configured: true, reason: 'not_a_tenant_zero_member' })
    const got = await checkTenantZero('t', '/fleet', { fetchImpl })
    expect(got).toEqual({ admit: false, reportOnly: false, reason: 'not_a_tenant_zero_member' })
    expect(warn).toHaveBeenCalledWith(expect.stringContaining('refused'))
  })

  it('admits tenant zero silently', async () => {
    process.env.ENCLII_TENANT_ZERO_ENFORCE = 'true'
    const got = await checkTenantZero('t', '/fleet', { fetchImpl: reply(200, { tenant_zero: true, enforced: true, configured: true }) })
    expect(got.admit).toBe(true)
    expect(warn).not.toHaveBeenCalled()
  })
})
