<!-- How a call turned out, and a note on it. draft is a reactive noteDraft. -->
<script setup>
import { computed, useId } from 'vue'
import { resultChoices } from '@/utils/callNote'

const props = defineProps({
  draft: { type: Object, required: true },
  results: { type: Array, default: () => [] },
})
const emit = defineEmits(['saved'])
const id = useId()
const choices = computed(() => resultChoices(props.results, props.draft.saved.result))
const save = async () => {
  if (await props.draft.save()) emit('saved', props.draft.saved)
}
</script>

<template>
  <form class="call-note" @submit.prevent="save">
    <template v-if="choices.length">
      <label :for="`${id}-result`">Result</label>
      <select :id="`${id}-result`" v-model="draft.result" class="input-field">
        <option value="">None</option>
        <option v-for="name in choices" :key="name" :value="name">{{ name }}</option>
      </select>
    </template>
    <label :for="`${id}-note`">Note</label>
    <textarea :id="`${id}-note`" v-model="draft.text" class="input-field" rows="3" maxlength="2000" @keydown.stop></textarea>
    <p v-if="draft.error" class="error" role="alert">{{ draft.error }}</p>
    <div class="foot">
      <button type="submit" class="btn-secondary" :disabled="draft.busy || !draft.changed()">{{ draft.busy ? 'Saving…' : 'Save' }}</button>
      <slot />
      <span v-if="draft.saved.by && !draft.changed()" class="by" role="status">Saved by {{ draft.saved.by }}</span>
    </div>
  </form>
</template>

<style scoped>
.call-note { display: flex; flex-direction: column; gap: 4px; text-align: left; }
label { font-size: 13px; font-weight: 500; color: var(--text-primary); }
select { margin-bottom: 8px; }
textarea { min-height: 72px; resize: vertical; font: inherit; font-size: 14px; }
.error { margin: 4px 0 0; font-size: 13px; color: var(--status-bad, #dc2626); overflow-wrap: anywhere; }
.foot { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; margin-top: 8px; }
.by { font-size: 12px; color: var(--text-muted); overflow-wrap: anywhere; }
</style>
