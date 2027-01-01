<template>
  <div class="page-content">
    <!-- View Header -->
    <div class="view-header">
      <div class="view-header-content">
        <h1 class="view-header-title">Tenants</h1>
        <p class="view-header-subtitle">Manage multi-tenant environments, limits, and resource allocation</p>
      </div>
      <div class="view-header-actions">
        <button class="btn btn-secondary" @click="$router.push('/system/tenants/import')">
          <UploadIcon class="btn-icon" />
          <span>Import Tenant</span>
        </button>
        <button class="btn btn-primary" @click="$router.push('/system/tenants/new')">
          <PlusIcon class="btn-icon" />
          <span>Create Tenant</span>
        </button>
      </div>
    </div>

    <!-- Filter Bar -->
    <div class="filter-bar">
      <div class="search-box">
        <SearchIcon class="search-box-icon" />
        <input aria-label="Search tenants"
          type="text" 
          v-model="searchQuery" 
          placeholder="Search tenants..." 
          class="search-box-input"
        >
      </div>
      <select aria-label="Status" v-model="filterStatus" class="filter-select">
        <option value="">All Statuses</option>
        <option value="active">Active</option>
        <option value="suspended">Suspended</option>
      </select>
    </div>

    <!-- Data Table -->
    <DataTable 
      :columns="columns" 
      :data="filteredTenants" 
      :loading="loading"
      :filtered="tenants.length > 0"
      empty="A tenant is one customer or company, with its own extensions, numbers and admins."
      add="New Tenant"
      @add="$router.push('/system/tenants/new')"
      actions
      :pagination="true"
      :page-size="10"
    >
      <template #status="{ value }">
        <StatusBadge :status="value" />
      </template>
      
      <template #usage="{ row }">
        <div class="usage-cell">
          <div class="usage-row">
            <span class="usage-label">Extensions</span>
            <span class="usage-value">{{ row.usage.extensions }} / {{ row.usage.extension_limit < 0 ? 'No limit' : row.usage.extension_limit }}</span>
          </div>
          <div class="usage-row">
            <span class="usage-label">Recordings</span>
            <span class="usage-value">{{ size(row.usage.recordings.used_bytes) }} / {{ row.usage.recordings.limit_bytes < 0 ? 'No limit' : size(row.usage.recordings.limit_bytes) }}</span>
          </div>
        </div>
      </template>
      
      <template #actions="{ row }">
        <div class="action-buttons">
          <button class="btn-icon" @click="$router.push(`/system/tenants/${row.id}`)" title="Manage tenant">
            <SettingsIcon class="icon-sm" />
          </button>
          <button class="btn-icon" @click="impersonate(row)" title="Manage this tenant" :aria-label="`Manage ${row.name}`">
            <EyeIcon class="icon-sm" />
          </button>
        </div>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { systemAPI } from '../../services/api'
import { 
  Plus as PlusIcon, 
  Upload as UploadIcon,
  Search as SearchIcon,
  Settings as SettingsIcon,
  Eye as EyeIcon
} from 'lucide-vue-next'
import { useRouter } from 'vue-router'
import { useServers } from '@/composables/useServers'
import { setTenant } from '../../services/tenantContext'

const { servers, loadServers } = useServers()
loadServers()
const columns = computed(() => [
  { key: 'name', label: 'Tenant Name', sortable: true },
  { key: 'domain', label: 'SIP Domain', sortable: true },
  ...(servers.value.length ? [{ key: 'server', label: 'Server', sortable: true }] : []),
  { key: 'usage', label: 'Resource Usage' },
  { key: 'status', label: 'Status', width: '120px', sortable: true }
])

const toast = inject('toast')
const tenants = ref([])
const searchQuery = ref('')
const filterStatus = ref('')
const loading = ref(true)

const filteredTenants = computed(() => {
  return tenants.value.filter(t => {
    const matchesSearch = !searchQuery.value || 
      t.name.toLowerCase().includes(searchQuery.value.toLowerCase()) ||
      t.domain.toLowerCase().includes(searchQuery.value.toLowerCase())
    
    const matchesStatus = !filterStatus.value || 
      t.status.toLowerCase() === filterStatus.value.toLowerCase()
    
    return matchesSearch && matchesStatus
  })
})

const size = (bytes) => {
  const gb = bytes / 2 ** 30
  return gb >= 1 ? `${+gb.toFixed(1)} GB` : `${+(bytes / 2 ** 20).toFixed(1)} MB`
}

const loadTenants = async () => {
  loading.value = true
  try {
    const response = await systemAPI.listTenants({ usage: true })
    const data = response.data || []
    tenants.value = data.map(t => ({
      id: t.id,
      name: t.name,
      domain: t.domain || '',
      server: t.server || '',
      usage: t.usage,
      status: t.enabled !== false ? 'Active' : 'Suspended'
    }))
  } catch (e) {
    console.error('Failed to load tenants:', e)
    toast?.error(e.data?.error || e.message, 'Failed to load tenants')
  } finally {
    loading.value = false
  }
}

const router = useRouter()

const impersonate = (tenant) => {
  setTenant(tenant.id, tenant.name)
  router.push(`/t/${tenant.id}/admin`)
}

onMounted(loadTenants)
</script>

<style scoped>
/* Filter Bar Customization */
.filter-bar {
  display: flex;
  gap: var(--spacing-3);
  margin-bottom: var(--spacing-6);
  flex-wrap: wrap;
}

.search-box {
  position: relative;
  flex: 1;
  min-width: 240px;
  max-width: 360px;
}

.search-box-icon {
  position: absolute;
  left: var(--spacing-3);
  top: 50%;
  transform: translateY(-50%);
  width: 16px;
  height: 16px;
  color: var(--text-muted);
  pointer-events: none;
}

.search-box-input {
  width: 100%;
  padding: var(--spacing-2) var(--spacing-3) var(--spacing-2) var(--spacing-8);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  font-size: var(--text-sm);
  background: var(--bg-card);
  transition: all var(--transition-fast);
}

.search-box-input:focus {
  border-color: var(--border-focus);
  box-shadow: 0 0 0 3px var(--primary-light);
  outline: none;
}

.filter-select {
  padding: var(--spacing-2) var(--spacing-3);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  font-size: var(--text-sm);
  background: var(--bg-card);
  min-width: 140px;
  cursor: pointer;
  transition: all var(--transition-fast);
}

.filter-select:focus {
  border-color: var(--border-focus);
  box-shadow: 0 0 0 3px var(--primary-light);
  outline: none;
}

/* Usage Cell */
.usage-cell {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-1);
}

.usage-row {
  display: flex;
  justify-content: space-between;
  gap: var(--spacing-4);
  font-size: var(--text-xs);
}

.usage-label {
  color: var(--text-muted);
}

.usage-value {
  color: var(--text-primary);
  font-weight: var(--font-medium);
  font-family: var(--font-mono);
}

/* Action Buttons */
.action-buttons {
  display: flex;
  gap: var(--spacing-1);
  justify-content: flex-end;
}

.icon-sm {
  width: 16px;
  height: 16px;
}

/* Mobile Responsive */
@media (max-width: 768px) {
  .filter-bar {
    flex-direction: column;
  }
  
  .search-box {
    max-width: none;
  }
  
  .filter-select {
    width: 100%;
  }
  
  .usage-cell {
    gap: var(--spacing-0-5);
  }
}

@media (max-width: 480px) {
  .action-buttons {
    flex-direction: column;
    gap: var(--spacing-1);
  }
  
  .action-buttons .btn-icon {
    width: 32px;
    height: 32px;
  }
}
</style>
