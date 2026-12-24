import { AccessDenied } from './access-denied'

/**
 * Access Denied Page
 *
 * Shown when Dispatch refuses a signed-in caller. The middleware adds
 * `?reason=<code>` when the refusal is the tenant-zero gate (RFC 0102 IR-3);
 * the code is read here, on the server, and the page explains it.
 */
export default async function AccessDeniedPage({
  searchParams,
}: {
  searchParams: Promise<{ reason?: string | string[] }>
}) {
  const { reason } = await searchParams
  const code = Array.isArray(reason) ? reason[0] : reason
  // Codes are short snake_case identifiers; anything else is not one.
  const valid = code && /^[a-z_]{1,64}$/.test(code) ? code : null
  return <AccessDenied reason={valid} />
}
