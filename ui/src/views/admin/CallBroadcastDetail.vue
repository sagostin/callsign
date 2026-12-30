<template>
  <div>
    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <template v-if="b">
      <div class="view-header">
        <div>
          <router-link class="back" to="/admin/call-broadcast">← Call Broadcast</router-link>
          <h2>{{ b.name }} <StatusBadge :status="b.status" /></h2>
        </div>
        <div class="header-actions">
          <button v-if="live" class="btn-secondary" :disabled="busy" @click="stop">{{ b.status === 'scheduled' ? 'Take off schedule' : 'Pause' }}</button>
          <button v-if="b.status !== 'running' && b.status !== 'completed'" class="btn-secondary" @click="router.push(`/admin/call-broadcast/${b.id}/edit`)">Edit</button>
          <button class="btn-secondary" @click="router.push(`/admin/call-broadcast/new?copy=${b.id}`)">Copy</button>
          <button v-if="canStart" class="btn-primary" :disabled="busy" @click="start()">{{ b.started_at ? 'Resume' : 'Start now' }}</button>
        </div>
      </div>

      <p v-if="b.note" class="notice" role="status">{{ b.note }}</p>
      <p v-else-if="b.waiting" class="notice" role="status">Waiting for calling hours. Calls go on at {{ b.window_start || 'the start of the next weekday' }}.</p>
      <p v-else-if="b.scheduled_local" class="notice" role="status">Starts {{ localTime(b.scheduled_local) }} ({{ timezone }}).</p>

      <div v-if="canStart" class="card schedule">
        <label for="bd-at">Or start later</label>
        <input id="bd-at" v-model="at" type="datetime-local" class="input-field">
        <button class="btn-secondary" :disabled="!at || busy" @click="start(at)">Schedule</button>
        <span class="help-text">{{ timezone }} time</span>
      </div>

      <dl class="card facts">
        <div><dt>Message</dt><dd>{{ b.say || soundName(b.play) || 'None yet' }}</dd></div>
        <div><dt>Calls come from</dt><dd>{{ b.caller_id || 'Not chosen' }}</dd></div>
        <div><dt>Calling hours</dt><dd>{{ hours }}</dd></div>
        <div><dt>Calls at once</dt><dd>{{ b.concurrent_limit }}</dd></div>
        <div><dt>If nobody answers</dt><dd>{{ b.retry_attempts ? `Up to ${b.retry_attempts} more ${b.retry_attempts === 1 ? 'try' : 'tries'}, ${Math.round(b.retry_delay / 60)} min apart` : 'Not tried again' }}</dd></div>
      </dl>

      <div class="progress" role="progressbar" :aria-valuenow="b.counts.progress" aria-valuemin="0" aria-valuemax="100" aria-label="Called">
        <div class="bar" :style="{ width: b.counts.progress + '%' }"></div>
      </div>
      <div class="filters" role="group" aria-label="Show">
        <button v-for="f in filters" :key="f.key" class="filter" :class="{ active: filter === f.key }" :aria-pressed="filter === f.key" @click="setFilter(f.key)">
          {{ f.label }} <strong>{{ f.count }}</strong>
        </button>
      </div>

      <DataTable :columns="columns" :data="people"
      :filtered="!!filter" empty="Nobody is on this broadcast's list.">
        <template #status="{ row }">
          {{ LABELS[row.status] || row.status }}
          <span v-if="row.opted_out" class="sub">Asked not to be called again</span>
        </template>
        <template #result="{ row }">
          {{ row.result && row.result !== LABELS[row.status] ? row.result : '' }}
          <span v-if="row.status === 'pending' && row.next_at" class="sub">Next try {{ clock(row.next_at) }}</span>
        </template>
        <template #started_at="{ value }">{{ value ? clock(value) : '' }}</template>
        <template #duration_s="{ value }">{{ value ? `${value} s` : '' }}</template>
      </DataTable>
      <div v-if="total > PAGE" class="pager">
        <button class="btn-secondary" :disabled="offset === 0" @click="page(-1)">Previous</button>
        <span>{{ offset + 1 }}–{{ Math.min(offset + PAGE, total) }} of {{ total }}</span>
        <button class="btn-secondary" :disabled="offset + PAGE >= total" @click="page(1)">Next</button>
      </div>
    </template>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, onUnmounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { broadcastAPI } from '../../services/api'

const PAGE = 50
const LABELS = {
  pending: 'Not called yet', calling: 'Calling', answered: 'Answered', busy: 'Busy',
  no_answer: 'No answer', failed: 'Failed', skipped: 'Skipped'
}

const route = useRoute()
const router = useRouter()
const toast = inject('toast')
const id = route.params.id

const b = ref(null)
const timezone = ref('')
const people = ref([])
const total = ref(0)
const offset = ref(0)
const filter = ref('')
const at = ref('')
const busy = ref(false)
const loadError = ref('')

const columns = [
  { key: 'number', label: 'Number' },
  { key: 'status', label: 'Status' },
  { key: 'result', label: 'Details' },
  { key: 'attempts', label: 'Tries', width: '80px' },
  { key: 'started_at', label: 'Last call' },
  { key: 'duration_s', label: 'Length', width: '90px' }
]

const live = computed(() => ['running', 'scheduled'].includes(b.value?.status))
const canStart = computed(() => ['draft', 'paused'].includes(b.value?.status))
const filters = computed(() => {
  const c = b.value.counts
  return [{ key: '', label: 'Everyone', count: c.total },
    ...Object.entries(LABELS).map(([key, label]) => ({ key, label, count: c[key] }))
      .filter((f) => f.count || f.key === filter.value)]
})
const hours = computed(() => {
  const span = b.value.window_start ? `${b.value.window_start} to ${b.value.window_end}` : 'Any time'
  return b.value.weekdays_only ? `${span}, weekdays` : span
})

const localTime = (s) => new Date(s).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })
const clock = (s) => new Date(s).toLocaleString([], { dateStyle: 'short', timeStyle: 'short' })
const soundName = (p) => (p ? p.split('/').pop() : '')

const load = async () => {
  try {
    const [one, list] = await Promise.all([
      broadcastAPI.get(id),
      broadcastAPI.recipients(id, { status: filter.value || undefined, limit: PAGE, offset: offset.value })
    ])
    b.value = one.data
    timezone.value = one._meta?.timezone || ''
    people.value = list.data || []
    total.value = list._meta?.total || 0
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The broadcast couldn't be loaded."
  }
}

const setFilter = (key) => { filter.value = key; offset.value = 0; load() }
const page = (by) => { offset.value += by * PAGE; load() }

let timer = null
onMounted(() => {
  load()
  timer = setInterval(() => {
    if (!document.hidden && (live.value || b.value?.counts.calling)) load()
  }, 5000)
})
onUnmounted(() => clearInterval(timer))

const act = async (fn, done, failed) => {
  busy.value = true
  try {
    await fn()
    toast?.success(done)
  } catch (e) {
    toast?.error(e.message || failed)
  } finally {
    busy.value = false
    await load()
  }
}

const start = async (when) => {
  const n = b.value.counts.pending
  const people = `${n} ${n === 1 ? 'person' : 'people'}`
  if (!(await askFirst(when ? `Call ${people} from ${localTime(when)}?` : `Call ${people} now?`, 'Start calling', { danger: false }))) return
  act(() => broadcastAPI.start(id, when), when ? 'Broadcast scheduled' : 'Broadcast started', "The broadcast couldn't be started.")
}
const stop = () => act(() => broadcastAPI.stop(id), 'Broadcast paused', "The broadcast couldn't be paused.")
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: flex-end; flex-wrap: wrap; gap: 12px; margin-bottom: 16px; }
.view-header h2 { margin: 4px 0 0; display: flex; align-items: center; gap: 10px; }
.back { font-size: 12px; color: var(--text-muted); }
.header-actions { display: flex; gap: 8px; flex-wrap: wrap; }
.btn-primary, .btn-secondary { padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-primary:disabled, .btn-secondary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; cursor: pointer; }
.notice { background: #fffbeb; border: 1px solid #fde68a; color: #92400e; border-radius: 6px; padding: 10px 14px; font-size: 13px; margin: 0 0 16px; }
.card { background: white; border: 1px solid var(--border-color); border-radius: 8px; padding: 14px 16px; margin: 0 0 16px; }
.schedule { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; font-size: 13px; }
.facts { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 14px; }
.facts dt { font-size: 11px; font-weight: 600; text-transform: uppercase; color: var(--text-muted); margin-bottom: 4px; }
.facts dd { margin: 0; font-size: 13px; overflow-wrap: anywhere; }
.progress { height: 8px; background: #e2e8f0; border-radius: 4px; overflow: hidden; margin-bottom: 12px; }
.bar { height: 100%; background: var(--primary-color); transition: width 0.3s; }
.filters { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 12px; }
.filter { background: white; border: 1px solid var(--border-color); border-radius: 16px; padding: 5px 12px; font-size: 12px; cursor: pointer; }
.filter.active { border-color: var(--primary-color); color: var(--primary-color); }
.sub, .help-text { font-size: 12px; color: var(--text-muted); }
.sub { display: block; }
.input-field { padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; }
.pager { display: flex; align-items: center; justify-content: center; gap: 12px; margin-top: 12px; font-size: 13px; }
.form-error { color: #b91c1c; font-size: 13px; }
</style>
