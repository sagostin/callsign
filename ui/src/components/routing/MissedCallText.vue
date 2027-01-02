<template>
  <label class="mct-check"><input v-model="m.on" type="checkbox"> Text callers nobody answers</label>
  <template v-if="m.on">
    <FormField label="Send from" for="mct-from" full
      hint="In the US and Canada, carriers block texts from a number that isn't registered for texting. Ask your provider if yours is.">
      <select id="mct-from" v-model="m.fromId" class="input-field">
        <option v-if="canText" :value="null">This number</option>
        <option v-else :value="null" disabled>Choose a texting number</option>
        <option v-for="n in others" :key="n.id" :value="n.id">{{ [formatPhoneNumber(n.destination_number), n.description].filter(Boolean).join(', ') }}</option>
      </select>
    </FormField>
    <FormField label="Message" for="mct-open" full hint="{name} is your organization and {person} the caller's first name, if they're in your contacts.">
      <textarea id="mct-open" v-model="m.open" class="input-field" rows="3" maxlength="320" :placeholder="defaults[0]"></textarea>
    </FormField>
    <FormField v-if="timeConditions.length" label="Open hours" for="mct-hours" full>
      <select id="mct-hours" v-model="m.hoursId" class="input-field">
        <option :value="null">Same message at any time</option>
        <option v-for="t in timeConditions" :key="t.id" :value="t.id">{{ t.name }}</option>
      </select>
    </FormField>
    <FormField v-if="m.hoursId" label="Message when closed" for="mct-closed" full>
      <textarea id="mct-closed" v-model="m.closed" class="input-field" rows="3" maxlength="320" :placeholder="defaults[1]"></textarea>
    </FormField>
    <p class="mct-note">Each caller gets it once a day at most. Answers arrive in Messaging. It isn't sent to hidden, toll-free or foreign numbers, or to anyone who texted STOP.</p>
  </template>
</template>

<script setup>
// A number's text to callers nobody answered.
import { computed } from 'vue'
import FormField from '../forms/FormField.vue'
import { formatPhoneNumber } from '../../utils/formatters'

const props = defineProps({
  numberId: { type: Number, required: true },
  texting: { type: Array, default: () => [] }, // the tenant's numbers that can text
  timeConditions: { type: Array, default: () => [] },
  defaults: { type: Array, default: () => ['', ''] },
})
const m = defineModel({ type: Object, required: true })
const canText = computed(() => props.texting.some((n) => n.id === props.numberId))
const others = computed(() => props.texting.filter((n) => n.id !== props.numberId))
</script>

<style scoped>
.mct-check { display: flex; align-items: center; gap: 8px; grid-column: 1 / -1; color: var(--text-primary); font-size: var(--text-sm); cursor: pointer; }
.mct-note { grid-column: 1 / -1; margin: 0; max-width: 68ch; font-size: 13px; color: var(--text-muted); }
</style>
