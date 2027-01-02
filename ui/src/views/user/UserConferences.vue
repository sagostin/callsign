<template>
  <div class="conferences-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Conferences</h2>
      </div>
      <button class="btn-primary" @click="openCreate">+ New Room</button>
    </div>


    <div class="tabs">
      <button class="tab" :class="{ active: activeTab === 'rooms' }" @click="activeTab = 'rooms'">Rooms</button>
      <!-- Scheduled tab hidden: backend meeting scheduling API does not exist yet. -->
      <button class="tab" :class="{ active: activeTab === 'history' }" @click="activeTab = 'history'">History</button>
    </div>

    <!-- MY ROOMS TAB -->
    <div class="tab-content" v-if="activeTab === 'rooms'">
      <div class="rooms-grid">
        <div class="room-card" v-for="conf in conferences" :key="conf.id" :class="{ active: conf.status === 'active' }">
          <div class="room-header">
            <div class="room-info">
              <h4>{{ conf.name }}</h4>
              <div class="room-meta">
                <span class="room-ext">Ext. {{ conf.extension }}</span>
                <span class="room-pin" v-if="conf.pin">PIN: {{ conf.pin }}</span>
                <span class="room-pin" v-else-if="conf.hasPin">PIN required</span>
                <span class="room-pin" v-else>No PIN</span>
              </div>
            </div>
            <span v-if="conf.status === 'active'" class="badge badge-good">{{ conf.participants === 1 ? '1 person' : `${conf.participants} people` }}</span>
          </div>

          <div class="room-details" v-if="conf.status === 'active'">
            <div class="participants-preview">
              <div class="participant-avatar" v-for="i in Math.min(conf.participants, 4)" :key="i">{{ i }}</div>
              <span class="more-participants" v-if="conf.participants > 4">+{{ conf.participants - 4 }}</span>
            </div>
            <span class="call-duration">{{ conf.duration }}</span>
          </div>

          <div class="room-actions">
            <button class="btn-secondary" @click="joinConference(conf)">
              <PhoneCallIcon class="icon-sm" /> Join
            </button>
            <button class="btn-secondary" @click="shareConference(conf)">
              <ShareIcon class="icon-sm" /> Share
            </button>
            <button v-if="conf.owned" class="btn-secondary" @click="editConference(conf)" aria-label="Room settings">
              <SettingsIcon class="icon-sm" />
            </button>
          </div>
        </div>

        <p v-if="!conferences.length" class="empty-state card-empty">No rooms yet. Make one to have your own number for meetings.</p>
      </div>
    </div>

    <!-- Scheduled tab content removed: backend meeting scheduling API does not exist yet. -->

    <!-- HISTORY TAB -->
    <div class="tab-content" v-else-if="activeTab === 'history'">
      <DataTable :columns="historyColumns" :data="meetingHistory" actions
      empty="No meetings yet. Ones held in your rooms are listed here.">
        <template #duration="{ value }">
          <span class="mono">{{ value }}</span>
        </template>
        <template #participants="{ value }">
          <span class="participant-badge">{{ value === 1 ? '1 person' : `${value} people` }}</span>
        </template>
        <template #actions="{ row }">
          <!-- Recording playback hidden: no streaming endpoint for conference recordings. -->
          <button class="btn-link" @click="viewDetails(row)">Details</button>
        </template>
      </DataTable>
    </div>

    <!-- CREATE ROOM MODAL -->
    <div v-if="showCreateModal" class="modal-overlay" @click.self="showCreateModal = false">
      <div class="modal-card">
        <div class="modal-header">
          <h3>{{ editingConference ? 'Room settings' : 'New room' }}</h3>
          <button aria-label="Close" class="btn-icon" @click="showCreateModal = false"><XIcon class="icon-sm" /></button>
        </div>
        
        <div class="modal-body">
          <div class="form-group">
            <label for="user-conferences-room-name">Room Name</label>
            <input id="user-conferences-room-name" v-model="newRoom.name" class="input-field" placeholder="e.g. Team Standup">
          </div>

          <div class="form-row">
            <div class="form-group">
              <label for="user-conferences-number-to-dial">Number to dial</label>
              <input id="user-conferences-number-to-dial" v-model="newRoom.extension" class="input-field code" inputmode="numeric" placeholder="3050">
            </div>
            <div class="form-group">
              <label for="user-conferences-pin">PIN (Optional)</label>
              <input id="user-conferences-pin" v-model="newRoom.pin" class="input-field code" inputmode="numeric" placeholder="1234">
            </div>
          </div>

          <div class="form-group">
            <label for="user-conferences-max-participants">Max Participants</label>
            <select id="user-conferences-max-participants" v-model="newRoom.maxParticipants" class="input-field">
              <option value="0">No limit</option>
              <option value="10">10 participants</option>
              <option value="25">25 participants</option>
              <option value="50">50 participants</option>
              <option value="100">100 participants</option>
            </select>
          </div>

          <div class="form-section">
            <h4>Options</h4>
            <div class="checkbox-group">
              <label class="checkbox-row">
                <input type="checkbox" v-model="newRoom.announceJoin">
                <span>Tell callers how many people are in the room</span>
              </label>
              <label class="checkbox-row">
                <input type="checkbox" v-model="newRoom.joinTones">
                <span>Play a tone when someone joins or leaves</span>
              </label>
              <label class="checkbox-row">
                <input type="checkbox" v-model="newRoom.muteOnEntry">
                <span>Mute participants on entry</span>
              </label>
            </div>
          </div>
        </div>

        <div class="modal-actions">
          <button v-if="editingConference" class="btn-secondary danger" @click="deleteRoom">Delete room</button>
          <button class="btn-secondary" @click="showCreateModal = false">Cancel</button>
          <button class="btn-primary" @click="createRoom" :disabled="!newRoom.name || !newRoom.extension || saving">{{ editingConference ? 'Save' : 'Create room' }}</button>
        </div>
      </div>
    </div>

    <!-- SHARE MODAL -->
    <div v-if="showShareModal" class="modal-overlay" @click.self="showShareModal = false">
      <div class="modal-card small">
        <div class="modal-header">
          <h3>Share Conference</h3>
          <button aria-label="Close" class="btn-icon" @click="showShareModal = false"><XIcon class="icon-sm" /></button>
        </div>
        
        <div class="modal-body">
          <div class="share-info">
            <div class="share-item" v-for="num in sharingConference?.dialIn || []" :key="num">
              <span class="share-label">Dial-in number</span>
              <div class="share-value">
                <span>{{ num }}</span>
                <button class="btn-icon" @click="copy(num)" aria-label="Copy number"><CopyIcon class="icon-xs" /></button>
              </div>
            </div>
            <div class="share-item">
              <span class="share-label">From a phone here</span>
              <div class="share-value">
                <span>{{ sharingConference?.extension }}</span>
                <button aria-label="Copy the number" class="btn-icon" @click="copy(sharingConference?.extension)"><CopyIcon class="icon-xs" /></button>
              </div>
            </div>
            <div class="share-item" v-if="sharingConference?.pin">
              <span class="share-label">PIN</span>
              <div class="share-value">
                <span>{{ sharingConference?.pin }}</span>
                <button aria-label="Copy the PIN" class="btn-icon" @click="copy(sharingConference?.pin)"><CopyIcon class="icon-xs" /></button>
              </div>
            </div>
          </div>

          <p v-if="!(sharingConference?.dialIn || []).length" class="text-muted text-sm">No outside number rings this room yet. An admin can point one at it.</p>
        </div>
      </div>
    </div>

    <!-- SESSION DETAILS MODAL -->
    <div v-if="showDetailsModal" class="modal-overlay" @click.self="showDetailsModal = false">
      <div class="modal-card small">
        <div class="modal-header">
          <h3>Session Details</h3>
          <button aria-label="Close" class="btn-icon" @click="showDetailsModal = false"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <div v-if="sessionDetailsLoading" class="empty-state">
            <p>Loading participants...</p>
          </div>
          <div v-else-if="sessionParticipants.length === 0" class="empty-state">
            <p>No participant data available.</p>
          </div>
          <div v-else class="participant-list">
            <div class="participant-item" v-for="p in sessionParticipants" :key="p.id">
              <div class="participant-info">
                <span class="participant-name">{{ p.caller_id_name || 'Unknown' }}</span>
                <span class="participant-number">{{ p.caller_id_number || p.uuid }}</span>
              </div>
              <div class="participant-meta">
                <span class="participant-time">{{ formatJoinTime(p.join_time) }} to {{ p.leave_time ? formatJoinTime(p.leave_time) : 'now' }}</span>
                <span v-if="p.moderator" class="participant-status">Moderator</span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import { useRouter } from 'vue-router'
import { PhoneCall as PhoneCallIcon, Share2 as ShareIcon, Settings as SettingsIcon, X as XIcon, Copy as CopyIcon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import { conferencesAPI } from '../../services/api'
import { clock } from '@/composables/useLiveConferences'

const router = useRouter()
const toast = inject('toast')
const activeTab = ref('rooms')
const showCreateModal = ref(false)
const showScheduleModal = ref(false)
const showShareModal = ref(false)
const sharingConference = ref(null)
const loading = ref(false)
const editingConference = ref(null)
const showDetailsModal = ref(false)
const sessionDetailsLoading = ref(false)
const sessionParticipants = ref([])
const selectedSession = ref(null)

const blankRoom = () => ({ name: '', extension: '', pin: '', maxParticipants: '25', announceJoin: true, joinTones: true, muteOnEntry: false })
const newRoom = ref(blankRoom())
const saving = ref(false)

const openCreate = () => {
  editingConference.value = null
  newRoom.value = blankRoom()
  showCreateModal.value = true
}

const conferences = ref([])
const scheduledMeetings = ref([])

const historyColumns = [
  { key: 'date', label: 'Date', width: '120px' },
  { key: 'name', label: 'Conference' },
  { key: 'duration', label: 'Duration', width: '100px' },
  { key: 'participants', label: 'Most at once', width: '120px' },
  { key: 'recording', label: 'Recorded', width: '100px' }
]

const meetingHistory = ref([])

const loadConferences = async () => {
  loading.value = true
  try {
    const res = await conferencesAPI.list()
    const data = res.data || []
    conferences.value = data.map(c => ({
      id: c.id,
      name: c.name || `Conference ${c.extension}`,
      extension: c.extension || c.dial_code || '',
      pin: c.pin || '',
      hasPin: !!(c.pin || c.has_pin),
      status: 'idle',
      participants: 0,
      duration: '',
      maxParticipants: c.max_members || 0,
      announceJoin: c.announce_count !== false,
      joinTones: !!c.join_tones,
      muteOnEntry: !!c.mute_on_join,
      owned: !!c.owned,
      dialIn: c.dial_in || []
    }))

    // Try to get live status
    try {
      const liveRes = await conferencesAPI.listLive()
      const liveData = liveRes.data || []
      for (const live of liveData) {
        const match = conferences.value.find(c => c.id === live.conference_id)
        if (match) {
          match.status = 'active'
          match.participants = live.member_count || 0
          match.duration = clock(live.run_time_seconds)
        }
      }
    } catch { /* live data optional */ }
  } catch (err) {
    console.error('Failed to load conferences:', err)
  }
  loading.value = false
}

const loadHistory = async () => {
  try {
    const res = await conferencesAPI.getSessions('all')
    meetingHistory.value = (res.data || []).map(s => ({
      id: s.id,
      date: new Date(s.start_time).toLocaleDateString(),
      name: s.title || 'Deleted room',
      duration: clock(s.seconds),
      participants: s.max_members,
      recording: s.recording ? 'Yes' : 'No'
    }))
  } catch { /* sessions optional */ }
}

onMounted(async () => {
  await loadConferences()
  await loadHistory()
})

const joinConference = (conf) => {
  router.push({ name: 'PortalDialer', query: { dial: conf.extension } })
}

const shareConference = (conf) => {
  sharingConference.value = conf
  showShareModal.value = true
}

const editConference = (conf) => {
  editingConference.value = conf
  newRoom.value = {
    name: conf.name,
    extension: conf.extension,
    pin: conf.pin,
    maxParticipants: String(conf.maxParticipants || 0),
    announceJoin: conf.announceJoin !== false,
    joinTones: !!conf.joinTones,
    muteOnEntry: conf.muteOnEntry || false
  }
  showCreateModal.value = true
}

// Meeting scheduling functions hidden: backend meeting scheduling API does not exist yet.
// const startMeeting = (meeting) => { ... }
// const editMeeting = (meeting) => { ... }
// const cancelMeeting = (meeting) => { ... }

// Recording playback hidden: no streaming endpoint for conference recordings.
// const playRecording = (row) => { ... }

const viewDetails = async (row) => {
  selectedSession.value = row
  showDetailsModal.value = true
  sessionDetailsLoading.value = true
  sessionParticipants.value = []
  try {
    if (!row.id) {
      sessionParticipants.value = []
      return
    }
    const res = await conferencesAPI.getSessionParticipants(row.id)
    sessionParticipants.value = res.data || []
  } catch (err) {
    console.error('Failed to load session participants:', err)
    sessionParticipants.value = []
  } finally {
    sessionDetailsLoading.value = false
  }
}

const formatJoinTime = (joinTime) => {
  if (!joinTime) return ''
  return new Date(joinTime).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
}

const roomBody = () => ({
  name: newRoom.value.name.trim(),
  extension: String(newRoom.value.extension).trim(),
  pin: String(newRoom.value.pin || '').trim(),
  max_members: parseInt(newRoom.value.maxParticipants) || 0,
  announce_count: newRoom.value.announceJoin,
  join_tones: newRoom.value.joinTones,
  mute_on_join: newRoom.value.muteOnEntry
})

const createRoom = async () => {
  if (saving.value) return
  saving.value = true
  try {
    if (editingConference.value) {
      await conferencesAPI.update(editingConference.value.id, roomBody())
      toast?.success('Room saved')
    } else {
      await conferencesAPI.create(roomBody())
      toast?.success('Room created')
    }
    showCreateModal.value = false
    editingConference.value = null
    await loadConferences()
  } catch (err) {
    toast?.error(err.message || 'Failed to save the room')
  } finally {
    saving.value = false
  }
}

const deleteRoom = async () => {
  const conf = editingConference.value
  if (!conf || !(await askFirst(`Delete the room "${conf.name}"? Its number stops working.`, 'Delete'))) return
  try {
    await conferencesAPI.delete(conf.id)
    toast?.success('Room deleted')
    showCreateModal.value = false
    editingConference.value = null
    await loadConferences()
  } catch (err) {
    toast?.error(err.message || 'Failed to delete the room')
  }
}

const copy = (text) => {
  navigator.clipboard.writeText(text).then(() => {
    toast?.success('Copied to clipboard')
  })
}
</script>

<style scoped>
.form-group { margin-bottom: 16px; }
.conferences-page { padding: 0; }

/* Stats */

/* Tabs */

/* Rooms Grid */
.rooms-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(320px, 100%), 1fr)); gap: 16px; }

.room-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; display: flex; flex-direction: column; gap: 12px; }
.room-card.active { border-color: #22c55e; background: #f0fdf4; }


.room-header { display: flex; align-items: flex-start; gap: 12px; }
.room-info { flex: 1; min-width: 0; }
.room-info h4 { font-size: 14px; font-weight: 600; margin: 0 0 4px; }
.room-meta { display: flex; flex-wrap: wrap; align-items: center; gap: 2px 12px; font-size: 13px; color: var(--text-secondary); }


.room-details { display: flex; justify-content: space-between; align-items: center; padding: 8px 0; border-top: 1px solid var(--border-color); }
.participants-preview { display: flex; align-items: center; }
.participant-avatar { width: 28px; height: 28px; background: var(--primary-light); color: var(--primary-color); border-radius: 50%; display: flex; align-items: center; justify-content: center; font-size: 10px; font-weight: 700; margin-left: -8px; border: 2px solid white; }
.participant-avatar:first-child { margin-left: 0; }
.more-participants { font-size: 11px; color: var(--text-muted); margin-left: 8px; }
.call-duration { font-family: monospace; font-size: 12px; color: #16a34a; font-weight: 600; }

.room-actions { display: flex; gap: 8px; }

/* Scheduled */
.scheduled-list { display: flex; flex-direction: column; gap: 12px; }
.scheduled-card { display: flex; gap: 16px; padding: 16px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }

.meeting-date { display: flex; flex-direction: column; align-items: center; justify-content: center; width: 50px; padding: 8px; background: var(--primary-light); border-radius: 8px; }
.date-day { font-size: 20px; font-weight: 700; color: var(--primary-color); }
.date-month { font-size: 12px; color: var(--text-muted); }

.meeting-info { flex: 1; }
.meeting-info h4 { font-size: 14px; font-weight: 600; margin: 0 0 6px; }
.meeting-meta { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--text-muted); margin-bottom: 6px; }
.meeting-participants { display: flex; align-items: center; gap: 8px; }
.participant-count { font-size: 11px; color: var(--text-muted); }
.participant-avatars { display: flex; }
.avatar { width: 24px; height: 24px; background: var(--bg-app); border-radius: 50%; display: flex; align-items: center; justify-content: center; font-size: 10px; font-weight: 600; margin-left: -6px; border: 2px solid white; }
.avatar:first-child { margin-left: 0; }

.meeting-actions { display: flex; flex-direction: column; gap: 4px; align-items: flex-end; }

.empty-state { text-align: center; padding: 48px; color: var(--text-muted); }
.empty-icon { width: 48px; height: 48px; opacity: 0.3; margin-bottom: 16px; }


/* Share */
.share-info { display: flex; flex-direction: column; gap: 12px; margin-bottom: 16px; }
.share-item { display: flex; justify-content: space-between; align-items: center; padding: 12px; background: var(--bg-app); border-radius: 6px; }
.share-label { font-size: 12px; color: var(--text-muted); font-weight: 500; }
.share-value { display: flex; align-items: center; gap: 8px; font-family: monospace; }
.share-link { display: flex; gap: 8px; }
.share-link .input-field { flex: 1; font-size: 12px; }

/* Buttons */
.btn-secondary.danger { margin-right: auto; }
.text-bad { color: var(--status-bad); }

/* Form */
.form-row { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.form-section { margin-top: 16px; }
.form-section h4 { font-size: 13px; font-weight: 600; margin: 0 0 8px; }
label { font-size: 13px; font-weight: 500; color: var(--text-primary); }
.checkbox-group { display: flex; flex-direction: column; gap: 8px; }
.checkbox-group .checkbox-row { text-transform: none; letter-spacing: normal; font-weight: 400; color: var(--text-primary); display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }

/* Modal */
.modal-card { width: 100%; max-width: 480px; }
.modal-card.small { max-width: 400px; }

.icon-sm { width: 16px; height: 16px; }
.icon-md { width: 20px; height: 20px; }
.icon-lg { width: 24px; height: 24px; }
.icon-xs { width: 14px; height: 14px; }
.mono { font-family: monospace; }
.participant-badge { background: var(--bg-app); padding: 2px 8px; border-radius: 4px; font-size: 12px; }

/* Session Details Modal */
.participant-list { display: flex; flex-direction: column; gap: 8px; }
.participant-item { display: flex; justify-content: space-between; align-items: center; padding: 10px 12px; background: var(--bg-app); border-radius: 6px; }
.participant-info { display: flex; flex-direction: column; }
.participant-name { font-weight: 600; font-size: 13px; }
.participant-number { font-size: 11px; color: var(--text-muted); font-family: monospace; }
.participant-meta { display: flex; align-items: center; gap: 8px; }
.participant-time { font-size: 11px; color: var(--text-muted); }
.participant-status { font-size: 10px; font-weight: 600; padding: 2px 6px; border-radius: 4px; background: #dcfce7; color: #16a34a; }
.participant-status.muted { background: #fee2e2; color: #dc2626; }

@keyframes pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.5; }
}

@media (max-width: 768px) {
  .form-row { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); }
}
</style>
