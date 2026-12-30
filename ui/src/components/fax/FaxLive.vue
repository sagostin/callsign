<template>
  <div class="fl">
    <div v-if="draining" class="fl-banner" role="status">
      The fax server is restarting. Faxes in progress are finishing; new faxes wait until it's back.
    </div>

    <section class="fl-card">
      <header class="fl-head">
        <div>
          <h3>Faxes in progress</h3>
          <p class="fl-sub">Being sent, received or passed to a fax machine, and faxes waiting to retry. Updates every few seconds.</p>
        </div>
        <span class="fl-count" :class="{ busy: faxes.length }">{{ faxes.length }} in progress</span>
      </header>

      <div v-if="error" class="fl-error" role="alert">{{ error }}</div>

      <div class="fl-scroll">
        <table class="fl-table">
          <thead>
            <tr>
              <th>Fax</th>
              <th>Box</th>
              <th>State</th>
              <th>Attempt</th>
              <th>Trunk</th>
              <th>Started</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="loaded && !faxes.length">
              <td colspan="7" class="fl-empty">No faxes in progress.</td>
            </tr>
            <tr v-for="f in faxes" :key="f.id">
              <td>
                <div class="fl-dir">{{ f.direction === 'inbound' ? 'From' : 'To' }}</div>
                <div class="fl-num">{{ f.direction === 'inbound' ? (f.caller_number || 'Unknown') : f.callee_number }}</div>
                <div v-if="f.source_type === 'fax_line'" class="fl-note">from a fax machine</div>
              </td>
              <td>{{ f.box_name || '—' }}</td>
              <td>
                <span class="fl-state" :class="stateClass(f)">{{ stateLabel(f) }}</span>
                <div v-if="f.last_error && f.status === 'retry'" class="fl-note">{{ f.last_error }}</div>
              </td>
              <td class="nowrap">{{ attemptLabel(f) }}</td>
              <td class="fl-num">{{ f.leg?.gateway || '—' }}</td>
              <td class="nowrap">{{ since(f) }}</td>
              <td class="fl-actions">
                <button class="btn-link" @click="$emit('view', f.id)">View</button>
                <button v-if="canCancel(f)" class="btn-link danger" :disabled="cancelling === f.id" @click="cancel(f)">Stop</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { faxAPI } from '@/services/api'

defineEmits(['view'])

const faxes = ref([])
const draining = ref(false)
const loaded = ref(false)
const error = ref('')
const cancelling = ref(null)
const now = ref(Date.now())

const load = async () => {
  try {
    const { data } = await faxAPI.live()
    faxes.value = data.faxes || []
    draining.value = !!data.draining
    error.value = ''
  } catch (e) {
    error.value = e.response?.data?.error || "Couldn't load the faxes in progress."
  } finally {
    loaded.value = true
    now.value = Date.now()
  }
}

let timer = null
onMounted(() => {
  load()
  timer = setInterval(load, 3000)
})
onBeforeUnmount(() => clearInterval(timer))

const time = (t) => new Date(t).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })

const stateLabel = (f) => {
  switch (f.status) {
    case 'receiving': return 'Receiving'
    case 'bridging': return f.direction === 'inbound' ? 'Passing to fax machine' : 'Fax machine sending'
    case 'queued': return 'Queued'
    case 'sending': return 'Sending'
    case 'retry': return f.next_retry_at ? `Retry at ${time(f.next_retry_at)}` : 'Waiting to retry'
  }
  return f.status
}
const stateClass = (f) => (f.status === 'retry' || f.status === 'queued' ? 'wait' : 'live')

const attemptLabel = (f) => {
  if (f.direction !== 'outbound' || f.source_type === 'fax_line') return '—'
  const n = Math.max(f.attempts || 0, f.status === 'sending' ? 1 : 0)
  return n ? `${n} of ${(f.max_retries || 0) + 1}` : '—'
}

const since = (f) => {
  const start = new Date(f.leg?.started_at || f.started_at || f.created_at).getTime()
  const s = Math.max(0, Math.round((now.value - start) / 1000))
  if (s < 60) return `${s}s ago`
  if (s < 3600) return `${Math.floor(s / 60)}m ago`
  return time(start)
}

const canCancel = (f) => f.direction === 'outbound' && f.source_type !== 'fax_line' && ['queued', 'retry', 'sending'].includes(f.status)
const cancel = async (f) => {
  if (!(await askFirst(`Stop sending the fax to ${f.callee_number}?`, 'Stop'))) return
  cancelling.value = f.id
  try {
    await faxAPI.cancel(f.id)
    await load()
  } catch (e) {
    error.value = e.response?.data?.error || "Couldn't stop the fax."
  } finally {
    cancelling.value = null
  }
}
</script>

<style scoped>
.fl { display: flex; flex-direction: column; gap: 16px; }
.fl-banner { background: #fffbeb; border: 1px solid #f59e0b; color: #92400e; border-radius: 8px; padding: 10px 14px; font-size: 13px; }
.fl-card { background: white; border: 1px solid var(--border-color); border-radius: 8px; padding: 16px 20px; min-width: 0; }
.fl-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 12px; }
.fl-head h3 { margin: 0; font-size: 15px; }
.fl-sub { margin: 4px 0 0; font-size: 12px; color: var(--text-muted); max-width: 70ch; }
.fl-count { font-size: 12px; font-weight: 600; padding: 2px 10px; border-radius: 999px; background: #f1f5f9; color: #475569; white-space: nowrap; }
.fl-count.busy { background: #e0e7ff; color: #3730a3; }
.fl-error { font-size: 13px; color: #991b1b; margin-bottom: 8px; }
.fl-scroll { overflow-x: auto; }
.fl-table { width: 100%; border-collapse: collapse; }
.fl-table th { text-align: left; padding: 8px 10px; font-size: 10px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); border-bottom: 1px solid var(--border-color); }
.fl-table td { padding: 10px; border-bottom: 1px solid var(--border-color); font-size: 13px; vertical-align: top; }
.fl-table .nowrap { white-space: nowrap; }
.fl-empty { text-align: center; color: var(--text-muted); padding: 20px; }
.fl-dir { font-size: 11px; color: var(--text-muted); }
.fl-num { font-family: monospace; }
.fl-note { font-size: 12px; color: var(--text-muted); margin-top: 2px; }
.fl-state { font-size: 11px; font-weight: 600; padding: 2px 8px; border-radius: 4px; white-space: nowrap; }
.fl-state.live { background: #e0e7ff; color: #3730a3; }
.fl-state.wait { background: #fef3c7; color: #92400e; }
.fl-actions { white-space: nowrap; text-align: right; }
.fl-actions .btn-link { background: none; border: none; padding: 0; margin-left: 10px; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.fl-actions .btn-link.danger { color: #ef4444; }
.fl-actions .btn-link:disabled { opacity: 0.5; cursor: default; }
</style>
