<template>
  <div class="journey">
    <p v-if="loading" class="journey-note">Loading the call's journey…</p>
    <p v-else-if="error" class="journey-note error">{{ error }}</p>
    <p v-else-if="!steps.length" class="journey-note">
      No journey was recorded for this call. Calls made before journeys were added show only their summary.
    </p>
    <ol v-else class="ladder" aria-label="Call journey">
      <li v-for="step in steps" :key="step.id" class="rung" :class="toneOf(step.kind)">
        <span class="when" :title="clock(step.at)">{{ offset(step.at) }}</span>
        <span class="marker" aria-hidden="true">
          <component :is="iconOf(step.kind)" class="marker-icon" />
        </span>
        <span class="what">
          <span class="label">{{ step.label }}</span>
          <span v-if="step.detail" class="detail">{{ step.detail }}</span>
        </span>
      </li>
    </ol>

    <!-- The live transcript, when the call was transcribed as it happened.
         Provider text is shown as text only. -->
    <section v-if="transcript && transcript.lines.length" class="live-transcript" aria-label="Live transcript">
      <h4>Live transcript</h4>
      <ol>
        <li v-for="(line, i) in transcript.lines" :key="i">
          <span class="when">{{ line.time }}</span>
          <span class="who">{{ line.speaker }}</span>
          <span class="said">{{ line.text }}</span>
        </li>
      </ol>
    </section>
    <p v-else-if="transcript && transcript.status === 'running'" class="journey-note">The live transcript is still being saved.</p>
  </div>
</template>

<script setup>
// The journey of one call: where it went (a number, an IVR, a ring group,
// an extension, voicemail) and what happened at each step, from
// GET /cdr/:id/journey (models.CallEvent).
import { ref, watch } from 'vue'
import { ParkingCircle,
  PhoneCall, PhoneIncoming, CornerDownRight, ListTree, Hash, Clock, Users, User,
  BellRing, PhoneMissed, BellOff, Forward, Voicemail, ListOrdered, Asterisk, Route,
  Ban, PhoneOff, Headphones, LogIn, ListChecks, Megaphone, Disc, MessageSquareText
} from 'lucide-vue-next'
import { cdrAPI } from '@/services/api'

const props = defineProps({
  recordId: { type: [Number, String], required: true }
})

const steps = ref([])
const transcript = ref(null)
const start = ref(null)
const loading = ref(false)
const error = ref('')

const load = async () => {
  loading.value = true
  error.value = ''
  try {
    const res = await cdrAPI.journey(props.recordId)
    steps.value = res.data?.steps || []
    transcript.value = res.data?.transcript || null
    start.value = res.data?.start ? new Date(res.data.start) : null
  } catch (e) {
    error.value = "The call's journey couldn't be loaded: " + (e.message || 'unknown error')
    steps.value = []
    transcript.value = null
  } finally {
    loading.value = false
  }
}
watch(() => props.recordId, load, { immediate: true })

const icons = {
  call: PhoneCall, number: PhoneIncoming, transfer: CornerDownRight, ivr: ListTree,
  key: Hash, time: Clock, ring_group: Users, extension: User, ring: BellRing,
  answered: PhoneCall, no_answer: PhoneMissed, dnd: BellOff, forward: Forward,
  voicemail: Voicemail, queue: ListOrdered, feature_code: Asterisk, route: Route,
  blocked: Ban, hangup: PhoneOff, monitor: Headphones, hot_desk: LogIn, rule: ListChecks, page: Megaphone,
  recording: Disc, text: MessageSquareText, park: ParkingCircle, park_returned: ParkingCircle
}
const iconOf = (kind) => icons[kind] || CornerDownRight

const toneOf = (kind) => ({
  answered: 'good', no_answer: 'warn', dnd: 'warn', blocked: 'bad', hangup: 'end'
}[kind] || '')

// Time since the call started: +1.7s, +1:05.
const offset = (at) => {
  if (!start.value) return ''
  const secs = Math.max(0, (new Date(at) - start.value) / 1000)
  if (secs < 60) return `+${secs.toFixed(1)}s`
  const m = Math.floor(secs / 60)
  return `+${m}:${String(Math.floor(secs % 60)).padStart(2, '0')}`
}
const clock = (at) => new Date(at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit', second: '2-digit' })
</script>

<style scoped>
.journey { padding: 4px 0; }
.journey-note { margin: 0; font-size: 12px; color: var(--text-muted); }
.journey-note.error { color: #dc2626; }

.ladder { list-style: none; margin: 0; padding: 0; }
.rung {
  display: grid;
  grid-template-columns: 56px 24px 1fr;
  align-items: start;
  column-gap: 10px;
  position: relative;
  padding-bottom: 10px;
}
.rung:last-child { padding-bottom: 0; }
/* the ladder's rail, between markers */
.rung:not(:last-child)::after {
  content: '';
  position: absolute;
  left: calc(56px + 10px + 11px);
  top: 24px;
  bottom: 0;
  width: 2px;
  background: var(--border-color);
}

.when {
  font-family: monospace;
  font-size: 11px;
  color: var(--text-muted);
  text-align: right;
  padding-top: 4px;
  font-variant-numeric: tabular-nums;
}
.marker {
  width: 24px; height: 24px; border-radius: 50%;
  display: flex; align-items: center; justify-content: center;
  background: #eef2ff; color: var(--primary-color);
  border: 1px solid #c7d2fe;
}
.marker-icon { width: 12px; height: 12px; }
.what { display: flex; flex-direction: column; gap: 1px; padding-top: 3px; min-width: 0; }
.label { font-size: 13px; color: var(--text-primary); }
.detail { font-size: 11px; color: var(--text-muted); }

.rung.good .marker { background: #dcfce7; color: #15803d; border-color: #bbf7d0; }
.rung.warn .marker { background: #fef3c7; color: #b45309; border-color: #fde68a; }
.rung.bad .marker { background: #fee2e2; color: #b91c1c; border-color: #fecaca; }
.rung.end .marker { background: #f3f4f6; color: #4b5563; border-color: #e5e7eb; }
.rung.good .label { font-weight: 600; }

.live-transcript {
  margin-top: var(--spacing-md, 16px);
  border-top: 1px solid var(--border-color);
  padding-top: var(--spacing-sm, 8px);
}
.live-transcript h4 {
  margin: 0 0 6px;
  font-size: var(--text-sm, 13px);
  font-weight: var(--font-semibold, 600);
}
.live-transcript ol {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-height: 320px;
  overflow-y: auto;
}
.live-transcript li {
  display: grid;
  grid-template-columns: 3rem 9rem 1fr;
  gap: 8px;
  font-size: var(--text-sm, 13px);
  line-height: 1.45;
}
.live-transcript .when {
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
}
.live-transcript .who {
  color: var(--text-muted);
  font-weight: var(--font-semibold, 600);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.live-transcript .said {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
