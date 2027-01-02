/**
 * Tests for app/auth/callback/page.tsx — the PKCE callback exchanges the
 * authorization code only when the returned OAuth `state` matches the value
 * this tab stored when sign-in started.
 */

import React from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { OAUTH_STATE_KEY, storeOAuthState } from '@/lib/oauth-state'

let mockSearch = ''
jest.mock('next/navigation', () => ({
  useSearchParams: () => new URLSearchParams(mockSearch),
}))
jest.mock('@/lib/analytics/posthog', () => ({ identifyUser: jest.fn() }))

import AuthCallbackPage from '@/app/auth/callback/page'

const STATE = 'stored-state-value'
const mockFetch = jest.fn()

let href = ''
let originalLocation: Location

function okJson(body: unknown) {
  return Promise.resolve({ ok: true, json: () => Promise.resolve(body) })
}

function tokenExchangeCalls() {
  return mockFetch.mock.calls.filter(([url]) => String(url).endsWith('/api/v1/oauth/token'))
}

beforeEach(() => {
  sessionStorage.clear()
  localStorage.clear()
  mockFetch.mockReset()
  global.fetch = mockFetch as unknown as typeof fetch
  mockFetch.mockImplementation((url: string) => {
    if (url.endsWith('/api/v1/oauth/token')) return okJson({ access_token: 'at', expires_in: 900 })
    if (url.endsWith('/api/v1/auth/me')) return okJson({ id: 'u1', email: 'user@example.org' })
    return okJson({})
  })

  sessionStorage.setItem('enclii_code_verifier', 'verifier-value')
  storeOAuthState(STATE)

  href = ''
  originalLocation = window.location
  Object.defineProperty(window, 'location', {
    value: {
      ...originalLocation,
      origin: 'https://app.example.test',
      replace(value: string) {
        href = value
      },
    } as unknown as Location,
    writable: true,
    configurable: true,
  })
})

afterEach(() => {
  Object.defineProperty(window, 'location', {
    value: originalLocation,
    writable: true,
    configurable: true,
  })
})

describe('OAuth callback — state verification', () => {
  it('exchanges the code when the returned state matches the stored one', async () => {
    mockSearch = `code=auth-code&state=${STATE}`
    render(<AuthCallbackPage />)

    await waitFor(() => expect(href).not.toBe(''))
    expect(screen.queryByText(/Authentication successful/)).toBeNull()
    const calls = tokenExchangeCalls()
    expect(calls).toHaveLength(1)
    const body = calls[0][1].body as URLSearchParams
    expect(body.get('code')).toBe('auth-code')
    expect(body.get('code_verifier')).toBe('verifier-value')
  })

  it('clears the stored state after use', async () => {
    mockSearch = `code=auth-code&state=${STATE}`
    render(<AuthCallbackPage />)

    await waitFor(() => expect(href).not.toBe(''))
    expect(screen.queryByText(/Authentication successful/)).toBeNull()
    expect(sessionStorage.getItem(OAUTH_STATE_KEY)).toBeNull()
    expect(sessionStorage.getItem('enclii_code_verifier')).toBeNull()
  })

  it('does not exchange the code when the state is missing', async () => {
    mockSearch = 'code=auth-code'
    render(<AuthCallbackPage />)

    await waitFor(() => expect(screen.getByText('Authentication failed')).toBeInTheDocument())
    expect(screen.getByText(/start sign-in again/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
    expect(mockFetch).not.toHaveBeenCalled()
    expect(sessionStorage.getItem(OAUTH_STATE_KEY)).toBeNull()
    expect(sessionStorage.getItem('enclii_code_verifier')).toBeNull()
  })

  it('does not exchange the code when the state does not match', async () => {
    mockSearch = 'code=auth-code&state=some-other-value'
    render(<AuthCallbackPage />)

    await waitFor(() => expect(screen.getByText('Authentication failed')).toBeInTheDocument())
    expect(mockFetch).not.toHaveBeenCalled()
    expect(sessionStorage.getItem(OAUTH_STATE_KEY)).toBeNull()
    expect(sessionStorage.getItem('enclii_code_verifier')).toBeNull()
  })

  it('does not exchange the code when this tab never started a sign-in', async () => {
    sessionStorage.removeItem(OAUTH_STATE_KEY)
    mockSearch = `code=auth-code&state=${STATE}`
    render(<AuthCallbackPage />)

    await waitFor(() => expect(screen.getByText('Authentication failed')).toBeInTheDocument())
    expect(mockFetch).not.toHaveBeenCalled()
  })

  it('clears the pending sign-in when the provider returns an error', async () => {
    mockSearch = 'error=access_denied&error_description=private-diagnostic'
    render(<AuthCallbackPage />)

    await waitFor(() => expect(screen.getByText('Authentication failed')).toBeInTheDocument())
    expect(mockFetch).not.toHaveBeenCalled()
    expect(sessionStorage.getItem(OAUTH_STATE_KEY)).toBeNull()
    expect(sessionStorage.getItem('enclii_code_verifier')).toBeNull()
    expect(screen.getByRole('alert')).toHaveTextContent('Access was denied')
    expect(screen.queryByText(/private-diagnostic/)).toBeNull()
    expect(href).toBe('')
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(href).toBe('/login')
  })
})

describe('OAuth callback — return path', () => {
  async function completeSignInWithReturn(stored: string | null) {
    if (stored !== null) sessionStorage.setItem('auth_return_url', stored)
    mockSearch = `code=auth-code&state=${STATE}`
    render(<AuthCallbackPage />)
    await waitFor(() => expect(href).not.toBe(''))
    expect(screen.queryByText(/Authentication successful/)).toBeNull()
    return href
  }

  it('returns to the stored same-origin path', async () => {
    expect(await completeSignInWithReturn('/projects/a?tab=logs')).toBe('/projects/a?tab=logs')
    expect(sessionStorage.getItem('auth_return_url')).toBeNull()
  })

  it('falls back to / for an off-origin return URL', async () => {
    expect(await completeSignInWithReturn('https://other.example.test/x')).toBe('/')
  })

  it('falls back to / when no return path was stored', async () => {
    expect(await completeSignInWithReturn(null)).toBe('/')
  })
})


it.each(['/login', '/login?sso=1', '/auth/callback', '/a/..//other.example.test'])(
  'replaces a non-destination %s with home', async (path) => {
    sessionStorage.setItem('auth_return_url', path)
    mockSearch = `code=auth-code&state=${STATE}`
    render(<AuthCallbackPage />)
    await waitFor(() => expect(href).toBe('/'))
  }
)

it('returns directly to the originating tab’s team page exactly once', async () => {
  sessionStorage.setItem('auth_return_url', '/teams')
  localStorage.setItem('auth_return_url', '/projects')
  mockSearch = `code=auth-code&state=${STATE}`
  render(<React.StrictMode><AuthCallbackPage /></React.StrictMode>)
  expect(screen.getByRole('status')).toHaveClass('sr-only')
  await waitFor(() => expect(href).toBe('/teams'))
  expect(tokenExchangeCalls()).toHaveLength(1)
  expect(sessionStorage.getItem('auth_return_url')).toBeNull()
})

it.each(['exchange', 'identity', 'session'])('stops on %s failure with no partial sign-in', async (step) => {
  if (step !== 'exchange') mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ access_token: 'at' }) })
  if (step === 'session') mockFetch.mockResolvedValueOnce({ ok: true, json: async () => ({ id: 'u1', email: 'user@example.org' }) })
  mockFetch.mockRejectedValueOnce(new Error('private-diagnostic'))
  mockSearch = `code=auth-code&state=${STATE}`
  render(<AuthCallbackPage />)
  expect(await screen.findByRole('alert')).toHaveTextContent(/try again/)
  expect(screen.queryByText(/private-diagnostic/)).toBeNull()
  expect(localStorage.getItem('enclii_tokens')).toBeNull()
  expect(href).toBe('')
})

it('offers a manual team retry without replaying the automatic attempt or callback', async () => {
  sessionStorage.setItem('auth_return_url', '/teams')
  mockSearch = 'error=access_denied&error_description=private'
  render(<AuthCallbackPage />)
  fireEvent.click(await screen.findByRole('button', { name: 'Try again' }))
  expect(href).toBe('/login?from=teams')
  expect(sessionStorage.getItem('auth_return_url')).toBeNull()
  expect(mockFetch).not.toHaveBeenCalled()
})

it('offers recovery when this tab cannot read the pending verification', async () => {
  const blocked = jest.spyOn(Storage.prototype, 'getItem').mockImplementationOnce(() => {
    throw new Error('private-diagnostic')
  })
  try {
    mockSearch = `code=auth-code&state=${STATE}`
    render(<AuthCallbackPage />)
    expect(await screen.findByRole('alert')).toHaveTextContent(/try again/)
    expect(screen.queryByText(/private-diagnostic/)).toBeNull()
    expect(mockFetch).not.toHaveBeenCalled()
    expect(href).toBe('')
  } finally {
    blocked.mockRestore()
  }
})
