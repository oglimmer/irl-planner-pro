<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import { useBreakouts } from '../../composables/useBreakouts'
import { useConfirm } from '../../composables/useConfirm'
import { buildSchedule, names, sessionAnchor, slotShort, slotTime } from '../../lib/breakouts'
import { formatDate } from '../../lib/datetime'
import type { BreakoutSession, BreakoutState } from '../../types'

// The schedule: sessions by day and time slot. Attendees read it once it is
// published; organizers also place each session in a slot here.
const props = defineProps<{ state: BreakoutState }>()

const bo = useBreakouts()
const { confirm } = useConfirm()

const schedule = computed(() => buildSchedule(props.state))
const mineOnly = ref(false)

const isIn = (s: BreakoutSession) => s.myAttendance === 'yes'
const hasMine = computed(() => props.state.sessions.some((s) => s.status === 'approved' && s.slotId && isIn(s)))

function shown(sessions: BreakoutSession[]): BreakoutSession[] {
  return mineOnly.value ? sessions.filter(isIn) : sessions
}

// People who must be in this session and in another one in the same slot.
function clashCount(s: BreakoutSession): number {
  return props.state.conflicts.filter((c) => c.sessionIds.includes(s.id)).length
}

// --- organizers: schedule suggestion -----------------------------------------

const placedCount = computed(() => schedule.value.days.reduce((n, d) => n + d.slots.reduce((m, x) => m + x.sessions.length, 0), 0))
const canSuggest = computed(
  () => props.state.slots.length > 0 && placedCount.value + schedule.value.unscheduled.length > 0,
)
// "Place the rest" only makes sense when some sessions sit and some do not.
const canFillRest = computed(() => canSuggest.value && placedCount.value > 0 && schedule.value.unscheduled.length > 0)
// The outcome of the last suggestion run, shown until the next change.
const suggestNote = ref('')

async function suggest(keepPlaced: boolean) {
  suggestNote.value = ''
  if (!keepPlaced && placedCount.value > 0) {
    const ok = await confirm({
      title: 'Build a new layout?',
      message: `The ${placedCount.value} placed ${placedCount.value === 1 ? 'session gets' : 'sessions get'} a new slot. You can still move every session by hand after.`,
      confirmLabel: 'Suggest schedule',
    })
    if (!ok) return
  }
  const ok = await bo.run((slug) => api.suggestBreakoutSchedule(slug, keepPlaced))
  if (!ok) return
  const left = props.state.conflicts.length
  if (!left) suggestNote.value = 'Done. No clashes.'
  else if (keepPlaced) {
    // The placed sessions were not moved, so their clashes are still there.
    suggestNote.value = `Done. ${left} ${left === 1 ? 'clash is' : 'clashes are'} left, because the placed sessions stayed where they were. "Suggest schedule" moves them too.`
  } else {
    suggestNote.value = `Done. ${left} ${left === 1 ? 'clash is' : 'clashes are'} left. The app found no layout without ${left === 1 ? 'it' : 'them'}. One more time slot can help.`
  }
}

// --- organizers: drag and drop -------------------------------------------------
// A session is dragged to a time slot (or to "Not scheduled yet"). Native HTML
// drag and drop, no library. The drop-down on each session does the same move
// and stays as the way for keyboards and touch screens, where native drag and
// drop does not work.

// The drop zone for taking a session off the schedule. Slot zones use the slot id.
const UNSCHEDULED = ''

const canDrag = computed(() => props.state.isOrganizer && !bo.busy.value)
// The session being dragged. activeId is the truth for the drag logic and is
// set and cleared in the same tick as the browser's events. dragId is its
// copy for the template, set one tick later (see onDragStart).
let activeId: string | null = null
const dragId = ref<string | null>(null)
// The zone the pointer is over (null = none).
const overZone = ref<string | null>(null)
// True while a session that sits in a slot is dragged: only then is there
// something to take off the schedule.
const draggingPlaced = computed(
  () => dragId.value !== null && !!props.state.sessions.find((x) => x.id === dragId.value)?.slotId,
)

function onDragStart(s: BreakoutSession, ev: DragEvent) {
  if (!canDrag.value) {
    ev.preventDefault()
    return
  }
  if (ev.dataTransfer) {
    // Firefox starts a drag only when some data is set.
    ev.dataTransfer.setData('text/plain', s.title)
    ev.dataTransfer.effectAllowed = 'move'
  }
  activeId = s.id
  // Deferred on purpose: a DOM change inside dragstart (the drop zones light
  // up, the bottom bar appears) makes Chrome cancel the drag at once. The
  // check covers a drag that already ended before this runs (a very short
  // drag): without it the board would stay in its "dragging" look for good.
  setTimeout(() => {
    if (activeId === s.id) dragId.value = s.id
  }, 0)
}

function onDragEnd() {
  activeId = null
  dragId.value = null
  overZone.value = null
}

function onDragOver(zone: string, ev: DragEvent) {
  // Something else is dragged over the page (a file, a link): not ours.
  if (!activeId) return
  ev.preventDefault() // marks the zone as a valid drop target
  if (ev.dataTransfer) ev.dataTransfer.dropEffect = 'move'
  overZone.value = zone
}

function onDragLeave(zone: string, ev: DragEvent) {
  // dragleave also fires when the pointer moves onto a child of the zone.
  const to = ev.relatedTarget as Node | null
  const inside = !!to && (ev.currentTarget as HTMLElement).contains(to)
  if (overZone.value === zone && !inside) overZone.value = null
}

async function onDrop(zone: string, ev: DragEvent) {
  const id = activeId
  if (!id) return
  ev.preventDefault()
  onDragEnd()
  const s = props.state.sessions.find((x) => x.id === id)
  // Dropped where it already is: nothing to save.
  if (!s || (s.slotId ?? UNSCHEDULED) === zone) return
  suggestNote.value = ''
  await bo.run((slug) => api.setBreakoutSessionSlot(slug, id, zone || null))
}

async function place(s: BreakoutSession, ev: Event) {
  suggestNote.value = ''

  const select = ev.target as HTMLSelectElement
  const slotId = select.value || null
  const ok = await bo.run((slug) => api.setBreakoutSessionSlot(slug, s.id, slotId))
  // A refused move leaves the state as it was, so nothing re-renders: put the
  // control back by hand so it does not show a slot the session is not in.
  if (!ok) select.value = s.slotId ?? ''
}
</script>

<template>
  <section class="board" :class="{ dragging: dragId !== null }" aria-label="Schedule">
    <div class="board-head">
      <h2>{{ state.phase === 'published' ? 'Schedule' : 'Schedule (draft — only organizers see it)' }}</h2>
      <label v-if="hasMine" class="check">
        <input v-model="mineOnly" type="checkbox">
        <span>Only my sessions</span>
      </label>
    </div>

    <!-- Organizers: let the app place the sessions with the fewest clashes. -->
    <div v-if="state.isOrganizer" class="suggest">
      <button type="button" :disabled="bo.busy.value || !canSuggest" @click="suggest(false)">Suggest schedule</button>
      <button v-if="canFillRest" type="button" class="secondary" :disabled="bo.busy.value" @click="suggest(true)">
        Place the rest
      </button>
      <span class="suggest-help">
        Places the sessions so that as few people as possible must be in two at once.
        To move one session, drag it to another time slot.
      </span>
      <p v-if="suggestNote" class="suggest-note" role="status">{{ suggestNote }}</p>
    </div>

    <p v-if="!state.slots.length" class="muted">
      {{ state.isOrganizer ? 'No time slots yet. Add them on the organizer desk.' : 'No time slots yet.' }}
    </p>

    <div v-for="day in schedule.days" :key="day.date" class="day">
      <h3>{{ formatDate(day.date) }}</h3>
      <div
        v-for="{ slot, sessions } in day.slots"
        :key="slot.id"
        class="slot"
        :class="{ over: overZone === slot.id }"
        @dragover="onDragOver(slot.id, $event)"
        @dragleave="onDragLeave(slot.id, $event)"
        @drop="onDrop(slot.id, $event)"
      >
        <div class="when">
          <span class="time">{{ slotTime(slot) }}</span>
          <span v-if="slot.label" class="label">{{ slot.label }}</span>
          <span v-if="sessions.filter(isIn).length > 1" class="overlap">
            You are in {{ sessions.filter(isIn).length }} sessions at this time.
          </span>
        </div>
        <ul class="entries">
          <li
            v-for="s in shown(sessions)"
            :key="s.id"
            class="entry"
            :class="{ mine: isIn(s), movable: canDrag, moving: dragId === s.id }"
            :draggable="canDrag"
            @dragstart="onDragStart(s, $event)"
            @dragend="onDragEnd"
          >
            <span v-if="state.isOrganizer" class="grip" aria-hidden="true">⋮⋮</span>
            <div class="entry-main">
              <!-- draggable=false: a drag that starts on the title moves the
                   whole entry, not the link. -->
              <a class="entry-title" draggable="false" :href="`#${sessionAnchor(s.id)}`" title="Show the details of this session">{{ s.title }}</a>
              <span class="entry-meta">
                <template v-if="s.drivers.length">{{ names(s.drivers) }} · </template>{{ s.attendees.length }} in
              </span>
              <span v-if="isIn(s)" class="tag">You are in</span>
              <span v-else-if="s.myAttendance === 'pending'" class="tag wait">Waiting for approval</span>
              <span v-if="state.isOrganizer && clashCount(s)" class="tag clash">
                {{ clashCount(s) }} {{ clashCount(s) === 1 ? 'clash' : 'clashes' }}
              </span>
              <details v-if="s.attendees.length" class="who">
                <summary>Who is in</summary>
                <p>{{ names(s.attendees) }}</p>
              </details>
            </div>
            <select
              v-if="state.isOrganizer"
              class="placer"
              :value="s.slotId ?? ''"
              :aria-label="`Time slot for ${s.title}`"
              :disabled="bo.busy.value"
              @change="place(s, $event)"
            >
              <option value="">Not scheduled</option>
              <option v-for="opt in state.slots" :key="opt.id" :value="opt.id">{{ slotShort(opt) }}</option>
            </select>
          </li>
          <li v-if="!shown(sessions).length" class="empty">
            {{ mineOnly && sessions.length ? 'Nothing for you here.' : 'Free.' }}
          </li>
        </ul>
      </div>
    </div>

    <div
      v-if="state.isOrganizer && schedule.unscheduled.length"
      class="day unscheduled"
      :class="{ over: overZone === UNSCHEDULED }"
      @dragover="onDragOver(UNSCHEDULED, $event)"
      @dragleave="onDragLeave(UNSCHEDULED, $event)"
      @drop="onDrop(UNSCHEDULED, $event)"
    >
      <h3>Not scheduled yet</h3>
      <ul class="entries loose">
        <li
          v-for="s in schedule.unscheduled"
          :key="s.id"
          class="entry"
          :class="{ movable: canDrag, moving: dragId === s.id }"
          :draggable="canDrag"
          @dragstart="onDragStart(s, $event)"
          @dragend="onDragEnd"
        >
          <span class="grip" aria-hidden="true">⋮⋮</span>
          <div class="entry-main">
            <a class="entry-title" draggable="false" :href="`#${sessionAnchor(s.id)}`" title="Show the details of this session">{{ s.title }}</a>
            <span class="entry-meta">
              <template v-if="s.drivers.length">{{ names(s.drivers) }} · </template>{{ s.attendees.length }} in
            </span>
          </div>
          <select
            class="placer"
            value=""
            :aria-label="`Time slot for ${s.title}`"
            :disabled="bo.busy.value || !state.slots.length"
            @change="place(s, $event)"
          >
            <option value="">Not scheduled</option>
            <option v-for="opt in state.slots" :key="opt.id" :value="opt.id">{{ slotShort(opt) }}</option>
          </select>
        </li>
      </ul>
    </div>

    <!-- While a placed session is dragged, this bar stays at the bottom of the
         window, so "off the schedule" is always in reach — the list above can
         be far down a long schedule, or not there at all. -->
    <div
      v-if="draggingPlaced"
      class="offbar"
      :class="{ over: overZone === UNSCHEDULED }"
      @dragover="onDragOver(UNSCHEDULED, $event)"
      @dragleave="onDragLeave(UNSCHEDULED, $event)"
      @drop="onDrop(UNSCHEDULED, $event)"
    >
      Drop here to take the session off the schedule
    </div>
  </section>
</template>

<style scoped>
.board {
  margin-bottom: 40px;
}
.board-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px 20px;
  margin-bottom: 6px;
}
.board-head h2 {
  margin: 0;
}
.suggest {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin: 10px 0 4px;
}
.suggest-help {
  flex: 1 1 240px;
  font-size: 12.5px;
  color: var(--muted);
}
.suggest-note {
  flex-basis: 100%;
  margin: 2px 0 0;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--accent-2);
}
.check {
  display: inline-flex;
  align-items: baseline;
  gap: 8px;
  font-size: 13px;
  color: var(--text-soft);
  cursor: pointer;
}
.day h3 {
  margin: 22px 0 8px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--border);
}
.slot {
  display: grid;
  grid-template-columns: 132px 1fr;
  gap: 18px;
  padding: 14px 0;
  border-bottom: 1px solid var(--border-soft);
}
.when {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.time {
  font-family: var(--serif);
  font-size: 18px;
  font-variant-numeric: tabular-nums;
  color: var(--text);
}
.label {
  font-family: var(--mono);
  font-size: 10.5px;
  letter-spacing: 0.14em;
  text-transform: uppercase;
  color: var(--muted);
}
.overlap {
  font-size: 12px;
  line-height: 1.4;
  color: var(--rust);
}
.entries {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
  min-width: 0;
}
.entry {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 18px;
  padding: 11px 14px;
  border: 1px solid var(--border-soft);
  border-left: 3px solid var(--border);
  background: var(--panel);
}
.entry.mine {
  border-left-color: var(--accent);
  background: rgb(var(--accent-rgb) / 0.07);
}
.entry-main {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 12px;
  min-width: 0;
  flex: 1 1 260px;
}
a.entry-title {
  color: var(--text);
  text-decoration: none;
}
a.entry-title:hover,
a.entry-title:focus-visible {
  text-decoration: underline;
  text-decoration-color: var(--accent);
  text-underline-offset: 3px;
}
.entry-title {
  font-family: var(--serif);
  font-size: 17px;
  overflow-wrap: anywhere;
}
.entry-meta {
  font-size: 12.5px;
  color: var(--muted);
}
.tag {
  font-family: var(--mono);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.14em;
  text-transform: uppercase;
  color: var(--accent-2);
}
.tag.wait {
  color: var(--blue);
}
.tag.clash {
  color: var(--rust);
}
.who {
  flex-basis: 100%;
  margin: 2px 0 0;
}
.who p {
  margin: 4px 0 0;
  font-size: 13px;
  color: var(--text-soft);
}
.placer {
  flex: 0 1 250px;
  width: auto;
  min-width: 200px;
  font-size: 12.5px;
  padding: 6px 0 8px;
}
.empty {
  font-size: 13px;
  color: var(--muted);
}

/* Drag and drop (organizers) ─────────────────────────────────── */
.grip {
  flex: none;
  font-size: 17px;
  letter-spacing: -5px;
  line-height: 1;
  padding-right: 6px;
  color: var(--muted);
  user-select: none;
}
.entry.movable {
  cursor: grab;
}
.entry.movable:hover .grip {
  color: var(--accent-2);
}
.entry.moving {
  opacity: 0.4;
}
/* While a session is dragged, every place it can go is outlined; the one under
   the pointer is filled. */
.board.dragging .slot,
.board.dragging .unscheduled {
  outline: 1px dashed var(--border);
  outline-offset: -1px;
}
.board .slot.over,
.board .unscheduled.over {
  outline: 2px dashed var(--accent);
  outline-offset: -2px;
  background: rgb(var(--accent-rgb) / 0.1);
}
.slot {
  transition: background-color 0.12s ease;
}
.unscheduled {
  padding: 0 10px 12px;
  margin: 0 -10px;
}
.offbar {
  position: sticky;
  bottom: 14px;
  z-index: 30;
  margin-top: 16px;
  padding: 16px;
  text-align: center;
  font-family: var(--mono);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.16em;
  text-transform: uppercase;
  color: var(--text-soft);
  background: var(--panel);
  border: 2px dashed var(--border);
  box-shadow: 0 8px 28px rgb(var(--shadow-rgb) / 0.16);
}
.offbar.over {
  color: var(--text);
  border-color: var(--accent);
  background: color-mix(in srgb, var(--accent) 16%, var(--panel));
}

@media (max-width: 640px) {
  .slot {
    grid-template-columns: 1fr;
    gap: 8px;
  }
  .when {
    flex-direction: row;
    align-items: baseline;
    gap: 12px;
  }
  .placer {
    flex-basis: 100%;
  }
}
</style>
