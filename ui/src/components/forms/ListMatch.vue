<template>
  <template v-if="lists.length || listId">
    <div class="list-match">
      <FormField label="Number list" for="lm-side" optional>
        <select id="lm-side" v-model="side" class="input-field">
          <option value="">Any number that matches</option>
          <option value="on">Only numbers on a list</option>
          <option value="off">Only numbers not on a list</option>
        </select>
      </FormField>
      <FormField v-if="side" label="List" for="lm-list" required>
        <select id="lm-list" v-model.number="listId" class="input-field">
          <option :value="-1" disabled>Pick a list…</option>
          <option v-if="listId > 0 && !picked" :value="listId" disabled>(no longer available)</option>
          <option v-for="l in lists" :key="l.id" :value="l.id">{{ l.name }}{{ l.owned === false ? " (provider's)" : '' }}{{ l.enabled ? '' : ' (empty)' }}</option>
        </select>
      </FormField>
    </div>
    <FormField v-if="side === 'on' && canPickTrunks && (picked?.names_trunks || trunks)" label="Trunks" for="lm-trunks"
      :hint="trunks ? 'The trunk below is used for numbers whose line names none you can use.' : ''">
      <select id="lm-trunks" v-model="trunks" class="input-field">
        <option :value="false">The trunk picked below</option>
        <option :value="true">The ones the list names for each number</option>
      </select>
    </FormField>
  </template>
</template>

<script setup>
// Which numbers a routing rule takes, by a number list.
import { computed, ref, watch } from 'vue'
import FormField from '@/components/forms/FormField.vue'

const props = defineProps({
  lists: { type: Array, required: true }, // {id, name, enabled, owned, names_trunks}
  canPickTrunks: { type: Boolean, default: true },
})
const listId = defineModel('list', { type: Number, default: 0 })
const not = defineModel('not', { type: Boolean, default: false })
const trunks = defineModel('trunks', { type: Boolean, default: false })
const picked = computed(() => props.lists.find((l) => l.id === listId.value))
const side = ref(listId.value ? (not.value ? 'off' : 'on') : '')
watch(side, (s) => {
  not.value = s === 'off'
  if (!s) listId.value = 0
  else if (!listId.value) listId.value = props.lists.length === 1 ? props.lists[0].id : -1 // -1: still to pick
  if (s !== 'on') trunks.value = false
})
</script>

<style scoped>
.list-match { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.input-field { width: 100%; box-sizing: border-box; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 14px; background: #fff; }
.input-field:focus { outline: none; border-color: var(--primary-color); box-shadow: 0 0 0 3px rgba(79, 70, 229, .12); }
@media (max-width: 640px) { .list-match { grid-template-columns: 1fr; } }
</style>
