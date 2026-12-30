<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Numbers</h2>
      <p class="text-muted text-sm">Every phone number on this server. You add the ones that arrive on your trunks and give them to tenants, who choose where they ring.</p>
      <p class="text-muted text-sm">Tenants add the numbers of their own trunks. To let one add numbers on yours too, open it under <router-link to="/system/tenants">Tenants</router-link> and see Call Routing.</p>
    </div>
    <button class="btn-primary" @click="$router.push('/system/numbers/new')">Add number</button>
  </div>

  <div class="panel">
    <div class="filter-bar">
      <input v-model="search" type="search" class="input-field search" placeholder="Search numbers…" aria-label="Search numbers">
      <select v-model="who" class="input-field" aria-label="Show">
        <option value="">All numbers ({{ numbers.length }})</option>
        <option value="spare">Not given to a tenant ({{ numbers.filter((n) => !n.tenant_id).length }})</option>
        <option v-for="t in tenants" :key="t.id" :value="t.id">{{ t.name }}</option>
      </select>
    </div>

    <p v-if="loadError" class="load-error" role="alert">{{ loadError }} <button type="button" class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <p v-else-if="!shown.length" class="text-muted text-sm">{{ numbers.length ? 'No numbers match.' : 'There are no numbers yet. Add the ones your carriers gave you.' }}</p>
    <DataTable v-else :columns="columns" :data="shown" actions>
      <template #phone_number="{ row }">
        <span class="stack">
          <span class="number">{{ formatPhoneNumber(row.phone_number) }}</span>
          <span v-if="row.description" class="text-muted text-xs">{{ row.description }}</span>
        </span>
      </template>
      <template #tenant="{ row }">
        <span class="stack">
          <span v-if="row.tenant">{{ row.tenant.name }}</span>
          <span v-else class="text-muted">None</span>
          <span v-if="row.also?.length" class="warn text-xs">{{ row.also.join(', ') }} {{ row.also.length === 1 ? 'has' : 'have' }} it too, but gets no calls to it</span>
        </span>
      </template>
      <template #trunk="{ row }">
        <span class="stack">
          <span v-if="row.trunk">{{ row.trunk }}</span>
          <span v-else class="text-muted">{{ row.by_tenant ? 'Unknown' : 'Any of yours' }}</span>
          <span v-if="row.by_tenant" class="text-muted text-xs">the tenant's own</span>
        </span>
      </template>
      <template #rings="{ row }">{{ rings(row) }}</template>
      <template #status="{ row }"><StatusBadge :status="status(row)[0]" :type="status(row)[1]" /></template>
      <template #actions="{ row }">
        <button class="btn-link" :aria-label="`${row.tenant_id ? 'Edit' : 'Give out or edit'} ${row.phone_number}`" @click="$router.push(`/system/numbers/${row.id}`)">Edit</button>
        <button v-if="row.tenant_id && !row.by_tenant" class="btn-link" :aria-label="`Take back ${row.phone_number}`" @click="takeBack(row)">Take back</button>
        <button class="btn-link text-bad" :aria-label="`Delete ${row.phone_number}`" @click="remove(row)">Delete</button>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import DataTable from '@/components/common/DataTable.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import { askFirst } from '@/composables/useAsk'
import { systemAPI } from '@/services/api'
import { typeLabel } from '@/services/destinations'
import { formatPhoneNumber } from '@/utils/formatters'

const toast = inject('toast', null)
const numbers = ref([])
const loading = ref(true)
const loadError = ref('')
const search = ref('')
const who = ref('')

const columns = [
  { key: 'phone_number', label: 'Number', width: '190px' },
  { key: 'tenant', label: 'Tenant' },
  { key: 'trunk', label: 'Arrives on' },
  { key: 'rings', label: 'Goes to' },
  { key: 'status', label: 'Status', width: '110px' },
]

const load = async () => {
  try {
    const { data } = await systemAPI.listSystemNumbers()
    numbers.value = data || []
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The numbers couldn't be loaded."
  } finally {
    loading.value = false
  }
}
onMounted(load)

// The tenants that have a number
const tenants = computed(() => {
  const seen = new Map()
  for (const n of numbers.value) if (n.tenant) seen.set(n.tenant.id, n.tenant)
  return [...seen.values()].sort((a, b) => a.name.localeCompare(b.name))
})

const shown = computed(() => {
  const words = search.value.trim().toLowerCase()
  const digits = words.replace(/\D/g, '')
  return numbers.value.filter((n) => {
    if (who.value === 'spare' ? n.tenant_id : who.value && n.tenant_id !== who.value) return false
    if (!words) return true
    return (digits && n.phone_number.includes(digits)) || `${n.description} ${n.tenant?.name || ''} ${n.trunk}`.toLowerCase().includes(words)
  })
})

const rings = (n) => {
  if (!n.tenant_id) return '—'
  const d = n.destination
  if (!d?.destination_type) return d?.destination_action ? 'Custom dial plan' : 'Not chosen yet'
  return d.destination_type === 'custom' ? 'Custom dial plan' : typeLabel(d.destination_type)
}
const status = (n) => {
  if (n.status === 'porting') return ['Porting', 'warning']
  if (n.status === 'reserved') return ['Reserved', 'neutral']
  if (!n.tenant_id) return ['Spare', 'neutral']
  return n.destination?.enabled === false ? ['Off', 'neutral'] : ['In use', 'success']
}

const change = async (work, done, failed) => {
  try {
    await work()
    toast?.success(done)
  } catch (e) {
    toast?.error(e.message, failed)
  }
  await load()
}
const takeBack = async (n) => {
  if (!(await askFirst(`Take ${formatPhoneNumber(n.phone_number)} back from ${n.tenant?.name}? Its calls stop at once, and where it rang is forgotten.`, 'Take back'))) return
  await change(() => systemAPI.unassignNumber(n.id), 'The number is spare', "The number couldn't be taken back")
}
const remove = async (n) => {
  const from = n.tenant ? ` ${n.tenant.name} loses it, and its calls stop at once.` : ''
  if (!(await askFirst(`Delete ${formatPhoneNumber(n.phone_number)}?${from} This can't be undone.`, 'Delete'))) return
  await change(() => systemAPI.deleteSystemNumber(n.id), 'Number deleted', "The number couldn't be deleted")
}
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: var(--spacing-lg); }
.header-content p { max-width: 80ch; }
.panel { background: white; border: 1px solid var(--border-color); padding: 20px; border-radius: var(--radius-md); }
.filter-bar { display: flex; flex-wrap: wrap; gap: 12px; margin-bottom: 16px; }
.input-field { padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); background: white; max-width: 100%; }
.search { flex: 1 1 200px; max-width: 320px; }
.stack { display: flex; flex-direction: column; }
.number { font-weight: 600; font-variant-numeric: tabular-nums; white-space: nowrap; }
.warn { color: #b45309; }
.load-error { color: var(--status-bad); font-size: var(--text-sm); }
.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; font-size: var(--text-sm); cursor: pointer; white-space: nowrap; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: var(--text-xs); margin-left: 8px; cursor: pointer; font-weight: 500; white-space: nowrap; }
.btn-link.text-bad { color: var(--status-bad); }
</style>
