<template>
  <div class="page-content">
    <div class="view-header">
      <div class="view-header-content">
        <button class="ti-back" @click="leave">← Back to Tenants</button>
        <h1 class="view-header-title">Import a tenant</h1>
        <p class="view-header-subtitle">Create a tenant from an export file made on this or another CallSign server.</p>
      </div>
    </div>

    <!-- 1. The file -->
    <section v-if="step === 'file'" class="ti-panel">
      <form class="ti-form" @submit.prevent="uploadAndCheck">
        <label class="ti-field">
          <span class="form-label">Export file</span>
          <input type="file" accept=".age" class="input" @change="pick" />
          <span class="text-muted text-sm">The <code>tenant-….tar.zst.age</code> file from a tenant's Export section.</span>
        </label>
        <label class="ti-field">
          <span class="form-label">Passphrase</span>
          <input v-model="passphrase" type="password" class="input" autocomplete="off" />
          <span class="text-muted text-sm">The one chosen when the export was made.</span>
        </label>
        <div class="ti-buttons">
          <button type="submit" class="btn btn-primary" :disabled="!file || !passphrase || busy">
            {{ busy ? busyLabel : 'Upload and check' }}
          </button>
        </div>
        <div v-if="progress !== null" class="ti-progress" role="progressbar" :aria-valuenow="progress" aria-valuemin="0" aria-valuemax="100">
          <div class="ti-progress-bar" :style="{ width: progress + '%' }"></div>
        </div>
      </form>
      <p v-if="error" class="ti-error" role="alert">{{ error }}</p>
    </section>

    <!-- 2. What it will create -->
    <section v-else-if="step === 'preview' && preview" class="ti-panel">
      <h2 class="ti-title">{{ preview.name }} <span class="text-muted">· {{ preview.domain }}</span></h2>
      <p class="text-muted text-sm ti-lead">
        Exported {{ when(preview.exported_at) }} from {{ preview.host || 'a CallSign server' }}.
        {{ preview.recordings ? 'Setup, history and call recordings.' : preview.history ? 'Setup and history.' : 'Setup only.' }}
        <template v-if="preview.profile"> Tenant profile: {{ preview.profile }}.</template>
      </p>

      <dl class="ti-counts">
        <div v-for="c in highlights" :key="c.label"><dt>{{ c.label }}</dt><dd>{{ c.n }}</dd></div>
        <div><dt>Rows in all</dt><dd>{{ preview.rows }}</dd></div>
        <div><dt>Files</dt><dd>{{ fileCount }} <span class="text-muted text-sm">({{ size(preview.file_bytes) }})</span></dd></div>
      </dl>

      <div v-if="preview.conflicts.length" class="ti-box ti-box-bad">
        <h3>Can't import yet</h3>
        <ul><li v-for="c in preview.conflicts" :key="c">{{ c }}</li></ul>
        <p class="text-sm">Change or remove those on this server, then check again.</p>
      </div>
      <div v-if="preview.warnings.length" class="ti-box ti-box-warn">
        <h3>Worth knowing</h3>
        <ul><li v-for="w in preview.warnings" :key="w">{{ w }}</li></ul>
      </div>
      <p v-if="preview.ok" class="text-sm ti-note">
        A new tenant is created with this setup. Nothing on this server changes otherwise.
      </p>

      <div class="ti-buttons">
        <button v-if="preview.ok" class="btn btn-primary" :disabled="busy" @click="runImport">{{ busy ? 'Starting…' : 'Import' }}</button>
        <button class="btn btn-secondary" :disabled="busy" @click="check">{{ busy && !preview.ok ? 'Checking…' : 'Check again' }}</button>
        <button class="btn btn-secondary" :disabled="busy" @click="cancel">Cancel</button>
      </div>
      <p v-if="error" class="ti-error" role="alert">{{ error }}</p>
    </section>

    <!-- 3. Importing, then done -->
    <section v-else class="ti-panel">
      <template v-if="status === 'running'">
        <h2 class="ti-title">Importing {{ preview?.name }}…</h2>
        <p class="text-muted text-sm">Creating the tenant, then copying its files. This page updates when it's done.</p>
      </template>
      <template v-else-if="status === 'done'">
        <h2 class="ti-title">{{ preview?.name }} is imported</h2>
        <p class="text-sm ti-lead">Its phones register here once their DNS or provisioning points at this server.</p>
        <div class="ti-buttons">
          <button class="btn btn-primary" @click="$router.push(`/system/tenants/${tenantId}`)">Open the tenant</button>
        </div>
      </template>
      <template v-else>
        <h2 class="ti-title">The import failed</h2>
        <p class="ti-error">{{ error }}</p>
        <div class="ti-buttons">
          <button v-if="tenantId" class="btn btn-secondary" @click="$router.push(`/system/tenants/${tenantId}`)">Open the tenant</button>
          <button class="btn btn-secondary" @click="reset">Start over</button>
        </div>
      </template>
    </section>
  </div>
</template>

<script setup>
import { ref, computed, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { systemAPI } from '../../services/api'

const router = useRouter()
const PIECE = 8 << 20 // under the API's request limit

const step = ref('file')
const file = ref(null)
const passphrase = ref('')
const busy = ref(false)
const busyLabel = ref('')
const progress = ref(null)
const error = ref('')
const importId = ref(null)
const preview = ref(null)
const status = ref('')
const tenantId = ref(null)
let timer = null
let uploaded = null // the file already uploaded as importId

const apiError = (e) => {
  const m = e.response?.data?.error || e.message || ''
  return m.charAt(0).toUpperCase() + m.slice(1)
}
const when = (v) => (v ? new Date(v).toLocaleString() : '—')
const size = (n) => {
  if (n == null || n < 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++ }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

const labels = [
  ['extensions', 'Extensions'], ['users', 'Users'], ['devices', 'Phones'], ['system_numbers', 'Numbers'],
  ['ring_groups', 'Ring groups'], ['ivr_menus', 'IVR menus'], ['queues', 'Queues'], ['voicemail_boxes', 'Voicemail boxes'],
  ['call_records', 'Call records'], ['chat_messages', 'Texts'], ['fax_jobs', 'Faxes'],
]
const highlights = computed(() => labels
  .map(([t, label]) => ({ label, n: preview.value?.tables?.[t] || 0 }))
  .filter(c => c.n > 0))
const fileCount = computed(() => Object.values(preview.value?.files || {}).reduce((a, b) => a + b, 0))

const pick = (e) => {
  file.value = e.target.files?.[0] || null
  if (importId.value && uploaded !== file.value) {
    systemAPI.deleteTenantImport(importId.value).catch(() => {})
    importId.value = null
    uploaded = null
  }
}

const uploadAndCheck = async () => {
  busy.value = true
  error.value = ''
  try {
    // A file already uploaded (the passphrase was wrong) isn't sent again.
    if (!importId.value || uploaded !== file.value) {
      busyLabel.value = 'Uploading…'
      const res = await systemAPI.newTenantImport(file.value.size)
      importId.value = res.data.id
      progress.value = 0
      for (let off = 0; off < file.value.size; off += PIECE) {
        await systemAPI.uploadTenantImport(importId.value, off, file.value.slice(off, off + PIECE))
        progress.value = Math.round(Math.min(off + PIECE, file.value.size) / file.value.size * 100)
      }
      uploaded = file.value
    }
    progress.value = null
    busyLabel.value = 'Checking…'
    await check()
  } catch (e) {
    error.value = apiError(e)
    if (importId.value && uploaded !== file.value) {
      systemAPI.deleteTenantImport(importId.value).catch(() => {})
      importId.value = null
    }
  } finally {
    busy.value = false
    progress.value = null
  }
}

// Opens the file and runs the import without keeping it.
const check = async () => {
  busy.value = true
  error.value = ''
  try {
    const res = await systemAPI.previewTenantImport(importId.value, passphrase.value)
    preview.value = res._meta?.preview
    step.value = 'preview'
  } catch (e) {
    if (step.value !== 'file') error.value = apiError(e)
    else throw e
  } finally {
    busy.value = false
  }
}

const runImport = async () => {
  busy.value = true
  error.value = ''
  try {
    await systemAPI.runTenantImport(importId.value, passphrase.value)
    step.value = 'run'
    status.value = 'running'
    follow()
  } catch (e) {
    error.value = apiError(e)
  } finally {
    busy.value = false
  }
}

const follow = async () => {
  clearTimeout(timer)
  try {
    const res = await systemAPI.getTenantImport(importId.value)
    status.value = res.data.status
    tenantId.value = res.data.tenant_id
    if (status.value === 'failed') error.value = res.data.error
  } catch (e) {
    error.value = apiError(e)
  }
  if (status.value === 'running') timer = setTimeout(follow, 2000)
  else passphrase.value = ''
}

const cancel = async () => {
  if (importId.value) await systemAPI.deleteTenantImport(importId.value).catch(() => {})
  reset()
}

const reset = () => {
  step.value = 'file'
  importId.value = null
  uploaded = null
  preview.value = null
  status.value = ''
  tenantId.value = null
  error.value = ''
  passphrase.value = ''
}

const leave = async () => {
  if (importId.value && step.value !== 'run') await systemAPI.deleteTenantImport(importId.value).catch(() => {})
  router.push('/system/tenants')
}

onUnmounted(() => clearTimeout(timer))
</script>

<style scoped>
.ti-back { background: none; border: 0; padding: 0; color: var(--text-muted); font-size: 13px; cursor: pointer; margin-bottom: 6px; }
.ti-back:hover { color: var(--text-primary, inherit); }
.ti-panel { background: var(--bg-card, white); border: 1px solid var(--border-color); border-radius: var(--radius-md, 8px); padding: 24px; max-width: 760px; }
.ti-form { display: flex; flex-direction: column; gap: 16px; max-width: 480px; }
.ti-field { display: flex; flex-direction: column; gap: 6px; }
.ti-buttons { display: flex; gap: 10px; flex-wrap: wrap; margin-top: 20px; }
.ti-form .ti-buttons { margin-top: 4px; }
.ti-title { font-size: 18px; font-weight: 600; margin: 0 0 6px; }
.ti-lead { margin: 0 0 18px; max-width: 70ch; }
.ti-note { margin-top: 16px; }
.ti-counts { display: grid; grid-template-columns: repeat(auto-fill, minmax(140px, 1fr)); gap: 12px; margin: 0; }
.ti-counts div { border: 1px solid var(--border-color); border-radius: var(--radius-sm, 6px); padding: 10px 12px; }
.ti-counts dt { font-size: 12px; color: var(--text-muted); }
.ti-counts dd { margin: 2px 0 0; font-size: 18px; font-weight: 600; font-variant-numeric: tabular-nums; }
.ti-box { margin-top: 18px; padding: 14px 16px; border-radius: var(--radius-sm, 6px); font-size: 14px; }
.ti-box h3 { font-size: 14px; font-weight: 600; margin: 0 0 6px; }
.ti-box ul { margin: 0 0 4px; padding-left: 18px; }
.ti-box li + li { margin-top: 4px; }
.ti-box-bad { background: #fef3f2; border: 1px solid #fecdca; color: #912018; }
.ti-box-warn { background: #fffaeb; border: 1px solid #fedf89; color: #93370d; }
.ti-error { color: var(--color-danger, #b42318); font-size: 13px; margin-top: 12px; }
.ti-progress { height: 6px; background: var(--border-color); border-radius: 3px; overflow: hidden; }
.ti-progress-bar { height: 100%; background: var(--primary-color, #2563eb); transition: width 0.2s; }
</style>
