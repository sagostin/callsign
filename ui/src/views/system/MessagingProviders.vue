<template>
  <div class="mc">
    <div class="view-header">
      <div class="header-content">
        <h2>Messaging</h2>
        <p class="text-muted text-sm">
          Connectors link CallSign to carrier accounts for SMS and MMS. Numbers given to a tenant turn on texting for that
          tenant's DID.
        </p>
      </div>
      <div class="header-actions">
        <button v-if="tab === 'connectors'" class="btn btn-primary" @click="openConnector()">
          <PlusIcon class="btn-icon" /> Add connector
        </button>
        <button v-else class="btn btn-primary" :disabled="!connectors.length" @click="openNumber()">
          <PlusIcon class="btn-icon" /> Add number
        </button>
      </div>
    </div>

    <div class="tabs" role="tablist">
      <button class="tab" role="tab" :aria-selected="tab === 'connectors'" :class="{ active: tab === 'connectors' }" @click="tab = 'connectors'">
        <ServerIcon class="tab-icon" /> Connectors
      </button>
      <button class="tab" role="tab" :aria-selected="tab === 'numbers'" :class="{ active: tab === 'numbers' }" @click="tab = 'numbers'">
        <HashIcon class="tab-icon" /> Numbers
      </button>
    </div>

    <div v-if="loadError" class="mc-error" role="alert">{{ loadError }}</div>

    <!-- CONNECTORS -->
    <section v-else-if="tab === 'connectors'">
      <div v-if="secret" class="mc-secret" role="status">
        <strong>Copy the signing secret for {{ secret.name }} now</strong>
        <p>Your gateway checks the <code>CallSign-Signature</code> header on texts CallSign sends with it, and signs what it sends back
          with it (or sends it as a bearer token). It won't be shown again.</p>
        <div class="mc-secret-row">
          <code class="mc-secret-value">{{ secret.value }}</code>
          <button class="btn btn-secondary btn-sm" @click="copy(secret.value)">{{ copied === secret.value ? 'Copied' : 'Copy' }}</button>
        </div>
        <button class="mc-link" @click="secret = null">I've saved it</button>
      </div>
      <p v-if="loaded && !connectors.length" class="mc-empty">
        No connectors yet. Add one with your carrier account's API key, then point the carrier's webhooks at the URLs it shows.
      </p>
      <article v-for="c in connectors" :key="c.id" class="mc-card" :class="{ off: !c.enabled }">
        <header class="mc-card-head">
          <div>
            <h3>{{ c.name }}</h3>
            <span class="mc-type">{{ typeLabel(c.type) }}</span>
          </div>
          <div class="mc-badges">
            <span v-if="c.is_default" class="badge badge-info">Default</span>
            <span v-if="!c.enabled" class="badge badge-neutral">Off</span>
            <span v-else-if="c.ready" class="badge badge-good">Ready</span>
            <span v-else class="badge badge-warn">Needs setup</span>
          </div>
        </header>
        <p v-if="c.enabled && c.problem" class="mc-problem">{{ sentence(c.problem) }}</p>

        <dl class="mc-urls">
          <div v-if="c.type === 'callsign_http' && c.base_url">
            <dt>Texts go to</dt>
            <dd><code :title="c.base_url">{{ c.base_url }}</code></dd>
          </div>
          <div>
            <dt>Inbound messages</dt>
            <dd><code :title="url(c.inbound_url)">{{ url(c.inbound_url) }}</code>
              <button class="btn btn-secondary btn-sm" @click="copy(url(c.inbound_url))">{{ copied === url(c.inbound_url) ? 'Copied' : 'Copy' }}</button></dd>
          </div>
          <div>
            <dt>Delivery reports</dt>
            <dd><code :title="url(c.status_url)">{{ url(c.status_url) }}</code>
              <button class="btn btn-secondary btn-sm" @click="copy(url(c.status_url))">{{ copied === url(c.status_url) ? 'Copied' : 'Copy' }}</button></dd>
          </div>
        </dl>

        <footer class="mc-card-foot">
          <span class="text-muted text-sm">{{ c.numbers }} {{ c.numbers === 1 ? 'number' : 'numbers' }}</span>
          <div class="mc-actions">
            <button v-if="!c.is_default && c.enabled" class="btn btn-secondary btn-sm" @click="makeDefault(c)">Make default</button>
            <button class="btn btn-secondary btn-sm" @click="openRequests(c)">Requests</button>
            <button class="btn btn-secondary btn-sm" @click="openConnector(c)">Edit</button>
            <button class="btn btn-secondary btn-sm" @click="toggle(c)">{{ c.enabled ? 'Turn off' : 'Turn on' }}</button>
            <button class="btn btn-secondary btn-sm mc-danger" :disabled="c.numbers > 0" :title="c.numbers > 0 ? 'Move its numbers first' : ''" @click="removeConnector(c)">Delete</button>
          </div>
        </footer>
      </article>
      <p v-if="connectors.length" class="mc-note text-sm text-muted">
        A number sends through its own connector when it has one, otherwise through the default. Old installs can keep the
        carrier pointed at <code>/api/webhooks/telnyx/inbound</code> and <code>/status</code>, which go to the first Telnyx connector.
      </p>
    </section>

    <!-- NUMBERS -->
    <section v-else>
      <p v-if="loaded && !numbers.length" class="mc-empty">
        No numbers yet. Add the numbers your carrier account holds and give each to a tenant. The tenant's DID is created
        or updated to text through the number's connector.
      </p>
      <table v-else-if="numbers.length" class="mc-table">
        <thead>
          <tr><th>Number</th><th>Connector</th><th>Tenant</th><th>Texting</th><th><span class="sr-only">Actions</span></th></tr>
        </thead>
        <tbody>
          <tr v-for="n in numbers" :key="n.id">
            <td><code>{{ n.phone_number }}</code><div v-if="n.friendly_name" class="text-sm text-muted">{{ n.friendly_name }}</div></td>
            <td>{{ n.provider?.name || '—' }}</td>
            <td>{{ tenantName(n.tenant_id) }}</td>
            <td>
              <span v-if="!n.enabled || !n.sms_enabled" class="badge badge-neutral">Off</span>
              <template v-else><span class="badge badge-good">SMS</span> <span v-if="n.mms_enabled" class="badge badge-good">MMS</span></template>
            </td>
            <td class="mc-row-actions">
              <button class="btn btn-secondary btn-sm" @click="openNumber(n)">Edit</button>
              <button class="btn btn-secondary btn-sm mc-danger" @click="removeNumber(n)">Delete</button>
            </td>
          </tr>
        </tbody>
      </table>
    </section>

    <!-- CONNECTOR DIALOG -->
    <div v-if="connectorForm" class="modal-overlay" @click.self="connectorForm = null">
      <div class="modal cs-form" role="dialog" aria-modal="true" aria-labelledby="mc-cdlg">
        <div class="modal-header">
          <h3 id="mc-cdlg" class="modal-title">{{ connectorForm.id ? 'Edit connector' : 'Add connector' }}</h3>
          <button class="btn-icon" aria-label="Close" @click="connectorForm = null"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <div class="ff">
            <label class="ff-label" for="mc-name">Name</label>
            <input id="mc-name" v-model.trim="connectorForm.name" class="input-field" placeholder="Main carrier account" />
          </div>
          <div class="ff">
            <label class="ff-label" for="mc-type">Carrier</label>
            <select id="mc-type" v-model="connectorForm.type" class="input-field" :disabled="!!connectorForm.id">
              <option v-for="t in types" :key="t" :value="t">{{ typeLabel(t) }}</option>
            </select>
          </div>
          <template v-if="isHTTP">
            <div class="ff">
              <label class="ff-label" for="mc-url">URL texts are sent to</label>
              <input id="mc-url" v-model.trim="connectorForm.base_url" class="input-field" placeholder="https://gateway.example.com/callsign/messages" aria-describedby="mc-url-hint" />
              <p id="mc-url-hint" class="ff-hint">CallSign POSTs each text here as JSON in the CallSign format. Your gateway answers with its <code>external_id</code>, then sends inbound texts and delivery reports to the URLs shown on the connector.</p>
            </div>
            <div class="ff">
              <label class="ff-label" for="mc-tok">Bearer token <span class="ff-opt">optional</span></label>
              <input id="mc-tok" v-model="connectorForm.api_key" type="password" class="input-field" autocomplete="new-password"
                :placeholder="connectorForm.has_api_key ? 'Saved' : ''" aria-describedby="mc-tok-hint" />
              <p id="mc-tok-hint" class="ff-hint">Sent as <code>Authorization: Bearer …</code> if your gateway wants one. Every request is signed either way.</p>
            </div>
            <label v-if="connectorForm.id" class="form-check">
              <input type="checkbox" v-model="connectorForm.new_signing_secret" /> Make a new signing secret (the old one stops working)
            </label>
            <p v-else class="ff-hint">A signing secret is made when you add the connector and shown once.</p>
          </template>
          <template v-else-if="isTwilio">
            <div class="ff">
              <label class="ff-label" for="mc-sid">Account SID</label>
              <input id="mc-sid" v-model.trim="connectorForm.account_sid" class="input-field" autocomplete="off" spellcheck="false" />
            </div>
            <div class="ff">
              <label class="ff-label" for="mc-tok2">Auth token</label>
              <input id="mc-tok2" v-model="connectorForm.auth_token" type="password" class="input-field" autocomplete="new-password"
                :placeholder="connectorForm.has_auth_token ? 'Saved' : ''" aria-describedby="mc-tok2-hint" />
              <p id="mc-tok2-hint" class="ff-hint">
                {{ connectorForm.has_auth_token ? 'Leave empty to keep the saved token.' : 'From the carrier portal. Stored encrypted.' }}
                It also checks that webhooks come from the carrier, so set this server's public URL (PUBLIC_URL) to the address the carrier calls.
              </p>
            </div>
            <div class="ff">
              <label class="ff-label" for="mc-base2">API address <span class="ff-opt">optional</span></label>
              <input id="mc-base2" v-model.trim="connectorForm.base_url" class="input-field" placeholder="https://api.twilio.com" aria-describedby="mc-base2-hint" />
              <p id="mc-base2-hint" class="ff-hint">For another carrier with a compatible API, its address up to (not including) <code>/2010-04-01</code>.</p>
            </div>
          </template>
          <template v-else>
          <div class="ff">
            <label class="ff-label" for="mc-key">API key</label>
            <input id="mc-key" v-model="connectorForm.api_key" type="password" class="input-field" autocomplete="new-password"
              :placeholder="connectorForm.has_api_key ? 'Saved' : ''" aria-describedby="mc-key-hint" />
            <p id="mc-key-hint" class="ff-hint">
              {{ connectorForm.has_api_key ? 'Leave empty to keep the saved key.' : 'From the carrier portal. Stored encrypted.' }}
            </p>
          </div>
          <div class="ff">
            <label class="ff-label" for="mc-prof">Messaging profile ID <span class="ff-opt">optional</span></label>
            <input id="mc-prof" v-model.trim="connectorForm.messaging_profile_id" class="input-field" autocomplete="off" />
          </div>
          <div class="ff">
            <label class="ff-label" for="mc-pub">Public key</label>
            <input id="mc-pub" v-model.trim="connectorForm.webhook_key" class="input-field" autocomplete="off"
              :placeholder="connectorForm.has_webhook_key ? 'Saved' : ''" aria-describedby="mc-pub-hint" />
            <p id="mc-pub-hint" class="ff-hint">
              The account's public key, used to check that webhooks come from the carrier. Without it, inbound messages and
              delivery reports are refused.
            </p>
          </div>
          </template>
          <details class="mc-more">
            <summary>More</summary>
            <div v-if="!isHTTP && !isTwilio" class="ff">
              <label class="ff-label" for="mc-base">API address <span class="ff-opt">optional</span></label>
              <input id="mc-base" v-model.trim="connectorForm.base_url" class="input-field" placeholder="The carrier's own" />
            </div>
            <label class="form-check"><input type="checkbox" v-model="connectorForm.supports_mms" /> Sends MMS</label>
            <label class="form-check"><input type="checkbox" v-model="connectorForm.handles_opt_out" /> The carrier answers STOP, START and HELP itself</label>
            <div class="ff-hint">CallSign still records who opted out and blocks texts to them; it just doesn't send its own replies.</div>
          </details>
          <p v-if="formError" class="ff-error" role="alert">{{ formError }}</p>
        </div>
        <div class="modal-footer">
          <button class="btn btn-secondary" @click="connectorForm = null">Cancel</button>
          <button class="btn btn-primary" :disabled="saving || !connectorForm.name" @click="saveConnector">
            {{ saving ? 'Saving…' : connectorForm.id ? 'Save' : 'Add connector' }}
          </button>
        </div>
      </div>
    </div>

    <!-- REQUESTS -->
    <div v-if="requests" class="modal-overlay" @click.self="requests = null">
      <div class="modal mc-req-modal" role="dialog" aria-modal="true" aria-labelledby="mc-rdlg">
        <div class="modal-header">
          <h3 id="mc-rdlg" class="modal-title">Requests: {{ requests.connector.name }}</h3>
          <button class="btn-icon" aria-label="Close" @click="requests = null"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <div class="mc-req-bar">
            <div class="mc-seg" role="group" aria-label="Show">
              <button v-for="k in REQ_KINDS" :key="k.value" class="mc-seg-btn" :aria-pressed="requests.kind === k.value" @click="loadRequests(k.value)">{{ k.label }}</button>
            </div>
            <button class="btn btn-secondary btn-sm" @click="loadRequests(requests.kind)">Refresh</button>
          </div>
          <p class="text-sm text-muted mc-req-note">The last 100 sends and webhooks, newest first. Message text isn't kept.</p>
          <p v-if="requests.error" class="ff-error" role="alert">{{ requests.error }}</p>
          <p v-else-if="!requests.rows.length" class="mc-empty">{{ requests.loading ? 'Loading…' : 'No requests yet.' }}</p>
          <table v-else class="mc-table mc-req-table">
            <thead><tr><th>When</th><th>What</th><th>Numbers</th><th>Result</th></tr></thead>
            <tbody>
              <tr v-for="r in requests.rows" :key="r.id">
                <td class="mc-nowrap">{{ fmtTime(r.created_at) }}</td>
                <td>{{ kindLabel(r.kind) }}</td>
                <td class="mc-nums"><template v-if="r.from || r.to"><code>{{ r.from || '—' }}</code> → <code>{{ r.to || '—' }}</code></template><span v-else class="text-muted">—</span></td>
                <td>
                  <span class="badge" :class="r.ok ? 'badge-good' : 'badge-bad'">{{ r.http_status || 'No answer' }}</span>
                  <span class="mc-req-detail">{{ r.detail }}</span>
                  <span class="text-muted text-sm"> · {{ r.ms }} ms</span>
                  <div v-if="r.external_id" class="text-sm text-muted">ID <code>{{ r.external_id }}</code></div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <!-- NUMBER DIALOG -->
    <div v-if="numberForm" class="modal-overlay" @click.self="numberForm = null">
      <div class="modal cs-form" role="dialog" aria-modal="true" aria-labelledby="mc-ndlg">
        <div class="modal-header">
          <h3 id="mc-ndlg" class="modal-title">{{ numberForm.id ? 'Edit number' : 'Add number' }}</h3>
          <button class="btn-icon" aria-label="Close" @click="numberForm = null"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <div class="ff">
            <label class="ff-label" for="mc-num">Number</label>
            <input id="mc-num" v-model.trim="numberForm.phone_number" class="input-field" :placeholder="locale.example" aria-describedby="mc-num-hint" />
            <p id="mc-num-hint" class="ff-hint">With + and the country code.</p>
          </div>
          <div class="ff">
            <label class="ff-label" for="mc-nconn">Connector</label>
            <select id="mc-nconn" v-model="numberForm.provider_id" class="input-field">
              <option v-for="c in connectors" :key="c.id" :value="c.id">{{ c.name }}</option>
            </select>
          </div>
          <div class="ff">
            <label class="ff-label" for="mc-nten">Tenant</label>
            <select id="mc-nten" v-model="numberForm.tenant_id" class="input-field" aria-describedby="mc-nten-hint">
              <option :value="null">Not given to a tenant</option>
              <option v-for="t in tenants" :key="t.id" :value="t.id">{{ t.name }}</option>
            </select>
            <p id="mc-nten-hint" class="ff-hint">The tenant's DID texts through this connector. If the tenant has no DID for the number, an SMS-only one is made.</p>
          </div>
          <div class="ff">
            <label class="ff-label" for="mc-nname">Label <span class="ff-opt">optional</span></label>
            <input id="mc-nname" v-model.trim="numberForm.friendly_name" class="input-field" />
          </div>
          <label class="form-check"><input type="checkbox" v-model="numberForm.sms_enabled" /> Texting on</label>
          <label class="form-check"><input type="checkbox" v-model="numberForm.mms_enabled" :disabled="!numberForm.sms_enabled" /> Pictures (MMS)</label>
          <p v-if="formError" class="ff-error" role="alert">{{ formError }}</p>
        </div>
        <div class="modal-footer">
          <button class="btn btn-secondary" @click="numberForm = null">Cancel</button>
          <button class="btn btn-primary" :disabled="saving || !numberForm.phone_number || !numberForm.provider_id" @click="saveNumber">
            {{ saving ? 'Saving…' : numberForm.id ? 'Save' : 'Add number' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, inject } from 'vue'
import { Plus as PlusIcon, Server as ServerIcon, Hash as HashIcon, X as XIcon } from 'lucide-vue-next'
import { systemAPI } from '../../services/api'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const toast = inject('toast', null)

const tab = ref('connectors')
const loaded = ref(false)
const loadError = ref('')
const connectors = ref([])
const types = ref([])
const numbers = ref([])
const tenants = ref([])
const connectorForm = ref(null)
const numberForm = ref(null)
const formError = ref('')
const saving = ref(false)
const copied = ref('')
const secret = ref(null)
const requests = ref(null)
const isHTTP = computed(() => connectorForm.value?.type === 'callsign_http')
const isTwilio = computed(() => connectorForm.value?.type === 'twilio_compat')
const REQ_KINDS = [
  { value: '', label: 'All' },
  { value: 'send', label: 'Sends' },
  { value: 'inbound', label: 'Inbound' },
  { value: 'status', label: 'Reports' },
]
const kindLabel = (k) => ({ send: 'Send', inbound: 'Inbound text', status: 'Delivery report' }[k] || k)
const fmtTime = (v) => new Date(v).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' })

const typeNames = { telnyx: 'Telnyx', twilio_compat: 'Twilio-compatible', callsign_http: 'CallSign HTTP (any gateway)' }
const typeLabel = (t) => typeNames[t] || t
const errText = (e) => e.response?.data?.error || e.message || 'Unknown error'
const sentence = (s) => (s ? s.charAt(0).toUpperCase() + s.slice(1) + (s.endsWith('.') ? '' : '.') : '')
const url = (u) => (u.startsWith('http') ? u : window.location.origin + u)
const tenantName = (id) => (id ? tenants.value.find((t) => t.id === id)?.name || `Tenant ${id}` : '—')

const load = async () => {
  loadError.value = ''
  try {
    const [c, n, t] = await Promise.all([
      systemAPI.listMessagingProviders(),
      systemAPI.listMessagingNumbers(),
      systemAPI.listTenants({ limit: 1000 }),
    ])
    connectors.value = c.data || []
    types.value = c._meta?.types || ['telnyx']
    numbers.value = n.data || []
    tenants.value = Array.isArray(t.data) ? t.data : t.data?.tenants || []
    loaded.value = true
  } catch (e) {
    loadError.value = 'Could not load messaging: ' + errText(e)
  }
}
onMounted(load)

const copy = async (text) => {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = text
    setTimeout(() => { if (copied.value === text) copied.value = '' }, 2000)
  } catch {
    toast?.error('Select it on the page and copy it from there.', "It couldn't be copied")
  }
}

const openConnector = (c) => {
  formError.value = ''
  connectorForm.value = c
    ? { id: c.id, name: c.name, type: c.type, messaging_profile_id: c.messaging_profile_id, base_url: c.base_url,
        supports_mms: c.supports_mms, handles_opt_out: !!c.handles_opt_out, has_api_key: c.has_api_key, has_webhook_key: c.has_webhook_key, api_key: '', webhook_key: '', new_signing_secret: false,
        account_sid: c.account_sid || '', auth_token: '', has_auth_token: c.has_auth_token }
    : { name: '', type: types.value[0] || 'telnyx', messaging_profile_id: '', base_url: '', supports_mms: true, handles_opt_out: false, api_key: '', webhook_key: '', account_sid: '', auth_token: '' }
}

const saveConnector = async () => {
  const f = connectorForm.value
  saving.value = true
  formError.value = ''
  try {
    const data = { name: f.name, type: f.type, messaging_profile_id: f.messaging_profile_id, base_url: f.base_url,
      supports_mms: f.supports_mms, handles_opt_out: f.handles_opt_out, api_key: f.api_key, webhook_key: f.webhook_key,
      new_signing_secret: !!f.new_signing_secret, account_sid: f.account_sid, auth_token: f.auth_token }
    const res = f.id ? await systemAPI.updateMessagingProvider(f.id, data) : await systemAPI.createMessagingProvider(data)
    if (res.data?.signing_secret) secret.value = { name: res.data.name, value: res.data.signing_secret }
    connectorForm.value = null
    await load()
  } catch (e) {
    formError.value = errText(e)
  } finally {
    saving.value = false
  }
}

const toggle = async (c) => {
  try {
    await systemAPI.updateMessagingProvider(c.id, { enabled: !c.enabled })
    await load()
  } catch (e) {
    loadError.value = errText(e)
  }
}

const makeDefault = async (c) => {
  try {
    await systemAPI.makeDefaultMessagingProvider(c.id)
    await load()
  } catch (e) {
    loadError.value = errText(e)
  }
}

const removeConnector = async (c) => {
  if (!(await askFirst(`Delete the connector "${c.name}"? Its webhook URLs stop working.`, 'Delete'))) return
  try {
    await systemAPI.deleteMessagingProvider(c.id)
    await load()
  } catch (e) {
    loadError.value = errText(e)
  }
}

const openRequests = (c) => {
  requests.value = { connector: c, kind: '', rows: [], loading: true, error: '' }
  loadRequests('')
}

const loadRequests = async (kind) => {
  const r = requests.value
  if (!r) return
  r.kind = kind
  r.loading = true
  r.error = ''
  try {
    const res = await systemAPI.messagingProviderRequests(r.connector.id, kind ? { kind } : {})
    r.rows = Array.isArray(res.data) ? res.data : []
  } catch (e) {
    r.error = 'Could not load the requests: ' + errText(e)
  } finally {
    r.loading = false
  }
}

const openNumber = (n) => {
  formError.value = ''
  numberForm.value = n
    ? { id: n.id, phone_number: n.phone_number, provider_id: n.provider_id, tenant_id: n.tenant_id ?? null,
        friendly_name: n.friendly_name, sms_enabled: n.sms_enabled, mms_enabled: n.mms_enabled, enabled: n.enabled }
    : { phone_number: '', provider_id: connectors.value.find((c) => c.is_default)?.id || connectors.value[0]?.id,
        tenant_id: null, friendly_name: '', sms_enabled: true, mms_enabled: false, enabled: true }
}

const saveNumber = async () => {
  const f = numberForm.value
  saving.value = true
  formError.value = ''
  try {
    const data = { phone_number: f.phone_number, provider_id: f.provider_id, tenant_id: f.tenant_id, friendly_name: f.friendly_name,
      sms_enabled: f.sms_enabled, mms_enabled: f.sms_enabled && f.mms_enabled, enabled: f.enabled ?? true }
    if (f.id) await systemAPI.updateMessagingNumber(f.id, data)
    else await systemAPI.createMessagingNumber(data)
    numberForm.value = null
    await load()
  } catch (e) {
    formError.value = errText(e)
  } finally {
    saving.value = false
  }
}

const removeNumber = async (n) => {
  if (!(await askFirst(`Delete ${n.phone_number}? Texting stops on the tenant's DID.`, 'Delete'))) return
  try {
    await systemAPI.deleteMessagingNumber(n.id)
    await load()
  } catch (e) {
    loadError.value = errText(e)
  }
}
</script>

<style scoped>
.mc { display: flex; flex-direction: column; gap: var(--spacing-4); }
.mc .view-header { margin-bottom: 0; }
.modal-body { display: flex; flex-direction: column; gap: var(--spacing-4); }
.modal-body .form-check + .form-check { margin-top: calc(-1 * var(--spacing-2)); }
.tabs { display: flex; gap: var(--spacing-1); border-bottom: 1px solid var(--border-light); }
.tab {
  display: inline-flex; align-items: center; gap: var(--spacing-2);
  padding: var(--spacing-2) var(--spacing-4); border: 0; background: none; cursor: pointer;
  color: var(--text-secondary); font-weight: var(--font-medium); border-bottom: 2px solid transparent; margin-bottom: -1px;
}
.tab.active { color: var(--text-primary); border-bottom-color: var(--primary); }
.tab-icon { width: 16px; height: 16px; }
.mc-error { padding: var(--spacing-3) var(--spacing-4); border-radius: var(--radius-md); background: var(--status-bad-bg); color: var(--status-bad); }
.mc-empty { padding: var(--spacing-8) var(--spacing-4); text-align: center; color: var(--text-secondary); max-width: 60ch; margin: 0 auto; }
.mc-card {
  border: 1px solid var(--border-light); border-radius: var(--radius-lg); background: var(--bg-card);
  padding: var(--spacing-4) var(--spacing-5); display: flex; flex-direction: column; gap: var(--spacing-3);
}
.mc-card + .mc-card { margin-top: var(--spacing-3); }
.mc-card.off { opacity: 0.75; }
.mc-card-head { display: flex; justify-content: space-between; align-items: flex-start; gap: var(--spacing-3); }
.mc-card-head h3 { margin: 0; font-size: var(--text-base); font-weight: var(--font-semibold); }
.mc-type { font-size: var(--text-sm); color: var(--text-secondary); }
.mc-badges { display: flex; gap: var(--spacing-2); }
.mc-problem { margin: 0; padding: var(--spacing-2) var(--spacing-3); border-radius: var(--radius-md); background: var(--status-warn-bg); color: var(--status-warn); font-size: var(--text-sm); }
.mc-urls { margin: 0; display: grid; gap: var(--spacing-2); }
.mc-urls div { display: grid; grid-template-columns: 9rem 1fr; align-items: center; gap: var(--spacing-3); }
.mc-urls dt { font-size: var(--text-sm); color: var(--text-secondary); }
.mc-urls dd { margin: 0; display: flex; align-items: center; gap: var(--spacing-2); min-width: 0; }
.mc-urls code { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: var(--text-sm); min-width: 0; }
.mc-card-foot { display: flex; justify-content: space-between; align-items: center; gap: var(--spacing-3); flex-wrap: wrap; }
.mc-actions, .mc-row-actions { display: flex; gap: var(--spacing-2); justify-content: flex-end; }
.mc-danger { color: var(--status-bad); }
.mc-note { margin: var(--spacing-3) 0 0; max-width: 75ch; }
.mc-table { width: 100%; border-collapse: collapse; background: var(--bg-card); border: 1px solid var(--border-light); border-radius: var(--radius-lg); overflow: hidden; }
.mc-table th { text-align: left; font-size: var(--text-sm); font-weight: var(--font-medium); color: var(--text-secondary); padding: var(--spacing-3) var(--spacing-4); border-bottom: 1px solid var(--border-light); }
.mc-table td { padding: var(--spacing-3) var(--spacing-4); border-bottom: 1px solid var(--border-light); vertical-align: middle; }
.mc-table tr:last-child td { border-bottom: 0; }
.mc-more { display: flex; flex-direction: column; gap: var(--spacing-3); }
.mc-more[open] { gap: var(--spacing-4); }
.mc-more summary { cursor: pointer; color: var(--text-secondary); font-size: var(--text-sm); }
.mc-secret { border: 1px solid var(--status-good-subtle); background: var(--status-good-bg); border-radius: var(--radius-md); padding: var(--spacing-3) var(--spacing-4); display: flex; flex-direction: column; gap: var(--spacing-2); margin-bottom: var(--spacing-3); }
.mc-secret p { margin: 0; font-size: var(--text-sm); color: var(--text-secondary); max-width: 75ch; }
.mc-secret-row { display: flex; gap: var(--spacing-2); align-items: center; }
.mc-secret-value { flex: 1; min-width: 0; overflow-wrap: anywhere; background: var(--bg-card); border: 1px solid var(--border-light); border-radius: var(--radius-sm); padding: var(--spacing-2) var(--spacing-3); }
.mc-link { align-self: flex-start; border: 0; background: none; padding: 0; color: var(--primary); cursor: pointer; font-size: var(--text-sm); }
.mc-req-modal { width: min(880px, 96vw); max-width: none; }
.mc-req-bar { display: flex; justify-content: space-between; align-items: center; gap: var(--spacing-3); flex-wrap: wrap; }
.mc-req-note { margin: calc(-1 * var(--spacing-2)) 0 0; }
.mc-seg { display: inline-flex; border: 1px solid var(--border-light); border-radius: var(--radius-md); overflow: hidden; }
.mc-seg-btn { border: 0; background: var(--bg-card); padding: var(--spacing-1) var(--spacing-3); font-size: var(--text-sm); color: var(--text-secondary); cursor: pointer; }
.mc-seg-btn + .mc-seg-btn { border-left: 1px solid var(--border-light); }
.mc-seg-btn[aria-pressed="true"] { background: var(--primary); color: var(--text-on-primary, #fff); }
.mc-req-table td { font-size: var(--text-sm); vertical-align: top; }
.mc-nowrap { white-space: nowrap; }
.mc-nums code { font-size: var(--text-sm); }
.mc-req-detail { margin-left: var(--spacing-2); overflow-wrap: anywhere; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
@media (max-width: 640px) {
  .mc-urls div { grid-template-columns: 1fr; gap: var(--spacing-1); }
}
</style>
