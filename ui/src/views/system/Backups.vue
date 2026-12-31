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
      Restoring needs the same <code>ENCRYPTION_KEY</code> and <code>ENCRYPTION_SALT</code> from <code>.env</code>, which backups don't contain.
    </p>
  </section>

  <section class="bk-panel" aria-labelledby="bk-offsite">
    <h3 id="bk-offsite" class="bk-title">Off-site copies</h3>
    <p class="text-muted text-sm bk-lead">
      A backup on this server is lost with it. Each finished backup can also go to S3-compatible storage
      (AWS S3, Backblaze B2, Wasabi, Cloudflare R2, MinIO…).
    </p>
    <form class="bk-offsite" @submit.prevent="saveSettings">
      <label class="bk-check bk-span">
        <input v-model="form.offsite_enabled" type="checkbox" />
        <span>Upload each backup</span>
      </label>
      <label class="bk-field bk-span">
        <span class="form-label">Endpoint</span>
        <input v-model.trim="form.s3_endpoint" class="input" placeholder="https://s3.us-east-1.amazonaws.com" autocomplete="off" spellcheck="false" />
      </label>
      <label class="bk-field">
        <span class="form-label">Bucket</span>
        <input v-model.trim="form.s3_bucket" class="input" autocomplete="off" spellcheck="false" />
      </label>
      <label class="bk-field">
        <span class="form-label">Folder <span class="optional">optional</span></span>
        <input v-model.trim="form.s3_prefix" class="input" placeholder="callsign" autocomplete="off" spellcheck="false" />
      </label>
      <label class="bk-field">
        <span class="form-label">Region</span>
        <input v-model.trim="form.s3_region" class="input" placeholder="us-east-1" autocomplete="off" spellcheck="false" />
      </label>
      <label class="bk-check">
        <input v-model="form.s3_path_style" type="checkbox" />
        <span>Bucket in the path</span>
      </label>
      <label class="bk-field">
        <span class="form-label">Access key</span>
        <input v-model.trim="form.s3_access_key" class="input" autocomplete="off" spellcheck="false" />
      </label>
      <label class="bk-field">
        <span class="form-label">Secret key</span>
        <input v-model="secretKey" type="password" class="input" autocomplete="new-password"
               :placeholder="secretSet ? 'Saved — type to replace' : ''" />
      </label>
      <label class="bk-field">
        <span class="form-label">Keep the last</span>
        <input v-model.number="form.offsite_keep" type="number" min="1" max="3650" class="input bk-keep" />
      </label>
      <label class="bk-field bk-span">
        <span class="form-label">Encrypt to this age public key <span class="optional">recommended</span></span>
        <textarea v-model="form.age_recipient" class="input bk-key" rows="2" placeholder="age1…" spellcheck="false"></textarea>
        <span class="text-muted text-sm">
          Copies are encrypted before they leave this server; only the matching private key opens them.
          Make a key pair with <code>age-keygen -o backup-key.txt</code>, paste its public key (<code>age1…</code>) here,
          and keep the key file off this server: the restore command needs it (<code>--identity</code>).
        </span>
      </label>
      <div class="bk-buttons bk-span">
        <button type="button" class="btn btn-secondary" :disabled="testing" @click="testOffsite">{{ testing ? 'Testing…' : 'Test' }}</button>
        <button type="submit" class="btn btn-primary" :disabled="!dirty || saving">{{ saving ? 'Saving…' : 'Save' }}</button>
        <span v-if="testResult" class="text-sm" :class="testResult.ok ? 'bk-ok' : 'bk-error-inline'" role="status">{{ testResult.text }}</span>
      </div>
    </form>
  </section>

  <div class="table-container">
    <DataTable :columns="columns" :data="backups" :loading="loading">
      <template #created_at="{ value, row }">
        <span>{{ when(value) }}</span>
        <span class="text-muted text-sm"> · {{ row.started_by === 'schedule' ? 'scheduled' : 'by hand' }}</span>
      </template>
      <template #status="{ row }">
        <StatusBadge v-if="row.status !== 'offsite_only'" :status="badge(row.status)" />
        <span v-else class="text-sm">Off-site only</span>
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
      <template #offsite="{ row }">
        <span v-if="row.offsite_status === 'uploaded'" class="text-sm" :title="row.offsite_key">
          Uploaded<template v-if="row.encrypted">, encrypted</template>
        </span>
        <span v-else-if="row.offsite_status === 'uploading'" class="text-sm">Uploading…</span>
        <span v-else-if="row.offsite_status === 'pruned'" class="text-muted text-sm">Removed from storage</span>
        <template v-else-if="row.offsite_status === 'failed'">
          <span class="bk-error-inline text-sm">Failed</span>
          <p class="bk-row-error">{{ row.offsite_error }}</p>
        </template>
        <span v-else class="text-muted">—</span>
      </template>
      <template #actions="{ row }">
        <div class="bk-actions">
          <button v-if="canUpload(row)" class="btn btn-sm btn-secondary" :disabled="running" @click="upload(row)">
            {{ row.offsite_status === 'failed' ? 'Upload again' : 'Upload' }}
          </button>
          <span v-if="row.missing || row.status === 'offsite_only'" class="text-muted text-sm">Archive not on this server</span>
          <button v-else-if="row.status === 'done'" class="btn btn-sm btn-secondary" :disabled="linking === row.id" @click="download(row)">
            <DownloadIcon class="bk-icon-sm" aria-hidden="true" /> Download
          </button>
          <button v-if="row.status !== 'running'" class="btn btn-sm btn-ghost" :aria-label="`Delete the backup from ${when(row.created_at)}`" @click="remove(row)">
            <Trash2Icon class="bk-icon-sm" aria-hidden="true" />
          </button>
        </div>
      </template>
      <template #empty>
        <ArchiveIcon class="empty-icon" />
        <p><template v-if="form.enabled">No backups yet. The first runs at {{ hourLabel(form.hour) }}{{ zone ? ` ${zone}` : '' }}, or back up now.</template><template v-else>No backups yet, and the nightly backup is off.</template></p>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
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
const secretKey = ref('')
const secretSet = ref(false)
const testing = ref(false)
const testResult = ref(null)
const settingKeys = ['enabled', 'hour', 'keep', 'include_recordings', 'offsite_enabled', 's3_endpoint', 's3_region', 's3_bucket',
  's3_prefix', 's3_path_style', 's3_access_key', 'offsite_keep', 'age_recipient']
const form = reactive({ enabled: true, hour: 2, keep: 7, include_recordings: true, offsite_enabled: false, s3_endpoint: '', s3_region: 'us-east-1',
  s3_bucket: '', s3_prefix: '', s3_path_style: true, s3_access_key: '', offsite_keep: 30, age_recipient: '' })

const columns = computed(() => [
  { key: 'created_at', label: 'Started' },
  ...(backups.value.some((b) => b.server) ? [{ key: 'server', label: 'Server' }] : []),
  { key: 'status', label: 'Status' },
  { key: 'size', label: 'Size', align: 'right' },
  { key: 'contents', label: 'Contains' },
  { key: 'offsite', label: 'Off-site' },
  { key: 'actions', label: '', align: 'right' },
])

const dirty = computed(() => !!saved.value && (secretKey.value !== '' || settingKeys.some(k => form[k] !== saved.value[k])))
const canUpload = (row) => saved.value?.offsite_enabled && row.status === 'done' && !row.missing && ['', 'failed', undefined].includes(row.offsite_status)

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
    secretSet.value = !!meta.s3_secret_set
    error.value = ''
  } catch (e) {
    error.value = 'Couldn\'t load backups: ' + apiError(e)
  } finally {
    loading.value = false
  }
  clearTimeout(timer)
  // follow a running backup or upload
  if (running.value || backups.value.some(b => b.offsite_status === 'uploading')) timer = setTimeout(load, 3000)
}

const saveSettings = async () => {
  saving.value = true
  try {
    const body = { ...form }
    if (secretKey.value) body.s3_secret_key = secretKey.value
    const res = await systemAPI.updateBackupSettings(body)
    saved.value = { ...res.data }
    Object.assign(form, res.data)
    secretSet.value = !!res._meta?.s3_secret_set
    secretKey.value = ''
    error.value = ''
  } catch (e) {
    error.value = 'Couldn\'t save the settings: ' + apiError(e)
  } finally {
    saving.value = false
  }
}

// Writes and removes a small file with the settings as they are on the
// page (the saved secret key when none is typed).
const testOffsite = async () => {
  testing.value = true
  testResult.value = null
  try {
    const body = { ...form }
    if (secretKey.value) body.s3_secret_key = secretKey.value
    await systemAPI.testBackupOffsite(body)
    testResult.value = { ok: true, text: 'Works: CallSign can write, list and delete there.' }
  } catch (e) {
    testResult.value = { ok: false, text: apiError(e) }
  } finally {
    testing.value = false
  }
}

const upload = async (row) => {
  try {
    await systemAPI.uploadBackup(row.id)
  } catch (e) {
    error.value = 'Couldn\'t start the upload: ' + apiError(e)
  }
  load()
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
  const msg = row.status === 'offsite_only'
    ? `Forget the backup from ${when(row.created_at)}? Its off-site copy stays in the bucket until it's pruned there.`
    : `Delete the backup from ${when(row.created_at)}? Its archive is removed from this server and can't be recovered here${row.offsite_status === 'uploaded' ? ' (its off-site copy stays)' : ''}.`
  if (!(await askFirst(msg, row.status === 'offsite_only' ? 'Forget' : 'Delete'))) return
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
.empty-icon { width: 48px; height: 48px; opacity: 0.5; }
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
.bk-lead { margin: -4px 0 12px; max-width: 72ch; }
.bk-offsite { display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: 14px 20px; align-items: end; max-width: 880px; }
.bk-span { grid-column: 1 / -1; }
.bk-key { font-family: var(--font-mono, monospace); font-size: 13px; resize: vertical; }
.bk-buttons { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.bk-ok { color: var(--status-good, #027a48); }
.bk-error-inline { color: var(--color-danger, #b42318); }
.bk-icon-sm { width: 14px; height: 14px; }
</style>
