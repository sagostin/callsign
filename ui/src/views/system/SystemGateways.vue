<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Trunks</h2>
      <p class="text-muted text-sm">Connections to carriers and other phone systems. Carrier routes choose which one a call goes out on.</p>
    </div>
    <div class="header-actions">
      <span v-if="eslConnected" class="status-pill connected">ESL Connected</span>
      <span v-else class="status-pill disconnected">ESL Offline</span>
      <button class="btn-secondary" @click="refreshStatus" :disabled="refreshing">
        <RefreshCwIcon class="btn-icon" :class="{ spinning: refreshing }" />
        Refresh
      </button>
      <button class="btn-primary" @click="$router.push('/system/trunks/new')">+ Add Trunk</button>
    </div>
  </div>

  <div class="gw-list">
    <div class="gw-list-header">
      <span class="gw-col name-col">Trunk Name</span>
      <span class="gw-col host-col">Hostname / IP</span>
      <span class="gw-col profile-col">Profile</span>
      <span class="gw-col type-col">Added by</span>
      <span class="gw-col status-col">Status</span>
      <span class="gw-col actions-col">Actions</span>
    </div>
    <div v-for="gw in gateways" :key="gw.id" class="gw-row">
      <span class="gw-col name-col font-semibold">{{ gw.name }}<span v-if="gw.tenant_id" class="only">Only {{ tenantName(gw.tenant_id) }}</span></span>
      <span class="gw-col host-col text-muted">{{ gw.hostname }}</span>
      <span class="gw-col profile-col">
        <span class="badge profile">{{ gw.profile_name || 'external' }}</span>
      </span>
      <span class="gw-col type-col">
        <span v-if="gw.by_tenant" class="badge" title="Added by a tenant, which looks after it. What it may use is under Tenants → Call Routing">Tenant</span>
        <span v-else class="text-muted">Provider</span>
      </span>
      <span class="gw-col status-col">
        <StatusBadge :status="statusOf(gw)[0]" :type="statusOf(gw)[1]" :title="statusOf(gw)[2]" />
        <span v-if="gw.server" class="only">On {{ gw.server }}</span>
      </span>
      <span class="gw-col actions-col">
        <button v-if="!gw.by_tenant" class="btn-link" @click="$router.push(`/system/trunks/${gw.id}`)">Edit</button>
        <button class="btn-link" @click="restartGateway(gw)">Restart</button>
        <button class="btn-link text-bad" @click="deleteGateway(gw)">Delete</button>
      </span>
    </div>
    <p v-if="!loading && !gateways.length" class="gw-empty">No trunks yet. Add one to connect a carrier, then send calls to it with a route under <router-link to="/system/routing">System Routing</router-link>.</p>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, onUnmounted, inject } from 'vue'
import { RefreshCw as RefreshCwIcon } from 'lucide-vue-next'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { systemAPI } from '../../services/api'

const toast = inject('toast')

const gateways = ref([])
const loading = ref(true)
const refreshing = ref(false)
const eslConnected = ref(false)
const restarting = ref(null)
let statusInterval = null

const tenants = ref([])
const tenantName = (id) => tenants.value.find((t) => t.id === id)?.name || `tenant ${id}`
const loadTenants = async () => {
  try {
    const { data } = await systemAPI.listTenants()
    tenants.value = (data || []).sort((a, b) => a.name.localeCompare(b.name))
  } catch (e) {
    console.error('Failed to load tenants', e)
  }
}

const loadGateways = async () => {
  loading.value = true
  try {
    const response = await systemAPI.listGateways()
    const data = response.data || []
    gateways.value = data.map(g => ({
      id: g.id,
      name: g.gateway_name || g.name || '',
      hostname: g.proxy || '',
      profile_name: g.profile_name || 'external',
      by_tenant: !!g.by_tenant,
      tenant_id: g.tenant_id || null,
      enabled: g.enabled !== false,
      status: g.enabled ? 'unknown' : 'off', // until the switch answers
      register: g.register || false
    })).sort((a, b) => a.name.localeCompare(b.name))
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
        gw.liveProblem = status.problem || ''
        gw.status = status.status
        gw.server = status.server || ''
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

onMounted(async () => {
  await Promise.all([loadTenants(), loadGateways()])
  await loadGatewayStatus()
  // Auto-refresh every 30 seconds
  statusInterval = setInterval(loadGatewayStatus, 30000)
})

onUnmounted(() => {
  if (statusInterval) clearInterval(statusInterval)
})

const deleteGateway = async (gw) => {
  if (!(await askFirst(`Delete trunk "${gw.name}"?`, 'Delete'))) return
  try {
    await systemAPI.deleteGateway(gw.id)
    await loadGateways()
  } catch (e) {
    toast?.error(e.message, "The trunk couldn't be deleted")
  }
}

const restartGateway = async (gw) => {
  if (!(await askFirst(`Restart trunk "${gw.name}"? This will temporarily interrupt connections.`, 'Restart'))) return
  restarting.value = gw.id
  try {
    await systemAPI.restartGateway(gw.id)
    toast?.success(`Restarting trunk: ${gw.name}`)
    await loadGatewayStatus()
  } catch (e) {
    console.error('Failed to restart trunk:', e)
    toast?.error(e.message || 'Failed to restart trunk')
  } finally {
    restarting.value = null
  }
}
</script>

<style scoped>
.gw-empty { margin: 0; padding: 40px 20px; text-align: center; font-size: 13px; color: var(--text-muted); }
.only { display: block; font-size: 12px; font-weight: 400; color: var(--text-muted); overflow: hidden; text-overflow: ellipsis; }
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
  margin-left: 12px;
  padding: 4px 0;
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
.badge.profile { background: #ecfdf5; color: #065f46; }

.tenant-badge {
  font-size: 11px;
  color: var(--text-muted);
}

/* Status and Actions */
.status-pill { font-size: 11px; padding: 4px 10px; border-radius: 99px; font-weight: 600; }
.status-pill.connected { background: #dcfce7; color: #16a34a; }
.status-pill.disconnected { background: #fef2f2; color: #dc2626; }

.btn-icon { width: 14px; height: 14px; }
.spinning { animation: spin 1s linear infinite; }
@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }

/* Gateway list */
.gw-list { border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow-x: auto; }
.gw-list-header {
  display: grid;
  grid-template-columns: minmax(110px, 1fr) minmax(130px, 1.2fr) 90px 80px 140px 150px;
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
  grid-template-columns: minmax(110px, 1fr) minmax(130px, 1.2fr) 90px 80px 140px 150px;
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
.gw-row:active { cursor: grabbing; }

.gw-list-header, .gw-row { min-width: 940px; }
.gw-col { font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }


.font-semibold { font-weight: 600; }
.text-muted { color: var(--text-muted); }
</style>
