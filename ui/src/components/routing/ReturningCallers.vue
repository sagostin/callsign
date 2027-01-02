<template>
  <FormField :label="label" :for="`${id}-hours`" :hint="hint" :full="!hours">
    <select :id="`${id}-hours`" v-model.number="hours" class="input-field">
      <option :value="0">Treat them like everyone else</option>
      <option v-for="c in returnChoices(saved)" :key="c.value" :value="c.value">{{ c.label }}</option>
    </select>
  </FormField>
  <FormField v-if="hours" label="Ring for (seconds)" :for="`${id}-ring`" name="return_ring_sec" :error="error">
    <input :id="`${id}-ring`" v-model.number="ring" type="number" class="input-field" min="5" max="60">
  </FormField>
</template>

<script setup>
// Who a returning caller rings first: on a number and on a queue.
import FormField from '../forms/FormField.vue'
import { returnChoices } from '../../utils/returningCallers'

defineProps({
  id: { type: String, required: true },
  label: { type: String, required: true },
  hint: { type: String, default: '' },
  error: { type: String, default: '' },
  saved: { type: Number, default: 0 },
})
const hours = defineModel('hours', { type: Number, default: 0 })
const ring = defineModel('ring', { type: [Number, String], default: 15 })
</script>
