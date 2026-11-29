import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent } from '@testing-library/vue'
import { api, ApiError } from '../../api'
import SessionEditor from './SessionEditor.vue'
import { ADA, BEN, CAROL, byText, makeSession, makeState, makeUser, mountBreakouts } from '../../test/breakouts'
import type { BreakoutSession, User } from '../../types'

vi.mock('../../api', async (importOriginal) => {
  const real = await importOriginal<typeof import('../../api')>()
  return { ...real, api: { ...real.api, createBreakoutSession: vi.fn(), updateBreakoutSession: vi.fn() } }
})
const create = vi.mocked(api.createBreakoutSession)
const update = vi.mocked(api.updateBreakoutSession)

function mount(opts: { session?: BreakoutSession; user?: User | null } = {}) {
  const done = vi.fn()
  const state = makeState({ phase: 'proposals', canPropose: true })
  const view = mountBreakouts(
    SessionEditor,
    state,
    (s) => ({ people: s.people, session: opts.session, onDone: done }),
    { user: opts.user },
  )
  const submit = () => fireEvent.submit(view.container.querySelector('form')!)
  const chips = () => [...view.container.querySelectorAll('.chip span')].map((e) => e.textContent)
  return { ...view, done, state, submit, chips }
}

beforeEach(() => {
  create.mockReset()
  update.mockReset()
})

describe('SessionEditor', () => {
  it('starts a new topic with the signed-in person as the driver', () => {
    const { chips, container } = mount()
    expect(chips()).toEqual(['Ada Lovelace'])
    expect(container.querySelector<HTMLInputElement>('input[type="radio"]:checked')!.value).toBe('open')
    // Nothing is shown in red before the first save attempt.
    expect(container.querySelector('.error')).toBeNull()
  })

  it('starts with no driver when the signed-in person is not an attendee', () => {
    const { chips } = mount({ user: makeUser({ id: 'stranger' }) })
    expect(chips()).toEqual([])
  })

  it('asks for a topic and sends nothing', async () => {
    const { submit, container, done } = mount()
    await submit()
    expect(container.querySelector('.error')!.textContent).toBe('Give the session a topic.')
    expect(create).not.toHaveBeenCalled()
    expect(done).not.toHaveBeenCalled()
  })

  it('asks for a driver and sends nothing', async () => {
    const { submit, container } = mount({ user: makeUser({ id: 'stranger' }) })
    await fireEvent.update(container.querySelector('input[type="text"]')!, 'Topic')
    await submit()
    expect(container.querySelector('.error')!.textContent).toBe('Name at least one person who drives the session.')
    expect(create).not.toHaveBeenCalled()
  })

  it('proposes the topic and closes', async () => {
    const { submit, container, done, state } = mount()
    create.mockResolvedValue(state)
    await fireEvent.update(container.querySelector('input[type="text"]')!, 'Search quality')
    await fireEvent.update(container.querySelector('textarea')!, 'Bring a query.')
    await fireEvent.click(container.querySelector('input[type="radio"][value="approval"]')!)
    await submit()

    expect(create).toHaveBeenCalledExactlyOnceWith('offsite', {
      title: 'Search quality',
      description: 'Bring a query.',
      access: 'approval',
      driverIds: ['ada'],
      neededIds: [],
      suggestedIds: [],
    })
    await vi.waitFor(() => expect(done).toHaveBeenCalledOnce())
  })

  it('stays open and keeps the text when the save is refused', async () => {
    const { submit, container, done } = mount()
    create.mockRejectedValue(new ApiError(403, 'topics cannot be proposed right now'))
    const title = container.querySelector<HTMLInputElement>('input[type="text"]')!
    await fireEvent.update(title, 'Late idea')
    await submit()
    await vi.waitFor(() => expect(create).toHaveBeenCalledOnce())
    expect(done).not.toHaveBeenCalled()
    expect(title.value).toBe('Late idea')
  })

  it('opens an existing session with its values and saves it as an edit', async () => {
    const session = makeSession({
      id: 's9',
      title: 'Pricing',
      description: 'Old text',
      access: 'assigned',
      drivers: [BEN],
      needed: [CAROL],
      suggested: [ADA],
    })
    const { submit, container, done, chips, state } = mount({ session })
    update.mockResolvedValue(state)
    expect(container.querySelector<HTMLInputElement>('input[type="text"]')!.value).toBe('Pricing')
    expect(container.querySelector<HTMLInputElement>('input[type="radio"]:checked')!.value).toBe('assigned')
    // The proposer default is not applied to an existing session.
    expect(chips()).toEqual(['Ben Carter', 'Carol Dubois', 'Ada Lovelace'])
    expect(byText(container, 'button', 'Save')).toBeTruthy()

    await fireEvent.update(container.querySelector('input[type="text"]')!, 'Pricing 2027')
    await submit()
    expect(update).toHaveBeenCalledExactlyOnceWith('offsite', 's9', {
      title: 'Pricing 2027',
      description: 'Old text',
      access: 'assigned',
      driverIds: ['ben'],
      neededIds: ['carol'],
      suggestedIds: ['ada'],
    })
    expect(create).not.toHaveBeenCalled()
    await vi.waitFor(() => expect(done).toHaveBeenCalledOnce())
  })

  it('offers a person in one list only', async () => {
    // Ada drives; she must not be offered as "needed" or "probably interested".
    const { container } = mount()
    const pickers = container.querySelectorAll('.picker')
    await fireEvent.focus(pickers[1].querySelector('input')!)
    const offered = [...pickers[1].querySelectorAll('.option span')].map((e) => e.textContent)
    expect(offered).toEqual(['Ben Carter', 'Carol Dubois'])
  })

  it('closes without saving on Cancel', async () => {
    const { container, done } = mount()
    await fireEvent.click(byText(container, 'button', 'Cancel'))
    expect(done).toHaveBeenCalledOnce()
    expect(create).not.toHaveBeenCalled()
  })
})
