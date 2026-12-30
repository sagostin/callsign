<template>
  <div class="users-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Admin Users</h2>
        <p class="text-muted text-sm">
          People who sign in to manage this tenant. Someone who only uses their phone signs in with their extension and needs no account here.
        </p>
      </div>
      <div class="header-actions">
        <button class="btn-secondary" type="button" @click="$router.push('/admin/permission-groups')">Permission Groups</button>
        <button class="btn-primary" type="button" @click="add"><PlusIcon class="btn-icon" /> New User</button>
      </div>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }}</p>
    <template v-else>
      <div v-if="users.length > 5" class="filter-bar">
        <div class="search-box">
          <SearchIcon class="search-box-icon" aria-hidden="true" />
          <input v-model="query" type="search" class="search-box-input" placeholder="Search by name, email or access" aria-label="Search users">
        </div>
      </div>

      <DataTable :columns="columns" :data="shown" actions :loading="loading" :filtered="users.length > 0" empty="No users yet." add="New User" @add="add">
        <template #name="{ row }">
          <div class="user">
            <router-link class="user-name" :to="`/admin/users/${row.id}`">{{ row.name }}</router-link>
            <span class="user-email">{{ row.email }}</span>
          </div>
        </template>
        <template #extension="{ value }"><span :class="{ 'text-muted': !value }">{{ value || 'None' }}</span></template>
        <template #lastLogin="{ value }"><span class="text-muted">{{ value ? new Date(value).toLocaleString() : 'Never' }}</span></template>
        <template #enabled="{ value }"><StatusBadge :status="value ? 'enabled' : 'disabled'" /></template>
        <template #actions="{ row }">
          <button class="btn-link" type="button" @click="$router.push(`/admin/users/${row.id}`)">Edit</button>
          <button v-if="row.id !== me" class="btn-link danger" type="button" @click="remove(row)">Delete</button>
        </template>
      </DataTable>
    </template>
  </div>
</template>

<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Plus as PlusIcon, Search as SearchIcon } from 'lucide-vue-next'
import DataTable from '@/components/common/DataTable.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import { permissionGroupsAPI, usersAPI } from '@/services/api'
import { useAuth } from '@/services/auth'
import { askFirst } from '@/composables/useAsk'

const toast = inject('toast')
const router = useRouter()
const me = useAuth().state.user?.id

const users = ref([])
const loading = ref(true)
const loadError = ref('')
const query = ref('')
const columns = [
  { key: 'name', label: 'User' },
  { key: 'access', label: 'Access', width: '190px' },
  { key: 'extension', label: 'Extension', width: '110px' },
  { key: 'lastLogin', label: 'Last sign-in', width: '190px' },
  { key: 'enabled', label: 'Status', width: '110px' },
]

const shown = computed(() => {
  const q = query.value.trim().toLowerCase()
  return q ? users.value.filter((u) => `${u.name} ${u.email} ${u.access}`.toLowerCase().includes(q)) : users.value
})
const add = () => router.push('/admin/users/new')

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const [people, groups] = await Promise.all([usersAPI.list(), permissionGroupsAPI.list()])
    const names = Object.fromEntries((groups.data || []).map((g) => [g.id, g.name]))
    const access = (u) => (u.role !== 'tenant_admin' ? 'Phone portal only' : u.permission_group_id ? names[u.permission_group_id] || 'None' : 'Full access')
    users.value = (people.data || []).map((u) => ({
      id: u.id, name: `${u.first_name || ''} ${u.last_name || ''}`.trim() || u.username, email: u.email,
      access: access(u), extension: u.extension, lastLogin: u.last_login, enabled: u.enabled,
    })).sort((a, b) => a.name.localeCompare(b.name))
  } catch (e) {
    loadError.value = e.message || "Couldn't load the users"
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function remove(u) {
  if (!(await askFirst(`Delete ${u.name}? They are signed out now and can't sign in again. Their extension stays.`, 'Delete'))) return
  try {
    await usersAPI.delete(u.id)
    toast?.success(`${u.name} deleted`)
    await load()
  } catch (e) {
    toast?.error(e.message || "Couldn't delete the user")
  }
}
</script>

<style scoped>
.header-actions { display: flex; gap: 8px; flex-shrink: 0; }
.btn-icon { width: 14px; height: 14px; }
.user { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.user-name { font-weight: var(--font-medium); color: var(--text-primary); }
.user-email { font-size: var(--text-xs); color: var(--text-muted); overflow-wrap: anywhere; }
.btn-link { background: none; border: none; padding: 4px 6px; color: var(--primary-color); font-size: var(--text-sm); cursor: pointer; }
.btn-link.danger { color: var(--status-bad); }
</style>
