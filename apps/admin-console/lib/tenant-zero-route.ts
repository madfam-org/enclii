import { cookies } from 'next/headers'
import { NextResponse } from 'next/server'
import { checkTenantZero, TENANT_ZERO_REFUSAL_MESSAGE } from './tenant-zero'

async function sessionToken(): Promise<string | undefined> {
  try {
    const store = await cookies()
    return store.get('dispatch_auth')?.value || store.get('admin_auth')?.value
  } catch {
    // Outside a request scope there is no caller to check.
    return undefined
  }
}

/**
 * Route-level tenant-zero check (RFC 0102 IR-3) for the API routes that call
 * Kubernetes directly, where Dispatch, not Switchyard, is the enforcement
 * point. The middleware has already run the same check. This one keeps those
 * routes closed if a request ever reaches them without passing through it.
 *
 * Returns a 403 response to send, or null to go on.
 */
export async function requireTenantZero(where: string): Promise<NextResponse | null> {
  const decision = await checkTenantZero(await sessionToken(), where)
  if (decision.admit) return null
  return NextResponse.json(
    { error: 'Forbidden', message: TENANT_ZERO_REFUSAL_MESSAGE, reason: decision.reason },
    { status: 403 }
  )
}
