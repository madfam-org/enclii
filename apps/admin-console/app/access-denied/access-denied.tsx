'use client'

import type { ReactNode } from 'react'
import { Button } from "@enclii/ui-components/button"
import { ArrowLeft, LogOut, RotateCw } from 'lucide-react'
import { useRouter } from 'next/navigation'
import { useAuth } from '@/contexts/AuthContext'
import { AsciiScene } from '@/components/ascii-art/ascii-scene'

type RequirementState = 'held' | 'missing' | 'unchecked'

interface TenantZeroRefusal {
  /** What is wrong, in one sentence. */
  summary: string
  /** What the operator, or the platform owner, does next. */
  next: ReactNode
  /** Transient: trying again may succeed. */
  retry?: boolean
  rank: RequirementState
  team: RequirementState
}

/**
 * The tenant-zero refusals (RFC 0102 IR-3), keyed by the reason code the
 * middleware puts in `?reason=` (Switchyard's codes, plus Dispatch's own
 * `tenant_zero_unverified`). Each names the missing half and the next step.
 */
const TENANT_ZERO_REFUSALS: Record<string, TenantZeroRefusal> = {
  not_a_tenant_zero_member: {
    summary: 'Your account holds the platform rank, but it is not a member of the operating team.',
    next: 'Ask an owner of the operating team to add your account, then sign in again.',
    rank: 'held',
    team: 'missing',
  },
  no_platform_rank: {
    summary: 'Your account does not hold the platform rank.',
    next: (
      <>
        The platform owner grants it by adding your address to{' '}
        <code className="font-mono text-foreground">ENCLII_PLATFORM_ADMIN_EMAILS</code> on the Enclii API. Sign in
        again once that is done.
      </>
    ),
    rank: 'missing',
    team: 'unchecked',
  },
  tenant_zero_not_configured: {
    summary: 'This deployment has not named its operating team, so Dispatch admits no one.',
    next: (
      <>
        The platform owner names the team with{' '}
        <code className="font-mono text-foreground">ENCLII_TENANT_ZERO_TEAM</code> on the Enclii API.
      </>
    ),
    rank: 'unchecked',
    team: 'unchecked',
  },
  membership_lookup_failed: {
    summary: 'The Enclii API could not check your team membership.',
    next: 'Try again in a minute. If this keeps happening, the API cannot reach its database.',
    retry: true,
    rank: 'held',
    team: 'unchecked',
  },
  tenant_zero_unverified: {
    summary: 'Dispatch could not get an answer from the Enclii API about your access.',
    next: 'Try again in a minute.',
    retry: true,
    rank: 'unchecked',
    team: 'unchecked',
  },
  no_authenticated_principal: {
    summary: 'The Enclii API did not accept your session.',
    next: 'Sign out, then sign in again.',
    rank: 'unchecked',
    team: 'unchecked',
  },
}

const UNKNOWN_TENANT_ZERO_REFUSAL: TenantZeroRefusal = {
  summary: 'Your account is not part of tenant zero.',
  next: 'Ask the platform owner which of the two requirements your account is missing.',
  rank: 'unchecked',
  team: 'unchecked',
}

/** Every code the middleware can send for a tenant-zero refusal. */
export const TENANT_ZERO_REASON_CODES = Object.keys(TENANT_ZERO_REFUSALS)

/** The status token drawn for each state, and what a screen reader hears. */
const STATE_TOKEN: Record<RequirementState, { token: string; spoken: string; tone: string }> = {
  held: { token: '[  OK  ]', spoken: 'held', tone: 'text-status-success' },
  missing: { token: '[FAILED]', spoken: 'missing', tone: 'text-status-error' },
  unchecked: { token: '[  --  ]', spoken: 'not checked', tone: 'text-muted-foreground' },
}

function RequirementRow({ label, detail, state }: { label: string; detail: string; state: RequirementState }) {
  return (
    <li>
      <div className="flex items-baseline gap-[1ch] text-sm">
        <span className="font-medium text-foreground">{label}</span>
        <span aria-hidden="true" className="ascii-dim min-w-[2ch] flex-1 overflow-hidden whitespace-nowrap">
          {'.'.repeat(80)}
        </span>
        <span className={`font-bold ${STATE_TOKEN[state].tone}`}>
          <span aria-hidden="true" className="whitespace-pre">
            {STATE_TOKEN[state].token}
          </span>
          <span className="sr-only">{STATE_TOKEN[state].spoken}</span>
        </span>
      </div>
      <p className="text-xs text-muted-foreground">{detail}</p>
    </li>
  )
}

/**
 * Access Denied
 *
 * Shown when Dispatch refuses a signed-in caller. With a tenant-zero reason
 * code, it names which requirement is missing and the next step; without
 * one, it explains the email-domain and role refusal.
 */
export function AccessDenied({ reason }: { reason: string | null }) {
  const router = useRouter()
  const { logout, user } = useAuth()
  const tenantZero = reason ? TENANT_ZERO_REFUSALS[reason] ?? UNKNOWN_TENANT_ZERO_REFUSAL : null

  return (
    <div className="min-h-screen flex items-center justify-center p-4">
      <div className="w-full max-w-xl space-y-6 text-center">
        <AsciiScene show="red" train />

        {/* Message */}
        <div className="space-y-2">
          <h1 className="text-2xl font-semibold text-foreground">Access Denied</h1>
          <p className="text-muted-foreground">
            {tenantZero
              ? 'Dispatch answers to tenant zero only: the organization that operates this Enclii deployment.'
              : 'Dispatch is restricted to infrastructure operators only.'}
          </p>
          {user && (
            <p className="text-sm text-muted-foreground">
              Signed in as: <span className="font-mono text-foreground">{user.email}</span>
            </p>
          )}
        </div>

        {tenantZero ? (
          <div className="ascii-frame bg-card p-4 text-left space-y-4">
            <p className="text-sm text-foreground">{tenantZero.summary}</p>
            <ul className="space-y-3" aria-label="What Dispatch requires">
              <RequirementRow
                label="Platform rank"
                detail="Granted from the Enclii API's operator allow-list."
                state={tenantZero.rank}
              />
              <RequirementRow
                label="Member of the operating team"
                detail="The team the Enclii API names as tenant zero."
                state={tenantZero.team}
              />
            </ul>
            <p className="text-sm text-muted-foreground">{tenantZero.next}</p>
            <p className="text-xs text-muted-foreground">
              Reason: <span className="font-mono">{reason}</span>
            </p>
          </div>
        ) : (
          <div className="ascii-frame bg-card p-4 text-left">
            <h3 className="font-medium text-foreground mb-2">What is Dispatch?</h3>
            <p className="text-sm text-muted-foreground">
              Dispatch is the Control Tower for managing Enclii infrastructure - domains,
              tunnels, and ecosystem resources. Access requires:
            </p>
            <ul className="mt-2 text-sm text-muted-foreground list-disc list-inside space-y-1">
              <li>Email from an authorized domain (e.g., <span className="font-mono text-primary">@madfam.io</span>)</li>
              <li>Operator role (<span className="font-mono text-primary">superadmin</span>, <span className="font-mono text-primary">admin</span>, or <span className="font-mono text-primary">operator</span>)</li>
            </ul>
          </div>
        )}

        {/* Actions */}
        <div className="flex flex-col sm:flex-row gap-3 justify-center">
          {tenantZero?.retry && (
            <Button onClick={() => router.push('/')} className="gap-2">
              <RotateCw className="size-4" />
              Try Again
            </Button>
          )}
          <Button variant="outline" onClick={() => router.push('https://app.enclii.dev')} className="gap-2">
            <ArrowLeft className="size-4" />
            Go to Switchyard
          </Button>
          <Button variant="destructive" onClick={logout} className="gap-2">
            <LogOut className="size-4" />
            Sign Out
          </Button>
        </div>

        {/* Footer */}
        {!tenantZero && (
          <p className="text-xs text-muted-foreground">
            If you believe you should have access, contact the infrastructure team.
          </p>
        )}
      </div>
    </div>
  )
}
