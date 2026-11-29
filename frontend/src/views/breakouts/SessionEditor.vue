<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { api } from '../../api'
import { useAuthStore } from '../../stores/auth'
import { useBreakouts } from '../../composables/useBreakouts'
import { ACCESS_HELP, ACCESS_LABELS } from '../../lib/breakouts'
import PeoplePicker from '../../components/PeoplePicker.vue'
import type { BreakoutAccess, BreakoutSession, BreakoutSessionInput, PersonRef } from '../../types'

// The form for one session topic: used to propose a new one (no `session`) and
// to edit an existing one. Emits `done` after a successful save or on cancel.
const props = defineProps<{
  session?: BreakoutSession
  people: PersonRef[]
}>()
const emit = defineEmits<{ done: [] }>()

const bo = useBreakouts()
const auth = useAuthStore()

const ACCESS_ORDER: BreakoutAccess[] = ['open', 'approval', 'assigned']
const ids = (list: PersonRef[]) => list.map((p) => p.id)

// A new topic starts with its proposer as the driver — the common case.
function defaultDrivers(): string[] {
  const me = auth.user?.id
  return me && props.people.some((p) => p.id === me) ? [me] : []
}

const form = reactive<BreakoutSessionInput>({
  title: props.session?.title ?? '',
  description: props.session?.description ?? '',
  access: props.session?.access ?? 'open',
  driverIds: props.session ? ids(props.session.drivers) : defaultDrivers(),
  neededIds: props.session ? ids(props.session.needed) : [],
  suggestedIds: props.session ? ids(props.session.suggested) : [],
})

// Shown only after a save attempt, so an untouched form does not open in red.
const tried = ref(false)
const problem = computed(() => {
  if (!form.title.trim()) return 'Give the session a topic.'
  if (!form.driverIds.length) return 'Name at least one person who drives the session.'
  return ''
})

async function save() {
  tried.value = true
  if (problem.value) return
  const session = props.session
  const ok = await bo.run((slug) =>
    session ? api.updateBreakoutSession(slug, session.id, form) : api.createBreakoutSession(slug, form),
  )
  if (ok) emit('done')
}
</script>

<template>
  <form class="editor" novalidate @submit.prevent="save">
    <label class="row">
      <span class="q">Topic</span>
      <input v-model="form.title" type="text" maxlength="200" placeholder="What is the session about?">
    </label>

    <label class="row">
      <span class="q">Details <small>optional</small></span>
      <textarea v-model="form.description" rows="3" maxlength="4000" placeholder="Goal, format, what people should bring…" />
    </label>

    <fieldset class="row access">
      <legend class="q">Who can join?</legend>
      <label v-for="a in ACCESS_ORDER" :key="a" class="choice">
        <input v-model="form.access" type="radio" :value="a">
        <span><strong>{{ ACCESS_LABELS[a] }}</strong> — {{ ACCESS_HELP[a] }}</span>
      </label>
    </fieldset>

    <div class="row">
      <span class="q">Driven by</span>
      <PeoplePicker
        v-model="form.driverIds"
        :people="people"
        :exclude="[...form.neededIds, ...form.suggestedIds]"
        placeholder="Who runs the session?"
      />
    </div>

    <div class="row">
      <span class="q">People needed <small>optional</small></span>
      <PeoplePicker
        v-model="form.neededIds"
        :people="people"
        :exclude="[...form.driverIds, ...form.suggestedIds]"
        placeholder="Who must be in the room?"
      />
    </div>

    <div class="row">
      <span class="q">Probably interested <small>optional</small></span>
      <PeoplePicker
        v-model="form.suggestedIds"
        :people="people"
        :exclude="[...form.driverIds, ...form.neededIds]"
        placeholder="Who may want to join?"
      />
    </div>

    <p v-if="tried && problem" class="error">{{ problem }}</p>

    <div class="buttons">
      <button type="submit" :disabled="bo.busy.value">{{ session ? 'Save' : 'Propose topic' }}</button>
      <button type="button" class="secondary" :disabled="bo.busy.value" @click="emit('done')">Cancel</button>
    </div>
  </form>
</template>

<style scoped>
.editor {
  display: flex;
  flex-direction: column;
  gap: 18px;
  padding: 22px 24px;
  border: 1px solid var(--border);
  border-left: 3px solid var(--accent);
  background: var(--panel);
}
.row {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin: 0;
  padding: 0;
  border: 0;
  min-width: 0;
}
.q {
  font-family: var(--mono);
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.2em;
  text-transform: uppercase;
  color: var(--text-soft);
  padding: 0;
}
.q small {
  margin-left: 6px;
  font-weight: 400;
  letter-spacing: 0.08em;
  color: var(--muted);
}
.access {
  gap: 8px;
}
/* A legend is not a flex item, so the row gap does not reach it. */
.access legend {
  margin-bottom: 8px;
}
.choice {
  display: flex;
  align-items: baseline;
  gap: 10px;
  font-size: 13.5px;
  color: var(--text-soft);
  cursor: pointer;
}
.choice strong {
  color: var(--text);
  font-weight: 600;
}
.buttons {
  display: flex;
  gap: 10px;
}
.error {
  margin: 0;
}
</style>
