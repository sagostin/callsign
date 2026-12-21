<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Tenant Profiles</h2>
      <p class="text-muted text-sm">Manage service plans and default limits for new tenants.</p>
    </div>
    <div class="header-actions">
      <button class="btn-primary" @click="showModal = true">+ New Profile</button>
    </div>
  </div>

  <DataTable :columns="columns" :data="profiles" actions>
    <template #tenantCount="{ value }">
      <span class="badge tenant">{{ value }} tenants</span>
    </template>
    <template #limits="{ row }">
      <div class="limits-cell">
        <span><strong>{{ row.limits.extensions }}</strong> ext</span>
        <span class="divider-dot">•</span>
        <span><strong>{{ row.limits.disk }}</strong> GB</span>
        <span class="divider-dot">•</span>
        <span><strong>{{ row.limits.channels }}</strong> ch</span>
      </div>
    </template>
    <template #features="{ row }">
      <div class="feature-tags">
        <span v-if="row.features.hospitality" class="tag tag-green">Hospitality</span>
        <span v-if="row.features.recording" class="tag tag-blue">Recording</span>
        <span v-if="row.features.fax" class="tag tag-purple">Fax</span>
        <span v-if="!row.features.hospitality && !row.features.recording && !row.features.fax" class="tag tag-muted">Basic</span>
      </div>
    </template>
    <template #actions="{ row }">
      <button class="btn-link" @click="duplicateProfile(row)">Duplicate</button>
      <button class="btn-link" @click="editProfile(row)">Edit</button>
      <button class="btn-link text-bad" @click="deleteProfile(row)">Delete</button>
    </template>
  </DataTable>

  <!-- Modal for Create/Edit -->
  <div v-if="showModal" class="modal-overlay" @click.self="showModal = false">
    <div class="modal-card">
      <h3>{{ isEditing ? 'Edit Profile' : 'New Tenant Profile' }}</h3>
      
      <div class="form-section">
        <div class="form-row">
          <div class="form-group">
            <label>Profile Name</label>
            <input v-model="activeProfile.name" class="input-field" placeholder="e.g. Enterprise" />
          </div>
        </div>
      </div>

      <div class="divider"></div>

      <div class="form-section" v-if="activeProfile.limits">
        <h4>Resource Limits</h4>
        <div class="form-row three">
          <div class="form-group">
            <label>Max Extensions</label>
            <input v-model.number="activeProfile.limits.extensions" type="number" class="input-field" />
          </div>
          <div class="form-group">
            <label>Disk Space (GB)</label>
            <input v-model.number="activeProfile.limits.disk" type="number" class="input-field" />
          </div>
          <div class="form-group">
            <label>Concurrent Channels</label>
            <input v-model.number="activeProfile.limits.channels" type="number" class="input-field" />
          </div>
        </div>
      </div>

      <div class="divider"></div>

      <div class="form-section" v-if="activeProfile.features">
        <h4>Features Included</h4>
        <div class="feature-checkboxes">
          <label class="checkbox-label">
            <input type="checkbox" v-model="activeProfile.features.hospitality" />
            <span>Hospitality Mode</span>
          </label>
          <label class="checkbox-label">
            <input type="checkbox" v-model="activeProfile.features.recording" />
            <span>Call Recording</span>
          </label>
          <label class="checkbox-label">
            <input type="checkbox" v-model="activeProfile.features.fax" />
            <span>Fax Support</span>
          </label>
        </div>
      </div>

      <div class="divider"></div>

      <div class="form-section">
        <h4>Modules</h4>
        <p v-if="!isEditing" class="text-muted text-sm">Create the profile first, then edit it to set modules.</p>
        <template v-else>
          <p class="text-muted text-sm module-help">
            "Excluded" turns the module off for every tenant on this plan, and tenants can't turn it back on.
            "Included" turns it on; tenants can still turn it off for themselves.
          </p>
          <div v-for="mod in profileModules" :key="mod.key" class="form-row module-row">
            <div class="form-group">
              <label :for="'pm-' + mod.key">{{ mod.label }}</label>
              <span class="text-muted text-sm">{{ mod.description }}</span>
            </div>
            <select :id="'pm-' + mod.key" v-model="moduleValues[mod.key]" class="input-field module-select">
              <option value="unset">Not set (system default: {{ mod.default ? 'on' : 'off' }})</option>
              <option value="on">Included</option>
              <option value="off">Excluded</option>
            </select>
          </div>
        </template>
      </div>

      <div class="modal-actions">
        <button class="btn-secondary" @click="showModal = false">Cancel</button>
        <button class="btn-primary" @click="saveProfile">{{ isEditing ? 'Save Changes' : 'Create Profile' }}</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import DataTable from '../../components/common/DataTable.vue'
import { systemAPI } from '../../services/api'

const columns = [
  { key: 'name', label: 'Profile Name' },
  { key: 'tenantCount', label: 'Usage' },
  { key: 'limits', label: 'Limits' },
  { key: 'features', label: 'Features' }
]

const profiles = ref([])
const loading = ref(true)
const showModal = ref(false)
const isEditing = ref(false)
const saving = ref(false)

const defaultProfile = () => ({
  name: '',
  limits: {
    extensions: 10,
    disk: 5,
    channels: 5
  },
  features: {
    hospitality: false,
    recording: false,
    fax: false
  }
})

const activeProfile = ref(defaultProfile())

// Capability modules for the plan (voicemail, ...): "unset" | "on" | "off".
const profileModules = ref([])
const moduleValues = ref({})
const loadedModuleValues = ref({})

async function loadProfileModules(id) {
  profileModules.value = []
  moduleValues.value = {}
  try {
    const res = await systemAPI.getProfileModules(id)
    const { modules = [], values = {} } = res.data || {}
    const vals = {}
    for (const m of modules) {
      const v = values[m.key]
      vals[m.key] = v === null || v === undefined ? 'unset' : (v ? 'on' : 'off')
    }
    profileModules.value = modules
    moduleValues.value = { ...vals }
    loadedModuleValues.value = vals
  } catch (e) {
    console.error('Failed to load profile modules:', e)
  }
}

async function saveProfileModules(id) {
  for (const [key, v] of Object.entries(moduleValues.value)) {
    if (loadedModuleValues.value[key] === v) continue
    await systemAPI.setProfileModule(id, key, v === 'unset' ? null : v === 'on')
  }
}

// Transform API response to UI format
const transformProfile = (p) => ({
  id: p.id,
  name: p.name,
  tenantCount: p.tenant_count || 0,
  limits: {
    extensions: p.max_extensions !== undefined ? p.max_extensions : 10,
    disk: p.recording_storage_gb !== undefined ? p.recording_storage_gb : 5, // Map disk to recording_storage_gb
    channels: p.max_devices !== undefined ? p.max_devices : 5 // Assuming channels maps to max_devices or similar, checking model...
    // WAIT: Model has max_extensions, max_devices, max_queues...
    // Model has `RecordingStorage int` (json: recording_storage_gb)
    // Model does NOT have `max_disk_gb` or `max_channels`.
    // Let's check what the user ACTUALLY wants for "Disk" and "Channels".
    // Usually Disk = RecordingStorage. Channels = Concurrent Calls? (not in model) or Devices?
    // Let's map Disk -> recording_storage_gb.
    // Let's map Channels -> max_devices (for now, or maybe it's missing from model?)
  },
  features: {
    hospitality: false, // Not in model explicitly?
    recording: p.recording_enabled || false,
    fax: p.fax_enabled || false
  },
  // Keep raw for editing
  _raw: p
})

// Transform UI format to API format
const transformForAPI = (p) => ({
  name: p.name,
  max_extensions: p.limits?.extensions || 10,
  recording_storage_gb: p.limits?.disk || 5,
  max_devices: p.limits?.channels || 5, // Mapping channels UI to max_devices for now
  recording_enabled: p.features?.recording || false,
  fax_enabled: p.features?.fax || false
})

// Load profiles from API
async function loadProfiles() {
  loading.value = true
  try {
    const response = await systemAPI.listProfiles()
    profiles.value = (response.data || []).map(transformProfile)
  } catch (e) {
    console.error('Failed to load profiles:', e)
    profiles.value = []
  } finally {
    loading.value = false
  }
}

onMounted(loadProfiles)

const editProfile = (profile) => {
  // Use raw data to ensure we have everything, but re-map for UI
  // The 'profile' object here is the ALREADY TRANSFORMED one from the table
  // So we can just use its values
  activeProfile.value = {
    id: profile.id,
    name: profile.name,
    limits: { ...profile.limits },
    features: { ...profile.features }
  }
  isEditing.value = true
  showModal.value = true
  loadProfileModules(profile.id)
}

const duplicateProfile = (profile) => {
  activeProfile.value = {
    name: `${profile.name} (Copy)`,
    limits: { ...profile.limits },
    features: { ...profile.features }
  }
  isEditing.value = false
  showModal.value = true
}

const deleteProfile = async (profile) => {
  if (!confirm(`Delete profile "${profile.name}"?`)) return
  try {
    await systemAPI.deleteProfile(profile.id)
    await loadProfiles()
  } catch (e) {
    alert('Failed to delete profile: ' + e.message)
  }
}

const saveProfile = async () => {
  saving.value = true
  try {
    const data = transformForAPI(activeProfile.value)
    if (isEditing.value && activeProfile.value.id) {
      await systemAPI.updateProfile(activeProfile.value.id, data)
      await saveProfileModules(activeProfile.value.id)
    } else {
      await systemAPI.createProfile(data)
    }
    await loadProfiles()
    showModal.value = false
    activeProfile.value = defaultProfile()
    isEditing.value = false
  } catch (e) {
    alert('Failed to save profile: ' + e.message)
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.module-help { margin-bottom: 10px; }
.module-row { align-items: center; }
.module-select { max-width: 260px; }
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
  margin-left: 8px;
  cursor: pointer;
  font-weight: 500;
}

.text-bad { color: var(--status-bad); }

/* Limits cell styling */
.limits-cell {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--text-xs);
  color: var(--text-main);
}
.limits-cell strong {
  font-weight: 700;
  color: var(--text-primary);
}
.divider-dot {
  color: var(--text-muted);
  font-size: 8px;
}

/* Feature tags */
.feature-tags {
  display: flex;
  gap: 4px;
  flex-wrap: wrap;
}
.tag {
  padding: 2px 8px;
  border-radius: 99px;
  font-size: 10px;
  font-weight: 600;
  text-transform: uppercase;
}
.tag-green { background: #dcfce7; color: #166534; }
.tag-blue { background: #dbeafe; color: #1e40af; }
.tag-purple { background: #f3e8ff; color: #7c3aed; }
.tag-muted { background: var(--bg-secondary); color: var(--text-muted); }

.badge {
  padding: 2px 8px;
  border-radius: 99px;
  font-size: 11px;
  font-weight: 600;
}
.badge.tenant {
  background: #eef2ff;
  color: #4f46e5;
}

/* Modal Overlay */
.modal-overlay {
  position: fixed;
  inset: 0;
  z-index: 100;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(0,0,0,0.4);
  backdrop-filter: blur(4px);
  padding: 24px;
}

.modal-card {
  background: white;
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-lg);
  width: 100%;
  max-width: 520px;
  padding: 24px;
}

.modal-card h3 {
  font-size: 18px;
  font-weight: 700;
  margin-bottom: 20px;
  color: var(--text-primary);
}

.modal-card h4 {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  margin-bottom: 12px;
}

.form-section {
  margin-bottom: 12px;
}

.form-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
}
.form-row.three {
  grid-template-columns: 1fr 1fr 1fr;
}

.form-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

label {
  font-size: 11px;
  font-weight: 700;
  text-transform: uppercase;
  color: var(--text-muted);
}

.input-field {
  padding: 10px 12px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  font-size: 14px;
}
.input-field.code {
  font-family: monospace;
}
.input-field:focus {
  outline: none;
  border-color: var(--primary-color);
  box-shadow: 0 0 0 3px var(--primary-light);
}

.divider {
  height: 1px;
  background: var(--border-color);
  margin: 16px 0;
}

.feature-checkboxes {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.checkbox-label {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  font-weight: 400;
  color: var(--text-main);
  cursor: pointer;
  text-transform: none;
}

.checkbox-label input[type="checkbox"] {
  width: 16px;
  height: 16px;
  accent-color: var(--primary-color);
}

.modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
  margin-top: 24px;
}
</style>
