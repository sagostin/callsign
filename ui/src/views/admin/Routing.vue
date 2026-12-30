<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Numbers</h2>
      <p class="text-muted text-sm">Your phone numbers, and where calls to them go. {{ whoAdds }}</p>
    </div>
    <button v-if="mayAdd || ownTrunks.length" class="btn-primary" @click="$router.push('/admin/numbers/new')">Add number</button>
  </div>

  <div class="panel">
    <div v-if="numbers.length" class="filter-bar">
      <input v-model="search" type="search" class="search-input" placeholder="Search numbers…" aria-label="Search numbers">
    </div>

    <p v-if="loadError" class="load-error" role="alert">{{ loadError }} <button type="button" class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <p v-else-if="!shown.length" class="text-muted text-sm">{{ numbers.length ? 'No numbers match.' : 'You have no phone numbers yet.' }}</p>
    <DataTable v-else :columns="columns" :data="shown" actions>
      <template #destination_number="{ row }">
        <span class="stack">
          <span class="number">{{ formatPhoneNumber(row.destination_number) }}</span>
          <span v-if="row.description" class="note">{{ row.description }}</span>
        </span>
      </template>
      <template #routing="{ row }">
        <span class="stack">
          <span>{{ goesTo(row) || 'Not chosen yet' }}</span>
          <span v-if="row.caller_rules?.length" class="note">{{ row.caller_rules.length === 1 ? '1 caller rule' : `${row.caller_rules.length} caller rules` }}</span>
          <span v-if="row.fax_detect_box_id" class="note">faxes go to a fax box</span>
        </span>
      </template>
      <template #own_trunk_id="{ value }">{{ value ? trunkName(value) : 'Your provider' }}</template>
      <template #sms_enabled="{ value }">{{ value ? 'On' : 'Off' }}</template>
      <template #status="{ row }"><StatusBadge :status="row.enabled ? 'Active' : 'Disabled'" /></template>
      <template #actions="{ row }">
        <button class="btn-link" :aria-label="`Edit ${row.destination_number}`" @click="$router.push(`/admin/numbers/${row.id}`)">Edit</button>
        <button class="btn-link" :aria-label="`Calls to ${row.destination_number}`" @click="$router.push({ path: '/admin/cdr', query: { number: row.destination_number } })">Calls</button>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import DataTable from '@/components/common/DataTable.vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import { numbersAPI } from '@/services/api'
import { useDestinations } from '@/services/destinations'
import { formatPhoneNumber } from '@/utils/formatters'

const { describeDestination } = useDestinations()

const numbers = ref([])
const mayAdd = ref(false)
const ownTrunks = ref([])
const loading = ref(true)
const loadError = ref('')
const search = ref('')

const whoAdds = computed(() => {
  if (mayAdd.value) return 'You can add and remove them here.'
  if (ownTrunks.value.length) return 'Your provider adds the ones on its trunks; you add those that arrive on your own.'
  return 'Your provider adds and removes them; ask them for a new one.'
})

const columns = computed(() => [
  { key: 'destination_number', label: 'Number', width: '190px' },
  { key: 'routing', label: 'Goes to' },
  // Only of interest to someone with trunks of their own
  ...(ownTrunks.value.length || numbers.value.some((n) => n.own_trunk_id) ? [{ key: 'own_trunk_id', label: 'Arrives on', width: '140px' }] : []),
  { key: 'sms_enabled', label: 'Texts', width: '80px' },
  { key: 'status', label: 'Status', width: '100px' },
])

const load = async () => {
  try {
    const res = await numbersAPI.list()
    numbers.value = res.data || []
    mayAdd.value = !!res._meta?.may_add
    ownTrunks.value = res._meta?.own_trunks || []
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "Your numbers couldn't be loaded."
  } finally {
    loading.value = false
  }
}
onMounted(load)

const shown = computed(() => {
  const words = search.value.trim().toLowerCase()
  const digits = words.replace(/\D/g, '')
  return numbers.value.filter((n) => !words || (digits && n.destination_number.includes(digits)) || `${n.description} ${goesTo(n)}`.toLowerCase().includes(words))
})
const trunkName = (id) => ownTrunks.value.find((t) => t.id === id)?.name || 'Your own trunk'

// What a number's calls go to, e.g. "Queue 8000 · Support".
const goesTo = (n) => (n.destination_type === 'custom'
  ? `Custom: ${n.destination_action || ''}`
  : describeDestination(n.destination_type, n.destination_target))
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: var(--spacing-lg); }
.panel { background: white; border: 1px solid var(--border-color); padding: 20px; border-radius: var(--radius-md); }
.filter-bar { display: flex; margin-bottom: 16px; }
.search-input { width: 100%; max-width: 320px; padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); }
.stack { display: flex; flex-direction: column; }
.number { font-weight: 600; font-variant-numeric: tabular-nums; white-space: nowrap; }
.note { font-size: var(--text-xs); color: var(--text-muted); }
.load-error { color: var(--status-bad); font-size: var(--text-sm); }
.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; font-size: var(--text-sm); cursor: pointer; white-space: nowrap; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: var(--text-xs); margin-right: 8px; cursor: pointer; font-weight: 500; }
</style>
