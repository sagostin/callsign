<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Device Profiles</h2>
      <p class="text-muted text-sm">Group devices with common settings and configuration overrides.</p>
    </div>
    <div class="header-actions">
      <button class="btn-primary" @click="$router.push('/admin/device-profiles/new')">+ New Profile</button>
    </div>
  </div>

  <div class="profiles-grid">
    <div class="profile-card" v-for="profile in profiles" :key="profile.id">
      <div class="profile-header">
        <div class="profile-icon" :style="{ background: profile.color }">
          {{ profile.name.charAt(0).toUpperCase() }}
        </div>
        <div class="profile-info">
          <h4>{{ profile.name }}</h4>
          <span class="device-count">{{ profile.deviceCount }} {{ profile.deviceCount === 1 ? 'device' : 'devices' }}</span>
        </div>
        <div class="profile-actions">
          <button class="btn-icon" :aria-label="`Edit ${profile.name}`" title="Edit" @click="$router.push(`/admin/device-profiles/${profile.id}`)"><EditIcon class="icon-sm" /></button>
          <button class="btn-icon" :aria-label="`Delete ${profile.name}`" title="Delete" @click="deleteProfile(profile)"><TrashIcon class="icon-sm text-bad" /></button>
        </div>
      </div>
      
      <div class="profile-settings">
        <div class="setting-row">
          <span class="setting-label">Timezone</span>
          <span class="setting-value">{{ profile.timezone || 'Default' }}</span>
        </div>
        <div class="setting-row">
          <span class="setting-label">Language</span>
          <span class="setting-value">{{ profile.language || 'Default' }}</span>
        </div>
        <div class="setting-row" v-if="profile.templateName">
          <span class="setting-label">Template</span>
          <span class="setting-value template-tag">{{ profile.templateName }}</span>
        </div>
      </div>

      <div class="profile-features">
        <span class="feature-tag" :class="{ enabled: profile.callWaiting }">
          <CheckIcon v-if="profile.callWaiting" class="icon-xs" />
          <XIcon v-else class="icon-xs" />
          Call Waiting
        </span>
        <span class="feature-tag" :class="{ enabled: profile.blf }">
          <CheckIcon v-if="profile.blf" class="icon-xs" />
          <XIcon v-else class="icon-xs" />
          BLF
        </span>
        <span class="feature-tag" :class="{ enabled: profile.directory }">
          <CheckIcon v-if="profile.directory" class="icon-xs" />
          <XIcon v-else class="icon-xs" />
          Directory
        </span>
      </div>
    </div>

    <button type="button" class="profile-card add-card" @click="$router.push('/admin/device-profiles/new')">
      <PlusIcon class="add-icon" />
      <span>Add Device Profile</span>
    </button>
  </div>
</template>

<script setup>
import { ref, onMounted, inject } from 'vue'
import { Edit as EditIcon, Trash2 as TrashIcon, X as XIcon, Check as CheckIcon, Plus as PlusIcon } from 'lucide-vue-next'
import { deviceProfilesAPI } from '@/services/api'

const toast = inject('toast')
const profiles = ref([])

onMounted(fetchProfiles)

async function fetchProfiles() {
  try {
    const response = await deviceProfilesAPI.list()
    profiles.value = (response.data || []).map(p => ({
      id: p.id,
      name: p.name,
      color: p.color || '#6366f1',
      timezone: p.timezone,
      language: p.language,
      callWaiting: p.call_waiting_enabled !== false,
      blf: p.blf_enabled !== false,
      directory: p.directory_enabled !== false,
      templateName: p.template?.name,
      deviceCount: p.device_count || 0
    }))
  } catch (error) {
    toast?.error(error.message, 'Failed to load device profiles')
  }
}

async function deleteProfile(profile) {
  if (profile.deviceCount) {
    toast?.error(`Move its ${profile.deviceCount === 1 ? 'device' : `${profile.deviceCount} devices`} to another profile first`, `"${profile.name}" is in use`)
    return
  }
  if (confirm(`Delete profile "${profile.name}"?`)) {
    try {
      await deviceProfilesAPI.delete(profile.id)
      toast?.success(`Profile "${profile.name}" deleted`)
      await fetchProfiles()
    } catch (error) {
      toast?.error(error.message, 'Failed to delete profile')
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

.profiles-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: var(--spacing-lg);
}

.profile-card {
  background: white;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  overflow: hidden;
}

.profile-header {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 16px;
  background: var(--bg-app);
  border-bottom: 1px solid var(--border-color);
}

.profile-icon {
  width: 44px;
  height: 44px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: white;
  font-weight: 700;
  font-size: 18px;
}

.profile-info {
  flex: 1;
}

.profile-info h4 {
  font-size: 15px;
  font-weight: 600;
  margin: 0 0 2px;
}

.device-count {
  font-size: 12px;
  color: var(--text-muted);
}

.profile-actions {
  display: flex;
  gap: 4px;
}

.profile-settings {
  padding: 12px 16px;
}

.setting-row {
  display: flex;
  justify-content: space-between;
  padding: 6px 0;
  font-size: 13px;
}

.setting-label {
  color: var(--text-muted);
}

.setting-value {
  font-weight: 500;
}

.template-tag {
  background: var(--primary-color);
  color: white;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 11px;
}

.profile-features {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding: 12px 16px;
  border-top: 1px solid var(--border-color);
  background: var(--bg-app);
}

.feature-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 8px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 500;
  background: #fee2e2;
  color: #dc2626;
}

.feature-tag.enabled {
  background: #dcfce7;
  color: #16a34a;
}

.add-card {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  min-height: 200px;
  border: 2px dashed var(--border-color);
  background: transparent;
  font: inherit;
  cursor: pointer;
  color: var(--text-muted);
  transition: all 0.2s;
}

.add-card:hover {
  border-color: var(--primary-color);
  color: var(--primary-color);
  background: rgba(99, 102, 241, 0.05);
}

.add-icon {
  width: 32px;
  height: 32px;
  margin-bottom: 8px;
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
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }

.btn-icon {
  background: none;
  border: none;
  cursor: pointer;
  color: var(--text-muted);
  padding: 4px;
}
.btn-icon:hover { color: var(--text-primary); }

.text-bad { color: #dc2626; }
.icon-sm { width: 16px; height: 16px; }
.icon-xs { width: 12px; height: 12px; }
</style>
