/**
 * Dispatch's tenant-zero gate (RFC 0102, owner ruling IR-3).
 *
 * All of Dispatch belongs to tenant zero: a caller needs the platform rank
 * and membership of the operating team (`ENCLII_TENANT_ZERO_TEAM` on the
 * API). Dispatch cannot decide that itself, because both halves live in
 * Switchyard's database. So it asks Switchyard,
 * `GET /v1/tenant-zero/caller?surface=dispatch`, with the caller's own token.
 *
 * Switchyard enforces tenant zero on the routes it serves. Dispatch's own
 * gate matters for the API routes that call Kubernetes directly (Argo CD,
 * network policies, Longhorn volumes) and for the pages themselves.
 *
 * The gate is staged like the API's:
 *
 * | Switchyard's answer          | Dispatch's ENCLII_TENANT_ZERO_ENFORCE | Result           |
 * | ---------------------------- | ------------------------------------- | ---------------- |
 * | tenant zero                  | either                                | admit            |
 * | not tenant zero, enforced    | either                                | refuse           |
 * | not tenant zero, report-only | on                                    | refuse           |
 * | not tenant zero, report-only | off                                   | admit and warn   |
 * | no answer (unreachable, 401) | on                                    | refuse           |
 * | no answer (unreachable, 401) | off                                   | admit and warn   |
 *
 * Dispatch's own switch is what makes it fail closed when it cannot get an
 * answer. Turn it on together with the API's (runbook:
 * docs/runbooks/TENANT_ZERO_DISPATCH_ROLLOUT.md).
 *
 * This module runs in the middleware (edge runtime) and in route handlers
 * (Node.js runtime), so it uses only `fetch` and Web Crypto, and imports
 * nothing from Next. The route-level check is in lib/tenant-zero-route.ts.
 */
export const TENANT_ZERO_UNVERIFIED = 'tenant_zero_unverified'

export type TenantZeroAnswer =
  | {
      kind: 'answer'
      tenantZero: boolean
      enforced: boolean
      configured: boolean
      reason: string | null
    }
  | { kind: 'unavailable'; detail: string }

export interface TenantZeroDecision {
  admit: boolean
  /**
   * True when the caller is not tenant zero, or could not be checked, and
   * was let in only because nothing enforces tenant zero yet.
   */
  reportOnly: boolean
  reason: string | null
}

/** Dispatch's switch. Only an explicit true value turns it on. */
export function dispatchEnforcesTenantZero(value: string | undefined = process.env.ENCLII_TENANT_ZERO_ENFORCE): boolean {
  return ['true', '1', 'yes', 'on'].includes((value ?? '').trim().toLowerCase())
}

const CACHE_TTL_MS = 30_000
const CACHE_MAX_ENTRIES = 512
const answers = new Map<string, { answer: TenantZeroAnswer; expires: number }>()

/** Test hook: forget every cached answer. */
export function resetTenantZeroCache(): void {
  answers.clear()
}

/**
 * The cache key for a token: its SHA-256, so the cache never holds a token.
 * Without Web Crypto there is no key, and nothing is cached.
 */
async function cacheKey(token: string): Promise<string | null> {
  const subtle = globalThis.crypto?.subtle
  if (!subtle) return null
  const digest = await subtle.digest('SHA-256', new TextEncoder().encode(token))
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, '0')).join('')
}

export interface AskOptions {
  fetchImpl?: typeof fetch
  apiBase?: string
  now?: () => number
}

/**
 * Ask Switchyard whether the caller is tenant zero. Only a well-formed 200
 * is an answer, and only answers are cached (for 30 seconds), so an outage
 * is never remembered as a verdict.
 */
export async function askSwitchyardTenantZero(token: string | undefined, options: AskOptions = {}): Promise<TenantZeroAnswer> {
  if (!token) return { kind: 'unavailable', detail: 'no session token' }
  const now = options.now ?? Date.now
  const key = await cacheKey(token)
  if (key) {
    const hit = answers.get(key)
    if (hit && hit.expires > now()) return hit.answer
  }

  const apiBase = options.apiBase ?? process.env.NEXT_PUBLIC_API_URL ?? 'https://api.enclii.dev'
  const doFetch = options.fetchImpl ?? fetch
  let res: Response
  try {
    res = await doFetch(`${apiBase}/v1/tenant-zero/caller?surface=dispatch`, {
      headers: { Authorization: `Bearer ${token}`, Accept: 'application/json' },
      cache: 'no-store',
      ...(typeof AbortSignal.timeout === 'function' ? { signal: AbortSignal.timeout(5_000) } : {}),
    })
  } catch (err) {
    return { kind: 'unavailable', detail: `Switchyard is unreachable: ${err instanceof Error ? err.message : String(err)}` }
  }
  if (res.status !== 200) {
    return { kind: 'unavailable', detail: `Switchyard answered HTTP ${res.status}` }
  }
  let body: unknown
  try {
    body = await res.json()
  } catch {
    return { kind: 'unavailable', detail: 'Switchyard sent an unreadable answer' }
  }
  const fields = (body && typeof body === 'object' ? body : {}) as Record<string, unknown>
  const tenantZero = fields.tenant_zero
  const enforced = fields.enforced
  const configured = fields.configured
  const reason = fields.reason
  if (typeof tenantZero !== 'boolean' || typeof enforced !== 'boolean' || typeof configured !== 'boolean') {
    return { kind: 'unavailable', detail: 'Switchyard sent an incomplete answer' }
  }
  const answer: TenantZeroAnswer = {
    kind: 'answer',
    tenantZero,
    enforced,
    configured,
    reason: typeof reason === 'string' && reason ? reason : null,
  }
  if (key) {
    if (answers.size >= CACHE_MAX_ENTRIES) answers.clear()
    answers.set(key, { answer, expires: now() + CACHE_TTL_MS })
  }
  return answer
}

/** The decision table at the top of this file. */
export function decideTenantZero(answer: TenantZeroAnswer, dispatchEnforces: boolean): TenantZeroDecision {
  if (answer.kind === 'answer') {
    if (answer.tenantZero) return { admit: true, reportOnly: false, reason: null }
    const reason = answer.reason ?? 'not_tenant_zero'
    if (answer.enforced || dispatchEnforces) return { admit: false, reportOnly: false, reason }
    return { admit: true, reportOnly: true, reason }
  }
  if (dispatchEnforces) return { admit: false, reportOnly: false, reason: TENANT_ZERO_UNVERIFIED }
  return { admit: true, reportOnly: true, reason: TENANT_ZERO_UNVERIFIED }
}

/** Ask, decide, and log a report-only admission. */
export async function checkTenantZero(token: string | undefined, where: string, options: AskOptions = {}): Promise<TenantZeroDecision> {
  const answer = await askSwitchyardTenantZero(token, options)
  const decision = decideTenantZero(answer, dispatchEnforcesTenantZero())
  if (decision.reportOnly) {
    console.warn(
      `[DISPATCH SECURITY] tenant zero (RFC 0102 IR-3) is report-only: admitting a caller that ` +
        `${answer.kind === 'answer' ? 'is not tenant zero' : 'could not be checked'} at ${where} ` +
        `(reason: ${decision.reason}${answer.kind === 'unavailable' ? `; ${answer.detail}` : ''})`
    )
  } else if (!decision.admit) {
    console.warn(`[DISPATCH SECURITY] tenant zero refused a caller at ${where} (reason: ${decision.reason})`)
  }
  return decision
}

export const TENANT_ZERO_REFUSAL_MESSAGE =
  'Dispatch answers to tenant zero only: the platform rank and membership of the operating team are both required.'
