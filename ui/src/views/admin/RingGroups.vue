<template>
  <div class="ring-groups-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Ring Groups</h2>
        <p>One number that rings several extensions. To hold callers in line, use a queue.</p>
      </div>
      <div class="header-actions">
        <button class="btn-primary" @click="$router.push('/admin/ring-groups/new')">
          <PlusIcon class="btn-icon" /> New Ring Group
        </button>
      </div>
    </div>


    <!-- Filter & Search -->
    <div class="toolbar">
      <div class="search-box">
        <SearchIcon class="search-icon" />
        <input v-model="searchQuery" aria-label="Search ring groups" placeholder="Search ring groups..." class="search-input" />
      </div>
    </div>

    <!-- Ring Groups Table -->
    <div class="table-container">
      <DataTable :columns="columns" :data="filteredGroups" actions
      :loading="loading" :filtered="ringGroups.length > 0" empty="A ring group is one number that rings several extensions, together or in turn." add="New Ring Group" @add="$router.push('/admin/ring-groups/new')">
        <template #name="{ value, row }">
          <div class="name-cell">
            <strong>{{ value }}</strong>
            <span v-if="row.protected" class="protected-badge">System</span>
          </div>
        </template>

        <template #extension="{ value }">
          <code class="ext-badge">{{ value || '—' }}</code>
        </template>

        <template #strategy="{ value }">
          <span class="strategy-pill">{{ formatStrategy(value) }}</span>
        </template>

        <template #members="{ value }">
          <span class="member-count">{{ value }} members</span>
        </template>

        <template #status="{ value }">
          <span class="status-badge" :class="value ? 'enabled' : 'disabled'">
            {{ value ? 'Active' : 'Inactive' }}
          </span>
        </template>

        <template #actions="{ row }">
          <button class="btn-link" @click="$router.push(`/admin/ring-groups/${row.id}`)">Edit</button>
          <button class="btn-link danger" @click="confirmDelete(row)" :disabled="row.protected">Delete</button>
        </template>
      </DataTable>
    </div>

    <!-- Delete Confirmation -->
    <div v-if="showDeleteModal" class="modal-overlay" @click.self="showDeleteModal = false">
      <div class="modal-card modal-sm">
        <div class="modal-header danger">
          <h3>Delete Ring Group</h3>
        </div>
        <div class="modal-body">
          <p>Are you sure you want to delete <strong>{{ deleteTarget?.name }}</strong>?</p>
          <p v-if="deleteUsage" class="delete-usage">{{ deleteUsage }}</p>
          <p class="text-muted">This action cannot be undone.</p>
        </div>
        <div class="modal-footer">
          <button class="btn-secondary" @click="showDeleteModal = false">Cancel</button>
          <button class="btn-danger" @click="deleteGroup" :disabled="deleting">
            {{ deleting ? 'Deleting...' : 'Delete' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import {
  Plus as PlusIcon,
  Search as SearchIcon
} from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import { ringGroupsAPI } from '../../services/api'
import { usedByText } from '../../services/destinations'

const toast = inject('toast')

const ringGroups = ref([])
const loading = ref(false)
const searchQuery = ref('')
const showDeleteModal = ref(false)
const deleting = ref(false)
const deleteTarget = ref(null)
const deleteUsage = ref('')

const columns = [
  { key: 'name', label: 'Name' },
  { key: 'extension', label: 'Extension', width: '120px' },
  { key: 'strategy', label: 'Strategy', width: '140px' },
  { key: 'members', label: 'Members', width: '120px' },
  { key: 'status', label: 'Status', width: '100px' },
]

onMounted(() => loadData())

async function loadData() {
  loading.value = true
  try {
    const response = await ringGroupsAPI.list()
    ringGroups.value = (response.data || []).map(g => ({
      id: g.id,
      name: g.name,
      extension: g.extension,
      strategy: g.strategy || 'simultaneous',
      members: g.destinations?.length || 0,
      status: g.enabled !== false,
      protected: g.is_system
    }))
  } catch (error) {
    toast?.error(error.message || 'Failed to load ring groups')
    ringGroups.value = []
  } finally {
    loading.value = false
  }
}

const filteredGroups = computed(() => {
  if (!searchQuery.value) return ringGroups.value
  const q = searchQuery.value.toLowerCase()
  return ringGroups.value.filter(g =>
    g.name.toLowerCase().includes(q) ||
    (g.extension && g.extension.includes(q))
  )
})


function formatStrategy(strategy) {
  const labels = {
    simultaneous: 'Ring All',
    sequence: 'Sequential',
    enterprise: 'Enterprise',
    rollover: 'Rollover',
    'round-robin': 'Round Robin',
    random: 'Random'
  }
  return labels[strategy] || strategy
}

function confirmDelete(row) {
  if (row.protected) return
  deleteTarget.value = row
  deleteUsage.value = ''
  showDeleteModal.value = true
  usedByText('ring_group', row.extension || row.id).then((text) => {
    if (deleteTarget.value === row) deleteUsage.value = text
  })
}

async function deleteGroup() {
  deleting.value = true
  try {
    await ringGroupsAPI.delete(deleteTarget.value.id)
    toast?.success('Ring group deleted')
    showDeleteModal.value = false
    await loadData()
  } catch (error) {
    toast?.error(error.message || 'Failed to delete ring group')
  } finally {
    deleting.value = false
  }
}
</script>

<style scoped>
.ring-groups-page { padding: 0; }

.toolbar { display: flex; gap: 12px; margin-bottom: 16px; }
.search-input { width: 100%; }

.name-cell { display: flex; align-items: center; gap: 8px; }
.protected-badge { font-size: 9px; background: #f1f5f9; color: #64748b; padding: 2px 6px; border-radius: 3px; }
.ext-badge { font-family: var(--font-mono); font-weight: 600; }
.strategy-pill { font-size: 11px; background: #f1f5f9; padding: 3px 8px; border-radius: 4px; }
.member-count { font-size: 12px; color: var(--text-muted); }
.status-badge { padding: 4px 8px; border-radius: 4px; font-size: 10px; font-weight: 700; }
.status-badge.enabled { background: #dcfce7; color: #16a34a; }
.status-badge.disabled { background: #f1f5f9; color: #94a3b8; }

.btn-link {
  margin-right: 8px;
}

/* Modal */
.modal-card { width: 90%; max-width: 480px; }
.modal-card.modal-sm { max-width: 400px; }
.modal-header.danger { background: #fef2f2; border-bottom-color: #fecaca; }
.modal-header.danger h3 { color: #dc2626; }
.text-muted { color: var(--text-muted); }
.delete-usage { color: var(--status-bad); font-size: 13px; }
</style>
