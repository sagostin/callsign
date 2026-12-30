<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Account Codes</h2>
        <p class="text-muted text-sm intro">Codes people enter to make certain outside calls. The caller hears a prompt, enters their code and #, and the call goes out. The account code goes on the call record, so calls can be billed to a client or project. Emergency calls never ask for one.</p>
      </div>
      <div class="head-actions">
        <button class="btn-secondary for-managers" @click="openImport"><UploadIcon class="btn-icon" /> Import</button>
        <button class="btn-primary" @click="openNew"><PlusIcon class="btn-icon" /> New Code</button>
      </div>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <template v-else>
      <p v-if="!routes.length" class="note plain">No calls ask for a code yet. To start, edit a <router-link to="/admin/routing-rules">routing rule</router-link> and set who enters a code.</p>
      <section v-else class="asks">
        <h3>Calls that ask for a code</h3>
        <ul>
          <li v-for="r in routes" :key="r.name + r.global">
            <strong>{{ r.name }}</strong> <span class="who">{{ r.global ? "your provider's route" : 'your rule' }}</span>
            <template v-if="r.any">{{ ' ' }}takes any number, and puts it on the call record.</template>
            <template v-else>{{ ' ' }}takes {{ r.tags?.length ? `codes tagged ${r.tags.join(' or ')}` : 'any code' }}.
            <span v-if="r.codes">{{ r.codes === 1 ? '1 code works.' : `${r.codes} codes work.` }}</span>
            <span v-else-if="!checkWorks" class="warn">None of your codes work, so these calls are refused.</span>
            <span v-if="checkWorks">{{ r.codes ? 'Your own system can accept others.' : 'Your own system decides.' }}</span>
            </template>
          </li>
        </ul>
      </section>

      <p v-if="!codes.length" class="note plain">No codes yet.</p>
      <template v-else>
        <input v-if="codes.length > 10" v-model="search" class="input-field search" type="search" placeholder="Search names, accounts and tags" aria-label="Search codes">
        <div class="table-wrap">
          <table class="rules">
            <thead><tr><th>Name</th><th>On the call record</th><th>Tags</th><th>Used</th><th>Status</th><th><span class="sr-only">Actions</span></th></tr></thead>
            <tbody>
              <tr v-for="c in shown" :key="c.id" :class="{ off: !c.enabled || expired(c) }">
                <td><strong>{{ c.name }}</strong><span v-if="c.expires_at" class="sub">{{ expired(c) ? 'Expired' : 'Until' }} {{ when(c.expires_at) }}</span></td>
                <td>{{ c.account_code || c.name }}</td>
                <td>{{ c.tags?.length ? c.tags.join(', ') : '—' }}</td>
                <td>{{ c.uses }}<span v-if="c.last_used_at" class="sub">last {{ when(c.last_used_at) }}</span></td>
                <td>
                  <button class="status-badge" :class="c.enabled ? 'on' : 'off'" role="switch" :aria-checked="c.enabled" :aria-label="c.name"
                    :disabled="busyId === c.id" @click="toggle(c)">{{ c.enabled ? 'On' : 'Off' }}</button>
                </td>
                <td class="actions">
                  <button class="btn-link" @click="openEdit(c)">Edit</button>
                  <button class="btn-link danger" @click="remove(c)">Delete</button>
                </td>
              </tr>
              <tr v-if="!shown.length"><td colspan="6">No code matches “{{ search }}”.</td></tr>
            </tbody>
          </table>
        </div>
      </template>
    </template>

    <section v-if="!loading && !loadError" class="outside">
      <h3>Codes from your own system</h3>
      <template v-if="check">
        <p>
          <template v-if="checkWorks">Codes that aren't on this list are checked with <strong>{{ connectorName }}</strong>.</template>
          <span v-else class="warn">{{ check.enabled ? `The connector to ${connectorName} is off, so only the codes on this list work.` : 'Turned off. Only the codes on this list work.' }}</span>
        </p>
        <button v-if="hasFullAccess()" class="btn-secondary" @click="openCheck">Change</button>
        <button class="btn-secondary" @click="openTry">Try a code</button>
      </template>
      <template v-else>
        <p>Billing or practice software can decide on codes that aren't on this list. CallSign asks it during the call.</p>
        <button v-if="hasFullAccess()" class="btn-secondary" @click="openCheck">Set up</button>
        <p v-else>An admin with full access can set it up.</p>
      </template>
    </section>

    <Teleport to="body">
      <div v-if="checkForm" class="modal-overlay" @click.self="close">
        <form class="modal-card" role="dialog" aria-modal="true" aria-label="Check codes with your own system" @submit.prevent="saveCheck">
          <div class="modal-header">
            <h3>Check codes with your own system</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <p v-if="!connectors.length" class="note plain">You need a connector first: the address of your system and how to sign in to it. Add one under <router-link to="/admin/settings?section=integrations">Settings → Integrations</router-link>.</p>
            <template v-else>
              <FormField label="Connector" for="ck-conn" hint="The caller waits for the answer, up to the connector's timeout and 8 seconds at most.">
                <select id="ck-conn" v-model.number="checkForm.connector_id" class="input-field">
                  <option :value="0">None: only codes on this list</option>
                  <option v-for="c in connectors" :key="c.id" :value="c.id">{{ c.name }}{{ c.enabled ? '' : ' (off)' }}</option>
                </select>
              </FormField>
              <template v-if="checkForm.connector_id">
                <FormField label="Path" for="ck-path" optional hint="Added to the connector's address.">
                  <input id="ck-path" v-model="checkForm.path" class="input-field code" maxlength="200" placeholder="/account-codes/check" autocomplete="off" spellcheck="false">
                </FormField>
                <label class="checkbox-row"><input v-model="checkForm.enabled" type="checkbox"> <span>Ask it during calls</span></label>
                <div class="help">
                  <p>It gets a signed request with the code, the number, the caller and the tags a rule asks for. It answers:</p>
                  <pre>{"valid": true, "account_code": "M-1042", "name": "Smith v. Jones", "tags": ["legal"]}</pre>
                  <p>Only <code>valid</code> is required. For a rule that asks for a tag, the answer has to list it. If there's no clear answer in time, the call is refused.</p>
                </div>
              </template>
            </template>
            <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="close">Cancel</button>
            <button v-if="connectors.length" type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
          </div>
        </form>
      </div>

      <div v-if="trying" class="modal-overlay" @click.self="close">
        <form class="modal-card" role="dialog" aria-modal="true" aria-label="Try a code" autocomplete="off" @submit.prevent="runTry">
          <div class="modal-header">
            <h3>Try a code</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <p class="text-muted text-sm intro">Asks {{ connectorName }} now, marked as a test. No call is placed.</p>
            <FormField label="Code" for="try-pin" required>
              <input id="try-pin" v-model="trying.pin" class="input-field code" inputmode="numeric" maxlength="16" autocomplete="off">
            </FormField>
            <FormField label="Number called" for="try-number" optional>
              <input id="try-number" v-model="trying.number" class="input-field code" inputmode="tel">
            </FormField>
            <FormField label="Tags the rule asks for" for="try-tags" optional hint="Commas between tags.">
              <input id="try-tags" v-model="trying.tagsText" class="input-field" autocomplete="off" spellcheck="false">
            </FormField>
            <p v-if="tried" class="note" :class="tried.good ? 'good' : ''" role="status">{{ tried.text }}</p>
            <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="close">Close</button>
            <button type="submit" class="btn-primary for-viewers" :disabled="saving || !trying.pin.trim()">{{ saving ? 'Asking…' : 'Ask' }}</button>
          </div>
        </form>
      </div>

      <div v-if="form" class="modal-overlay" @click.self="close">
        <form class="modal-card" role="dialog" aria-modal="true" :aria-label="form.id ? 'Edit account code' : 'New account code'" autocomplete="off" @submit.prevent="save">
          <div class="modal-header">
            <h3>{{ form.id ? 'Edit code' : 'New code' }}</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <FormField label="Name" for="ac-name" required hint="Who or what it's for.">
              <input id="ac-name" ref="nameInput" v-model="form.name" class="input-field" maxlength="80" placeholder="e.g. Smith v. Jones">
            </FormField>
            <FormField label="Code" for="ac-pin" :required="!form.id" :hint="form.id ? 'Leave empty to keep the saved one. It can\'t be shown.' : '4 to 16 digits. It can\'t be shown again after you save, so note it down.'">
              <div class="with-button">
                <input id="ac-pin" v-model="form.pin" class="input-field code" inputmode="numeric" maxlength="16" autocomplete="off" :placeholder="form.id ? '••••••' : ''">
                <button type="button" class="btn-secondary" @click="form.pin = randomCode()">Make one up</button>
              </div>
            </FormField>
            <FormField label="Account code for the call record" for="ac-account" optional hint="Such as a client or matter number. Empty: the name.">
              <input id="ac-account" v-model="form.account_code" class="input-field" maxlength="40">
            </FormField>
            <FormField label="Tags" for="ac-tags" optional :hint="tagHint">
              <input id="ac-tags" v-model="form.tagsText" class="input-field" list="ac-tag-list" autocomplete="off" spellcheck="false">
              <datalist id="ac-tag-list"><option v-for="t in tags" :key="t" :value="t" /></datalist>
            </FormField>
            <FormField label="Works until" for="ac-until" optional>
              <input id="ac-until" v-model="form.until" type="datetime-local" class="input-field">
            </FormField>
            <label class="checkbox-row"><input v-model="form.enabled" type="checkbox"> <span>Code is on</span></label>
            <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="close">Cancel</button>
            <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save code' }}</button>
          </div>
        </form>
      </div>

      <div v-if="importing" class="modal-overlay" @click.self="close">
        <form class="modal-card" role="dialog" aria-modal="true" aria-label="Import account codes" @submit.prevent="runImport">
          <div class="modal-header">
            <h3>Import codes</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <FormField label="One code per line" for="ac-import" hint="Name, code, account code, tags. The last two are optional; put spaces between tags. Put a name with a comma in double quotes.">
              <textarea id="ac-import" v-model="importing.text" class="input-field code" rows="9" spellcheck="false" placeholder="Smith v. Jones, 48213, M-1042, legal&#10;Front desk, 77120"></textarea>
            </FormField>
            <div v-if="importing.skipped.length" class="form-error" role="alert">
              {{ importing.skipped.length }} not added:
              <ul><li v-for="s in importing.skipped" :key="s.row">Line {{ s.line }}<template v-if="s.name"> ({{ s.name }})</template>: {{ s.error }}</li></ul>
            </div>
            <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="close">{{ importing.skipped.length ? 'Close' : 'Cancel' }}</button>
            <button type="submit" class="btn-primary" :disabled="saving || !importing.text.trim()">{{ saving ? 'Importing…' : 'Import' }}</button>
          </div>
        </form>
      </div>
    </Teleport>
  </div>
</template>

<script setup>
import { hasFullAccess } from '@/services/access'
import { askFirst } from '@/composables/useAsk'
import { ref, computed, inject, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { Plus as PlusIcon, Upload as UploadIcon } from 'lucide-vue-next'
import FormField from '@/components/forms/FormField.vue'
import { accountCodesAPI, tenantSettingsAPI } from '@/services/api'

const toast = inject('toast', null)
const codes = ref([])
const routes = ref([])
const tags = ref([])
const check = ref(null)
const checkWorks = ref(false)
const connectors = ref([])
const loading = ref(true)
const loadError = ref('')
const search = ref('')
const busyId = ref(null)

const load = async () => {
  try {
    const [res, conns] = await Promise.all([accountCodesAPI.list(), hasFullAccess() ? tenantSettingsAPI.listConnectors() : { data: [] }])
    connectors.value = conns.data || []
    check.value = res._meta?.check || null
    checkWorks.value = !!res._meta?.check_works
    codes.value = res.data || []
    routes.value = res._meta?.routes || []
    tags.value = res._meta?.tags || []
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The account codes couldn't be loaded."
  } finally {
    loading.value = false
  }
}

const expired = (c) => !!c.expires_at && new Date(c.expires_at) <= new Date()
const when = (t) => new Date(t).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })
const shown = computed(() => {
  const q = search.value.trim().toLowerCase()
  return q ? codes.value.filter((c) => [c.name, c.account_code, ...(c.tags || [])].some((s) => s?.toLowerCase().includes(q))) : codes.value
})
const tagHint = computed(() => `Commas between tags. A rule that asks for a tag takes only codes that have it.${tags.value.length ? ` In use: ${tags.value.join(', ')}.` : ''}`)
const tagList = (text) => (text || '').split(',').map((t) => t.trim()).filter(Boolean)

const asSaved = (c) => ({ name: c.name, account_code: c.account_code, tags: c.tags || [], enabled: c.enabled, expires_at: c.expires_at })
const toggle = async (c) => {
  busyId.value = c.id
  try {
    await accountCodesAPI.update(c.id, { ...asSaved(c), enabled: !c.enabled })
    await load()
  } catch (e) {
    toast?.error(e.data?.error || e.message, "The code couldn't be changed")
  } finally {
    busyId.value = null
  }
}
const remove = async (c) => {
  if (!(await askFirst(`Delete the code for "${c.name}"? It stops working at once. Past call records keep its account code.`, 'Delete'))) return
  try {
    await accountCodesAPI.delete(c.id)
    toast?.success('Code deleted')
    await load()
  } catch (e) {
    toast?.error(e.data?.error || e.message, "The code couldn't be deleted")
  }
}

const form = ref(null)
const importing = ref(null)
const checkForm = ref(null)
const trying = ref(null)
const tried = ref(null)
const saving = ref(false)
const formError = ref('')
const nameInput = ref(null)

// For a datetime-local input, which has no time zone.
const localTime = (t) => {
  if (!t) return ''
  const d = new Date(t)
  return new Date(d - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
}
const randomCode = () => {
  let s = ''
  while (s.length < 6) {
    const [b] = crypto.getRandomValues(new Uint8Array(1))
    if (b < 250) s += b % 10
  }
  return s
}
const open = async (f) => {
  formError.value = ''
  form.value = f
  await nextTick()
  nameInput.value?.focus()
}
const openNew = () => open({ name: '', pin: '', account_code: '', tagsText: '', until: '', enabled: true })
const openEdit = (c) => open({ ...c, pin: '', tagsText: (c.tags || []).join(', '), until: localTime(c.expires_at) })
const openImport = () => { formError.value = ''; importing.value = { text: '', skipped: [] } }
const connectorName = computed(() => connectors.value.find((c) => c.id === check.value?.connector_id)?.name || 'your system')
const openCheck = () => {
  formError.value = ''
  checkForm.value = check.value ? { ...check.value } : { connector_id: connectors.value[0]?.id || 0, path: '', enabled: true }
}
const openTry = () => { formError.value = ''; tried.value = null; trying.value = { pin: '', number: '', tagsText: '' } }
const close = () => { if (!saving.value) form.value = importing.value = checkForm.value = trying.value = null }
const onKey = (e) => { if (e.key === 'Escape') close() }
onMounted(() => { load(); window.addEventListener('keydown', onKey) })
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

const save = async () => {
  const f = form.value
  saving.value = true
  formError.value = ''
  try {
    const data = { name: f.name, pin: f.pin.trim(), account_code: f.account_code, tags: tagList(f.tagsText), enabled: !!f.enabled,
      expires_at: f.until ? new Date(f.until).toISOString() : null }
    if (f.id) await accountCodesAPI.update(f.id, data)
    else await accountCodesAPI.create(data)
    form.value = null
    toast?.success('Code saved')
    await load()
  } catch (e) {
    formError.value = e.data?.error || e.message || "The code couldn't be saved"
  } finally {
    saving.value = false
  }
}

const saveCheck = async () => {
  saving.value = true
  formError.value = ''
  try {
    await accountCodesAPI.setCheck(checkForm.value)
    checkForm.value = null
    toast?.success('Saved')
    await load()
  } catch (e) {
    formError.value = e.data?.error || e.message || "It couldn't be saved"
  } finally {
    saving.value = false
  }
}
const runTry = async () => {
  saving.value = true
  formError.value = ''
  tried.value = null
  try {
    const { data: r } = await accountCodesAPI.tryCheck({ pin: trying.value.pin.trim(), number: trying.value.number, tags: tagList(trying.value.tagsText) })
    const took = `(${r.ms} ms)`
    if (r.error) tried.value = { text: `No usable answer, so a call would be refused: ${r.error} ${took}` }
    else if (!r.valid) tried.value = { text: `Your system says the code isn't valid ${took}.` }
    else if (!r.opens) tried.value = { text: `The code is valid, but the answer doesn't list a tag the rule asks for${r.tags?.length ? `. It lists ${r.tags.join(', ')}` : ''} ${took}.` }
    else tried.value = { good: true, text: `The code works. On the call record: ${r.account_code || "the extension's own account code, since the answer has none"} ${took}.` }
  } catch (e) {
    formError.value = e.data?.error || e.message || "The code couldn't be tried"
  } finally {
    saving.value = false
  }
}

// The fields of a CSV line; a field in double quotes can hold commas.
const fields = (line) => [...line.matchAll(/(?:^|,)\s*(?:"((?:[^"]|"")*)"|([^,]*))/g)].map((m) => (m[1] !== undefined ? m[1].replace(/""/g, '"') : m[2]).trim())

const runImport = async () => {
  saving.value = true
  formError.value = ''
  try {
    const lines = importing.value.text.split(/\r?\n/)
    const at = lines.map((l, i) => i).filter((i) => lines[i].trim())
    const { data } = await accountCodesAPI.import(at.map((i) => {
      const [name = '', pin = '', account_code = '', tagText = ''] = fields(lines[i])
      return { name, pin, account_code, tags: tagText.split(/[\s;]+/).filter(Boolean) }
    }))
    const skipped = data.skipped.map((s) => ({ ...s, line: at[s.row - 1] + 1 }))
    toast?.success(`${data.added} ${data.added === 1 ? 'code' : 'codes'} added`)
    // Only the lines that need fixing stay.
    importing.value = skipped.length ? { text: skipped.map((s) => lines[s.line - 1]).join('\n'), skipped: skipped.map((s, i) => ({ ...s, line: i + 1 })) } : null
    await load()
  } catch (e) {
    formError.value = e.data?.error || e.message || "The codes couldn't be imported"
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: var(--spacing-lg); }
.intro { max-width: 72ch; }
.btn-primary, .btn-secondary { display: inline-flex; align-items: center; gap: 6px; flex-shrink: 0; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; white-space: nowrap; }
.btn-primary { background: var(--primary-color); color: #fff; border: none; }
.btn-secondary { background: #fff; color: var(--text-main); border: 1px solid var(--border-color); }
.btn-primary:disabled, .btn-secondary:disabled { opacity: .5; cursor: not-allowed; }
.btn-icon { width: 14px; height: 14px; }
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
.rules tr.off td:not(.actions) { color: var(--text-muted); }
.actions { white-space: nowrap; text-align: right; }
.sub { display: block; font-size: 12px; color: var(--text-muted); }
.status-badge { border: none; padding: 4px 12px; border-radius: 4px; font-size: 12px; font-weight: 600; cursor: pointer; }
.status-badge.on { background: #dcfce7; color: #15803d; }
.status-badge.off { background: #f1f5f9; color: #64748b; }
.form-error { color: #b91c1c; font-size: 13px; }
.who { font-size: 11px; font-weight: 500; color: var(--text-muted); }
.input-field { width: 100%; box-sizing: border-box; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 14px; background: #fff; }
.input-field.code { font-family: ui-monospace, monospace; }
.input-field:focus { outline: none; border-color: var(--primary-color); box-shadow: 0 0 0 3px rgba(79, 70, 229, .12); }
.checkbox-row { display: flex; gap: 8px; align-items: center; font-size: 13px; }
.modal-overlay { position: fixed; inset: 0; background: rgba(0, 0, 0, .5); display: flex; align-items: center; justify-content: center; z-index: 2000; padding: 16px; }
.modal-card { background: #fff; border-radius: 8px; width: 620px; max-width: 100%; max-height: 90vh; overflow-y: auto; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 18px 22px 12px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; }
.modal-body { padding: 16px 22px; display: flex; flex-direction: column; gap: 12px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; padding: 14px 22px; border-top: 1px solid var(--border-color); }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
.head-actions { display: flex; gap: 8px; }
.asks { margin-bottom: 18px; font-size: 13px; }
.asks h3 { margin: 0 0 6px; font-size: 14px; }
.asks ul { margin: 0; padding-left: 18px; line-height: 1.7; }
.warn { color: #b45309; }
.search { max-width: 320px; margin-bottom: 12px; }
.outside { margin-top: 24px; font-size: 13px; }
.outside h3 { margin: 0 0 4px; font-size: 14px; }
.outside p { margin: 0 0 10px; max-width: 72ch; }
.outside .btn-secondary + .btn-secondary { margin-left: 8px; }
.help { font-size: 12px; color: var(--text-muted); }
.help p { margin: 0 0 6px; }
.help pre { white-space: pre-wrap; margin: 0 0 6px; padding: 8px 10px; overflow-x: auto; background: #f8fafc; border: 1px solid var(--border-color); border-radius: 6px; }
.note.good { background: #f0fdf4; color: #166534; }
.with-button { display: flex; gap: 8px; }
@media (max-width: 640px) { .view-header { flex-direction: column; } }
</style>
