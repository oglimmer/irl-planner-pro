import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent } from '@testing-library/vue'
import { api } from '../../api'
import SessionCard from './SessionCard.vue'
import { ADA, BEN, CAROL, byText, hasText, makePerson, makeSession, makeState, mountBreakouts } from '../../test/breakouts'
import type { BreakoutSession, BreakoutState } from '../../types'

vi.mock('../../api', async (importOriginal) => {
  const real = await importOriginal<typeof import('../../api')>()
  return {
    ...real,
    api: {
      ...real.api,
      setBreakoutInterest: vi.fn(),
      setBreakoutSessionStatus: vi.fn(),
      setBreakoutPerson: vi.fn(),
    },
  }
})
const setInterest = vi.mocked(api.setBreakoutInterest)
const setStatus = vi.mocked(api.setBreakoutSessionStatus)
const setPerson = vi.mocked(api.setBreakoutPerson)

// Renders one card. The session shown is always the first one of the state, so
// a state returned by a mocked call re-renders the card like the real page.
function mount(session: Partial<BreakoutSession> = {}, state: Partial<BreakoutState> = {}) {
  const full = makeState({ sessions: [makeSession(session)], ...state })
  const view = mountBreakouts(SessionCard, full, (s) => ({ session: s.sessions[0], state: s }))
  const buttons = () => [...view.container.querySelectorAll('button')].map((b) => b.textContent?.trim())
  return { ...view, state: full, buttons }
}

const INTEREST = ['I need to be there', 'I would like to be there', 'Just curious']

beforeEach(() => {
  setInterest.mockReset()
  setStatus.mockReset()
  setPerson.mockReset()
})

describe('SessionCard — what an attendee sees', () => {
  it('shows the topic, who runs it and who is needed', () => {
    const { container } = mount({ description: 'Line one', drivers: [ADA, BEN], needed: [CAROL] })
    expect(container.querySelector('.title')!.textContent).toBe('Roadmap')
    expect(container.querySelector('.desc')!.textContent).toBe('Line one')
    expect(container.querySelector('.meta')!.textContent).toContain('Ada Lovelace, Ben Carter')
    expect(container.querySelector('.meta')!.textContent).toContain('Carol Dubois')
  })

  it('has an id the schedule can link to', () => {
    const { container } = mount({ id: 'abc' })
    expect(container.querySelector('article')!.id).toBe('session-abc')
  })

  it('offers the three answers in the interest step', () => {
    const { buttons, container } = mount({ counts: { must: 2, want: 3, curious: 1 } })
    expect(buttons()).toEqual(INTEREST)
    expect(container.querySelector('.meta')!.textContent).toContain('2 need · 3 want · 1 curious')
  })

  it.each([
    ['in another step', {}, { phase: 'review' as const }],
    ['once published', {}, { phase: 'published' as const }],
    ['when the event is over', {}, { isPast: true }],
    ['for a session that is not approved', { status: 'proposed' as const, isMine: true }, {}],
    ['for an invite-only session', { access: 'assigned' as const }, {}],
    ['for the person who drives it', { myRole: 'driver' as const, myAttendance: 'yes' as const }, {}],
    ['for a person who is needed in it', { myRole: 'needed' as const, myAttendance: 'yes' as const }, {}],
  ])('offers no answers %s', (_name, session, state) => {
    const { buttons } = mount(session, state)
    expect(buttons().some((b) => INTEREST.includes(b ?? ''))).toBe(false)
  })

  it('saves an answer, marks it, and takes it back on a second press', async () => {
    const { container, state } = mount()
    setInterest.mockResolvedValue({ ...state, sessions: [makeSession({ myInterest: 'want', myAttendance: 'yes' })] })
    await fireEvent.click(byText(container, 'button', 'I would like to be there'))
    expect(setInterest).toHaveBeenLastCalledWith('offsite', 's1', 'want')

    await vi.waitFor(() =>
      expect(byText(container, 'button', 'I would like to be there').getAttribute('aria-pressed')).toBe('true'),
    )
    expect(byText(container, 'button', 'Just curious').getAttribute('aria-pressed')).toBe('false')

    await fireEvent.click(byText(container, 'button', 'I would like to be there'))
    expect(setInterest).toHaveBeenLastCalledWith('offsite', 's1', '')
  })

  it.each([
    [{ myRole: 'driver' as const }, {}, 'You drive this session.'],
    [{ myRole: 'needed' as const }, {}, 'You are needed in this session.'],
    [{ access: 'approval' as const, myInterest: 'must' as const, myAttendance: 'pending' as const }, {}, 'Your request waits for an organizer.'],
    [{ myInterest: 'want' as const, myAttendance: 'yes' as const }, { phase: 'published' as const }, 'You are in.'],
    [{ access: 'assigned' as const }, {}, 'The organizers pick the people for this session.'],
  ])('tells the person where they stand (%#)', (session, state, line) => {
    const { container } = mount(session, state)
    expect(hasText(container, '.my-line', line)).toBe(true)
  })

  it('does not say "You are in" before the schedule is published', () => {
    const { container } = mount({ myInterest: 'want', myAttendance: 'yes' })
    expect(container.querySelector('.my-line')).toBeNull()
  })

  it('shows the review status only while it is news', () => {
    expect(hasText(mount().container, '.badge', 'Approved')).toBe(false)
    const own = mount({ status: 'proposed', isMine: true }, { phase: 'proposals' })
    expect(hasText(own.container, '.badge', 'Waiting for review')).toBe(true)
    expect(hasText(own.container, '.badge', 'Your topic')).toBe(true)
    expect(hasText(mount({ status: 'rejected', isMine: true }).container, '.badge', 'Not accepted')).toBe(true)
  })

  it('has no organizer controls', () => {
    const { buttons, container } = mount({ people: [makePerson(BEN, { interest: 'must' })] })
    expect(buttons()).toEqual(INTEREST)
    expect(container.querySelector('details.people')).toBeNull()
    expect(container.querySelector('.meta')!.textContent).not.toContain('Proposed by')
  })

  it('lets the proposer edit their own undecided topic', async () => {
    const { container, buttons } = mount({ status: 'proposed', isMine: true, canEdit: true }, { phase: 'proposals' })
    expect(buttons()).toEqual(['Edit'])
    await fireEvent.click(byText(container, 'button', 'Edit'))
    expect(container.querySelector('form.editor')).not.toBeNull()
    // The action row gives way to the form.
    expect(container.querySelector('.actions')).toBeNull()
  })
})

describe('SessionCard — what an organizer sees', () => {
  const organizer = { isOrganizer: true, phase: 'review' as const }

  it('reviews a proposed topic', async () => {
    const { container, buttons, state } = mount({ status: 'proposed', canEdit: true, proposedBy: BEN }, organizer)
    setStatus.mockResolvedValue(state)
    expect(buttons()).toEqual(['Approve', 'Reject', 'Edit'])
    expect(container.querySelector('.meta')!.textContent).toContain('Proposed byBen Carter')

    await fireEvent.click(byText(container, 'button', 'Approve'))
    expect(setStatus).toHaveBeenLastCalledWith('offsite', 's1', 'approved')
    await fireEvent.click(byText(container, 'button', 'Reject'))
    expect(setStatus).toHaveBeenLastCalledWith('offsite', 's1', 'rejected')
  })

  it('offers the way back for a decided topic', async () => {
    const approved = mount({ canEdit: true }, organizer)
    expect(approved.buttons()).toEqual(['Reject', 'Back to review', 'Edit'])
    expect(hasText(approved.container, '.badge', 'Approved')).toBe(true)

    const rejected = mount({ status: 'rejected', canEdit: true }, organizer)
    setStatus.mockResolvedValue(rejected.state)
    expect(rejected.buttons()).toEqual(['Approve', 'Back to review', 'Edit'])
    await fireEvent.click(byText(rejected.container, 'button', 'Back to review'))
    expect(setStatus).toHaveBeenLastCalledWith('offsite', 's1', 'proposed')
  })

  it('lists everybody with their role, answer and result', () => {
    const { container } = mount(
      {
        access: 'approval',
        people: [
          makePerson(ADA, { role: 'driver', attendance: 'yes' }),
          makePerson(BEN, { interest: 'must', attendance: 'pending' }),
          makePerson(CAROL, { interest: 'curious', decision: 'declined', attendance: 'no' }),
        ],
      },
      { ...organizer, phase: 'scheduling' },
    )
    expect(container.querySelector('summary')!.textContent).toBe('People (3)')
    const rows = [...container.querySelectorAll('tbody tr')].map((tr) =>
      [...tr.querySelectorAll('td')].slice(0, 4).map((td) => td.textContent?.trim()),
    )
    expect(rows).toEqual([
      ['Ada Lovelace', 'Drives', '—', 'In'],
      ['Ben Carter', '—', 'Need', 'Waiting'],
      ['Carol Dubois', '—', 'Curious', 'Out'],
    ])
  })

  it('decides on one person, and offers only the calls that change something', async () => {
    const { container, state } = mount(
      {
        access: 'approval',
        people: [
          makePerson(BEN, { interest: 'must', attendance: 'pending' }),
          makePerson(CAROL, { interest: 'want', decision: 'approved', attendance: 'yes' }),
        ],
      },
      { ...organizer, phase: 'scheduling' },
    )
    setPerson.mockResolvedValue(state)
    const [ben, carol] = [...container.querySelectorAll('tbody tr')]
    const calls = (tr: Element) => [...tr.querySelectorAll('button')].map((b) => b.textContent?.trim())
    expect(calls(ben)).toEqual(['Approve', 'Decline']) // nothing decided: nothing to undo
    expect(calls(carol)).toEqual(['Decline', 'Undo']) // already approved

    await fireEvent.click(byText(ben as HTMLElement, 'button', 'Approve'))
    expect(setPerson).toHaveBeenLastCalledWith('offsite', 's1', 'ben', { decision: 'approved' })
    await fireEvent.click(byText(carol as HTMLElement, 'button', 'Decline'))
    expect(setPerson).toHaveBeenLastCalledWith('offsite', 's1', 'carol', { decision: 'declined' })
    await fireEvent.click(byText(carol as HTMLElement, 'button', 'Undo'))
    expect(setPerson).toHaveBeenLastCalledWith('offsite', 's1', 'carol', { decision: '' })
  })

  it('puts a new person in, and does not offer people who are in already', async () => {
    const { container, state } = mount(
      { access: 'assigned', people: [makePerson(ADA, { role: 'driver', attendance: 'yes' })] },
      { ...organizer, phase: 'scheduling' },
    )
    setPerson.mockResolvedValue(state)
    const input = container.querySelector<HTMLInputElement>('.assign input')!
    await fireEvent.focus(input)
    const offered = [...container.querySelectorAll('.assign .option span')].map((e) => e.textContent)
    expect(offered).toEqual(['Ben Carter', 'Carol Dubois'])

    await fireEvent.mouseDown(container.querySelector('.assign .option')!)
    expect(setPerson).toHaveBeenCalledExactlyOnceWith('offsite', 's1', 'ben', { decision: 'approved' })
  })

  it('shows no interest numbers for an invite-only session', () => {
    const { container } = mount({ access: 'assigned' }, { ...organizer, phase: 'scheduling' })
    expect(container.querySelector('.meta')?.textContent ?? '').not.toContain('curious')
  })
})
