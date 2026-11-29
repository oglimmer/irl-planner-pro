/* eslint-disable vue/one-component-per-file -- small throwaway parent/child
   components are the subject of these tests (provide in one, inject in the other) */
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { render } from '@testing-library/vue'
import { api, ApiError } from '../api'
import { provideBreakouts, useBreakouts, type BreakoutsCtx } from './useBreakouts'
import { makeState } from '../test/breakouts'

vi.mock('../api', async (importOriginal) => {
  const real = await importOriginal<typeof import('../api')>()
  return { ...real, api: { ...real.api, getBreakouts: vi.fn() } }
})
const getBreakouts = vi.mocked(api.getBreakouts)

// Mounts a parent that provides the context and a child that reads it.
function setup() {
  let parent!: BreakoutsCtx
  let child!: BreakoutsCtx
  const Child = defineComponent({
    setup() {
      child = useBreakouts()
      return () => null
    },
  })
  render(
    defineComponent({
      setup() {
        parent = provideBreakouts('offsite')
        return () => h(Child)
      },
    }),
  )
  return { parent, child }
}

// Block body on purpose: a function returned from beforeEach is run by Vitest
// as a cleanup step, and mockReset() returns the mock itself.
beforeEach(() => {
  getBreakouts.mockReset()
})

describe('useBreakouts', () => {
  it('hands the same context to the children of the page', () => {
    const { parent, child } = setup()
    expect(child).toBe(parent)
    expect(child.slug).toBe('offsite')
  })

  it('throws a clear error outside of the breakout page', () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const Lonely = defineComponent({
      setup() {
        useBreakouts()
        return () => null
      },
    })
    expect(() => render(Lonely)).toThrow(/provideBreakouts/)
    warn.mockRestore()
  })

  it('loads the state and clears the loading flag', async () => {
    const state = makeState({ phase: 'review' })
    getBreakouts.mockResolvedValue(state)
    const { parent } = setup()
    expect(parent.loading.value).toBe(true)

    await parent.load()
    expect(getBreakouts).toHaveBeenCalledExactlyOnceWith('offsite')
    expect(parent.state.value).toEqual(state)
    expect(parent.loading.value).toBe(false)
    expect(parent.error.value).toBe('')
  })

  it('reports a failed load and leaves the state empty', async () => {
    getBreakouts.mockRejectedValue(new ApiError(404, 'event not found'))
    const { parent } = setup()
    await parent.load()
    expect(parent.state.value).toBeNull()
    expect(parent.error.value).toBe('event not found')
    expect(parent.loading.value).toBe(false)
  })

  it('replaces the state with the answer of a successful call', async () => {
    const { parent } = setup()
    parent.state.value = makeState({ phase: 'proposals' })
    const next = makeState({ phase: 'review' })
    let busyDuringCall = false

    const ok = await parent.run(async (slug) => {
      busyDuringCall = parent.busy.value
      expect(slug).toBe('offsite')
      return next
    })
    expect(ok).toBe(true)
    expect(busyDuringCall).toBe(true)
    expect(parent.busy.value).toBe(false)
    expect(parent.state.value?.phase).toBe('review')
  })

  it('keeps the old state and shows the message when a call fails', async () => {
    const { parent } = setup()
    const before = makeState({ phase: 'proposals' })
    parent.state.value = before

    const ok = await parent.run(() => Promise.reject(new ApiError(403, 'breakout organizers only')))
    expect(ok).toBe(false)
    expect(parent.state.value).toEqual(before)
    expect(parent.error.value).toBe('breakout organizers only')
    expect(parent.busy.value).toBe(false)

    // The next successful call clears the message again.
    await parent.run(async () => before)
    expect(parent.error.value).toBe('')
  })
})
