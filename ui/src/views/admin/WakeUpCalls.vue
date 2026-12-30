<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Wake-up and reminder calls</h2>
      <p class="text-muted text-sm">
        Calls that ring an extension at a set time, set here, through the API or from the phone with the wake-up feature code.
      </p>
    </div>
    <div class="header-actions">
      <button class="btn-primary" @click="$router.push('/admin/wake-up-calls/new')">+ Schedule a call</button>
    </div>
  </div>

  <div class="filters" role="group" aria-label="Show">
    <button v-for="f in FILTERS" :key="f.key" class="filter" :class="{ on: filter === f.key }" :aria-pressed="filter === f.key" @click="setFilter(f.key)">
      {{ f.label }}
    </button>
  </div>

  <DataTable :columns="columns" :data="calls" actions>
    <template #extension="{ row }">
      <span class="ext">{{ row.extension }}</span>
      <span class="purpose">{{ PURPOSES[row.purpose] || 'Wake-up call' }}</span>
    </template>
    <template #time="{ row }">
      {{ row.time }} <span class="muted">{{ REPEATS[row.recurrence] }}</span>
    </template>
    <template #next_run_at="{ row }">
      <span v-if="row.status === 'ringing'">Ringing now<span v-if="row.attempts > 1" class="muted"> · try {{ row.attempts }}</span></span>
      <span v-else-if="row.next_run_at">{{ formatWhen(row.next_run_at) }}</span>
      <span v-else class="muted">—</span>
    </template>
    <template #status="{ row }">
      <StatusBadge :status="statusLabel(row)" />
    </template>
    <template #last_result="{ row }">
      <span class="result">{{ row.last_result || '—' }}</span>
      <span v-if="row.source && row.source !== 'portal'" class="muted source">{{ SOURCES[row.source] }}</span>
    </template>
    <template #actions="{ row }">
      <button class="btn-link" @click="$router.push(`/admin/wake-up-calls/${row.id}`)">Edit</button>
      <button v-if="isWaiting(row)" class="btn-link text-bad" @click="cancelCall(row)">Cancel</button>
    </template>
  </DataTable>
  <p v-if="loaded && !calls.length" class="empty">
    {{ filter === 'waiting' ? 'Nothing scheduled.' : 'No scheduled calls yet.' }}
  </p>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { wakeupCallsAPI } from '../../services/api'

const toast = inject('toast')

const PURPOSES = { wakeup: 'Wake-up call', reminder: 'Reminder', check_in: 'Check-in call' }
const REPEATS = { once: '', daily: 'every day', weekdays: 'weekdays' }
const SOURCES = { api: 'Set through the API', feature_code: 'Set from the phone' }
const OUTCOMES = { confirmed: 'Confirmed', answered: 'Answered', no_answer: 'No answer', busy: 'Busy', failed: 'Failed', missed: 'Missed', dnd: 'Skipped (DND)' }
const FILTERS = [{ key: 'waiting', label: 'Scheduled' }, { key: 'all', label: 'All' }]
const WAITING = ['pending', 'active', 'ringing']

const columns = [
  { key: 'extension', label: 'Extension' },
  { key: 'time', label: 'Time' },
  { key: 'next_run_at', label: 'Next' },
  { key: 'status', label: 'Status' },
  { key: 'last_result', label: 'Last result' },
]

const calls = ref([])
const loaded = ref(false)
const filter = ref('waiting')

const isWaiting = (row) => WAITING.includes(row.status)
const statusLabel = (row) => {
  if (row.status === 'ringing') return 'ringing'
  if (isWaiting(row)) return 'pending'
  if (row.status === 'cancelled') return 'cancelled'
  return OUTCOMES[row.outcome] || row.status
}
const formatWhen = (iso) => {
  const d = new Date(iso)
  const today = new Date()
  const sameDay = d.toDateString() === today.toDateString()
  const time = d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
  return sameDay ? `Today ${time}` : `${d.toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric' })} ${time}`
}

const load = async () => {
  try {
    const res = await wakeupCallsAPI.list(filter.value === 'waiting' ? { status: WAITING.join(',') } : {})
    calls.value = res.data || []
  } catch (err) {
    toast?.error(err.message || 'Failed to load scheduled calls')
    calls.value = []
  } finally {
    loaded.value = true
  }
}
const setFilter = (key) => { filter.value = key; load() }
onMounted(load)

const cancelCall = async (row) => {
  if (!(await askFirst(`Cancel the ${(PURPOSES[row.purpose] || 'call').toLowerCase()} for ${row.extension}?`, 'Cancel it', { keep: 'Keep it' }))) return
  try {
    await wakeupCallsAPI.cancel(row.id)
    await load()
    toast?.success('Call cancelled')
  } catch (err) {
    toast?.error(err.message || 'Failed to cancel the call')
  }
}
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; gap: 16px; margin-bottom: 16px; }
.header-content p { max-width: 60ch; }
.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; font-size: 13px; white-space: nowrap; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 600; cursor: pointer; }
.text-bad { color: var(--status-bad); }

.filters { display: flex; gap: 4px; margin-bottom: 12px; }
.filter { background: none; border: 1px solid var(--border-color); border-radius: 99px; padding: 4px 12px; font-size: 12px; color: var(--text-secondary, var(--text-muted)); cursor: pointer; }
.filter.on { border-color: var(--primary-color); color: var(--primary-color); font-weight: 600; }

.ext { font-weight: 600; display: block; }
.purpose, .muted { font-size: 12px; color: var(--text-muted); }
.source { display: block; }
.result { display: block; max-width: 34ch; }
.empty { color: var(--text-muted); font-size: 13px; padding: 16px 0; }
</style>
