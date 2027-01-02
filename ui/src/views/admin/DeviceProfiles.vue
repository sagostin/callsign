<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Device Profiles</h2>
        <p>Settings shared by a group of phones.</p>
    </div>
    <div class="header-actions">
      <button class="btn-primary" @click="$router.push('/admin/device-profiles/new')">+ New Profile</button>
    </div>
  </div>

  <div v-if="loaded && !profiles.length" class="empty-state card-empty">
    <p>No device profiles yet. Make one to give a group of phones the same settings and keys.</p>
  </div>
  <div v-else class="profiles-grid">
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
          <span class="setting-label">Time zone</span>
          <span class="setting-value">{{ profile.timezone || 'The phone\'s own' }}</span>
        </div>
        <div class="setting-row">
          <span class="setting-label">Language</span>
          <span class="setting-value">{{ profile.language || 'The phone\'s own' }}</span>
        </div>
        <div class="setting-row">
          <span class="setting-label">Call waiting</span>
          <span class="setting-value">{{ profile.callWaiting ? 'On' : 'Off' }}</span>
        </div>
        <div class="setting-row">
          <span class="setting-label">Shared keys</span>
          <span class="setting-value">{{ profile.keys || 'None' }}</span>
        </div>
        <div class="setting-row" v-if="profile.templateName">
          <span class="setting-label">Template</span>
          <span class="setting-value template-tag">{{ profile.templateName }}</span>
        </div>
      </div>
    </div>

  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import { Edit as EditIcon, Trash2 as TrashIcon } from 'lucide-vue-next'
import { deviceProfilesAPI } from '@/services/api'

const toast = inject('toast')
const profiles = ref([])
const loaded = ref(false)

onMounted(fetchProfiles)

async function fetchProfiles() {
  try {
    const response = await deviceProfilesAPI.list()
    loaded.value = true
    profiles.value = (response.data || []).map(p => ({
      id: p.id,
      name: p.name,
      color: p.color || '#6366f1',
      timezone: p.timezone,
      language: p.language,
      callWaiting: p.call_waiting_enabled !== false,
      templateName: p.template?.name,
      keys: (p.keys || []).length,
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
  if (await askFirst(`Delete profile "${profile.name}"?`, 'Delete')) {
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
  border-bottom: 1px solid var(--border-color);
}

.profile-icon {
  width: 32px;
  height: 32px;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: white;
  font-weight: 600;
  font-size: 15px;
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

.text-bad { color: #dc2626; }
.icon-sm { width: 16px; height: 16px; }
.icon-xs { width: 12px; height: 12px; }
</style>
