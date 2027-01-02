<template>
  <div class="au">
    <div class="au-bar">
      <label for="au-month">Month</label>
      <select id="au-month" v-model="month" class="au-select">
        <option v-for="m in months" :key="m" :value="m">{{ monthName(m) }}</option>
      </select>
    </div>
    <p v-if="error" role="alert" class="au-note bad">{{ error }}</p>
    <p v-else-if="loading && !rows" role="status" class="au-note">Loading…</p>
    <template v-else-if="rows">
      <p v-if="!rows.length" class="au-note">Nothing was spoken, transcribed or summarized in {{ monthName(month) }}.</p>
      <div v-else class="au-scroll">
        <table>
          <thead>
            <tr>
              <th scope="col">Tenant</th><th scope="col">Characters spoken</th><th scope="col">Monthly limit</th>
              <th scope="col">Minutes transcribed</th><th scope="col">Summaries</th><th scope="col">By its own providers</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="r.tenant_id || 0">
              <th scope="row">{{ r.tenant || 'Shared recordings and tests' }}</th>
              <td :class="{ bad: r.character_limit && r.characters >= r.character_limit }">{{ r.characters.toLocaleString() }}</td>
              <td>{{ r.character_limit ? r.character_limit.toLocaleString() : 'None' }}</td>
              <td>{{ Math.ceil(r.minutes).toLocaleString() }}</td>
              <td>{{ r.summaries.toLocaleString() }}</td>
              <td>{{ ownUse(r) }}</td>
            </tr>
          </tbody>
          <tfoot v-if="rows.length > 1">
            <tr><th scope="row">Total</th><td>{{ total('characters') }}</td><td></td><td>{{ total('minutes') }}</td><td>{{ total('summaries') }}</td><td></td></tr>
          </tfoot>
        </table>
      </div>
      <template v-if="providers.length">
        <h3>Your voice providers</h3>
        <div class="au-scroll">
          <table>
            <thead><tr><th scope="col">Provider</th><th scope="col">Characters</th><th scope="col">Times asked</th></tr></thead>
            <tbody>
              <tr v-for="p in providers" :key="p.profile_id"><th scope="row">{{ p.name || 'Deleted provider' }}</th><td>{{ p.characters.toLocaleString() }}</td><td>{{ p.times.toLocaleString() }}</td></tr>
            </tbody>
          </table>
        </div>
      </template>
      <p class="au-note">Months start on the first, UTC. The same words in the same voice are made once and kept, so they count once however often they play. Providers may count differently, so bill from their own figures. Set how much a tenant may use under its plan, or for one tenant under its limits.</p>
    </template>
  </div>
</template>

<script setup>
// What each tenant used of the AI providers in a month.
import { ref, watch } from 'vue'
import { systemAPI } from '@/services/api'
import { lastMonths, monthName } from '@/composables/useMonth'

const months = lastMonths(12)
const month = ref(months[0])
const rows = ref(null)
const providers = ref([])
const loading = ref(false)
const error = ref('')

watch(month, async (m) => {
  loading.value = true
  error.value = ''
  try {
    const res = await systemAPI.aiUsage(m)
    if (m !== month.value) return
    rows.value = res.data || []
    providers.value = res._meta?.providers || []
  } catch (e) {
    if (m === month.value) error.value = `Usage couldn't be loaded: ${e.message || 'the server didn’t answer'}`
  } finally {
    if (m === month.value) loading.value = false
  }
}, { immediate: true })

const total = (key) => Math.ceil(rows.value.reduce((n, r) => n + r[key], 0)).toLocaleString()
const ownUse = (r) => [
  r.own_characters && `${r.own_characters.toLocaleString()} characters`,
  r.own_summaries && `${r.own_summaries.toLocaleString()} summaries`,
].filter(Boolean).join(', ') || '–'
</script>

<style scoped>
.au { display: flex; flex-direction: column; gap: var(--spacing-4); padding: var(--spacing-4); border: 1px solid var(--border-color); border-radius: var(--radius-md); background: white; }
.au h3 { margin: var(--spacing-2) 0 0; font-size: 15px; }
.au-bar { display: flex; align-items: center; gap: 10px; font-size: var(--text-sm); }
.au-select { padding: 7px 10px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: white; font: inherit; }
.au-scroll { overflow-x: auto; }
table { width: 100%; border-collapse: collapse; font-size: var(--text-sm); }
th, td { padding: 9px 12px; text-align: right; border-bottom: 1px solid var(--border-color); font-variant-numeric: tabular-nums; }
th:first-child { padding-left: 0; text-align: left; }
th { font-weight: 500; }
thead th { color: var(--text-muted); }
tfoot th, tfoot td { border-bottom: none; font-weight: 600; }
.au-note { margin: 0; max-width: 80ch; font-size: var(--text-sm); color: var(--text-muted); }
.bad { color: var(--status-bad); }
</style>
