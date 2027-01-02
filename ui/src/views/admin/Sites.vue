<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Sites</h2>
        <p class="text-muted text-sm intro">Your offices. People at a site call out with its number and hear its hold music, and its address goes with their emergency calls.</p>
      </div>
      <button class="btn-primary for-managers" type="button" @click="add"><PlusIcon class="btn-icon" /> New site</button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <DataTable v-else :columns="columns" :data="rows" actions :loading="loading" empty="Add a site for each office if they have their own number, address or time zone. With one office, Tenant Settings is enough." add="New site" @add="add">
      <template #name="{ row }"><router-link class="site" :to="`/admin/sites/${row.id}`">{{ row.name }}</router-link></template>
      <template #number="{ value }">{{ value || '—' }}</template>
      <template #address="{ value }">{{ value || '—' }}</template>
      <template #timezone="{ value }">{{ value || '—' }}</template>
      <template #actions="{ row }">
        <button class="btn-link" type="button" @click="$router.push(`/admin/sites/${row.id}`)">Edit</button>
        <button class="btn-link danger for-managers" type="button" @click="remove(row)">Delete</button>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { inject, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Plus as PlusIcon } from 'lucide-vue-next'
import DataTable from '@/components/common/DataTable.vue'
import { locationAPI, sitesAPI } from '@/services/api'
import { askFirst } from '@/composables/useAsk'

const toast = inject('toast')
const router = useRouter()
const rows = ref([])
const loading = ref(true)
const loadError = ref('')
const columns = [
  { key: 'name', label: 'Site' },
  { key: 'extensions', label: 'Extensions', width: '110px' },
  { key: 'number', label: 'Main number', width: '170px' },
  { key: 'address', label: 'Address' },
  { key: 'timezone', label: 'Time zone', width: '180px' },
]
const add = () => router.push('/admin/sites/new')

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const [sites, places] = await Promise.all([sitesAPI.list(), locationAPI.list()])
    const place = Object.fromEntries((places.data || []).map((l) => [l.id, l.name]))
    rows.value = (sites.data || []).map((s) => ({ ...s, number: s.caller_id_number, address: place[s.location_id] }))
  } catch (e) {
    loadError.value = e.message || "Couldn't load the sites"
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function remove(s) {
  const n = s.extensions
  const people = n ? ` Its ${n === 1 ? 'extension stays and uses' : `${n} extensions stay and use`} the tenant's settings, including the default location for emergency calls.` : ''
  if (!(await askFirst(`Delete "${s.name}"?${people}`, 'Delete'))) return
  try {
    await sitesAPI.delete(s.id)
    toast?.success(`${s.name} deleted`)
    load()
  } catch (e) {
    toast?.error(e.message || "Couldn't delete the site")
  }
}
</script>

<style scoped>
.intro { max-width: 68ch; }
.site { color: var(--text-primary); font-weight: 500; text-decoration: none; }
.site:hover { text-decoration: underline; }
.danger { color: var(--status-bad); }
</style>
