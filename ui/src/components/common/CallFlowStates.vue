<template>
  <div class="form-repeat">
    <div
      v-for="(state, i) in states"
      :key="i"
      class="form-repeat-item cfs-item"
      :class="{ 'is-current': currentState === i }"
    >
      <div class="cfs-head">
        <span class="cfs-letter" aria-hidden="true">{{ letter(i) }}</span>
        <span class="cfs-name">{{ state.label || `State ${i + 1}` }}</span>
        <span v-if="i === 0" class="cfs-tag">First state</span>
        <span v-if="currentState === i" class="cfs-tag cfs-tag--live">Active now</span>
        <button
          v-if="states.length > 2"
          type="button"
          class="cfs-remove"
          :aria-label="`Remove state ${letter(i)}`"
          title="Remove state"
          @click="states.splice(i, 1)"
        >
          <TrashIcon class="cfs-remove-icon" />
        </button>
      </div>

      <div class="cfs-grid">
        <FormField label="Label" :for="`${idPrefix}-label-${i}`">
          <input
            :id="`${idPrefix}-label-${i}`"
            v-model="state.label"
            class="input-field"
            :placeholder="i === 0 ? 'Day Mode' : i === 1 ? 'Night Mode' : `State ${i + 1}`"
          />
        </FormField>
        <FormField label="Sound" optional :for="`${idPrefix}-sound-${i}`">
          <select :id="`${idPrefix}-sound-${i}`" v-model="state.sound" class="input-field">
            <option value="">None</option>
            <option v-for="s in soundOptions" :key="s.value" :value="s.value">{{ s.label }}</option>
            <option v-if="state.sound && !soundOptions.some(s => s.value === state.sound)" :value="state.sound">{{ state.sound }}</option>
          </select>
        </FormField>
        <FormField
          label="Send calls to"
          required
          full
          :name="`state${i}`"
          :error="errors[`state${i}`]"
        >
          <DestinationPicker
            v-model:type="state.dest_type"
            v-model:target="state.dest_value"
            :label="`State ${letter(i)} destination`"
            :exclude="exclude"
          />
        </FormField>
      </div>
    </div>

    <button type="button" class="form-add-btn" @click="addState">
      <PlusIcon class="cfs-add-icon" /> Add state
    </button>
  </div>
</template>

<script setup>
// The states of a call flow (toggle): each has a label, an optional sound and
// where calls go while it is active. At least two; dialing the toggle feature
// code moves to the next one. Edits the array in place.
import { Plus as PlusIcon, Trash2 as TrashIcon } from 'lucide-vue-next'
import FormField from '@/components/forms/FormField.vue'
import DestinationPicker from '@/components/common/DestinationPicker.vue'

const props = defineProps({
  states: { type: Array, required: true },
  errors: { type: Object, default: () => ({}) },
  exclude: { type: Object, default: null },
  // Index of the live state when editing, to mark it.
  currentState: { type: Number, default: null },
  idPrefix: { type: String, default: 'cf' },
})

const soundOptions = [
  { value: 'day_mode.wav', label: 'Day Mode Activated' },
  { value: 'night_mode.wav', label: 'Night Mode Activated' },
  { value: 'holiday_mode.wav', label: 'Holiday Mode Activated' },
]

const letter = (i) => String.fromCharCode(65 + i)

function addState() {
  const n = props.states.length + 1
  props.states.push({ label: `State ${n}`, dest_type: 'extension', dest_value: '', sound: '' })
}
</script>

<style scoped>
.cfs-item.is-current { border-color: var(--primary-color); background: var(--primary-subtle); }
.cfs-head { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; }
.cfs-letter {
  width: 22px; height: 22px; border-radius: 4px;
  display: inline-flex; align-items: center; justify-content: center;
  font-size: 11px; font-weight: 700;
  background: var(--border-color); color: var(--text-secondary);
}
.cfs-item.is-current .cfs-letter { background: var(--primary-color); color: white; }
.cfs-name { font-size: var(--text-sm); font-weight: 600; color: var(--text-primary); }
.cfs-tag {
  font-size: 10px; font-weight: 600; padding: 2px 6px; border-radius: 999px;
  background: var(--status-neutral-bg); color: var(--text-muted);
}
.cfs-tag--live { background: var(--primary-light); color: var(--primary-text); }
.cfs-remove {
  margin-left: auto; display: inline-flex; padding: 4px; border: none; background: none;
  color: var(--text-muted); border-radius: 4px; cursor: pointer;
}
.cfs-remove:hover { color: var(--status-bad); background: var(--status-bad-subtle); }
.cfs-remove-icon, .cfs-add-icon { width: 14px; height: 14px; }
.cfs-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px 16px; }
@media (max-width: 640px) { .cfs-grid { grid-template-columns: minmax(0, 1fr); } }
</style>
