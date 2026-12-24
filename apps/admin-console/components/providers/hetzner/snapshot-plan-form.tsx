'use client'

import { Input } from '@enclii/ui-components/input'
import { Label } from '@enclii/ui-components/label'
import type { HetznerSnapshotPlan } from '@/types/hetzner'

// The inputs of providers.hetzner.storage-snapshot-plan-apply. Switchyard
// validates the schedule again and refuses a plan that would delete existing
// snapshots; these checks only keep an incomplete plan from being requested.

export const WEEKDAYS = ['', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday']

export function describePlan(plan: HetznerSnapshotPlan | null): string {
  if (!plan) return 'None: no automatic snapshots'
  const at = `${String(plan.hour).padStart(2, '0')}:${String(plan.minute).padStart(2, '0')} UTC`
  let when = `Daily at ${at}`
  if (plan.day_of_month) when = `Monthly on day ${plan.day_of_month} at ${at}`
  else if (plan.day_of_week) when = `Weekly on ${WEEKDAYS[plan.day_of_week] ?? `day ${plan.day_of_week}`} at ${at}`
  return `${when}, keeps ${plan.max_snapshots}`
}

export type Cadence = 'daily' | 'weekly' | 'monthly'

export type SnapshotPlanDraft = {
  cadence: Cadence
  maxSnapshots: string
  hour: string
  minute: string
  dayOfWeek: string
  dayOfMonth: string
}

export function draftFromPlan(plan: HetznerSnapshotPlan | null, automaticLimit: number | null): SnapshotPlanDraft {
  if (plan) {
    return {
      cadence: plan.day_of_month ? 'monthly' : plan.day_of_week ? 'weekly' : 'daily',
      maxSnapshots: String(plan.max_snapshots),
      hour: String(plan.hour),
      minute: String(plan.minute).padStart(2, '0'),
      dayOfWeek: String(plan.day_of_week ?? 7),
      dayOfMonth: String(plan.day_of_month ?? 1),
    }
  }
  const keep = automaticLimit === null ? 7 : Math.min(7, automaticLimit)
  return { cadence: 'daily', maxSnapshots: String(keep), hour: '3', minute: '00', dayOfWeek: '7', dayOfMonth: '1' }
}

function whole(raw: string): number | null {
  const text = raw.trim()
  if (!/^\d+$/.test(text)) return null
  return Number(text)
}

/** The schedule as a plan, or null while the draft is incomplete. */
export function draftToPlan(draft: SnapshotPlanDraft): HetznerSnapshotPlan | null {
  const max = whole(draft.maxSnapshots)
  const hour = whole(draft.hour)
  const minute = whole(draft.minute)
  if (max === null || hour === null || minute === null) return null
  return {
    max_snapshots: max,
    hour,
    minute,
    day_of_week: draft.cadence === 'weekly' ? whole(draft.dayOfWeek) : null,
    day_of_month: draft.cadence === 'monthly' ? whole(draft.dayOfMonth) : null,
  }
}

export function draftProblems(draft: SnapshotPlanDraft, automaticLimit: number | null): string[] {
  const problems: string[] = []
  const max = whole(draft.maxSnapshots)
  const top = automaticLimit ?? Infinity
  if (max === null || max < 1 || max > top) {
    problems.push(automaticLimit === null ? 'Keep at least 1 snapshot.' : `Keep between 1 and ${automaticLimit} snapshots.`)
  }
  const hour = whole(draft.hour)
  const minute = whole(draft.minute)
  if (hour === null || hour > 23 || minute === null || minute > 59) {
    problems.push('The time is hours 0 to 23 and minutes 0 to 59, in UTC.')
  }
  if (draft.cadence === 'monthly') {
    const day = whole(draft.dayOfMonth)
    if (day === null || day < 1 || day > 31) problems.push('The day of the month is 1 to 31.')
  }
  return problems
}

/** The args the operation takes: strings, as the CLI sends them. */
export function draftToArgs(draft: SnapshotPlanDraft): Record<string, string> {
  const args: Record<string, string> = {
    max_snapshots: draft.maxSnapshots.trim(),
    hour: draft.hour.trim(),
    minute: draft.minute.trim(),
  }
  if (draft.cadence === 'weekly') args.day_of_week = draft.dayOfWeek
  if (draft.cadence === 'monthly') args.day_of_month = draft.dayOfMonth.trim()
  return args
}

const CADENCES: Array<{ value: Cadence; label: string }> = [
  { value: 'daily', label: 'Daily' },
  { value: 'weekly', label: 'Weekly' },
  { value: 'monthly', label: 'Monthly' },
]

const selectClass =
  'border-input bg-background ring-offset-background focus-visible:ring-ring flex h-10 w-full rounded-md border px-3 py-2 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50'

type SnapshotPlanFormProps = {
  draft: SnapshotPlanDraft
  onChange: (draft: SnapshotPlanDraft) => void
  automaticLimit: number | null
  automaticCount: number | undefined
}

export function SnapshotPlanForm({ draft, onChange, automaticLimit, automaticCount }: SnapshotPlanFormProps) {
  const set = (patch: Partial<SnapshotPlanDraft>) => onChange({ ...draft, ...patch })
  const problems = draftProblems(draft, automaticLimit)
  const plan = problems.length === 0 ? draftToPlan(draft) : null
  const dayOfMonth = whole(draft.dayOfMonth)
  const max = whole(draft.maxSnapshots)
  const rotates = automaticCount !== undefined && max !== null && automaticCount >= max

  return (
    <div className="space-y-4">
      <fieldset className="space-y-2">
        <legend className="mb-2 text-sm font-medium leading-none">Runs</legend>
        <div className="bg-muted/40 border-border grid grid-cols-3 gap-1 rounded-md border p-1">
          {CADENCES.map((option) => (
            <label
              key={option.value}
              className="has-[:checked]:bg-background has-[:checked]:text-foreground has-[:focus-visible]:ring-ring text-muted-foreground hover:text-foreground cursor-pointer rounded px-3 py-1.5 text-center text-sm font-medium transition-colors has-[:checked]:shadow-sm has-[:focus-visible]:ring-2"
            >
              <input
                type="radio"
                name="snapshot-plan-cadence"
                value={option.value}
                checked={draft.cadence === option.value}
                onChange={() => set({ cadence: option.value })}
                className="sr-only"
              />
              {option.label}
            </label>
          ))}
        </div>
      </fieldset>

      <div className="grid grid-cols-2 gap-4">
        {draft.cadence === 'weekly' && (
          <div className="space-y-2">
            <Label htmlFor="snapshot-plan-weekday">Day</Label>
            <select
              id="snapshot-plan-weekday"
              className={selectClass}
              value={draft.dayOfWeek}
              onChange={(e) => set({ dayOfWeek: e.target.value })}
            >
              {WEEKDAYS.slice(1).map((name, index) => (
                <option key={name} value={String(index + 1)}>
                  {name}
                </option>
              ))}
            </select>
          </div>
        )}
        {draft.cadence === 'monthly' && (
          <div className="space-y-2">
            <Label htmlFor="snapshot-plan-monthday">Day of the month</Label>
            <Input
              id="snapshot-plan-monthday"
              inputMode="numeric"
              className="tabular-nums"
              value={draft.dayOfMonth}
              onChange={(e) => set({ dayOfMonth: e.target.value })}
            />
          </div>
        )}
        <div className={`space-y-2 ${draft.cadence === 'daily' ? 'col-span-2' : ''}`}>
          <Label htmlFor="snapshot-plan-hour">Time (UTC)</Label>
          <div className="flex items-center gap-1.5">
            <Input
              id="snapshot-plan-hour"
              aria-label="Hour (UTC)"
              inputMode="numeric"
              className="w-16 text-center tabular-nums"
              value={draft.hour}
              onChange={(e) => set({ hour: e.target.value })}
            />
            <span aria-hidden className="text-muted-foreground">
              :
            </span>
            <Input
              aria-label="Minute"
              inputMode="numeric"
              className="w-16 text-center tabular-nums"
              value={draft.minute}
              onChange={(e) => set({ minute: e.target.value })}
            />
          </div>
        </div>
      </div>

      <div className="space-y-2">
        <Label htmlFor="snapshot-plan-keep">Automatic snapshots to keep</Label>
        <Input
          id="snapshot-plan-keep"
          inputMode="numeric"
          className="w-24 tabular-nums"
          value={draft.maxSnapshots}
          onChange={(e) => set({ maxSnapshots: e.target.value })}
          aria-describedby="snapshot-plan-keep-hint"
        />
        <p id="snapshot-plan-keep-hint" className="text-muted-foreground text-xs">
          {automaticLimit !== null && <>Up to {automaticLimit} on this box. </>}
          Hetzner deletes the oldest automatic snapshot beyond this.
          {automaticCount !== undefined && <> The box holds {automaticCount} now.</>}
        </p>
      </div>

      <div aria-live="polite" className="border-border bg-muted/30 space-y-1 rounded-md border p-3 text-sm">
        {plan ? (
          <>
            <p className="font-medium">{describePlan(plan)}</p>
            {draft.cadence === 'monthly' && dayOfMonth !== null && dayOfMonth > 28 && (
              <p className="text-muted-foreground text-xs">Months shorter than {dayOfMonth} days get no snapshot.</p>
            )}
            {rotates && (
              <p className="text-muted-foreground text-xs">
                Each run then replaces the oldest automatic snapshot. Fewer than the box holds now is refused: Enclii never
                deletes snapshots.
              </p>
            )}
          </>
        ) : (
          <ul className="text-status-warning-muted-foreground space-y-0.5 text-xs">
            {problems.map((problem) => (
              <li key={problem}>{problem}</li>
            ))}
          </ul>
        )}
      </div>
    </div>
  )
}
