<template>
  <div class="rt-wrap">
    <AISummary :summary="tr.summary" :availability="sumAvail" :transcript-status="tr.status" :asking="summarizing"
      :error="sumError" @ask="summarize" />
    <section class="rt" aria-label="Transcript">
      <div class="rt-head">
        <h4>Transcript</h4>
        <div class="rt-actions">
          <template v-if="hasText">
            <button class="rt-btn" @click="copyText" title="Copy the transcript"><CopyIcon class="rt-icon" aria-hidden="true" /> Copy</button>
            <button class="rt-btn" @click="downloadText" title="Download as a text file"><DownloadIcon class="rt-icon" aria-hidden="true" /> .txt</button>
          </template>
          <button v-if="canAsk" class="rt-btn" :disabled="asking || busy" @click="ask" :title="askTitle">
            <FileTextIcon class="rt-icon" aria-hidden="true" /> {{ askLabel }}
          </button>
        </div>
      </div>

      <p v-if="loading" class="rt-state">Loading…</p>
      <template v-else>
        <p v-if="busy" class="rt-state" role="status">
          <RefreshIcon class="rt-icon rt-spin" aria-hidden="true" /> Transcribing…
          <span v-if="tr.error" class="rt-why">Retrying: {{ tr.error }}</span>
        </p>
        <p v-else-if="tr.status === 'failed'" class="rt-state rt-failed">
          Couldn't transcribe: {{ tr.error || 'the provider gave no reason' }}{{ hasText ? '. The transcript below is from the last run.' : '' }}
        </p>
        <p v-else-if="tr.status === 'skipped' && tr.error" class="rt-state">No transcript: {{ tr.error }}</p>
        <p v-if="askError" class="rt-state rt-failed" role="alert">{{ askError }}</p>
        <p v-if="hasText && tr.source === 'live'" class="rt-state">
          Transcribed live during the call, so times are close but not exact. Transcribe again for a pass over the whole recording.
        </p>

        <ol v-if="hasText" class="rt-lines">
          <li v-for="(line, i) in tr.lines" :key="i" class="rt-line" :class="sideClass(line.speaker)">
            <button class="rt-time" type="button" @click="$emit('seek', line.start)" :title="`Play from ${line.time}`">{{ line.time }}</button>
            <div class="rt-body">
              <span v-if="line.speaker" class="rt-speaker">{{ line.speaker }}</span>
              <p class="rt-text">{{ line.text }}</p>
            </div>
          </li>
        </ol>
        <p v-else-if="!busy && !tr.status" class="rt-state">
          {{ avail.available ? 'Not transcribed yet.' : (avail.reason || 'Transcription isn\'t available.') }}
        </p>
      </template>
    </section>
  </div>
</template>

<script setup>
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { FileText as FileTextIcon, RefreshCw as RefreshIcon, Copy as CopyIcon, Download as DownloadIcon } from 'lucide-vue-next'
import { callRecordingsAPI } from '../../services/api'
import AISummary from '../ai/AISummary.vue'

const props = defineProps({
  recordingId: { type: [Number, String], required: true },
})
const emit = defineEmits(['seek', 'status'])

const tr = ref({ status: '', lines: [] })
const avail = ref({ available: false })
const sumAvail = ref({ available: false })
const summarizing = ref(false)
const sumError = ref('')
const loading = ref(true)
const asking = ref(false)
const askError = ref('')
let timer = null

const open = (s) => ['queued', 'running'].includes(s)
const busy = computed(() => open(tr.value.status))
const hasText = computed(() => (tr.value.lines || []).length > 0)
const canAsk = computed(() => avail.value.available)
const askLabel = computed(() => {
  if (tr.value.status === 'failed' || tr.value.status === 'skipped') return 'Try again'
  return hasText.value ? 'Re-run' : 'Transcribe'
})
const askTitle = computed(() => avail.value.provider
  ? `Sends the audio, each side of the call separately, to ${avail.value.provider}`
  : 'Sends the audio to the speech provider')

// The first speaker on the left, the other on the right, like a chat.
const sideClass = (speaker) => {
  const first = (tr.value.lines || []).find(l => l.speaker)?.speaker
  if (!speaker) return ''
  return speaker === first ? 'rt-a' : 'rt-b'
}

const load = async () => {
  try {
    const res = await callRecordingsAPI.getTranscription(props.recordingId)
    tr.value = { lines: [], ...(Array.isArray(res.data) ? {} : res.data) }
    avail.value = res._meta?.transcription || { available: false }
    sumAvail.value = res._meta?.summary || { available: false }
    emit('status', tr.value.status)
  } catch (err) {
    askError.value = err.response?.data?.error || 'Couldn\'t load the transcript.'
  } finally {
    loading.value = false
  }
  schedule()
}

const schedule = () => {
  clearTimeout(timer)
  if (busy.value || open(tr.value.summary?.status)) timer = setTimeout(load, 3000)
}

const ask = async () => {
  asking.value = true
  askError.value = ''
  try {
    const res = await callRecordingsAPI.transcribe(props.recordingId)
    tr.value = { lines: [], ...res.data }
    emit('status', tr.value.status)
    schedule()
  } catch (err) {
    askError.value = err.response?.data?.error || 'Couldn\'t ask for a transcript.'
  } finally {
    asking.value = false
  }
}

const summarize = async () => {
  summarizing.value = true
  sumError.value = ''
  try {
    const res = await callRecordingsAPI.summarize(props.recordingId)
    tr.value = { lines: [], ...res.data }
    emit('status', tr.value.status)
    schedule()
  } catch (err) {
    sumError.value = err.response?.data?.error || 'Couldn\'t ask for a summary.'
  } finally {
    summarizing.value = false
  }
}

const plain = () => (tr.value.lines || [])
  .map(l => `[${l.time}] ${l.speaker ? l.speaker + ': ' : ''}${l.text}`).join('\n')
const copyText = () => navigator.clipboard?.writeText(plain()).catch(() => {})
const downloadText = () => {
  const url = URL.createObjectURL(new Blob([plain()], { type: 'text/plain' }))
  const a = document.createElement('a')
  a.href = url
  a.download = `transcript-${props.recordingId}.txt`
  a.click()
  URL.revokeObjectURL(url)
}

watch(() => props.recordingId, () => { loading.value = true; askError.value = ''; sumError.value = ''; load() }, { immediate: true })
onBeforeUnmount(() => clearTimeout(timer))
</script>

<style scoped>
.rt { border-top: 1px solid var(--border-color); padding-top: 12px; margin-top: 12px; text-align: left; }
.rt-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 8px; }
.rt-head h4 { margin: 0; font-size: 13px; font-weight: 600; color: var(--text-primary); }
.rt-actions { display: flex; gap: 6px; flex-wrap: wrap; }
.rt-btn {
  display: inline-flex; align-items: center; gap: 4px;
  background: white; border: 1px solid var(--border-color); border-radius: 6px;
  padding: 4px 10px; font-size: 12px; font-weight: 600; cursor: pointer; color: var(--text-primary);
}
.rt-btn:hover:not(:disabled) { border-color: var(--primary-color); color: var(--primary-color); }
.rt-btn:disabled { opacity: .6; cursor: default; }
.rt-icon { width: 14px; height: 14px; }
.rt-spin { animation: rt-spin 1s linear infinite; }
@keyframes rt-spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) { .rt-spin { animation: none; } }
.rt-state { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin: 4px 0; font-size: 12px; color: var(--text-muted); }
.rt-why { flex-basis: 100%; }
.rt-failed { color: #b91c1c; }
.rt-lines { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 8px; max-height: 320px; overflow-y: auto; }
.rt-line { display: flex; gap: 8px; align-items: flex-start; }
.rt-time {
  flex: none; min-width: 40px; padding: 2px 4px; border: none; background: none;
  font: 500 11px/1.6 ui-monospace, SFMono-Regular, Menlo, monospace; color: var(--text-muted); cursor: pointer; text-align: right;
}
.rt-time:hover { color: var(--primary-color); text-decoration: underline; }
.rt-body { flex: 1; min-width: 0; padding: 6px 10px; border-radius: 8px; background: var(--bg-app); }
.rt-b .rt-body { background: #eef4ff; }
.rt-speaker { display: block; font-size: 11px; font-weight: 600; color: var(--text-muted); margin-bottom: 2px; }
.rt-text { margin: 0; font-size: 13px; line-height: 1.45; color: var(--text-primary); max-width: 72ch; }
</style>
