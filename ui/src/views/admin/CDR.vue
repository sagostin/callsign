<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Call Detail Records</h2>
      <p class="text-muted text-sm">Search and analyze call history with detailed records.</p>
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
      <div class="stat-icon total"><PhoneIcon class="icon" /></div>
      <div class="stat-info">
        <span class="stat-value">{{ records.length }}</span>
        <span class="stat-label">Total Calls</span>
      </div>
    </div>
    <div class="stat-card">
      <div class="stat-icon answered"><PhoneCallIcon class="icon" /></div>
      <div class="stat-info">
        <span class="stat-value">{{ records.filter(r => r.status === 'Answered').length }}</span>
        <span class="stat-label">Answered</span>
      </div>
    </div>
    <div class="stat-card">
      <div class="stat-icon missed"><PhoneMissedIcon class="icon" /></div>
      <div class="stat-info">
        <span class="stat-value">{{ records.filter(r => r.status === 'Missed' || r.status === 'No Answer').length }}</span>
        <span class="stat-label">Missed</span>
      </div>
    </div>
    <div class="stat-card">
      <div class="stat-icon voicemail"><VoicemailIcon class="icon" /></div>
      <div class="stat-info">
        <span class="stat-value">{{ records.filter(r => r.status === 'Voicemail').length }}</span>
        <span class="stat-label">Voicemail</span>
      </div>
    </div>
  </div>

  <!-- Filters -->
  <div class="filter-bar">
    <div class="search-box">
      <SearchIcon class="search-icon" />
      <input type="text" v-model="searchQuery" placeholder="Search by name, number, extension..." class="search-input">
    </div>
    
    <div class="filter-group">
      <label>Date Range</label>
      <input type="date" v-model="filters.startDate" class="filter-input">
      <span class="filter-sep">to</span>
      <input type="date" v-model="filters.endDate" class="filter-input">
    </div>

    <select v-model="filters.extension" class="filter-select">
      <option value="">All Extensions</option>
      <option v-for="ext in extensions" :key="ext" :value="ext">{{ ext }}</option>
    </select>

    <select v-model="filters.status" class="filter-select">
      <option value="">All Statuses</option>
      <option value="Answered">Answered</option>
      <option value="Missed">Missed</option>
      <option value="No Answer">No Answer</option>
      <option value="Voicemail">Voicemail</option>
      <option value="Busy">Busy</option>
      <option value="Cancelled">Cancelled</option>
      <option value="Failed">Failed</option>
    </select>

    <select v-model="filters.direction" class="filter-select">
      <option value="">All Directions</option>
      <option value="inbound">Inbound</option>
      <option value="outbound">Outbound</option>
      <option value="local">Local</option>
    </select>

    <button class="btn-secondary small" @click="resetFilters">Clear</button>
  </div>

  <!-- Records Table -->
  <div class="table-container">
    <table class="data-table">
      <thead>
        <tr>
          <th @click="sortBy('direction')" class="sortable">Direction</th>
          <th @click="sortBy('extension')" class="sortable">Extension</th>
          <th @click="sortBy('callerName')" class="sortable">Caller Name</th>
          <th @click="sortBy('callerNumber')" class="sortable">Caller Number</th>
          <th>Destination</th>
          <th>Recording</th>
          <th @click="sortBy('dateTime')" class="sortable">Date & Time</th>
          <th>TTA</th>
          <th>PDD</th>
          <th>MOS</th>
          <th @click="sortBy('duration')" class="sortable">Duration</th>
          <th @click="sortBy('status')" class="sortable">Status</th>
        </tr>
      </thead>
      <tbody>
        <template v-for="record in filteredRecords" :key="record.id">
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
          <td class="mono">{{ record.destination }}</td>
          <td>
            <button v-if="record.hasRecording" class="btn-icon small" @click.stop="playRecording(record)">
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
          </td>
        </tr>
        <tr v-if="expandedId === record.id" class="journey-row">
          <td colspan="12">
            <div class="journey-panel">
              <section class="journey-main">
                <h4>Call journey</h4>
                <CallJourney :record-id="record.id" />
              </section>
              <aside class="journey-facts">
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
                  <dt v-if="record.gateway">Gateway</dt><dd v-if="record.gateway">{{ record.gateway }}</dd>
                  <dt>Call ID</dt><dd class="mono call-id">{{ record.uuid }}</dd>
                </dl>
              </aside>
            </div>
          </td>
        </tr>
        </template>
      </tbody>
    </table>
  </div>

  <!-- Pagination -->
  <div class="pagination">
    <span class="page-info">Showing {{ filteredRecords.length }} of {{ records.length }} records</span>
    <div class="page-controls">
      <button class="page-btn" :disabled="currentPage === 1" @click="currentPage--">Previous</button>
      <span class="page-num">Page {{ currentPage }}</span>
      <button class="page-btn" @click="currentPage++">Next</button>
    </div>
  </div>

</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { 
  Phone as PhoneIcon, PhoneCall as PhoneCallIcon, PhoneMissed as PhoneMissedIcon,
  PhoneIncoming as PhoneIncomingIcon, PhoneOutgoing as PhoneOutgoingIcon,
  Voicemail as VoicemailIcon, Search as SearchIcon, Download as DownloadIcon,
  Play as PlayIcon, ChevronRight as ChevronRightIcon, ChevronDown as ChevronDownIcon
} from 'lucide-vue-next'
import { cdrAPI, extensionsAPI } from '@/services/api'
import CallJourney from '@/components/common/CallJourney.vue'

const toast = inject('toast')
const isLoading = ref(false)

const searchQuery = ref('')
const currentPage = ref(1)
// The record whose journey is open (one at a time).
const expandedId = ref(null)

const filters = ref({
  startDate: '',
  endDate: '',
  extension: '',
  status: '',
  direction: ''
})

const extensions = ref([])
const records = ref([])

onMounted(async () => {
  await Promise.all([fetchCDR(), loadExtensions()])
})

const loadExtensions = async () => {
  try {
    const res = await extensionsAPI.list()
    extensions.value = (res.data || []).map(e => e.extension).filter(Boolean).sort()
  } catch {
    extensions.value = []
  }
}

// Server-side filters, shared by the list and the export.
const queryParams = () => ({
  extension: filters.value.extension || undefined,
  start_date: filters.value.startDate || undefined,
  end_date: filters.value.endDate || undefined,
  direction: filters.value.direction || undefined,
})

async function fetchCDR() {
  isLoading.value = true
  try {
    const response = await cdrAPI.list({ page: currentPage.value, ...queryParams() })
    records.value = (response.data || []).map(r => ({
      id: r.id,
      direction: r.direction || 'inbound',
      extension: r.extension || r.caller_id_number || '',
      callerName: r.caller_id_name || 'Unknown',
      callerNumber: r.caller_id_number || '',
      destination: r.destination_number || '',
      hasRecording: !!r.recording_path,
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
      status: mapHangupCause(r.hangup_cause, !!r.answer_time)
    }))
  } catch (error) {
    toast?.error(error.message, 'Failed to load CDR')
    records.value = []
  } finally {
    isLoading.value = false
  }
}

function formatDateTime(dateStr) {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  return d.toLocaleString('en-US', { month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit', hour12: true })
}

// Whole seconds from start to answer; 0 if the call was never answered
function secondsBetween(from, to) {
  if (!from || !to) return 0
  return Math.max(0, Math.round((new Date(to) - new Date(from)) / 1000))
}

function mapHangupCause(cause, answered) {
  if (cause === 'NORMAL_CLEARING' && !answered) return 'Missed'
  const map = {
    'NORMAL_CLEARING': 'Answered',
    'NO_ANSWER': 'No Answer',
    'USER_BUSY': 'Busy',
    'ORIGINATOR_CANCEL': 'Cancelled',
    'NO_USER_RESPONSE': 'Missed',
  }
  return map[cause] || (answered ? 'Answered' : 'Missed')
}

const filteredRecords = computed(() => {
  return records.value.filter(r => {
    const matchesSearch = !searchQuery.value || 
      r.callerName.toLowerCase().includes(searchQuery.value.toLowerCase()) ||
      r.callerNumber.includes(searchQuery.value) ||
      r.extension.includes(searchQuery.value)
    const matchesExt = !filters.value.extension || r.extension === filters.value.extension
    const matchesStatus = !filters.value.status || r.status === filters.value.status
    const matchesDir = !filters.value.direction || r.direction === filters.value.direction
    return matchesSearch && matchesExt && matchesStatus && matchesDir
  })
})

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
  filters.value = { startDate: '', endDate: '', extension: '', status: '', direction: '' }
  searchQuery.value = ''
}

const toggle = (record) => {
  expandedId.value = expandedId.value === record.id ? null : record.id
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

const playRecording = (record) => {
  toast?.info(`Playing recording for call ${record.id}`)
}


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

const sortBy = (field) => {
  // Implement sorting logic
}
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }
.header-actions { display: flex; gap: 8px; }

.stats-row { display: grid; grid-template-columns: repeat(4, 1fr); gap: 16px; margin-bottom: var(--spacing-lg); }
.stat-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; display: flex; align-items: center; gap: 12px; }
.stat-icon { width: 40px; height: 40px; border-radius: 8px; display: flex; align-items: center; justify-content: center; }
.stat-icon .icon { width: 20px; height: 20px; }
.stat-icon.total { background: #dbeafe; color: #2563eb; }
.stat-icon.answered { background: #dcfce7; color: #16a34a; }
.stat-icon.missed { background: #fee2e2; color: #dc2626; }
.stat-icon.voicemail { background: #fef3c7; color: #b45309; }
.stat-info { display: flex; flex-direction: column; }
.stat-value { font-size: 20px; font-weight: 700; color: var(--text-primary); }
.stat-label { font-size: 12px; color: var(--text-muted); }

.filter-bar { display: flex; gap: 12px; flex-wrap: wrap; align-items: flex-end; margin-bottom: var(--spacing-md); padding: 16px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
.search-box { position: relative; flex: 1; min-width: 200px; }
.search-icon { position: absolute; left: 12px; top: 50%; transform: translateY(-50%); width: 16px; height: 16px; color: var(--text-muted); }
.search-input { width: 100%; padding: 8px 12px 8px 36px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); }
.filter-group { display: flex; align-items: center; gap: 8px; }
.filter-group label { font-size: 11px; font-weight: 600; color: var(--text-muted); }
.filter-input { padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); }
.filter-sep { font-size: 12px; color: var(--text-muted); }
.filter-select { padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); background: white; }

.table-container { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow-x: auto; container-type: inline-size; }
.data-table { width: 100%; border-collapse: collapse; font-size: 13px; }
.data-table th { background: var(--bg-app); padding: 10px 12px; text-align: left; font-size: 10px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); border-bottom: 1px solid var(--border-color); }
.data-table th.sortable { cursor: pointer; }
.data-table th.sortable:hover { color: var(--primary-color); }
.data-table td { padding: 10px 12px; border-bottom: 1px solid var(--border-color); }
.data-table tr:hover { background: #f8fafc; cursor: pointer; }
.data-table tr:last-child td { border-bottom: none; }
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
.journey-panel { display: grid; grid-template-columns: minmax(0, 1fr) 260px; gap: 24px; position: sticky; left: 40px; width: calc(100cqw - 56px); }
.journey-panel h4 { margin: 0 0 10px; font-size: 10px; font-weight: 700; text-transform: uppercase; letter-spacing: 0.04em; color: var(--text-muted); }
.journey-main { min-width: 0; }
.journey-facts { border-left: 1px solid var(--border-color); padding-left: 20px; }
.journey-facts dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 12px; margin: 0; font-size: 12px; }
.journey-facts dt { color: var(--text-muted); }
.journey-facts dd { margin: 0; color: var(--text-primary); min-width: 0; }
.call-id { font-size: 10px; word-break: break-all; }
@container (max-width: 720px) {
  .journey-panel { grid-template-columns: 1fr; }
  .journey-facts { border-left: none; padding-left: 0; border-top: 1px solid var(--border-color); padding-top: 12px; }
}

.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; font-size: var(--text-sm); cursor: pointer; display: flex; align-items: center; gap: 6px; }
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm); font-size: var(--text-sm); font-weight: 500; cursor: pointer; display: flex; align-items: center; gap: 6px; }
.btn-secondary.small { padding: 6px 12px; font-size: 12px; }
.btn-icon { background: none; border: none; cursor: pointer; color: var(--text-muted); padding: 4px; display: flex; }
.btn-icon.small { padding: 4px; }
.btn-icon-left { width: 14px; height: 14px; }
.icon-sm { width: 16px; height: 16px; }
</style>
