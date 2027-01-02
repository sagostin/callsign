<template>
  <div class="paging-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Paging</h2>
        <p>The phones of a page group answer by themselves, on speaker.</p>
      </div>
      <div class="header-actions">
        <button class="btn-primary" @click="$router.push('/admin/paging/new')">
          <PlusIcon class="btn-icon" /> New Page Group
        </button>
      </div>
    </div>


    <!-- Filter & Search -->
    <div class="toolbar">
      <div class="search-box">
        <SearchIcon class="search-icon" />
        <input v-model="searchQuery" placeholder="Search page groups..." aria-label="Search page groups" class="search-input" />
      </div>
    </div>

    <!-- Page Groups Table -->
    <div class="table-container">
      <DataTable :columns="columns" :data="filteredGroups" actions
      :loading="loading" :filtered="pageGroups.length > 0" empty="Dial a page group's number to speak through the speakers of all its phones." add="New Page Group" @add="$router.push('/admin/paging/new')">
        <template #name="{ value, row }">
          <div class="name-cell">
            <strong>{{ value }}</strong>
            <span v-if="row.description" class="description-text">{{ row.description }}</span>
          </div>
        </template>

        <template #extension="{ value }">
          <code class="ext-badge">{{ value || '—' }}</code>
        </template>

        <template #members="{ value }">
          <span class="member-count">{{ value }}</span>
        </template>

        <template #status="{ value }">
          <span class="status-badge" :class="value ? 'enabled' : 'disabled'">
            {{ value ? 'Active' : 'Inactive' }}
          </span>
        </template>

        <template #actions="{ row }">
          <button class="btn-link" @click="$router.push(`/admin/paging/${row.id}`)">Edit</button>
          <button class="btn-link danger" @click="confirmDelete(row)">Delete</button>
        </template>
      </DataTable>
    </div>

    <!-- Delete Confirmation -->
    <div v-if="showDeleteModal" class="modal-overlay" @click.self="showDeleteModal = false">
      <div class="modal-card modal-sm">
        <div class="modal-header danger">
          <h3>Delete Page Group</h3>
        </div>
        <div class="modal-body">
          <p>Are you sure you want to delete <strong>{{ deleteTarget?.name }}</strong>?</p>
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
import { pagingAPI } from '../../services/api'

const toast = inject('toast')

const pageGroups = ref([])
const loading = ref(false)
const searchQuery = ref('')
const showDeleteModal = ref(false)
const deleting = ref(false)
const deleteTarget = ref(null)

const columns = [
  { key: 'name', label: 'Name' },
  { key: 'extension', label: 'Number', width: '120px' },
  { key: 'members', label: 'Phones' },
  { key: 'status', label: 'Status', width: '100px' },
]

// "1001, 1002, 1100-1199 and 4 more"
const memberText = (list) => {
  const names = list.map(d => d.destination)
  if (!names.length) return 'None'
  return names.slice(0, 4).join(', ') + (names.length > 4 ? ` and ${names.length - 4} more` : '')
}

onMounted(() => loadData())

async function loadData() {
  loading.value = true
  try {
    const response = await pagingAPI.list()
    pageGroups.value = (response.data || []).map(g => ({
      id: g.id,
      name: g.name,
      extension: g.extension,
      description: g.description,
      members: memberText(g.destinations || []),
      status: g.enabled !== false,
      raw: g
    }))
  } catch (error) {
    toast?.error(error.message || 'Failed to load page groups')
    pageGroups.value = []
  } finally {
    loading.value = false
  }
}

const filteredGroups = computed(() => {
  if (!searchQuery.value) return pageGroups.value
  const q = searchQuery.value.toLowerCase()
  return pageGroups.value.filter(g =>
    g.name.toLowerCase().includes(q) ||
    (g.extension && g.extension.includes(q))
  )
})


function confirmDelete(row) {
  deleteTarget.value = row
  showDeleteModal.value = true
}

async function deleteGroup() {
  deleting.value = true
  try {
    await pagingAPI.delete(deleteTarget.value.id)
    toast?.success('Page group deleted')
    showDeleteModal.value = false
    await loadData()
  } catch (error) {
    toast?.error(error.message || 'Failed to delete page group')
  } finally {
    deleting.value = false
  }
}
</script>

<style scoped>
.paging-page { padding: 0; }

.toolbar { display: flex; gap: 12px; margin-bottom: 16px; }
.search-input { width: 100%; }

.name-cell { display: flex; flex-direction: column; gap: 2px; }
.description-text { font-size: 11px; color: var(--text-muted); }
.ext-badge { font-family: var(--font-mono); font-weight: 600; }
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
</style>
