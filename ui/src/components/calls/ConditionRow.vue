<template>
  <div class="cond" :class="{ someone }">
    <select class="input-field ch-input" :value="cond.type" aria-label="What to check" @change="setType($event.target.value)">
      <option v-for="c in CONDITIONS" :key="c.type" :value="c.type">{{ c.label }}</option>
    </select>
    <!-- Who comes before what they are: "Ann is free". -->
    <select v-if="!someone" v-model="cond.op" class="input-field ch-input" aria-label="How to compare">
      <option v-for="o in conditionType(cond.type)?.ops || []" :key="o.value" :value="o.value">{{ o.label }}</option>
    </select>

    <select v-if="picks" class="input-field ch-input" :value="String(cond.value ?? '')" :aria-label="picks.label" @change="cond.value = $event.target.value">
      <option value="" disabled>{{ picks.items.length ? picks.label : picks.none }}</option>
      <option v-if="cond.value && !picks.items.some((x) => String(x.id) === String(cond.value))" :value="String(cond.value)">(no longer available)</option>
      <option v-for="x in picks.items" :key="x.id" :value="String(x.id)">{{ x.name }}</option>
    </select>
    <div v-else-if="cond.type === 'called_number'" class="checks">
      <label v-for="n in calledChoices" :key="n" class="ch-check"><input type="checkbox" :checked="called.includes(n)" @change="toggleCalled(n)"> {{ n }}</label>
      <span v-if="!calledChoices.length" class="ch-hint">There are no phone numbers yet.</span>
    </div>
    <div v-else-if="cond.type === 'day_of_week' && days" class="days" role="group" aria-label="Days">
      <button v-for="d in DAY_CHOICES" :key="d.value" type="button" :class="{ on: days.includes(d.value) }" :aria-pressed="days.includes(d.value)" @click="toggleDay(d.value)">{{ d.label }}</button>
    </div>
    <div v-else-if="cond.type === 'time_of_day' && range" class="range">
      <input type="time" class="input-field ch-input" :value="range[0]" aria-label="From" @change="setRange(0, $event.target.value, '-')"> and
      <input type="time" class="input-field ch-input" :value="range[1]" aria-label="To" @change="setRange(1, $event.target.value, '-')">
    </div>
    <div v-else-if="cond.type === 'date_range' && range" class="range">
      <input type="date" class="input-field ch-input" :value="range[0]" aria-label="First day" @change="setRange(0, $event.target.value, ' to ')"> to
      <input type="date" class="input-field ch-input" :value="range[1]" aria-label="Last day" @change="setRange(1, $event.target.value, ' to ')">
    </div>
    <input v-else v-model="cond.value" class="input-field ch-input" aria-label="Value"
      :placeholder="cond.type === 'caller_name' ? 'Name' : cond.type === 'caller_id' ? (many ? `1002, ${locale.example}` : `Extension or ${locale.example}`) : ''">

    <select v-if="someone" v-model="cond.op" class="input-field ch-input" aria-label="How they are">
      <option v-for="o in conditionType(cond.type).ops" :key="o.value" :value="o.value">{{ o.label }}</option>
    </select>
    <button type="button" class="ch-icon" aria-label="Remove this condition" @click="emit('remove')"><X /></button>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { X } from 'lucide-vue-next'
import { CONDITIONS, DAY_CHOICES, conditionType, daysOf } from '@/services/callHandling'
import { useDestinations } from '@/services/destinations'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const cond = defineModel({ type: Object, required: true })
const props = defineProps({
  choices: { type: Object, required: true }, // GET call-handling/choices
  profile: { type: Boolean, default: false },
  mine: { type: Boolean, default: false },
})
const emit = defineEmits(['remove'])

function setType(type) {
  cond.value.type = type
  cond.value.op = conditionType(type).ops[0].value
  cond.value.value = type === 'called_number' ? [] : type === 'time_of_day' ? '09:00-17:00' : type === 'contact' ? 'any' : type === 'availability' ? 'own' : ''
}
const many = computed(() => ['in', 'not_in'].includes(cond.value.op))
const { findType } = useDestinations()
const someone = computed(() => cond.value.type === 'availability')
const ours = computed(() => (props.mine ? 'my own contacts' : props.profile ? "the extension's own contacts" : "this extension's own contacts"))
const people = computed(() => [
  { id: 'own', name: props.mine ? 'Me' : props.profile ? 'The extension itself' : 'This extension' },
  ...(findType('extension')?.options || []).map((o) => ({ id: o.value, name: o.label })),
])
const picks = computed(() => ({
  contact: { items: [{ id: 'any', name: 'any contacts' }, { id: 'shared', name: 'the shared contacts' }, { id: 'own', name: ours.value }], label: 'Whose contacts' },
  availability: { items: people.value, label: 'Whose availability' },
  time_condition: { items: props.choices.time_conditions, label: 'Pick a time condition…', none: 'No time conditions yet' },
  number_list: { items: props.choices.number_lists, label: 'Pick a number list…', none: 'No number lists yet' },
  holiday_list: { items: props.choices.holiday_lists, label: 'Pick a holiday list…', none: 'No holiday lists yet' },
})[cond.value.type])

const called = computed(() => (Array.isArray(cond.value.value) ? cond.value.value : String(cond.value.value || '').split(',')).map((x) => String(x).trim()).filter(Boolean))
const calledChoices = computed(() => [...new Set([...props.choices.numbers, ...called.value])])
const toggleCalled = (n) => { cond.value.value = called.value.includes(n) ? called.value.filter((x) => x !== n) : [...called.value, n] }

const days = computed(() => daysOf(Array.isArray(cond.value.value) ? cond.value.value.join(',') : cond.value.value))
const toggleDay = (d) => {
  cond.value.value = DAY_CHOICES.map((x) => x.value).filter((x) => (x === d) !== days.value.includes(x)).join(',')
}

// One range as two boxes; several ranges (typed in the past) stay as text.
const range = computed(() => {
  const v = String(cond.value.value || '').trim()
  if (v.includes(',')) return null
  if (cond.value.type === 'time_of_day') {
    const [a = '', b = ''] = v.split('-').map((x) => x.trim().padStart(v ? 5 : 0, '0'))
    return [a, b]
  }
  const [a = '', b = a] = v.split(' to ').map((x) => x.trim())
  return [a, b]
})
function setRange(i, v, sep) {
  const r = [...range.value]
  r[i] = v
  if (cond.value.type === 'date_range' && (!r[1 - i] || r[1] < r[0])) r[1 - i] = v
  cond.value.value = r.join(sep)
}
</script>

<style scoped>
.cond { display: grid; grid-template-columns: 170px 130px minmax(0, 1fr) 28px; gap: 8px; align-items: start; margin-bottom: 8px; }
.cond.someone { grid-template-columns: 170px minmax(0, 1fr) 170px 28px; }
.cond > .ch-icon { margin-top: 5px; }
.checks { display: flex; flex-direction: column; gap: 4px; max-height: 132px; padding: 7px 0; overflow-y: auto; }
.days { display: flex; flex-wrap: wrap; gap: 4px; }
.days button { padding: 7px 9px; border: 1px solid var(--border-color); border-radius: 6px; background: #fff; font: inherit; font-size: 13px; cursor: pointer; }
.days button.on { border-color: var(--primary-color); background: #eef2ff; color: #3730a3; font-weight: 600; }
.range { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-muted); }
@media (max-width: 640px) { .cond, .cond.someone { grid-template-columns: 1fr 1fr 28px; } .cond > :nth-child(3) { grid-row: 2; grid-column: 1 / 3; } }
</style>
