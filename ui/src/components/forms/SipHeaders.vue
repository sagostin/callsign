<template>
  <div class="sip-headers cs-form">
    <div v-for="(h, i) in modelValue" :key="i" class="sh-row">
      <FormField :label="`Header ${i + 1}`" :for="`${id}-n${i}`">
        <input :id="`${id}-n${i}`" :ref="(el) => { names[i] = el }" :value="h.name" class="input-field mono" maxlength="64" placeholder="X-Account-Token" autocomplete="off" spellcheck="false"
          :readonly="h.saved" @input="set(i, { name: $event.target.value })">
      </FormField>
      <FormField label="Value" :for="`${id}-v${i}`" :hint="h.saved ? 'Saved. Leave empty to keep it.' : ''">
        <input :id="`${id}-v${i}`" :value="h.value" type="password" class="input-field" maxlength="256" autocomplete="new-password"
          @input="set(i, { value: $event.target.value })">
      </FormField>
      <button type="button" class="sh-remove" :aria-label="`Remove ${h.name || `header ${i + 1}`}`" @click="remove(i)">Remove</button>
    </div>
    <p v-if="error" class="sh-error" role="alert">{{ error }}</p>
    <button v-if="modelValue.length < MAX" type="button" class="sh-add" @click="add">+ Add a header</button>
  </div>
</template>

<script setup>
// SIP headers a trunk sends with calls out. Values are only ever typed in:
// the server doesn't give back the saved ones.
import { nextTick, ref } from 'vue'
import FormField from '@/components/forms/FormField.vue'

const MAX = 10
const props = defineProps({
  modelValue: { type: Array, default: () => [] },
  id: { type: String, default: 'sh' },
  error: { type: String, default: '' },
})
const emit = defineEmits(['update:modelValue'])
const names = ref([])

const set = (i, change) => emit('update:modelValue', props.modelValue.map((h, n) => (n === i ? { ...h, ...change } : h)))
const remove = (i) => emit('update:modelValue', props.modelValue.filter((_, n) => n !== i))
const add = async () => {
  const at = props.modelValue.length
  emit('update:modelValue', [...props.modelValue, { name: '', value: '' }])
  await nextTick()
  names.value[at]?.focus()
}
</script>

<style scoped>
.sip-headers { display: flex; flex-direction: column; gap: 12px; width: 100%; grid-column: 1 / -1; }
.sh-row { display: grid; grid-template-columns: 1fr 1fr auto; gap: 12px; align-items: start; }
.sh-row input[readonly] { background: #f8fafc; color: var(--text-muted); }
.sh-add, .sh-remove { background: none; border: none; color: var(--primary-color); font-size: 13px; font-weight: 500; cursor: pointer; padding: 6px 0; }
.sh-add { align-self: flex-start; }
.sh-remove { color: #b91c1c; margin-top: 24px; }
.sh-error { margin: 0; color: #b91c1c; font-size: 13px; }
@media (max-width: 640px) { .sh-row { grid-template-columns: 1fr; } .sh-remove { margin-top: 0; justify-self: start; } }
</style>
