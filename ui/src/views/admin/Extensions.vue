<template>
  <div class="page-content">
    <!-- View Header -->
    <div class="view-header">
      <div class="view-header-content">
        <h1 class="view-header-title">Extensions</h1>
      </div>
      <div class="view-header-actions">
        <button class="btn btn-secondary for-managers" @click="$router.push('/admin/extensions/import')">
          <UploadIcon class="btn-icon" />
          <span>Import</span>
        </button>
        <button class="btn btn-primary" @click="$router.push('/admin/extensions/new')">
          <PlusIcon class="btn-icon" />
          <span>New Extension</span>
        </button>
      </div>
    </div>

    <!-- Filter Bar -->
    <div class="filter-bar">
      <div class="search-box">
        <SearchIcon class="search-box-icon" />
        <input aria-label="Search extensions"
          type="text" 
          v-model="searchQuery" 
          placeholder="Search extensions..." 
          class="search-box-input"
        >
      </div>
      <select aria-label="Profile" v-model="filterProfile" class="filter-select">
        <option value="">All Profiles</option>
        <option v-for="p in profiles" :key="p.id" :value="p.id">{{ p.name }}</option>
      </select>
      <select v-if="allTags.length" v-model="filterTag" class="filter-select" aria-label="Tag">
        <option value="">All Tags</option>
        <option v-for="t in allTags" :key="t" :value="t">{{ t }}</option>
      </select>
      <select v-if="sites.length" v-model="filterSite" class="filter-select" aria-label="Site">
        <option value="">All Sites</option>
        <option v-for="s in sites" :key="s.id" :value="s.id">{{ s.name }}</option>
        <option :value="0">No site</option>
      </select>
      <select aria-label="Status" v-model="filterStatus" class="filter-select">
        <option value="">All Statuses</option>
        <option v-for="s in ['Available', 'On a call', 'Ringing', 'On hold', 'Busy', 'Away', 'Do not disturb']" :key="s" :value="s">{{ s }}</option>
        <option value="none">Nothing signed in</option>
      </select>
      <button class="btn btn-secondary" @click="$router.push('/admin/extension-profiles')">
        <UsersIcon class="btn-icon" />
        <span>Manage Profiles</span>
      </button>
    </div>

    <!-- Data Table -->
    <DataTable 
      :columns="columns" 
      :data="filteredExtensions" 
      :loading="isLoading"
      :filtered="extensions.length > 0"
      empty="Each person or phone gets an extension: a number to call them on, with voicemail and a sign-in of their own."
      add="New Extension"
      @add="$router.push('/admin/extensions/new')"
      actions
      :pagination="true"
      :page-size="15"
    >
      <template #name="{ row }">
        <span>{{ row.name }}</span>
        <span v-if="row.tags.length" class="ext-tags">
          <span v-for="t in row.tags" :key="t" class="ext-tag">{{ t }}</span>
        </span>
      </template>

      <template #profile="{ row }">
        <span v-if="row.profileId" class="profile"><span class="profile-dot" :style="{ background: getProfileColor(row.profileId) }" aria-hidden="true"></span>{{ getProfileName(row.profileId) }}</span>
        <span v-else class="text-muted">None</span>
      </template>
      
      <template #site="{ row }">{{ sites.find((s) => s.id === row.siteId)?.name || '—' }}</template>

      <template #status="{ row }">
        <StatusBadge v-if="row.presence" :status="row.presence.label" :type="row.presence.type" />
        <span v-if="row.note" class="status-note">{{ row.note }}</span>
      </template>
      
      <template #reach="{ row }">
        <span v-if="row.reach.length" class="reach">
          <span v-for="(d, i) in row.reach" :key="i" class="reach-item" :class="{ on: d.online }">
            <span class="reach-dot" aria-hidden="true"></span>{{ d.name }}<span v-if="!d.online" class="reach-off">not signed in</span>
          </span>
        </span>
        <span v-else class="device-text">—</span>
      </template>
      
      <template #actions="{ row }">
        <div class="action-buttons">
          <button 
            class="btn-link"
            @click="$router.push(`/admin/extensions/${row.id}`)"
          >
            Edit
          </button>
          <button 
            class="btn-link"
            @click="quickChangeProfile(row)"
          >
            Profile
          </button>
        </div>
      </template>
    </DataTable>

    <!-- Quick Profile Change Modal -->
    <Teleport to="body">
      <div v-if="showQuickProfile" class="modal-overlay" @click.self="showQuickProfile = false">
        <div class="modal modal-sm">
          <div class="modal-header">
            <h3 class="modal-title">Change Profile: {{ selectedExt?.name }}</h3>
            <button aria-label="Close" class="btn-icon" @click="showQuickProfile = false">
              <XIcon class="icon-sm" />
            </button>
          </div>
          <div class="modal-body">
            <div class="form-group">
              <label for="extensions-select-profile" class="form-label">Select Profile</label>
              <select id="extensions-select-profile" v-model="selectedProfileId" class="input">
                <option value="">No Profile</option>
                <option v-for="p in profiles" :key="p.id" :value="p.id">{{ p.name }}</option>
              </select>
            </div>
          </div>
          <div class="modal-footer">
            <button class="btn btn-secondary" @click="showQuickProfile = false">
              Cancel
            </button>
            <button class="btn btn-primary" @click="applyProfile">
              Apply
            </button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, inject } from 'vue'
import { 
  Search as SearchIcon, 
  X as XIcon, 
  Plus as PlusIcon,
  Upload as UploadIcon,
  Users as UsersIcon
} from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { extensionsAPI, extensionProfilesAPI, sitesAPI } from '@/services/api'
import { loadExtensionStatus, presenceOf } from '@/composables/extensionStatus'

const toast = inject('toast')

// State
const isLoading = ref(false)
const searchQuery = ref('')
const filterProfile = ref('')
const filterStatus = ref('')
const filterTag = ref('')
const filterSite = ref('')
const sites = ref([])

const columns = computed(() => [
  { key: 'extension', label: 'Ext', width: '80px', sortable: true },
  { key: 'name', label: 'Name', sortable: true },
  { key: 'profile', label: 'Profile', width: '140px' },
  ...(sites.value.length ? [{ key: 'site', label: 'Site', width: '120px' }] : []),
  { key: 'status', label: 'Status', width: '140px', sortable: true },
  { key: 'reach', label: 'Phones & apps', width: '220px' },
  { key: 'lastCall', label: 'Last Call', width: '100px' }
])

// Data
const extensions = ref([])
const profiles = ref([])

// Live state by extension id, read again every few seconds
const statuses = ref({})
const lastCalls = ref({})

const rows = computed(() => extensions.value.map(e => {
  const s = statuses.value[e.id]
  const presence = presenceOf(s)
  return {
    ...e,
    presence,
    status: presence?.label || '',
    note: s?.note || '',
    reach: [...(s?.apps || []), ...(s?.phones || [])],
    lastCall: formatLastCall(lastCalls.value[e.id])
  }
}))

const filteredExtensions = computed(() => {
  return rows.value.filter(e => {
    const matchesSearch = !searchQuery.value || 
      e.name.toLowerCase().includes(searchQuery.value.toLowerCase()) ||
      e.extension.includes(searchQuery.value)
    const matchesProfile = !filterProfile.value || e.profileId === parseInt(filterProfile.value)
    const matchesStatus = !filterStatus.value || (filterStatus.value === 'none' ? !e.reach.some(d => d.online) : e.status === filterStatus.value)
    const matchesTag = !filterTag.value || e.tags.includes(filterTag.value)
    const matchesSite = filterSite.value === '' || e.siteId === filterSite.value
    return matchesSite && matchesSearch && matchesProfile && matchesStatus && matchesTag
  })
})

const allTags = computed(() => [...new Set(extensions.value.flatMap(e => e.tags))].sort())

const getProfileName = (id) => profiles.value.find(p => p.id === id)?.name || 'None'
const getProfileColor = (id) => profiles.value.find(p => p.id === id)?.color || '#94a3b8'

// Fetch data
async function fetchProfiles() {
  try {
    const response = await extensionProfilesAPI.list()
    profiles.value = (response.data || []).map(p => ({
      id: p.id,
      name: p.name,
      color: p.color,
      extensionCount: p.extension_count || 0,
      permissions: p.permissions || {}
    }))
  } catch (error) {
    console.error('Failed to load profiles', error)
  }
}

async function fetchExtensions() {
  isLoading.value = true
  try {
    const response = await extensionsAPI.list()
    const data = response.data || []
    extensions.value = data.map(ext => ({
      id: ext.id,
      ext: ext.extension,
      extension: ext.extension,
      name: ext.effective_caller_id_name || ext.display_name || `Ext ${ext.extension}`,
      profileId: ext.profile_id || null,
      siteId: ext.site_id || 0,
      tags: ext.tags || []
    }))
  } catch (error) {
    console.error('Failed to load extensions:', error)
    toast?.error('Failed to load extensions')
  } finally {
    isLoading.value = false
  }
}

async function fetchStatuses(lastCall = false) {
  try {
    const { byId } = await loadExtensionStatus({ lastCall })
    statuses.value = byId
    if (lastCall) lastCalls.value = Object.fromEntries(Object.entries(byId).map(([id, s]) => [id, s.last_call_at]))
  } catch (error) {
    console.error('Failed to load extension status', error)
  }
}

function formatLastCall(dateStr) {
  if (!dateStr) return '—'
  const date = new Date(dateStr)
  const now = new Date()
  const diffMin = Math.floor((now - date) / 60000)
  const diffHours = Math.floor((now - date) / 3600000)
  const diffDays = Math.floor((now - date) / 86400000)
  
  if (diffMin < 1) return 'Now'
  if (diffMin < 60) return `${diffMin}m ago`
  if (diffHours < 24) return `${diffHours}h ago`
  return `${diffDays}d ago`
}

// Quick Profile Change
const showQuickProfile = ref(false)
const selectedExt = ref(null)
const selectedProfileId = ref('')

const quickChangeProfile = (ext) => {
  selectedExt.value = ext
  selectedProfileId.value = ext.profileId || ''
  showQuickProfile.value = true
}

const applyProfile = async () => {
  if (selectedExt.value) {
    try {
      const newProfileId = selectedProfileId.value ? parseInt(selectedProfileId.value) : null
      await extensionsAPI.update(selectedExt.value.id, { profile_id: newProfileId })
      const ext = extensions.value.find(e => e.id === selectedExt.value.id)
      if (ext) ext.profileId = newProfileId
      toast?.success(`Profile updated for extension ${selectedExt.value.extension}`)
    } catch (error) {
      toast?.error('Failed to update profile')
    }
  }
  showQuickProfile.value = false
}

let statusTimer = null
onMounted(() => {
  sitesAPI.list().then((r) => { sites.value = r.data || [] }).catch(() => {})
  Promise.all([fetchExtensions(), fetchProfiles(), fetchStatuses(true)])
  statusTimer = setInterval(() => { if (!document.hidden) fetchStatuses() }, 10000)
})
onUnmounted(() => clearInterval(statusTimer))
</script>

<style scoped>
/* Filter Bar */

.search-box-input {
  width: 100%;
}

.filter-select {
  min-width: 140px;
}

/* Phones and apps */
.reach { display: flex; flex-direction: column; gap: 2px; font-size: var(--text-xs); }
.reach-item { display: inline-flex; align-items: center; gap: 6px; color: var(--text-muted); }
.reach-item.on { color: var(--text-main); }
.reach-dot { width: 6px; height: 6px; border-radius: 50%; background: var(--border-hover); flex-shrink: 0; }
.reach-item.on .reach-dot { background: var(--status-good); }
.reach-off { color: var(--text-muted); }
.reach-off::before { content: '·'; margin-right: 6px; }

/* Profile Badge */
.ext-tags { display: inline-flex; flex-wrap: wrap; gap: 4px; margin-left: 8px; vertical-align: middle; }
.ext-tag { font-size: 11px; line-height: 16px; padding: 0 6px; border-radius: var(--radius-full); border: 1px solid var(--border-color); color: var(--text-muted); }

.profile { display: inline-flex; align-items: center; gap: 6px; }
.profile-dot { width: 8px; height: 8px; border-radius: 50%; }

.device-text {
  font-family: var(--font-mono);
  font-size: var(--text-xs);
  color: var(--text-secondary);
}

/* Action Buttons */
.action-buttons {
  display: flex;
  gap: 12px;
  justify-content: flex-end;
}

.icon-sm {
  width: 16px;
  height: 16px;
}

/* Mobile Responsive */
@media (max-width: 768px) {
  
  .filter-select {
    width: 100%;
  }
}
.status-note { display: block; margin-top: 2px; font-size: 12px; color: var(--text-muted); overflow-wrap: anywhere; }
</style>
