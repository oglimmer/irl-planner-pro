<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../../api'
import { useAuthStore } from '../../stores/auth'
import { useBreakouts } from '../../composables/useBreakouts'
import { useConfirm } from '../../composables/useConfirm'
import { PHASE_OPTIONS, names, slotLabel } from '../../lib/breakouts'
import { eventDayRange, formatDate } from '../../lib/datetime'
import PeoplePicker from '../../components/PeoplePicker.vue'
import type { BreakoutPhase, BreakoutSlotInput, BreakoutState, Event } from '../../types'

// The organizers' controls: the planning phase, who may propose, who the
// organizers are, the time slots, and the clashes still to solve.
const props = defineProps<{
  state: BreakoutState
  event: Event
}>()

const bo = useBreakouts()
const auth = useAuthStore()
const { confirm } = useConfirm()

// --- phase -----------------------------------------------------------------

async function setPhase(phase: BreakoutPhase) {
  if (phase === props.state.phase) return
  if (phase === 'published') {
    const clashes = props.state.conflicts.length
    const ok = await confirm({
      title: 'Publish the schedule?',
      message:
        (clashes ? `${clashes} ${clashes === 1 ? 'person still has' : 'people still have'} a clash. ` : '') +
        'Everybody will see the time slots and who is in each session. You can still change things after.',
      confirmLabel: 'Publish',
      variant: clashes ? 'warning' : 'default',
    })
    if (!ok) return
  }
  void bo.run((slug) => api.saveBreakoutSettings(slug, { phase }))
}

function setOpenProposals(ev: globalThis.Event) {
  const openProposals = (ev.target as HTMLInputElement).checked
  void bo.run((slug) => api.saveBreakoutSettings(slug, { openProposals }))
}

// --- organizers ------------------------------------------------------------

const organizerIds = computed(() => props.state.organizers.map((p) => p.id))
function saveOrganizers(ids: string[]) {
  void bo.run((slug) => api.saveBreakoutOrganizers(slug, ids))
}

// --- slots -----------------------------------------------------------------

const days = computed(() => eventDayRange(props.event.startDate, props.event.endDate))

// Each existing slot is edited through a local draft row; a change in any of
// its fields saves that row at once. Drafts are rebuilt whenever the server
// state changes, so they never drift from what is stored.
const drafts = reactive<Record<string, BreakoutSlotInput>>({})
watch(
  () => props.state.slots,
  (slots) => {
    for (const id of Object.keys(drafts)) delete drafts[id]
    for (const s of slots) {
      drafts[s.id] = { date: s.date, startTime: s.startTime, endTime: s.endTime, label: s.label }
    }
  },
  { immediate: true },
)

function saveSlot(id: string) {
  const d = drafts[id]
  // An incomplete time (the field was cleared) is not saved; the row keeps
  // its stored value until both times are set again.
  if (!d || !d.startTime || !d.endTime) return
  void bo.run((slug) => api.updateBreakoutSlot(slug, id, { ...d }))
}

async function removeSlot(id: string) {
  const slot = props.state.slots.find((s) => s.id === id)
  if (!slot) return
  const placed = props.state.sessions.filter((s) => s.slotId === id).length
  if (placed) {
    const ok = await confirm({
      title: 'Remove this slot?',
      message: `${placed} ${placed === 1 ? 'session goes' : 'sessions go'} back to "not scheduled". No session is deleted.`,
      confirmLabel: 'Remove slot',
      danger: true,
    })
    if (!ok) return
  }
  void bo.run((slug) => api.deleteBreakoutSlot(slug, id))
}

const fresh = reactive<BreakoutSlotInput>({ date: '', startTime: '10:00', endTime: '11:00', label: '' })
const freshProblem = ref('')
watch(
  days,
  (d) => {
    if (!d.includes(fresh.date)) fresh.date = d[0] ?? ''
  },
  { immediate: true },
)

async function addSlot() {
  freshProblem.value = ''
  if (!fresh.date || !fresh.startTime || !fresh.endTime) {
    freshProblem.value = 'Set a day, a start time and an end time.'
    return
  }
  if (fresh.endTime <= fresh.startTime) {
    freshProblem.value = 'The slot must end after it starts.'
    return
  }
  const ok = await bo.run((slug) => api.createBreakoutSlot(slug, { ...fresh }))
  if (ok) {
    // Offer the next window of the same length right after this one.
    const [sh, sm] = fresh.startTime.split(':').map(Number)
    const [eh, em] = fresh.endTime.split(':').map(Number)
    const next = eh * 60 + em + (eh * 60 + em - (sh * 60 + sm))
    fresh.startTime = fresh.endTime
    fresh.endTime = next < 24 * 60 ? `${String(Math.floor(next / 60)).padStart(2, '0')}:${String(next % 60).padStart(2, '0')}` : '23:59'
    fresh.label = ''
  }
}

// --- clashes ---------------------------------------------------------------

const clashes = computed(() =>
  props.state.conflicts.map((c) => {
    const slot = props.state.slots.find((s) => s.id === c.slotId)
    const titles = c.sessionIds
      .map((id) => props.state.sessions.find((s) => s.id === id)?.title)
      .filter((t): t is string => !!t)
    return { key: `${c.slotId}:${c.person.id}`, who: c.person.name, when: slot ? slotLabel(slot) : '', titles }
  }),
)
</script>

<template>
  <section class="desk" aria-label="Organizer desk">
    <p class="eyebrow">Organizer desk</p>

    <div class="block">
      <h3>Planning step</h3>
      <div class="phases" role="group" aria-label="Planning step">
        <button
          v-for="opt in PHASE_OPTIONS"
          :key="opt.phase"
          type="button"
          class="secondary"
          :class="{ active: state.phase === opt.phase }"
          :aria-pressed="state.phase === opt.phase"
          :disabled="bo.busy.value"
          @click="setPhase(opt.phase)"
        >
          {{ opt.label }}
        </button>
      </div>
      <label class="check">
        <input type="checkbox" :checked="state.openProposals" :disabled="bo.busy.value" @change="setOpenProposals">
        <span>Everybody may propose topics in step 1. Switch off and only organizers add topics.</span>
      </label>
    </div>

    <div class="block">
      <h3>Organizers</h3>
      <p class="muted">Admins are always organizers. Name more people for this event here.</p>
      <PeoplePicker
        v-if="auth.user?.isAdmin"
        :model-value="organizerIds"
        :people="state.people"
        :disabled="bo.busy.value"
        placeholder="Add an organizer…"
        @update:model-value="saveOrganizers"
      />
      <p v-else class="named">{{ names(state.organizers) || 'Nobody named yet.' }}</p>
    </div>

    <div class="block">
      <h3>Time slots</h3>
      <p class="muted">Times are local time at the event ({{ event.timezone }}). Rooms are not planned here.</p>
      <ul v-if="state.slots.length" class="slots">
        <li v-for="slot in state.slots" :key="slot.id" class="slot-row">
          <select v-model="drafts[slot.id].date" :aria-label="`Day of slot ${slotLabel(slot)}`" :disabled="bo.busy.value" @change="saveSlot(slot.id)">
            <option v-for="d in days" :key="d" :value="d">{{ formatDate(d) }}</option>
          </select>
          <input v-model="drafts[slot.id].startTime" type="time" aria-label="Start" :disabled="bo.busy.value" @change="saveSlot(slot.id)">
          <input v-model="drafts[slot.id].endTime" type="time" aria-label="End" :disabled="bo.busy.value" @change="saveSlot(slot.id)">
          <input v-model="drafts[slot.id].label" type="text" maxlength="100" placeholder="Label (optional)" aria-label="Label" :disabled="bo.busy.value" @change="saveSlot(slot.id)">
          <button type="button" class="danger mini" :disabled="bo.busy.value" @click="removeSlot(slot.id)">Remove</button>
        </li>
      </ul>
      <form class="slot-row add" @submit.prevent="addSlot">
        <select v-model="fresh.date" aria-label="Day of the new slot">
          <option v-for="d in days" :key="d" :value="d">{{ formatDate(d) }}</option>
        </select>
        <input v-model="fresh.startTime" type="time" aria-label="Start of the new slot">
        <input v-model="fresh.endTime" type="time" aria-label="End of the new slot">
        <input v-model="fresh.label" type="text" maxlength="100" placeholder="Label (optional)" aria-label="Label of the new slot">
        <button type="submit" class="mini" :disabled="bo.busy.value">Add slot</button>
      </form>
      <p v-if="freshProblem" class="error">{{ freshProblem }}</p>
    </div>

    <div v-if="state.slots.length" class="block">
      <h3>Clashes</h3>
      <p v-if="!clashes.length" class="ok">No clashes. Nobody must be in two sessions at the same time.</p>
      <ul v-else class="clashes">
        <li v-for="c in clashes" :key="c.key">
          <strong>{{ c.who }}</strong> must be in {{ c.titles.length }} sessions at {{ c.when }}:
          {{ c.titles.join(' / ') }}
        </li>
      </ul>
    </div>
  </section>
</template>

<style scoped>
.desk {
  display: flex;
  flex-direction: column;
  gap: 22px;
  padding: 24px 26px 26px;
  margin-bottom: 36px;
  border: 1px solid var(--border);
  border-top: 3px solid var(--text);
  background: var(--panel-2);
}
.eyebrow {
  margin: 0;
  font-family: var(--mono);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.24em;
  text-transform: uppercase;
  color: var(--accent-2);
}
.block h3 {
  margin: 0 0 10px;
}
.block .muted {
  margin: 0 0 10px;
}
.phases {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.phases button.active {
  background: var(--text);
  color: var(--bg);
  border-color: var(--text);
}
.check {
  display: flex;
  align-items: baseline;
  gap: 10px;
  margin-top: 14px;
  font-size: 13.5px;
  color: var(--text-soft);
  cursor: pointer;
}
.named {
  margin: 0;
  font-size: 13.5px;
}
.slots {
  margin: 0 0 6px;
  padding: 0;
  list-style: none;
}
.slot-row {
  display: grid;
  grid-template-columns: minmax(150px, 1.2fr) 108px 108px minmax(120px, 1.4fr) auto;
  align-items: end;
  gap: 14px;
  padding: 6px 0;
}
.slot-row.add {
  padding-top: 12px;
  border-top: 1px dashed var(--border);
}
button.mini {
  padding: 7px 12px;
  font-size: 10px;
  letter-spacing: 0.16em;
  white-space: nowrap;
}
.ok {
  margin: 0;
  font-size: 13.5px;
  color: var(--success);
}
.clashes {
  margin: 0;
  padding: 0;
  list-style: none;
}
.clashes li {
  padding: 9px 12px;
  margin-bottom: 6px;
  border-left: 2px solid var(--rust);
  background: rgb(var(--rust-rgb) / 0.08);
  font-size: 13.5px;
  color: var(--text);
}
.error {
  margin: 8px 0 0;
}

@media (max-width: 720px) {
  .desk {
    padding: 20px 18px;
  }
  .slot-row {
    grid-template-columns: 1fr 1fr;
  }
  .slot-row select,
  .slot-row input[type='text'] {
    grid-column: 1 / -1;
  }
}
</style>
