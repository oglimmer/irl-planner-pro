import { describe, it, expect } from 'vitest'
import { PHASE_OPTIONS, buildSchedule, interestLabel, phaseHint, phaseStep, sessionAnchor, slotLabel, slotShort } from './breakouts'
import { formatDate } from './datetime'
import type { BreakoutPhase, BreakoutSession, BreakoutSlot } from '../types'

function session(over: Partial<BreakoutSession>): BreakoutSession {
  return {
    id: 's',
    title: 'T',
    description: '',
    access: 'open',
    status: 'approved',
    slotId: null,
    proposedBy: null,
    drivers: [],
    needed: [],
    suggested: [],
    counts: { must: 0, want: 0, curious: 0 },
    myRole: '',
    myInterest: '',
    myAttendance: 'no',
    isMine: false,
    canEdit: false,
    attendees: [],
    people: [],
    ...over,
  }
}

const slot = (id: string, date: string, startTime: string): BreakoutSlot => ({
  id,
  date,
  startTime,
  endTime: '23:59',
  label: '',
})

describe('phase helpers', () => {
  it('maps every phase to a step position', () => {
    expect(phaseStep('off')).toBe(-1)
    expect(phaseStep('proposals')).toBe(0)
    expect(phaseStep('scheduling')).toBe(3)
    expect(phaseStep('published')).toBe(4)
  })

  it('has a hint for every phase and both audiences', () => {
    for (const { phase } of PHASE_OPTIONS) {
      for (const isOrganizer of [true, false]) {
        expect(phaseHint({ phase, openProposals: true, isOrganizer })).toBeTruthy()
      }
    }
  })

  it('tells attendees when only organizers collect topics', () => {
    const phase: BreakoutPhase = 'proposals'
    expect(phaseHint({ phase, openProposals: true, isOrganizer: false })).toMatch(/Propose/)
    expect(phaseHint({ phase, openProposals: false, isOrganizer: false })).toMatch(/organizers/)
  })
})

describe('labels', () => {
  it('names a slot on one line and drops an empty label', () => {
    const day = formatDate('2099-10-13')
    const base = { id: 'a', date: '2099-10-13', startTime: '10:00', endTime: '11:00' }
    expect(slotLabel({ ...base, label: 'Morning' })).toBe(`${day} · 10:00–11:00 · Morning`)
    expect(slotLabel({ ...base, label: '' })).toBe(`${day} · 10:00–11:00`)
  })

  it('has a short slot name without year or label', () => {
    const short = slotShort({ id: 'a', date: '2099-10-13', startTime: '10:00', endTime: '11:00', label: 'Morning' })
    expect(short).toMatch(/^Tue 13 Oct · 10:00–11:00$/)
  })

  it('gives a session card an id that is valid for a #link', () => {
    expect(sessionAnchor('1471f5eb-08d1-475d-940a-4ba96bd6651f')).toBe('session-1471f5eb-08d1-475d-940a-4ba96bd6651f')
  })

  it('shows a dash for no interest', () => {
    expect(interestLabel('')).toBe('—')
    expect(interestLabel('must')).toBe('Need')
  })
})

describe('buildSchedule', () => {
  it('groups placed sessions by day and slot and keeps empty slots', () => {
    const { days, unscheduled } = buildSchedule({
      slots: [slot('a', '2099-10-13', '10:00'), slot('b', '2099-10-13', '14:00'), slot('c', '2099-10-14', '09:00')],
      sessions: [
        session({ id: '1', slotId: 'a' }),
        session({ id: '2', slotId: 'a' }),
        session({ id: '3', slotId: 'c' }),
      ],
    })
    expect(days.map((d) => d.date)).toEqual(['2099-10-13', '2099-10-14'])
    expect(days[0].slots.map((s) => s.sessions.map((x) => x.id))).toEqual([['1', '2'], []])
    expect(days[1].slots[0].sessions.map((x) => x.id)).toEqual(['3'])
    expect(unscheduled).toEqual([])
  })

  it('lists approved sessions without a (known) slot as unscheduled and skips the rest', () => {
    const { days, unscheduled } = buildSchedule({
      slots: [slot('a', '2099-10-13', '10:00')],
      sessions: [
        session({ id: '1', slotId: null }),
        session({ id: '2', slotId: 'gone' }),
        session({ id: '3', slotId: 'a', status: 'rejected' }),
        session({ id: '4', slotId: null, status: 'proposed' }),
      ],
    })
    expect(days[0].slots[0].sessions).toEqual([])
    expect(unscheduled.map((s) => s.id)).toEqual(['1', '2'])
  })
})
