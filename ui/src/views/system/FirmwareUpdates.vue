<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Firmware Updates</h2>
      <p class="text-muted text-sm">
        Upload a version, try it on one phone, then use it for every phone of its models. Phones install it themselves and restart to do so.
      </p>
    </div>
    <div class="header-actions">
      <button v-if="!adding" class="btn btn-primary" @click="openForm"><UploadIcon class="fw-icon" aria-hidden="true" /> Add a version</button>
    </div>
  </div>

  <p v-if="error" class="fw-error" role="alert">{{ error }}</p>

  <section v-if="adding" class="fw-panel" aria-labelledby="fw-add">
    <h3 id="fw-add" class="fw-title">Add a version</h3>
    <form class="fw-form" @submit.prevent="upload">
      <label class="fw-field">
        <span class="form-label">Make</span>
        <select v-model="form.manufacturer" class="input" :disabled="busy" required>
          <option value="" disabled>Choose…</option>
          <option v-for="m in makes" :key="m.name" :value="m.name">{{ m.name }}</option>
        </select>
      </label>
      <label class="fw-field">
        <span class="form-label">Version</span>
        <input v-model.trim="form.version" class="input" :placeholder="make?.version" autocomplete="off" spellcheck="false" :disabled="busy" required />
        <span class="text-muted text-sm">As the phone shows it, so CallSign can tell which phones have it.</span>
      </label>
      <label class="fw-field fw-span">
        <span class="form-label">Models</span>
        <input v-model="form.models" class="input" :placeholder="make?.models" autocomplete="off" spellcheck="false" :disabled="busy" required />
        <span class="text-muted text-sm">
          Every model this file is for, separated by commas. The maker's release notes list them; a file for another model can fail to install.
        </span>
      </label>
      <label class="fw-field fw-span">
        <span class="form-label">File{{ make ? ` (${make.ext})` : '' }}</span>
        <input ref="fileInput" type="file" :accept="make?.ext" class="input" :disabled="busy" required @change="file = $event.target.files?.[0] || null" />
        <span class="text-muted text-sm">
          Unzip the maker's download first.<template v-if="form.manufacturer === 'Grandstream'"> Keep the file's name: the phone asks for it by that name.</template>
        </span>
      </label>
      <label class="fw-field fw-span">
        <span class="form-label">Notes <span class="optional">optional</span></span>
        <textarea v-model="form.release_notes" class="input" rows="2" :disabled="busy"></textarea>
      </label>
      <p v-if="formError" class="fw-error fw-span" role="alert">{{ formError }}</p>
      <div class="fw-buttons fw-span">
        <button type="submit" class="btn btn-primary" :disabled="busy">{{ busy ? `Uploading… ${progress}%` : 'Upload' }}</button>
        <button type="button" class="btn btn-secondary" @click="closeForm">Cancel</button>
        <span class="text-muted text-sm">No phone gets it until you say so.</span>
      </div>
      <progress v-if="busy" class="fw-progress fw-span" :value="progress" max="100" aria-label="Upload progress"></progress>
    </form>
  </section>

  <p v-if="loading" class="text-muted">Loading…</p>
  <div v-else-if="!versions.length && !adding && !error" class="fw-panel">
    <h3 class="fw-title">No versions yet</h3>
    <p class="text-muted text-sm fw-note">Phones keep the firmware they have. Add a version to update them from here.</p>
  </div>

  <article v-for="v in versions" :key="v.id" class="fw-panel" :aria-labelledby="`fw-${v.id}`">
    <div class="fw-head">
      <div>
        <h3 :id="`fw-${v.id}`" class="fw-title">
          {{ v.manufacturer }} {{ v.version }}
          <span v-if="v.in_use" class="fw-tag">In use</span>
        </h3>
        <p class="text-muted text-sm fw-note">{{ v.models.join(', ') }} · {{ v.file_name || 'no file' }}<template v-if="v.ready"> · {{ size(v.file_size) }}</template> · added {{ day(v.created_at) }}</p>
        <p v-if="!v.ready" class="fw-error fw-note">This upload didn't finish. Delete it and add the version again.</p>
        <p v-else-if="v.file_missing" class="fw-error fw-note">The file is missing on the server. Delete this version and upload it again.</p>
        <p v-else class="text-sm fw-note">{{ summary(v) }}</p>
        <p v-if="v.release_notes" class="text-sm fw-note fw-notes">{{ v.release_notes }}</p>
      </div>
      <div class="fw-actions">
        <template v-if="v.ready && !v.file_missing">
          <button v-if="!v.in_use" class="btn btn-secondary" :disabled="acting" @click="setInUse(v, true)">Use for all phones</button>
          <button v-if="v.counts.waiting" class="btn btn-secondary" :disabled="acting" @click="tell(v)">Update phones now</button>
        </template>
        <button v-if="v.in_use" class="btn btn-secondary" :disabled="acting" @click="setInUse(v, false)">Stop using</button>
        <button v-if="v.phones" class="btn btn-secondary" :aria-expanded="open === v.id" @click="toggle(v)">{{ open === v.id ? 'Hide phones' : 'Phones' }}</button>
        <button v-if="!v.in_use" class="btn btn-secondary" :disabled="acting" @click="remove(v)">Delete</button>
      </div>
    </div>

    <div v-if="open === v.id" class="fw-phones">
      <p v-if="!phones" class="text-muted text-sm">Loading…</p>
      <table v-else class="fw-table">
        <thead><tr><th>Phone</th><th>Tenant</th><th>Last reported</th><th>This version</th><th><span class="sr-only">Actions</span></th></tr></thead>
        <tbody>
          <tr v-for="p in phones" :key="p.id">
            <td data-label="Phone">{{ p.name || p.mac }}<span class="text-muted text-sm"> · {{ p.model }}</span></td>
            <td data-label="Tenant">{{ p.tenant }}</td>
            <td data-label="Last reported" class="text-sm">{{ p.agent || 'Nothing yet' }}<div v-if="p.last_fetch" class="text-muted">{{ new Date(p.last_fetch).toLocaleString() }}</div></td>
            <td data-label="This version" class="text-sm">{{ stateLabel(p) }}</td>
            <td class="fw-row-action">
              <button v-if="p.trial" class="btn btn-secondary" :disabled="acting" @click="untry(v, p)">End trial</button>
              <button v-else-if="p.state === 'not_sent' && v.ready && !v.file_missing" class="btn btn-secondary" :disabled="acting" @click="tryOn(v, p)">Try on this phone</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </article>

  <p class="text-muted text-sm fw-foot">
    Works with the built-in templates for Yealink, Grandstream, Cisco SPA504G and Snom D785 phones. Poly, Cisco 8841, Fanvil and Snom 7xx
    phones can't be updated from here. A phone must fetch its settings from CallSign, and its own template must have a place for the
    firmware's address, as the built-in ones do. Phones on very old firmware may need a version in between: see the maker's release notes.
  </p>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, inject, onMounted, onUnmounted } from 'vue'
import { Upload as UploadIcon } from 'lucide-vue-next'
import { systemAPI } from '../../services/api'

const toast = inject('toast', null)
const PIECE = 8 << 20 // under the API's request limit

const makes = [
  { name: 'Yealink', ext: '.rom', models: 'T43U, T46U, T48U', version: '108.86.0.45' },
  { name: 'Grandstream', ext: '.bin', models: 'GXP2130', version: '1.0.11.79' },
  { name: 'Cisco', ext: '.bin', models: 'SPA504G', version: '7.6.2' },
  { name: 'Snom', ext: '.bin', models: 'D785', version: '10.1.184.14' },
]

const versions = ref([])
const loading = ref(true)
const error = ref('')
const acting = ref(false)
const open = ref(null)
const phones = ref(null)

const adding = ref(false)
const busy = ref(false)
const progress = ref(0)
const formError = ref('')
const file = ref(null)
const fileInput = ref(null)
const blank = () => ({ manufacturer: '', version: '', models: '', release_notes: '' })
const form = ref(blank())
const make = computed(() => makes.find(m => m.name === form.value.manufacturer))
let uploadRun = 0 // changes when an upload is cancelled

const say = (text, kind = 'success') => toast?.[kind]?.(text)
const day = (v) => new Date(v).toLocaleDateString()
const phonesText = (n) => `${n} ${n === 1 ? 'phone' : 'phones'}`
const size = (n) => (n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`)

const summary = (v) => {
  if (!v.phones) return 'No phones of these models yet.'
  const c = v.counts
  return [
    c.updated && `${phonesText(c.updated)} up to date`,
    c.waiting && `${phonesText(c.waiting)} waiting to update`,
    c.not_sent && `${phonesText(c.not_sent)} not being sent it`,
    c.unsupported && `${phonesText(c.unsupported)} whose template can't send firmware`,
  ].filter(Boolean).join(', ') + '.'
}
const stateLabel = (p) => ({
  updated: 'Up to date', waiting: 'Waiting to update', not_sent: 'Not sent', unsupported: "Template can't send firmware",
}[p.state] + (p.trial ? ' (trial)' : ''))

const load = async () => {
  try {
    const res = await systemAPI.listFirmware()
    versions.value = res.data || []
    error.value = ''
  } catch (e) {
    error.value = e.message || "Couldn't load the versions"
  } finally {
    loading.value = false
  }
}
const loadPhones = async (id) => {
  try {
    const res = await systemAPI.getFirmware(id)
    if (open.value === id) phones.value = res._meta?.phones || []
  } catch (e) {
    if (open.value === id) open.value = null
    say(e.message, 'error')
  }
}
const refresh = () => Promise.all([load(), open.value ? loadPhones(open.value) : null])
const toggle = (v) => {
  open.value = open.value === v.id ? null : v.id
  phones.value = null
  if (open.value) loadPhones(v.id)
}

const act = async (fn) => {
  acting.value = true
  try {
    await fn()
  } catch (e) {
    say(e.message || 'That didn\'t work', 'error')
  } finally {
    acting.value = false
    await refresh()
  }
}

const setInUse = async (v, inUse) => {
  const due = v.counts.waiting + v.counts.not_sent
  const ask = inUse
    ? `Use ${v.manufacturer} ${v.version} for ${v.models.join(', ')}?\n\n${due ? `${phonesText(due)} will install it and restart the next time ${due === 1 ? 'it fetches' : 'they fetch'} settings, which can be at any time.` : 'New phones of these models will get it.'}`
    : `Stop using ${v.manufacturer} ${v.version}? Phones that have it keep it.`
  if (!(await askFirst(ask, inUse ? 'Use it' : 'Stop using it', { danger: false }))) return
  act(async () => {
    await systemAPI.setFirmwareInUse(v.id, inUse)
    say(inUse ? 'Version in use' : 'No longer in use')
  })
}
const tell = async (v) => {
  if (!(await askFirst(`Update ${phonesText(v.counts.waiting)} now?\n\nEach one that's signed in is told, a few seconds apart, and restarts to install the version. The others update when they next fetch their settings.`, 'Update', { danger: false }))) return
  act(async () => {
    const res = await systemAPI.tellFirmwarePhones(v.id)
    const n = res.data?.phones ?? v.counts.waiting
    say(`Telling ${phonesText(n)}. They show as up to date once they're back.`)
  })
}
const tryOn = async (v, p) => {
  if (!(await askFirst(`Try ${v.version} on ${p.name || p.mac}? The phone restarts to install it.`, 'Try it', { danger: false }))) return
  act(async () => {
    const res = await systemAPI.tryFirmware(v.id, p.id)
    say(res.data?.told ? 'The phone was told to update' : "Saved. The phone isn't signed in, so it updates when it next fetches its settings.")
  })
}
const untry = (v, p) => act(async () => {
  await systemAPI.untryFirmware(v.id, p.id)
  say('Trial ended. The phone keeps the version if it has already installed it.')
})
const remove = async (v) => {
  if (!(await askFirst(`Delete ${v.manufacturer} ${v.version} and its file? Phones that have it keep it.`, 'Delete'))) return
  act(async () => {
    await systemAPI.deleteFirmware(v.id)
    if (open.value === v.id) open.value = null
    say('Version deleted')
  })
}

const openForm = () => { form.value = blank(); file.value = null; formError.value = ''; adding.value = true }
const closeForm = () => { uploadRun++; adding.value = false; busy.value = false }

const upload = async () => {
  const run = ++uploadRun
  const f = file.value
  if (!f) { formError.value = 'Choose a file'; return }
  busy.value = true
  progress.value = 0
  formError.value = ''
  let id = null
  try {
    const res = await systemAPI.createFirmware({
      ...form.value, models: form.value.models.split(','), file_name: f.name, file_size: f.size,
    })
    id = res.data.id
    for (let off = 0; off < f.size; off += PIECE) {
      if (run !== uploadRun) throw new Error('cancelled')
      await systemAPI.uploadFirmwarePiece(id, off, f.slice(off, off + PIECE))
      if (run === uploadRun) progress.value = Math.round(Math.min(off + PIECE, f.size) / f.size * 100)
    }
    if (run !== uploadRun) throw new Error('cancelled')
    adding.value = false
    say('Uploaded. Try it on a phone before using it for all of them.')
  } catch (e) {
    if (id) await systemAPI.deleteFirmware(id).catch(() => {})
    if (run === uploadRun) formError.value = e.message || 'The upload failed'
  } finally {
    if (run === uploadRun) busy.value = false
    await load()
  }
}

onMounted(load)
onUnmounted(() => { uploadRun++ })
</script>

<style scoped>
.fw-panel { background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md, 8px); padding: 16px 20px; margin-bottom: 16px; }
.fw-title { margin: 0; font-size: 15px; }
.fw-tag { margin-left: 8px; padding: 2px 8px; border: 1px solid currentColor; border-radius: 999px; font-size: 11px; font-weight: 600; color: var(--status-good, #027a48); }
.fw-form { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 14px 20px; align-items: start; max-width: 720px; margin-top: 14px; }
.fw-field { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.fw-span { grid-column: 1 / -1; }
.fw-buttons { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.fw-progress { width: 100%; }
.fw-note { margin: 4px 0 0; max-width: 72ch; overflow-wrap: anywhere; }
.fw-notes { white-space: pre-line; }
.fw-error { color: var(--color-danger, #b42318); margin: 0 0 12px; }
.fw-error.fw-note { margin: 4px 0 0; }
.fw-head { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 12px 24px; }
.fw-head > div:first-child { flex: 1 1 320px; min-width: 0; }
.fw-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: flex-start; }
.fw-phones { margin-top: 14px; border-top: 1px solid var(--border-color); padding-top: 8px; }
.fw-table { width: 100%; border-collapse: collapse; }
.fw-table th { text-align: left; font-size: 12px; font-weight: 600; color: var(--text-muted); padding: 6px 12px 6px 0; }
.fw-table td { padding: 8px 12px 8px 0; border-top: 1px solid var(--border-color); vertical-align: top; overflow-wrap: anywhere; }
.fw-row-action { text-align: right; }
.fw-foot { max-width: 80ch; }
.fw-icon { width: 16px; height: 16px; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
@media (max-width: 720px) {
  .fw-table thead { display: none; }
  .fw-table tr { display: block; padding: 10px 0; border-top: 1px solid var(--border-color); }
  .fw-table td { display: block; border: 0; padding: 2px 0; }
  .fw-table td[data-label]::before { content: attr(data-label) ': '; color: var(--text-muted); font-size: 12px; }
  .fw-row-action { text-align: left; }
}
</style>
