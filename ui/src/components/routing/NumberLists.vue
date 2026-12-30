<template>
  <div>
    <div class="view-header">
      <div>
        <component :is="provider ? 'h3' : 'h2'">Number Lists</component>
        <p class="text-muted text-sm intro">
          Lists of numbers for {{ provider ? 'carrier routes' : 'routing rules' }} to match, such as those local to an office. Upload one, or have CallSign fetch it from an address on a schedule.
          <template v-if="provider">Allow a list to a tenant under Tenants → Call Routing, and its admins can use it in their own rules.</template>
          <template v-else>Then pick it in a <router-link to="/admin/routing-rules">routing rule</router-link>.</template>
        </p>
      </div>
      <button class="btn-primary" @click="openNew">+ New List</button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <p v-else-if="!lists.length" class="note plain">No number lists yet.</p>
    <div v-else class="table-wrap">
      <table class="rules">
        <thead><tr><th>List</th><th>Numbers</th><th>Comes from</th><th>Used by</th><th><span class="sr-only">Actions</span></th></tr></thead>
        <tbody>
          <tr v-for="l in lists" :key="l.id">
            <td>
              <strong>{{ l.name }}</strong>
              <span v-if="l.description" class="sub">{{ l.description }}</span>
              <span v-if="l.unknown_trunks.length" class="sub warn">Names trunks {{ provider ? "that don't exist" : "you can't use" }}: {{ l.unknown_trunks.join(', ') }}</span>
            </td>
            <td>{{ l.entries.toLocaleString() }}<span v-if="!l.entries" class="sub warn">Rules skip an empty list</span></td>
            <td>
              <template v-if="l.source_url">
                {{ host(l.source_url) }}
                <span class="sub">{{ everyText(l.every_minutes) }}{{ l.loaded_at ? `; last fetched ${when(l.loaded_at)}` : '' }}</span>
                <span v-if="l.last_error" class="sub warn">
                  {{ when(l.checked_at) }}: {{ l.last_error }}.{{ l.entries ? ' The numbers from before are still used.' : '' }}
                  <button v-if="l.shrunk" class="btn-link" :disabled="busyId === l.id" @click="refresh(l, true)">Use the shorter list</button>
                </span>
              </template>
              <template v-else>Uploaded<span class="sub">{{ l.loaded_at ? when(l.loaded_at) : '' }}</span></template>
            </td>
            <td>
              {{ l.rules.length ? l.rules.join(', ') : l.tenant_rules ? '' : '—' }}
              <span v-if="l.tenant_rules" class="sub">{{ l.tenant_rules === 1 ? "1 tenant's rule" : `${l.tenant_rules} tenants' rules` }}</span>
            </td>
            <td class="actions">
              <button v-if="l.source_url" class="btn-link" :disabled="busyId === l.id" @click="refresh(l, false)">{{ busyId === l.id ? 'Fetching…' : 'Fetch now' }}</button>
              <button class="btn-link" @click="openNumbers(l)">Numbers</button>
              <button class="btn-link" @click="openEdit(l)">Edit</button>
              <button class="btn-link danger" @click="remove(l)">Delete</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <Teleport to="body">
      <div v-if="form" class="modal-overlay" @click.self="close">
        <form class="modal-card" role="dialog" aria-modal="true" :aria-label="form.id ? 'Edit number list' : 'New number list'" autocomplete="off" @submit.prevent="save">
          <div class="modal-header">
            <h3>{{ form.id ? 'Edit number list' : 'New number list' }}</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <FormField label="Name" for="nl-name" required>
              <input id="nl-name" ref="nameInput" v-model="form.name" class="input-field" maxlength="80" placeholder="e.g. Local calls">
            </FormField>
            <FormField label="Description" for="nl-desc" optional>
              <input id="nl-desc" v-model="form.description" class="input-field" maxlength="200">
            </FormField>
            <FormField v-if="provider" label="Country" for="nl-country" hint="How numbers without a + are written.">
              <select id="nl-country" v-model="form.country" class="input-field">
                <option v-for="c in countries" :key="c.code" :value="c.code">{{ c.name }}</option>
              </select>
            </FormField>
            <FormField label="Numbers come from" for="nl-from">
              <select id="nl-from" v-model="form.from" class="input-field">
                <option value="upload">A file, or typed in</option>
                <option value="url">An address, fetched on a schedule</option>
              </select>
            </FormField>

            <template v-if="form.from === 'url'">
              <FormField label="Address" for="nl-url" required>
                <input id="nl-url" v-model="form.source_url" class="input-field code" type="url" placeholder="https://" spellcheck="false">
              </FormField>
              <FormField label="Fetch it" for="nl-every">
                <select id="nl-every" v-model.number="form.every_minutes" class="input-field">
                  <option v-for="[m, text] in intervals" :key="m" :value="m">{{ text }}</option>
                </select>
              </FormField>
              <div class="row2">
                <FormField label="Header to send" for="nl-hname" optional hint="If the address needs a key, such as Authorization.">
                  <input id="nl-hname" v-model="form.header_name" class="input-field" maxlength="64" spellcheck="false">
                </FormField>
                <FormField v-if="form.header_name" label="Its value" for="nl-hvalue" :hint="form.has_secret ? 'Saved. Enter it again to change it, or when the address changes.' : ''">
                  <input id="nl-hvalue" v-model="form.header_value" class="input-field" type="password" autocomplete="new-password">
                </FormField>
              </div>
            </template>
            <template v-else>
              <FormField label="Numbers" for="nl-numbers" :required="!form.id"
                :hint="form.id && form.entries ? `Leave empty to keep the ${form.entries.toLocaleString()} there now. Anything here replaces all of them.` : ''">
                <textarea id="nl-numbers" v-model="form.numbers" class="input-field code" rows="6" spellcheck="false" :placeholder="EXAMPLE"></textarea>
              </FormField>
              <div><button type="button" class="btn-secondary" @click="fileInput.click()">Choose a file</button>
                <input ref="fileInput" type="file" accept=".csv,.txt,.json,text/plain,text/csv,application/json" class="sr-only" tabindex="-1" aria-label="File with numbers" @change="readFile"></div>
            </template>
            <details class="help">
              <summary>What a list looks like</summary>
              <p>One number or start of a number on each line. Each X is any digit, so <code>236338XXXX</code> is every ten-digit number starting with 236338. Start with + and the country code for other countries.</p>
              <p>A line can also name the trunks to use, in order, and how to send the number:</p>
              <pre>number,trunks,send
236338XXXX,carrier-a;carrier-b,XXXXXXXXXX
604200XXXX</pre>
              <p>JSON works as well: <code>{"numbers": [{"number": "236338XXXX", "trunks": ["carrier-a"]}]}</code>, and so do dial plan files with <code>Pattern_</code> lines.</p>
              <p>If any line can't be read, none of the new list is used.</p>
            </details>
            <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="close">Cancel</button>
            <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? (form.from === 'url' ? 'Fetching…' : 'Saving…') : 'Save list' }}</button>
          </div>
        </form>
      </div>

      <div v-if="viewing" class="modal-overlay" @click.self="close">
        <div class="modal-card" role="dialog" aria-modal="true" :aria-label="`Numbers on ${viewing.name}`">
          <div class="modal-header">
            <h3>{{ viewing.name }}</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <form class="search-row" @submit.prevent="find">
              <input v-model="search" class="input-field code" inputmode="tel" type="search" placeholder="A number, or some digits" aria-label="Find a number">
              <button type="submit" class="btn-secondary">Find</button>
            </form>
            <p v-if="found.number" class="note" :class="found.match ? 'good' : 'plain'" role="status">
              {{ found.number }} {{ found.match ? `is on the list, by ${rowText(found.match)}.` : "isn't on the list." }}
            </p>
            <p v-if="viewError" class="form-error" role="alert">{{ viewError }}</p>
            <div v-if="rows.length" class="table-wrap">
              <table class="rules">
                <thead><tr><th>Number</th><th>Trunks</th><th>Sent as</th></tr></thead>
                <tbody><tr v-for="r in rows" :key="r.prefix + r.length"><td><code>{{ rowText(r) }}</code></td><td>{{ r.trunks?.join(', then ') || '—' }}</td><td><code>{{ r.send || '—' }}</code></td></tr></tbody>
              </table>
            </div>
            <p v-if="rows.length === 100" class="text-muted text-sm">The first 100 are shown.</p>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
// Manages number lists: a tenant's own, or the provider's.
import { ref, inject, nextTick, onMounted, onBeforeUnmount } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import { numberListsAPI, systemNumberListsAPI } from '@/services/api'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const props = defineProps({ provider: { type: Boolean, default: false } })
const api = props.provider ? systemNumberListsAPI : numberListsAPI
const toast = inject('toast', null)
const EXAMPLE = '236338XXXX\n604200XXXX'
const PRESETS = [[15, 'Every 15 minutes'], [60, 'Every hour'], [360, 'Every 6 hours'], [1440, 'Every day'], [10080, 'Every week']]
const everyText = (m) => PRESETS.find(([n]) => n === m)?.[1] || `Every ${m} minutes`
const when = (t) => new Date(t).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })
const host = (u) => { try { return new URL(u).host } catch { return u } }
const rowText = (r) => r.prefix + (r.length ? 'X'.repeat(Math.max(0, r.length + 1 - r.prefix.length)) : '…')

const lists = ref([])
const countries = ref([])
const loading = ref(true)
const loadError = ref('')
const busyId = ref(null)
const load = async () => {
  try {
    const res = await api.list()
    lists.value = res.data || []
    countries.value = res._meta?.countries || []
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The number lists couldn't be loaded."
  } finally {
    loading.value = false
  }
}

const refresh = async (l, accept) => {
  busyId.value = l.id
  try {
    const got = (await api.refresh(l.id, accept)).data
    if (got.last_error) toast?.error(`${got.last_error}.`, "The list couldn't be updated")
    else toast?.success(`${got.name} has ${got.entries.toLocaleString()} numbers`)
    await load()
  } catch (e) {
    toast?.error(e.message, "The list couldn't be fetched")
  } finally {
    busyId.value = null
  }
}
const remove = async (l) => {
  if (!(await askFirst(`Delete the list "${l.name}"?`, 'Delete'))) return
  try {
    await api.delete(l.id)
    toast?.success('Number list deleted')
    await load()
  } catch (e) {
    toast?.error(e.data?.error || e.message, "The list couldn't be deleted")
  }
}

const form = ref(null)
const saving = ref(false)
const formError = ref('')
const nameInput = ref(null)
const fileInput = ref(null)
const intervals = ref(PRESETS)
const open = async (f) => {
  formError.value = ''
  intervals.value = PRESETS.some(([m]) => m === f.every_minutes) ? PRESETS : [...PRESETS, [f.every_minutes, everyText(f.every_minutes)]]
  form.value = f
  await nextTick()
  nameInput.value?.focus()
}
const openNew = () => open({ name: '', description: '', country: locale.country || 'US', from: 'upload', source_url: '', every_minutes: 1440, header_name: '', header_value: '', numbers: '' })
const openEdit = (l) => open({ ...l, from: l.source_url ? 'url' : 'upload', every_minutes: l.every_minutes || 1440, header_value: '', numbers: '' })
const readFile = async (e) => {
  const file = e.target.files[0]
  e.target.value = ''
  if (!file) return
  if (file.size > 5 * 1024 * 1024) { formError.value = 'The file is larger than 5 MB'; return }
  form.value.numbers = await file.text()
}
const save = async () => {
  const f = form.value
  saving.value = true
  formError.value = ''
  try {
    const url = f.from === 'url'
    if (url && !f.source_url.trim()) throw new Error('Enter the address')
    const data = {
      name: f.name, description: f.description, country: f.country, source_url: url ? f.source_url : '', every_minutes: url ? f.every_minutes : 0,
      header_name: url ? f.header_name : '', header_value: url ? f.header_value : '', numbers: url ? '' : f.numbers,
    }
    const got = (f.id ? await api.update(f.id, data) : await api.create(data)).data
    form.value = null
    if (got.last_error) toast?.error(`${got.last_error}.`, "Saved, but the list couldn't be fetched")
    else toast?.success('Number list saved')
    await load()
  } catch (e) {
    formError.value = e.data?.error || e.message || "The list couldn't be saved"
  } finally {
    saving.value = false
  }
}

const viewing = ref(null)
const rows = ref([])
const search = ref('')
const found = ref({})
const viewError = ref('')
const find = async () => {
  viewError.value = ''
  try {
    const res = await api.numbers(viewing.value.id, search.value.trim())
    rows.value = res.data || []
    found.value = res._meta || {}
  } catch (e) {
    viewError.value = e.data?.error || e.message || "The numbers couldn't be loaded"
  }
}
const openNumbers = (l) => {
  rows.value = []
  search.value = ''
  found.value = {}
  viewing.value = l
  find()
}

const close = () => { if (!saving.value) form.value = viewing.value = null }
const onKey = (e) => { if (e.key === 'Escape') close() }
onMounted(() => { load(); window.addEventListener('keydown', onKey) })
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: var(--spacing-lg); }
.intro { max-width: 72ch; }
.btn-primary, .btn-secondary { display: inline-flex; align-items: center; gap: 6px; flex-shrink: 0; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; white-space: nowrap; }
.btn-primary { background: var(--primary-color); color: #fff; border: none; }
.btn-secondary { background: #fff; color: var(--text-main); border: 1px solid var(--border-color); }
.btn-primary:disabled, .btn-secondary:disabled { opacity: .5; cursor: not-allowed; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.btn-link.danger { color: #dc2626; }
.actions .btn-link { padding: 4px 0; }
.actions .btn-link + .btn-link { margin-left: 12px; }
.btn-close { background: none; border: none; font-size: 14px; cursor: pointer; color: var(--text-muted); }
.note { padding: 12px 14px; border-radius: 8px; font-size: 13px; background: #fffbeb; color: #92400e; margin: 0 0 12px; }
.note.plain { background: #f8fafc; color: var(--text-muted); }
.table-wrap { overflow-x: auto; border: 1px solid var(--border-color); border-radius: 8px; background: #fff; }
.rules { width: 100%; border-collapse: collapse; }
.rules th { text-align: left; font-size: 11px; text-transform: uppercase; letter-spacing: .04em; color: var(--text-muted); padding: 8px 12px; border-bottom: 1px solid var(--border-color); }
.rules td { padding: 10px 12px; border-bottom: 1px solid var(--border-color); vertical-align: top; font-size: 13px; }
.rules tr:last-child td { border-bottom: none; }
.actions { white-space: nowrap; text-align: right; }
.sub { display: block; font-size: 12px; color: var(--text-muted); }
.form-error { color: #b91c1c; font-size: 13px; }
.input-field { width: 100%; box-sizing: border-box; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 14px; background: #fff; }
.input-field.code { font-family: ui-monospace, monospace; }
.input-field:focus { outline: none; border-color: var(--primary-color); box-shadow: 0 0 0 3px rgba(79, 70, 229, .12); }
.modal-overlay { position: fixed; inset: 0; background: rgba(0, 0, 0, .5); display: flex; align-items: center; justify-content: center; z-index: 2000; padding: 16px; }
.modal-card { background: #fff; border-radius: 8px; width: 620px; max-width: 100%; max-height: 90vh; overflow-y: auto; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 18px 22px 12px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; }
.modal-body { padding: 16px 22px; display: flex; flex-direction: column; gap: 12px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; padding: 14px 22px; border-top: 1px solid var(--border-color); }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
.help { font-size: 12px; color: var(--text-muted); }
.help p { margin: 0 0 6px; }
.note.good { background: #f0fdf4; color: #166534; }
@media (max-width: 640px) { .view-header { flex-direction: column; } }
.sub.warn { color: #b45309; }
.row2 { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.search-row { display: flex; gap: 8px; }
.help summary { cursor: pointer; margin-bottom: 6px; }
.help pre { margin: 0 0 6px; padding: 8px 10px; overflow-x: auto; background: #f8fafc; border: 1px solid var(--border-color); border-radius: 6px; }
@media (max-width: 640px) { .row2 { grid-template-columns: 1fr; } }
</style>
