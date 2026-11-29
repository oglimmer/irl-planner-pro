<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import { useBreakouts } from '../../composables/useBreakouts'
import { ACCESS_LABELS, INTEREST_OPTIONS, STATUS_LABELS, interestLabel, names, sessionAnchor } from '../../lib/breakouts'
import PeoplePicker from '../../components/PeoplePicker.vue'
import SessionEditor from './SessionEditor.vue'
import type {
  BreakoutDecision,
  BreakoutInterest,
  BreakoutPerson,
  BreakoutSession,
  BreakoutState,
  BreakoutStatus,
  PersonRef,
} from '../../types'

// One session topic: what it is, who runs it, the caller's own answer, and —
// for organizers — the review buttons and the per-person decisions.
const props = defineProps<{
  session: BreakoutSession
  state: BreakoutState
}>()

const bo = useBreakouts()
const editing = ref(false)

const approved = computed(() => props.session.status === 'approved')

// The status is news only while it is not "approved", or to those who rule on it.
const showStatus = computed(() => props.state.isOrganizer || !approved.value)

// Demand numbers mean something once the interest round has started, and only
// for sessions that take a self-stated interest.
const showCounts = computed(
  () =>
    approved.value &&
    props.session.access !== 'assigned' &&
    ['interest', 'scheduling', 'published'].includes(props.state.phase),
)

// The caller is in by role (drives it / is needed), so there is nothing to ask.
const inByRole = computed(() => props.session.myRole === 'driver' || props.session.myRole === 'needed')

// The caller may answer in the interest round, for sessions that take a
// self-stated interest.
const canAnswer = computed(
  () =>
    props.state.phase === 'interest' &&
    !props.state.isPast &&
    approved.value &&
    props.session.access !== 'assigned' &&
    !inByRole.value,
)

// Plain sentences about the caller's own place in this session.
const myLines = computed(() => {
  const s = props.session
  const out: string[] = []
  if (s.myRole === 'driver') out.push('You drive this session.')
  else if (s.myRole === 'needed') out.push('You are needed in this session.')
  if (!approved.value) return out
  if (s.myAttendance === 'pending') out.push('Your request waits for an organizer.')
  else if (props.state.phase === 'published' && s.myAttendance === 'yes' && !s.myRole) out.push('You are in.')
  if (props.state.phase === 'interest' && s.access === 'assigned' && !s.myRole) {
    out.push('The organizers pick the people for this session.')
  }
  return out
})

const ROLE_LABELS: Record<string, string> = { driver: 'Drives', needed: 'Needed', suggested: 'Suggested', '': '—' }
const IN_LABELS: Record<string, string> = { yes: 'In', pending: 'Waiting', no: 'Out' }

// People already in cannot be added again from the picker.
const inIds = computed(() => props.session.people.filter((p) => p.attendance === 'yes').map((p) => p.id))

function setInterest(value: Exclude<BreakoutInterest, ''>) {
  // Pressing the active answer again takes it back.
  const next: BreakoutInterest = props.session.myInterest === value ? '' : value
  void bo.run((slug) => api.setBreakoutInterest(slug, props.session.id, next))
}

function setStatus(status: BreakoutStatus) {
  void bo.run((slug) => api.setBreakoutSessionStatus(slug, props.session.id, status))
}

function decide(person: PersonRef | BreakoutPerson, decision: BreakoutDecision) {
  void bo.run((slug) => api.setBreakoutPerson(slug, props.session.id, person.id, { decision }))
}
</script>

<template>
  <article :id="sessionAnchor(session.id)" class="session" :class="`is-${session.status}`">
    <header class="head">
      <h3 class="title">{{ session.title }}</h3>
      <div class="badges">
        <span class="badge">{{ ACCESS_LABELS[session.access] }}</span>
        <span v-if="showStatus" class="badge" :class="`st-${session.status}`">{{ STATUS_LABELS[session.status] }}</span>
        <span v-if="session.isMine" class="badge mine">Your topic</span>
      </div>
    </header>

    <p v-if="session.description" class="desc">{{ session.description }}</p>

    <dl class="meta">
      <div v-if="session.drivers.length">
        <dt>Driven by</dt>
        <dd>{{ names(session.drivers) }}</dd>
      </div>
      <div v-if="session.needed.length">
        <dt>Needed</dt>
        <dd>{{ names(session.needed) }}</dd>
      </div>
      <div v-if="session.suggested.length">
        <dt>Probably interested</dt>
        <dd>{{ names(session.suggested) }}</dd>
      </div>
      <div v-if="state.isOrganizer && session.proposedBy">
        <dt>Proposed by</dt>
        <dd>{{ session.proposedBy.name }}</dd>
      </div>
      <div v-if="showCounts">
        <dt>Interest</dt>
        <dd>
          {{ session.counts.must }} need · {{ session.counts.want }} want · {{ session.counts.curious }} curious
        </dd>
      </div>
    </dl>

    <p v-for="line in myLines" :key="line" class="my-line">{{ line }}</p>

    <div v-if="canAnswer" class="interest" role="group" :aria-label="`Your interest in ${session.title}`">
      <button
        v-for="opt in INTEREST_OPTIONS"
        :key="opt.value"
        type="button"
        class="secondary"
        :class="{ active: session.myInterest === opt.value }"
        :aria-pressed="session.myInterest === opt.value"
        :disabled="bo.busy.value"
        @click="setInterest(opt.value)"
      >
        {{ opt.label }}
      </button>
    </div>

    <div v-if="!editing && (session.canEdit || state.isOrganizer)" class="actions">
      <template v-if="state.isOrganizer">
        <button v-if="session.status !== 'approved'" type="button" :disabled="bo.busy.value" @click="setStatus('approved')">Approve</button>
        <button v-if="session.status !== 'rejected'" type="button" class="danger" :disabled="bo.busy.value" @click="setStatus('rejected')">Reject</button>
        <button v-if="session.status !== 'proposed'" type="button" class="secondary" :disabled="bo.busy.value" @click="setStatus('proposed')">Back to review</button>
      </template>
      <button v-if="session.canEdit" type="button" class="secondary" @click="editing = true">Edit</button>
    </div>

    <SessionEditor v-if="editing" :session="session" :people="state.people" @done="editing = false" />

    <!-- Organizers: who relates to this session, and the final call per person. -->
    <details v-if="state.isOrganizer" class="people">
      <summary>People ({{ session.people.length }})</summary>
      <div v-if="session.people.length" class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Person</th>
              <th>Role</th>
              <th>Interest</th>
              <th>Result</th>
              <th><span class="sr-only">Decision</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in session.people" :key="p.id">
              <td>{{ p.name }}</td>
              <td>{{ ROLE_LABELS[p.role] }}</td>
              <td>{{ interestLabel(p.interest) }}</td>
              <td><span class="in" :class="`in-${p.attendance}`">{{ IN_LABELS[p.attendance] }}</span></td>
              <td class="decide">
                <button v-if="p.decision !== 'approved'" type="button" class="secondary mini" :disabled="bo.busy.value" @click="decide(p, 'approved')">Approve</button>
                <button v-if="p.decision !== 'declined'" type="button" class="danger mini" :disabled="bo.busy.value" @click="decide(p, 'declined')">Decline</button>
                <button v-if="p.decision !== ''" type="button" class="secondary mini" :disabled="bo.busy.value" @click="decide(p, '')">Undo</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="muted">Nobody yet.</p>
      <PeoplePicker
        single
        class="assign"
        :people="state.people"
        :exclude="inIds"
        :disabled="bo.busy.value"
        placeholder="Put a person in this session…"
        @pick="decide($event, 'approved')"
      />
    </details>
  </article>
</template>

<style scoped>
.session {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 22px 24px;
  border: 1px solid var(--border-soft);
  border-left: 3px solid var(--border);
  background: var(--panel);
}
/* The schedule links here. Keep the card clear of the sticky page header, and
   mark the card the reader just jumped to. */
.session {
  scroll-margin-top: 92px;
}
.session:target {
  border-color: var(--accent);
  box-shadow: 0 0 0 3px rgb(var(--accent-rgb) / 0.28);
}
.session.is-approved {
  border-left-color: var(--success);
}
.session.is-proposed {
  border-left-color: var(--accent);
}
.session.is-rejected {
  opacity: 0.72;
}
.head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px 16px;
}
/* A session title is content, not a section label: undo the global h3 look. */
.title {
  margin: 0;
  font-family: var(--serif);
  font-size: 21px;
  font-weight: 420;
  letter-spacing: -0.01em;
  text-transform: none;
  line-height: 1.2;
  color: var(--text);
  overflow-wrap: anywhere;
}
.badges {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.badge.st-approved {
  color: var(--success);
  border-color: rgb(var(--success-rgb) / 0.5);
}
.badge.st-rejected {
  color: var(--rust);
  border-color: rgb(var(--rust-rgb) / 0.5);
}
.badge.mine {
  color: var(--blue);
}
.desc {
  margin: 0;
  max-width: 70ch;
  font-size: 14px;
  line-height: 1.6;
  color: var(--text-soft);
  white-space: pre-line;
  overflow-wrap: anywhere;
}
.meta {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 32px;
  margin: 0;
}
.meta dt {
  font-family: var(--mono);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.2em;
  text-transform: uppercase;
  color: var(--muted);
}
.meta dd {
  margin: 3px 0 0;
  font-size: 13.5px;
  color: var(--text);
}
.my-line {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
  color: var(--accent-2);
}
.interest,
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.interest button.active {
  background: var(--text);
  color: var(--bg);
  border-color: var(--text);
}
.people {
  margin: 0;
  padding-top: 10px;
  border-top: 1px solid var(--border-soft);
}
.table-wrap {
  overflow-x: auto;
  margin: 8px 0 12px;
}
.people td,
.people th {
  padding: 9px 12px 9px 0;
}
.decide {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  justify-content: flex-end;
}
button.mini {
  padding: 4px 9px;
  font-size: 10px;
  letter-spacing: 0.14em;
}
.in {
  font-family: var(--mono);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.12em;
  text-transform: uppercase;
}
.in-yes {
  color: var(--success);
}
.in-pending {
  color: var(--accent-2);
}
.in-no {
  color: var(--muted);
}
.assign {
  max-width: 420px;
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}
</style>
