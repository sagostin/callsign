<template>
  <div class="view-container">
    <div class="view-header">
      <div class="header-content">
        <h2>Speed Dials</h2>
        <p class="text-muted text-sm">Short codes anyone in the company can dial, like *01.</p>
      </div>
      <button class="btn-primary" @click="openCreateModal">
        <PlusIcon class="icon-sm" /> New List
      </button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }}</p>

    <!-- Empty State -->
    <div v-else-if="!loading && groups.length === 0" class="empty-state">
      <ZapIcon class="empty-icon" />
      <h3>No Speed Dials Yet</h3>
      <p>Make a list to give the numbers people call often a short code, like *01.</p>
      <button class="btn-primary" @click="openCreateModal">Create First List</button>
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
            <button class="btn-icon" @click="editGroup(group)" title="Edit" aria-label="Edit"><EditIcon class="icon-sm" /></button>
            <button class="btn-icon text-bad" @click="deleteGroup(group)" title="Delete" aria-label="Delete"><TrashIcon class="icon-sm" /></button>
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

    <!-- Modal -->
    <div v-if="showModal" class="modal-overlay" @click.self="closeModal">
      <div class="modal-card">
        <div class="modal-header">
          <h3>{{ isEditing ? 'Edit Speed Dial List' : 'New Speed Dial List' }}</h3>
          <button class="btn-icon" aria-label="Close" @click="closeModal"><X class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <div class="form-group">
            <label for="sd-name">Name</label>
            <input id="sd-name" v-model="form.name" class="input-field" placeholder="e.g. Executive Directory">
          </div>
          <div class="form-group">
            <label for="sd-prefix">Prefix</label>
            <input id="sd-prefix" v-model="form.prefix" class="input-field" placeholder="e.g. *0">
            <span class="input-hint">Starts with * or #. People dial it and then the slot: *0 and slot 12 is *012.</span>
          </div>
          <div class="form-group">
            <label for="sd-description">Description</label>
            <input id="sd-description" v-model="form.description" class="input-field" placeholder="Optional description">
          </div>

          <div class="divider"></div>

          <div class="entries-section">
            <div class="section-header">
              <h4>Numbers</h4>
              <button class="btn-secondary small" @click="addEntry">+ Add Number</button>
            </div>
            <div class="entry-form-list">
              <div v-for="(entry, idx) in form.entries" :key="idx" class="entry-form-row">
                <input v-model.number="entry.slot" type="number" class="input-field slot-input" aria-label="Slot" placeholder="#" min="0" max="999">
                <input v-model="entry.label" class="input-field label-input" aria-label="Name" placeholder="Name">
                <input v-model="entry.destination" class="input-field dest-input" aria-label="Number or extension" placeholder="Number or extension">
                <button class="btn-icon text-bad" aria-label="Remove" @click="removeEntry(idx)"><TrashIcon class="icon-sm" /></button>
              </div>
            </div>
          </div>
        </div>
        <p v-if="formError" class="form-error in-modal" role="alert">{{ formError }}</p>
        <div class="modal-actions">
          <button class="btn-secondary" @click="closeModal">Cancel</button>
          <button class="btn-primary" @click="saveGroup" :disabled="saving || !form.name || !form.prefix">
            {{ saving ? 'Saving…' : isEditing ? 'Save Changes' : 'Create List' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted, inject } from 'vue'
import { PlusIcon, ZapIcon, EditIcon, TrashIcon, PhoneIcon, X, RefreshCw } from 'lucide-vue-next'
import { speedDialsAPI } from '../../services/api'

const toast = inject('toast')

const groups = ref([])
const loading = ref(false)
const showModal = ref(false)
const isEditing = ref(false)
const editingId = ref(null)
const form = ref({
  name: '',
  prefix: '',
  description: '',
  entries: []
})

const loadError = ref('')
const formError = ref('')
const saving = ref(false)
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

function openCreateModal() {
  // *0 is the speed dial code every tenant starts with.
  form.value = { name: '', prefix: groups.value.length ? '' : '*0', description: '', entries: [] }
  formError.value = ''
  isEditing.value = false
  editingId.value = null
  showModal.value = true
}

function editGroup(group) {
  form.value = {
    name: group.name,
    prefix: group.prefix,
    description: group.description || '',
    entries: (group.entries || []).map(e => ({ ...e }))
  }
  formError.value = ''
  isEditing.value = true
  editingId.value = group.id
  showModal.value = true
}

function closeModal() {
  showModal.value = false
}

function addEntry() {
  const nextSlot = Math.max(0, ...form.value.entries.map(e => Number(e.slot) || 0)) + 1
  form.value.entries.push({ slot: nextSlot, label: '', destination: '' })
}

function removeEntry(idx) {
  form.value.entries.splice(idx, 1)
}

async function saveGroup() {
  // Rows left blank are dropped; the server says what's wrong with the rest.
  const entries = form.value.entries.filter(e => e.label?.trim() || e.destination?.trim())
  if (entries.some(e => !Number.isInteger(e.slot))) {
    formError.value = 'Give every number a slot.'
    return
  }
  const payload = {
    name: form.value.name,
    prefix: form.value.prefix,
    description: form.value.description,
    entries
  }
  saving.value = true
  formError.value = ''
  try {
    await (isEditing.value ? speedDialsAPI.update(editingId.value, payload) : speedDialsAPI.create(payload))
    closeModal()
    await loadGroups()
  } catch (error) {
    formError.value = error.message || "The list couldn't be saved."
  } finally {
    saving.value = false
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
  if (!confirm(`Delete the speed dial list "${group.name}"? Its codes will stop working.`)) return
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
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.btn-secondary.small { padding: 6px 12px; font-size: 12px; }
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
.form-error.in-modal { margin: 0; padding: 0 20px 14px; }
.entry-code { font-family: monospace; font-size: 12px; font-weight: 600; color: var(--text-muted); min-width: 48px; }
.entry-label { flex: 1; font-size: 13px; font-weight: 500; }
.entry-dest { display: flex; align-items: center; gap: 4px; font-size: 12px; color: var(--text-muted); }
.no-entries { text-align: center; padding: 24px; color: var(--text-muted); font-size: 13px; }

/* Modal */
.modal-overlay { position: fixed; inset: 0; z-index: 100; display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,0.5); padding: 24px; }
.modal-card { background: white; border-radius: var(--radius-md); width: 100%; max-width: 560px; max-height: 90vh; display: flex; flex-direction: column; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; font-size: 16px; }
.modal-body { padding: 20px; overflow-y: auto; flex: 1; }
.modal-actions { display: flex; justify-content: flex-end; gap: 12px; padding: 16px 20px; border-top: 1px solid var(--border-color); }

.form-group { margin-bottom: 16px; }
.form-group label { display: block; font-size: 12px; font-weight: 600; color: var(--text-muted); margin-bottom: 6px; text-transform: uppercase; }
.input-field { width: 100%; padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; }
.input-hint { font-size: 11px; color: var(--text-muted); margin-top: 4px; display: block; }

.divider { height: 1px; background: var(--border-color); margin: 20px 0; }
.section-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 12px; }
.section-header h4 { margin: 0; font-size: 14px; }

.entry-form-list { display: flex; flex-direction: column; gap: 8px; }
.entry-form-row { display: flex; gap: 8px; align-items: center; }
.slot-input { width: 60px; flex-shrink: 0; text-align: center; }
.label-input { flex: 1; }
.dest-input { flex: 1; }

.icon-sm { width: 16px; height: 16px; }
.icon-xs { width: 12px; height: 12px; }
.text-bad { color: #dc2626 !important; }
</style>
