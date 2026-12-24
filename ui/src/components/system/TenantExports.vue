<template>
  <div class="settings-panel">
    <div class="panel-header">
      <h3>Export</h3>
    </div>
    <p class="te-desc">
      One file with this tenant's setup — extensions, numbers, call routing, devices, audio and settings — for moving it to
      another server or keeping a copy before a big change. Exports stay here for {{ keepLabel }}.
    </p>

    <form class="te-form" @submit.prevent="start">
      <label class="te-check">
        <input v-model="history" type="checkbox" :disabled="recordings" />
        <span>Include history: calls, texts, faxes and voicemail messages, with their files</span>
      </label>
      <label class="te-check">
        <input v-model="recordings" type="checkbox" />
        <span>Include call recordings <span class="text-muted">(with history; can be large)</span></span>
      </label>
      <label class="te-field">
        <span class="form-label">Passphrase</span>
        <input v-model="passphrase" type="password" class="input" autocomplete="new-password" :minlength="minPass" />
        <span class="text-muted text-sm">
          The file holds this tenant's passwords and keys, so it's encrypted. Importing it asks for this passphrase;
          it isn't kept here, so store it somewhere safe. At least {{ minPass }} characters.
        </span>
      </label>
      <div class="te-buttons">
        <button type="submit" class="btn btn-primary" :disabled="running || starting || passphrase.length < minPass">
          {{ running ? 'Exporting…' : starting ? 'Starting…' : 'Export' }}
        </button>
      </div>
    </form>

    <p v-if="error" class="te-error" role="alert">{{ error }}</p>

    <table v-if="exports.length" class="te-table">
      <thead>
        <tr><th>Started</th><th>Status</th><th>Contains</th><th></th></tr>
      </thead>
      <tbody>
        <tr v-for="row in exports" :key="row.id">
          <td>{{ when(row.created_at) }}</td>
          <td>
            <StatusBadge :status="badge(row.status)" />
            <p v-if="row.error" class="te-error te-row-error">{{ row.error }}</p>
          </td>
          <td class="text-sm te-contents">
            {{ contents(row) }}
            <span v-if="row.status === 'done'" class="text-muted te-sub">{{ size(row.size) }} · {{ row.rows }} rows · {{ row.file_count }} files</span>
          </td>
          <td class="te-right te-actions">
            <button v-if="row.status === 'done'" class="btn btn-sm btn-secondary" :disabled="linking === row.id" @click="download(row)">
              <DownloadIcon class="te-icon" /> Download
            </button>
            <button v-if="row.status !== 'running'" class="btn btn-sm btn-secondary te-icon-btn" :aria-label="`Delete the export from ${when(row.created_at)}`" @click="remove(row)">
              <Trash2Icon class="te-icon" />
            </button>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { Download as DownloadIcon, Trash2 as Trash2Icon } from 'lucide-vue-next'
import StatusBadge from '../common/StatusBadge.vue'
import { systemAPI } from '../../services/api'

const props = defineProps({ tenantId: { type: [String, Number], required: true } })

const exports = ref([])
const running = ref(false)
const starting = ref(false)
const linking = ref(null)
const error = ref('')
const history = ref(false)
const recordings = ref(false)
const passphrase = ref('')
const minPass = ref(12)
const keepHours = ref(72)
let timer = null

watch(recordings, (on) => { if (on) history.value = true })

const keepLabel = computed(() => (keepHours.value % 24 === 0 ? `${keepHours.value / 24} days` : `${keepHours.value} hours`))
const apiError = (e) => e.response?.data?.error || e.message
const when = (v) => (v ? new Date(v).toLocaleString() : '—')
const badge = (s) => ({ done: 'completed', running: 'in_progress', failed: 'failed' }[s] || 'unknown')
const size = (n) => {
  if (n == null || n < 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++ }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}
const contents = (row) => (row.recordings ? 'Setup, history and recordings' : row.history ? 'Setup and history' : 'Setup')

const load = async () => {
  clearTimeout(timer)
  try {
    const res = await systemAPI.listTenantExports(props.tenantId)
    exports.value = res.data || []
    const meta = res._meta || {}
    running.value = !!meta.running
    if (meta.min_passphrase) minPass.value = meta.min_passphrase
    if (meta.keep_hours) keepHours.value = meta.keep_hours
  } catch (e) {
    error.value = 'Couldn\'t load exports: ' + apiError(e)
  }
  if (running.value || exports.value.some(x => x.status === 'running')) timer = setTimeout(load, 2000)
}

const start = async () => {
  starting.value = true
  error.value = ''
  try {
    await systemAPI.exportTenant(props.tenantId, { history: history.value, recordings: recordings.value, passphrase: passphrase.value })
    passphrase.value = ''
  } catch (e) {
    error.value = 'Couldn\'t start the export: ' + apiError(e)
  } finally {
    starting.value = false
  }
  load()
}

// A short-lived link, so the browser downloads the file itself.
const download = async (row) => {
  linking.value = row.id
  try {
    const res = await systemAPI.tenantExportLink(row.id)
    const url = res.data?.url
    if (url) window.location.assign(url)
  } catch (e) {
    error.value = 'Couldn\'t download the export: ' + apiError(e)
  } finally {
    linking.value = null
  }
}

const remove = async (row) => {
  if (!confirm(`Delete the export from ${when(row.created_at)}?`)) return
  try {
    await systemAPI.deleteTenantExport(row.id)
  } catch (e) {
    error.value = apiError(e)
  }
  load()
}

onMounted(load)
onUnmounted(() => clearTimeout(timer))
</script>

<style scoped>
.te-desc { font-size: 13px; color: var(--text-muted); margin: 0 0 20px; max-width: 72ch; line-height: 1.5; }
.te-contents { min-width: 180px; }
.te-sub { display: block; margin-top: 2px; }
.te-form { display: flex; flex-direction: column; gap: 12px; max-width: 640px; }
.te-check { display: flex; gap: 8px; align-items: flex-start; font-size: 14px; }
.te-check input { margin-top: 3px; }
.te-field { display: flex; flex-direction: column; gap: 6px; max-width: 420px; }
.te-buttons { display: flex; gap: 10px; }
.te-error { color: var(--color-danger, #b42318); font-size: 13px; margin-top: 12px; }
.te-row-error { margin-top: 4px; max-width: 36ch; }
.te-table { width: 100%; border-collapse: collapse; margin-top: 24px; font-size: 14px; }
.te-table th { text-align: left; font-size: 12px; text-transform: uppercase; letter-spacing: 0.04em; color: var(--text-muted); padding: 8px; border-bottom: 1px solid var(--border-color); }
.te-table td { padding: 10px 8px; border-bottom: 1px solid var(--border-color); vertical-align: top; }
.te-right { text-align: right; }
.te-actions { white-space: nowrap; }
.te-actions .btn + .btn { margin-left: 6px; }
.te-icon { width: 14px; height: 14px; }
.te-icon-btn { padding-left: 8px; padding-right: 8px; }
</style>
