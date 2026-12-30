<template>
  <div class="softphone-container">
    <!-- Device Binding Bar -->
    <div class="device-bar">
      <div class="device-selector">
        <span class="selector-label" id="sp-device">Active Device:</span>
        <button type="button" class="device-dropdown" aria-describedby="sp-device" :aria-expanded="showDeviceMenu" @click="showDeviceMenu = !showDeviceMenu" @keydown.esc="showDeviceMenu = false">
          <span class="current-device">
            <component :is="getDeviceIcon(boundDevice)" class="device-icon" />
            <span class="device-name">{{ boundDevice?.name || 'Select Device' }}</span>
            <span class="device-status" :class="boundDevice?.status">{{ boundDevice?.status }}</span>
          </span>
          <ChevronDownIcon class="chevron" />
        </button>
        
        <!-- Device Menu -->
        <div class="device-menu" v-if="showDeviceMenu" @keydown.esc="showDeviceMenu = false">
          <div class="menu-header">Your Devices</div>
          <button
            type="button"
            class="device-option" 
            v-for="device in userDevices" 
            :key="device.id"
            :class="{ active: boundDevice?.id === device.id, disabled: device.status === 'offline' }"
            :aria-pressed="boundDevice?.id === device.id"
            :disabled="device.status === 'offline'"
            @click="bindDevice(device)"
          >
            <component :is="getDeviceIcon(device)" class="option-icon" />
            <span class="option-info">
              <span class="option-name">{{ device.name }}</span>
              <span class="option-meta">{{ device.meta }}</span>
            </span>
            <span class="option-status" :class="device.status"></span>
          </button>
        </div>
      </div>

      <!-- Active Call on Device Indicator -->
      <div class="active-call-indicator" v-if="deviceHasActiveCall">
        <div class="pulse-ring"></div>
        <PhoneCallIcon class="call-icon" />
        <span>Call on {{ boundDevice?.name }}</span>
        <button class="btn-take-control" @click="takeCallControl">Take Control</button>
      </div>
    </div>

    <div class="dialer-main">
      <!-- Dialer Panel -->
      <div class="dialer-panel">
        <!-- Connection Status -->
        <div class="connection-status" :class="sipState">
          <div class="status-dot"></div>
          <span>{{ sipStateLabel }}</span>
        </div>

        <!-- Call Display -->
        <div class="display">
          <div class="call-info" v-if="callState !== 'idle'">
            <span class="call-direction" :class="callDirection">{{ callDirection === 'inbound' ? 'Incoming' : 'Outgoing' }}</span>
            <span class="remote-name" v-if="remoteName">{{ remoteName }}</span>
            <span class="remote-number">{{ remoteNumber || number }}</span>
            <span class="call-status">{{ callStatusText }}</span>
            <span class="call-timer" :class="{ recording: isRecording }" v-if="onCall">{{ formattedDuration }}</span>
          </div>
          <input 
            v-else
            type="text" 
            inputmode="tel"
            aria-label="Number or extension to call"
            v-model="number" 
            class="number-display" 
            placeholder="Number or extension"
            @keyup.enter="makeCall"
          >
          <div v-if="callState === 'idle' && dialled" class="dialled"><span>{{ dialled.name }}</span><ColleagueStatus :ext="dialled.ext" /></div>
        </div>
        
        <!-- Keypad: for dialling, and on a call only when asked for (so the
             end-call button stays in view) -->
        <div class="keypad" v-if="callState === 'idle' || (onCall && showKeypad)">
          <div class="key-row" v-for="row in keys" :key="row.join()">
            <button class="key-btn" v-for="key in row" :key="key.digit" @click="pressKey(key.digit)">
              <span class="digit">{{ key.digit }}</span>
              <span class="letters" v-if="key.letters">{{ key.letters }}</span>
            </button>
          </div>
        </div>

        <!-- Attended transfer: the caller waits while you speak to someone -->
        <div class="consult" v-if="consult.state" role="status">
          <span class="consult-who">{{ consultText }}</span>
          <span class="consult-note">{{ remoteName || remoteNumber }} is on hold</span>
          <div class="consult-actions">
            <button class="btn-secondary" @click="cancelConsult" :disabled="consult.state === 'joining'">Back to caller</button>
            <button class="btn-primary" @click="completeConsult" :disabled="consult.state !== 'talking'">Complete transfer</button>
          </div>
        </div>

        <!-- In-Call Controls -->
        <div class="call-controls" v-if="onCall">
          <button class="control-btn" :class="{ active: isMuted }" @click="toggleMute" title="Mute">
            <MicOffIcon v-if="isMuted" class="control-icon" />
            <MicIcon v-else class="control-icon" />
            <span>{{ isMuted ? 'Unmute' : 'Mute' }}</span>
          </button>
          <button class="control-btn" :class="{ active: isOnHold }" @click="toggleHold" title="Hold" :disabled="!!consult.state">
            <PauseIcon class="control-icon" />
            <span>{{ isOnHold ? 'Resume' : 'Hold' }}</span>
          </button>
          <button class="control-btn" @click="openTransfer" title="Transfer" :disabled="!!consult.state">
            <ArrowRightLeftIcon class="control-icon" />
            <span>Transfer</span>
          </button>
          <button class="control-btn" :class="{ active: showKeypad }" @click="showKeypad = !showKeypad" title="Keypad" :aria-pressed="showKeypad">
            <GridIcon class="control-icon" />
            <span>Keypad</span>
          </button>
          <button v-if="isModuleEnabled('recording') && onSoftphone" class="control-btn" :class="{ recording: isRecording }" @click="toggleRecording"
                  :disabled="recordingBusy" :aria-pressed="isRecording" :title="isRecording ? 'Stop recording' : 'Record this call'">
            <CircleStopIcon v-if="isRecording" class="control-icon" />
            <DiscIcon v-else class="control-icon" />
            <span>{{ isRecording ? 'Stop rec' : 'Record' }}</span>
          </button>
        </div>

        <!-- Main Action Button -->
        <div class="actions">
          <button 
            v-if="callState === 'idle'"
            class="call-btn dial"
            title="Call"
            aria-label="Call"
            @click="makeCall"
            :disabled="!number || !canMakeCalls"
          >
            <PhoneIcon class="icon-lg" />
          </button>
          <template v-else-if="callState === 'ringing' && callDirection === 'inbound'">
            <button class="call-btn hangup" @click="declineCall" title="Decline" aria-label="Decline">
              <PhoneOffIcon class="icon-lg" />
            </button>
            <button class="call-btn answer" @click="answerCall" title="Answer" aria-label="Answer">
              <PhoneIcon class="icon-lg" />
            </button>
          </template>
          <button 
            v-else
            class="call-btn hangup"
            title="End call"
            aria-label="End call"
            @click="hangupCall"
          >
            <PhoneOffIcon class="icon-lg" />
          </button>
        </div>

        <!-- Bound Device Info -->
        <div class="bound-device-info" v-if="boundDevice && boundDevice.type !== 'softphone'">
          <InfoIcon class="info-icon" />
          <span>Calls will ring on <strong>{{ boundDevice.name }}</strong></span>
        </div>
      </div>

      <!-- Recent Calls -->
      <div class="recent-calls">
        <div class="recent-header">
          <div class="side-tabs">
            <button type="button" :aria-pressed="side === 'recent'" @click="side = 'recent'">Recent</button>
            <button type="button" :aria-pressed="side === 'colleagues'" @click="side = 'colleagues'">Colleagues</button>
          </div>
          <button class="btn-link" @click="$router.push(side === 'recent' ? '/history' : '/contacts')">View All</button>
        </div>

        <template v-if="side === 'colleagues'">
          <input v-if="people.length > 6" v-model="find" type="search" class="find" placeholder="Search colleagues" aria-label="Search colleagues">
          <p v-if="!shownPeople.length" class="no-calls">{{ find ? `No one matches "${find}".` : 'No one is in the company directory yet.' }}</p>
          <div class="call-list people">
            <div class="call-item" v-for="p in shownPeople" :key="p.ext" @click="number = p.ext">
              <div class="call-details">
                <span class="caller">{{ p.name }}</span>
                <span class="meta">Ext. {{ p.ext }}</span>
                <ColleagueStatus :ext="p.ext" />
              </div>
              <button :aria-label="`Call ${p.name}`" class="call-back-btn" @click.stop="dialNumber(p.ext)">
                <PhoneIcon class="icon-xs" />
              </button>
            </div>
          </div>
        </template>

        <p v-if="side === 'recent' && !recentCalls.length" class="no-calls">No calls yet.</p>
        <div v-if="side === 'recent'" class="call-list">
          <div class="call-item" v-for="call in recentCalls" :key="call.id" @click="dialRecent(call)">
            <div class="call-icon" :class="call.type">
              <PhoneMissedIcon v-if="call.type === 'missed'" class="icon-sm" />
              <PhoneOutgoingIcon v-else-if="call.type === 'outgoing'" class="icon-sm" />
              <PhoneIncomingIcon v-else class="icon-sm" />
            </div>
            <div class="call-details">
              <span class="caller">{{ call.name || call.number }}</span>
              <span class="meta">{{ call.duration ? call.duration + ' - ' : '' }}{{ call.time }}</span>
            </div>
            <button :aria-label="`Call ${call.name || call.number}`" class="call-back-btn" @click.stop="dialNumber(call.number)">
              <PhoneIcon class="icon-xs" />
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- Transfer Modal -->
    <div v-if="showTransferModal" class="modal-overlay" @click.self="showTransferModal = false">
      <div class="modal-card small">
        <div class="modal-header">
          <h3>Transfer Call</h3>
          <button aria-label="Close" class="btn-icon" @click="showTransferModal = false"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <!-- A desk phone makes attended transfers with its own keys -->
          <template v-if="onSoftphone">
            <div class="transfer-tabs">
              <button :class="{ active: transferType === 'blind' }" :aria-pressed="transferType === 'blind'" @click="transferType = 'blind'">Blind Transfer</button>
              <button :class="{ active: transferType === 'attended' }" :aria-pressed="transferType === 'attended'" @click="transferType = 'attended'">Attended</button>
            </div>
            <p class="transfer-help">{{ transferType === 'attended' ? 'Speak to them first. The caller waits on hold until you complete the transfer.' : 'Send the caller straight there.' }}</p>
          </template>
          <div class="form-group">
            <label for="sp-transfer">Transfer To</label>
            <input id="sp-transfer" v-model="transferTarget" class="input-field" placeholder="Extension or number">
          </div>
          <div class="quick-transfer">
            <span class="quick-label">Quick:</span>
            <button class="quick-btn" v-for="qt in quickTransferTargets" :key="qt.ext" @click="transferTarget = qt.ext">{{ qt.name }} <ColleagueStatus :ext="qt.ext" /></button>
            <button class="quick-btn" @click="transferTarget = '*98'">Voicemail</button>
          </div>
        </div>
        <div class="modal-actions">
          <button class="btn-secondary" @click="showTransferModal = false">Cancel</button>
          <button class="btn-primary" @click="executeTransfer" :disabled="!transferTarget || transferBusy">{{ transferType === 'attended' && onSoftphone ? 'Call them first' : 'Transfer' }}</button>
        </div>
      </div>
    </div>

    <!-- Device Menu Backdrop -->
    <div class="menu-backdrop" v-if="showDeviceMenu" @click="showDeviceMenu = false"></div>

    <!-- Hidden audio element for WebRTC remote media -->
    <audio ref="remoteAudioRef" autoplay style="display: none;"></audio>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, watch, inject, nextTick } from 'vue'
import { 
  Phone as PhoneIcon, PhoneOff as PhoneOffIcon, PhoneCall as PhoneCallIcon,
  PhoneMissed as PhoneMissedIcon, PhoneOutgoing as PhoneOutgoingIcon, PhoneIncoming as PhoneIncomingIcon,
  Mic as MicIcon, MicOff as MicOffIcon, Pause as PauseIcon,
  ArrowRightLeft as ArrowRightLeftIcon, Grid3x3 as GridIcon,
  ChevronDown as ChevronDownIcon, Monitor as MonitorIcon, Smartphone as SmartphoneIcon,
  Headphones as HeadphonesIcon, X as XIcon, Info as InfoIcon,
  Disc as DiscIcon, CircleStop as CircleStopIcon
} from 'lucide-vue-next'
import { extensionPortalAPI, devicesAPI, liveAPI } from '../../services/api'
import { useSipService, SipState, CallState, AudioMode } from '../../services/sipService'
import ColleagueStatus from '@/components/portal/ColleagueStatus.vue'
import { watchColleagues } from '@/services/myStatus'
import { useAuth } from '@/services/auth'
import { useModules } from '@/services/modules'
import { useRoute, useRouter } from 'vue-router'

const toast = inject('toast')

// Initialize SIP service composable
const sip = useSipService()

// Template ref for the audio element
const remoteAudioRef = ref(null)

// ============================================
// DEVICE BINDING
// ============================================

const showDeviceMenu = ref(false)
const deviceHasActiveCall = ref(false)

// Colleagues in the company directory, and how they are now
const people = ref([])
const side = ref('recent')
const find = ref('')
const shownPeople = computed(() => {
  const q = find.value.trim().toLowerCase()
  return people.value.filter((p) => !q || p.name.toLowerCase().includes(q) || p.ext.includes(q))
})
const dialled = computed(() => people.value.find((p) => p.ext === number.value.trim()))
const quickTransferTargets = computed(() => people.value.slice(0, 5))
watchColleagues()

const userDevices = ref([])

const deviceIconMap = {
  softphone: HeadphonesIcon,
  desk_phone: MonitorIcon,
  mobile: SmartphoneIcon
}

const getDeviceIcon = (device) => {
  if (!device) return MonitorIcon
  return deviceIconMap[device.type] || device.icon || MonitorIcon
}

// Computed: map sip.state.boundDevice to local ref for template compatibility
const boundDevice = computed(() => sip.state.boundDevice)

const fetchDevices = async () => {
  try {
    const res = await extensionPortalAPI.getDevices()
    const data = res.data?.data || res.data || []
    userDevices.value = [
      { id: 'softphone', type: 'softphone', name: 'Browser Softphone', meta: 'WebRTC', status: 'online', icon: HeadphonesIcon },
      ...data.map(d => ({
        id: d.id || d.mac,
        type: d.device_type || 'desk_phone',
        name: d.name || d.model || 'Phone',
        meta: d.mac ? `MAC: ${d.mac}` : d.description || '',
        status: d.status === 'Registered' ? 'online' : 'offline',
        icon: deviceIconMap[d.device_type] || MonitorIcon
      }))
    ]
  } catch (err) {
    userDevices.value = [
      { id: 'softphone', type: 'softphone', name: 'Browser Softphone', meta: 'WebRTC', status: 'online', icon: HeadphonesIcon }
    ]
  }
}

const bindDevice = (device) => {
  if (device.status === 'offline') return
  sip.bindToDevice(device)
  showDeviceMenu.value = false
}

const takeCallControl = () => {
  toast?.info('Call control transfer requires active SIP.js session')
}

// ============================================
// SIP STATE (mapped from composable)
// ============================================

const sipState = computed(() => sip.state.connectionState)
const sipStateLabel = computed(() => {
  const labels = {
    [SipState.DISCONNECTED]: 'Disconnected',
    [SipState.CONNECTING]: 'Connecting...',
    [SipState.CONNECTED]: 'Connected',
    [SipState.REGISTERED]: 'Ready',
    [SipState.FAILED]: 'Failed'
  }
  return labels[sip.state.connectionState] || 'Unknown'
})

const canMakeCalls = computed(() => sip.canCall.value)

// ============================================
// CALL STATE (mapped from composable)
// ============================================

const number = ref('')
const callState = computed(() => sip.state.callState)
// Connected, or on hold: the in-call controls (Resume among them) stay.
const onCall = computed(() => callState.value === CallState.ESTABLISHED || callState.value === CallState.HOLDING)
const callDirection = computed(() => sip.currentCall.direction)
const remoteNumber = computed(() => sip.currentCall.remoteNumber)
const remoteName = computed(() => sip.currentCall.remoteName)
const isMuted = computed(() => sip.currentCall.muted)
const isOnHold = computed(() => sip.currentCall.onHold)
const formattedDuration = computed(() => sip.formattedDuration.value)

// ============================================
// RECORDING STATE
// ============================================

const { isModuleEnabled } = useModules()
const isRecording = ref(false)
const recordingBusy = ref(false)
let recordingCall = '' // the SIP Call-ID being recorded

const toggleRecording = async () => {
  if (recordingBusy.value) return
  recordingBusy.value = true
  const callId = currentCallId()
  try {
    if (isRecording.value) {
      await liveAPI.stopRecording(recordingCall)
      isRecording.value = false
    } else {
      recordingCall = sip.sipCallId()
      await liveAPI.startRecording(recordingCall)
      // The call may have ended while this was on its way.
      isRecording.value = callId === currentCallId()
    }
  } catch (err) {
    // Stopped with the code, or with its call: it isn't running any more.
    if (err.response?.data?.code === 'not_recording') isRecording.value = false
    else toast?.error(err.message || (isRecording.value ? "Couldn't stop recording" : "Couldn't start recording"))
  } finally {
    recordingBusy.value = false
  }
}

const currentCallId = () => (onCall.value ? sip.currentCall.id : null)
watch(currentCallId, () => { isRecording.value = false })

const callStatusText = computed(() => {
  const statusMap = {
    [CallState.IDLE]: '',
    [CallState.DIALING]: 'Dialing...',
    [CallState.RINGING]: sip.currentCall.direction === 'inbound' ? 'Incoming Call' : 'Ringing...',
    [CallState.ESTABLISHED]: sip.currentCall.onHold ? 'On Hold' : 'Connected',
    [CallState.HOLDING]: 'On Hold',
    [CallState.TERMINATED]: 'Call Ended'
  }
  return statusMap[sip.state.callState] || ''
})

// ============================================
// KEYPAD
// ============================================

const keys = [
  [{ digit: '1', letters: '' }, { digit: '2', letters: 'ABC' }, { digit: '3', letters: 'DEF' }],
  [{ digit: '4', letters: 'GHI' }, { digit: '5', letters: 'JKL' }, { digit: '6', letters: 'MNO' }],
  [{ digit: '7', letters: 'PQRS' }, { digit: '8', letters: 'TUV' }, { digit: '9', letters: 'WXYZ' }],
  [{ digit: '*', letters: '' }, { digit: '0', letters: '+' }, { digit: '#', letters: '' }]
]

const showKeypad = ref(false)

const pressKey = (key) => {
  if (onCall.value) {
    sip.sendDtmf(key)
  } else {
    number.value += key
  }
}

// ============================================
// CALL ACTIONS
// ============================================

const makeCall = async () => {
  if (!number.value || sip.state.callState !== CallState.IDLE) return

  if (sip.state.boundDevice?.type !== 'softphone' && sip.state.boundDevice?.id) {
    // Click-to-call via device API — tell the PBX to originate from the hardware phone
    try {
      await devicesAPI.dial(sip.state.boundDevice.id, number.value)
      toast?.success(`Dialing ${number.value} on ${sip.state.boundDevice.name}`)
    } catch (err) {
      toast?.error(err.message || 'Failed to initiate call')
    }
    return
  }

  // Browser softphone call via SIP.js
  const success = await sip.call(number.value)
  if (!success) {
    toast?.error(sip.state.error || 'Failed to start call')
  }
}

const answerCall = async () => {
  const success = await sip.answer()
  if (!success) {
    toast?.error(sip.state.error || "Couldn't answer the call")
  }
}

// A call refused by the far end, or ended because its audio couldn't get
// through, says why.
// The call just ended shows in Recent Calls once its record is in (it's
// posted as the call hangs up).
watch(() => sip.state.callState, (now, before) => {
  if (now === CallState.IDLE && before && before !== CallState.IDLE) {
    setTimeout(fetchRecentCalls, 1500)
  }
})

watch(() => sip.state.callError, (why) => {
  if (!why) return
  toast?.error(why)
  sip.state.callError = null
})

const hangupCall = async () => {
  await sip.hangup()
  showKeypad.value = false
}

const declineCall = async () => {
  await sip.reject()
}

const toggleMute = () => {
  sip.toggleMute()
}

const toggleHold = async () => {
  await sip.toggleHold()
}

// ============================================
// TRANSFER
// ============================================

const showTransferModal = ref(false)
const transferType = ref('blind')
const transferTarget = ref('')
const transferBusy = ref(false)
const onSoftphone = computed(() => !sip.state.boundDevice || sip.state.boundDevice.type === 'softphone')

const openTransfer = () => {
  transferTarget.value = ''
  showTransferModal.value = true
}

// The caller can hang up with the dialog open.
watch(onCall, (on) => { if (!on) showTransferModal.value = false })

const consult = sip.consult
const consultText = computed(() => ({
  calling: `Calling ${consult.number}…`,
  connecting: `Connecting to ${consult.number}…`,
  talking: `Speaking to ${consult.number}`,
  joining: `Transferring to ${consult.number}…`
}[consult.state] || ''))

const startConsult = async () => {
  transferBusy.value = true
  const started = await sip.startConsult(transferTarget.value.trim())
  transferBusy.value = false
  showTransferModal.value = false
  if (!started) toast?.error(sip.state.error || "Couldn't call them")
}

const cancelConsult = () => sip.cancelConsult()

const completeConsult = async () => {
  const to = consult.number
  if (await sip.completeConsult()) {
    toast?.success(`Call transferred to ${to}`)
  } else {
    toast?.error(sip.state.error || 'Transfer failed')
  }
}

const executeTransfer = async () => {
  if (onSoftphone.value && transferType.value === 'attended') return startConsult()
  if (sip.state.boundDevice?.type !== 'softphone' && sip.state.boundDevice?.id) {
    try {
      await devicesAPI.transfer(sip.state.boundDevice.id, transferTarget.value, 'blind')
      toast?.success(`Call transferred to ${transferTarget.value}`)
      showTransferModal.value = false
      hangupCall()
    } catch (err) {
      toast?.error(err.message || 'Transfer failed')
    }
    return
  }

  // SIP.js blind transfer
  const success = await sip.transfer(transferTarget.value)
  if (success) {
    toast?.success(`Call transferred to ${transferTarget.value}`)
    showTransferModal.value = false
  } else {
    toast?.error(sip.state.error || 'Transfer failed')
  }
}

// ============================================
// RECENT CALLS
// ============================================

const recentCalls = ref([])

const fetchRecentCalls = async () => {
  try {
    const res = await extensionPortalAPI.getCallHistory({ limit: 10 })
    const data = res.data?.data || res.data || []
    // Show the other party. A call this extension made has its number as
    // the caller (internal calls are "local", so direction can't say).
    const me = useAuth().state.user?.extension
    recentCalls.value = data.slice(0, 10).map(c => {
      const made = c.direction === 'outbound' || (me && c.caller_id_number === me)
      const secs = c.billable_sec || 0
      return {
        id: c.id,
        number: (made ? c.destination_number : c.caller_id_number) || '',
        name: made ? null : (c.caller_id_name && c.caller_id_name !== c.caller_id_number ? c.caller_id_name : null),
        type: made ? 'outgoing' : (!c.answer_time ? 'missed' : 'incoming'),
        duration: secs ? `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, '0')}` : null,
        time: c.start_time ? formatTimeAgo(new Date(c.start_time)) : ''
      }
    })
  } catch (err) {
    console.error('Failed to load recent calls:', err)
    recentCalls.value = []
  }
}

const formatTimeAgo = (date) => {
  const diffMin = Math.round((Date.now() - date) / 60000)
  if (diffMin < 1) return 'Just now'
  if (diffMin < 60) return `${diffMin}m ago`
  if (diffMin < 1440) return `${Math.round(diffMin / 60)}h ago`
  if (diffMin < 2880) return 'Yesterday'
  return date.toLocaleDateString()
}

const dialRecent = (call) => {
  number.value = call.number
}

const dialNumber = (num) => {
  number.value = num
  makeCall()
}

// ============================================
// LIFECYCLE
// ============================================

const route = useRoute()
const router = useRouter()

onMounted(async () => {
  // "Call" from a contact or the history opens the dialer with the number.
  if (typeof route.query.dial === 'string' && route.query.dial) {
    number.value = route.query.dial.replace(/[^0-9+*#]/g, '')
    router.replace({ query: { ...route.query, dial: undefined } })
  }
  await fetchDevices()

  // Default to softphone device
  const softphone = userDevices.value.find(d => d.type === 'softphone')
  if (softphone) {
    sip.bindToDevice(softphone)
  }

  // Wire the audio element after DOM is ready
  await nextTick()
  if (remoteAudioRef.value) {
    sip.setRemoteAudioElement(remoteAudioRef.value)
  }

  // Get auth token from localStorage for SIP provisioning
  const token = localStorage.getItem('token') || ''
  const profile = JSON.parse(localStorage.getItem('user_profile') || '{}')
  // Extension login already provisioned a web client for this extension and
  // returned its SIP credentials; admins have none and provision on connect.
  const sipCreds = JSON.parse(localStorage.getItem('sipCredentials') || 'null')

  // Initialize SIP service
  await sip.initialize({
    extension: sipCreds?.sip_user,
    password: sipCreds?.sip_password,
    // The extension's own tenant domain, which it registers under.
    domain: sipCreds?.sip_domain,
    authToken: token,
    userId: profile.user_id || profile.id,
    extensionId: profile.extension_id,
    displayName: profile.display_name || profile.name || profile.extension || ''
  })

  // Connect to FreeSWITCH via WebSocket
  const connected = await sip.connect()
  if (!connected && sip.state.error) {
    console.warn('[Softphone] SIP connection failed:', sip.state.error)
    // Not showing toast here — the connection status pill in the UI is sufficient
  }

  fetchRecentCalls()

  // Colleagues, for their status and quick transfers
  try {
    const dirRes = await extensionPortalAPI.getDirectory()
    people.value = (dirRes.data?.extensions || []).map(e => ({
      name: e.name,
      ext: e.extension
    }))
  } catch { /* optional */ }
})

onUnmounted(() => {
  sip.disconnect()
})
</script>

<style scoped>
.softphone-container { display: flex; flex-direction: column; height: 100%; }

/* Device Bar */
.device-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 16px;
  background: white;
  border-bottom: 1px solid var(--border-color);
  margin-bottom: 16px;
  border-radius: var(--radius-md);
}

.device-selector { position: relative; max-width: 100%; }
.selector-label { font-size: 11px; color: var(--text-muted); text-transform: uppercase; font-weight: 600; margin-right: 12px; }

.device-dropdown, .device-option { font: inherit; color: inherit; text-align: left; }
.device-option { width: 100%; border: none; background: none; }
.device-dropdown {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  background: var(--bg-app);
  border: 1px solid var(--border-color);
  border-radius: 8px;
  cursor: pointer;
}
.device-dropdown:hover { border-color: var(--primary-color); }

.current-device { display: flex; align-items: center; gap: 8px; }
.device-icon { width: 18px; height: 18px; color: var(--text-muted); }
.device-name { font-size: 13px; font-weight: 600; }
.device-status { font-size: 10px; padding: 2px 6px; border-radius: 4px; text-transform: uppercase; font-weight: 600; }
.device-status.online { background: #dcfce7; color: #16a34a; }
.device-status.offline { background: #fee2e2; color: #dc2626; }
.chevron { width: 16px; height: 16px; color: var(--text-muted); }

.device-menu {
  position: absolute;
  top: 100%;
  left: 0;
  margin-top: 4px;
  width: 280px;
  background: white;
  border: 1px solid var(--border-color);
  border-radius: 10px;
  box-shadow: 0 10px 40px rgba(0,0,0,0.12);
  z-index: 100;
  overflow: hidden;
}

.menu-header { padding: 12px 16px; font-size: 11px; font-weight: 700; color: var(--text-muted); text-transform: uppercase; background: var(--bg-app); }

.device-option {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 16px;
  cursor: pointer;
}
.device-option:hover { background: var(--bg-app); }
.device-option.active { background: var(--primary-light); }
.device-option.disabled { opacity: 0.5; cursor: not-allowed; }

.option-icon { width: 20px; height: 20px; color: var(--text-muted); }
.option-info { flex: 1; display: flex; flex-direction: column; }
.option-name { font-size: 13px; font-weight: 600; }
.option-meta { font-size: 11px; color: var(--text-muted); }
.option-status { width: 8px; height: 8px; border-radius: 50%; }
.option-status.online { background: #22c55e; }
.option-status.offline { background: #d1d5db; }

.menu-backdrop { position: fixed; inset: 0; z-index: 99; }

/* Active Call Indicator */
.active-call-indicator {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 16px;
  background: #dcfce7;
  border: 1px solid #22c55e;
  border-radius: 8px;
  font-size: 13px;
  font-weight: 500;
  color: #16a34a;
}
.call-icon { width: 16px; height: 16px; }
.pulse-ring { width: 8px; height: 8px; background: #22c55e; border-radius: 50%; animation: pulse 1.5s infinite; }
.btn-take-control {
  margin-left: auto;
  padding: 4px 12px;
  background: #22c55e;
  color: white;
  border: none;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

/* Dialer Main */
.dialer-main { display: flex; gap: 24px; flex: 1; max-width: 900px; margin: 0 auto; width: 100%; }

/* Dialer Panel */
.dialer-panel {
  background: white;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  padding: 24px;
  width: 340px;
  display: flex;
  flex-direction: column;
  align-items: center;
}

.connection-status {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  font-weight: 600;
  margin-bottom: 16px;
  padding: 4px 12px;
  border-radius: 20px;
  background: var(--bg-app);
  color: var(--text-muted);
}
.connection-status.registered { background: #dcfce7; color: #16a34a; }
.connection-status.connecting { background: #fef3c7; color: #b45309; }
.status-dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; }

.display { width: 100%; text-align: center; margin-bottom: 20px; min-height: 80px; }

.call-info { display: flex; flex-direction: column; align-items: center; gap: 4px; }
.call-direction { font-size: 10px; text-transform: uppercase; font-weight: 700; padding: 2px 8px; border-radius: 4px; }
.call-direction.inbound { background: #dcfce7; color: #16a34a; }
.call-direction.outbound { background: #dbeafe; color: #2563eb; }
.remote-name { font-size: 18px; font-weight: 700; color: var(--text-primary); }
.remote-number { font-size: 14px; color: var(--text-muted); font-family: monospace; }
.call-status { font-size: 12px; color: var(--text-muted); margin-top: 4px; }
.call-timer { font-size: 24px; font-weight: 700; color: var(--primary-color); font-family: monospace; margin-top: 8px; }
.call-timer.recording { color: #ef4444; position: relative; padding-left: 18px; }
.call-timer.recording::before { content: ''; position: absolute; left: 0; top: 50%; transform: translateY(-50%); width: 10px; height: 10px; background: #ef4444; border-radius: 50%; animation: pulse 1s infinite; }

.number-display {
  width: 100%;
  border: none;
  font-size: 24px;
  font-weight: 600;
  text-align: center;
  outline: none;
  font-family: monospace;
}

.number-display:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 2px; border-radius: var(--radius-sm); }
.number-display::placeholder { font-size: 16px; font-family: inherit; }
.no-calls { font-size: 13px; color: var(--text-muted); margin: 0; }

/* Keypad */
.keypad { display: flex; flex-direction: column; gap: 12px; margin-bottom: 24px; }
.key-row { display: flex; gap: 16px; }

.key-btn {
  width: 64px;
  height: 64px;
  border-radius: 50%;
  border: 1px solid var(--border-color);
  background: white;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: all 0.15s ease;
}
.key-btn:hover { background: var(--bg-app); border-color: var(--primary-color); transform: scale(1.05); }
.key-btn:active { transform: scale(0.95); }

.digit { font-size: 24px; font-weight: 500; color: var(--text-primary); line-height: 1; }
.letters { font-size: 9px; color: var(--text-muted); letter-spacing: 1px; margin-top: 2px; }

/* Call Controls */
.call-controls { display: flex; gap: 8px; margin-bottom: 20px; flex-wrap: wrap; justify-content: center; }

.control-btn {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  padding: 10px 14px;
  background: var(--bg-app);
  border: 1px solid var(--border-color);
  border-radius: 8px;
  cursor: pointer;
  font-size: 10px;
  font-weight: 600;
  color: var(--text-main);
}
.control-btn:hover { border-color: var(--primary-color); color: var(--primary-color); }
.control-btn.recording { border-color: #ef4444; color: #b91c1c; }
.control-btn.active { background: var(--primary-light); border-color: var(--primary-color); color: var(--primary-color); }
.control-icon { width: 18px; height: 18px; }

/* Action Buttons */
.actions { margin-bottom: 16px; display: flex; justify-content: center; gap: 32px; }

.call-btn {
  width: 64px;
  height: 64px;
  border-radius: 50%;
  border: none;
  color: white;
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  box-shadow: 0 4px 12px rgba(0,0,0,0.15);
  transition: all 0.15s ease;
}
.call-btn:hover { transform: scale(1.08); }
.call-btn:active { transform: scale(0.95); }
.call-btn:disabled { opacity: 0.5; cursor: not-allowed; transform: none; }

.call-btn.dial { background: linear-gradient(135deg, #22c55e, #16a34a); }
.call-btn.answer { background: linear-gradient(135deg, #22c55e, #16a34a); animation: pulse-ring 1.5s infinite; }
.call-btn.hangup { background: linear-gradient(135deg, #ef4444, #dc2626); }

@keyframes pulse-ring {
  0% { box-shadow: 0 0 0 0 rgba(34, 197, 94, 0.5); }
  70% { box-shadow: 0 0 0 15px rgba(34, 197, 94, 0); }
  100% { box-shadow: 0 0 0 0 rgba(34, 197, 94, 0); }
}

.bound-device-info {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  color: var(--text-muted);
  padding: 8px 12px;
  background: var(--bg-app);
  border-radius: 6px;
}
.info-icon { width: 14px; height: 14px; }

/* Recent Calls */
.recent-calls {
  flex: 1;
  background: white;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  padding: 20px;
}

.recent-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; }

.side-tabs { display: flex; gap: 16px; }
.side-tabs button { padding: 0 0 4px; background: none; border: none; border-bottom: 2px solid transparent; font: inherit; font-size: 15px; font-weight: 600; color: var(--text-muted); cursor: pointer; }
.side-tabs button[aria-pressed="true"] { color: var(--text-primary); border-bottom-color: var(--primary-color); }
.find { width: 100%; margin-bottom: 12px; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font: inherit; font-size: 13px; }
.people { max-height: 480px; overflow-y: auto; }
.people .call-details { min-width: 0; }
.dialled { display: flex; flex-wrap: wrap; justify-content: center; gap: 2px 10px; margin-top: 4px; font-size: 12px; }

.call-list { display: flex; flex-direction: column; gap: 8px; }

.call-item {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px;
  border-radius: 8px;
  cursor: pointer;
}
.call-item:hover { background: var(--bg-app); }

.call-icon {
  width: 36px;
  height: 36px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
}
.call-icon.missed { background: #fee2e2; color: #ef4444; }
.call-icon.outgoing { background: #dbeafe; color: #2563eb; }
.call-icon.incoming { background: #dcfce7; color: #22c55e; }

.call-details { flex: 1; display: flex; flex-direction: column; }
.caller { font-weight: 600; font-size: 13px; color: var(--text-primary); }
.meta { font-size: 11px; color: var(--text-muted); }

.call-back-btn {
  width: 32px;
  height: 32px;
  border-radius: 50%;
  border: 1px solid var(--border-color);
  background: white;
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  color: var(--text-muted);
  opacity: 0;
  transition: all 0.15s;
}
.call-item:hover .call-back-btn, .call-back-btn:focus-visible { opacity: 1; }
@media (hover: none) { .call-back-btn { opacity: 1; } }
.call-back-btn:hover { background: var(--primary-color); color: white; border-color: var(--primary-color); }

/* Modal */
.modal-overlay { position: fixed; inset: 0; z-index: 100; display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,0.5); }
.modal-card { background: white; border-radius: var(--radius-md); width: 100%; max-width: 400px; }
.modal-card.small { max-width: 360px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { font-size: 16px; font-weight: 700; margin: 0; }
.modal-body { padding: 20px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 12px; padding: 16px 20px; border-top: 1px solid var(--border-color); }

.transfer-tabs { display: flex; gap: 4px; margin-bottom: 16px; background: var(--bg-app); padding: 4px; border-radius: 8px; }
.transfer-tabs button { flex: 1; padding: 8px; border: none; background: transparent; border-radius: 6px; font-size: 12px; font-weight: 600; cursor: pointer; }
.transfer-tabs button.active { background: white; box-shadow: 0 1px 3px rgba(0,0,0,0.1); }

.transfer-help { margin: 0 0 16px; font-size: 12px; color: var(--text-muted); }

.consult { display: flex; flex-direction: column; align-items: center; gap: 4px; margin: 0 0 16px; padding: 12px; background: var(--bg-app); border-radius: var(--radius-sm); }
.consult-who { font-size: 14px; font-weight: 600; }
.consult-note { font-size: 12px; color: var(--text-muted); }
.consult-actions { display: flex; flex-wrap: wrap; justify-content: center; gap: 8px; margin-top: 8px; }
.consult-actions button { padding: 8px 12px; font-size: 13px; }
.consult-actions button:disabled, .control-btn:disabled { opacity: 0.5; cursor: not-allowed; }

.quick-transfer { display: flex; align-items: center; gap: 8px; margin-top: 12px; flex-wrap: wrap; }
.quick-label { font-size: 11px; color: var(--text-muted); }
.quick-btn { padding: 4px 10px; border: 1px solid var(--border-color); background: white; border-radius: 4px; font-size: 11px; cursor: pointer; }
.quick-btn:hover { border-color: var(--primary-color); color: var(--primary-color); }

/* Buttons */
.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 10px 20px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 10px 20px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.btn-icon { background: none; border: none; cursor: pointer; color: var(--text-muted); padding: 4px; }

.form-group { display: flex; flex-direction: column; gap: 6px; }
.form-group label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.input-field { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; }

.icon-lg { width: 28px; height: 28px; }
.icon-sm { width: 16px; height: 16px; }
.icon-xs { width: 14px; height: 14px; }

@keyframes pulse {
  0%, 100% { transform: scale(1); opacity: 1; }
  50% { transform: scale(1.5); opacity: 0.5; }
}

@media (max-width: 768px) {
  .softphone-container { height: auto; }
  .device-bar { flex-wrap: wrap; gap: 12px; }
  .dialer-main { flex-direction: column; gap: 16px; }
  .dialer-panel { width: 100%; padding: 16px; }
  .recent-calls { flex: none; padding: 16px; }
  .call-back-btn { width: 40px; height: 40px; opacity: 1; }
}
</style>
