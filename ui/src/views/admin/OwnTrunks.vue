<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Own Trunks</h2>
        <p class="text-muted text-sm intro">
          Connect a carrier of your own. Pick the trunk in a <router-link to="/admin/routing-rules">routing rule</router-link> to send calls out on it.
          Calls that come in on it reach only numbers your provider has added for you. Emergency calls always use your provider's trunks.
        </p>
      </div>
      <button v-if="limit" class="btn-primary" :disabled="own.length >= limit" @click="openNew">+ New Trunk</button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <template v-else>
      <p v-if="!limit" class="note">Your provider doesn't allow trunks of your own{{ own.length ? ' any more, so the ones you added are off' : '. Ask them to turn it on for you' }}.</p>
      <p v-else-if="own.length >= limit" class="note plain">You have {{ own.length }} of the {{ limit }} your provider allows.</p>
      <p v-if="limit && sendTo" class="text-muted text-sm">If your carrier sends calls to an address instead of having you register, give it <code>{{ sendTo }}</code>.</p>
      <p v-if="!trunks.length && limit" class="note plain">No trunks yet.</p>
      <div v-if="trunks.length" class="table-wrap">
        <table class="rules">
          <thead><tr><th>Trunk</th><th>Carrier</th><th>Status</th><th>Used by</th><th><span class="sr-only">Actions</span></th></tr></thead>
          <tbody>
            <tr v-for="t in trunks" :key="t.id">
              <td><strong>{{ t.name }}</strong><span v-if="t.description" class="sub">{{ t.description }}</span></td>
              <td>
                <template v-if="t.managed">Looked after by your provider</template>
                <template v-else>{{ t.host }}{{ t.port ? `:${t.port}` : '' }}<span class="sub">{{ t.register ? `Registers as ${t.username}` : 'No registration' }}, {{ t.transport.toUpperCase() }}</span></template>
              </td>
              <td>
                <span class="state" :class="t.state">{{ STATES[t.state] }}</span>
                <span v-if="t.problem" class="sub warn">{{ sentence(t.problem) }}</span>
              </td>
              <td>{{ t.rules.length ? t.rules.join(', ') : '—' }}</td>
              <td class="actions">
                <template v-if="!t.managed">
                  <button v-if="limit" class="btn-link" @click="openEdit(t)">Edit</button>
                  <button class="btn-link danger" @click="remove(t)">Delete</button>
                </template>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <button v-if="trunks.length" class="btn-link refresh" @click="load">Check status again</button>
    </template>

    <Teleport to="body">
      <div v-if="form" class="modal-overlay" @click.self="close">
        <form class="modal-card" role="dialog" aria-modal="true" :aria-label="form.id ? 'Edit trunk' : 'New trunk'" autocomplete="off" @submit.prevent="save">
          <div class="modal-header">
            <h3>{{ form.id ? 'Edit trunk' : 'New trunk' }}</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <FormField label="Name" for="tt-name" required hint="Letters, digits, dots, dashes and underscores.">
              <input id="tt-name" ref="nameInput" v-model="form.name" class="input-field" maxlength="64" placeholder="e.g. office-carrier" spellcheck="false">
            </FormField>
            <FormField label="Description" for="tt-desc" optional>
              <input id="tt-desc" v-model="form.description" class="input-field" maxlength="200">
            </FormField>
            <div class="row3">
              <FormField label="Carrier's address" for="tt-host" required>
                <input id="tt-host" v-model="form.host" class="input-field code" placeholder="sip.carrier.example" spellcheck="false">
              </FormField>
              <FormField label="Port" for="tt-port" optional>
                <input id="tt-port" v-model="form.port" class="input-field code" inputmode="numeric" placeholder="usual">
              </FormField>
              <FormField label="Transport" for="tt-transport">
                <select id="tt-transport" v-model="form.transport" class="input-field"><option value="udp">UDP</option><option value="tcp">TCP</option><option value="tls">TLS</option></select>
              </FormField>
            </div>
            <label class="check"><input v-model="form.register" type="checkbox"> Register with the carrier</label>
            <div class="row2">
              <FormField label="Username" for="tt-user" :required="form.register" :optional="!form.register">
                <input id="tt-user" v-model="form.username" class="input-field code" autocomplete="off" spellcheck="false">
              </FormField>
              <FormField label="Password" for="tt-pass" :hint="form.has_password ? 'Saved. Enter it again to change it, or when the address changes.' : ''">
                <input id="tt-pass" v-model="form.password" class="input-field" type="password" autocomplete="new-password">
              </FormField>
            </div>
            <label class="check"><input v-model="form.caller_id_in_from" type="checkbox"> Put the caller's number in From
              <span class="text-muted">Some carriers want the account's name there instead.</span></label>
            <label class="check"><input v-model="form.ping" type="checkbox"> Check every 30 seconds that the carrier answers
              <span class="text-muted">Calls skip the trunk while it doesn't.</span></label>
            <FormField label="Other addresses the carrier calls from" for="tt-from" optional hint="IP addresses or ranges up to /24. The carrier's own address is let in already.">
              <textarea id="tt-from" v-model="form.inbound_from" class="input-field code" rows="2" placeholder="203.0.113.10, 203.0.113.64/28" spellcheck="false"></textarea>
            </FormField>
            <details class="help" :open="!!(form.auth_username || form.realm || form.from_user || form.from_domain)">
              <summary>If the carrier asks for more</summary>
              <div class="row2">
                <FormField label="Sign-in name" for="tt-auth" hint="When it differs from the username."><input id="tt-auth" v-model="form.auth_username" class="input-field code" spellcheck="false"></FormField>
                <FormField label="Realm" for="tt-realm"><input id="tt-realm" v-model="form.realm" class="input-field code" spellcheck="false"></FormField>
                <FormField label="From name" for="tt-fuser"><input id="tt-fuser" v-model="form.from_user" class="input-field code" spellcheck="false"></FormField>
                <FormField label="From domain" for="tt-fdomain"><input id="tt-fdomain" v-model="form.from_domain" class="input-field code" spellcheck="false"></FormField>
              </div>
            </details>
            <details class="help" :open="headersOpen">
              <summary>SIP headers to send with calls</summary>
              <p class="headers-note">For a carrier that asks for a token or an account number in one. Values are hidden once saved.</p>
              <SipHeaders id="tt-sh" v-model="form.sip_headers" />
            </details>
            <label class="check"><input v-model="form.enabled" type="checkbox"> On</label>
            <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="close">Cancel</button>
            <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save trunk' }}</button>
          </div>
        </form>
      </div>
    </Teleport>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
// The trunks a tenant adds itself, and the provider's that are its own.
import { ref, computed, inject, nextTick, onMounted, onBeforeUnmount } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import SipHeaders from '@/components/forms/SipHeaders.vue'
import { loadHeaders, sendHeaders } from '@/utils/sipHeaders'
import { tenantTrunksAPI } from '@/services/api'

const toast = inject('toast', null)
const STATES = { registered: 'Registered', up: 'Ready', connecting: 'Connecting', down: "Can't reach it", off: 'Off', unknown: 'Not known' }
const sentence = (s) => s[0].toUpperCase() + s.slice(1) + '.'

const trunks = ref([])
const limit = ref(0)
const sendTo = ref('')
const own = computed(() => trunks.value.filter((t) => !t.managed))
const loading = ref(true)
const loadError = ref('')
const load = async () => {
  try {
    const res = await tenantTrunksAPI.list()
    trunks.value = res.data || []
    limit.value = res._meta?.limit || 0
    sendTo.value = res._meta?.send_to || ''
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The trunks couldn't be loaded."
  } finally {
    loading.value = false
  }
}

const remove = async (t) => {
  if (!(await askFirst(`Delete the trunk "${t.name}"?`, 'Delete'))) return
  try {
    await tenantTrunksAPI.delete(t.id)
    toast?.success('Trunk deleted')
    await load()
  } catch (e) {
    toast?.error(e.data?.error || e.message, "The trunk couldn't be deleted")
  }
}

const form = ref(null)
const saving = ref(false)
const formError = ref('')
const nameInput = ref(null)
const headersOpen = ref(false)
const open = async (f) => {
  headersOpen.value = f.sip_headers.length > 0
  formError.value = ''
  form.value = f
  await nextTick()
  nameInput.value?.focus()
}
const openNew = () => open({ name: '', description: '', enabled: true, host: '', port: '', transport: 'udp', register: true, username: '', auth_username: '',
  password: '', realm: '', from_user: '', from_domain: '', caller_id_in_from: false, ping: true, inbound_from: '', sip_headers: [] })
const openEdit = (t) => open({ ...t, port: t.port || '', password: '', sip_headers: loadHeaders(t.sip_headers) })
let later
const save = async () => {
  const f = form.value
  const port = String(f.port).trim()
  if (port && !/^\d{1,5}$/.test(port)) { formError.value = 'The port is a number up to 65535'; return }
  saving.value = true
  formError.value = ''
  try {
    const data = { ...f, port: Number(port) || 0, sip_headers: sendHeaders(f.sip_headers) }
    await (f.id ? tenantTrunksAPI.update(f.id, data) : tenantTrunksAPI.create(data))
    form.value = null
    toast?.success('Trunk saved')
    await load()
    clearTimeout(later)
    later = setTimeout(load, 4000) // it takes a moment to register
  } catch (e) {
    formError.value = e.data?.error || e.message || "The trunk couldn't be saved"
  } finally {
    saving.value = false
  }
}

const close = () => { if (!saving.value) form.value = null }
const onKey = (e) => { if (e.key === 'Escape') close() }
onMounted(() => { load(); window.addEventListener('keydown', onKey) })
onBeforeUnmount(() => { clearTimeout(later); window.removeEventListener('keydown', onKey) })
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
@media (max-width: 640px) { .view-header { flex-direction: column; } }
.sub.warn { color: #b45309; }
.row2 { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.headers-note { margin: 0 0 10px; }
.help summary { cursor: pointer; margin-bottom: 6px; }
@media (max-width: 640px) { .row2 { grid-template-columns: 1fr; } }
.actions .btn-link { padding: 4px 0; }
.actions .btn-link + .btn-link { margin-left: 12px; }
.row3 { display: grid; grid-template-columns: 2fr 1fr 1fr; gap: 12px; }
@media (max-width: 640px) { .row3 { grid-template-columns: 1fr; } }
.check { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; font-size: 14px; }
.check .text-muted { font-size: 12px; }
.state { display: inline-block; padding: 2px 8px; border-radius: 10px; font-size: 12px; font-weight: 500; background: #f1f5f9; color: #475569; }
.state.registered, .state.up { background: #dcfce7; color: #166534; }
.state.down { background: #fee2e2; color: #991b1b; }
.refresh { margin-top: 8px; padding-left: 0; }
</style>
