<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Call History</h2>
    </div>
    <div class="header-actions">
      <button class="btn-secondary" @click="exportCSV">
        <DownloadIcon class="btn-icon-left" />
        Export CSV
      </button>
    </div>
  </div>

  <!-- Stats Row -->
  <div class="stats-row">
    <div class="stat-card">
      <span class="stat-value">{{ total }}</span>
      <span class="stat-label">Total calls</span>
    </div>
    <div class="stat-card">
      <span class="stat-value">{{ statuses.Answered || 0 }}</span>
      <span class="stat-label">Answered</span>
    </div>
    <div class="stat-card">
      <span class="stat-value">{{ (statuses.Missed || 0) + (statuses['No Answer'] || 0) }}</span>
      <span class="stat-label">Missed</span>
    </div>
    <div class="stat-card">
      <span class="stat-value">{{ statuses.Voicemail || 0 }}</span>
      <span class="stat-label">Voicemail</span>
    </div>
  </div>

  <!-- Filters -->
  <div class="filter-bar">
    <div class="search-box">
      <SearchIcon class="search-icon" />
      <input aria-label="Search calls" type="text" v-model="searchQuery" placeholder="Search calls and notes" class="search-input">
    </div>
    
    <div class="filter-group">
      <label for="cdr-date-range">Date Range</label>
      <input id="cdr-date-range" type="date" v-model="filters.startDate" class="filter-input">
      <span class="filter-sep">to</span>
      <input type="date" aria-label="Date range, to" v-model="filters.endDate" class="filter-input">
    </div>

    <select aria-label="Extension" v-model="filters.extension" class="filter-select">
      <option value="">All Extensions</option>
      <option v-for="ext in extensions" :key="ext" :value="ext">{{ ext }}</option>
    </select>

    <select aria-label="Status" v-model="filters.status" class="filter-select">
      <option value="">All Statuses</option>
      <option value="Answered">Answered</option>
      <option value="Missed">Missed</option>
      <option value="No Answer">No Answer</option>
      <option value="Voicemail">Voicemail</option>
      <option value="Busy">Busy</option>
      <option value="Cancelled">Cancelled</option>
      <option value="Failed">Failed</option>
    </select>

    <select aria-label="Direction" v-model="filters.direction" class="filter-select">
      <option value="">All Directions</option>
      <option value="inbound">Inbound</option>
      <option value="outbound">Outbound</option>
      <option value="local">Local</option>
    </select>

    <select v-if="choices.length" aria-label="Result" v-model="filters.result" class="filter-select">
      <option value="">All Results</option>
      <option v-for="name in choices" :key="name" :value="name">{{ name }}</option>
    </select>

    <button class="btn-secondary small" @click="resetFilters">Clear</button>
  </div>
  <p v-if="filters.number" class="number-filter">
    Calls to and from <strong class="mono">{{ formatPhoneNumber(filters.number) }}</strong>
    <button class="link-btn" @click="filters.number = ''">Show all calls</button>
  </p>

  <!-- Records Table -->
  <div class="table-container">
    <table v-stack class="data-table">
      <thead>
        <tr>
          <th class="sortable" :aria-sort="ariaSort('direction')"><button class="sort-btn" @click="sortBy('direction')">Direction {{ sortMark('direction') }}</button></th>
          <th class="sortable" :aria-sort="ariaSort('extension')"><button class="sort-btn" @click="sortBy('extension')">Extension {{ sortMark('extension') }}</button></th>
          <th class="sortable" :aria-sort="ariaSort('caller_name')"><button class="sort-btn" @click="sortBy('caller_name')">Caller Name {{ sortMark('caller_name') }}</button></th>
          <th class="sortable" :aria-sort="ariaSort('caller_number')"><button class="sort-btn" @click="sortBy('caller_number')">Caller Number {{ sortMark('caller_number') }}</button></th>
          <th>Destination</th>
          <th>Recording</th>
          <th class="sortable" :aria-sort="ariaSort('time')"><button class="sort-btn" @click="sortBy('time')">Date & Time {{ sortMark('time') }}</button></th>
          <th>TTA</th>
          <th>PDD</th>
          <th>MOS</th>
          <th class="sortable" :aria-sort="ariaSort('duration')"><button class="sort-btn" @click="sortBy('duration')">Duration {{ sortMark('duration') }}</button></th>
          <th class="sortable" :aria-sort="ariaSort('status')"><button class="sort-btn" @click="sortBy('status')">Status {{ sortMark('status') }}</button></th>
        </tr>
      </thead>
      <tbody>
        <template v-for="record in records" :key="record.id">
        <tr class="record-row" :class="{ open: expandedId === record.id }" tabindex="0"
            :aria-expanded="expandedId === record.id" @click="toggle(record)"
            @keydown.enter.prevent="toggle(record)" @keydown.space.prevent="toggle(record)">
          <td>
            <component :is="expandedId === record.id ? ChevronDownIcon : ChevronRightIcon" class="row-chevron" aria-hidden="true" />
            <span class="direction-badge" :class="record.direction">
              <PhoneIncomingIcon v-if="record.direction === 'inbound'" class="icon-xs" />
              <PhoneOutgoingIcon v-else-if="record.direction === 'outbound'" class="icon-xs" />
              <PhoneIcon v-else class="icon-xs" />
              {{ record.direction }}
            </span>
          </td>
          <td class="mono">{{ record.extension }}</td>
          <td>{{ record.callerName }}</td>
          <td class="mono">{{ record.callerNumber }}</td>
          <td class="mono">{{ record.destination }}<span v-if="record.calledName" class="called">{{ record.calledName }}</span></td>
          <td>
            <button v-if="record.recordingId" class="btn-icon small" title="Play recording" aria-label="Play recording" @click.stop="playRecording(record)" @keydown.stop>
              <PlayIcon class="icon-xs" />
            </button>
            <span v-else class="no-recording">—</span>
          </td>
          <td class="meta">{{ record.dateTime }}</td>
          <td class="meta">{{ record.tta }}s</td>
          <td class="meta">{{ record.pdd ? `${record.pdd}ms` : '—' }}</td>
          <td>
            <span v-if="record.mos" class="mos-badge" :class="getMOSClass(record.mos)">{{ record.mos.toFixed(2) }}</span>
            <span v-else class="meta">—</span>
          </td>
          <td class="mono">{{ formatDuration(record.duration) }}</td>
          <td>
            <span class="status-badge" :class="record.status.toLowerCase().replace(' ', '-')">
              {{ record.status }}
            </span>
            <span v-if="record.note?.result" class="called">{{ record.note.result }}</span>
          </td>
        </tr>
        <tr v-if="expandedId === record.id" class="journey-row">
          <td colspan="12">
            <div class="journey-panel">
              <section class="journey-main">
                <div v-if="player.id === record.recordingId && player.id" class="cdr-player">
                  <p v-if="player.error" class="player-error">{{ player.error }}</p>
                  <p v-else-if="!player.url">Loading the recording…</p>
                  <audio v-else :src="player.url" controls autoplay @error="player.error = 'This browser could not play the recording.'"></audio>
                </div>
                <h4>Call journey</h4>
                <CallJourney :record-id="record.id" />
              </section>
              <aside class="journey-facts">
                <CallNoteForm v-if="manage" class="note-form" :draft="draft" :results="results" @saved="record.note = $event" />
                <template v-else-if="record.note">
                  <h4>Note by {{ record.note.by }}</h4>
                  <p class="note-text"><strong v-if="record.note.result">{{ record.note.result }}</strong> {{ record.note.note }}</p>
                </template>
                <template v-if="record.survey.length">
                  <h4>Survey</h4>
                  <dl>
                    <template v-for="(a, i) in record.survey" :key="i"><dt>{{ a.question }}</dt><dd>{{ a.score }} of 5</dd></template>
                  </dl>
                </template>
                <h4>Summary</h4>
                <dl>
                  <dt>Started</dt><dd>{{ record.dateTime }}</dd>
                  <dt>Connected after</dt><dd>{{ record.connectedAfter === null ? 'Never connected' : record.connectedAfter + 's' }}</dd>
                  <dt>Talk time</dt><dd>{{ formatDuration(record.talk) }}</dd>
                  <dt>Total</dt><dd>{{ formatDuration(record.total) }}</dd>
                  <dt>Ended</dt><dd>{{ record.cause || '—' }}</dd>
                  <dt v-if="record.hold">On hold</dt><dd v-if="record.hold">{{ formatDuration(record.hold) }}</dd>
                  <dt v-if="record.callClass">Call class</dt><dd v-if="record.callClass">{{ record.callClass }}</dd>
                  <dt v-if="record.accountCode">Account code</dt><dd v-if="record.accountCode" class="mono">{{ record.accountCode }}</dd>
                  <dt v-if="record.route">Route</dt><dd v-if="record.route">{{ record.route }}</dd>
                  <dt v-if="record.gateway">Trunk</dt><dd v-if="record.gateway">{{ record.gateway }}</dd>
                  <dt>Call ID</dt><dd class="mono call-id">{{ record.uuid }}</dd>
                </dl>
              </aside>
            </div>
          </td>
        </tr>
        </template>
        <tr v-if="!records.length"><td colspan="12" class="empty">{{ isLoading ? 'Loading…' : 'No calls here. Clear the filters to see them all.' }}</td></tr>
      </tbody>
    </table>
  </div>

  <!-- Pagination -->
  <div class="pagination">
    <span class="page-info">{{ total ? `Showing ${(currentPage - 1) * pageSize + 1} to ${(currentPage - 1) * pageSize + records.length} of ${total} calls` : '' }}</span>
    <div class="page-controls">
      <button class="page-btn" :disabled="currentPage === 1" @click="goTo(currentPage - 1)">Previous</button>
      <span class="page-num">Page {{ currentPage }} of {{ pages }}</span>
      <button class="page-btn" :disabled="currentPage >= pages" @click="goTo(currentPage + 1)">Next</button>
    </div>
  </div>

</template>

<script setup>
import { ref, reactive, computed, onMounted, onBeforeUnmount, inject, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Phone as PhoneIcon, PhoneIncoming as PhoneIncomingIcon, PhoneOutgoing as PhoneOutgoingIcon, Search as SearchIcon, Download as DownloadIcon, Play as PlayIcon, ChevronRight as ChevronRightIcon, ChevronDown as ChevronDownIcon } from 'lucide-vue-next'
import { cdrAPI, extensionsAPI } from '@/services/api'
import CallJourney from '@/components/common/CallJourney.vue'
import { mediaObjectUrl, revokeMediaUrl } from '@/services/media'
import { formatPhoneNumber } from '@/utils/formatters'
import CallNoteForm from '@/components/calls/CallNoteForm.vue'
import { noteDraft, resultChoices } from '@/utils/callNote'
import { can } from '@/services/access'

const toast = inject('toast')
const isLoading = ref(false)

const route = useRoute()
const router = useRouter()
const pageSize = 50
const searchQuery = ref('')
const currentPage = ref(1)
const total = ref(0)
const statuses = ref({}) // calls per status, over every page
const sort = ref({ by: 'time', order: 'desc' })
const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
// The record whose journey is open (one at a time).
const expandedId = ref(null)

const filters = ref({
  number: String(route.query.number || ''),
  startDate: String(route.query.start || ''),
  endDate: String(route.query.end || ''),
  extension: String(route.query.extension || ''),
  status: '',
  direction: '',
  result: String(route.query.result || '')
})

// Results to filter by and give, and the open call's note.
const manage = can('history', 'manage')
const results = ref([])
const choices = computed(() => resultChoices(results.value, filters.value.result))
const draft = ref(null)

const extensions = ref([])
const records = ref([])

onMounted(async () => {
  await Promise.all([fetchCDR(), loadExtensions(), loadResults()])
})

const loadResults = async () => {
  try {
    results.value = (await cdrAPI.results()).data
  } catch { /* notes still work */ }
}

const loadExtensions = async () => {
  try {
    const res = await extensionsAPI.list()
    const all = new Set((res.data || []).map(e => e.extension).filter(Boolean))
    if (filters.value.extension) all.add(filters.value.extension) // asked for by a report, and deleted since
    extensions.value = [...all].sort()
  } catch {
    extensions.value = []
  }
}

// Server-side filters, shared by the list and the export.
const queryParams = () => ({
  number: filters.value.number || undefined,
  status: filters.value.status || undefined,
  result: filters.value.result || undefined,
  search: searchQuery.value.trim() || undefined,
  extension: filters.value.extension || undefined,
  start_date: filters.value.startDate || undefined,
  end_date: filters.value.endDate || undefined,
  direction: filters.value.direction || undefined,
})

let asked = 0 // only the latest answer counts
async function fetchCDR() {
  const mine = ++asked
  isLoading.value = true
  try {
    const response = await cdrAPI.list({ page: currentPage.value, limit: pageSize, sort: sort.value.by, order: sort.value.order, ...queryParams() })
    if (mine !== asked) return
    total.value = response._meta?.total || 0
    statuses.value = response._meta?.statuses || {}
    records.value = (response.data || []).map(r => ({
      id: r.id,
      direction: r.direction || 'inbound',
      extension: r.extension || r.caller_id_number || '',
      callerName: (r.direction === 'inbound' && r.contact_name) || r.caller_id_name || 'Unknown',
      calledName: r.direction === 'outbound' ? r.contact_name : '',
      callerNumber: r.caller_id_number || '',
      destination: r.destination_number || '',
      recordingId: r.recording_id || 0,
      dateTime: formatDateTime(r.start_time),
      codec: r.codec || '',
      tta: secondsBetween(r.start_time, r.answer_time),
      pdd: r.pdd_ms || 0,
      mos: r.mos || 0,
      duration: r.billable_sec || 0,
      total: r.duration || 0,
      // To a person, not the PBX: an IVR answers at once, the call is
      // connected when someone picks up (bridge time).
      connectedAfter: r.bridge_time ? secondsBetween(r.start_time, r.bridge_time) : null,
      talk: r.bridge_time && r.end_time ? secondsBetween(r.bridge_time, r.end_time) : 0,
      cause: causeText(r.hangup_cause),
      gateway: r.gateway_name || '',
      route: r.outbound_route || '',
      callClass: classText(r.call_class),
      accountCode: r.account_code || '',
      hold: r.hold_seconds || 0,
      uuid: r.uuid || '',
      status: r.status || '',
      note: r.note || null,
      survey: r.survey || []
    }))
  } catch (error) {
    if (mine !== asked) return
    toast?.error(error.message, 'Failed to load call records')
    records.value = []
    total.value = 0
    statuses.value = {}
  } finally {
    if (mine === asked) isLoading.value = false
  }
}

function formatDateTime(dateStr) {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  return d.toLocaleString([], { month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' })
}

// Whole seconds from start to answer; 0 if the call was never answered
function secondsBetween(from, to) {
  if (!from || !to) return 0
  return Math.max(0, Math.round((new Date(to) - new Date(from)) / 1000))
}

// Filters start again from the first page; typing waits for a pause.
let typing
const reload = () => { currentPage.value = 1; expandedId.value = null; fetchCDR() }
watch(filters, reload, { deep: true })
watch(searchQuery, () => { clearTimeout(typing); typing = setTimeout(reload, 300) })
watch(() => route.query.number, (n) => { filters.value.number = String(n || '') })
watch(() => filters.value.number, (n) => { if (!n && route.query.number) router.replace({ query: {} }) })

const goTo = (page) => { currentPage.value = page; expandedId.value = null; fetchCDR() }

const formatDuration = (seconds) => {
  if (!seconds) return '0:00'
  const m = Math.floor(seconds / 60)
  const s = seconds % 60
  return `${m}:${s.toString().padStart(2, '0')}`
}

const getMOSClass = (mos) => {
  if (mos >= 4) return 'good'
  if (mos >= 3) return 'ok'
  if (mos > 0) return 'bad'
  return ''
}

const resetFilters = () => {
  filters.value = { number: '', startDate: '', endDate: '', extension: '', status: '', direction: '', result: '' }
  searchQuery.value = ''
}

const open = (record) => {
  if (expandedId.value === record.id) return
  draft.value = reactive(noteDraft(record.note, (n) => cdrAPI.setNote(record.id, n).then((r) => r.data)))
  expandedId.value = record.id
}
const toggle = (record) => {
  if (expandedId.value === record.id) expandedId.value = null
  else open(record)
}

// A call class in plain words.
function classText(c) {
  const words = { internal: 'Internal', inbound: 'Inbound', emergency: 'Emergency', toll_free: 'Toll-free',
    local: 'Local', domestic: 'Domestic', international: 'International', premium: 'Premium' }
  if (!c) return ''
  return words[c] || c.replaceAll('_', ' ')
}

// A hangup cause in plain words, as the journey says it.
function causeText(cause) {
  const words = {
    NORMAL_CLEARING: 'Normally', ORIGINATOR_CANCEL: 'Caller hung up before an answer',
    NO_ANSWER: 'No answer', USER_BUSY: 'Busy', CALL_REJECTED: 'Rejected',
    OUTGOING_CALL_BARRED: 'Not allowed (call permissions)', NO_ROUTE_DESTINATION: 'No route',
    UNALLOCATED_NUMBER: "Number doesn't exist", USER_NOT_REGISTERED: 'Phone not registered',
    NORMAL_TEMPORARY_FAILURE: 'Carrier or network failure', NORMAL_CIRCUIT_CONGESTION: 'No line free'
  }
  if (!cause) return ''
  return words[cause] || cause.toLowerCase().replaceAll('_', ' ')
}

// The recording plays in the call's own panel. <audio src> can't send the
// session, so the file is fetched first.
const player = ref({ id: 0, url: '', error: '' })
const stopPlayer = () => {
  revokeMediaUrl(player.value.url)
  player.value = { id: 0, url: '', error: '' }
}
const playRecording = async (record) => {
  stopPlayer()
  open(record)
  player.value.id = record.recordingId
  const mine = player.value
  try {
    const url = await mediaObjectUrl(`/recordings/${record.recordingId}/stream`, { kind: 'call' })
    if (player.value !== mine) return revokeMediaUrl(url)
    mine.url = url
  } catch (e) {
    mine.error = e.message
  }
}
watch(expandedId, (id) => { if (!records.value.some(r => r.id === id && r.recordingId === player.value.id)) stopPlayer() })
onBeforeUnmount(() => { clearTimeout(typing); stopPlayer() })


const exportCSV = async () => {
  try {
    const res = await cdrAPI.export(queryParams())
    const blob = res.data instanceof Blob ? res.data : new Blob([res.data], { type: 'text/csv' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `call-records-${new Date().toISOString().slice(0, 10)}.csv`
    document.body.appendChild(a)
    a.click()
    a.remove()
    URL.revokeObjectURL(url)
    toast?.success('Call records exported')
  } catch (error) {
    toast?.error(error.message, 'Failed to export CDR')
  }
}

const sortBy = (by) => {
  sort.value = { by, order: sort.value.by === by ? (sort.value.order === 'asc' ? 'desc' : 'asc') : (['time', 'duration'].includes(by) ? 'desc' : 'asc') }
  goTo(1)
}
const sortMark = (by) => (sort.value.by === by ? (sort.value.order === 'asc' ? '↑' : '↓') : '')
const ariaSort = (by) => (sort.value.by === by ? (sort.value.order === 'asc' ? 'ascending' : 'descending') : 'none')
</script>

<style scoped>
.called { display: block; font-family: var(--font-family); font-size: var(--text-xs); color: var(--text-muted); }
.search-input { width: 100%; }
.filter-group { display: flex; align-items: center; gap: 8px; }
.filter-group label { font-size: 11px; font-weight: 600; color: var(--text-muted); }
.filter-sep { font-size: 12px; color: var(--text-muted); }
.data-table { width: 100%; border-collapse: collapse; font-size: 13px; }
.data-table th.sortable { cursor: pointer; }
.data-table th.sortable:hover { color: var(--primary-color); }
.data-table tr:hover { background: #f8fafc; cursor: pointer; }
.mono { font-family: monospace; font-size: 12px; }
.meta { font-size: 11px; color: var(--text-muted); }

.direction-badge { display: inline-flex; align-items: center; gap: 4px; font-size: 10px; font-weight: 600; padding: 3px 8px; border-radius: 99px; text-transform: capitalize; }
.direction-badge.inbound { background: #dcfce7; color: #16a34a; }
.direction-badge.outbound { background: #dbeafe; color: #2563eb; }
.direction-badge.local { background: #f3f4f6; color: #6b7280; }
.icon-xs { width: 12px; height: 12px; }

.status-badge { font-size: 10px; font-weight: 600; padding: 3px 8px; border-radius: 99px; }
.status-badge.answered { background: #dcfce7; color: #16a34a; }
.status-badge.missed, .status-badge.no-answer { background: #fee2e2; color: #dc2626; }
.status-badge.voicemail { background: #fef3c7; color: #b45309; }
.status-badge.busy { background: #fce7f3; color: #be185d; }
.status-badge.cancelled { background: #f3f4f6; color: #6b7280; }
.status-badge.failed { background: #fef2f2; color: #dc2626; }

.mos-badge { font-size: 11px; font-weight: 600; font-family: monospace; }
.mos-badge.good { color: #16a34a; }
.mos-badge.ok { color: #b45309; }
.mos-badge.bad { color: #dc2626; }

.sort-btn { background: none; border: none; padding: 0; font: inherit; color: inherit; text-transform: inherit; letter-spacing: inherit; cursor: pointer; white-space: nowrap; }
.number-filter { margin: 0 0 12px; font-size: 13px; }
.empty { text-align: center; color: var(--text-muted); padding: 24px; }
.cdr-player { margin: 8px 0 12px; font-size: 13px; }
.cdr-player audio { width: 100%; max-width: 420px; }
.player-error { color: #dc2626; }
.no-recording { color: var(--text-muted); }

.pagination { display: flex; justify-content: space-between; align-items: center; margin-top: 16px; padding: 12px 16px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
.page-info { font-size: 12px; color: var(--text-muted); }
.page-controls { display: flex; align-items: center; gap: 12px; }
.page-btn { padding: 6px 12px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 12px; cursor: pointer; }
.page-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.page-num { font-size: 12px; color: var(--text-muted); }

/* Journey (expanded row) */
.record-row:focus-visible { outline: 2px solid var(--primary-color); outline-offset: -2px; }
.record-row.open { background: #f8fafc; }
.row-chevron { width: 14px; height: 14px; color: var(--text-muted); vertical-align: middle; margin-right: 4px; }
.data-table tr.journey-row:hover { background: transparent; cursor: default; }
.journey-row > td { background: #f8fafc; padding: 4px 16px 16px 40px; }
/* As wide as the visible table, and kept in view when the table scrolls sideways. */
/* The panel is as wide as the table shows, not as the table is */
.table-container { container-type: inline-size; }
.journey-panel { text-align: left; display: grid; grid-template-columns: minmax(0, 1fr) 260px; gap: 24px; position: sticky; left: 40px; width: calc(100cqw - 56px); }
.journey-panel h4 { margin: 0 0 10px; font-size: 12px; font-weight: 500; color: var(--text-muted); }
.journey-main { min-width: 0; }
.journey-facts { border-left: 1px solid var(--border-color); padding-left: 20px; }
.note-form, .note-text { margin: 0 0 16px; }
.note-text { font-size: 13px; overflow-wrap: anywhere; white-space: pre-line; }
.journey-facts dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 12px; margin: 0; font-size: 12px; }
.journey-facts dl:has(+ h4) { margin-bottom: 16px; }
.journey-facts dt { color: var(--text-muted); }
.journey-facts dd { margin: 0; color: var(--text-primary); min-width: 0; }
.call-id { font-size: 10px; word-break: break-all; }
@container (max-width: 720px) {
  .journey-panel { grid-template-columns: 1fr; }
  .journey-facts { border-left: none; padding-left: 0; border-top: 1px solid var(--border-color); padding-top: 12px; }
}
.icon-sm { width: 16px; height: 16px; }

@media (max-width: 768px) {
  .filter-group { flex-wrap: wrap; }
  .filter-group label { flex-basis: 100%; }
  .filter-input { flex: 1 1 110px; min-width: 0; }
}
</style>
