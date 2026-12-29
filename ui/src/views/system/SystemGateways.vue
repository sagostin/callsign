<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Trunks</h2>
      <p class="text-muted text-sm">Manage SIP trunks and PSTN gateways. Configure dial formats for outbound calling.</p>
    </div>
    <div class="header-actions">
      <span v-if="eslConnected" class="status-pill connected">ESL Connected</span>
      <span v-else class="status-pill disconnected">ESL Offline</span>
      <button class="btn-secondary" @click="refreshStatus" :disabled="refreshing">
        <RefreshCwIcon class="btn-icon" :class="{ spinning: refreshing }" />
        Refresh
      </button>
      <button class="btn-secondary" v-if="orderChanged" @click="saveOrder">
        Save Order
      </button>
      <button class="btn-primary" @click="addGateway">+ Add Trunk</button>
    </div>
  </div>

  <div class="gw-list">
    <div class="gw-list-header">
      <span class="gw-col handle-col"></span>
      <span class="gw-col name-col">Gateway Name</span>
      <span class="gw-col host-col">Hostname / IP</span>
      <span class="gw-col profile-col">Profile</span>
      <span class="gw-col type-col">Type</span>
      <span class="gw-col priority-col">Priority</span>
      <span class="gw-col status-col">Status</span>
      <span class="gw-col actions-col">Actions</span>
    </div>
    <div 
      v-for="(gw, idx) in gateways" :key="gw.id"
      class="gw-row"
      :class="{ dragging: dragIndex === idx, dragover: dragOverIndex === idx }"
      draggable="true"
      @dragstart="onDragStart($event, idx)"
      @dragover.prevent="onDragOver($event, idx)"
      @dragleave="onDragLeave"
      @drop.prevent="onDrop($event, idx)"
      @dragend="onDragEnd"
    >
      <span class="gw-col handle-col">
        <GripVerticalIcon class="grip-icon" />
      </span>
      <span class="gw-col name-col font-semibold">{{ gw.name }}</span>
      <span class="gw-col host-col text-muted">{{ gw.hostname }}</span>
      <span class="gw-col profile-col">
        <span class="badge profile">{{ gw.profile_name || 'external' }}</span>
      </span>
      <span class="gw-col type-col">
        <span v-if="gw.by_tenant" class="badge" title="Added by a tenant, which looks after it. What it may use is under Tenants → Call Routing">Tenant's</span>
        <span v-else class="badge" :class="(gw.type || '').toLowerCase()">{{ gw.type }}</span>
      </span>
      <span class="gw-col priority-col">
        <span class="priority-pill">P{{ gw.priority || 0 }}</span>
        <span class="weight-pill">W{{ gw.weight || 100 }}</span>
      </span>
      <span class="gw-col status-col">
        <StatusBadge :status="statusOf(gw)[0]" :type="statusOf(gw)[1]" :title="statusOf(gw)[2]" />
      </span>
      <span class="gw-col actions-col">
        <button v-if="!gw.by_tenant" class="btn-link" @click="editGateway(gw)">Edit</button>
        <button class="btn-link" @click="restartGateway(gw)">Restart</button>
        <button class="btn-link text-bad" @click="deleteGateway(gw)">Delete</button>
      </span>
    </div>
  </div>

  <!-- Gateway Modal -->
  <div v-if="showModal" class="modal-overlay" @click.self="showModal = false">
    <div class="modal-card">
      <div class="modal-header">
        <h3>{{ isEditing ? 'Edit Trunk' : 'Add Trunk' }}</h3>
        <button class="btn-icon" @click="showModal = false"><XIcon class="icon-sm" /></button>
      </div>
      
      <div class="modal-body">
        <div class="form-section">
          <h4>Gateway Connectivity</h4>
          <div class="form-group">
            <label>Gateway Name</label>
            <input type="text" v-model="form.name" class="input-field" placeholder="e.g. Flowroute Primary">
          </div>
          
          <div class="form-group">
            <label>Proxy Address / Domain</label>
            <input type="text" v-model="form.hostname" class="input-field" placeholder="sip.provider.com">
          </div>

          <div class="form-row">
            <div class="form-group">
              <label>Protocol</label>
              <select v-model="form.protocol" class="input-field">
                <option value="udp">UDP</option>
                <option value="tcp">TCP</option>
                <option value="tls">TLS</option>
              </select>
            </div>
            <div class="form-group">
              <label for="gwPort">Port (optional)</label>
              <input id="gwPort" type="text" inputmode="numeric" v-model="form.port" class="input-field" placeholder="usual">
            </div>
          </div>

          <div class="form-group">
            <label>Type</label>
            <select v-model="form.type" class="input-field">
              <option value="Public">Public (Cloud Provider)</option>
              <option value="Local">Local (On-Premise PRI/FXO)</option>
              <option value="Peering">Peering (Direct Interconnect)</option>
            </select>
          </div>

          <div class="form-group">
            <label>SIP Profile</label>
            <select v-model="form.profile_name" class="input-field">
              <option v-for="p in sipProfiles" :key="p.profile_name" :value="p.profile_name">
                {{ p.profile_name }}{{ p.description ? ` — ${p.description}` : '' }}
              </option>
            </select>
            <p class="help-text">Which SIP profile (interface) this trunk registers on. Trunks typically use the <strong>external</strong> profile.</p>
          </div>
        </div>

        <div class="divider"></div>

        <div class="form-section">
          <h4>Authentication</h4>
          <div class="form-row">
            <div class="form-check">
              <input type="checkbox" id="registerCheck" v-model="form.register">
              <label for="registerCheck" class="check-label">Register with provider</label>
            </div>
          </div>
          
          <div v-if="form.register" class="auth-fields">
            <div class="form-group">
              <label>Username</label>
              <input type="text" v-model="form.username" class="input-field">
            </div>
            <div class="form-group">
              <label>Password</label>
              <input type="password" v-model="form.password" class="input-field">
            </div>
            <div class="form-group">
              <label>Realm (Optional)</label>
              <input type="text" v-model="form.realm" class="input-field" placeholder="Leave blank to auto-detect">
            </div>
          </div>
        </div>

        <div class="divider"></div>

        <div class="form-section">
          <h4>Caller ID</h4>
          <div class="form-check">
            <input id="cidFromCheck" type="checkbox" :checked="callerIdInFrom" aria-describedby="cidFromHelp" @change="form.caller_id_in_from = $event.target.checked">
            <label for="cidFromCheck" class="check-label">Send the caller's number in the From header</label>
          </div>
          <p id="cidFromHelp" class="help-text">Some carriers only read the caller's number from the From header. Turn this off if your carrier needs your account name there, or refuses calls with it on.</p>
        </div>

        <div class="divider"></div>

        <div class="form-section">
          <h4>Calls In</h4>
          <div class="form-check">
            <input id="gwCallsIn" v-model="form.calls_in" type="checkbox">
            <label for="gwCallsIn" class="check-label">Let calls in from this trunk's address</label>
          </div>
          <template v-if="form.calls_in">
            <p v-if="form.liveProblem" class="help-text calls-in-warn">Not let in now: {{ form.liveProblem }}.</p>
            <p v-else-if="form.addresses?.length" class="help-text">Let in now: <code>{{ form.addresses.join(', ') }}</code></p>
            <div class="form-group">
              <label for="gwInboundFrom">Other addresses the carrier calls from (optional)</label>
              <textarea id="gwInboundFrom" v-model="form.inbound_from" class="input-field" rows="2" placeholder="203.0.113.10, 203.0.113.64/28" spellcheck="false"></textarea>
              <p class="help-text">IP addresses or ranges up to /24. Many carriers call from more addresses than the one you send calls to.</p>
            </div>
          </template>
          <p v-else class="help-text">Calls out still work. Calls in are refused unless the <strong>providers</strong> list under Access Control allows the address.</p>
        </div>

        <div class="divider"></div>

        <div class="form-section">
          <h4>Tenant Access</h4>
          <p class="help-text">Carrier routes on this trunk carry every tenant's calls. To let a tenant's own routing rules use the trunk directly, allow it under Tenants → the tenant → Call Routing.</p>
        </div>

        <div class="divider"></div>

        <div class="form-section">
          <h4>Routing Priority</h4>
          <p class="help-text" style="margin-bottom: 12px;">Dial format and number transformations are now configured on <strong>Number Group routing rules</strong> in System Routing.</p>

          <div class="form-row">
            <div class="form-group">
              <label>Priority (LCR)</label>
              <input type="number" v-model="form.priority" class="input-field" placeholder="0">
            </div>
            <div class="form-group">
              <label>Weight</label>
              <input type="number" v-model="form.weight" class="input-field" placeholder="100">
            </div>
          </div>
        </div>
      </div>

      <div class="modal-actions">
        <button class="btn-secondary" @click="showModal = false">Cancel</button>
        <button class="btn-primary" @click="saveGateway" :disabled="!form.name || !form.hostname">
          {{ isEditing ? 'Save Changes' : 'Add Gateway' }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, inject } from 'vue'
import { X as XIcon, RefreshCw as RefreshCwIcon, GripVertical as GripVerticalIcon } from 'lucide-vue-next'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { systemAPI } from '../../services/api'

const toast = inject('toast')

const gateways = ref([])
const loading = ref(true)
const refreshing = ref(false)
const eslConnected = ref(false)
const showModal = ref(false)
const isEditing = ref(false)
const saving = ref(false)
const restarting = ref(null)
let statusInterval = null

const defaultForm = () => ({
  id: null,
  name: '',
  hostname: '',
  protocol: 'udp',
  port: '',
  type: 'Public',
  profile_name: 'external',
  register: false,
  username: '',
  password: '',
  realm: '',
  calls_in: true,
  inbound_from: '',
  caller_id_in_from: null, // not chosen yet, see callerIdInFrom
  enabled: true,
  priority: 0,
  weight: 100
})

const sipProfiles = ref([])

const form = ref(defaultForm())
// A new trunk sends the caller's number in From, unless it signs in to the
// carrier: those often want the account name there.
const callerIdInFrom = computed(() => form.value.caller_id_in_from ?? !form.value.register)

const loadGateways = async () => {
  loading.value = true
  try {
    const response = await systemAPI.listGateways()
    const data = response.data || []
    gateways.value = data.map(g => ({
      id: g.id,
      name: g.gateway_name || g.name || '',
      hostname: g.proxy || '',
      type: g.gateway_type || 'Public',
      profile_name: g.profile_name || 'external',
      tenants: g.tenant_count || 0,
      by_tenant: !!g.by_tenant,
      status: g.enabled ? 'unknown' : 'off', // until the switch answers
      protocol: g.transport || g.protocol || 'udp',
      register: g.register || false,
      username: g.username || '',
      realm: g.realm || '',
      caller_id_in_from: !!g.caller_id_in_from,
      calls_in: !g.outbound_only,
      inbound_from: g.inbound_from || '',
      priority: g.priority || 0,
      weight: g.weight || 100
    })).sort((a, b) => a.priority - b.priority)
    originalOrder.value = gateways.value.map(g => ({ id: g.id, priority: g.priority, weight: g.weight }))
  } catch (e) {
    console.error('Failed to load gateways:', e)
  } finally {
    loading.value = false
  }
}

// What the badge says: words, color, and more on hover
const statusOf = (gw) => ({
  registered: ['Registered', 'success', 'Signed in to the carrier'],
  up: ['Ready', 'success', "Loaded. It doesn't sign in to the carrier, so this doesn't say whether the carrier answers"],
  connecting: ['Connecting', 'warning', 'Signing in to the carrier'],
  down: gw.register ? ['Not Registered', 'error', "It should be signed in to the carrier and isn't. Check the address, username and password"]
    : ["Can't reach it", 'error', "The carrier doesn't answer"],
  off: ['Off', 'neutral', 'Turned off'],
  not_loaded: ['Not loaded', gw.by_tenant ? 'neutral' : 'error', gw.liveProblem || "The switch doesn't have this trunk. Try Restart"],
}[gw.status] || ['Not known', 'neutral', "The switch didn't say"])

// Load live status from FreeSWITCH
const loadGatewayStatus = async () => {
  try {
    const response = await systemAPI.getGatewayStatus()
    eslConnected.value = !!response._meta?.esl_connected
    const statusData = response.data || {}
    
    // Update gateway statuses
    gateways.value.forEach(gw => {
      const status = statusData[gw.name] || statusData[gw.id]
      if (status) {
        gw.addresses = status.addresses || []
        gw.liveProblem = status.problem || ''
        gw.status = status.status
      }
    })
  } catch (e) {
    eslConnected.value = false
    console.log('Could not fetch live gateway status')
  }
}

const refreshStatus = async () => {
  refreshing.value = true
  await loadGateways()
  await loadGatewayStatus()
  refreshing.value = false
}

const loadSipProfiles = async () => {
  try {
    const response = await systemAPI.listSIPProfiles()
    sipProfiles.value = (response.data?.data || response.data || []).filter(p => p.enabled !== false)
  } catch (e) {
    // Fallback to common defaults
    sipProfiles.value = [
      { profile_name: 'external', description: 'External/Trunk interface' },
      { profile_name: 'internal', description: 'Internal/Registration interface' }
    ]
  }
}

onMounted(async () => {
  await loadSipProfiles()
  await loadGateways()
  await loadGatewayStatus()
  // Auto-refresh every 30 seconds
  statusInterval = setInterval(loadGatewayStatus, 30000)
})

onUnmounted(() => {
  if (statusInterval) clearInterval(statusInterval)
})

const addGateway = () => {
  form.value = defaultForm()
  isEditing.value = false
  showModal.value = true
}

// A trunk's address is kept as "host:port"; "sip:" before it and
// ";transport=…" after it stay with the host.
const splitAddress = (address) => {
  const m = address.trim().match(/^((?:sips?:)?(?:\[[^\]]*\]|[^:;?[\]]+))(?::(\d+))?([;?].*)?$/)
  return m ? { host: m[1], port: m[2] || '', rest: m[3] || '' } : { host: address.trim(), port: '', rest: '' }
}
const joinAddress = (address, port) => {
  const a = splitAddress(address)
  const p = String(port).trim()
  if (p && (!/^\d{1,5}$/.test(p) || +p < 1 || +p > 65535)) throw new Error('The port is a number up to 65535')
  if (a.port && p && +a.port !== +p) throw new Error(`The address says port ${a.port} and the Port box says ${p}. Keep one of them`)
  const use = p || a.port
  return a.host + (use ? `:${use}` : '') + a.rest
}

const editGateway = (gw) => {
  const a = splitAddress(gw.hostname)
  form.value = { ...gw, hostname: a.host + a.rest, port: a.port, password: '' }
  isEditing.value = true
  showModal.value = true
}

const saveGateway = async () => {
  saving.value = true
  try {
    const data = {
      gateway_name: form.value.name,
      proxy: joinAddress(form.value.hostname, form.value.port),
      transport: form.value.protocol,
      gateway_type: form.value.type,
      profile_name: form.value.profile_name || 'external',
      register: form.value.register,
      username: form.value.username,
      password: form.value.password,
      realm: form.value.realm,
      caller_id_in_from: callerIdInFrom.value,
      outbound_only: !form.value.calls_in,
      inbound_from: form.value.inbound_from,
      enabled: form.value.enabled,
      priority: parseInt(form.value.priority) || 0,
      weight: parseInt(form.value.weight) || 100
    }
    if (isEditing.value && form.value.id) {
      await systemAPI.updateGateway(form.value.id, data)
    } else {
      await systemAPI.createGateway(data)
    }
    await loadGateways()
    loadGatewayStatus()
    showModal.value = false
    isEditing.value = false
    form.value = defaultForm()
  } catch (e) {
    alert('Failed to save gateway: ' + (e.data?.error || e.response?.data?.error || e.message))
  } finally {
    saving.value = false
  }
}

const deleteGateway = async (gw) => {
  if (!confirm(`Delete gateway "${gw.name}"?`)) return
  try {
    await systemAPI.deleteGateway(gw.id)
    await loadGateways()
  } catch (e) {
    alert('Failed to delete gateway: ' + e.message)
  }
}

const restartGateway = async (gw) => {
  if (!confirm(`Restart gateway "${gw.name}"? This will temporarily interrupt connections.`)) return
  restarting.value = gw.id
  try {
    await systemAPI.restartGateway(gw.id)
    toast?.success(`Restarting gateway: ${gw.name}`)
    await loadGatewayStatus()
  } catch (e) {
    console.error('Failed to restart gateway:', e)
    toast?.error(e.message || 'Failed to restart gateway')
  } finally {
    restarting.value = null
  }
}

// Drag-to-reorder
const dragIndex = ref(null)
const dragOverIndex = ref(null)
const orderChanged = ref(false)
const originalOrder = ref([])

const onDragStart = (e, idx) => {
  dragIndex.value = idx
  e.dataTransfer.effectAllowed = 'move'
}

const onDragOver = (e, idx) => {
  dragOverIndex.value = idx
  e.dataTransfer.dropEffect = 'move'
}

const onDragLeave = () => {
  dragOverIndex.value = null
}

const onDrop = (e, idx) => {
  if (dragIndex.value === null || dragIndex.value === idx) return
  const item = gateways.value.splice(dragIndex.value, 1)[0]
  gateways.value.splice(idx, 0, item)
  // Recalculate priorities based on new order
  gateways.value.forEach((gw, i) => {
    gw.priority = (i + 1) * 10
  })
  orderChanged.value = true
  dragIndex.value = null
  dragOverIndex.value = null
}

const onDragEnd = () => {
  dragIndex.value = null
  dragOverIndex.value = null
}

const saveOrder = async () => {
  try {
    const items = gateways.value.map(gw => ({
      id: gw.id,
      priority: gw.priority,
      weight: gw.weight
    }))
    await systemAPI.reorderGateways(items)
    orderChanged.value = false
    originalOrder.value = items.map(i => ({ ...i }))
  } catch (e) {
    alert('Failed to save gateway order: ' + (e.message || 'Unknown error'))
  }
}
</script>

<style scoped>
.calls-in-warn { color: #b45309; }
.view-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: var(--spacing-lg);
}

.btn-primary {
  background-color: var(--primary-color);
  color: white;
  border: none;
  padding: 8px 16px;
  border-radius: var(--radius-sm);
  font-weight: 500;
  font-size: var(--text-sm);
  cursor: pointer;
}
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }

.btn-secondary {
  background: white;
  border: 1px solid var(--border-color);
  padding: 8px 16px;
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  font-weight: 500;
  color: var(--text-main);
  cursor: pointer;
}

.btn-link {
  background: none;
  border: none;
  color: var(--primary-color);
  font-size: var(--text-xs);
  margin-left: 8px;
  cursor: pointer;
  font-weight: 500;
}

.btn-icon {
  background: none;
  border: none;
  cursor: pointer;
  color: var(--text-muted);
}

.text-bad { color: var(--status-bad); }

.badge { padding: 2px 8px; border-radius: 4px; font-size: 11px; font-weight: 600; background: var(--bg-secondary); }
.badge.public { background: #e0f2fe; color: #0369a1; }
.badge.local { background: #f3e8ff; color: #7e22ce; }
.badge.peering { background: #fef3c7; color: #92400e; }
.badge.profile { background: #ecfdf5; color: #065f46; }

.tenant-badge {
  font-size: 11px;
  color: var(--text-muted);
}

/* Modal */
.modal-overlay {
  position: fixed;
  inset: 0;
  z-index: 100;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(0,0,0,0.5);
  backdrop-filter: blur(4px);
  padding: 24px;
}

.modal-card {
  background: white;
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-lg);
  width: 100%;
  max-width: 520px;
  max-height: 90vh;
  display: flex;
  flex-direction: column;
}

.modal-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 16px 20px;
  border-bottom: 1px solid var(--border-color);
}

.modal-header h3 {
  font-size: 16px;
  font-weight: 700;
  margin: 0;
}

.modal-body {
  padding: 20px;
  overflow-y: auto;
  flex: 1;
}

.modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
  padding: 16px 20px;
  border-top: 1px solid var(--border-color);
}

.form-section {
  margin-bottom: 8px;
}

.form-section h4 {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  margin-bottom: 12px;
}

.form-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-bottom: 12px;
}

.form-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}

label {
  font-size: 11px;
  font-weight: 700;
  text-transform: uppercase;
  color: var(--text-muted);
}

.input-field {
  padding: 10px 12px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  font-size: 14px;
}
.input-field:focus {
  outline: none;
  border-color: var(--primary-color);
}

.divider {
  height: 1px;
  background: var(--border-color);
  margin: 16px 0;
}

.form-check {
  display: flex;
  align-items: center;
  gap: 8px;
}

.check-label {
  font-size: 14px;
  font-weight: 500;
  text-transform: none;
  color: var(--text-main);
}

.auth-fields {
  margin-top: 12px;
}

.help-text {
  font-size: 11px;
  color: var(--text-muted);
  margin-top: 4px;
}

.icon-sm { width: 16px; height: 16px; }

/* Status and Actions */
.status-pill { font-size: 11px; padding: 4px 10px; border-radius: 99px; font-weight: 600; }
.status-pill.connected { background: #dcfce7; color: #16a34a; }
.status-pill.disconnected { background: #fef2f2; color: #dc2626; }

.btn-icon { width: 14px; height: 14px; }
.spinning { animation: spin 1s linear infinite; }
@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }

/* Gateway draggable list */
.gw-list { border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow-x: auto; }
.gw-list-header {
  display: grid;
  grid-template-columns: 32px minmax(110px, 1fr) minmax(130px, 1.2fr) 90px 80px 90px 140px 150px;
  gap: 8px;
  padding: 10px 16px;
  background: var(--bg-app);
  border-bottom: 1px solid var(--border-color);
  font-size: 11px;
  font-weight: 700;
  text-transform: uppercase;
  color: var(--text-muted);
}
.gw-row {
  display: grid;
  grid-template-columns: 32px minmax(110px, 1fr) minmax(130px, 1.2fr) 90px 80px 90px 140px 150px;
  gap: 8px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--border-color);
  align-items: center;
  background: white;
  cursor: grab;
  transition: all 0.15s ease;
}
.gw-row:last-child { border-bottom: none; }
.gw-row:hover { background: #f8fafc; }
.gw-row.dragging { opacity: 0.4; background: #e0e7ff; border-style: dashed; }
.gw-row.dragover { border-top: 2px solid var(--primary-color); background: #eff6ff; }
.gw-row:active { cursor: grabbing; }

.gw-list-header, .gw-row { min-width: 940px; }
.gw-col { font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.handle-col { display: flex; align-items: center; justify-content: center; }
.grip-icon { width: 16px; height: 16px; color: var(--text-muted); }

.priority-pill, .weight-pill {
  font-size: 10px;
  padding: 2px 6px;
  border-radius: 3px;
  font-weight: 600;
  margin-right: 4px;
}
.priority-pill { background: #dbeafe; color: #1d4ed8; }
.weight-pill { background: #f3e8ff; color: #7c3aed; }

.font-semibold { font-weight: 600; }
.text-muted { color: var(--text-muted); }

.checkbox-label {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  font-weight: 500;
  text-transform: none;
  color: var(--text-main);
  cursor: pointer;
}
</style>
