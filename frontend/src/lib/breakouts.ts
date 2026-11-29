import { formatDate } from './datetime'
import type {
  BreakoutAccess,
  BreakoutInterest,
  BreakoutPhase,
  BreakoutSession,
  BreakoutSlot,
  BreakoutState,
  BreakoutStatus,
  PersonRef,
} from '../types'

// The four planning steps shown as the progress strip, in order. 'off' comes
// before step 1 and 'published' after step 4; phaseStep() maps both.
export const PHASE_STEPS: { phase: BreakoutPhase; label: string }[] = [
  { phase: 'proposals', label: 'Topics' },
  { phase: 'review', label: 'Review' },
  { phase: 'interest', label: 'Interest' },
  { phase: 'scheduling', label: 'Schedule' },
]

// Every phase an organizer can switch to, with the name used on the desk.
export const PHASE_OPTIONS: { phase: BreakoutPhase; label: string }[] = [
  { phase: 'off', label: 'Off' },
  { phase: 'proposals', label: '1 · Collect topics' },
  { phase: 'review', label: '2 · Review topics' },
  { phase: 'interest', label: '3 · Collect interest' },
  { phase: 'scheduling', label: '4 · Build schedule' },
  { phase: 'published', label: 'Published' },
]

// phaseStep is the 0-based index of the active step: -1 before planning starts,
// PHASE_STEPS.length once the schedule is published (all steps done).
export function phaseStep(phase: BreakoutPhase): number {
  if (phase === 'published') return PHASE_STEPS.length
  return PHASE_STEPS.findIndex((s) => s.phase === phase)
}

// phaseHint tells a person what happens now and what they can do.
export function phaseHint(state: Pick<BreakoutState, 'phase' | 'openProposals' | 'isOrganizer'>): string {
  switch (state.phase) {
    case 'off':
      return state.isOrganizer
        ? 'Planning is off. Nobody else sees this page yet. Start with step 1.'
        : 'Breakout planning has not started yet.'
    case 'proposals':
      if (state.isOrganizer) return 'Topics are being collected. Move to the review when you have enough.'
      return state.openProposals
        ? 'Propose a topic you want to run or see.'
        : 'The organizers are collecting the topics.'
    case 'review':
      return state.isOrganizer
        ? 'Approve, reject or edit each topic. Then open the interest round.'
        : 'The organizers are reviewing the topics.'
    case 'interest':
      return state.isOrganizer
        ? 'Everybody is stating their interest. Move on when the answers are in.'
        : 'Tell us how much you want to be in each session.'
    case 'scheduling':
      return state.isOrganizer
        ? 'Approve people, place the sessions in time slots, then publish.'
        : 'The organizers are building the schedule.'
    case 'published':
      return 'The schedule is final. Here is where you go.'
  }
}

export const ACCESS_LABELS: Record<BreakoutAccess, string> = {
  open: 'Open',
  approval: 'By approval',
  assigned: 'Invite only',
}

export const ACCESS_HELP: Record<BreakoutAccess, string> = {
  open: 'Anyone who is interested can join.',
  approval: 'People ask to join. An organizer approves each one.',
  assigned: 'The organizers put the people in.',
}

export const STATUS_LABELS: Record<BreakoutStatus, string> = {
  proposed: 'Waiting for review',
  approved: 'Approved',
  rejected: 'Not accepted',
}

// The three answers a person can give in the interest round.
export const INTEREST_OPTIONS: { value: Exclude<BreakoutInterest, ''>; label: string; short: string }[] = [
  { value: 'must', label: 'I need to be there', short: 'Need' },
  { value: 'want', label: 'I would like to be there', short: 'Want' },
  { value: 'curious', label: 'Just curious', short: 'Curious' },
]

export function interestLabel(v: BreakoutInterest): string {
  return INTEREST_OPTIONS.find((o) => o.value === v)?.short ?? '—'
}

export function names(people: PersonRef[]): string {
  return people.map((p) => p.name).join(', ')
}

// sessionAnchor is the element id of a session's topic card. The schedule links
// each entry to it (href="#…"), so the two parts of the page stay connected.
export function sessionAnchor(sessionId: string): string {
  return `session-${sessionId}`
}

// slotTime is the bare time window, e.g. "10:00–11:00".
export function slotTime(slot: BreakoutSlot): string {
  return `${slot.startTime}–${slot.endTime}`
}

// slotLabel is the full one-line name of a slot for pickers and lists, e.g.
// "Tue 13 Oct 2099 · 10:00–11:00 · Morning".
export function slotLabel(slot: BreakoutSlot): string {
  return [formatDate(slot.date), slotTime(slot), slot.label].filter(Boolean).join(' · ')
}

// slotShort is a compact slot name for narrow controls: no year, no label,
// e.g. "Tue 13 Oct · 10:00–11:00".
export function slotShort(slot: BreakoutSlot): string {
  const d = new Date(`${slot.date}T00:00:00Z`)
  const day = isNaN(d.getTime())
    ? slot.date
    : new Intl.DateTimeFormat('en-GB', { timeZone: 'UTC', weekday: 'short', day: 'numeric', month: 'short' })
        .format(d)
        .replace(',', '')
  return `${day} · ${slotTime(slot)}`
}

export interface ScheduleDay {
  date: string
  slots: { slot: BreakoutSlot; sessions: BreakoutSession[] }[]
}

// buildSchedule groups the approved, placed sessions by day and slot (in the
// slot order the backend sends: date, then start time) and lists the approved
// sessions that have no slot yet. Empty slots are kept, so organizers can see
// free time windows.
export function buildSchedule(state: Pick<BreakoutState, 'slots' | 'sessions'>): {
  days: ScheduleDay[]
  unscheduled: BreakoutSession[]
} {
  const approved = state.sessions.filter((s) => s.status === 'approved')
  const known = new Set(state.slots.map((s) => s.id))
  const days: ScheduleDay[] = []
  for (const slot of state.slots) {
    let day = days[days.length - 1]
    if (!day || day.date !== slot.date) {
      day = { date: slot.date, slots: [] }
      days.push(day)
    }
    day.slots.push({ slot, sessions: approved.filter((s) => s.slotId === slot.id) })
  }
  const unscheduled = approved.filter((s) => !s.slotId || !known.has(s.slotId))
  return { days, unscheduled }
}
