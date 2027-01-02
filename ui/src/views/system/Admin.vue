<template>
  <div class="page-content">
    <!-- View Header -->
    <div class="view-header">
      <div class="view-header-content">
        <h1 class="view-header-title">Dashboard</h1>
      </div>
    </div>

    <p v-if="missing.length" class="missing" role="alert">Without {{ missing.join(', ') }}, which can't be asked: its calls and signed-in phones aren't counted here.</p>

    <!-- Stats Grid -->
    <div class="stats-row">
      <StatCard 
        label="Tenants"
        :value="stats.tenants"
      />
      <StatCard 
        label="Users signed in"
        :value="formattedUsers"
      />
      <StatCard 
        label="Calls now"
        :value="stats.active_channels"
      />
      <StatCard 
        label="Alerts"
        :value="stats.alerts"
        :variant="stats.alerts > 0 ? 'error' : 'success'"
      />
    </div>

    <section class="section" aria-labelledby="reg-title">
      <h2 id="reg-title" class="section-title">Devices and trunks</h2>
      <div class="stats-row">
        <div v-for="d in DEVICES" :key="d.key" class="stat-card">
          <div class="stat-label">{{ d.label }}</div>
          <div class="stat-value">{{ count(d.key).online }} <span class="of">of {{ count(d.key).total }}</span></div>
          <div class="stat-note">online</div>
        </div>
      </div>
    </section>

    <section class="section" aria-labelledby="go-title">
      <h2 id="go-title" class="section-title">Quick actions</h2>
      <div class="quick">
        <router-link v-for="a in ACTIONS" :key="a.to" :to="a.to" class="btn-secondary">
          <component :is="a.icon" aria-hidden="true" /> {{ a.label }}
        </router-link>
      </div>
    </section>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import StatCard from '../../components/features/StatCard.vue'
import { systemAPI } from '../../services/api'
import { useServers } from '@/composables/useServers'
import { FileText, Plus, Settings } from 'lucide-vue-next'

const DEVICES = [
  { key: 'desk_phones', label: 'Desk phones' },
  { key: 'softphones', label: 'Softphones' },
  { key: 'mobile', label: 'Mobile apps' },
  { key: 'trunks', label: 'SIP trunks' },
]
const ACTIONS = [
  { to: '/system/tenants', label: 'Create tenant', icon: Plus },
  { to: '/system/trunks', label: 'Add trunk', icon: Plus },
  { to: '/system/logs', label: 'View logs', icon: FileText },
  { to: '/system/settings', label: 'Global settings', icon: Settings },
]
const count = (kind) => ({ online: 0, total: 0, ...stats.value.devices?.[kind] })

// Stats data
const stats = ref({
  tenants: 0,
  users: 0,
  active_channels: 0,
  alerts: 0,
  esl_connected: false,
  registrations: 0,
  devices: {
    desk_phones: { total: 0, online: 0 },
    softphones: { total: 0, online: 0 },
    mobile: { total: 0, online: 0 },
    trunks: { total: 0, online: 0 }
  }
})

const formattedUsers = computed(() => {
  return stats.value.users.toLocaleString()
})

const { servers, here, loadServers } = useServers()
const missing = ref([]) // servers that didn't answer

const loading = ref(true)
const error = ref(null)
let refreshInterval = null

async function loadStats() {
  try {
    await loadServers()
    const response = await systemAPI.getStats()
    const all = { ...stats.value, ...response.data }
    // What is live is counted by each server.
    const others = servers.value.filter((s) => s.name !== here.value)
    const theirs = await Promise.all(others.map((s) => systemAPI.getStats(s.name).then((r) => r.data, () => null)))
    missing.value = others.filter((_, i) => !theirs[i]).map((s) => s.name)
    for (const one of theirs) {
      if (!one) continue
      all.active_channels += one.active_channels || 0
      all.registrations += one.registrations || 0
      for (const kind of Object.keys(all.devices)) all.devices[kind].online += one.devices?.[kind]?.online || 0
    }
    stats.value = all
    error.value = null
  } catch (e) {
    error.value = e.message
    console.error('Failed to load system stats:', e)
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadStats()
  // Auto-refresh every 30 seconds
  refreshInterval = setInterval(loadStats, 30000)
})

onUnmounted(() => {
  if (refreshInterval) clearInterval(refreshInterval)
})
</script>

<style scoped>
.missing { margin: 0 0 var(--spacing-4); color: var(--status-bad); font-size: var(--text-sm); }
.section { margin-top: var(--spacing-6); }
.section-title { margin: 0 0 var(--spacing-3); font-size: var(--text-base); }
.of { color: var(--text-muted); font-size: var(--text-sm); font-weight: var(--font-normal); }
.quick { display: flex; flex-wrap: wrap; gap: var(--spacing-2); }
</style>
