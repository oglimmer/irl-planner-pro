<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, errMsg } from '../api'
import { provideBreakouts } from '../composables/useBreakouts'
import { PHASE_STEPS, phaseHint, phaseStep } from '../lib/breakouts'
import { formatDateRange } from '../lib/datetime'
import OrganizerDesk from './breakouts/OrganizerDesk.vue'
import ScheduleBoard from './breakouts/ScheduleBoard.vue'
import SessionCard from './breakouts/SessionCard.vue'
import SessionEditor from './breakouts/SessionEditor.vue'
import type { BreakoutSession, Event } from '../types'

// Breakout-session planning for one event: topics → review → interest →
// schedule. One page for everybody; the backend decides what the caller may
// see and do, and organizers get their desk on top.
const props = defineProps<{ slug: string }>()

const bo = provideBreakouts(props.slug)
const state = bo.state

const event = ref<Event | null>(null)
const eventError = ref('')
const proposing = ref(false)

onMounted(async () => {
  void bo.load()
  try {
    event.value = await api.getEventBySlug(props.slug)
  } catch (e) {
    eventError.value = errMsg(e)
  }
})

const step = computed(() => (state.value ? phaseStep(state.value.phase) : -1))

// Attendees read the schedule once it is published. Organizers work on it as
// soon as the scheduling step starts (or earlier, once they add a slot).
const showSchedule = computed(() => {
  const s = state.value
  if (!s) return false
  if (s.phase === 'published') return true
  return s.isOrganizer && (s.phase === 'scheduling' || s.slots.length > 0)
})

// Topic groups, in the order a reader needs them. Attendees mostly see one
// group; organizers get the review queue first.
const groups = computed(() => {
  const all = state.value?.sessions ?? []
  const pick = (status: BreakoutSession['status']) => all.filter((x) => x.status === status)
  return [
    { key: 'proposed', title: 'Waiting for review', sessions: pick('proposed') },
    { key: 'approved', title: 'Sessions', sessions: pick('approved') },
    { key: 'rejected', title: 'Not accepted', sessions: pick('rejected') },
  ].filter((g) => g.sessions.length)
})

const nothingYet = computed(() => !!state.value && !state.value.sessions.length)
</script>

<template>
  <section class="breakouts">
    <header class="masthead">
      <RouterLink :to="`/events/${slug}`" class="back">← {{ event?.name ?? 'Back to the event' }}</RouterLink>
      <h1>Breakout <em>sessions</em></h1>
      <p v-if="event" class="dateline">
        {{ event.name }} · {{ formatDateRange(event.startDate, event.endDate) }}
      </p>

      <template v-if="state">
        <ol class="steps" aria-label="Planning steps">
          <li
            v-for="(s, i) in PHASE_STEPS"
            :key="s.phase"
            :class="{ done: i < step, now: i === step }"
            :aria-current="i === step ? 'step' : undefined"
          >
            <span class="num">{{ i + 1 }}</span>
            <span class="name">{{ s.label }}</span>
          </li>
        </ol>
        <p class="standfirst">{{ phaseHint(state) }}</p>
      </template>
    </header>

    <p v-if="bo.loading.value && !state" class="muted">Loading…</p>
    <p v-if="bo.error.value || eventError" class="error" role="alert">{{ bo.error.value || eventError }}</p>

    <template v-if="state">
      <OrganizerDesk v-if="state.isOrganizer && event" :state="state" :event="event" />

      <ScheduleBoard v-if="showSchedule" :state="state" />

      <template v-if="state.phase !== 'off' || state.isOrganizer">
        <div class="list-head">
          <h2>Topics</h2>
          <button v-if="state.canPropose && !proposing" type="button" @click="proposing = true">
            {{ state.isOrganizer ? 'Add a session' : 'Propose a topic' }}
          </button>
        </div>

        <SessionEditor v-if="proposing" class="new" :people="state.people" @done="proposing = false" />

        <p v-if="nothingYet && !proposing" class="muted">
          No topics yet.{{ state.canPropose ? ' Be the first to propose one.' : '' }}
        </p>

        <div v-for="g in groups" :key="g.key" class="group">
          <h3 v-if="groups.length > 1 || g.key !== 'approved'">{{ g.title }} ({{ g.sessions.length }})</h3>
          <div class="cards">
            <SessionCard v-for="s in g.sessions" :key="s.id" :session="s" :state="state" />
          </div>
        </div>
      </template>
    </template>
  </section>
</template>

<style scoped>
.breakouts {
  display: flex;
  flex-direction: column;
}
.masthead {
  margin-bottom: 32px;
}
.back {
  font-family: var(--mono);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.18em;
  text-transform: uppercase;
  color: var(--muted);
  text-decoration: none;
}
.back:hover {
  color: var(--accent-2);
}
.masthead h1 {
  margin: 14px 0 0;
}
.masthead h1 em {
  font-style: italic;
  color: var(--accent-2);
}
.dateline {
  margin: 10px 0 0;
  font-family: var(--mono);
  font-size: 12px;
  letter-spacing: 0.06em;
  color: var(--text-soft);
}

/* The four planning steps as a quiet progress strip. */
.steps {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 0;
  margin: 26px 0 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--border);
  background: var(--panel);
}
.steps li {
  display: flex;
  align-items: baseline;
  gap: 10px;
  padding: 12px 16px;
  border-right: 1px solid var(--border-soft);
  border-top: 3px solid transparent;
  color: var(--muted);
  min-width: 0;
}
.steps li:last-child {
  border-right: 0;
}
.steps li.done {
  color: var(--text-soft);
  border-top-color: var(--border);
}
.steps li.now {
  color: var(--text);
  border-top-color: var(--accent);
  background: rgb(var(--accent-rgb) / 0.08);
}
.num {
  font-family: var(--serif);
  font-style: italic;
  font-size: 20px;
  line-height: 1;
}
.name {
  font-family: var(--mono);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.18em;
  text-transform: uppercase;
  overflow: hidden;
  text-overflow: ellipsis;
}
.standfirst {
  margin: 16px 0 0;
  max-width: 60ch;
  font-size: 15px;
  line-height: 1.6;
  color: var(--text-soft);
}

.list-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 20px;
  margin-bottom: 14px;
}
.list-head h2 {
  margin: 0;
}
.new {
  margin-bottom: 22px;
}
.group h3 {
  margin: 20px 0 12px;
}
.cards {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

@media (max-width: 560px) {
  .steps li {
    flex-direction: column;
    gap: 4px;
    padding: 10px;
  }
  .name {
    font-size: 9.5px;
    letter-spacing: 0.1em;
  }
}
</style>
