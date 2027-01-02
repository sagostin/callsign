<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Tenant Profiles</h2>
        <p>Plans for tenants: their limits, modules and defaults.</p>
    </div>
    <div class="header-actions">
      <button class="btn-primary" @click="showModal = true">+ New Profile</button>
    </div>
  </div>

  <DataTable :columns="columns" :data="profiles" actions
      :loading="loading" empty="A profile is a plan for tenants: its limits, modules and defaults." add="New Profile" @add="showModal = true">
    <template #tenantCount="{ value }">
      {{ value === 1 ? '1 tenant' : `${value} tenants` }}
    </template>
    <template #limits="{ row }">
      <div class="limits-cell">
        <span><strong>{{ fmtLimit(row.max_extensions) }}</strong> ext</span>
                <span><strong>{{ fmtLimit(row.max_devices) }}</strong> devices</span>
                <span><strong>{{ fmtLimit(row.max_queues) }}</strong> queues</span>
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
    <div class="modal-card large">
      <div class="modal-header">
        <h3>{{ isEditing ? 'Edit profile' : 'New tenant profile' }}</h3>
        <button type="button" class="close-btn" aria-label="Close" @click="showModal = false">×</button>
      </div>
      <div class="modal-body">
      <div class="form-section">
        <div class="form-row">
          <div class="form-group">
            <label for="tenant-profiles-profile-name">Name</label>
            <input id="tenant-profiles-profile-name" v-model="activeProfile.name" class="input-field" placeholder="e.g. Enterprise" />
          </div>
        </div>
      </div>

      <div class="divider"></div>

      <div class="form-section">
        <h4>Limits</h4>
        <p class="text-muted text-sm module-help">Leave a limit empty for unlimited. Creating more than the limit is refused.</p>
        <div class="form-row three">
          <div v-for="l in ALL_LIMITS" :key="l.key" class="form-group">
            <label :for="'lim-' + l.key">{{ l.label }}</label>
            <input :id="'lim-' + l.key" v-model="activeProfile[l.key]" type="number" min="0" class="input-field" placeholder="Unlimited" />
          </div>
        </div>
        <div class="form-row three more-limits">
          <div class="form-group">
            <label for="lim-channels">Outside calls at once</label>
            <input id="lim-channels" v-model.number="activeProfile.max_channels" type="number" min="1" class="input-field" placeholder="Unlimited" />
            <span class="text-muted text-sm">In and out together. Emergency calls always go out.</span>
          </div>
          <div class="form-group">
            <label for="lim-storage">Recording storage (GB)</label>
            <input id="lim-storage" v-model.number="activeProfile.recording_storage_gb" type="number" min="1" class="input-field" placeholder="Unlimited" />
            <span class="text-muted text-sm">When full, new calls aren't recorded. Nothing is deleted.</span>
          </div>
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

      <div class="divider"></div>

      <div class="form-section">
        <h4>Call &amp; voicemail defaults</h4>
        <p v-if="!isEditing" class="text-muted text-sm">Create the profile first, then edit it to set defaults.</p>
        <template v-else>
          <p class="text-muted text-sm module-help">
            Values for every tenant on this plan, over the system's. Tenants can change them unless you lock them.
          </p>
          <InheritedSettings
            scope="profile"
            :settings="planSettings.settings.value"
            :busy="saving"
            @set="planSettings.set"
          />
        </template>
      </div>

      </div>
      <div class="modal-actions">
        <button class="btn-secondary" @click="showModal = false">Cancel</button>
        <button class="btn-primary" :disabled="saving" @click="saveProfile">{{ isEditing ? 'Save Changes' : 'Create Profile' }}</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import DataTable from '../../components/common/DataTable.vue'
import { systemAPI } from '../../services/api'
import InheritedSettings from '@/components/settings/InheritedSettings.vue'
import { useInheritedSettings } from '@/composables/useInheritedSettings'

const toast = inject('toast', null)

const columns = [
  { key: 'name', label: 'Profile' },
  { key: 'tenantCount', label: 'Used by' },
  { key: 'limits', label: 'Limits' }
]

// Plan limits; -1 (shown empty) is unlimited.
const LIMITS = [
  { key: 'max_extensions', label: 'Extensions' },
  { key: 'max_devices', label: 'Devices' },
  { key: 'max_users', label: 'Users' },
  { key: 'max_ring_groups', label: 'Ring groups' },
  { key: 'max_queues', label: 'Queues' },
  { key: 'max_ivr_menus', label: 'IVR menus' },
  { key: 'max_conferences', label: 'Conferences' },
  { key: 'max_voicemail_boxes', label: 'Voicemail boxes' },
  { key: 'max_fax_servers', label: 'Fax servers' },
]
// Texts the tenant may send, each counted once whatever its length.
const TEXT_LIMITS = [
  { key: 'max_texts_minute', label: 'Texts a minute' },
  { key: 'max_texts_day', label: 'Texts a day' },
  { key: 'max_texts_month', label: 'Texts a month' },
]
const ALL_LIMITS = [...LIMITS, ...TEXT_LIMITS]
const fmtLimit = (v) => (v === undefined || v === null || v < 0 ? '∞' : v)

const profiles = ref([])
const loading = ref(true)
const showModal = ref(false)
const isEditing = ref(false)
const saving = ref(false)

const defaultProfile = () => {
  const p = { name: '', recording_storage_gb: 10, max_channels: '' }
  for (const l of ALL_LIMITS) p[l.key] = ''
  return p
}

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

// API profile -> table row and form values (-1 shown as empty).
const transformProfile = (p) => ({ ...p, tenantCount: p.tenant_count || 0 })

const toForm = (p) => {
  const f = { id: p.id, name: p.name, recording_storage_gb: p.recording_storage_gb > 0 ? p.recording_storage_gb : '', max_channels: p.max_channels > 0 ? p.max_channels : '' }
  for (const l of ALL_LIMITS) f[l.key] = p[l.key] === undefined || p[l.key] < 0 ? '' : p[l.key]
  return f
}

// Form values -> API payload. Empty means unlimited (-1). Module flags are
// saved through the module settings, not sent here.
const transformForAPI = (f) => {
  const out = {
    name: f.name,
    recording_storage_gb: Number(f.recording_storage_gb) > 0 ? Number(f.recording_storage_gb) : -1,
    max_channels: Number(f.max_channels) > 0 ? Number(f.max_channels) : -1,
  }
  for (const l of ALL_LIMITS) {
    const v = f[l.key]
    out[l.key] = v === '' || v === null || v === undefined || Number(v) < 0 ? -1 : Number(v)
  }
  return out
}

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

// Inherited call and voicemail settings for the plan being edited.
const planSettings = useInheritedSettings(
  () => systemAPI.getProfileSettings(activeProfile.value.id),
  (module, key, value, locked) => systemAPI.setProfileSetting(activeProfile.value.id, module, key, value, locked),
  inject('toast', null),
)

const editProfile = (profile) => {
  activeProfile.value = toForm(profile)
  isEditing.value = true
  showModal.value = true
  loadProfileModules(profile.id)
  planSettings.clear()
  planSettings.refresh()
}

const duplicateProfile = (profile) => {
  activeProfile.value = { ...toForm(profile), id: undefined, name: `${profile.name} (Copy)` }
  isEditing.value = false
  showModal.value = true
}

const deleteProfile = async (profile) => {
  if (!(await askFirst(`Delete profile "${profile.name}"?`, 'Delete'))) return
  try {
    await systemAPI.deleteProfile(profile.id)
    await loadProfiles()
  } catch (e) {
    toast?.error(e.message, "The profile couldn't be deleted")
  }
}

const saveProfile = async () => {
  if (isEditing.value && planSettings.problems.value) return toast?.error('Look at the marked call and voicemail defaults', "The profile wasn't saved")
  saving.value = true
  try {
    const data = transformForAPI(activeProfile.value)
    if (isEditing.value && activeProfile.value.id) {
      await systemAPI.updateProfile(activeProfile.value.id, data)
      await saveProfileModules(activeProfile.value.id)
      await planSettings.submit()
    } else {
      await systemAPI.createProfile(data)
    }
    await loadProfiles()
    showModal.value = false
    activeProfile.value = defaultProfile()
    isEditing.value = false
  } catch (e) {
    toast?.error(e.message, "The profile couldn't be saved")
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.module-help { margin-bottom: 10px; }
.module-row { align-items: center; }
.module-select { max-width: 260px; }

.btn-link {
  margin-left: 8px;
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

/* Feature tags */
.feature-tags {
  display: flex;
  gap: 4px;
  flex-wrap: wrap;
}
.tag {
  padding: 2px 8px;
  border-radius: 99px;
  font-size: 12px;
  font-weight: 500;
  text-transform: capitalize;
}
.tag-green { background: #dcfce7; color: #166534; }
.tag-blue { background: #dbeafe; color: #1e40af; }
.tag-purple { background: #f3e8ff; color: #7c3aed; }
.tag-muted { background: var(--bg-secondary); color: var(--text-muted); }

/* Modal Overlay */




.form-section {
  margin-bottom: 12px;
}

.form-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
}
.more-limits { margin-top: 16px; }
.form-row.three {
  grid-template-columns: 1fr 1fr 1fr;
}

label {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-primary);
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

@media (max-width: 768px) {
  .modal-card { padding: 16px; }
  .form-row { grid-template-columns: minmax(0, 1fr); gap: 12px; }
  .form-row.three { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .form-row .input-field { min-width: 0; }
  .module-row { gap: 6px; }
}
</style>
