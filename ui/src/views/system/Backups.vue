<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Backups</h2>
      <p class="text-muted text-sm">
        The database and the files CallSign keeps (voicemail, faxes, recordings, tenant audio) in one archive.
      </p>
    </div>
    <div class="header-actions">
      <button class="btn btn-primary" :disabled="running || starting" @click="runNow">
        <ArchiveIcon class="bk-icon" aria-hidden="true" /> {{ running ? 'Backing up…' : 'Back up now' }}
      </button>
    </div>
  </div>

  <p v-if="error" class="bk-error" role="alert">{{ error }}</p>

  <section class="bk-panel" aria-labelledby="bk-schedule">
    <h3 id="bk-schedule" class="bk-title">Schedule</h3>
    <form class="bk-form" @submit.prevent="saveSettings">
      <label class="bk-check">
        <input v-model="form.enabled" type="checkbox" />
        <span>Back up every night</span>
      </label>
      <label class="bk-field">
        <span class="form-label">At</span>
        <select v-model.number="form.hour" class="input" :disabled="!form.enabled">
          <option v-for="h in 24" :key="h - 1" :value="h - 1">{{ hourLabel(h - 1) }}{{ zone ? ` ${zone}` : '' }}</option>
        </select>
      </label>
      <label class="bk-field">
        <span class="form-label">Keep the last</span>
        <input v-model.number="form.keep" type="number" min="1" max="365" class="input bk-keep" required />
      </label>
      <label class="bk-check">
        <input v-model="form.include_recordings" type="checkbox" />
        <span>Include call recordings</span>
      </label>
      <button type="submit" class="btn btn-secondary" :disabled="!dirty || saving">{{ saving ? 'Saving…' : 'Save' }}</button>
    </form>
    <p class="text-muted text-sm bk-note">
      The hour is the server's time<template v-if="zone"> ({{ zone }})</template>; times in the list are yours. Recordings are often most of a backup's size; without them, a backup is mostly the database.
      Backups are written to <code>{{ folder }}</code><template v-if="freeBytes >= 0">, which has {{ size(freeBytes) }} free</template>.
    </p>
    <p class="text-muted text-sm bk-note">
      Keep a copy somewhere else too: a backup on the same server is lost with it. Restoring needs the same
      <code>ENCRYPTION_KEY</code> from <code>.env</code>, which backups don't contain.
    </p>
  </section>

  <div class="table-container">
    <DataTable :columns="columns" :data="backups" :loading="loading">
      <template #created_at="{ value, row }">
        <span>{{ when(value) }}</span>
        <span class="text-muted text-sm"> · {{ row.started_by === 'schedule' ? 'scheduled' : 'by hand' }}</span>
      </template>
      <template #status="{ row }">
        <StatusBadge :status="badge(row.status)" />
        <p v-if="row.error" class="bk-row-error">{{ row.error }}</p>
      </template>
      <template #size="{ row }">
        <span v-if="row.status === 'done'">{{ size(row.size) }}</span>
        <span v-else class="text-muted">—</span>
      </template>
      <template #contents="{ row }">
        <span v-if="row.status === 'done'" class="text-sm">
          Database, {{ row.files }} {{ row.files === 1 ? 'file' : 'files' }}<template v-if="!row.includes_recordings">, no recordings</template>
        </span>
        <span v-else class="text-muted">—</span>
      </template>
      <template #actions="{ row }">
        <div class="bk-actions">
          <span v-if="row.missing" class="text-muted text-sm">Archive not on this server</span>
          <button v-else-if="row.status === 'done'" class="btn btn-sm btn-secondary" :disabled="linking === row.id" @click="download(row)">
            <DownloadIcon class="bk-icon-sm" aria-hidden="true" /> Download
          </button>
          <button v-if="row.status !== 'running'" class="btn btn-sm btn-ghost" :aria-label="`Delete the backup from ${when(row.created_at)}`" @click="remove(row)">
            <Trash2Icon class="bk-icon-sm" aria-hidden="true" />
          </button>
        </div>
      </template>
    </DataTable>
    <div v-if="!loading && backups.length === 0" class="empty-state">
      <ArchiveIcon class="empty-icon" />
      <p><template v-if="form.enabled">No backups yet. The first runs at {{ hourLabel(form.hour) }}{{ zone ? ` ${zone}` : '' }}, or back up now.</template><template v-else>No backups yet, and the nightly backup is off.</template></p>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted, onUnmounted } from 'vue'
import { Archive as ArchiveIcon, Download as DownloadIcon, Trash2 as Trash2Icon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { systemAPI } from '../../services/api'

const backups = ref([])
const loading = ref(true)
const running = ref(false)
const starting = ref(false)
const saving = ref(false)
const linking = ref(null)
const error = ref('')
const folder = ref('')
const freeBytes = ref(-1)
const zone = ref('')
const saved = ref(null)
const form = reactive({ enabled: true, hour: 2, keep: 7, include_recordings: true })

const columns = [
  { key: 'created_at', label: 'Started' },
  { key: 'status', label: 'Status' },
  { key: 'size', label: 'Size', align: 'right' },
  { key: 'contents', label: 'Contains' },
  { key: 'actions', label: '', align: 'right' },
]

const dirty = computed(() => saved.value && ['enabled', 'hour', 'keep', 'include_recordings'].some(k => form[k] !== saved.value[k]))

const apiError = (e) => e.response?.data?.error || e.message
const hourLabel = (h) => `${String(h).padStart(2, '0')}:00`
const when = (v) => (v ? new Date(v).toLocaleString() : '—')
const badge = (s) => ({ done: 'completed', running: 'in_progress', failed: 'failed' }[s] || 'unknown')
const size = (n) => {
  if (n == null || n < 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++ }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

let timer = null
const load = async () => {
  try {
    const res = await systemAPI.listBackups()
    backups.value = Array.isArray(res.data) ? res.data : []
    const meta = res._meta || {}
    running.value = !!meta.running
    folder.value = meta.folder || ''
    freeBytes.value = meta.free_bytes ?? -1
    zone.value = meta.server_time_zone || ''
    if (meta.settings && !dirty.value) {
      Object.assign(form, meta.settings)
      saved.value = { ...meta.settings }
    }
    error.value = ''
  } catch (e) {
    error.value = 'Couldn\'t load backups: ' + apiError(e)
  } finally {
    loading.value = false
  }
  clearTimeout(timer)
  if (running.value) timer = setTimeout(load, 3000) // follow a running backup
}

const saveSettings = async () => {
  saving.value = true
  try {
    const res = await systemAPI.updateBackupSettings({ ...form })
    saved.value = { ...res.data }
    Object.assign(form, res.data)
    error.value = ''
  } catch (e) {
    error.value = 'Couldn\'t save the schedule: ' + apiError(e)
  } finally {
    saving.value = false
  }
}

const runNow = async () => {
  starting.value = true
  try {
    await systemAPI.runBackup()
  } catch (e) {
    error.value = apiError(e)
  } finally {
    starting.value = false
    load()
  }
}

// A short-lived link, so the browser downloads the archive itself
// rather than holding it in memory.
const download = async (row) => {
  linking.value = row.id
  try {
    const res = await systemAPI.backupDownloadLink(row.id)
    const url = res.data?.url
    if (url) window.location.assign(url)
  } catch (e) {
    error.value = 'Couldn\'t download the backup: ' + apiError(e)
  } finally {
    linking.value = null
  }
}

const remove = async (row) => {
  if (!confirm(`Delete the backup from ${when(row.created_at)}? Its archive is removed from the server and can't be recovered.`)) return
  try {
    await systemAPI.deleteBackup(row.id)
    load()
  } catch (e) {
    error.value = 'Couldn\'t delete the backup: ' + apiError(e)
  }
}

onMounted(load)
onUnmounted(() => clearTimeout(timer))
</script>

<style scoped>
.bk-panel {
  background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md, 8px);
  padding: 16px 20px; margin-bottom: 20px;
}
.bk-title { margin: 0 0 12px; font-size: 15px; }
.bk-form { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 16px 24px; }
.bk-field { display: flex; flex-direction: column; gap: 4px; }
.bk-check { display: flex; align-items: center; gap: 8px; min-height: 36px; }
.bk-keep { width: 90px; }
.bk-note { margin: 12px 0 0; max-width: 72ch; }
.bk-error { color: var(--color-danger, #b42318); margin: 0 0 12px; }
.bk-row-error { margin: 4px 0 0; font-size: 12px; color: var(--color-danger, #b42318); max-width: 48ch; }
.bk-actions { display: flex; justify-content: flex-end; gap: 6px; }
.bk-icon { width: 16px; height: 16px; }
.bk-icon-sm { width: 14px; height: 14px; }
</style>
