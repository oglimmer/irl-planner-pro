import { inject, provide, ref, type InjectionKey, type Ref } from 'vue'
import { api, errMsg } from '../api'
import type { BreakoutState } from '../types'

// BreakoutsCtx is the one shared handle on an event's breakout planning. The
// page (BreakoutsView) creates it with provideBreakouts(); the pieces of the
// page pick it up with useBreakouts(), so no state or callbacks are threaded
// through props.
export interface BreakoutsCtx {
  slug: string
  // null until the first load finished (or when it failed).
  state: Ref<BreakoutState | null>
  loading: Ref<boolean>
  // True while a change is being saved; used to disable the controls.
  busy: Ref<boolean>
  // '' when there is no error.
  error: Ref<string>
  load: () => Promise<void>
  // run performs one API call. Every breakout call answers with the fresh
  // state, which replaces the local copy. Resolves true on success.
  run: (call: (slug: string) => Promise<BreakoutState>) => Promise<boolean>
}

const KEY: InjectionKey<BreakoutsCtx> = Symbol('breakouts')

export function provideBreakouts(slug: string): BreakoutsCtx {
  const state = ref<BreakoutState | null>(null)
  const loading = ref(true)
  const busy = ref(false)
  const error = ref('')

  async function load() {
    loading.value = true
    error.value = ''
    try {
      state.value = await api.getBreakouts(slug)
    } catch (e) {
      error.value = errMsg(e)
    } finally {
      loading.value = false
    }
  }

  async function run(call: (slug: string) => Promise<BreakoutState>): Promise<boolean> {
    busy.value = true
    error.value = ''
    try {
      state.value = await call(slug)
      return true
    } catch (e) {
      error.value = errMsg(e)
      return false
    } finally {
      busy.value = false
    }
  }

  const ctx: BreakoutsCtx = { slug, state, loading, busy, error, load, run }
  provide(KEY, ctx)
  return ctx
}

export function useBreakouts(): BreakoutsCtx {
  const ctx = inject(KEY)
  if (!ctx) throw new Error('useBreakouts() needs provideBreakouts() in a parent component')
  return ctx
}
