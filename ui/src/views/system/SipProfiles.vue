<template>
  <div class="view-header">
    <div class="header-content">
      <h2>SIP Profiles</h2>
      <p v-if="server">The profiles are the same on every server; their state is that of {{ server }}.</p>
    </div>
    <div class="header-actions">
      <ServerPicker v-model="server" :servers="servers" />
      <button class="btn-secondary" @click="writeFiles" :disabled="syncing">
        <RefreshCwIcon class="btn-icon" :class="{ spinning: syncing }" />
        Write Files
      </button>

      <button class="btn-secondary" @click="refreshAll" :disabled="refreshing">
        <RefreshCwIcon class="btn-icon" :class="{ spinning: refreshing }" />
        Refresh
      </button>
      <button class="btn-secondary" @click="reloadXML" :disabled="reloadingXML">
        <ServerIcon class="btn-icon" />
        Reload XML
      </button>
    </div>
  </div>

  <!-- Command Output Modal -->
  <div v-if="showOutputModal" class="modal-overlay" @click.self="showOutputModal = false">
    <div class="modal-card">
      <div class="modal-header">
        <h3>Command Output</h3>
        <button class="btn-icon" aria-label="Close" @click="showOutputModal = false"><XIcon class="icon-sm" /></button>
      </div>
      <div class="modal-body">
        <pre class="command-output">{{ commandOutput }}</pre>
      </div>
      <div class="modal-actions">
        <button class="btn-primary" @click="showOutputModal = false">Close</button>
      </div>
    </div>
  </div>

  <!-- Live Status -->
  <div class="section-header">
    <span v-if="eslConnected" class="badge badge-good">FreeSWITCH connected</span>
    <span v-else class="badge badge-bad">FreeSWITCH not connected</span>
  </div>
  <p v-if="problem" class="live-problem" role="alert">{{ problem }}</p>

  <div class="profiles-grid">
    <div 
      v-for="profile in profiles" 
      :key="profile.id" 
      class="profile-card"
      :class="{ selected: selectedProfile?.id === profile.id, running: profile.liveStatus === 'RUNNING' }"
      @click="selectProfile(profile)"
    >
      <div class="profile-header">
        <div class="profile-info">
          <h4>{{ profile.profile_name }}</h4>
          <div class="profile-meta">
            <span class="ip-badge" :title="`Configured as ${getProfileSetting(profile, 'sip-ip') || 'default'}`">{{ profile.boundIp || getProfileSetting(profile, 'sip-ip') || '0.0.0.0' }}</span>
            <span class="port-badge">:{{ profile.boundPort || getProfileSetting(profile, 'sip-port') || '5060' }}</span>
          </div>
        </div>
        <div class="profile-status">
          <StatusBadge :status="profile.liveStatus" :type="profile.liveStatus === 'RUNNING' ? 'success' : 'neutral'" />
        </div>
      </div>

      <div class="profile-stats">
        <div class="stat">
          <span class="stat-value">{{ profile.registrations ?? '–' }}</span>
          <span class="stat-label">Registrations</span>
        </div>
        <div class="stat">
          <span class="stat-value">{{ profile.trunks ?? '–' }}</span>
          <span class="stat-label">Trunks</span>
        </div>
        <div class="stat">
          <span class="stat-value">{{ profile.calls ?? '–' }}</span>
          <span class="stat-label">Active calls</span>
        </div>
      </div>

      <div class="profile-actions">
        <button class="btn-sm" @click.stop="restartProfile(profile)">
          <RefreshCwIcon class="btn-icon-sm" /> Restart
        </button>
        <button v-if="profile.liveStatus === 'RUNNING'" class="btn-sm btn-danger-outline" @click.stop="stopProfile(profile)">
          <StopCircleIcon class="btn-icon-sm" /> Stop
        </button>
        <button v-else class="btn-sm" @click.stop="startProfile(profile)">
          <PlayCircleIcon class="btn-icon-sm" /> Start
        </button>
        <button class="btn-sm" @click.stop="$router.push(`/system/sip-profiles/${profile.id}`)">
          <EditIcon class="btn-icon-sm" /> Edit
        </button>
      </div>
    </div>
  </div>

  <!-- Registrations Panel -->
  <div v-if="selectedProfile" class="registrations-panel">
    <div class="panel-header">
      <h3>Signed in on {{ selectedProfile.profile_name }}</h3>
      <button class="btn-link" @click="loadRegistrations(selectedProfile)">
        <RefreshCwIcon class="btn-icon-sm" /> Refresh
      </button>
    </div>
    
    <div v-if="loadingRegistrations" class="loading-state">Loading registrations...</div>
    <div v-else-if="registrations.length === 0" class="empty-state">
      <p>No active registrations for this profile.</p>
    </div>
    <pre v-else class="registrations-output">{{ registrations }}</pre>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, inject } from 'vue'
import { 
  RefreshCw as RefreshCwIcon, Server as ServerIcon, X as XIcon,
  Edit as EditIcon, StopCircle as StopCircleIcon, PlayCircle as PlayCircleIcon
} from 'lucide-vue-next'
import { systemAPI } from '@/services/api'
import StatusBadge from '@/components/common/StatusBadge.vue'
import ServerPicker from '@/components/system/ServerPicker.vue'
import { useServerChoice } from '@/composables/useServerChoice'

const toast = inject('toast')
const profiles = ref([])
const selectedProfile = ref(null)
const registrations = ref('')
const eslConnected = ref(false)
const refreshing = ref(false)
const reloadingXML = ref(false)
const syncing = ref(false)
const loadingRegistrations = ref(false)
const showOutputModal = ref(false)
const commandOutput = ref('')

function showCommandOutput(output) {
  commandOutput.value = output
  showOutputModal.value = true
}

const problem = ref('') // why there is no live state
const { servers, server } = useServerChoice(() => {
  selectedProfile.value = null
  profiles.value = []
  return refreshAll()
})
const on = () => (server.value ? ` on ${server.value}` : '')

async function refreshAll() {
  const of = server.value
  refreshing.value = true
  try {
    // Load profiles from DB
    const response = await systemAPI.listSIPProfiles()
    if (of !== server.value) return // another was chosen meanwhile
    profiles.value = response.data || []

    // Load live status from FreeSWITCH
    try {
      const statusResp = await systemAPI.getSofiaStatus(of || undefined)
      if (of !== server.value) return
      eslConnected.value = true
      problem.value = ''
      parseSofiaStatus(statusResp.data || '', statusResp._meta?.profiles || {})
    } catch (error) {
      if (of !== server.value) return
      eslConnected.value = false
      problem.value = of ? error.message : ''
    }
  } catch (error) {
    toast?.error('Failed to load profiles', error.message)
  } finally {
    if (of === server.value) refreshing.value = false
  }
}

// "sofia status" prints one row per profile, alias and gateway:
//   Name <tab> Type <tab> Data <tab> State
// Match on the Name and Type columns: a substring match picks up alias rows
// ("all  alias  internal  ALIASED") and gateway rows ("internal::gw1").
function parseSofiaStatus(statusText, counts) {
  const rows = new Map()
  for (const line of String(statusText).split('\n')) {
    const cols = line.split('\t').map(c => c.trim())
    if (cols.length >= 4 && cols[1] === 'profile') rows.set(cols[0], cols)
  }
  profiles.value.forEach(p => {
    const row = rows.get(p.profile_name)
    // not listed = not loaded in FreeSWITCH
    p.liveStatus = row ? (row[3].startsWith('RUNNING') ? 'RUNNING' : row[3].split(' ')[0]) : 'STOPPED'
    const { registrations, trunks, calls } = counts[p.profile_name] || {} // none unless it's running
    Object.assign(p, { registrations, trunks, calls })
    // the address FreeSWITCH actually bound, e.g. sip:mod_sofia@10.0.0.5:5060
    const bound = row?.[2].match(/@([^:]+):(\d+)/)
    p.boundIp = bound?.[1] || ''
    p.boundPort = bound?.[2] || ''
  })
}

function getProfileSetting(profile, name) {
  const setting = profile.settings?.find(s => s.setting_name === name)
  return setting?.setting_value
}

async function selectProfile(profile) {
  selectedProfile.value = profile
  await loadRegistrations(profile)
}

async function loadRegistrations(profile) {
  const of = server.value
  const current = () => of === server.value && profile.id === selectedProfile.value?.id
  loadingRegistrations.value = true
  try {
    const resp = await systemAPI.getSofiaProfileRegistrations(profile.profile_name, of || undefined)
    if (current()) registrations.value = resp.data || 'No registrations found'
  } catch (error) {
    if (current()) registrations.value = 'Failed to load registrations: ' + error.message
  } finally {
    if (current()) loadingRegistrations.value = false
  }
}

async function restartProfile(profile) {
  const of = server.value
  if (!(await askFirst(`Restart profile ${profile.profile_name}${on()}? Its active calls and registrations will be dropped.`, 'Restart'))) return
  toast?.info(`Restarting ${profile.profile_name}${on()}…`)
  try {
    const response = await systemAPI.restartSofiaProfile(profile.profile_name, of || undefined)
    showCommandOutput(response.data)
    toast?.success(`Profile ${profile.profile_name} restarted and running`)
  } catch (error) {
    toast?.error(`Profile ${profile.profile_name} did not restart`, error.message)
  }
  await refreshAll()
}

async function startProfile(profile) {
  const of = server.value
  try {
    const response = await systemAPI.startSofiaProfile(profile.profile_name, of || undefined)
    showCommandOutput(response.data)
    toast?.success(`Profile ${profile.profile_name} start command sent — refreshing in 3s...`)
    // Delay refresh to let FreeSWITCH finish starting the profile
    await new Promise(r => setTimeout(r, 3000))
    await refreshAll()
  } catch (error) {
    toast?.error('Failed to start profile', error.message)
  }
}

async function stopProfile(profile) {
  const of = server.value
  if (!(await askFirst(`Stop profile ${profile.profile_name}${on()}? Active calls may be dropped.`, 'Stop'))) return
  try {
    const response = await systemAPI.stopSofiaProfile(profile.profile_name, of || undefined)
    showCommandOutput(response.data)
    toast?.success(`Profile ${profile.profile_name} stop command sent — refreshing in 3s...`)
    // Delay refresh to let FreeSWITCH finish stopping the profile
    await new Promise(r => setTimeout(r, 3000))
    await refreshAll()
  } catch (error) {
    toast?.error('Failed to stop profile', error.message)
  }
}

async function reloadXML() {
  reloadingXML.value = true
  try {
    const response = await systemAPI.reloadSofiaXML(server.value || undefined)
    // reloadSofiaXML returns just a message usually, but let's check if it returns data
    if (response.data) {
        showCommandOutput(response.data)
    } else {
        toast?.success('XML configuration reloaded')
    }
  } catch (error) {
    toast?.error('Failed to reload XML', error.message)
  } finally {
    reloadingXML.value = false
  }
}

// Writes the saved profiles to the files FreeSWITCH reads, adding a missing
// internal or external profile first.
async function writeFiles() {
  syncing.value = true
  try {
    const response = await systemAPI.syncSIPProfiles(server.value || undefined)
    toast?.success(response.data?.message || 'Profile files written')
    await refreshAll()
  } catch (error) {
    toast?.error("Couldn't write the profile files", error.message)
  } finally {
    syncing.value = false
  }
}

</script>

<style scoped>
.section-header { display: flex; align-items: center; gap: 12px; margin-bottom: 16px; }
.live-problem { margin: 0 0 16px; color: var(--color-danger, #b42318); }
.section-header h3 { font-size: 14px; font-weight: 600; margin: 0; }


.profiles-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); gap: 16px; margin-bottom: 24px; }

.profile-card { background: white; border: 1px solid var(--border-color); border-radius: 12px; padding: 16px; cursor: pointer; transition: var(--transition-colors); }
.profile-card:hover { border-color: var(--primary-color); }
.profile-card.selected { border-color: var(--primary-color); box-shadow: 0 0 0 3px var(--primary-light); }

.profile-header { display: flex; align-items: center; gap: 12px; margin-bottom: 12px; }

.profile-info { flex: 1; }
.profile-info h4 { font-size: 14px; font-weight: 600; margin: 0; }
.profile-meta { display: flex; gap: 4px; margin-top: 4px; }
.ip-badge, .port-badge { font-size: var(--text-xs); font-family: monospace; background: var(--bg-secondary); padding: 2px 6px; border-radius: 4px; }

.profile-status { display: flex; align-items: center; gap: 6px; }

.profile-stats { display: flex; gap: 16px; padding: 12px 0; border-top: 1px solid var(--border-color); border-bottom: 1px solid var(--border-color); margin-bottom: 12px; }
.stat { display: flex; flex-direction: column; flex: 1; }
.stat .stat-value { font-size: 18px; line-height: 24px; }

.profile-actions { display: flex; gap: 8px; }

.registrations-panel { background: white; border: 1px solid var(--border-color); border-radius: 12px; padding: 16px; }
.panel-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 12px; }
.panel-header h3 { font-size: 14px; font-weight: 600; margin: 0; }
.registrations-output { background: #1e1e1e; color: #d4d4d4; padding: 16px; border-radius: 8px; font-size: 12px; font-family: monospace; overflow-x: auto; white-space: pre-wrap; max-height: 400px; }
.loading-state, .empty-state { padding: 40px; text-align: center; color: var(--text-muted); }

/* Buttons */
.spinning { animation: spin 1s linear infinite; }
@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }

/* Modal */
.modal-card { width: 100%; max-width: 560px; display: flex; flex-direction: column; }

/* Modal Tabs */

/* Settings Table */

.command-output {
  background: #1e1e1e;
  color: #d4d4d4;
  padding: 16px;
  border-radius: 8px;
  font-size: 13px;
  font-family: monospace;
  overflow-x: auto;
  white-space: pre-wrap;
  max-height: 500px;
}

/* Toggle Switch */

/* Delete button in table */

/* Domains */

label { font-size: 13px; font-weight: 500; color: var(--text-primary); }
.icon-sm { width: 16px; height: 16px; }
</style>
