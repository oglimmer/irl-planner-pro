import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent } from '@testing-library/vue'
import { api } from '../../api'
import OrganizerDesk from './OrganizerDesk.vue'
import { ADA, BEN, CAROL, byText, makeEvent, makeSession, makeState, makeUser, mountBreakouts } from '../../test/breakouts'
import type { BreakoutState, User } from '../../types'

vi.mock('../../api', async (importOriginal) => {
  const real = await importOriginal<typeof import('../../api')>()
  return {
    ...real,
    api: {
      ...real.api,
      saveBreakoutSettings: vi.fn(),
      saveBreakoutOrganizers: vi.fn(),
      createBreakoutSlot: vi.fn(),
      updateBreakoutSlot: vi.fn(),
      deleteBreakoutSlot: vi.fn(),
    },
  }
})
const saveSettings = vi.mocked(api.saveBreakoutSettings)
const saveOrganizers = vi.mocked(api.saveBreakoutOrganizers)
const createSlot = vi.mocked(api.createBreakoutSlot)
const updateSlot = vi.mocked(api.updateBreakoutSlot)
const deleteSlot = vi.mocked(api.deleteBreakoutSlot)

// The confirm dialog is answered by the test.
const confirm = vi.fn()
vi.mock('../../composables/useConfirm', () => ({ useConfirm: () => ({ confirm }) }))

const SLOT_A = { id: 'slot-a', date: '2099-10-13', startTime: '10:00', endTime: '11:00', label: 'Morning' }
const SLOT_B = { id: 'slot-b', date: '2099-10-13', startTime: '14:00', endTime: '15:00', label: '' }

function mount(state: Partial<BreakoutState> = {}, user: User = makeUser({ isAdmin: true })) {
  const full = makeState({ isOrganizer: true, phase: 'scheduling', ...state })
  const view = mountBreakouts(OrganizerDesk, full, (s) => ({ state: s, event: makeEvent() }), { user })
  return { ...view, state: full }
}

beforeEach(() => {
  for (const m of [saveSettings, saveOrganizers, createSlot, updateSlot, deleteSlot, confirm]) m.mockReset()
})

describe('OrganizerDesk — planning step', () => {
  it('marks the current step and moves to another one', async () => {
    const { container, state } = mount({ phase: 'review' })
    saveSettings.mockResolvedValue({ ...state, phase: 'interest' })
    expect(byText(container, '.phases button', '2 · Review topics').getAttribute('aria-pressed')).toBe('true')

    await fireEvent.click(byText(container, '.phases button', '3 · Collect interest'))
    expect(saveSettings).toHaveBeenCalledExactlyOnceWith('offsite', { phase: 'interest' })
    expect(confirm).not.toHaveBeenCalled()
    await vi.waitFor(() =>
      expect(byText(container, '.phases button', '3 · Collect interest').getAttribute('aria-pressed')).toBe('true'),
    )
  })

  it('does nothing when the current step is pressed again', async () => {
    const { container } = mount({ phase: 'review' })
    await fireEvent.click(byText(container, '.phases button', '2 · Review topics'))
    expect(saveSettings).not.toHaveBeenCalled()
  })

  it('asks before it publishes, and publishes on a yes', async () => {
    const { container, state } = mount()
    saveSettings.mockResolvedValue(state)
    confirm.mockResolvedValue(true)
    await fireEvent.click(byText(container, '.phases button', 'Published'))
    await vi.waitFor(() => expect(saveSettings).toHaveBeenCalledExactlyOnceWith('offsite', { phase: 'published' }))
    expect(confirm).toHaveBeenCalledOnce()
    expect(confirm.mock.calls[0][0]).toMatchObject({ title: 'Publish the schedule?', variant: 'default' })
    expect(confirm.mock.calls[0][0].message).not.toContain('clash')
  })

  it('does not publish on a no', async () => {
    const { container } = mount()
    confirm.mockResolvedValue(false)
    await fireEvent.click(byText(container, '.phases button', 'Published'))
    await vi.waitFor(() => expect(confirm).toHaveBeenCalledOnce())
    expect(saveSettings).not.toHaveBeenCalled()
  })

  it('warns about open clashes before it publishes', async () => {
    const { container } = mount({
      slots: [SLOT_A],
      conflicts: [
        { slotId: 'slot-a', person: ADA, sessionIds: ['s1', 's2'] },
        { slotId: 'slot-a', person: BEN, sessionIds: ['s1', 's2'] },
      ],
    })
    confirm.mockResolvedValue(false)
    await fireEvent.click(byText(container, '.phases button', 'Published'))
    await vi.waitFor(() => expect(confirm).toHaveBeenCalledOnce())
    expect(confirm.mock.calls[0][0]).toMatchObject({ variant: 'warning' })
    expect(confirm.mock.calls[0][0].message).toContain('2 people still have a clash')
  })

  it('switches who may propose topics', async () => {
    const { container, state } = mount({ openProposals: true })
    saveSettings.mockResolvedValue({ ...state, openProposals: false })
    const box = container.querySelector<HTMLInputElement>('.check input')!
    expect(box.checked).toBe(true)
    await fireEvent.click(box)
    expect(saveSettings).toHaveBeenCalledExactlyOnceWith('offsite', { openProposals: false })
  })
})

describe('OrganizerDesk — organizers', () => {
  it('lets an admin name and remove organizers', async () => {
    const { container, state } = mount({ organizers: [BEN] })
    saveOrganizers.mockResolvedValue(state)
    const picker = container.querySelectorAll('.block')[1]
    expect([...picker.querySelectorAll('.chip span')].map((e) => e.textContent)).toEqual(['Ben Carter'])

    await fireEvent.focus(picker.querySelector('input')!)
    await fireEvent.mouseDown(byText(picker, '.option', 'Carol Dubois'))
    expect(saveOrganizers).toHaveBeenLastCalledWith('offsite', ['ben', 'carol'])

    await fireEvent.click(picker.querySelector('[aria-label="Remove Ben Carter"]')!)
    expect(saveOrganizers).toHaveBeenLastCalledWith('offsite', [])
  })

  it('shows a named organizer who is not an admin the list, without the controls', () => {
    const { container } = mount({ organizers: [BEN, CAROL] }, makeUser({ id: 'ben', isAdmin: false }))
    const block = container.querySelectorAll('.block')[1]
    expect(block.querySelector('.named')!.textContent).toBe('Ben Carter, Carol Dubois')
    expect(block.querySelector('input')).toBeNull()
  })
})

describe('OrganizerDesk — time slots', () => {
  const addForm = (c: Element) => c.querySelector<HTMLFormElement>('form.slot-row.add')!
  const times = (root: Element) => [...root.querySelectorAll<HTMLInputElement>('input[type="time"]')]

  it('offers the days of the event and adds a slot', async () => {
    const { container, state } = mount()
    createSlot.mockResolvedValue(state)
    const form = addForm(container)
    const days = [...form.querySelectorAll('option')].map((o) => o.value)
    expect(days).toEqual(['2099-10-12', '2099-10-13', '2099-10-14'])

    await fireEvent.update(form.querySelector('select')!, '2099-10-13')
    await fireEvent.update(form.querySelector('input[type="text"]')!, 'Block A')
    await fireEvent.submit(form)
    expect(createSlot).toHaveBeenCalledExactlyOnceWith('offsite', {
      date: '2099-10-13',
      startTime: '10:00',
      endTime: '11:00',
      label: 'Block A',
    })
    // The form then offers the next window of the same length.
    await vi.waitFor(() => expect(times(form).map((i) => i.value)).toEqual(['11:00', '12:00']))
    expect(form.querySelector<HTMLInputElement>('input[type="text"]')!.value).toBe('')
  })

  it('refuses a slot that ends before it starts', async () => {
    const { container } = mount()
    const form = addForm(container)
    const [start, end] = times(form)
    await fireEvent.update(start, '15:00')
    await fireEvent.update(end, '14:00')
    await fireEvent.submit(form)
    expect(createSlot).not.toHaveBeenCalled()
    expect(container.querySelector('.error')!.textContent).toBe('The slot must end after it starts.')
  })

  it('saves a slot as soon as one of its fields changes', async () => {
    const { container, state } = mount({ slots: [SLOT_A, SLOT_B] })
    updateSlot.mockResolvedValue(state)
    const row = container.querySelectorAll('.slots .slot-row')[0]
    const [start, end] = times(row)
    expect([start.value, end.value]).toEqual(['10:00', '11:00'])

    await fireEvent.update(end, '11:30')
    await fireEvent.change(end)
    expect(updateSlot).toHaveBeenLastCalledWith('offsite', 'slot-a', {
      date: '2099-10-13',
      startTime: '10:00',
      endTime: '11:30',
      label: 'Morning',
    })
  })

  it('does not save a slot while a time is empty', async () => {
    const { container } = mount({ slots: [SLOT_A] })
    const [start] = times(container.querySelector('.slots .slot-row')!)
    await fireEvent.update(start, '')
    await fireEvent.change(start)
    expect(updateSlot).not.toHaveBeenCalled()
  })

  it('removes an empty slot at once', async () => {
    const { container, state } = mount({ slots: [SLOT_A] })
    deleteSlot.mockResolvedValue(state)
    await fireEvent.click(byText(container, '.slots button', 'Remove'))
    expect(confirm).not.toHaveBeenCalled()
    expect(deleteSlot).toHaveBeenCalledExactlyOnceWith('offsite', 'slot-a')
  })

  it('asks before it removes a slot that holds sessions', async () => {
    const { container, state } = mount({
      slots: [SLOT_A],
      sessions: [makeSession({ id: 's1', slotId: 'slot-a' }), makeSession({ id: 's2', slotId: 'slot-a' })],
    })
    deleteSlot.mockResolvedValue(state)

    confirm.mockResolvedValueOnce(false)
    await fireEvent.click(byText(container, '.slots button', 'Remove'))
    await vi.waitFor(() => expect(confirm).toHaveBeenCalledOnce())
    expect(confirm.mock.calls[0][0].message).toContain('2 sessions go back to "not scheduled"')
    expect(deleteSlot).not.toHaveBeenCalled()

    confirm.mockResolvedValueOnce(true)
    await fireEvent.click(byText(container, '.slots button', 'Remove'))
    await vi.waitFor(() => expect(deleteSlot).toHaveBeenCalledExactlyOnceWith('offsite', 'slot-a'))
  })
})

describe('OrganizerDesk — clashes', () => {
  it('hides the clash box until there are slots', () => {
    const { container } = mount({ slots: [] })
    expect(container.textContent).not.toContain('Clashes')
  })

  it('says so when nobody clashes', () => {
    const { container } = mount({ slots: [SLOT_A] })
    expect(container.querySelector('.ok')!.textContent).toContain('No clashes.')
  })

  it('names each person, the time and the sessions', () => {
    const { container } = mount({
      slots: [SLOT_A],
      sessions: [makeSession({ id: 's1', title: 'Roadmap' }), makeSession({ id: 's2', title: 'On-call' })],
      conflicts: [{ slotId: 'slot-a', person: ADA, sessionIds: ['s1', 's2'] }],
    })
    const line = container.querySelector('.clashes li')!.textContent!.replace(/\s+/g, ' ').trim()
    expect(line).toMatch(/^Ada Lovelace must be in 2 sessions at .*10:00–11:00 · Morning: Roadmap \/ On-call$/)
  })
})
