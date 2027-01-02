<template>
  <div class="field-group">
    <label :for="id">Voice</label>
    <select :id="id" :value="modelValue" @change="emit('update:modelValue', $event.target.value)">
      <option value="">{{ standard || `The company's voice${own ? ` (${own})` : ''}` }}</option>
      <optgroup v-for="p in list.providers" :key="p.id" :label="p.name">
        <option v-for="v in list.voices.filter((x) => x.provider === p.id)" :key="v.voice_id" :value="`${p.id}|${v.voice_id}`">{{ v.name }}</option>
      </optgroup>
      <option v-if="modelValue && !nameOf(modelValue)" :value="modelValue">{{ list.voices.length ? "A voice that isn't available any more" : 'The voice chosen before' }}</option>
    </select>
    <div v-if="listen && (modelValue || !standard)" class="vp-row">
      <ListenButton :voice="modelValue" :text="text" />
      <span v-if="note" class="vp-note">{{ note }}</span>
    </div>
  </div>
</template>

<script setup>
// The voice a menu step speaks in: the company's, or one of its own. The
// page gives the list (provide 'flowVoices').
import { computed, inject, ref } from 'vue'
import ListenButton from './ListenButton.vue'
import { leftNote } from '@/composables/useVoices'

const props = defineProps({ id: { type: String, required: true }, modelValue: { type: String, default: '' }, text: { type: String, default: '' }, listen: { type: Boolean, default: true },
  // What's heard without a choice, when that isn't the company's voice.
  standard: { type: String, default: '' } })
const emit = defineEmits(['update:modelValue'])

const list = inject('flowVoices', ref({ voices: [], providers: [], default: '' }))
const nameOf = (value) => list.value.voices.find((v) => `${v.provider}|${v.voice_id}` === value)?.name || ''
const note = computed(() => leftNote(list.value, props.modelValue || list.value.default))
const own = computed(() => nameOf(list.value.default))
</script>

<style scoped>
.vp-row { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 2px 12px; }
.vp-note { font-size: 11px; color: #64748b; }
/* As the other fields of a step (FlowNode.vue) */
.field-group { margin-bottom: 12px; display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.field-group > label { font-size: 11px; font-weight: 600; text-transform: uppercase; color: #64748b; }
.field-group select { width: 100%; padding: 8px 10px; border: 1px solid #e2e8f0; border-radius: 6px; font-size: 13px; box-sizing: border-box; background: white; }
.field-group select:focus { outline: none; border-color: #6366f1; }
</style>
