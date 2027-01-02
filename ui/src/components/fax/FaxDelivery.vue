<template>
  <div class="fd">
    <!-- What a call to the box's number does (a box only) -->
    <section v-if="boxId" class="fd-card">
      <header class="fd-head">
        <div>
          <h3>Calls to this box's number</h3>
          <p class="fd-sub">The PBX can take the fax into this box, or pass the call through to a fax machine on an extension (on an ATA). Passed-through faxes aren't stored, so nothing below applies to them.</p>
        </div>
      </header>
      <div class="fd-choice" role="radiogroup" aria-label="Calls to this box's number">
        <label class="fd-radio">
          <input type="radio" name="inbound-mode" value="receive" v-model="inbound.mode" />
          Receive into this box
        </label>
        <label class="fd-radio">
          <input type="radio" name="inbound-mode" value="ring_extension" v-model="inbound.mode" />
          Pass through to a fax machine
        </label>
      </div>
      <div v-if="inbound.mode === 'ring_extension'" class="fd-inline">
        <label class="fd-field">
          <span>Extension</span>
          <input v-model.trim="inbound.extension" class="input-field" placeholder="1009" inputmode="numeric" />
        </label>
      </div>
      <p class="fd-note">Faxes the machine sends out go through the carrier the same way when its extension is set as a fax line.</p>
      <div class="fd-save" v-if="inboundChanged">
        <button class="btn-primary" @click="saveInbound" :disabled="savingInbound">Save</button>
      </div>
    </section>

    <!-- Sender emails (a box only) -->
    <section v-if="boxId" class="fd-card">
      <header class="fd-head">
        <div>
          <h3>People who send faxes</h3>
          <p class="fd-sub">Whoever sends a fax from this box is emailed about how it went: a report, and their document if it failed.</p>
        </div>
      </header>
      <div class="fd-choice" role="radiogroup" aria-label="Email the sender">
        <label v-for="o in senderOptions" :key="o.value" class="fd-radio">
          <input type="radio" name="notify-sender" :value="o.value" v-model="notifySender" />
          {{ o.label }}
        </label>
      </div>
      <div v-if="notifySender !== senderWas" class="fd-save">
        <button class="btn-primary" :disabled="savingSender" @click="saveSender">Save</button>
      </div>
      <p v-if="notifyEmails.length && emailOnReceive" class="fd-note">
        Received faxes are also always emailed to {{ notifyEmails.join(', ') }} (set on the box's Edit page).
      </p>
    </section>

    <!-- Endpoints -->
    <section class="fd-card">
      <header class="fd-head">
        <div>
          <h3>{{ boxId ? 'Delivery for this box' : 'Delivery for every box' }}</h3>
          <p class="fd-sub">
            Endpoints run by priority, lowest first. All endpoints with the same priority run together, and the next
            priority runs only if they all fail. Priority 666 never delivers.
            <template v-if="boxId"> A box's own endpoints replace the tenant's for the faxes they cover.</template>
            <template v-else> A box with endpoints of its own uses those instead.</template>
          </p>
        </div>
        <button class="btn btn-secondary" @click="openEditor()"><PlusIcon class="btn-icon" /> Add endpoint</button>
      </header>
      <p v-if="!endpoints.length" class="fd-empty">
        <template v-if="boxId && tenantEndpoints.length">None of its own: uses the {{ tenantEndpoints.length }} {{ tenantEndpoints.length === 1 ? 'endpoint' : 'endpoints' }} set for every box.</template>
        <template v-else>No endpoints. Faxes stay in the box's inbox.</template>
      </p>
      <ul v-else class="fd-list">
        <li v-for="ep in endpoints" :key="ep.id" :class="{ off: !ep.enabled }">
          <span class="fd-prio" :title="'Priority ' + ep.priority">{{ ep.priority === 666 ? 'Never' : ep.priority }}</span>
          <div class="fd-main">
            <div class="fd-where"><component :is="typeIcon[ep.endpoint_type]" class="fd-type" aria-hidden="true" /><span class="fd-target">{{ targetText(ep) }}</span></div>
            <div class="fd-note">
              {{ [eventsText[ep.events], sendsText(ep), ep.name].filter(Boolean).join(' · ') }}
            </div>
            <div v-if="ep.secret_hint || !ep.enabled" class="fd-note">
              {{ [ep.secret_hint && 'Signed with ' + ep.secret_hint, !ep.enabled && 'Turned off'].filter(Boolean).join(' · ') }}
            </div>
          </div>
          <div class="fd-actions">
            <button v-if="ep.endpoint_type !== 'extension'" class="btn-link" :disabled="testing === ep.id" @click="test(ep)"><SendIcon /> {{ testing === ep.id ? 'Testing…' : 'Test' }}</button>
            <button v-if="ep.endpoint_type === 'webhook'" class="btn-link" @click="rotate(ep)"><KeyIcon /> New secret</button>
            <button class="btn-link" @click="openEditor(ep)"><PencilIcon /> Edit</button>
            <button class="btn-link danger" @click="remove(ep)" :aria-label="'Delete endpoint ' + targetText(ep)"><TrashIcon /></button>
          </div>
        </li>
      </ul>
      <p v-if="boxId && shadowed.length" class="fd-note fd-shadow">
        Replaces {{ shadowed.length === 1 ? 'the endpoint' : `the ${shadowed.length} endpoints` }} set for every box for {{ shadowedKinds }}.
      </p>
      <p v-if="boxId && inherited.length" class="fd-note fd-shadow">
        {{ inherited.length === 1 ? 'The endpoint' : `The ${inherited.length} endpoints` }} set for every box still {{ inherited.length === 1 ? 'gets' : 'get' }} {{ inheritedKinds }}.
      </p>
    </section>

    <!-- Editor -->
    <Teleport to="body">
      <div v-if="editor" class="fd-overlay" @click.self="editor = null" @keydown.esc="editor = null">
        <div class="fd-modal" role="dialog" aria-modal="true" :aria-label="editor.id ? 'Edit endpoint' : 'Add endpoint'">
          <header class="fd-modal-head">
            <h3>{{ editor.id ? 'Edit endpoint' : 'Add endpoint' }}</h3>
            <button class="fd-x" @click="editor = null" aria-label="Close"><XIcon /></button>
          </header>
          <form class="fd-modal-body" @submit.prevent="save">
            <label class="fd-field">Deliver by
              <select class="input" v-model="editor.endpoint_type" :disabled="!!editor.id">
                <option value="email">Email</option>
                <option value="webhook">Webhook</option>
                <option value="extension">Fax machine on an extension</option>
              </select>
            </label>
            <label class="fd-field">{{ targetLabel }}
              <input class="input" v-model="editor.endpoint" :placeholder="targetPlaceholder" required />
            </label>
            <label class="fd-field" v-if="editor.endpoint_type !== 'extension'">Faxes
              <select class="input" v-model="editor.events">
                <option value="received">Received faxes</option>
                <option value="sent">How sent faxes went</option>
                <option value="all">Both</option>
              </select>
            </label>
            <label class="fd-field" v-if="editor.endpoint_type === 'email'">Sends
              <select class="input" v-model="editor.email_kind">
                <option value="full">{{ editor.events === 'received' ? 'The fax' : 'The report and the document' }}</option>
                <option value="report">The report only</option>
                <option value="full_failure" :disabled="editor.events === 'received'">The report and the document, only when sending fails</option>
              </select>
            </label>
            <template v-if="editor.endpoint_type === 'webhook'">
              <label class="fd-check"><input type="checkbox" v-model="editor.inline" /> Put the document in the request</label>
              <p class="fd-note">
                <template v-if="editor.inline">The document goes in the JSON body, base64-encoded.</template>
                <template v-else-if="links">The request has a link to the document that works for 7 days.</template>
                <template v-else>No public address is set for this PBX, so the document goes in the request.</template>
                Requests are signed (<code>CallSign-Signature</code>) and tried up to {{ retries.webhook }} times.
              </p>
            </template>
            <p v-if="editor.endpoint_type === 'extension'" class="fd-note">
              Received faxes are sent on to the fax machine on this extension, over audio, and tried up to {{ retries.extension }} times.
            </p>
            <div class="fd-row">
              <label class="fd-field fd-narrow">Priority
                <input class="input" type="number" min="0" max="999" v-model.number="editor.priority" />
              </label>
              <label class="fd-field"><span>Name <em>optional</em></span>
                <input class="input" v-model="editor.name" maxlength="100" />
              </label>
            </div>
            <label class="fd-check"><input type="checkbox" v-model="editor.enabled" /> Endpoint is on</label>
            <p v-if="editorError" class="fd-error" role="alert">{{ editorError }}</p>
          </form>
          <footer class="fd-modal-foot">
            <button class="btn btn-secondary" @click="editor = null">Cancel</button>
            <button class="btn btn-primary" :disabled="saving" @click="save">{{ saving ? 'Saving…' : 'Save endpoint' }}</button>
          </footer>
        </div>
      </div>

      <!-- A new signing secret, shown once -->
      <div v-if="secret" class="fd-overlay" @click.self="secret = ''">
        <div class="fd-modal" role="dialog" aria-modal="true" aria-label="Signing secret">
          <header class="fd-modal-head">
            <h3>Signing secret</h3>
            <button class="fd-x" @click="secret = ''" aria-label="Close"><XIcon /></button>
          </header>
          <div class="fd-modal-body">
            <p class="fd-note">Copy it now: it won't be shown again. The receiver checks each request's <code>CallSign-Signature</code> header with it.</p>
            <div class="fd-secret">
              <code>{{ secret }}</code>
              <button class="btn btn-secondary" @click="copySecret"><CopyIcon class="btn-icon" /> Copy</button>
            </div>
          </div>
          <footer class="fd-modal-foot">
            <button class="btn btn-primary" @click="secret = ''">Done</button>
          </footer>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, watch, inject, onMounted } from 'vue'
import { Plus as PlusIcon, Pencil as PencilIcon, Trash2 as TrashIcon, X as XIcon, Send as SendIcon, Key as KeyIcon,
  Copy as CopyIcon, Mail as MailIcon, Webhook as WebhookIcon, Printer as PrinterIcon } from 'lucide-vue-next'
import { faxAPI } from '@/services/api'

const props = defineProps({ boxId: { type: [Number, String], default: null } })
const toast = inject('toast', null)

const endpoints = ref([])
const tenantEndpoints = ref([])
const notifySender = ref('failure')
const senderWas = ref('failure') // as stored
const notifyEmails = ref([])
const emailOnReceive = ref(true)
const links = ref(false)
const retries = ref({ webhook: 7, extension: 4 })
const editor = ref(null)
const editorError = ref('')
const saving = ref(false)
const testing = ref(null)
const secret = ref('')

const senderOptions = [
  { value: 'failure', label: 'Only when a fax fails' },
  { value: 'always', label: 'Always' },
  { value: 'off', label: 'Never' },
]
const typeIcon = { email: MailIcon, webhook: WebhookIcon, extension: PrinterIcon }
const eventsText = { received: 'Received', sent: 'Sent', all: 'Received and sent' }

// A box's endpoints replace the tenant's for the kinds of fax they cover.
const covers = (eps) => ({
  received: eps.some(e => e.enabled && e.priority !== 666 && (e.events === 'received' || e.events === 'all')),
  sent: eps.some(e => e.enabled && e.priority !== 666 && (e.events === 'sent' || e.events === 'all')),
})
const kindsText = (k) => [k.received && 'received faxes', k.sent && 'sent faxes'].filter(Boolean).join(' and ')
const boxCovers = computed(() => covers(endpoints.value))
const hears = (e, kind) => e.events === kind || e.events === 'all'
const shadowed = computed(() => props.boxId ? tenantEndpoints.value.filter(e =>
  (boxCovers.value.received && hears(e, 'received')) || (boxCovers.value.sent && hears(e, 'sent'))) : [])
const inherited = computed(() => props.boxId && endpoints.value.length ? tenantEndpoints.value.filter(e =>
  (!boxCovers.value.received && hears(e, 'received')) || (!boxCovers.value.sent && hears(e, 'sent'))) : [])
const shadowedKinds = computed(() => kindsText(boxCovers.value))
const inheritedKinds = computed(() => kindsText({ received: !boxCovers.value.received, sent: !boxCovers.value.sent }))
const targetText = (ep) => ep.endpoint_type === 'extension' ? `Extension ${ep.endpoint}` : ep.endpoint
const sendsText = (ep) => {
  if (ep.endpoint_type === 'webhook') return ep.inline ? 'JSON with the document' : 'JSON with a document link'
  if (ep.endpoint_type === 'extension') return 'The fax'
  return { full: ep.events === 'received' ? 'The fax' : 'Report and document', report: 'Report only',
    full_failure: 'Report and document, on failure' }[ep.email_kind] || ''
}
const targetLabel = computed(() => ({ email: 'Email addresses', webhook: 'Webhook URL', extension: 'Extension' }[editor.value?.endpoint_type]))
const targetPlaceholder = computed(() => ({ email: 'faxes@example.com, office@example.com', webhook: 'https://example.com/fax', extension: '1001' }[editor.value?.endpoint_type]))

async function load() {
  try {
    const { data } = await faxAPI.listEndpoints(props.boxId)
    tenantEndpoints.value = data.tenant || []
    endpoints.value = props.boxId ? (data.box || []) : tenantEndpoints.value
    links.value = !!data.links
    if (data.retries) retries.value = data.retries
    if (props.boxId) {
      inbound.value = { mode: data.inbound_mode || 'receive', extension: data.extension || '' }
      inboundSaved.value = { ...inbound.value }
      senderWas.value = notifySender.value = data.notify_sender || 'failure'
      notifyEmails.value = data.notify_emails || []
      emailOnReceive.value = data.email_on_receive !== false
    }
  } catch (err) {
    toast?.error?.(err.response?.data?.error || 'Could not load delivery settings')
  }
}
onMounted(load)
watch(() => props.boxId, load)

const inbound = ref({ mode: 'receive', extension: '' })
const inboundSaved = ref({ mode: 'receive', extension: '' })
const savingInbound = ref(false)
const inboundChanged = computed(() => inbound.value.mode !== inboundSaved.value.mode ||
  (inbound.value.mode === 'ring_extension' && inbound.value.extension !== inboundSaved.value.extension))

async function saveInbound() {
  savingInbound.value = true
  try {
    await faxAPI.updateBox(props.boxId, { inbound_mode: inbound.value.mode, extension: inbound.value.extension })
    inboundSaved.value = { ...inbound.value }
    toast?.success?.('Saved')
  } catch (err) {
    toast?.error?.(err.response?.data?.error || 'Could not save')
  } finally {
    savingInbound.value = false
  }
}

const savingSender = ref(false)
async function saveSender() {
  savingSender.value = true
  try {
    await faxAPI.setNotifySender(props.boxId, notifySender.value)
    senderWas.value = notifySender.value
    toast?.success?.('Saved')
  } catch (err) {
    toast?.error?.(err.response?.data?.error || 'Could not save')
  } finally {
    savingSender.value = false
  }
}

function openEditor(ep) {
  editorError.value = ''
  editor.value = ep
    ? { id: ep.id, endpoint_type: ep.endpoint_type, endpoint: ep.endpoint, events: ep.events, email_kind: ep.email_kind || 'full',
        inline: ep.inline, priority: ep.priority, name: ep.name, enabled: ep.enabled }
    : { endpoint_type: 'email', endpoint: '', events: 'received', email_kind: 'full', inline: false, priority: 0, name: '', enabled: true }
}
watch(() => editor.value?.endpoint_type, (t) => { if (t === 'extension' && editor.value) editor.value.events = 'received' })
watch(() => editor.value?.events, (e) => { if (e === 'received' && editor.value?.email_kind === 'full_failure') editor.value.email_kind = 'full' })

async function save() {
  if (saving.value) return
  saving.value = true
  editorError.value = ''
  const body = { ...editor.value, box_id: props.boxId ? Number(props.boxId) : null }
  try {
    const { data } = body.id ? await faxAPI.updateEndpoint(body.id, body) : await faxAPI.createEndpoint(body)
    editor.value = null
    if (data.secret) secret.value = data.secret
    toast?.success?.('Endpoint saved')
    await load()
  } catch (err) {
    editorError.value = err.response?.data?.error || 'Could not save the endpoint'
  } finally {
    saving.value = false
  }
}

async function remove(ep) {
  if (!(await askFirst(`Delete the endpoint ${targetText(ep)}?`, 'Delete'))) return
  try {
    await faxAPI.deleteEndpoint(ep.id)
    await load()
  } catch (err) {
    toast?.error?.(err.response?.data?.error || 'Could not delete the endpoint')
  }
}

async function rotate(ep) {
  if (!(await askFirst('Make a new signing secret? The current one stops working at once.', 'New secret'))) return
  try {
    const { data } = await faxAPI.rotateEndpointSecret(ep.id)
    secret.value = data.secret
    await load()
  } catch (err) {
    toast?.error?.(err.response?.data?.error || 'Could not make a new secret')
  }
}

async function test(ep) {
  testing.value = ep.id
  try {
    const { data } = await faxAPI.testEndpoint(ep.id)
    if (data.ok) toast?.success?.(`Test delivered: ${data.detail}`)
    else toast?.error?.(`Test failed: ${data.detail}`)
  } catch (err) {
    toast?.error?.(err.response?.data?.error || 'Could not run the test')
  } finally {
    testing.value = null
  }
}

async function copySecret() {
  try {
    await navigator.clipboard.writeText(secret.value)
    toast?.success?.('Copied')
  } catch {
    toast?.error?.('Could not copy: select it and copy it instead')
  }
}
</script>

<style scoped>
.fd { display: flex; flex-direction: column; gap: 16px; }
.fd-card { background: white; border: 1px solid var(--border-color); border-radius: 8px; padding: 16px 20px; min-width: 0; }
.fd-head > div { flex: 1 1 260px; }
.fd-head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 12px; }
.fd-head h3 { margin: 0; font-size: 15px; }
.fd-sub { margin: 4px 0 0; font-size: 12px; color: var(--text-muted); max-width: 72ch; }
.fd-choice { display: flex; flex-wrap: wrap; gap: 16px; }
.fd-inline { margin-top: 10px; max-width: 200px; }
.fd-save { margin-top: 10px; display: flex; justify-content: flex-end; }
.fd-radio, .fd-check { display: flex; align-items: center; gap: 6px; font-size: 13px; }
.fd-note { font-size: 12px; color: var(--text-muted); margin: 2px 0 0; }
.fd-note code, .fd-secret code { font-size: 12px; }
.fd-shadow { margin-top: 10px; }
.fd-empty { text-align: center; color: var(--text-muted); padding: 16px; margin: 0; font-size: 13px; border-top: 1px solid var(--border-color); }
.fd-list { list-style: none; margin: 0; padding: 0; border-top: 1px solid var(--border-color); }
.fd-list li { display: flex; gap: 12px; align-items: flex-start; padding: 10px 0; border-bottom: 1px solid var(--border-color); font-size: 13px; }
.fd-list li.off .fd-target, .fd-list li.off .fd-prio { color: var(--text-muted); }
.fd-prio { flex: none; min-width: 34px; text-align: center; font-size: 11px; font-weight: 600; font-variant-numeric: tabular-nums; background: #f1f5f9; color: #475569; border-radius: 4px; padding: 2px 6px; margin-top: 1px; }
.fd-main { flex: 1; min-width: 0; }
.fd-where { display: flex; align-items: center; gap: 6px; }
.fd-type { width: 14px; height: 14px; flex: none; color: var(--text-muted); }
.fd-target { overflow-wrap: anywhere; }
.fd-actions { flex: none; display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 4px 10px; max-width: 50%; }
.fd-actions .btn-link { display: inline-flex; align-items: center; gap: 4px; background: none; border: none; padding: 0; color: var(--primary-color); font-size: 11px; font-weight: 500; cursor: pointer; }
.fd-actions .btn-link:disabled { opacity: 0.6; cursor: default; }
.fd-actions .btn-link svg { width: 12px; height: 12px; }
.fd-actions .btn-link.danger { color: #ef4444; }
.fd-overlay { position: fixed; inset: 0; background: rgba(15, 23, 42, 0.5); z-index: var(--z-modal, 1000); display: flex; align-items: center; justify-content: center; padding: 16px; }
.fd-modal { background: white; border-radius: 12px; width: 100%; max-width: 480px; max-height: 92vh; display: flex; flex-direction: column; }
.fd-modal-head { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.fd-modal-head h3 { margin: 0; font-size: 16px; }
.fd-x { background: none; border: none; cursor: pointer; color: var(--text-muted); display: flex; }
.fd-x svg { width: 18px; height: 18px; }
.fd-modal-body { padding: 16px 20px; display: flex; flex-direction: column; gap: 12px; overflow-y: auto; }
.fd-field { display: flex; flex-direction: column; gap: 4px; font-size: 12px; font-weight: 500; }
.fd-field em { font-style: normal; font-weight: 400; color: var(--text-muted); }
.fd-row { display: flex; gap: 12px; }
.fd-row .fd-field { flex: 1 1 160px; }
.fd-row .fd-narrow { flex: 0 0 96px; }
.fd-error { margin: 0; font-size: 12px; color: #b91c1c; }
.fd-secret { display: flex; gap: 8px; align-items: center; background: #f8fafc; border: 1px solid var(--border-color); border-radius: 6px; padding: 8px 10px; }
.fd-secret code { flex: 1; overflow-wrap: anywhere; user-select: all; }
.fd-modal-foot { display: flex; justify-content: flex-end; gap: 10px; padding: 12px 20px; border-top: 1px solid var(--border-color); }
</style>
