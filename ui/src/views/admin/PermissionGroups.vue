<template>
  <div class="pg">
    <div class="view-header">
      <div class="header-content">
        <h2>Permission Groups</h2>
        <p class="text-muted text-sm">
          Let an admin do part of the work, such as a receptionist who changes the hours but not the trunks. Choose the group on their page under Admin Users; admins without one have full access.
        </p>
      </div>
      <button class="btn-primary" type="button" @click="add"><PlusIcon class="icon" /> New Group</button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }}</p>
    <DataTable v-else :columns="columns" :data="groups" actions :loading="loading" empty="No groups yet. Every admin has full access." add="New Group" @add="add">
      <template #name="{ row }">
        <div class="name">
          <router-link :to="`/admin/permission-groups/${row.id}`">{{ row.name }}</router-link>
          <span v-if="row.description">{{ row.description }}</span>
        </div>
      </template>
      <template #summary="{ value }"><span class="summary">{{ value }}</span></template>
      <template #users="{ value }">{{ value === 1 ? '1 admin' : `${value} admins` }}</template>
      <template #actions="{ row }">
        <button class="btn-link" type="button" @click="$router.push(`/admin/permission-groups/${row.id}`)">Edit</button>
        <button class="btn-link danger" type="button" @click="remove(row)">Delete</button>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { inject, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Plus as PlusIcon } from 'lucide-vue-next'
import DataTable from '@/components/common/DataTable.vue'
import { permissionGroupsAPI } from '@/services/api'
import { askFirst } from '@/composables/useAsk'
import { accessSummary } from './permissionGroupText'

const toast = inject('toast')
const router = useRouter()
const groups = ref([])
const loading = ref(true)
const loadError = ref('')
const columns = [
  { key: 'name', label: 'Group', width: '260px' },
  { key: 'summary', label: 'Access' },
  { key: 'users', label: 'Used by', width: '110px' },
]
const add = () => router.push('/admin/permission-groups/new')

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const r = await permissionGroupsAPI.list()
    groups.value = (r.data || []).map((g) => ({ ...g, summary: accessSummary(g, r._meta?.areas || []) }))
  } catch (e) {
    loadError.value = e.message || "Couldn't load the groups"
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function remove(g) {
  if (!(await askFirst(`Delete "${g.name}"? Nobody can be put in it any more.`, 'Delete'))) return
  try {
    await permissionGroupsAPI.delete(g.id)
    toast?.success(`${g.name} deleted`)
    await load()
  } catch (e) {
    toast?.error(e.message || "Couldn't delete the group")
  }
}
</script>

<style scoped>
.icon { width: 14px; height: 14px; }
.name { display: flex; flex-direction: column; gap: 2px; }
.name a { font-weight: var(--font-medium); color: var(--text-primary); }
.name span { font-size: var(--text-xs); color: var(--text-muted); }
.summary { font-size: var(--text-sm); color: var(--text-secondary); white-space: normal; }
.btn-link { background: none; border: none; padding: 4px 6px; color: var(--primary-color); font-size: var(--text-sm); cursor: pointer; }
.btn-link.danger { color: var(--status-bad); }
</style>
