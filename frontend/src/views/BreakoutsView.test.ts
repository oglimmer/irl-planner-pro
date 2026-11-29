import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { fireEvent, render } from '@testing-library/vue'
import { createTestingPinia } from '@pinia/testing'
import { api, ApiError } from '../api'
import BreakoutsView from './BreakoutsView.vue'
import { makeEvent, makeSession, makeState, makeUser } from '../test/breakouts'
import type { BreakoutState } from '../types'

vi.mock('../api', async (importOriginal) => {
  const real = await importOriginal<typeof import('../api')>()
  return { ...real, api: { ...real.api, getBreakouts: vi.fn(), getEventBySlug: vi.fn() } }
})
const getBreakouts = vi.mocked(api.getBreakouts)
const getEvent = vi.mocked(api.getEventBySlug)

// RouterLink without a router: a plain link to the same place.
const RouterLink = defineComponent({
  props: { to: { type: String, required: true } },
  setup(props, { slots }) {
    return () => h('a', { href: props.to }, slots.default?.())
  },
})

async function mount(state: Partial<BreakoutState>) {
  getBreakouts.mockResolvedValue(makeState(state))
  const view = render(BreakoutsView, {
    props: { slug: 'offsite' },
    global: {
      stubs: { RouterLink },
      plugins: [createTestingPinia({ createSpy: vi.fn, initialState: { auth: { user: makeUser({ isAdmin: true }) } } })],
    },
  })
  await vi.waitFor(() => expect(view.container.querySelector('.steps')).not.toBeNull())
  const headings = (tag: string) => [...view.container.querySelectorAll(tag)].map((e) => e.textContent?.trim())
  return { ...view, headings }
}

beforeEach(() => {
  getBreakouts.mockReset()
  getEvent.mockReset()
  getEvent.mockResolvedValue(makeEvent({ name: 'IRL Lisbon' }))
})

describe('BreakoutsView', () => {
  it('loads the event and its planning by slug', async () => {
    const { container } = await mount({})
    expect(getBreakouts).toHaveBeenCalledExactlyOnceWith('offsite')
    expect(getEvent).toHaveBeenCalledExactlyOnceWith('offsite')
    await vi.waitFor(() => expect(container.querySelector('.back')!.textContent).toContain('IRL Lisbon'))
    expect(container.querySelector('.back')!.getAttribute('href')).toBe('/events/offsite')
  })

  it('marks the current planning step', async () => {
    const { container } = await mount({ phase: 'interest' })
    const steps = [...container.querySelectorAll('.steps li')]
    expect(steps.map((li) => li.getAttribute('aria-current'))).toEqual([null, null, 'step', null])
    expect(steps.map((li) => li.classList.contains('done'))).toEqual([true, true, false, false])
    expect(container.querySelector('.standfirst')!.textContent).toBe('Tell us how much you want to be in each session.')
  })

  it('shows an attendee nothing but a note while planning is off', async () => {
    const { container, headings } = await mount({ phase: 'off' })
    expect(container.querySelector('.standfirst')!.textContent).toBe('Breakout planning has not started yet.')
    expect(headings('h2')).toEqual([])
    expect(container.querySelector('.desk')).toBeNull()
  })

  it('lets an attendee propose a topic in the topics step', async () => {
    const { container, headings } = await mount({ phase: 'proposals', canPropose: true })
    expect(headings('h2')).toEqual(['Topics'])
    expect(container.textContent).toContain('No topics yet. Be the first to propose one.')

    const propose = [...container.querySelectorAll('button')].find((b) => b.textContent?.trim() === 'Propose a topic')!
    await fireEvent.click(propose)
    expect(container.querySelector('form.editor')).not.toBeNull()
    // The button gives way to the form, so the form cannot be opened twice.
    expect([...container.querySelectorAll('button')].some((b) => b.textContent?.trim() === 'Propose a topic')).toBe(false)
  })

  it('offers no propose button when the attendee may not propose', async () => {
    const { container } = await mount({ phase: 'review', canPropose: false })
    expect([...container.querySelectorAll('.list-head button')]).toEqual([])
    expect(container.textContent).toContain('No topics yet.')
    expect(container.textContent).not.toContain('Be the first')
  })

  it('lists the sessions without a group title when there is one group', async () => {
    const { container, headings } = await mount({
      sessions: [makeSession({ id: 'a', title: 'Roadmap' }), makeSession({ id: 'b', title: 'On-call' })],
    })
    expect([...container.querySelectorAll('.session .title')].map((e) => e.textContent)).toEqual(['Roadmap', 'On-call'])
    expect(headings('.group > h3')).toEqual([])
  })

  it('hides the schedule from attendees until it is published', async () => {
    const slots = [{ id: 'slot-a', date: '2099-10-13', startTime: '10:00', endTime: '11:00', label: '' }]
    const draft = await mount({ phase: 'scheduling' })
    expect(draft.container.querySelector('.board')).toBeNull()
    draft.unmount()

    const published = await mount({ phase: 'published', slots })
    expect(published.container.querySelector('.board')).not.toBeNull()
    expect(published.container.querySelector('.standfirst')!.textContent).toBe('The schedule is final. Here is where you go.')
  })

  it('gives an organizer the desk, the review queue first, and the draft schedule', async () => {
    const { container, headings } = await mount({
      phase: 'scheduling',
      isOrganizer: true,
      canPropose: true,
      sessions: [
        makeSession({ id: 'a', title: 'Roadmap' }),
        makeSession({ id: 'b', title: 'Idea', status: 'proposed' }),
        makeSession({ id: 'c', title: 'Tabs', status: 'rejected' }),
      ],
    })
    await vi.waitFor(() => expect(container.querySelector('.desk')).not.toBeNull()) // needs the event too
    expect(container.querySelector('.board')).not.toBeNull()
    expect(headings('.group > h3')).toEqual(['Waiting for review (1)', 'Sessions (1)', 'Not accepted (1)'])
    expect([...container.querySelectorAll('.list-head button')].map((b) => b.textContent?.trim())).toEqual(['Add a session'])
  })

  it('shows an organizer the schedule early only once there is a slot', async () => {
    const none = await mount({ phase: 'proposals', isOrganizer: true })
    expect(none.container.querySelector('.board')).toBeNull()
    none.unmount()

    const some = await mount({
      phase: 'proposals',
      isOrganizer: true,
      slots: [{ id: 'slot-a', date: '2099-10-13', startTime: '10:00', endTime: '11:00', label: '' }],
    })
    expect(some.container.querySelector('.board')).not.toBeNull()
  })

  it('lets an organizer work while planning is off', async () => {
    const { headings, container } = await mount({ phase: 'off', isOrganizer: true, canPropose: true })
    expect(headings('h2')).toEqual(['Topics'])
    expect(container.querySelector('.standfirst')!.textContent).toContain('Planning is off.')
  })

  it('shows the reason when the planning cannot be loaded', async () => {
    getBreakouts.mockRejectedValue(new ApiError(404, 'event not found'))
    const { container } = render(BreakoutsView, {
      props: { slug: 'nope' },
      global: { stubs: { RouterLink }, plugins: [createTestingPinia({ createSpy: vi.fn })] },
    })
    await vi.waitFor(() => expect(container.querySelector('.error')).not.toBeNull())
    expect(container.querySelector('.error')!.textContent).toBe('event not found')
    expect(container.querySelector('.steps')).toBeNull()
  })
})
