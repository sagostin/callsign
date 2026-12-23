<template>
  <section v-if="shown" class="ais" aria-label="AI summary">
    <div class="ais-head">
      <h4><SparklesIcon class="ais-icon" aria-hidden="true" /> AI summary</h4>
      <button v-if="availability.available" class="ais-btn" :disabled="asking || busy" :title="askTitle" @click="$emit('ask')">
        {{ askLabel }}
      </button>
    </div>

    <p v-if="busy" class="ais-state" role="status">
      <RefreshIcon class="ais-icon ais-spin" aria-hidden="true" />
      {{ waitingForTranscript ? 'Waiting for the transcript…' : 'Summarizing…' }}
      <span v-if="summary?.error" class="ais-why">Retrying: {{ summary.error }}</span>
    </p>
    <p v-else-if="summary?.status === 'failed'" class="ais-state ais-failed">
      Couldn't summarize: {{ summary.error || 'the language model gave no reason' }}{{ fields ? '. The summary below is from the last run.' : '' }}
    </p>
    <p v-else-if="summary?.status === 'skipped' && summary.error" class="ais-state">No summary: {{ summary.error }}</p>
    <p v-if="error" class="ais-state ais-failed" role="alert">{{ error }}</p>

    <div v-if="fields" class="ais-body">
      <p class="ais-gist">
        <span v-if="fields.urgency === 'high'" class="ais-tag ais-urgent">Urgent</span>
        {{ fields.summary }}
      </p>
      <dl v-if="facts.length" class="ais-facts">
        <template v-for="f in facts" :key="f.label">
          <dt>{{ f.label }}</dt>
          <dd>{{ f.value }}</dd>
        </template>
      </dl>
      <div v-if="actions.length" class="ais-todo">
        <span class="ais-label">To do</span>
        <ul>
          <li v-for="(a, i) in actions" :key="i">{{ a }}</li>
        </ul>
      </div>
      <ul v-if="topics.length" class="ais-topics" aria-label="Topics">
        <li v-for="t in topics" :key="t" class="ais-tag">{{ t }}</li>
      </ul>
      <p class="ais-source">
        Written by {{ summary.provider || 'the language model' }}<template v-if="summary.model"> ({{ summary.model }})</template><template
          v-if="summary.summarized_at">, {{ when(summary.summarized_at) }}</template>.<template
          v-if="summary.from_parts"> The call was long, so it was summarized in parts.</template>
        AI summaries can get things wrong; the transcript and recording are the record.
      </p>
    </div>
    <p v-else-if="!busy && !summary?.status" class="ais-state">Not summarized yet.</p>
  </section>
</template>

<script setup>
import { computed } from 'vue'
import { Sparkles as SparklesIcon, RefreshCw as RefreshIcon } from 'lucide-vue-next'

const props = defineProps({
  // The summary as the API gives it: status, error, fields, provider…
  summary: { type: Object, default: null },
  // Whether Summarize can be pressed, and why not.
  availability: { type: Object, default: () => ({ available: false }) },
  // The transcript's status, to say a summary is waiting for it.
  transcriptStatus: { type: String, default: '' },
  asking: { type: Boolean, default: false },
  error: { type: String, default: '' },
})
defineEmits(['ask'])

const busy = computed(() => ['queued', 'running'].includes(props.summary?.status))
const waitingForTranscript = computed(() => busy.value && ['queued', 'running'].includes(props.transcriptStatus))
const fields = computed(() => (props.summary?.fields?.summary ? props.summary.fields : null))
// Nothing to show and nothing to do: stay out of the way.
const shown = computed(() => !!(props.summary?.status || fields.value || props.availability.available || props.error))
const askLabel = computed(() => {
  if (['failed', 'skipped'].includes(props.summary?.status)) return 'Try again'
  return fields.value ? 'Re-run' : 'Summarize'
})
const askTitle = computed(() => {
  const to = props.availability.provider ? `to ${props.availability.provider}` : 'to the language model'
  return props.transcriptStatus === 'done' ? `Sends the transcript ${to}` : `Transcribes it first, then sends the transcript ${to}`
})
const actions = computed(() => (fields.value?.action_items || []).filter(a => a && a.trim()))
const topics = computed(() => (fields.value?.topics || []).filter(t => t && t.trim()))
const facts = computed(() => {
  const f = fields.value
  if (!f) return []
  const out = []
  if (f.caller_name) out.push({ label: 'Caller', value: f.caller_name })
  if (f.callback_number) out.push({ label: 'Call back on', value: f.callback_number })
  if (f.sentiment) out.push({ label: 'Caller seemed', value: f.sentiment })
  // The tenant's own fields, labelled as in the template version used.
  for (const cf of props.summary?.custom_fields || []) {
    const v = f[cf.key]
    if (typeof v === 'boolean') out.push({ label: cf.label, value: v ? 'Yes' : 'No' })
    else if (v && !(cf.type === 'choice' && String(v).toLowerCase() === 'unknown')) out.push({ label: cf.label, value: String(v) })
  }
  return out
})
const when = (t) => new Date(t).toLocaleString()
</script>

<style scoped>
.ais { padding: 10px 12px; border-radius: 8px; background: var(--bg-app); text-align: left; margin-top: 12px; }
.ais-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 6px; }
.ais-head h4 { display: inline-flex; align-items: center; gap: 6px; margin: 0; font-size: 13px; font-weight: 600; color: var(--text-primary); }
.ais-btn {
  background: white; border: 1px solid var(--border-color); border-radius: 6px;
  padding: 4px 10px; font-size: 12px; font-weight: 600; cursor: pointer; color: var(--text-primary);
}
.ais-btn:hover:not(:disabled) { border-color: var(--primary-color); color: var(--primary-color); }
.ais-btn:disabled { opacity: .6; cursor: default; }
.ais-icon { width: 14px; height: 14px; }
.ais-spin { animation: ais-spin 1s linear infinite; }
@keyframes ais-spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) { .ais-spin { animation: none; } }
.ais-state { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin: 4px 0; font-size: 12px; color: var(--text-muted); }
.ais-why { flex-basis: 100%; }
.ais-failed { color: #b91c1c; }
.ais-body { display: flex; flex-direction: column; gap: 8px; }
.ais-gist { margin: 0; font-size: 14px; line-height: 1.5; color: var(--text-primary); max-width: 72ch; }
.ais-facts { display: grid; grid-template-columns: max-content 1fr; gap: 2px 12px; margin: 0; font-size: 12px; }
.ais-facts dt { color: var(--text-muted); }
.ais-facts dd { margin: 0; color: var(--text-primary); }
.ais-label { font-size: 12px; color: var(--text-muted); }
.ais-todo ul { margin: 2px 0 0; padding-left: 18px; font-size: 13px; color: var(--text-primary); }
.ais-topics { display: flex; flex-wrap: wrap; gap: 4px; list-style: none; margin: 0; padding: 0; }
.ais-tag { display: inline-block; padding: 1px 8px; border-radius: 999px; background: white; border: 1px solid var(--border-color); font-size: 11px; color: var(--text-secondary); }
.ais-urgent { background: #fee2e2; border-color: #fecaca; color: #991b1b; font-weight: 600; margin-right: 4px; }
.ais-source { margin: 0; font-size: 11px; color: var(--text-muted); max-width: 72ch; }
</style>
