<template>
  <div class="recordings-page">
    <div class="view-header">
      <div class="header-content">
        <h2>My Recordings</h2>
        <p class="text-muted text-sm">Listen to and manage your call recordings.</p>
      </div>
    </div>

    <!-- Stats Row -->
    <div class="stats-row">
      <div class="stat-card">
        <div class="stat-icon total"><MicIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ recordings.length }}</span>
          <span class="stat-label">Total Recordings</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon personal"><UserIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ recordings.filter(r => !r.group).length }}</span>
          <span class="stat-label">Personal</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon group"><UsersIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ recordings.filter(r => r.group).length }}</span>
          <span class="stat-label">Group/Queue</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon storage"><HardDriveIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ totalStorage }}</span>
          <span class="stat-label">Storage Used</span>
        </div>
      </div>
    </div>

    <!-- Filters -->
    <div class="filter-bar">
      <div class="search-box">
        <SearchIcon class="search-icon" />
        <input v-model="searchQuery" class="search-input" type="search" aria-label="Search recordings" placeholder="Search by name, number, or date...">
      </div>
      <select v-model="filterType" aria-label="Which recordings" class="filter-select">
        <option value="">All Recordings</option>
        <option value="personal">Personal Only</option>
        <option value="group">Group/Queue Only</option>
      </select>
      <select v-model="filterDateRange" aria-label="When" class="filter-select">
        <option value="">All Time</option>
        <option value="today">Today</option>
        <option value="week">This Week</option>
        <option value="month">This Month</option>
      </select>
    </div>

    <!-- Audio Player -->
    <div class="audio-player" v-if="currentlyPlaying">
      <div class="player-info">
        <div class="player-icon"><PlayCircleIcon class="icon" /></div>
        <div class="player-details">
          <span class="player-title">{{ currentlyPlaying.from }} → {{ currentlyPlaying.to }}</span>
          <span class="player-meta">{{ currentlyPlaying.date }} at {{ currentlyPlaying.time }}</span>
        </div>
      </div>
      <div class="player-controls">
        <div class="waveform">
          <div class="wave-bar" v-for="i in 30" :key="i" :style="{ height: Math.random() * 100 + '%' }"></div>
        </div>
        <div class="time-display">
          <span>{{ playbackTime }}</span>
          <span>/</span>
          <span>{{ currentlyPlaying.duration }}</span>
        </div>
      </div>
      <div class="player-actions">
        <button aria-label="Back" class="player-btn" @click="seekBackward"><SkipBackIcon class="icon-sm" /></button>
        <button :aria-label="isPlaying ? 'Pause' : 'Play'" class="player-btn play" @click="togglePlayback">
          <PauseIcon v-if="isPlaying" class="icon" />
          <PlayIcon v-else class="icon" />
        </button>
        <button aria-label="Forward" class="player-btn" @click="seekForward"><SkipForwardIcon class="icon-sm" /></button>
        <button aria-label="Close player" class="player-btn" @click="stopPlayback"><XIcon class="icon-sm" /></button>
      </div>
    </div>

    <!-- Recordings List -->
    <div class="recordings-list">
      <div class="recording-item" 
           v-for="rec in filteredRecordings" 
           :key="rec.id"
           :class="{ playing: currentlyPlaying?.id === rec.id }">
        <div class="recording-icon" :class="rec.direction">
          <PhoneIncomingIcon v-if="rec.direction === 'inbound'" class="icon-sm" />
          <PhoneOutgoingIcon v-else class="icon-sm" />
        </div>
        
        <div class="recording-main">
          <div class="recording-parties">
            <span class="party from">{{ rec.from }}</span>
            <ArrowRightIcon class="arrow-icon" />
            <span class="party to">{{ rec.to }}</span>
          </div>
          <div class="recording-meta">
            <span class="meta-item"><CalendarIcon class="meta-icon" /> {{ rec.date }}</span>
            <span class="meta-item"><ClockIcon class="meta-icon" /> {{ rec.time }}</span>
            <span class="meta-item"><TimerIcon class="meta-icon" /> {{ rec.duration }}</span>
          </div>
        </div>

        <div class="recording-context">
          <span class="context-badge" :class="rec.group ? 'group' : 'personal'">
            {{ rec.group ? rec.group : 'Personal' }}
          </span>
        </div>

        <div class="recording-actions">
          <button class="action-btn play" @click="playRecording(rec)" :title="isPlayingThis(rec) ? 'Pause' : 'Play'">
            <PauseIcon v-if="isPlayingThis(rec)" class="icon-sm" />
            <PlayIcon v-else class="icon-sm" />
          </button>
          <button class="action-btn" @click="downloadRecording(rec)" title="Download">
            <DownloadIcon class="icon-sm" />
          </button>
          <button class="action-btn" @click="showTranscript(rec)" :title="rec.hasTranscript ? 'Transcript' : 'Transcribe'"
                  :aria-label="rec.hasTranscript ? 'Show transcript' : 'Transcribe'" v-if="rec.hasTranscript || canTranscribe"
                  :class="{ 'has-transcript': rec.hasTranscript }">
            <FileTextIcon class="icon-sm" />
          </button>
          <button class="action-btn danger" @click="deleteRecording(rec)" title="Delete">
            <TrashIcon class="icon-sm" />
          </button>
        </div>
      </div>

      <div class="empty-state" v-if="filteredRecordings.length === 0">
        <MicOffIcon class="empty-icon" />
        <p>{{ recordings.length ? 'No recordings match' : 'No recordings yet' }}</p>
        <span class="text-muted text-sm">{{ recordings.length ? 'Try other filters.' : 'Your recorded calls show here.' }}</span>
      </div>
    </div>

    <!-- Transcript Modal -->
    <div v-if="showingTranscript" class="modal-overlay" @click.self="showingTranscript = null">
      <div class="modal-card" role="dialog" aria-label="Call transcript">
        <div class="modal-header">
          <h3>Call Transcript</h3>
          <button class="btn-icon" @click="showingTranscript = null" aria-label="Close"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <div class="transcript-meta">
            <span>{{ showingTranscript.from }} → {{ showingTranscript.to }}</span>
            <span>{{ showingTranscript.date }} at {{ showingTranscript.time }}</span>
          </div>
          <RecordingTranscript :recording-id="showingTranscript.id" @seek="sec => seekIn(showingTranscript, sec)"
                               @status="s => { showingTranscript.hasTranscript = s === 'done' || showingTranscript.hasTranscript }" />
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, onBeforeUnmount, inject } from 'vue'
import { 
  Mic as MicIcon, MicOff as MicOffIcon, User as UserIcon, Users as UsersIcon,
  HardDrive as HardDriveIcon, Search as SearchIcon, 
  PhoneIncoming as PhoneIncomingIcon, PhoneOutgoing as PhoneOutgoingIcon,
  ArrowRight as ArrowRightIcon, Calendar as CalendarIcon, Clock as ClockIcon, Timer as TimerIcon,
  Play as PlayIcon, Pause as PauseIcon, PlayCircle as PlayCircleIcon,
  SkipBack as SkipBackIcon, SkipForward as SkipForwardIcon,
  Download as DownloadIcon, FileText as FileTextIcon, Trash2 as TrashIcon, X as XIcon
} from 'lucide-vue-next'
import { callRecordingsAPI } from '../../services/api'
import RecordingTranscript from '../../components/recordings/RecordingTranscript.vue'
import { mediaObjectUrl, revokeMediaUrl, downloadMedia } from '../../services/media'

const searchQuery = ref('')
const filterType = ref('')
const filterDateRange = ref('')
const currentlyPlaying = ref(null)
const isPlaying = ref(false)
const playbackTime = ref('00:00')
const showingTranscript = ref(null)
const canTranscribe = ref(false)
const loading = ref(false)
const audioEl = ref(null)

const recordings = ref([])
const toast = inject('toast', null)
const showError = (msg) => toast?.error(msg)

const formatRecording = (r) => {
  const dt = new Date(r.start_time || r.created_at)
  const durationSec = r.duration || r.billsec || 0
  const mins = Math.floor(durationSec / 60)
  const secs = String(durationSec % 60).padStart(2, '0')
  const sizeKB = r.file_size || 0
  const sizeMB = (sizeKB / (1024 * 1024)).toFixed(1)

  return {
    id: r.id,
    date: dt.toLocaleDateString([], { month: 'short', day: 'numeric', year: 'numeric' }),
    time: dt.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' }),
    from: r.caller_number || r.caller_id_number || r.src || 'Unknown',
    to: r.callee_number || r.destination_number || r.dst || 'Unknown',
    duration: `${mins}:${secs}`,
    direction: r.direction || 'inbound',
    group: r.queue_name || r.group || null,
    hasTranscript: r.transcription_status === 'done',
    size: `${sizeMB} MB`,
    rawDate: dt.toISOString(),
    file_name: r.file_name || null,
  }
}

const fetchRecordings = async () => {
  loading.value = true
  try {
    const res = await callRecordingsAPI.list({ limit: 100 })
    recordings.value = (Array.isArray(res.data) ? res.data : []).map(formatRecording)
    canTranscribe.value = !!res._meta?.transcription?.available
  } catch (err) {
    console.error('Failed to load recordings:', err)
    recordings.value = []
  } finally {
    loading.value = false
  }
}

onMounted(fetchRecordings)

const totalStorage = computed(() => {
  const total = recordings.value.reduce((sum, r) => sum + parseFloat(r.size), 0)
  return total.toFixed(1) + ' MB'
})

const filteredRecordings = computed(() => {
  const now = new Date()
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate())
  const startOfWeek = new Date(startOfToday)
  startOfWeek.setDate(startOfWeek.getDate() - startOfWeek.getDay())
  const startOfMonth = new Date(now.getFullYear(), now.getMonth(), 1)

  return recordings.value.filter(r => {
    const matchesSearch = !searchQuery.value || 
      r.from.toLowerCase().includes(searchQuery.value.toLowerCase()) ||
      r.to.toLowerCase().includes(searchQuery.value.toLowerCase()) ||
      r.date.toLowerCase().includes(searchQuery.value.toLowerCase())
    
    const matchesType = !filterType.value ||
      (filterType.value === 'personal' && !r.group) ||
      (filterType.value === 'group' && r.group)

    let matchesDate = true
    if (filterDateRange.value && r.rawDate) {
      const rd = new Date(r.rawDate)
      if (filterDateRange.value === 'today') {
        matchesDate = rd >= startOfToday
      } else if (filterDateRange.value === 'week') {
        matchesDate = rd >= startOfWeek
      } else if (filterDateRange.value === 'month') {
        matchesDate = rd >= startOfMonth
      }
    }
    
    return matchesSearch && matchesType && matchesDate
  })
})

const isPlayingThis = (rec) => currentlyPlaying.value?.id === rec.id && isPlaying.value

// The stream needs the session's auth header, which an Audio element can't
// send, so the file is fetched and played from a blob URL.
let audioUrl = ''
let playToken = 0

const playRecording = async (rec) => {
  if (currentlyPlaying.value?.id === rec.id) {
    togglePlayback()
    return
  }
  stopPlayback()
  currentlyPlaying.value = rec
  isPlaying.value = true
  playbackTime.value = '00:00'
  const token = ++playToken
  try {
    const url = await mediaObjectUrl(`/recordings/${rec.id}/stream`, { kind: 'call' })
    if (token !== playToken) { revokeMediaUrl(url); return }
    audioUrl = url
    const el = new Audio(url)
    audioEl.value = el
    el.addEventListener('timeupdate', () => {
      const m = Math.floor(el.currentTime / 60)
      const s = String(Math.floor(el.currentTime % 60)).padStart(2, '0')
      playbackTime.value = `${m}:${s}`
    })
    el.addEventListener('ended', () => { isPlaying.value = false })
    await el.play()
  } catch (err) {
    if (token !== playToken) return
    console.error('Failed to play recording:', err)
    showError(err?.message || 'Could not play the recording.')
    stopPlayback()
  }
}

const togglePlayback = () => {
  if (!audioEl.value) return
  isPlaying.value = !isPlaying.value
  isPlaying.value ? audioEl.value.play() : audioEl.value.pause()
}
const stopPlayback = () => {
  playToken++
  if (audioEl.value) { audioEl.value.pause(); audioEl.value = null }
  revokeMediaUrl(audioUrl)
  audioUrl = ''
  currentlyPlaying.value = null
  isPlaying.value = false
}
onBeforeUnmount(stopPlayback)
const seekBackward = () => { if (audioEl.value) audioEl.value.currentTime = Math.max(0, audioEl.value.currentTime - 10) }
const seekForward = () => { if (audioEl.value) audioEl.value.currentTime += 10 }

const downloadRecording = async (rec) => {
  try {
    await downloadMedia(`/recordings/${rec.id}/download`, { kind: 'call' }, rec.file_name || `recording-${rec.id}.wav`)
  } catch (err) {
    showError(err?.message || 'Could not download the recording.')
  }
}

const deleteRecording = async (rec) => {
  if (!(await askFirst('Delete this recording?', 'Delete'))) return
  try {
    await callRecordingsAPI.delete(rec.id)
    recordings.value = recordings.value.filter(r => r.id !== rec.id)
    if (currentlyPlaying.value?.id === rec.id) stopPlayback()
  } catch (err) {
    console.error('Failed to delete recording:', err)
  }
}

const showTranscript = (rec) => { showingTranscript.value = rec }

// A transcript line's time plays the recording from there.
const seekIn = async (rec, sec) => {
  if (currentlyPlaying.value?.id !== rec.id) await playRecording(rec)
  if (!audioEl.value) return
  audioEl.value.currentTime = sec || 0
  if (!isPlaying.value) togglePlayback()
}
</script>

<style scoped>
.recordings-page { padding: 0; }

.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }
.header-content h2 { margin: 0 0 4px; }

/* Stats */
.stats-row { display: grid; grid-template-columns: repeat(4, 1fr); gap: 16px; margin-bottom: var(--spacing-lg); }
.stat-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; display: flex; align-items: center; gap: 12px; }
.stat-icon { width: 40px; height: 40px; border-radius: 10px; display: flex; align-items: center; justify-content: center; }
.stat-icon .icon { width: 20px; height: 20px; }
.stat-icon.total { background: #dbeafe; color: #2563eb; }
.stat-icon.personal { background: #dcfce7; color: #16a34a; }
.stat-icon.group { background: #fef3c7; color: #b45309; }
.stat-icon.storage { background: #f3e8ff; color: #7c3aed; }
.stat-info { display: flex; flex-direction: column; }
.stat-value { font-size: 20px; font-weight: 700; }
.stat-label { font-size: 12px; color: var(--text-muted); }

/* Filters */
.filter-bar { display: flex; gap: 12px; margin-bottom: 16px; }
.search-box { position: relative; flex: 1; max-width: 320px; }
.search-icon { position: absolute; left: 12px; top: 50%; transform: translateY(-50%); width: 16px; height: 16px; color: var(--text-muted); }
.search-input { width: 100%; padding: 10px 12px 10px 38px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 13px; }
.filter-select { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 13px; background: white; }

/* Audio Player */
.audio-player {
  display: flex;
  align-items: center;
  gap: 20px;
  padding: 16px 20px;
  background: linear-gradient(135deg, var(--primary-color), #818cf8);
  border-radius: var(--radius-md);
  margin-bottom: 16px;
  color: white;
}

.player-info { display: flex; align-items: center; gap: 12px; }
.player-icon { opacity: 0.8; }
.player-icon .icon { width: 32px; height: 32px; }
.player-details { display: flex; flex-direction: column; }
.player-title { font-weight: 600; font-size: 14px; }
.player-meta { font-size: 12px; opacity: 0.8; }

.player-controls { flex: 1; display: flex; align-items: center; gap: 16px; }
.waveform { display: flex; align-items: center; gap: 2px; height: 32px; flex: 1; }
.wave-bar { width: 3px; background: rgba(255,255,255,0.5); border-radius: 2px; min-height: 4px; }
.time-display { font-family: monospace; font-size: 12px; opacity: 0.9; }

.player-actions { display: flex; gap: 8px; }
.player-btn { width: 36px; height: 36px; border-radius: 50%; border: none; background: rgba(255,255,255,0.2); color: white; cursor: pointer; display: flex; align-items: center; justify-content: center; }
.player-btn:hover { background: rgba(255,255,255,0.3); }
.player-btn.play { width: 44px; height: 44px; background: white; color: var(--primary-color); }

/* Recordings List */
.recordings-list { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow: hidden; }

.recording-item {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 16px 20px;
  border-bottom: 1px solid var(--border-color);
  transition: background 0.15s;
}
.recording-item:last-child { border-bottom: none; }
.recording-item:hover { background: var(--bg-app); }
.recording-item.playing { background: var(--primary-light); }

.recording-icon {
  flex-shrink: 0;
  width: 40px;
  height: 40px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.recording-icon.inbound { background: #dcfce7; color: #16a34a; }
.recording-icon.outbound { background: #dbeafe; color: #2563eb; }

.recording-main { flex: 1; }
.recording-parties { display: flex; align-items: center; gap: 8px; margin-bottom: 4px; }
.party { font-weight: 600; font-size: 14px; }
.arrow-icon { width: 14px; height: 14px; color: var(--text-muted); }

.recording-meta { display: flex; gap: 16px; }
.meta-item { display: flex; align-items: center; gap: 4px; font-size: 12px; color: var(--text-muted); }
.meta-icon { width: 12px; height: 12px; }

.recording-context { min-width: 100px; }
.context-badge { font-size: 11px; font-weight: 600; padding: 4px 10px; border-radius: 20px; text-transform: uppercase; }
.context-badge.personal { background: #f1f5f9; color: #64748b; }
.context-badge.group { background: #dbeafe; color: #2563eb; }

.recording-actions { display: flex; gap: 4px; }
.action-btn {
  width: 32px;
  height: 32px;
  border-radius: 6px;
  border: 1px solid var(--border-color);
  background: white;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--text-muted);
  transition: all 0.15s;
}
.action-btn:hover { border-color: var(--primary-color); color: var(--primary-color); }
.action-btn.play { background: var(--primary-color); color: white; border-color: var(--primary-color); }
.action-btn.danger:hover { border-color: #ef4444; color: #ef4444; }

.empty-state { text-align: center; padding: 48px; color: var(--text-muted); }
.empty-icon { width: 48px; height: 48px; opacity: 0.3; margin-bottom: 16px; }

/* Modal */
.modal-overlay { position: fixed; inset: 0; z-index: 100; display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,0.5); }
.modal-card { background: white; border-radius: var(--radius-md); width: 100%; max-width: 560px; max-height: 80vh; display: flex; flex-direction: column; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { font-size: 16px; font-weight: 700; margin: 0; }
.modal-body { padding: 20px; overflow-y: auto; }
.action-btn.has-transcript { color: var(--primary-color); }
.modal-actions { display: flex; justify-content: flex-end; gap: 12px; padding: 16px 20px; border-top: 1px solid var(--border-color); }

.transcript-meta { display: flex; justify-content: space-between; font-size: 12px; color: var(--text-muted); margin-bottom: 16px; padding-bottom: 12px; border-bottom: 1px solid var(--border-color); }


/* Buttons */
.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 10px 20px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; }
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 10px 20px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.btn-icon { background: none; border: none; cursor: pointer; color: var(--text-muted); padding: 4px; }

.icon-sm { width: 16px; height: 16px; }
.icon { width: 20px; height: 20px; }

@media (max-width: 768px) {
  .stats-row { grid-template-columns: 1fr 1fr; gap: 12px; }
  .stat-card { padding: 12px; min-width: 0; }
  .audio-player { flex-wrap: wrap; gap: 12px; padding: 12px; }
  .player-controls { flex-basis: 100%; min-width: 0; }
  .waveform { min-width: 0; overflow: hidden; }
  .recording-item { flex-wrap: wrap; gap: 12px; padding: 12px; }
  .recording-main { min-width: 0; flex: 1 1 calc(100% - 60px); }
  .recording-parties, .recording-meta { flex-wrap: wrap; gap: 4px 10px; }
  .recording-actions { margin-left: auto; gap: 8px; }
  .action-btn { width: 40px; height: 40px; }
}
</style>
