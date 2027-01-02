<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Trunks</h2>
      <p class="text-muted text-sm">Connections to carriers and other phone systems. Carrier routes choose which one a call goes out on.</p>
    </div>
    <div class="header-actions">
      <span v-if="!loading && !eslConnected" class="badge badge-bad">FreeSWITCH not connected</span>
      <button class="btn-secondary" @click="refreshStatus" :disabled="refreshing">
        <RefreshCwIcon class="btn-icon" :class="{ spinning: refreshing }" />
        Refresh
      </button>
      <button class="btn-primary" @click="$router.push('/system/trunks/new')">+ Add Trunk</button>
    </div>
  </div>

  <DataTable :columns="columns" :data="gateways" :loading="loading" actions
    empty="No trunks yet. Add one to connect a carrier, then send calls to it with a route under System Routing."
    add="Add Trunk" @add="$router.push('/system/trunks/new')">
    <template #name="{ row: gw }">
      <span class="name">{{ gw.name }}</span><span v-if="gw.tenant_id" class="only">Only {{ tenantName(gw.tenant_id) }}</span>
    </template>
    <template #profile_name="{ value }">{{ value || 'external' }}</template>
    <template #by_tenant="{ value }">
      <span v-if="value" title="A tenant looks after it. What it may use is under Tenants, Call Routing">A tenant</span>
      <template v-else>You</template>
    </template>
    <template #status="{ row: gw }">
      <StatusBadge :status="statusOf(gw)[0]" :type="statusOf(gw)[1]" :title="statusOf(gw)[2]" />
      <span v-if="gw.server" class="only">On {{ gw.server }}</span>
    </template>
    <template #actions="{ row: gw }">
      <button v-if="!gw.by_tenant" class="btn-link" @click="$router.push(`/system/trunks/${gw.id}`)">Edit</button>
      <button class="btn-link" @click="restartGateway(gw)">Restart</button>
      <button class="btn-link text-bad" @click="deleteGateway(gw)">Delete</button>
    </template>
  </DataTable>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, onUnmounted, inject } from 'vue'
import { RefreshCw as RefreshCwIcon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { systemAPI } from '../../services/api'

const toast = inject('toast')

const columns = [
  { key: 'name', label: 'Trunk' },
  { key: 'hostname', label: 'Address' },
  { key: 'profile_name', label: 'SIP profile' },
  { key: 'by_tenant', label: 'Added by' },
  { key: 'status', label: 'Status' },
]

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
.name { color: var(--text-primary); font-weight: var(--font-medium); }
.only { display: block; color: var(--text-muted); font-size: var(--text-xs); }
.spinning { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
</style>
