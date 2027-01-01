<template>
  <div class="call-recordings-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Call Recordings</h2>
        <p class="text-muted text-sm">Browse, play and download recorded calls.</p>
      </div>
      <div class="header-actions">
        <input aria-label="Search by name or number" type="text" v-model="search" class="search-input" placeholder="Search by name or number...">
        <button class="btn-secondary" :class="{ active: showFilters }" @click="showFilters = !showFilters">
          <FilterIcon class="btn-icon" /> Filters
        </button>
        <button class="btn-secondary" @click="exportRecordings" :disabled="!filteredRecordings.length">
          <DownloadIcon class="btn-icon" /> Export CSV
        </button>
      </div>
    </div>

    <div v-if="storageNote" class="storage-note" :class="{ full: storageFull }" role="status">{{ storageNote }}</div>

    <!-- Stats Row -->
    <div class="stats-row">
      <div class="stat-card">
        <span class="stat-value">{{ recordings.length.toLocaleString() }}</span>
        <span class="stat-label">Total Recordings</span>
      </div>
      <div class="stat-card">
        <span class="stat-value">{{ todayCount }}</span>
        <span class="stat-label">Today</span>
      </div>
      <div class="stat-card">
        <span class="stat-value">{{ storageUsed }}</span>
        <span class="stat-label">{{ storageLabel }}</span>
      </div>
      <div class="stat-card">
        <span class="stat-value">{{ avgDuration }}</span>
        <span class="stat-label">Avg Duration</span>
      </div>
    </div>

    <!-- Filters Panel -->
    <div class="filters-panel" v-if="showFilters">
      <div class="filter-group">
        <label for="rec-date">Date</label>
        <select id="rec-date" v-model="filters.dateRange" class="input-field">
          <option value="">Any time</option>
          <option value="today">Today</option>
          <option value="week">Last 7 days</option>
          <option value="month">Last 30 days</option>
        </select>
      </div>
      <div class="filter-group">
        <label for="rec-direction">Direction</label>
        <select id="rec-direction" v-model="filters.direction" class="input-field">
          <option value="">All</option>
          <option value="inbound">Inbound</option>
          <option value="outbound">Outbound</option>
          <option value="local">Internal</option>
        </select>
      </div>
      <div class="filter-group">
        <label for="rec-ext">Extension</label>
        <select id="rec-ext" v-model="filters.extension" class="input-field">
          <option value="">All extensions</option>
          <option v-for="ext in extensionsList" :key="ext.id" :value="ext.extension">
            {{ ext.extension }}{{ extName(ext) ? ' - ' + extName(ext) : '' }}
          </option>
        </select>
      </div>
      <div class="filter-group">
        <label for="rec-min">Min Duration</label>
        <select id="rec-min" v-model.number="filters.minDuration" class="input-field">
          <option :value="0">Any</option>
          <option :value="30">30s+</option>
          <option :value="60">1 min+</option>
          <option :value="300">5 min+</option>
        </select>
      </div>
      <button class="btn-link" v-if="filtersActive" @click="clearFilters">Clear filters</button>
    </div>

    <div v-if="loadError" class="notice" :class="{ warn: moduleOff }">{{ loadError }}</div>

    <!-- Recordings Table -->
    <div class="recordings-table">
      <table>
        <thead>
          <tr>
            <th>Date / Time</th>
            <th>Direction</th>
            <th>From</th>
            <th>To</th>
            <th>Duration</th>
            <th>Size</th>
            <th>Actions</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="loading"><td colspan="7" class="empty-cell">Loading recordings...</td></tr>
          <tr v-else-if="!pagedRecordings.length">
            <td colspan="7" class="empty-cell">
              {{ recordings.length ? 'No recordings match your search or filters.' : (loadError ? '' : 'No calls have been recorded yet.') }}
            </td>
          </tr>
          <tr v-for="rec in pagedRecordings" :key="rec.id" @click="playRecording(rec)"
              :class="{ selected: currentRecording?.id === rec.id && showPlayer }">
            <td>
              <div class="datetime-cell">
                <span class="date">{{ rec.date }}</span>
                <span class="time">{{ rec.time }}</span>
              </div>
            </td>
            <td>
              <span class="direction-badge" :class="rec.direction">
                <PhoneIncomingIcon v-if="rec.direction === 'inbound'" class="icon-xs" />
                <PhoneOutgoingIcon v-else-if="rec.direction === 'outbound'" class="icon-xs" />
                <ArrowRightLeft v-else class="icon-xs" />
                {{ directionLabel(rec.direction) }}
              </span>
            </td>
            <td>
              <div class="party-cell">
                <span class="number">{{ rec.from }}</span>
                <span class="name" v-if="rec.fromName">{{ rec.fromName }}</span>
              </div>
            </td>
            <td>
              <div class="party-cell">
                <span class="number">{{ rec.to }}</span>
                <span class="name" v-if="rec.toName">{{ rec.toName }}</span>
              </div>
            </td>
            <td class="mono">
              <span v-if="rec.inProgress" class="rec-now">Recording now</span>
              <template v-else>{{ rec.duration }}</template>
              <span v-if="rec.onDemand" class="rec-demand" title="Someone started this recording during the call">On demand</span>
              <FileTextIcon v-if="rec.transcript === 'done'" class="icon-xs tr-mark" aria-label="Transcribed" title="Transcribed" />
            </td>
            <td class="mono">{{ rec.size }}</td>
            <td class="actions-cell" @click.stop>
              <button class="action-btn" @click="playRecording(rec)" title="Play" aria-label="Play recording"><PlayIcon class="icon-sm" /></button>
              <button class="action-btn" @click="downloadRecording(rec)" title="Download" aria-label="Download recording"><DownloadIcon class="icon-sm" /></button>
              <button class="action-btn danger" @click="deleteRecording(rec)" title="Delete" aria-label="Delete recording"><TrashIcon class="icon-sm" /></button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- Pagination -->
    <div class="pagination" v-if="filteredRecordings.length > pageSize">
      <span class="page-info">Showing {{ pageStart + 1 }}-{{ pageEnd }} of {{ filteredRecordings.length.toLocaleString() }} recordings</span>
      <div class="page-controls">
        <button class="page-btn" :disabled="page === 1" @click="page--" aria-label="Previous page"><ChevronLeftIcon class="icon-sm" /></button>
        <span class="page-info">Page {{ page }} of {{ pageCount }}</span>
        <button class="page-btn" :disabled="page === pageCount" @click="page++" aria-label="Next page"><ChevronRightIcon class="icon-sm" /></button>
      </div>
    </div>

    <!-- Player Modal -->
    <div v-if="showPlayer" class="modal-overlay" @click.self="closePlayer">
      <div class="player-modal" role="dialog" aria-label="Call recording player">
        <div class="player-header">
          <h3>Call Recording</h3>
          <button class="btn-icon-plain" @click="closePlayer" aria-label="Close"><XIcon class="icon-sm" /></button>
        </div>
        <div class="player-info">
          <div class="call-parties">
            <span>{{ currentRecording?.from }}</span>
            <ArrowRightIcon class="arrow" />
            <span>{{ currentRecording?.to }}</span>
          </div>
          <div class="call-meta">
            {{ currentRecording?.date }} {{ currentRecording?.time }} · {{ currentRecording?.duration }}
          </div>
        </div>
        <div class="audio-player">
          <p v-if="playerLoading" class="player-status">Loading audio...</p>
          <p v-else-if="playerError" class="player-status error">{{ playerError }}</p>
          <audio v-else-if="playerUrl" ref="audioEl" class="audio-el" :src="playerUrl" controls autoplay
                 @error="playerError = 'This browser could not play the recording. Try downloading it.'"></audio>
        </div>
        <RecordingTranscript v-if="currentRecording" class="player-transcript" :recording-id="currentRecording.id"
                             @seek="seekTo" @status="s => { currentRecording.transcript = s }" />
        <div class="player-actions">
          <button class="btn-secondary" @click="downloadRecording(currentRecording)">
            <DownloadIcon class="btn-icon" /> Download
          </button>
          <button class="btn-secondary danger" @click="deleteRecording(currentRecording)">
            <TrashIcon class="btn-icon" /> Delete
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, onBeforeUnmount, inject, watch } from 'vue'
import {
  Filter as FilterIcon, Download as DownloadIcon, Play as PlayIcon,
  Trash2 as TrashIcon, PhoneIncoming as PhoneIncomingIcon,
  PhoneOutgoing as PhoneOutgoingIcon, ArrowRightLeft,
  ChevronLeft as ChevronLeftIcon, ChevronRight as ChevronRightIcon,
  X as XIcon, ArrowRight as ArrowRightIcon, FileText as FileTextIcon
} from 'lucide-vue-next'
import RecordingTranscript from '../../components/recordings/RecordingTranscript.vue'
import { callRecordingsAPI, extensionsAPI } from '../../services/api'
import { mediaObjectUrl, revokeMediaUrl, downloadMedia } from '../../services/media'

const toast = inject('toast')

const search = ref('')
const showFilters = ref(false)
const loading = ref(false)
const loadError = ref('')
const moduleOff = ref(false)
const extensionsList = ref([])
const recordings = ref([])
const storage = ref(null) // { used_bytes, limit_bytes }; -1 = no limit

const blankFilters = () => ({ dateRange: '', direction: '', extension: '', minDuration: 0 })
const filters = ref(blankFilters())
const filtersActive = computed(() => JSON.stringify(filters.value) !== JSON.stringify(blankFilters()))
const clearFilters = () => { filters.value = blankFilters() }

const fmtDuration = (sec) => {
  sec = Math.max(0, Math.round(sec || 0))
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = String(sec % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${s}` : `${m}:${s}`
}

const fmtSize = (bytes) => {
  if (!bytes) return '—'
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GB`
}

const directionLabel = (d) => ({ inbound: 'Inbound', outbound: 'Outbound', local: 'Internal' }[d] || d || 'Unknown')
const extName = (ext) => ext.effective_caller_id_name || ext.name || [ext.first_name, ext.last_name].filter(Boolean).join(' ')

const formatRecording = (r) => {
  const dt = new Date(r.start_time || r.created_at)
  const seconds = r.duration || 0
  return {
    id: r.id,
    date: dt.toLocaleDateString([], { month: 'short', day: 'numeric', year: 'numeric' }),
    time: dt.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' }),
    startedAt: dt,
    direction: r.direction || '',
    from: r.caller_number || 'Unknown',
    fromName: r.caller_name || null,
    to: r.callee_number || 'Unknown',
    toName: r.callee_name || null,
    seconds,
    duration: fmtDuration(seconds),
    bytes: r.file_size || 0,
    size: fmtSize(r.file_size),
    fileName: r.file_name || `recording-${r.id}.wav`,
    transcript: r.transcription_status || '',
    onDemand: r.trigger === 'on_demand',
    inProgress: !!r.in_progress,
  }
}

// A transcript line's time button plays from there.
const seekTo = (sec) => {
  if (!audioEl.value) return
  audioEl.value.currentTime = sec || 0
  audioEl.value.play().catch(() => {})
}

const loadRecordings = async () => {
  loading.value = true
  loadError.value = ''
  moduleOff.value = false
  try {
    const response = await callRecordingsAPI.list()
    storage.value = response._meta?.storage || null
    recordings.value = (Array.isArray(response.data) ? response.data : []).map(formatRecording)
  } catch (err) {
    recordings.value = []
    moduleOff.value = err?.data?.code === 'module_disabled'
    loadError.value = moduleOff.value
      ? 'Call recording is turned off for this tenant, so there are no recordings to show.'
      : `Failed to load recordings: ${err?.message || 'unknown error'}`
  } finally {
    loading.value = false
  }
}

const loadExtensions = async () => {
  try {
    const response = await extensionsAPI.list()
    extensionsList.value = Array.isArray(response.data) ? response.data : []
  } catch (err) {
    console.error('Failed to load extensions:', err)
  }
}

onMounted(() => {
  loadRecordings()
  loadExtensions()
})

// Stats
const isToday = (d) => d.toDateString() === new Date().toDateString()
const todayCount = computed(() => recordings.value.filter(r => isToday(r.startedAt)).length)
const storageLimit = computed(() => storage.value?.limit_bytes ?? -1)
const storageUsed = computed(() => fmtSize(storage.value ? storage.value.used_bytes : recordings.value.reduce((sum, r) => sum + r.bytes, 0)))
const storageLabel = computed(() => storageLimit.value < 0 ? 'Storage Used' : `Used of ${fmtSize(storageLimit.value).replace('.0 ', ' ')}`)
const storageFull = computed(() => storageLimit.value >= 0 && storage.value.used_bytes >= storageLimit.value)
const storageNote = computed(() => {
  if (storageFull.value) return 'Recording storage is full, so new calls aren’t being recorded. Delete recordings you don’t need, or ask your provider for more storage.'
  if (storageLimit.value > 0 && storage.value.used_bytes >= storageLimit.value * 0.8) return `Recording storage is ${Math.floor(storage.value.used_bytes * 100 / storageLimit.value)}% full. When it’s full, new calls won’t be recorded.`
  return ''
})
const avgDuration = computed(() => {
  const n = recordings.value.length
  return n ? fmtDuration(recordings.value.reduce((sum, r) => sum + r.seconds, 0) / n) : '—'
})

const filteredRecordings = computed(() => {
  const q = search.value.trim().toLowerCase()
  const f = filters.value
  const now = Date.now()
  const since = { today: null, week: 7, month: 30 }
  return recordings.value.filter(r => {
    if (q && ![r.from, r.to, r.fromName, r.toName].some(v => v && v.toLowerCase().includes(q))) return false
    if (f.direction && r.direction !== f.direction) return false
    if (f.extension && r.from !== f.extension && r.to !== f.extension) return false
    if (f.minDuration && r.seconds < f.minDuration) return false
    if (f.dateRange === 'today' && !isToday(r.startedAt)) return false
    if (since[f.dateRange] && now - r.startedAt.getTime() > since[f.dateRange] * 86400000) return false
    return true
  })
})

// Pagination
const pageSize = 20
const page = ref(1)
const pageCount = computed(() => Math.max(1, Math.ceil(filteredRecordings.value.length / pageSize)))
const pageStart = computed(() => (page.value - 1) * pageSize)
const pageEnd = computed(() => Math.min(pageStart.value + pageSize, filteredRecordings.value.length))
const pagedRecordings = computed(() => filteredRecordings.value.slice(pageStart.value, pageEnd.value))
watch([search, filters], () => { page.value = 1 }, { deep: true })
watch(pageCount, (n) => { if (page.value > n) page.value = n })

// Player: the stream needs the session's auth header, which <audio src>
// can't send, so the file is fetched and played from a blob URL.
const showPlayer = ref(false)
const currentRecording = ref(null)
const playerUrl = ref('')
const playerLoading = ref(false)
const playerError = ref('')
let playToken = 0

const streamPath = (id) => `/recordings/${id}/stream`

const releasePlayer = () => {
  playToken++
  revokeMediaUrl(playerUrl.value)
  playerUrl.value = ''
  playerError.value = ''
  playerLoading.value = false
}

const playRecording = async (rec) => {
  releasePlayer()
  currentRecording.value = rec
  showPlayer.value = true
  playerLoading.value = true
  const token = playToken
  try {
    const url = await mediaObjectUrl(streamPath(rec.id), { kind: 'call' })
    if (token !== playToken) { revokeMediaUrl(url); return }
    playerUrl.value = url
  } catch (err) {
    if (token === playToken) playerError.value = err.message
  } finally {
    if (token === playToken) playerLoading.value = false
  }
}

const closePlayer = () => {
  releasePlayer()
  showPlayer.value = false
  currentRecording.value = null
}

const onKey = (e) => { if (e.key === 'Escape' && showPlayer.value) closePlayer() }
onMounted(() => window.addEventListener('keydown', onKey))
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKey)
  releasePlayer()
})

const downloadRecording = async (rec) => {
  if (!rec?.id) return
  try {
    await downloadMedia(`/recordings/${rec.id}/download`, { kind: 'call' }, rec.fileName)
  } catch (err) {
    toast?.error(err.message, 'Download failed')
  }
}

const deleteRecording = async (rec) => {
  if (!rec?.id) return
  if (!(await askFirst(`Delete the recording of ${rec.from} → ${rec.to} on ${rec.date} ${rec.time}? This removes the audio file and cannot be undone.`, 'Delete'))) return
  try {
    await callRecordingsAPI.delete(rec.id)
    recordings.value = recordings.value.filter(r => r.id !== rec.id)
    if (currentRecording.value?.id === rec.id) closePlayer()
    toast?.success('Recording deleted')
  } catch (err) {
    toast?.error(err?.message || 'Failed to delete recording')
  }
}

const csvCell = (v) => {
  let s = String(v ?? '')
  // Keep spreadsheets from running a cell as a formula (a +number is fine).
  if (/^[=@\t\r]|^[+-](?!\d+$)/.test(s)) s = `'${s}`
  return `"${s.replace(/"/g, '""')}"`
}

const exportRecordings = () => {
  const rows = filteredRecordings.value
  if (!rows.length) {
    toast?.error('No recordings to export.')
    return
  }
  const headers = ['Date', 'Time', 'Direction', 'From', 'From Name', 'To', 'To Name', 'Duration', 'Size', 'File']
  const lines = rows.map(r => [r.date, r.time, directionLabel(r.direction), r.from, r.fromName || '', r.to, r.toName || '', r.duration, r.size, r.fileName])
  const csv = [headers, ...lines].map(row => row.map(csvCell).join(',')).join('\n')
  const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8;' }))
  const link = document.createElement('a')
  link.href = url
  link.download = `call-recordings-${new Date().toISOString().split('T')[0]}.csv`
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}
</script>

<style scoped>
.call-recordings-page { padding: 0; }

.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); flex-wrap: wrap; gap: 16px; }
.header-content h2 { margin: 0 0 4px; }
.header-actions { display: flex; gap: 12px; align-items: center; }

.search-input { padding: 8px 14px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); min-width: 240px; }

/* Stats */
.stats-row { display: grid; grid-template-columns: repeat(4, 1fr); gap: 16px; margin-bottom: 24px; }
.stat-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; text-align: center; }
.stat-value { display: block; font-size: 24px; font-weight: 700; color: var(--text-primary); }
.stat-label { font-size: 12px; color: var(--text-muted); }

/* Filters */
.filters-panel { display: flex; gap: 16px; padding: 16px; background: var(--bg-app); border-radius: var(--radius-md); margin-bottom: 24px; }
.filter-group { display: flex; flex-direction: column; gap: 4px; }
.filter-group label { font-size: 10px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.input-field { padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 13px; min-width: 140px; }

/* Table */
.recordings-table { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
.recordings-table table { width: 100%; border-collapse: collapse; }
.recordings-table th { text-align: left; padding: 12px 16px; font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); background: var(--bg-app); border-bottom: 1px solid var(--border-color); }
.recordings-table td { padding: 12px 16px; border-bottom: 1px solid var(--border-color); font-size: 13px; }
.recordings-table tr:hover { background: #f8fafc; cursor: pointer; }
.recordings-table tr.selected { background: #eef2ff; }

.datetime-cell { display: flex; flex-direction: column; }
.datetime-cell .date { font-weight: 600; }
.datetime-cell .time { font-size: 11px; color: var(--text-muted); }

.rec-now { color: #b91c1c; font-family: var(--font-sans, inherit); }
.rec-demand { margin-left: 6px; font-size: 11px; color: var(--text-muted); font-family: var(--font-sans, inherit); white-space: nowrap; }
.direction-badge { display: inline-flex; align-items: center; gap: 4px; font-size: 11px; font-weight: 600; padding: 3px 8px; border-radius: 4px; text-transform: capitalize; }
.direction-badge.inbound { background: #dcfce7; color: #16a34a; }
.direction-badge.outbound { background: #dbeafe; color: #2563eb; }
.direction-badge.internal { background: #f3e8ff; color: #7c3aed; }

.party-cell { display: flex; flex-direction: column; }
.party-cell .number { font-weight: 500; font-family: monospace; }
.party-cell .name { font-size: 11px; color: var(--text-muted); }

.mono { font-family: monospace; font-size: 12px; }

.actions-cell { white-space: nowrap; }
.actions-cell > * { display: inline-flex !important; vertical-align: middle; }
.actions-cell > * + * { margin-left: 4px; }
.action-btn { width: 28px; height: 28px; border-radius: 4px; border: 1px solid var(--border-color); background: white; cursor: pointer; display: flex; align-items: center; justify-content: center; color: var(--text-muted); }
.action-btn:hover { border-color: var(--primary-color); color: var(--primary-color); }
.action-btn.danger:hover { border-color: #ef4444; color: #ef4444; }

/* Pagination */
.pagination { display: flex; justify-content: space-between; align-items: center; margin-top: 16px; padding: 12px 16px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
.page-info { font-size: 12px; color: var(--text-muted); }
.page-controls { display: flex; align-items: center; gap: 4px; }
.page-btn { width: 32px; height: 32px; border: 1px solid var(--border-color); background: white; border-radius: 4px; display: flex; align-items: center; justify-content: center; cursor: pointer; font-size: 12px; font-weight: 500; }
.page-btn:hover { border-color: var(--primary-color); }
.page-btn.active { background: var(--primary-color); color: white; border-color: var(--primary-color); }
.page-btn:disabled { opacity: 0.5; cursor: not-allowed; }

/* Player Modal */
.modal-overlay { position: fixed; inset: 0; z-index: 100; display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,0.5); }
.player-modal { background: white; border-radius: var(--radius-md); width: 100%; max-width: 640px; max-height: calc(100vh - 48px); overflow-y: auto; }
.player-transcript { margin: 0 20px; }
.tr-mark { vertical-align: -2px; margin-left: 4px; color: var(--text-muted); }
.player-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.player-header h3 { margin: 0; font-size: 16px; }

.player-info { padding: 16px 20px; background: var(--bg-app); }
.call-parties { display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 14px; margin-bottom: 4px; }
.call-parties .arrow { width: 16px; height: 16px; color: var(--text-muted); }
.call-meta { font-size: 12px; color: var(--text-muted); }

.audio-player { padding: 20px; }

.player-actions { display: flex; gap: 12px; padding: 16px 20px; border-top: 1px solid var(--border-color); }

/* Buttons */
.btn-primary { display: flex; align-items: center; gap: 6px; background-color: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.btn-secondary { display: flex; align-items: center; gap: 6px; background: white; border: 1px solid var(--border-color); padding: 8px 14px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; font-size: 13px; }
.btn-secondary:hover { border-color: var(--primary-color); color: var(--primary-color); }
.btn-icon { width: 16px; height: 16px; }

.icon-xs { width: 12px; height: 12px; }
.icon-sm { width: 16px; height: 16px; }
.icon-lg { width: 24px; height: 24px; }

/* Player and states */
.audio-el { width: 100%; }
.player-status { margin: 0; font-size: 13px; color: var(--text-muted); }
.player-status.error { color: #b91c1c; }
.btn-icon-plain { background: none; border: none; cursor: pointer; padding: 4px; color: var(--text-muted); display: flex; }
.btn-icon-plain:hover { color: var(--text-primary); }
.btn-secondary.danger:hover { border-color: #ef4444; color: #ef4444; }
.btn-secondary.active { border-color: var(--primary-color); color: var(--primary-color); }
.btn-secondary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-link { align-self: flex-end; background: none; border: none; color: var(--primary-color); cursor: pointer; font-size: 13px; padding: 8px 0; }
.storage-note { margin-bottom: 16px; padding: 10px 14px; border-radius: 6px; font-size: 13px; background: #fffbeb; color: #92400e; border: 1px solid #fde68a; }
.storage-note.full { background: #fef2f2; color: #991b1b; border-color: #fecaca; }
.empty-cell { text-align: center; color: var(--text-muted); padding: 32px 16px !important; cursor: default; }
.notice { padding: 12px 16px; margin-bottom: 16px; border-radius: var(--radius-md); background: #fef2f2; color: #b91c1c; font-size: 13px; border: 1px solid #fecaca; }
.notice.warn { background: #fffbeb; color: #92400e; border-color: #fde68a; }
.direction-badge.local { background: #f3e8ff; color: #7c3aed; }
.recordings-table { overflow-x: auto; }

@media (max-width: 768px) {
  .stats-row { grid-template-columns: repeat(2, 1fr); }
  .filters-panel { flex-wrap: wrap; }
  .header-actions { flex-wrap: wrap; }
  .search-input { min-width: 0; flex: 1; }
}
</style>
