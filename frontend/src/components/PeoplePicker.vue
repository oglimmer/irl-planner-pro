<script setup lang="ts">
import { computed, ref } from 'vue'
import { matchesQuery } from '../lib/attending'
import type { PersonRef } from '../types'

// PeoplePicker selects colleagues from a fixed directory: the picked people
// show as removable chips, and typing filters the rest by name or email.
// With `single`, picking a person emits `pick` and keeps nothing selected —
// used as a one-shot "add this person" control.
const props = withDefaults(
  defineProps<{
    modelValue?: string[]
    people: PersonRef[]
    placeholder?: string
    disabled?: boolean
    single?: boolean
    // Ids that cannot be picked (e.g. people already on the list elsewhere).
    exclude?: string[]
  }>(),
  { modelValue: () => [], placeholder: 'Type a name…', disabled: false, single: false, exclude: () => [] },
)

const emit = defineEmits<{
  'update:modelValue': [ids: string[]]
  pick: [person: PersonRef]
}>()

const MAX_MATCHES = 8

const query = ref('')
const open = ref(false)

const selected = computed(() => {
  const byId = new Map(props.people.map((p) => [p.id, p]))
  return props.modelValue.map((id) => byId.get(id)).filter((p): p is PersonRef => !!p)
})

const matches = computed(() => {
  const q = query.value.trim().toLowerCase()
  const taken = new Set([...props.modelValue, ...props.exclude])
  return props.people
    .filter((p) => !taken.has(p.id) && (!q || matchesQuery(q, p.name, p.email)))
    .slice(0, MAX_MATCHES)
})

function add(p: PersonRef) {
  query.value = ''
  if (props.single) {
    open.value = false
    emit('pick', p)
    return
  }
  emit('update:modelValue', [...props.modelValue, p.id])
}

function remove(id: string) {
  emit(
    'update:modelValue',
    props.modelValue.filter((x) => x !== id),
  )
}

function addFirst() {
  if (open.value && matches.value.length) add(matches.value[0])
}

// Backspace in an empty field removes the last chip, like a text token input.
function onBackspace() {
  if (!query.value && !props.single && props.modelValue.length) {
    remove(props.modelValue[props.modelValue.length - 1])
  }
}
</script>

<template>
  <div class="picker" :class="{ disabled }">
    <ul v-if="selected.length" class="chips">
      <li v-for="p in selected" :key="p.id" class="chip">
        <span>{{ p.name }}</span>
        <button
          type="button"
          class="chip-x"
          :disabled="disabled"
          :aria-label="`Remove ${p.name}`"
          @click="remove(p.id)"
        >
          ×
        </button>
      </li>
    </ul>
    <div class="field">
      <input
        v-model="query"
        type="text"
        autocomplete="off"
        :placeholder="placeholder"
        :disabled="disabled"
        @focus="open = true"
        @blur="open = false"
        @keydown.enter.prevent="addFirst"
        @keydown.esc="open = false"
        @keydown.backspace="onBackspace"
      >
      <ul v-if="open && matches.length" class="menu">
        <li v-for="p in matches" :key="p.id">
          <!-- mousedown.prevent keeps focus in the input, so the blur that
               closes the menu does not swallow the click. -->
          <button type="button" class="option" @mousedown.prevent="add(p)">
            <span>{{ p.name }}</span>
            <small v-if="p.email !== p.name">{{ p.email }}</small>
          </button>
        </li>
      </ul>
      <p v-else-if="open && query.trim()" class="menu none">Nobody matches.</p>
    </div>
  </div>
</template>

<style scoped>
.picker {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.picker.disabled {
  opacity: 0.6;
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 4px 3px 10px;
  border: 1px solid var(--border);
  background: var(--panel-2);
  font-size: 12.5px;
  color: var(--text);
}
/* Neutralise the global button look for the small in-control buttons. */
.chip-x,
.option {
  background: none;
  border: 0;
  color: inherit;
  letter-spacing: 0;
  text-transform: none;
  font-weight: 400;
}
.chip-x {
  padding: 0 6px;
  font-size: 15px;
  line-height: 1;
  color: var(--muted);
}
.chip-x:hover {
  background: none;
  color: var(--rust);
}
.field {
  position: relative;
}
.menu {
  position: absolute;
  z-index: 20;
  top: 100%;
  left: 0;
  right: 0;
  margin: 0;
  padding: 4px 0;
  list-style: none;
  background: var(--panel);
  border: 1px solid var(--border);
  box-shadow: 0 10px 28px rgb(var(--shadow-rgb) / 0.14);
  max-height: 260px;
  overflow-y: auto;
}
.menu.none {
  padding: 10px 12px;
  font-size: 12.5px;
  color: var(--muted);
}
.option {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: 12px;
  width: 100%;
  padding: 8px 12px;
  font-size: 13px;
  text-align: left;
}
.option:hover {
  background: rgb(var(--accent-rgb) / 0.14);
  color: var(--text);
}
.option small {
  color: var(--muted);
  font-size: 11px;
}
</style>
