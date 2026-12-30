<!-- The countries tenants can be in: the built-in ones, and any added here. -->
<template>
  <FormSection title="Countries"
    description="A tenant's country decides how its people dial and which numbers are emergency numbers. Add one that isn't listed, or more emergency numbers to one that is.">
    <template #actions><button type="button" class="btn-primary" @click="$router.push('/system/settings/countries/new')">Add country</button></template>
    <div class="full">
      <p v-if="error" class="failed" role="alert">{{ error }} <button type="button" class="btn-link" @click="load">Try again</button></p>
      <DataTable v-else :columns="columns" :data="countries" :loading="loading" empty="No countries." actions>
        <template #name="{ row }">
          <span class="stack">
            <span>{{ row.name }}</span>
            <span class="text-muted text-xs">{{ [row.built_in ? '' : 'Added here', row.default ? 'New tenants start here' : ''].filter(Boolean).join('. ') }}</span>
          </span>
        </template>
        <template #dialling="{ row }">
          <span class="stack">
            <span>{{ row.example_dialled }} <span class="text-muted">becomes {{ row.example }}</span></span>
            <span class="text-muted text-xs">{{ row.exit_code }} dials abroad</span>
          </span>
        </template>
        <template #emergency="{ row }">
          <span class="stack">
            <span>{{ [...row.standard_emergency_numbers, ...row.emergency_numbers].join(', ') }}</span>
            <span v-for="c in row.clashes" :key="c" class="warn text-xs">{{ c }}</span>
          </span>
        </template>
        <template #actions="{ row }">
          <button type="button" class="btn-link" :aria-label="`Edit ${row.name}`" @click="$router.push(`/system/settings/countries/${row.code}`)">Edit</button>
          <button v-if="!row.built_in" type="button" class="btn-link text-bad" :aria-label="`Delete ${row.name}`" @click="remove(row)">Delete</button>
        </template>
      </DataTable>
    </div>
  </FormSection>
</template>

<script setup>
import { ref, inject, onMounted } from 'vue'
import FormSection from '@/components/forms/FormSection.vue'
import DataTable from '@/components/common/DataTable.vue'
import { askFirst } from '@/composables/useAsk'
import { systemAPI } from '@/services/api'

const toast = inject('toast', null)
const countries = ref([])
const loading = ref(true)
const error = ref('')
const columns = [
  { key: 'name', label: 'Country' },
  { key: 'dialling', label: 'A number dialled there' },
  { key: 'emergency', label: 'Emergency numbers' },
  { key: 'tenants', label: 'Tenants' },
]

async function load() {
  error.value = ''
  try {
    countries.value = (await systemAPI.listCountries()).data || []
  } catch (e) {
    error.value = e.message || "The countries couldn't be loaded."
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function remove(c) {
  if (!(await askFirst(`Delete ${c.name}? Tenants can't be set to it any more.`, 'Delete'))) return
  try {
    await systemAPI.deleteCountry(c.code)
    toast?.success(`${c.name} deleted`)
  } catch (e) {
    toast?.error(e.message || "The country couldn't be deleted.")
  }
  await load()
}
</script>

<style scoped>
.full { grid-column: 1 / -1; min-width: 0; }
.stack { display: flex; flex-direction: column; gap: 2px; }
.warn { color: #92400e; }
.failed { margin: 0; font-size: 13px; }
.btn-link { background: none; border: none; padding: 4px 0; color: var(--primary-color); font-size: 13px; font-weight: 500; cursor: pointer; }
.btn-link:hover { text-decoration: underline; }
.btn-link.text-bad { color: #b91c1c; }
@media (max-width: 768px) { .stack { align-items: flex-end; text-align: right; } }
</style>
