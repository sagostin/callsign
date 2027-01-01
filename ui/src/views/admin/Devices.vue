<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Devices</h2>
      <p class="text-muted text-sm">Provisioned hard phones and softphone clients.</p>
    </div>
    <div class="header-actions">
      <button class="btn-secondary" @click="$router.push('/admin/devices/templates')">
        <FileCodeIcon class="btn-icon-left" />
        Templates
      </button>
      <button class="btn-primary" @click="$router.push('/admin/devices/new')">+ Add Device</button>
    </div>
  </div>

  <!-- Stats Cards -->
  <div class="stats-row">
    <div class="stat-card">
      <div class="stat-icon online"><CheckCircleIcon class="icon" /></div>
      <div class="stat-info">
        <span class="stat-value">{{ registeredCount }}</span>
        <span class="stat-label">Registered</span>
      </div>
    </div>
    <div class="stat-card">
      <div class="stat-icon offline"><XCircleIcon class="icon" /></div>
      <div class="stat-info">
        <span class="stat-value">{{ offlineCount }}</span>
        <span class="stat-label">{{ statusLive ? 'Not signed in' : 'Status unknown' }}</span>
      </div>
    </div>
    <div class="stat-card">
      <div class="stat-icon total"><MonitorIcon class="icon" /></div>
      <div class="stat-info">
        <span class="stat-value">{{ devices.length }}</span>
        <span class="stat-label">Total Devices</span>
      </div>
    </div>
  </div>

  <!-- Filter Bar -->
  <div class="filter-bar">
    <div class="search-box">
      <SearchIcon class="search-icon" />
      <input aria-label="Search by MAC, model, extension" type="text" v-model="searchQuery" placeholder="Search by MAC, model, extension..." class="search-input">
    </div>
    <select aria-label="Status" v-model="filterStatus" class="filter-select">
      <option value="">All Statuses</option>
      <option value="Registered">Registered</option>
      <option value="Offline">Not signed in</option>
    </select>
    <select aria-label="Location" v-model="filterLocation" class="filter-select">
      <option value="">All Locations</option>
      <option v-for="loc in locations" :key="loc" :value="loc">{{ loc }}</option>
    </select>
    <select aria-label="Model" v-model="filterModel" class="filter-select">
      <option value="">All Models</option>
      <option v-for="m in models" :key="m" :value="m">{{ m }}</option>
    </select>
    <select aria-label="Profile" v-model="filterProfile" class="filter-select">
      <option value="">All Profiles</option>
      <option v-for="p in deviceProfiles" :key="p.id" :value="p.id">{{ p.name }}</option>
    </select>
  </div>

  <!-- Devices Table -->
  <div class="table-container">
    <DataTable :columns="columns" :data="filteredDevices" actions
      :loading="isLoading" :filtered="devices.length > 0" empty="Add a desk phone here and it fetches its settings, lines and keys by itself." add="Add Device" @add="$router.push('/admin/devices/new')">
      <template #mac="{ value, row }">
        <div class="mac-cell">
          <div class="device-indicator" :class="row.status.toLowerCase().replace(' ', '-')"></div>
          <span class="font-mono">{{ value }}</span>
        </div>
      </template>
      
      <template #model="{ value, row }">
        <div class="model-cell">
          <span class="model-name">{{ value }}</span>
          <span class="template-badge" v-if="row.template">{{ row.template }}</span>
        </div>
      </template>

      <template #ext="{ value, row }">
        <div class="ext-cell" v-if="row.ports || value || row.userName || row.hotDesking">
          <span class="ext-number">{{ row.ports ? `${row.portsUsed} of ${row.ports} ports in use` : value || (row.hotDesking ? 'Nobody logged in' : 'No lines') }}</span>
          <span class="ext-name" v-if="row.hotDesk">Hot desk login</span>
          <span class="ext-name" v-else-if="row.hotDesking">Hot desk</span>
          <span class="ext-name" v-if="row.userName">Issued to {{ row.userName }}</span>
        </div>
        <span class="unassigned" v-else>Unassigned</span>
      </template>

      <template #profile="{ value }">
        <span class="profile-badge" v-if="value" :style="{ background: getProfileColor(value) }">
          {{ getProfileName(value) }}
        </span>
        <span class="text-muted text-xs" v-else>—</span>
      </template>

      <template #status="{ value }">
        <StatusBadge :status="value" />
      </template>
      
      <template #lastSeen="{ value }">
        <span class="text-muted text-xs">{{ value }}</span>
      </template>

      <template #actions="{ row }">
        <button class="btn-link" @click="$router.push(`/admin/devices/${row.id}`)">Edit</button>
        <button class="btn-link" @click="reprovision(row)">Resync</button>
        <div class="dropdown-container">
          <button class="btn-icon" @click.stop="toggleDropdown(row.id, $event)" aria-label="More actions">
            <MoreVerticalIcon class="icon-sm" />
          </button>
          <!-- Fixed to the viewport so the table's horizontal scroll area doesn't clip it -->
          <div v-if="activeDropdown === row.id" class="dropdown-menu" :style="dropdownStyle" @click.stop>
            <button @click="rebootDevice(row)"><RefreshCwIcon class="menu-icon" /> Reboot</button>
            <button class="text-bad" @click="deleteDevice(row)"><TrashIcon class="menu-icon" /> Delete</button>
          </div>
        </div>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, onUnmounted, inject } from 'vue'
import { 
  Search as SearchIcon, 
  MoreVertical as MoreVerticalIcon, 
  FileCode as FileCodeIcon,
  CheckCircle as CheckCircleIcon,
  XCircle as XCircleIcon,
  Monitor as MonitorIcon,
  RefreshCw as RefreshCwIcon,
  Trash2 as TrashIcon
} from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { devicesAPI, deviceProfilesAPI } from '@/services/api'

const toast = inject('toast')
const isLoading = ref(false)

const columns = [
  { key: 'mac', label: 'MAC Address', width: '150px' },
  { key: 'model', label: 'Model / Template' },
  { key: 'ext', label: 'User / Extension', width: '150px' },
  { key: 'profile', label: 'Profile', width: '120px' },
  { key: 'location', label: 'Location', width: '100px' },
  { key: 'ip', label: 'IP Address', width: '120px' },
  { key: 'status', label: 'Status', width: '110px' }
]

const devices = ref([])
const deviceProfiles = ref([])
const searchQuery = ref('')
const filterStatus = ref('')
const filterLocation = ref('')
const filterModel = ref('')
const filterProfile = ref('')
const activeDropdown = ref(null)

const dropdownStyle = ref({})

onMounted(async () => {
  document.addEventListener('click', closeDropdown)
  // The menu is placed with fixed coordinates: close it when the page or
  // the table scrolls rather than leave it floating in the wrong place.
  window.addEventListener('scroll', closeDropdown, true)
  window.addEventListener('resize', closeDropdown)
  await Promise.all([fetchDevices(), fetchDeviceProfiles()])
})

onUnmounted(() => {
  document.removeEventListener('click', closeDropdown)
  window.removeEventListener('scroll', closeDropdown, true)
  window.removeEventListener('resize', closeDropdown)
})

const closeDropdown = () => {
  activeDropdown.value = null
}

async function fetchDevices() {
  isLoading.value = true
  try {
    const response = await devicesAPI.list()
    const data = response.data || []
    devices.value = data.map(d => ({
      id: d.id,
      mac: formatMac(d.mac),
      model: d.model || 'Unknown',
      manufacturer: d.manufacturer || null,
      template: d.template?.name || null,
      // Every extension with a line on the device (a shared phone has several)
      ext: [...new Set((d.lines || []).filter(l => l.line_type === 'line' || l.line_type === 'shared' || !l.line_type)
        .map(l => l.extension?.extension).filter(Boolean))].join(', ') || null,
      hotDesking: !!d.hot_desking,
      ports: d.ports || 0,
      portsUsed: (d.lines || []).filter(l => l.extension_id).length,
      hotDesk: (d.lines || []).find(l => l.hot_desk)?.extension?.extension || null,
      userName: d.user?.first_name ? `${d.user.first_name} ${d.user.last_name || ''}`.trim() : null,
      userId: d.user_id || null,
      profileId: d.profile_id || null,
      profile: d.profile_id || null,
      location: d.location || null,
      ip: '—',
      status: statusLive.value ? 'Offline' : 'Unknown',
    }))
    await fetchStatus()
  } catch (error) {
    toast?.error(error.message, 'Failed to load devices')
    devices.value = []
  } finally {
    isLoading.value = false
  }
}

// Which phones are signed in, from FreeSWITCH's registrations.
const statusLive = ref(true)
async function fetchStatus() {
  try {
    const res = await devicesAPI.status()
    const byId = res.data || {}
    statusLive.value = res._meta?.live !== false
    devices.value = devices.value.map(d => {
      const st = byId[String(d.id)]
      if (!statusLive.value || !st) return { ...d, status: statusLive.value ? 'Offline' : 'Unknown' }
      return { ...d, status: st.registered ? 'Registered' : 'Offline', ip: st.network_ip || '—' }
    })
  } catch {
    statusLive.value = false
  }
}

async function fetchDeviceProfiles() {
  try {
    const response = await deviceProfilesAPI.list()
    deviceProfiles.value = (response.data || []).map(p => ({
      id: p.id,
      name: p.name,
      color: p.color || '#6366f1'
    }))
  } catch (error) {
    console.error('Failed to load device profiles', error)
    deviceProfiles.value = []
  }
}

const getProfileName = (id) => deviceProfiles.value.find(p => p.id === id)?.name || 'Unknown'
const getProfileColor = (id) => deviceProfiles.value.find(p => p.id === id)?.color || '#94a3b8'

function formatMac(mac) {
  if (!mac) return '—'
  return mac.toUpperCase().replace(/(.{2})/g, '$1:').slice(0, -1)
}


const locations = computed(() => [...new Set(devices.value.map(d => d.location).filter(Boolean))])
const models = computed(() => [...new Set(devices.value.map(d => d.model))])

const registeredCount = computed(() => devices.value.filter(d => d.status === 'Registered').length)
const offlineCount = computed(() => devices.value.filter(d => d.status === 'Offline').length)

const filteredDevices = computed(() => {
  return devices.value.filter(d => {
    const matchesSearch = d.mac.toLowerCase().includes(searchQuery.value.toLowerCase()) ||
                          d.model.toLowerCase().includes(searchQuery.value.toLowerCase()) ||
                          (d.ext && d.ext.includes(searchQuery.value)) ||
                          (d.userName && d.userName.toLowerCase().includes(searchQuery.value.toLowerCase()))
    const matchesStatus = !filterStatus.value || d.status === filterStatus.value
    const matchesLocation = !filterLocation.value || d.location === filterLocation.value
    const matchesModel = !filterModel.value || d.model === filterModel.value
    const matchesProfile = !filterProfile.value || d.profileId === parseInt(filterProfile.value)
    return matchesSearch && matchesStatus && matchesLocation && matchesModel && matchesProfile
  })
})

const toggleDropdown = (id, event) => {
  if (activeDropdown.value === id) {
    activeDropdown.value = null
    return
  }
  const rect = event?.currentTarget?.getBoundingClientRect?.()
  if (rect) {
    const menuHeight = 120
    const openUp = rect.bottom + menuHeight > window.innerHeight
    dropdownStyle.value = {
      right: `${Math.max(8, window.innerWidth - rect.right)}px`,
      ...(openUp
        ? { bottom: `${window.innerHeight - rect.top + 4}px` }
        : { top: `${rect.bottom + 4}px` })
    }
  }
  activeDropdown.value = id
}

// Reboot and resync reach the phone through its own registration. When the
// server can't tell it apart from others on its extension, ask whether to
// send to all of them.
async function signal(row, kind) {
  const call = kind === 'reboot' ? devicesAPI.reboot : devicesAPI.reprovision
  const verb = kind === 'reboot' ? 'Reboot' : 'Resync'
  try {
    const r = await call(row.id)
    toast?.success(r._meta?.message || r.data?.message || `${verb} sent to ${row.mac}`)
  } catch (error) {
    if (error.data?.code === 'ambiguous_registration') {
      const n = error.data.on_lines
      if (!(await askFirst(`${verb} all ${n} of them?\n\n${error.message} Other phones or apps on the same extension will ${kind === 'reboot' ? 'restart or sign in again' : 'fetch their settings too'}.`, `${verb} all`))) return
      try {
        const r = await call(row.id, { all_on_lines: true })
        toast?.success(r._meta?.message || r.data?.message || `${verb} sent`)
      } catch (e2) {
        toast?.error(e2.message, `${verb} failed`)
      }
      return
    }
    toast?.error(error.message, `${verb} failed`)
  }
}

const rebootDevice = async (row) => {
  activeDropdown.value = null
  if (!(await askFirst(`Reboot the phone ${row.mac}? Any call on it ends.`, 'Reboot'))) return
  await signal(row, 'reboot')
}

const reprovision = (row) => signal(row, 'resync')

const deleteDevice = async (row) => {
  activeDropdown.value = null
  if (await askFirst(`Delete device ${row.mac}?`, 'Delete')) {
    try {
      await devicesAPI.delete(row.id)
      toast?.success(`Device ${row.mac} deleted`)
      await fetchDevices()
    } catch (error) {
      toast?.error(error.message, 'Failed to delete device')
    }
  }
}
</script>

<style scoped>
.view-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: var(--spacing-lg);
}

.header-actions {
  display: flex;
  gap: 8px;
}

/* Stats Row */
.stats-row {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 16px;
  margin-bottom: var(--spacing-lg);
}

.stat-card {
  background: white;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  padding: 16px;
  display: flex;
  align-items: center;
  gap: 12px;
}

.stat-icon {
  width: 40px;
  height: 40px;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.stat-icon .icon { width: 20px; height: 20px; }
.stat-icon.online { background: #dcfce7; color: #16a34a; }
.stat-icon.offline { background: #fee2e2; color: #dc2626; }
.stat-icon.ringing { background: #dbeafe; color: #2563eb; }
.stat-icon.total { background: #f3f4f6; color: #4b5563; }

.stat-info {
  display: flex;
  flex-direction: column;
}
.stat-value { font-size: 20px; font-weight: 700; color: var(--text-primary); }
.stat-label { font-size: 12px; color: var(--text-muted); }

/* Filter Bar */
.filter-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: var(--spacing-md);
}

.search-box {
  position: relative;
  flex: 1;
  max-width: 300px;
}

.search-icon {
  position: absolute;
  left: 12px;
  top: 50%;
  transform: translateY(-50%);
  width: 16px;
  height: 16px;
  color: var(--text-muted);
}

.search-input {
  width: 100%;
  padding: 8px 12px 8px 36px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
}

.filter-select {
  padding: 8px 12px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  background: white;
}

/* Table Container: DataTable draws its own card and scrolls sideways
   inside it, so this wrapper only has to let it shrink. */
.table-container {
  min-width: 0;
  max-width: 100%;
}

/* Cell Styles */
.mac-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}

.device-indicator {
  width: 8px;
  height: 8px;
  border-radius: 50%;
}
.device-indicator.registered { background: #22c55e; }
.device-indicator.offline { background: #ef4444; }
.device-indicator.in-call { background: #3b82f6; animation: pulse 1.5s infinite; }

@keyframes pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.5; }
}

.font-mono { font-family: monospace; font-size: 12px; }

.model-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.model-name { font-weight: 500; }
.template-badge {
  font-size: 10px;
  color: var(--text-muted);
  background: var(--bg-app);
  padding: 1px 6px;
  border-radius: 3px;
  display: inline-block;
  width: fit-content;
}

.ext-cell {
  display: flex;
  flex-direction: column;
}
.ext-number { font-weight: 600; font-family: monospace; }
.ext-name { font-size: 11px; color: var(--text-muted); }

.unassigned { color: var(--text-muted); font-style: italic; font-size: 12px; }

.profile-badge {
  display: inline-block;
  padding: 2px 8px;
  border-radius: 12px;
  font-size: 10px;
  font-weight: 600;
  color: white;
  white-space: nowrap;
}

/* Buttons */
.btn-primary {
  background-color: var(--primary-color);
  color: white;
  border: none;
  padding: 8px 16px;
  border-radius: var(--radius-sm);
  font-weight: 500;
  font-size: var(--text-sm);
  cursor: pointer;
  display: flex;
  align-items: center;
  gap: 6px;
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
  display: flex;
  align-items: center;
  gap: 6px;
}
.btn-secondary:hover { border-color: var(--primary-color); color: var(--primary-color); }
.btn-secondary.full-width { width: 100%; justify-content: center; }

.btn-link {
  background: none;
  border: none;
  color: var(--primary-color);
  font-size: var(--text-xs);
  margin-right: 8px;
  cursor: pointer;
  font-weight: 500;
}

.btn-icon {
  background: none;
  border: none;
  cursor: pointer;
  color: var(--text-muted);
  padding: 4px;
}
.btn-icon:hover { color: var(--text-primary); }

.btn-icon-left { width: 14px; height: 14px; }
.icon-sm { width: 16px; height: 16px; }

/* Dropdown */
.dropdown-container {
  position: relative;
  display: inline-block;
}

.dropdown-menu {
  position: fixed;
  background: white;
  border: 1px solid var(--border-color);
  box-shadow: var(--shadow-md);
  border-radius: var(--radius-sm);
  min-width: 140px;
  z-index: 50;
  overflow: hidden;
}

.dropdown-menu button {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  text-align: left;
  padding: 8px 12px;
  border: none;
  background: none;
  font-size: 12px;
  cursor: pointer;
  color: var(--text-main);
}
.dropdown-menu button:hover { background: var(--bg-app); }
.dropdown-menu button.text-bad { color: var(--status-bad); }

.menu-icon { width: 14px; height: 14px; }

.text-muted { color: var(--text-muted); }
.text-xs { font-size: 11px; }

/* Narrow widths: wrap the header and filters, fold the stat cards */
@media (max-width: 1024px) {
  .stats-row { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}

@media (max-width: 640px) {
  .view-header { flex-wrap: wrap; gap: 12px; }
  .search-box { flex-basis: 100%; max-width: none; }
  .filter-select { flex: 1 1 140px; }
}

@media (max-width: 420px) {
  .stats-row { grid-template-columns: minmax(0, 1fr); }
}
</style>
