<template>
  <div class="view-container">
    <div class="view-header">
      <div class="header-content">
        <h2>Speed Dials</h2>
        <p class="text-muted text-sm">Short codes anyone in the company can dial, like *01.</p>
      </div>
      <button class="btn-primary" @click="$router.push('/admin/speed-dials/new')">
        <PlusIcon class="icon-sm" /> New List
      </button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }}</p>

    <!-- Empty State -->
    <div v-else-if="!loading && groups.length === 0" class="empty-state">
      <ZapIcon class="empty-icon" />
      <h3>No Speed Dials Yet</h3>
      <p>Make a list to give the numbers people call often a short code, like *01.</p>
      <button class="btn-primary" @click="$router.push('/admin/speed-dials/new')">Create First List</button>
    </div>

    <!-- Groups Grid -->
    <div v-else-if="!loading" class="groups-grid">
      <div v-for="group in groups" :key="group.id" class="group-card" :class="{ off: !group.enabled }">
        <div class="group-header">
          <div class="group-info">
            <h3>{{ group.name }}</h3>
            <div class="group-meta">
              <span class="prefix-badge">Prefix: {{ group.prefix }}</span>
              <span class="entry-count">{{ group.entries?.length || 0 }} {{ group.entries?.length === 1 ? 'number' : 'numbers' }}</span>
              <button class="status-badge" :class="group.enabled ? 'on' : 'off'" role="switch" :aria-checked="group.enabled"
                :aria-label="group.name" :disabled="busyId === group.id" @click="toggle(group)">{{ group.enabled ? 'On' : 'Off' }}</button>
            </div>
            <p v-if="group.enabled && group.code_off" class="code-off">The {{ group.prefix }} feature code is off, so these don't work. Turn it on under <router-link to="/admin/feature-codes">Feature Codes</router-link>.</p>
          </div>
          <div class="group-actions">
            <button class="btn-icon" @click="$router.push(`/admin/speed-dials/${group.id}`)" title="Edit" :aria-label="`Edit ${group.name}`"><EditIcon class="icon-sm" /></button>
            <button class="btn-icon text-bad" @click="deleteGroup(group)" title="Delete" :aria-label="`Delete ${group.name}`"><TrashIcon class="icon-sm" /></button>
          </div>
        </div>
        
        <div class="entries-list">
          <template v-if="group.entries?.length > 0">
            <div v-for="entry in group.entries" :key="entry.slot" class="entry-row">
              <span class="entry-code">{{ group.prefix }}{{ entry.slot }}</span>
              <span class="entry-label">{{ entry.label }}</span>
              <span class="entry-dest">
                <PhoneIcon class="icon-xs" /> {{ entry.destination }}
              </span>
            </div>
          </template>
          <div v-else class="no-entries">No numbers added yet.</div>
        </div>
      </div>
    </div>

    <!-- Loading State -->
    <div v-else class="loading-state">
      <RefreshCw class="spin" /> Loading...
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import { PlusIcon, ZapIcon, EditIcon, TrashIcon, PhoneIcon, RefreshCw } from 'lucide-vue-next'
import { speedDialsAPI } from '../../services/api'

const toast = inject('toast')

const groups = ref([])
const loading = ref(false)
const loadError = ref('')
const busyId = ref(null)

onMounted(() => loadGroups())

async function loadGroups() {
  loading.value = true
  try {
    const response = await speedDialsAPI.list()
    groups.value = response.data || []
    loadError.value = ''
  } catch (error) {
    loadError.value = error.message || "The speed dials couldn't be loaded."
  } finally {
    loading.value = false
  }
}

async function toggle(group) {
  busyId.value = group.id
  try {
    await speedDialsAPI.update(group.id, { enabled: !group.enabled })
    await loadGroups()
  } catch (error) {
    toast?.error(error.message || "The list couldn't be changed.")
  } finally {
    busyId.value = null
  }
}

async function deleteGroup(group) {
  if (!(await askFirst(`Delete the speed dial list "${group.name}"? Its codes will stop working.`, 'Delete'))) return
  try {
    await speedDialsAPI.delete(group.id)
    await loadGroups()
  } catch (error) {
    toast?.error(error.message || "The list couldn't be deleted.")
  }
}
</script>

<style scoped>
.view-container { padding: 0; }
.view-header { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 24px; }
.view-header h2 { margin: 0 0 4px; }

.btn-primary { display: flex; align-items: center; gap: 6px; background: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.btn-icon { background: none; border: none; cursor: pointer; padding: 6px; color: var(--text-muted); border-radius: 4px; }
.btn-icon:hover { background: var(--bg-app); color: var(--text-primary); }

.empty-state { text-align: center; padding: 60px 20px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
.empty-icon { width: 48px; height: 48px; margin-bottom: 16px; color: var(--text-muted); }
.empty-state h3 { margin: 0 0 8px; }
.empty-state p { color: var(--text-muted); max-width: 320px; margin: 0 auto 24px; }

.loading-state { text-align: center; padding: 60px; color: var(--text-muted); }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }

.groups-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(360px, 1fr)); gap: 20px; }
.group-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow: hidden; }
.group-header { display: flex; justify-content: space-between; align-items: flex-start; padding: 16px; border-bottom: 1px solid var(--border-color); background: var(--bg-app); }
.group-info h3 { margin: 0 0 6px; font-size: 15px; font-weight: 600; }
.group-meta { display: flex; gap: 10px; align-items: center; }
.prefix-badge { font-size: 11px; font-family: monospace; background: #fef3c7; color: #b45309; padding: 2px 8px; border-radius: 4px; font-weight: 600; }
.entry-count { font-size: 12px; color: var(--text-muted); }
.group-actions { display: flex; gap: 4px; }

.entries-list { padding: 8px; max-height: 200px; overflow-y: auto; background: #f8fafc; }
.entry-row { display: flex; align-items: center; gap: 10px; padding: 8px 10px; background: white; border-radius: 6px; margin-bottom: 4px; }
.group-card.off .entries-list { opacity: 0.55; }
.status-badge { border: none; padding: 2px 10px; border-radius: 4px; font-size: 12px; font-weight: 600; cursor: pointer; }
.status-badge.on { background: #dcfce7; color: #15803d; }
.status-badge.off { background: #e2e8f0; color: #475569; }
.code-off { margin: 8px 0 0; font-size: 12px; color: #b45309; }
.form-error { color: #b91c1c; font-size: 13px; margin: 0 0 16px; }
.entry-code { font-family: monospace; font-size: 12px; font-weight: 600; color: var(--text-muted); min-width: 48px; }
.entry-label { flex: 1; font-size: 13px; font-weight: 500; }
.entry-dest { display: flex; align-items: center; gap: 4px; font-size: 12px; color: var(--text-muted); }
.no-entries { text-align: center; padding: 24px; color: var(--text-muted); font-size: 13px; }

/* Modal */

.icon-sm { width: 16px; height: 16px; }
.icon-xs { width: 12px; height: 12px; }
.text-bad { color: #dc2626 !important; }
</style>
