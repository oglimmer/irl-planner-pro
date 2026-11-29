import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { fireEvent, render } from '@testing-library/vue'
import { api } from '../../api'
import { provideBreakouts } from '../../composables/useBreakouts'
import { useConfirmDialog } from '../../composables/useConfirm'
import ScheduleBoard from './ScheduleBoard.vue'
import type { BreakoutSession, BreakoutState } from '../../types'

// Only the one call a drop makes is replaced; errMsg and the rest stay real.
vi.mock('../../api', async (importOriginal) => {
  const real = await importOriginal<typeof import('../../api')>()
  return { ...real, api: { ...real.api, setBreakoutSessionSlot: vi.fn(), suggestBreakoutSchedule: vi.fn() } }
})
const setSlot = vi.mocked(api.setBreakoutSessionSlot)
const suggest = vi.mocked(api.suggestBreakoutSchedule)

function session(id: string, title: string, slotId: string | null): BreakoutSession {
  return {
    id,
    title,
    description: '',
    access: 'open',
    status: 'approved',
    slotId,
    proposedBy: null,
    drivers: [],
    needed: [],
    suggested: [],
    counts: { must: 0, want: 0, curious: 0 },
    myRole: '',
    myInterest: '',
    myAttendance: 'no',
    isMine: false,
    canEdit: true,
    attendees: [],
    people: [],
  }
}

function makeState(over: Partial<BreakoutState> = {}): BreakoutState {
  return {
    phase: 'scheduling',
    openProposals: true,
    isOrganizer: true,
    isPast: false,
    canPropose: true,
    organizers: [],
    people: [],
    slots: [
      { id: 'slot-a', date: '2099-10-13', startTime: '10:00', endTime: '11:00', label: '' },
      { id: 'slot-b', date: '2099-10-13', startTime: '14:00', endTime: '15:00', label: '' },
    ],
    sessions: [session('s1', 'Roadmap', 'slot-a'), session('s2', 'On-call', null)],
    conflicts: [],
    ...over,
  }
}

// The board reads its save function from the page's shared context, so it is
// mounted under a small host that provides one, like BreakoutsView does.
function mount(state: BreakoutState) {
  const Host = defineComponent({
    setup() {
      const bo = provideBreakouts('offsite')
      bo.state.value = state
      return () => (bo.state.value ? h(ScheduleBoard, { state: bo.state.value }) : null)
    },
  })
  return render(Host)
}

const dataTransfer = () => ({ setData: vi.fn(), effectAllowed: '', dropEffect: '' })

// Starts a drag on the entry with the given title and waits for the board to
// enter its "dragging" state (set one tick after dragstart, see onDragStart).
async function startDrag(container: Element, title: string) {
  const entry = [...container.querySelectorAll<HTMLElement>('.entry')].find((e) => e.textContent?.includes(title))
  if (!entry) throw new Error(`no entry "${title}"`)
  await fireEvent.dragStart(entry, { dataTransfer: dataTransfer() })
  await vi.waitFor(() => expect(container.querySelector('.board.dragging')).not.toBeNull())
  return entry
}

function slotZone(container: Element, index: number): HTMLElement {
  return container.querySelectorAll<HTMLElement>('.slot')[index]
}

beforeEach(() => {
  setSlot.mockReset()
  suggest.mockReset()
  // Close a confirm dialog a test may have left open.
  useConfirmDialog().cancel()
})

describe('ScheduleBoard drag and drop', () => {
  it('moves a session to the slot it is dropped on', async () => {
    const start = makeState()
    setSlot.mockResolvedValue({ ...start, sessions: [session('s1', 'Roadmap', 'slot-b'), start.sessions[1]] })
    const { container } = mount(start)

    await startDrag(container, 'Roadmap')
    const target = slotZone(container, 1)
    await fireEvent.dragOver(target, { dataTransfer: dataTransfer() })
    expect(target.classList.contains('over')).toBe(true)
    await fireEvent.drop(target, { dataTransfer: dataTransfer() })

    expect(setSlot).toHaveBeenCalledExactlyOnceWith('offsite', 's1', 'slot-b')
    await vi.waitFor(() => expect(slotZone(container, 1).textContent).toContain('Roadmap'))
    expect(slotZone(container, 0).textContent).not.toContain('Roadmap')
    expect(container.querySelector('.board.dragging')).toBeNull()
    expect(container.querySelector('.over')).toBeNull()
  })

  it('places an unscheduled session by dropping it on a slot', async () => {
    const start = makeState()
    setSlot.mockResolvedValue(start)
    const { container } = mount(start)

    await startDrag(container, 'On-call')
    await fireEvent.drop(slotZone(container, 0), { dataTransfer: dataTransfer() })
    expect(setSlot).toHaveBeenCalledExactlyOnceWith('offsite', 's2', 'slot-a')
  })

  it('takes a session off the schedule when dropped on the bottom bar', async () => {
    const start = makeState()
    setSlot.mockResolvedValue(start)
    const { container } = mount(start)
    // The bar exists only while a placed session is dragged.
    expect(container.querySelector('.offbar')).toBeNull()

    await startDrag(container, 'Roadmap')
    const bar = container.querySelector<HTMLElement>('.offbar')
    expect(bar).not.toBeNull()
    await fireEvent.drop(bar!, { dataTransfer: dataTransfer() })
    expect(setSlot).toHaveBeenCalledExactlyOnceWith('offsite', 's1', null)
    expect(container.querySelector('.offbar')).toBeNull()
  })

  it('takes a session off the schedule when dropped on the "Not scheduled yet" list', async () => {
    const start = makeState()
    setSlot.mockResolvedValue(start)
    const { container } = mount(start)

    await startDrag(container, 'Roadmap')
    await fireEvent.drop(container.querySelector<HTMLElement>('.unscheduled')!, { dataTransfer: dataTransfer() })
    expect(setSlot).toHaveBeenCalledExactlyOnceWith('offsite', 's1', null)
  })

  it('shows no "off the schedule" bar for a session that has no slot', async () => {
    const { container } = mount(makeState())
    await startDrag(container, 'On-call')
    expect(container.querySelector('.offbar')).toBeNull()
  })

  it('saves nothing when a session is dropped where it already is', async () => {
    const { container } = mount(makeState())
    await startDrag(container, 'Roadmap')
    await fireEvent.drop(slotZone(container, 0), { dataTransfer: dataTransfer() })
    expect(setSlot).not.toHaveBeenCalled()
    expect(container.querySelector('.board.dragging')).toBeNull()
  })

  it('ignores a drop when no session is being dragged', async () => {
    const { container } = mount(makeState())
    const target = slotZone(container, 1)
    await fireEvent.dragOver(target, { dataTransfer: dataTransfer() })
    expect(target.classList.contains('over')).toBe(false)
    await fireEvent.drop(target, { dataTransfer: dataTransfer() })
    expect(setSlot).not.toHaveBeenCalled()
  })

  it('does not stay in the dragging look when a drag ends at once', async () => {
    const { container } = mount(makeState())
    const entry = container.querySelector<HTMLElement>('.entry')!
    // dragstart and dragend in the same tick: the deferred "dragging" state
    // must not switch on after the drag is already over.
    const started = fireEvent.dragStart(entry, { dataTransfer: dataTransfer() })
    const ended = fireEvent.dragEnd(entry)
    await Promise.all([started, ended])
    await new Promise((r) => setTimeout(r, 5))
    expect(container.querySelector('.board.dragging')).toBeNull()
    expect(container.querySelector('.offbar')).toBeNull()
  })

  it('gives attendees a read-only schedule: nothing is draggable', async () => {
    const { container } = mount(makeState({ isOrganizer: false, phase: 'published' }))
    const entries = [...container.querySelectorAll<HTMLElement>('.entry')]
    expect(entries.length).toBe(1) // the unscheduled session is not shown
    expect(entries[0].getAttribute('draggable')).toBe('false')
    expect(container.querySelector('.grip')).toBeNull()
    expect(container.querySelector('select')).toBeNull()

    await fireEvent.dragStart(entries[0], { dataTransfer: dataTransfer() })
    await new Promise((r) => setTimeout(r, 5))
    expect(container.querySelector('.board.dragging')).toBeNull()
  })
})

const button = (container: Element, text: string) =>
  [...container.querySelectorAll<HTMLButtonElement>('.suggest button')].find((b) => b.textContent?.trim() === text)

describe('ScheduleBoard suggestion buttons', () => {
  it('places everything at once when nothing is placed yet', async () => {
    const start = makeState({ sessions: [session('s1', 'Roadmap', null), session('s2', 'On-call', null)] })
    suggest.mockResolvedValue({
      ...start,
      sessions: [session('s1', 'Roadmap', 'slot-a'), session('s2', 'On-call', 'slot-b')],
    })
    const { container } = mount(start)
    // Nothing sits in a slot, so there is nothing to keep: one button, no question.
    expect(button(container, 'Place the rest')).toBeUndefined()

    await fireEvent.click(button(container, 'Suggest schedule')!)
    expect(useConfirmDialog().state.value.open).toBe(false)
    expect(suggest).toHaveBeenCalledExactlyOnceWith('offsite', false)
    await vi.waitFor(() => expect(container.querySelector('.suggest-note')!.textContent).toBe('Done. No clashes.'))
    expect(slotZone(container, 1).textContent).toContain('On-call')
  })

  it('asks before it replaces a layout, and keeps it on a no', async () => {
    const start = makeState()
    suggest.mockResolvedValue(start)
    const { container } = mount(start)
    const dialog = useConfirmDialog()

    await fireEvent.click(button(container, 'Suggest schedule')!)
    expect(dialog.state.value.open).toBe(true)
    expect(dialog.state.value.message).toContain('The 1 placed session gets a new slot')
    dialog.cancel()
    await new Promise((r) => setTimeout(r, 5))
    expect(suggest).not.toHaveBeenCalled()

    await fireEvent.click(button(container, 'Suggest schedule')!)
    dialog.accept()
    await vi.waitFor(() => expect(suggest).toHaveBeenCalledExactlyOnceWith('offsite', false))
  })

  it('places only the rest, without a question, and explains clashes that stay', async () => {
    const start = makeState()
    const clash = { slotId: 'slot-a', person: { id: 'p', name: 'Pat', email: 'p@example.com' }, sessionIds: ['s1', 's2'] }
    suggest.mockResolvedValue({ ...start, conflicts: [clash] })
    const { container } = mount(start)

    await fireEvent.click(button(container, 'Place the rest')!)
    expect(useConfirmDialog().state.value.open).toBe(false)
    expect(suggest).toHaveBeenCalledExactlyOnceWith('offsite', true)
    await vi.waitFor(() => expect(container.querySelector('.suggest-note')).not.toBeNull())
    const note = container.querySelector('.suggest-note')!.textContent!
    expect(note).toContain('1 clash is left')
    expect(note).toContain('placed sessions stayed where they were')
  })

  it('says so when a full new layout still has clashes', async () => {
    const start = makeState({ sessions: [session('s1', 'Roadmap', null)] })
    const person = { id: 'p', name: 'Pat', email: 'p@example.com' }
    suggest.mockResolvedValue({
      ...start,
      conflicts: [
        { slotId: 'slot-a', person, sessionIds: ['s1', 's2'] },
        { slotId: 'slot-b', person, sessionIds: ['s3', 's4'] },
      ],
    })
    const { container } = mount(start)
    await fireEvent.click(button(container, 'Suggest schedule')!)
    await vi.waitFor(() => expect(container.querySelector('.suggest-note')).not.toBeNull())
    const note = container.querySelector('.suggest-note')!.textContent!
    expect(note).toContain('2 clashes are left')
    expect(note).toContain('One more time slot can help')
  })

  it('cannot suggest without time slots', () => {
    const { container } = mount(makeState({ slots: [] }))
    expect(button(container, 'Suggest schedule')!.disabled).toBe(true)
    expect(container.textContent).toContain('No time slots yet. Add them on the organizer desk.')
  })

  it('hides the buttons from attendees', () => {
    const { container } = mount(makeState({ isOrganizer: false, phase: 'published' }))
    expect(container.querySelector('.suggest')).toBeNull()
  })
})

describe('ScheduleBoard reading and the drop-down', () => {
  it('moves a session with the drop-down, the way without a mouse', async () => {
    const start = makeState()
    setSlot.mockResolvedValue(start)
    const { container } = mount(start)
    const select = slotZone(container, 0).querySelector('select')!
    expect(select.value).toBe('slot-a')
    expect([...select.options].map((o) => o.value)).toEqual(['', 'slot-a', 'slot-b'])

    await fireEvent.update(select, 'slot-b')
    expect(setSlot).toHaveBeenLastCalledWith('offsite', 's1', 'slot-b')
    await fireEvent.update(select, '')
    expect(setSlot).toHaveBeenLastCalledWith('offsite', 's1', null)
  })

  it('puts the drop-down back when the move is refused', async () => {
    setSlot.mockRejectedValue(new Error('unknown slot'))
    const { container } = mount(makeState())
    const select = slotZone(container, 0).querySelector('select')!
    await fireEvent.update(select, 'slot-b')
    await vi.waitFor(() => expect(select.value).toBe('slot-a'))
  })

  it('marks the draft, the free slots, and the sessions with a clash', () => {
    const state = makeState({
      conflicts: [{ slotId: 'slot-a', person: { id: 'p', name: 'Pat', email: 'p@example.com' }, sessionIds: ['s1', 'x'] }],
    })
    const { container } = mount(state)
    expect(container.querySelector('h2')!.textContent).toContain('draft')
    expect(slotZone(container, 0).querySelector('.tag.clash')!.textContent!.trim()).toBe('1 clash')
    expect(slotZone(container, 1).textContent).toContain('Free.')
    expect(container.querySelector('.unscheduled')!.textContent).toContain('On-call')
  })

  it('links every entry to its topic card', () => {
    const { container } = mount(makeState())
    const links = [...container.querySelectorAll<HTMLAnchorElement>('a.entry-title')].map((a) => a.getAttribute('href'))
    expect(links).toEqual(['#session-s1', '#session-s2'])
  })

  it('shows an attendee their own sessions, an overlap, and a filter', async () => {
    const mine = (id: string, title: string, slot: string): BreakoutSession => ({
      ...session(id, title, slot),
      myAttendance: 'yes',
      attendees: [{ id: 'me', name: 'Me', email: 'me@example.com' }],
    })
    const state = makeState({
      isOrganizer: false,
      phase: 'published',
      sessions: [mine('s1', 'Roadmap', 'slot-a'), mine('s2', 'On-call', 'slot-a'), session('s3', 'Pricing', 'slot-b')],
    })
    const { container } = mount(state)
    expect(container.querySelector('h2')!.textContent).toBe('Schedule')
    expect(container.querySelectorAll('.entry.mine').length).toBe(2)
    expect(slotZone(container, 0).querySelector('.overlap')!.textContent).toContain('You are in 2 sessions at this time.')
    expect(slotZone(container, 0).textContent).toContain('Who is in')

    await fireEvent.click(container.querySelector('.board-head input[type="checkbox"]')!)
    expect(container.querySelectorAll('.entry').length).toBe(2)
    expect(slotZone(container, 1).textContent).toContain('Nothing for you here.')
  })

  it('tells an attendee when their request still waits', () => {
    const waiting: BreakoutSession = { ...session('s1', 'Pricing', 'slot-a'), myAttendance: 'pending' }
    const { container } = mount(makeState({ isOrganizer: false, phase: 'published', sessions: [waiting] }))
    expect(container.querySelector('.tag.wait')!.textContent).toBe('Waiting for approval')
    // No "only my sessions" filter when the person is in nothing.
    expect(container.querySelector('.board-head input[type="checkbox"]')).toBeNull()
  })
})
