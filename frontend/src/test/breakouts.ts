// Shared builders for the breakout component tests.
import { defineComponent, h, type Component } from 'vue'
import { render } from '@testing-library/vue'
import { createTestingPinia } from '@pinia/testing'
import { vi } from 'vitest'
import { provideBreakouts, type BreakoutsCtx } from '../composables/useBreakouts'
import type { BreakoutPerson, BreakoutSession, BreakoutState, Event, PersonRef, User } from '../types'

export const ADA: PersonRef = { id: 'ada', name: 'Ada Lovelace', email: 'ada@example.com' }
export const BEN: PersonRef = { id: 'ben', name: 'Ben Carter', email: 'ben@example.com' }
export const CAROL: PersonRef = { id: 'carol', name: 'Carol Dubois', email: 'carol@example.com' }

export function makeSession(over: Partial<BreakoutSession> = {}): BreakoutSession {
  return {
    id: 's1',
    title: 'Roadmap',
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

export function makePerson(ref: PersonRef, over: Partial<BreakoutPerson> = {}): BreakoutPerson {
  return { ...ref, role: '', interest: '', decision: '', attendance: 'no', ...over }
}

// An attendee's view of an event in the interest step, unless overridden.
export function makeState(over: Partial<BreakoutState> = {}): BreakoutState {
  return {
    phase: 'interest',
    openProposals: true,
    isOrganizer: false,
    isPast: false,
    canPropose: false,
    organizers: [],
    people: [ADA, BEN, CAROL],
    slots: [],
    sessions: [],
    conflicts: [],
    ...over,
  }
}

export function makeEvent(over: Partial<Event> = {}): Event {
  return {
    id: 'e1',
    slug: 'offsite',
    name: 'Offsite',
    country: '',
    city: '',
    hotelName: '',
    hotelAddress: '',
    hotelLink: '',
    timezone: 'Europe/Paris',
    startDate: '2099-10-12',
    endDate: '2099-10-14',
    submissionDeadline: '2099-10-01T15:00:00Z',
    submissionDeadlineLocal: '2099-10-01T17:00',
    reminderDaysBefore: 3,
    weeklyReminders: false,
    reminderHour: 9,
    dailyActivityEmail: false,
    inviteOnly: false,
    imageUrl: '',
    isPast: false,
    days: [],
    createdAt: '',
    updatedAt: '',
    ...over,
  }
}

export function makeUser(over: Partial<User> = {}): User {
  return {
    id: 'ada',
    email: 'ada@example.com',
    firstName: 'Ada',
    lastName: 'Lovelace',
    name: 'Ada Lovelace',
    allergies: '',
    profileConfirmed: true,
    isAdmin: false,
    createdAt: '',
    ...over,
  }
}

// mountBreakouts renders a piece of the breakout page the way BreakoutsView
// does: under a parent that provides the shared context (slug "offsite"), with
// a Pinia store holding the signed-in user. `props` is rebuilt from the current
// state on every render, so a state returned by a (mocked) API call shows up in
// the component like in the real page.
export function mountBreakouts(
  component: Component,
  state: BreakoutState,
  props: (state: BreakoutState) => Record<string, unknown>,
  opts: { user?: User | null } = {},
) {
  let ctx!: BreakoutsCtx
  const Host = defineComponent({
    setup() {
      ctx = provideBreakouts('offsite')
      ctx.state.value = state
      ctx.loading.value = false
      return () => (ctx.state.value ? h(component, props(ctx.state.value)) : null)
    },
  })
  const user = opts.user === undefined ? makeUser() : opts.user
  const result = render(Host, {
    global: {
      plugins: [createTestingPinia({ createSpy: vi.fn, initialState: { auth: { user } } })],
    },
  })
  return { ...result, ctx }
}

// byText finds the first element of the given selector whose text contains
// `text`, and fails with a clear message when there is none.
export function byText<T extends HTMLElement = HTMLElement>(root: Element, selector: string, text: string): T {
  const el = [...root.querySelectorAll<T>(selector)].find((e) => e.textContent?.includes(text))
  if (!el) throw new Error(`no <${selector}> with text "${text}"`)
  return el
}

export function hasText(root: Element, selector: string, text: string): boolean {
  return [...root.querySelectorAll(selector)].some((e) => e.textContent?.includes(text))
}
