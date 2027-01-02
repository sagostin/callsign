<template>
  <div class="recordings-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Recordings</h2>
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
import { MicOff as MicOffIcon, Search as SearchIcon, PhoneIncoming as PhoneIncomingIcon, PhoneOutgoing as PhoneOutgoingIcon, ArrowRight as ArrowRightIcon, Calendar as CalendarIcon, Clock as ClockIcon, Timer as TimerIcon, Play as PlayIcon, Pause as PauseIcon, PlayCircle as PlayCircleIcon, SkipBack as SkipBackIcon, SkipForward as SkipForwardIcon, Download as DownloadIcon, FileText as FileTextIcon, Trash2 as TrashIcon, X as XIcon } from 'lucide-vue-next'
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

/* Stats */

/* Filters */
.search-input { width: 100%; }

/* Audio Player */
.audio-player {
  display: flex;
  align-items: center;
  gap: 20px;
  padding: 16px 20px;
  background: var(--primary-color);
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
.context-badge { font-size: 12px; font-weight: 500; padding: 4px 10px; border-radius: 20px; text-transform: capitalize; }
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
  transition: var(--transition-colors);
}
.action-btn:hover { border-color: var(--primary-color); color: var(--primary-color); }
.action-btn.play { background: var(--primary-color); color: white; border-color: var(--primary-color); }
.action-btn.danger:hover { border-color: #ef4444; color: #ef4444; }

.empty-state { text-align: center; padding: 48px; color: var(--text-muted); }
.empty-icon { width: 48px; height: 48px; opacity: 0.3; margin-bottom: 16px; }

/* Modal */
.modal-card { width: 100%; max-width: 560px; display: flex; flex-direction: column; }
.action-btn.has-transcript { color: var(--primary-color); }

.transcript-meta { display: flex; justify-content: space-between; font-size: 12px; color: var(--text-muted); margin-bottom: 16px; padding-bottom: 12px; border-bottom: 1px solid var(--border-color); }

/* Buttons */

.icon-sm { width: 16px; height: 16px; }
.icon { width: 20px; height: 20px; }

@media (max-width: 768px) {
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
