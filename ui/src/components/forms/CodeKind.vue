<template>
  <div class="code-kind">
    <FormField label="Which code" for="ck-kind" :hint="any ? 'Such as a file number. Whatever the caller enters goes on the call record; nothing checks it.' : ''">
      <select id="ck-kind" v-model="any" class="input-field">
        <option :value="false">{{ right }}</option>
        <option :value="true">Any number, for the call record</option>
      </select>
    </FormField>
    <div v-if="any" class="lengths">
      <FormField label="Fewest digits" for="ck-min" optional>
        <input id="ck-min" type="number" min="1" max="20" class="input-field" :value="min || ''" placeholder="1" @input="min = Number($event.target.value) || 0">
      </FormField>
      <FormField label="Most digits" for="ck-max" optional>
        <input id="ck-max" type="number" min="1" max="20" class="input-field" :value="max || ''" placeholder="20" @input="max = Number($event.target.value) || 0">
      </FormField>
    </div>
  </div>
</template>

<script setup>
// What callers enter for a rule that asks for a code: a right one, or any.
import FormField from '@/components/forms/FormField.vue'

defineProps({ right: { type: String, required: true } })
const any = defineModel('any', { type: Boolean, default: false })
const min = defineModel('min', { type: Number, default: 0 })
const max = defineModel('max', { type: Number, default: 0 })
</script>

<style scoped>
.code-kind { display: flex; flex-direction: column; gap: 12px; }
.lengths { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.input-field { width: 100%; box-sizing: border-box; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 14px; background: #fff; }
.input-field:focus { outline: none; border-color: var(--primary-color); box-shadow: 0 0 0 3px rgba(79, 70, 229, .12); }
</style>
