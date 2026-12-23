<template>
  <Teleport to="body">
  <div class="fv-overlay" @click.self="emit('close')" @keydown.esc="emit('close')">
    <div class="fv-card" role="dialog" aria-modal="true" :aria-label="title">
      <header class="fv-head">
        <div>
          <h3>{{ title }}</h3>
          <p class="fv-sub" v-if="job">
            {{ when(job.started_at || job.created_at) }}
            <template v-if="job.fax_box"> · {{ job.fax_box.name }}</template>
            <template v-if="bridged"> · passed through</template>
            <template v-else> · {{ job.pages || 0 }} {{ job.pages === 1 ? 'page' : 'pages' }}</template>
          </p>
        </div>
        <div class="fv-head-actions">
          <span v-if="job?.partial" class="fv-pill warn">Partly received</span>
          <span v-else-if="job && job.status === 'failed'" class="fv-pill bad">Failed</span>
          <button class="fv-close" @click="emit('close')" aria-label="Close"><XIcon :size="16" /></button>
        </div>
      </header>

      <div class="fv-body">
        <div class="fv-doc">
          <p v-if="loading" class="fv-note">Loading…</p>
          <p v-else-if="docError" class="fv-note">{{ docError }}</p>
          <iframe v-else-if="pdfUrl" :src="pdfUrl" class="fv-pdf" title="Fax document"></iframe>
          <p v-else-if="bridged" class="fv-note">This fax was passed straight through between the carrier and a fax machine, so the PBX kept no copy.</p>
          <p v-else class="fv-note">No pages were received, so there is no document.</p>
        </div>

        <aside class="fv-side" v-if="job">
          <dl class="fv-facts">
            <dt>From</dt><dd>{{ [job.caller_id_name, job.caller_number].filter(Boolean).join(' · ') || 'Unknown' }}</dd>
            <dt>To</dt><dd>{{ job.callee_number || '—' }}</dd>
            <template v-if="job.remote_id"><dt>{{ job.direction === 'inbound' ? 'Sender ID' : 'Receiver ID' }}</dt><dd>{{ job.remote_id }}</dd></template>
            <template v-if="job.result_text"><dt>Result</dt><dd>{{ job.result_text }}</dd></template>
          </dl>

          <h4>Attempts</h4>
          <p v-if="!legs.length" class="fv-note small">No attempts recorded.</p>
          <ol class="fv-legs">
            <li v-for="leg in legs" :key="leg.id" :class="'o-' + leg.outcome">
              <div class="fv-leg-top">
                <strong>{{ legLabel(leg) }}</strong>
                <span class="fv-outcome">{{ outcomeLabel(leg.outcome) }}</span>
              </div>
              <div class="fv-leg-meta">
                <template v-if="leg.kind === 'delivery' || leg.kind === 'notify'">
                  <span>{{ leg.target }}</span>
                  <span v-if="leg.result_text && leg.outcome !== 'success'">{{ leg.result_text }}</span>
                </template>
                <template v-else-if="leg.kind === 'bridge'">
                  <span>{{ leg.target }}</span>
                  <span v-if="leg.gateway">via {{ leg.gateway }}</span>
                  <span>{{ leg.result_text }}</span>
                  <span v-if="leg.hangup_cause && leg.outcome !== 'success'">{{ leg.hangup_cause }}</span>
                </template>
                <template v-else>
                  <span>{{ leg.transferred_pages }}/{{ leg.pages || leg.transferred_pages }} pages</span>
                  <span v-if="leg.transfer_rate">{{ leg.transfer_rate }} bps</span>
                  <span>{{ leg.used_t38 ? 'T.38' : 'Audio (G.711)' }}</span>
                  <span>ECM {{ leg.ecm ? 'on' : 'off' }}</span>
                  <span v-if="leg.bad_rows">{{ leg.bad_rows }} bad rows</span>
                  <span v-if="leg.hangup_cause">{{ leg.hangup_cause }}</span>
                  <span v-if="leg.result_text">{{ leg.result_text }}</span>
                </template>
                <span>{{ duration(leg) }}</span>
              </div>
            </li>
          </ol>

          <h4>Delivery</h4>
          <p v-if="!deliveries.length" class="fv-note small">{{ job.status === 'complete' || job.partial || job.status === 'failed' ? 'Nowhere to deliver to.' : 'Delivered once the fax is finished.' }}</p>
          <ul class="fv-legs">
            <li v-for="d in deliveries" :key="d.id" :class="'d-' + d.status">
              <div class="fv-leg-top">
                <strong>{{ channelLabel(d) }}</strong>
                <span class="fv-outcome">{{ deliveryState(d) }}</span>
              </div>
              <div class="fv-leg-meta">
                <span class="fv-target">{{ d.target }}</span>
                <span v-if="d.event !== 'received'">{{ d.event === 'sent' ? 'Sent notice' : 'Failure notice' }}</span>
                <span v-if="d.attempts > 1">{{ d.attempts }} tries</span>
                <span v-if="d.last_error && d.status !== 'done'">{{ d.last_error }}</span>
              </div>
            </li>
          </ul>
        </aside>
      </div>

      <footer class="fv-actions">
        <button class="fv-btn" v-if="job && job.direction === 'inbound'" @click="toggleRead">
          {{ job.read_at ? 'Mark unread' : 'Mark read' }}
        </button>
        <button class="fv-btn" v-if="canRedeliver" :disabled="redelivering" @click="redeliver">Deliver again</button>
        <span class="fv-spacer"></span>
        <button class="fv-btn" :disabled="!job || !job.pages" @click="download('tiff')">Download TIFF</button>
        <button class="fv-btn primary" :disabled="!job || !job.pages" @click="download('pdf')">Download PDF</button>
      </footer>
    </div>
  </div>
  </Teleport>
</template>

<script setup>
import { ref, computed, onMounted, onBeforeUnmount, inject } from 'vue'
import { X as XIcon } from 'lucide-vue-next'
import { faxAPI } from '@/services/api'

const props = defineProps({ jobId: { type: [Number, String], required: true } })
const emit = defineEmits(['close', 'changed'])
const toast = inject('toast', null)

const job = ref(null)
const loading = ref(true)
const docError = ref('')
const pdfUrl = ref('')

const legs = computed(() => (job.value?.legs || []).filter(l => l.kind !== 'delivery' && l.kind !== 'notify'))
const deliveries = ref([])
const redelivering = ref(false)
const bridged = computed(() => job.value?.phase === 'BRIDGED')
const canRedeliver = computed(() => job.value && !bridged.value && (
  job.value.direction === 'inbound' ? (job.value.status === 'complete' || job.value.partial) : ['complete', 'failed'].includes(job.value.status)))
const title = computed(() => {
  if (!job.value) return 'Fax'
  return job.value.direction === 'inbound'
    ? `Fax from ${job.value.caller_id_name || job.value.caller_number || 'unknown'}`
    : `Fax to ${job.value.callee_number || 'unknown'}`
})

const when = (t) => t ? new Date(t).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : ''
const legLabel = (l) => ({
  reception: 'Received call', transmission: `Send attempt ${l.attempt || ''}`.trim(), bridge: 'Passed through',
  delivery: l.channel === 'email' ? 'Email' : `Delivery (${l.channel})`, notify: 'Notification',
}[l.kind] || l.kind)
const channelLabel = (d) => ({ email: d.email_kind === 'report' ? 'Email (report)' : 'Email', webhook: 'Webhook', extension: 'Fax machine on extension' }[d.channel] || d.channel)
const clock = (t) => t ? new Date(t).toLocaleTimeString(undefined, { timeStyle: 'short' }) : ''
const deliveryState = (d) => ({
  done: 'Delivered', failed: 'Failed', skipped: 'Not needed',
  waiting: 'If the above fail',
  pending: d.attempts ? `Retry at ${clock(d.next_at)}` : 'Sending…',
}[d.status] || d.status)
const outcomeLabel = (o) => ({ success: 'OK', failure: 'Failed', partial: 'Partial', skipped: 'Skipped' }[o] || o || '')
const duration = (l) => {
  if (!l.started_at || !l.ended_at) return ''
  const s = Math.max(0, Math.round((new Date(l.ended_at) - new Date(l.started_at)) / 1000))
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`
}

onMounted(async () => {
  try {
    const res = await faxAPI.get(props.jobId)
    job.value = res.data?.job || null
    deliveries.value = res.data?.deliveries || []
    emit('changed', job.value)
    if (job.value?.pages) {
      const doc = await faxAPI.download(props.jobId, 'pdf')
      pdfUrl.value = URL.createObjectURL(new Blob([doc.data], { type: 'application/pdf' }))
    }
  } catch (err) {
    docError.value = err.response?.status === 404 ? 'The fax document is no longer stored.' : 'Could not load the fax.'
  } finally {
    loading.value = false
  }
})
onBeforeUnmount(() => { if (pdfUrl.value) URL.revokeObjectURL(pdfUrl.value) })

async function redeliver() {
  redelivering.value = true
  try {
    await faxAPI.redeliver(job.value.id)
    const res = await faxAPI.get(props.jobId, { mark_read: false })
    deliveries.value = res.data?.deliveries || []
    toast?.success?.('Delivering again')
  } catch (err) {
    toast?.error?.(err.response?.data?.error || 'Could not deliver the fax again')
  } finally {
    redelivering.value = false
  }
}

async function toggleRead() {
  const read = !job.value.read_at
  try {
    await faxAPI.markRead(job.value.id, read)
    job.value.read_at = read ? new Date().toISOString() : null
    emit('changed', job.value)
  } catch (err) {
    toast?.error?.(err.message, 'Could not update the fax')
  }
}

async function download(format) {
  try {
    const res = await faxAPI.download(job.value.id, format)
    const url = URL.createObjectURL(res.data)
    const a = document.createElement('a')
    a.href = url
    a.download = `fax-${job.value.uuid?.slice(0, 8) || job.value.id}.${format === 'tiff' ? 'tif' : 'pdf'}`
    a.click()
    URL.revokeObjectURL(url)
  } catch (err) {
    toast?.error?.(err.message, 'Download failed')
  }
}
</script>

<style scoped>
.fv-overlay { position: fixed; inset: 0; z-index: var(--z-modal, 1000); display: flex; align-items: center; justify-content: center; background: rgba(0, 0, 0, 0.5); padding: 24px; }
.fv-card { background: var(--bg-primary, white); border-radius: var(--radius-md, 8px); width: 100%; max-width: 1040px; height: min(860px, 92vh); display: flex; flex-direction: column; overflow: hidden; }
.fv-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; padding: 14px 20px; border-bottom: 1px solid var(--border-color); }
.fv-head h3 { margin: 0; font-size: 16px; font-weight: 700; }
.fv-sub { margin: 2px 0 0; font-size: 12px; color: var(--text-muted); }
.fv-head-actions { display: flex; align-items: center; gap: 8px; }
.fv-close { background: none; border: none; cursor: pointer; color: var(--text-muted); padding: 4px; display: flex; }
.fv-pill { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 999px; }
.fv-pill.warn { background: #fef3c7; color: #92400e; }
.fv-pill.bad { background: #fee2e2; color: #991b1b; }
.fv-body { flex: 1; min-height: 0; display: grid; grid-template-columns: 1fr 300px; }
.fv-doc { background: var(--bg-secondary, #f3f4f6); display: flex; align-items: stretch; justify-content: center; min-height: 0; }
.fv-pdf { width: 100%; height: 100%; border: 0; }
.fv-note { margin: auto; padding: 24px; color: var(--text-muted); text-align: center; font-size: 13px; }
.fv-note.small { margin: 0; padding: 0; text-align: left; font-size: 12px; }
.fv-side { border-left: 1px solid var(--border-color); padding: 16px; overflow-y: auto; font-size: 13px; }
.fv-side h4 { font-size: 12px; text-transform: uppercase; letter-spacing: 0.04em; color: var(--text-muted); margin: 18px 0 8px; }
.fv-facts { display: grid; grid-template-columns: auto 1fr; gap: 4px 12px; margin: 0; }
.fv-facts dt { color: var(--text-muted); }
.fv-facts dd { margin: 0; word-break: break-word; }
.fv-legs { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 8px; }
.fv-legs li { border: 1px solid var(--border-color); border-radius: 6px; padding: 8px 10px; }
.fv-legs li.o-success .fv-outcome { color: #15803d; }
.fv-legs li.o-partial .fv-outcome { color: #b45309; }
.fv-legs li.o-failure .fv-outcome { color: #b91c1c; }
.fv-legs li.d-done .fv-outcome { color: #15803d; }
.fv-legs li.d-failed .fv-outcome { color: #b91c1c; }
.fv-legs li.d-waiting, .fv-legs li.d-skipped { opacity: 0.7; }
.fv-target { overflow-wrap: anywhere; }
.fv-leg-top { display: flex; justify-content: space-between; gap: 8px; }
.fv-outcome { font-size: 12px; font-weight: 600; color: var(--text-muted); }
.fv-leg-meta { display: flex; flex-wrap: wrap; gap: 4px 10px; margin-top: 4px; font-size: 12px; color: var(--text-muted); }
.fv-actions { display: flex; align-items: center; gap: 8px; padding: 12px 20px; border-top: 1px solid var(--border-color); }
.fv-spacer { flex: 1; }
.fv-btn { background: white; border: 1px solid var(--border-color); padding: 8px 14px; border-radius: var(--radius-sm, 6px); font-weight: 500; cursor: pointer; font-size: 13px; }
.fv-btn.primary { background: var(--primary-color, #2563eb); border-color: var(--primary-color, #2563eb); color: white; }
.fv-btn:disabled { opacity: 0.5; cursor: not-allowed; }
@media (max-width: 760px) {
  .fv-body { grid-template-columns: 1fr; grid-template-rows: 1fr auto; }
  .fv-side { border-left: 0; border-top: 1px solid var(--border-color); max-height: 40%; }
}
</style>
