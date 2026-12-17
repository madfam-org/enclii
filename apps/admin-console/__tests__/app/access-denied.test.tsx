/**
 * The refusal page explains the tenant-zero refusal (RFC 0102 IR-3) by its
 * reason code, and keeps the domain-and-role explanation without one.
 */
import { readFileSync } from 'fs'
import { join } from 'path'
import { render, screen } from '@testing-library/react'

const push = jest.fn()
jest.mock('next/navigation', () => ({ useRouter: () => ({ push }) }))
jest.mock('@/contexts/AuthContext', () => ({
  useAuth: () => ({ logout: jest.fn(), user: { email: 'operator@example.org' } }),
}))

import { AccessDenied, TENANT_ZERO_REASON_CODES } from '@/app/access-denied/access-denied'
import AccessDeniedPage from '@/app/access-denied/page'

describe('AccessDenied', () => {
  it('keeps the domain and role explanation without a reason', () => {
    render(<AccessDenied reason={null} />)
    expect(screen.getByText('Dispatch is restricted to infrastructure operators only.')).toBeInTheDocument()
    expect(screen.getByText('What is Dispatch?')).toBeInTheDocument()
    expect(screen.queryByText('Try Again')).not.toBeInTheDocument()
  })

  it('names the missing half for a platform admin outside the operating team', () => {
    render(<AccessDenied reason="not_a_tenant_zero_member" />)
    expect(screen.getByText(/answers to tenant zero only/)).toBeInTheDocument()
    expect(screen.getByText(/not a member of the operating team/)).toBeInTheDocument()
    expect(screen.getByText('held')).toBeInTheDocument()
    expect(screen.getByText('missing')).toBeInTheDocument()
    expect(screen.getByText('not_a_tenant_zero_member')).toBeInTheDocument()
  })

  it('offers a retry only when trying again can help', () => {
    const { unmount } = render(<AccessDenied reason="tenant_zero_unverified" />)
    expect(screen.getByText('Try Again')).toBeInTheDocument()
    unmount()
    render(<AccessDenied reason="no_platform_rank" />)
    expect(screen.queryByText('Try Again')).not.toBeInTheDocument()
    expect(screen.getByText('ENCLII_PLATFORM_ADMIN_EMAILS')).toBeInTheDocument()
  })

  it('still refuses plainly on a code it does not know', () => {
    render(<AccessDenied reason="something_new" />)
    expect(screen.getByText('Your account is not part of tenant zero.')).toBeInTheDocument()
  })

  // Every reason Switchyard can send has its own explanation.
  it('explains every reason code Switchyard defines', () => {
    const source = readFileSync(join(__dirname, '../../../switchyard-api/internal/api/tenant_zero.go'), 'utf8')
    const codes = Array.from(source.matchAll(/tenantZeroReason\w+\s*=\s*"([a-z_]+)"/g), (m) => m[1])
    expect(codes.length).toBeGreaterThanOrEqual(5)
    for (const code of codes) expect(TENANT_ZERO_REASON_CODES).toContain(code)
    expect(TENANT_ZERO_REASON_CODES).toContain('tenant_zero_unverified')
  })
})

describe('AccessDeniedPage', () => {
  it.each([
    [{ reason: 'no_platform_rank' }, 'no_platform_rank'],
    [{ reason: ['not_a_tenant_zero_member', 'x'] }, 'not_a_tenant_zero_member'],
    [{ reason: '<script>' }, null],
    [{}, null],
  ])('passes %p on as %p', async (params, want) => {
    const element = await AccessDeniedPage({ searchParams: Promise.resolve(params) })
    expect(element.props.reason).toBe(want)
  })
})
