<template>
  <div class="ig cs-form">
    <!-- A new signing secret: shown once -->
    <div v-if="secret" class="ig-secret" role="status">
      <div class="ig-secret-head">
        <KeyRoundIcon class="ig-secret-icon" aria-hidden="true" />
        <div>
          <strong>Copy the signing secret for {{ secret.name }} now</strong>
          <p>
            Your system checks the <code>CallSign-Signature</code> header with it. It won't be shown again.
            <template v-if="secret.rotated">The old secret keeps signing too for 24 hours, so you can switch over.</template>
          </p>
        </div>
      </div>
      <div class="ig-secret-row">
        <code class="ig-secret-value">{{ secret.value }}</code>
        <button class="btn btn-secondary" type="button" @click="copySecret">{{ copied ? 'Copied' : 'Copy' }}</button>
      </div>
      <button class="ig-link" type="button" @click="secret = null">I've saved it</button>
    </div>

    <div v-if="loadError" class="ff-error" role="alert">{{ loadError }}</div>

    <!-- CONNECTORS -->
    <section class="ig-section" aria-labelledby="ig-conn-title">
      <div class="ig-bar">
        <div>
          <h4 id="ig-conn-title" class="ig-title">Connectors</h4>
          <p class="ig-intro">Where events go: a URL on your system, and how CallSign signs in to it.</p>
        </div>
        <button v-if="!connForm" class="btn btn-secondary btn-sm" type="button" @click="startConnector()">
          <PlusIcon class="ig-btn-icon" aria-hidden="true" /> New connector
        </button>
      </div>

      <section v-if="connForm" class="fs" :aria-label="connForm.id ? 'Edit connector' : 'New connector'">
        <div class="fs-body fs-cols-2">
          <label class="ff">
            <span class="ff-label">Name</span>
            <input v-model="connForm.name" class="input-field" maxlength="100" placeholder="Guest app" />
          </label>
          <label class="ff">
            <span class="ff-label">URL</span>
            <input v-model="connForm.url" class="input-field mono" placeholder="https://app.example.com/callsign" />
          </label>
          <label class="ff">
            <span class="ff-label">Sign-in</span>
            <select v-model="connForm.auth_type" class="input-field">
              <option value="none">None (the signature only)</option>
              <option value="bearer">Bearer token</option>
              <option value="basic">Username and password</option>
              <option value="header">A header of your choosing</option>
            </select>
          </label>
          <label v-if="connForm.auth_type === 'basic'" class="ff">
            <span class="ff-label">Username</span>
            <input v-model="connForm.auth_username" class="input-field" autocomplete="off" />
          </label>
          <label v-if="connForm.auth_type === 'header'" class="ff">
            <span class="ff-label">Header name</span>
            <input v-model="connForm.auth_header_name" class="input-field mono" placeholder="X-Api-Key" />
          </label>
          <label v-if="connForm.auth_type !== 'none'" class="ff">
            <span class="ff-label">{{ connForm.auth_type === 'basic' ? 'Password' : connForm.auth_type === 'bearer' ? 'Token' : 'Header value' }}</span>
            <input v-model="connForm.auth_secret" class="input-field" type="password" autocomplete="new-password"
              :placeholder="connForm.has_auth_secret ? 'Saved: leave empty to keep it' : ''" />
          </label>
          <label class="ff">
            <span class="ff-label">Timeout</span>
            <select v-model.number="connForm.timeout_ms" class="input-field">
              <option :value="2000">2 seconds</option>
              <option :value="5000">5 seconds</option>
              <option :value="10000">10 seconds</option>
              <option :value="15000">15 seconds</option>
            </select>
          </label>
          <label class="form-check ff--full">
            <input type="checkbox" v-model="connForm.enabled" />
            <span class="form-check-text">
              <span class="form-check-title">On</span>
              <span class="form-check-desc">While it's off, events wait (up to 24 hours) instead of being sent.</span>
            </span>
          </label>
        </div>
        <p v-if="connError" class="ff-error" role="alert">{{ connError }}</p>
        <div class="ig-form-actions">
          <button class="btn btn-secondary" type="button" @click="connForm = null">Cancel</button>
          <button class="btn btn-primary" type="button" :disabled="saving" @click="saveConnector">
            {{ saving ? 'Saving…' : connForm.id ? 'Save' : 'Create connector' }}
          </button>
        </div>
      </section>

      <p v-if="loaded && !connectors.length && !connForm" class="ig-empty">No connectors yet. Make one to start sending events.</p>
      <ul v-if="connectors.length" class="ig-list">
        <li v-for="c in connectors" :key="c.id" class="ig-item">
          <div class="ig-main">
            <div class="ig-name">
              {{ c.name }}
              <span v-if="!c.enabled" class="badge badge-neutral">Off</span>
              <span v-if="c.rotating" class="badge badge-info">Rotating secret</span>
            </div>
            <div class="ig-meta">
              <code>{{ c.url }}</code>
              <span>{{ authLabel(c) }}</span>
              <span>{{ usedBy(c) }}</span>
            </div>
          </div>
          <div class="ig-actions">
            <button class="ig-link" type="button" @click="testConnector(c)">Send test</button>
            <button class="ig-link" type="button" @click="startConnector(c)">Edit</button>
            <button class="ig-link" type="button" @click="rotate(c)">New secret</button>
            <button class="ig-link danger" type="button" @click="removeConnector(c)">Delete</button>
          </div>
          <div v-if="tests[c.id]" class="ig-test" :class="tests[c.id].ok ? 'good' : 'bad'" role="status">
            <template v-if="tests[c.id].busy">Sending a test event…</template>
            <template v-else>
              <strong>{{ tests[c.id].ok ? 'Received' : 'Not received' }}</strong>
              <span>{{ tests[c.id].status ? `HTTP ${tests[c.id].status}` : '' }} {{ tests[c.id].ms != null ? `in ${tests[c.id].ms} ms` : '' }}</span>
              <span v-if="tests[c.id].error" class="ig-test-err">{{ tests[c.id].error }}</span>
              <details class="ig-details">
                <summary>What was sent</summary>
                <pre>POST {{ tests[c.id].url }}
{{ headerText(tests[c.id].request_headers) }}

{{ pretty(tests[c.id].request_body) }}</pre>
                <template v-if="tests[c.id].response">
                  <div class="ig-details-label">Answer</div>
                  <pre>{{ tests[c.id].response }}</pre>
                </template>
              </details>
            </template>
          </div>
        </li>
      </ul>
    </section>

    <!-- SUBSCRIPTIONS -->
    <section class="ig-section" aria-labelledby="ig-sub-title">
      <div class="ig-bar">
        <div>
          <h4 id="ig-sub-title" class="ig-title">Subscriptions</h4>
          <p class="ig-intro">Which events go to which connector, retried for 24 hours until your system answers 2xx. Or keep them in a feed that an API key reads, for a system that can't take webhooks.</p>
        </div>
        <button v-if="!subForm" class="btn btn-secondary btn-sm" type="button" @click="startSubscription()">
          <PlusIcon class="ig-btn-icon" aria-hidden="true" /> New subscription
        </button>
      </div>

      <section v-if="subForm" class="fs" :aria-label="subForm.id ? 'Edit subscription' : 'New subscription'">
        <div class="fs-body fs-cols-2">
          <label class="ff">
            <span class="ff-label">Name <span class="ff-opt">optional</span></span>
            <input v-model="subForm.name" class="input-field" maxlength="100" placeholder="Texts to the guest app" />
          </label>
          <fieldset class="ff ff--full ig-fieldset">
            <legend class="ff-label">Delivery</legend>
            <label class="form-check">
              <input type="radio" :value="false" v-model="subForm.pull" :disabled="!connectors.length" />
              <span class="form-check-text">
                <span class="form-check-title">Send to a connector</span>
                <span class="form-check-desc">{{ connectors.length ? 'CallSign posts each event to your system.' : 'Make a connector first.' }}</span>
              </span>
            </label>
            <label class="form-check">
              <input type="radio" :value="true" v-model="subForm.pull" />
              <span class="form-check-text">
                <span class="form-check-title">Keep for an API key to read</span>
                <span class="form-check-desc">Your system fetches the events from <code class="ig-type">GET /v1/events</code> or a live stream, with a key that has "Read event feeds". Events are kept for 14 days.</span>
              </span>
            </label>
          </fieldset>
          <template v-if="!subForm.pull">
            <label class="ff">
              <span class="ff-label">Connector</span>
              <select v-model.number="subForm.connector_id" class="input-field">
                <option v-for="c in connectors" :key="c.id" :value="c.id">{{ c.name }}</option>
              </select>
            </label>
            <label class="ff">
              <span class="ff-label">Path <span class="ff-opt">optional</span></span>
              <input v-model="subForm.path" class="input-field mono" placeholder="/events/sms" />
              <span class="ff-hint">Added to the connector's URL: {{ joined(subForm) }}</span>
            </label>
          </template>
          <fieldset class="ff ff--full ig-fieldset">
            <legend class="ff-label">Events</legend>
            <template v-for="fam in families" :key="fam.key">
              <label class="form-check">
                <input type="checkbox" v-model="subForm.families" :value="fam.key" />
                <span class="form-check-text">
                  <span class="form-check-title">{{ fam.label }} <code class="ig-type">{{ fam.key }}.*</code></span>
                  <span class="form-check-desc">{{ fam.types.length > 1 ? 'All of them, including any added later.' : fam.types[0].description }}</span>
                </span>
              </label>
              <template v-if="fam.types.length > 1 && !subForm.families.includes(fam.key)">
                <label v-for="e in fam.types" :key="e.type" class="form-check ig-indent">
                  <input type="checkbox" :value="e.type" v-model="subForm.events" />
                  <span class="form-check-text">
                    <span class="form-check-title"><code class="ig-type">{{ e.type }}</code></span>
                    <span class="form-check-desc">{{ e.description }}</span>
                  </span>
                </label>
              </template>
            </template>
            <label v-if="takesCalls(subForm)" class="form-check ig-callopt">
              <input type="checkbox" v-model="subForm.external_calls_only" />
              <span class="form-check-text">
                <span class="form-check-title">Outside calls only</span>
                <span class="form-check-desc">Leave out calls between your own extensions.</span>
              </span>
            </label>
          </fieldset>
          <fieldset class="ff ff--full ig-fieldset">
            <legend class="ff-label">Numbers</legend>
            <p class="ff-hint ig-numhint">For text events; call and voicemail events are always sent.</p>
            <label class="form-check">
              <input type="radio" :value="false" v-model="subForm.limitNumbers" />
              <span class="form-check-text"><span class="form-check-title">All numbers</span></span>
            </label>
            <label class="form-check">
              <input type="radio" :value="true" v-model="subForm.limitNumbers" :disabled="!numbers.length" />
              <span class="form-check-text">
                <span class="form-check-title">Only these</span>
                <span v-if="!numbers.length" class="form-check-desc">No numbers have texting on.</span>
              </span>
            </label>
            <div v-if="subForm.limitNumbers" class="ig-numbers">
              <label v-for="n in numbers" :key="n.id" class="form-check">
                <input type="checkbox" :value="n.destination_number" v-model="subForm.numbers" />
                <span class="form-check-text">
                  <span class="form-check-title mono">{{ n.destination_number }}</span>
                  <span v-if="n.description" class="form-check-desc">{{ n.description }}</span>
                </span>
              </label>
            </div>
          </fieldset>
          <label class="form-check ff--full">
            <input type="checkbox" v-model="subForm.enabled" />
            <span class="form-check-text"><span class="form-check-title">On</span></span>
          </label>
        </div>
        <p v-if="subError" class="ff-error" role="alert">{{ subError }}</p>
        <div class="ig-form-actions">
          <button class="btn btn-secondary" type="button" @click="subForm = null">Cancel</button>
          <button class="btn btn-primary" type="button" :disabled="saving" @click="saveSubscription">
            {{ saving ? 'Saving…' : subForm.id ? 'Save' : 'Create subscription' }}
          </button>
        </div>
      </section>

      <p v-if="loaded && !subscriptions.length && !subForm" class="ig-empty">
        No subscriptions yet.
      </p>
      <ul v-if="subscriptions.length" class="ig-list">
        <li v-for="s in subscriptions" :key="s.id" class="ig-item">
          <div class="ig-main">
            <div class="ig-name">
              {{ s.name || s.events.join(', ') }}
              <span v-if="s.disabled_reason" class="badge badge-bad">Turned off</span>
              <span v-else-if="!s.enabled" class="badge badge-neutral">Off</span>
              <span v-else-if="s.consecutive_dead" class="badge badge-warn">{{ s.consecutive_dead }} failed in a row</span>
            </div>
            <div class="ig-meta">
              <span v-if="s.name">{{ s.events.join(', ') }}</span>
              <span v-if="s.pull">Read with an API key · {{ s.last_read_at ? 'last read ' + when(s.last_read_at) : 'not read yet' }}</span>
              <span v-else>To {{ connectorName(s.connector_id) }}{{ s.path ? ' ' + s.path : '' }}</span>
              <span>{{ s.numbers?.length ? s.numbers.join(', ') : 'All numbers' }}</span>
              <span v-if="s.external_calls_only">Outside calls only</span>
            </div>
            <div v-if="s.pull" class="ig-meta">
              <span>Feed id <code class="ig-type">{{ s.uuid }}</code></span>
            </div>
            <div v-if="s.disabled_reason" class="ig-meta ig-reason">
              {{ s.disabled_reason }} ({{ when(s.disabled_at) }}). Fix the receiver, then turn it back on.
            </div>
          </div>
          <div class="ig-actions">
            <button v-if="s.pull" class="ig-link" type="button" @click="copyId(s)">{{ copiedSub === s.id ? 'Copied' : 'Copy id' }}</button>
            <button v-else class="ig-link" type="button" @click="showLog(s)">Deliveries</button>
            <button class="ig-link" type="button" @click="startSubscription(s)">Edit</button>
            <button class="ig-link danger" type="button" @click="removeSubscription(s)">Delete</button>
          </div>
        </li>
      </ul>
    </section>

    <!-- DELIVERY LOG -->
    <section v-if="subscriptions.length" ref="logEl" class="ig-section" aria-labelledby="ig-log-title">
      <div class="ig-bar ig-bar--stack">
        <div>
          <h4 id="ig-log-title" class="ig-title">Delivery log</h4>
          <p class="ig-intro">The last 14 days. A delivery that failed for good can be sent again, with the same event ID.</p>
        </div>
        <div class="ig-filters">
          <select v-model="logSub" class="input-field" aria-label="Subscription" @change="loadLog">
            <option :value="0">All subscriptions</option>
            <option v-for="s in subscriptions.filter(x => !x.pull)" :key="s.id" :value="s.id">{{ s.name || s.events.join(', ') }}</option>
          </select>
          <select v-model="logStatus" class="input-field" aria-label="Status" @change="loadLog">
            <option value="">Any status</option>
            <option value="dead">Failed for good</option>
            <option value="failing">Retrying</option>
            <option value="delivered">Delivered</option>
          </select>
          <button class="btn btn-secondary btn-sm" type="button" @click="loadLog">Refresh</button>
        </div>
      </div>
      <div v-if="logSub && logStatus === 'dead' && deliveries.length" class="ig-bulk">
        <button class="btn btn-secondary btn-sm" type="button" @click="redeliverAll">Send all of these again</button>
      </div>
      <p v-if="logLoaded && !deliveries.length" class="ig-empty">Nothing here.</p>
      <ul v-if="deliveries.length" class="ig-list">
        <li v-for="d in deliveries" :key="d.id" class="ig-item">
          <div class="ig-main">
            <div class="ig-name ig-dname">
              <code>{{ d.event_type }}</code>
              <span class="badge" :class="statusBadge(d)">{{ statusLabel(d) }}</span>
              <time class="ig-when" :datetime="d.created_at" :title="when(d.created_at)">{{ short(d.created_at) }}</time>
            </div>
            <div class="ig-meta">
              <span v-if="!logSub">{{ d.subscription_id ? subName(d.subscription_id) : `Feature code to ${connectorName(d.connector_id)}${d.path ? ' ' + d.path : ''}` }}</span>
              <span>{{ d.attempts === 1 ? '1 try' : `${d.attempts} tries` }}</span>
              <span :class="{ 'ig-reason': d.status === 'dead' }">{{ answer(d) }}</span>
              <span v-if="d.status === 'retry' && d.next_attempt_at">Next try {{ short(d.next_attempt_at) }}</span>
            </div>
          </div>
          <div class="ig-actions">
            <button class="ig-link" type="button" :aria-expanded="openId === d.id" @click="toggle(d)">{{ openId === d.id ? 'Hide' : 'Details' }}</button>
            <button v-if="(d.status === 'dead' || d.status === 'delivered') && d.event_type !== 'account_code.check'" class="ig-link" type="button" @click="redeliver(d)">Send again</button>
          </div>
          <div v-if="openId === d.id" class="ig-detail">
            <div class="ig-meta">
              <span>Event <code>{{ d.event_id }}</code></span>
              <span v-if="d.last_attempt_at">Last try {{ when(d.last_attempt_at) }}{{ d.last_ms ? `, ${d.last_ms} ms` : '' }}</span>
              <span v-if="d.status !== 'delivered' && d.status !== 'dead'">Gives up {{ short(d.give_up_at) }}</span>
            </div>
            <template v-if="d.last_response">
              <div class="ig-details-label">Answer</div>
              <pre>{{ d.last_response }}</pre>
            </template>
            <div class="ig-details-label">Event</div>
            <pre>{{ detail ? JSON.stringify(detail, null, 2) : 'Loading…' }}</pre>
          </div>
        </li>
      </ul>
    </section>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, nextTick } from 'vue'
import { KeyRound as KeyRoundIcon, Plus as PlusIcon } from 'lucide-vue-next'
import { tenantSettingsAPI, messagingNumbersAPI } from '@/services/api'

const connectors = ref([])
const subscriptions = ref([])
const catalogue = ref([])
const familyLabels = { message: 'Texts', call: 'Live calls', cdr: 'Call records', voicemail: 'Voicemail' }
// The catalogue by family, in its order.
const families = computed(() => {
  const out = []
  for (const e of catalogue.value) {
    const key = e.family || e.type.split('.')[0]
    let fam = out.find(f => f.key === key)
    if (!fam) out.push(fam = { key, label: familyLabels[key] || key, types: [] })
    fam.types.push(e)
  }
  return out
})
// Live call events and call records can leave out calls between extensions.
const takesCalls = (f) => ['call', 'cdr'].some(k => f.families.includes(k)) || f.events.some(e => e.startsWith('call.') || e.startsWith('cdr.'))
const numbers = ref([])
const loaded = ref(false)
const loadError = ref('')
const saving = ref(false)
const secret = ref(null)
const copied = ref(false)
const tests = ref({})

const connForm = ref(null)
const connError = ref('')
const subForm = ref(null)
const subError = ref('')

const deliveries = ref([])
const logLoaded = ref(false)
const logSub = ref(0)
const logStatus = ref('')
const logEl = ref(null)
const openId = ref(null)
const detail = ref(null)

const errText = (e) => e.response?.data?.error || e.message || 'Unknown error'
const when = (t) => t ? new Date(t).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', second: '2-digit' }) : ''
const pretty = (s) => { try { return JSON.stringify(JSON.parse(s), null, 2) } catch { return s } }
const headerText = (h) => Object.entries(h || {}).map(([k, v]) => `${k}: ${v}`).join('\n')
const connectorName = (id) => connectors.value.find(c => c.id === id)?.name || 'a deleted connector'
const subName = (id) => { const s = subscriptions.value.find(x => x.id === id); return s ? (s.name || s.events.join(', ')) : 'Deleted' }
const authLabel = (c) => ({ none: 'Signature only', bearer: 'Bearer token', basic: `Signs in as ${c.auth_username}`, header: `${c.auth_header_name} header` })[c.auth_type] || c.auth_type
const usedBy = (c) => {
  const n = subscriptions.value.filter(s => s.connector_id === c.id).length
  return n === 0 ? 'No subscriptions' : n === 1 ? '1 subscription' : `${n} subscriptions`
}
const joined = (f) => {
  const base = connectors.value.find(c => c.id === f.connector_id)?.url || ''
  return f.path ? base.replace(/\/+$/, '') + '/' + f.path.replace(/^\/+/, '') : base
}

const statusLabel = (d) => ({ pending: 'Waiting', delivering: 'Sending', delivered: 'Delivered', dead: 'Failed' })[d.status] ||
  (d.attempts ? 'Retrying' : 'Waiting')
const statusBadge = (d) => ({ delivered: 'badge-good', dead: 'badge-bad', retry: d.attempts ? 'badge-warn' : 'badge-neutral' })[d.status] || 'badge-neutral'
const answer = (d) => d.status === 'delivered' ? `${d.last_http || ''}` : (d.last_error || (d.last_http ? `${d.last_http}` : '—'))
const short = (t) => t ? new Date(t).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }) : ''

const load = async () => {
  try {
    const [c, s] = await Promise.all([tenantSettingsAPI.listConnectors(), tenantSettingsAPI.listSubscriptions()])
    connectors.value = c.data || []
    subscriptions.value = s.data || []
    catalogue.value = s._meta?.events || []
  } catch (e) {
    loadError.value = `Couldn't load the integrations: ${errText(e)}`
  } finally {
    loaded.value = true
  }
}

const loadLog = async () => {
  const params = {}
  if (logSub.value) params.subscription_id = logSub.value
  if (logStatus.value) params.status = logStatus.value
  try {
    const { data } = await tenantSettingsAPI.listDeliveries(params)
    deliveries.value = data || []
  } catch (e) {
    loadError.value = `Couldn't load the delivery log: ${errText(e)}`
  } finally {
    logLoaded.value = true
  }
}

onMounted(async () => {
  await load()
  if (subscriptions.value.length) loadLog()
  try {
    const { data } = await messagingNumbersAPI.list()
    numbers.value = Array.isArray(data) ? data : []
  } catch { /* no numbers to limit to */ }
})

// ---- connectors ----
const startConnector = (c) => {
  connError.value = ''
  subForm.value = null
  connForm.value = c
    ? { id: c.id, name: c.name, url: c.url, auth_type: c.auth_type, auth_username: c.auth_username || '', auth_header_name: c.auth_header_name || '',
        auth_secret: '', has_auth_secret: c.has_auth_secret, timeout_ms: c.timeout_ms, enabled: c.enabled }
    : { id: null, name: '', url: '', auth_type: 'none', auth_username: '', auth_header_name: '', auth_secret: '', has_auth_secret: false, timeout_ms: 5000, enabled: true }
}

const saveConnector = async () => {
  const f = connForm.value
  saving.value = true
  connError.value = ''
  const body = { name: f.name, url: f.url, auth_type: f.auth_type, auth_username: f.auth_username, auth_header_name: f.auth_header_name,
    auth_secret: f.auth_secret, timeout_ms: f.timeout_ms, enabled: f.enabled }
  try {
    if (f.id) {
      await tenantSettingsAPI.updateConnector(f.id, body)
    } else {
      const { data } = await tenantSettingsAPI.createConnector(body)
      showSecret(data.connector.name, data.signing_secret, false)
    }
    connForm.value = null
    await load()
  } catch (e) {
    connError.value = errText(e)
  } finally {
    saving.value = false
  }
}

const showSecret = (name, value, rotated) => {
  secret.value = { name, value, rotated }
  copied.value = false
  nextTick(() => window.scrollTo({ top: 0, behavior: 'smooth' }))
}

const copySecret = async () => {
  try {
    await navigator.clipboard.writeText(secret.value.value)
    copied.value = true
  } catch {
    copied.value = false
  }
}

const rotate = async (c) => {
  if (!(await askFirst(`Make a new signing secret for ${c.name}? The old one keeps working for 24 hours.`, 'New secret'))) return
  try {
    const { data } = await tenantSettingsAPI.rotateConnectorSecret(c.id)
    showSecret(c.name, data.signing_secret, true)
    await load()
  } catch (e) {
    loadError.value = `Couldn't make a new secret: ${errText(e)}`
  }
}

const testConnector = async (c) => {
  tests.value = { ...tests.value, [c.id]: { busy: true } }
  try {
    const { data } = await tenantSettingsAPI.testConnector(c.id, {})
    tests.value = { ...tests.value, [c.id]: data }
  } catch (e) {
    tests.value = { ...tests.value, [c.id]: { ok: false, error: errText(e) } }
  }
}

const removeConnector = async (c) => {
  if (!(await askFirst(`Delete ${c.name}?`, 'Delete'))) return
  try {
    await tenantSettingsAPI.deleteConnector(c.id)
    await load()
  } catch (e) {
    loadError.value = errText(e)
  }
}

// ---- subscriptions ----
const copiedSub = ref(0)
const copyId = async (s) => {
  try {
    await navigator.clipboard.writeText(s.uuid)
    copiedSub.value = s.id
    setTimeout(() => { if (copiedSub.value === s.id) copiedSub.value = 0 }, 2000)
  } catch { /* the id is on screen to copy by hand */ }
}
const startSubscription = (s) => {
  subError.value = ''
  connForm.value = null
  if (s) {
    const fams = s.events.filter(e => e.endsWith('.*')).map(e => e.slice(0, -2))
    // A family with one event is shown as that event's box.
    const events = s.events.filter(e => !e.endsWith('.*'))
    for (const fam of families.value) {
      if (fam.types.length === 1 && events.includes(fam.types[0].type) && !fams.includes(fam.key)) fams.push(fam.key)
    }
    subForm.value = { id: s.id, name: s.name, pull: !!s.pull, connector_id: s.connector_id || connectors.value[0]?.id, path: s.path, families: fams,
      events: events.filter(e => !fams.includes(e.split('.')[0])), limitNumbers: !!s.numbers?.length,
      numbers: [...(s.numbers || [])], enabled: s.enabled, external_calls_only: !!s.external_calls_only }
  } else {
    subForm.value = { id: null, name: '', pull: !connectors.value.length, connector_id: connectors.value[0]?.id, path: '', families: [], events: [],
      limitNumbers: false, numbers: [], enabled: true, external_calls_only: false }
  }
}

const saveSubscription = async () => {
  const f = subForm.value
  const events = [...f.families.map(k => k + '.*'), ...f.events.filter(e => !f.families.includes(e.split('.')[0]))]
  if (!events.length) { subError.value = 'Choose at least one event'; return }
  if (f.limitNumbers && !f.numbers.length) { subError.value = 'Choose at least one number, or take all of them'; return }
  saving.value = true
  subError.value = ''
  const body = { name: f.name, pull: f.pull, ...(f.pull ? {} : { connector_id: f.connector_id, path: f.path }), events, numbers: f.limitNumbers ? f.numbers : [],
    enabled: f.enabled, external_calls_only: takesCalls(f) && f.external_calls_only }
  try {
    if (f.id) await tenantSettingsAPI.updateSubscription(f.id, body)
    else await tenantSettingsAPI.createSubscription(body)
    subForm.value = null
    await load()
    loadLog()
  } catch (e) {
    subError.value = errText(e)
  } finally {
    saving.value = false
  }
}

const removeSubscription = async (s) => {
  if (!(await askFirst(`Delete this subscription? Events waiting to go to it are dropped.`, 'Delete'))) return
  try {
    await tenantSettingsAPI.deleteSubscription(s.id)
    await load()
    loadLog()
  } catch (e) {
    loadError.value = errText(e)
  }
}

// ---- delivery log ----
const showLog = async (s) => {
  logSub.value = s.id
  logStatus.value = ''
  await loadLog()
  logEl.value?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

const toggle = async (d) => {
  if (openId.value === d.id) { openId.value = null; return }
  openId.value = d.id
  detail.value = null
  try {
    const { data } = await tenantSettingsAPI.getDelivery(d.id)
    detail.value = data.event ?? data
  } catch (e) {
    detail.value = { error: errText(e) }
  }
}

const redeliver = async (d) => {
  try {
    await tenantSettingsAPI.redeliver(d.id)
    await loadLog()
  } catch (e) {
    loadError.value = errText(e)
  }
}

const redeliverAll = async () => {
  try {
    await tenantSettingsAPI.redeliverDead(logSub.value)
    await loadLog()
  } catch (e) {
    loadError.value = errText(e)
  }
}
</script>

<style scoped>
.ig { display: flex; flex-direction: column; gap: 28px; }
.ig code, .ig pre, .mono { font-family: var(--font-mono); font-size: 12px; }
.ig-section { display: flex; flex-direction: column; gap: 12px; }
.ig-bar { display: flex; justify-content: space-between; align-items: flex-end; gap: 16px; }
.ig-title { margin: 0; font-size: 15px; font-weight: 600; }
.ig-intro { margin: 2px 0 0; font-size: 13px; color: var(--text-muted); line-height: 1.5; max-width: 70ch; }
.ig-btn-icon { width: 14px; height: 14px; }
.ig-bar--stack { flex-direction: column; align-items: stretch; gap: 10px; }

.ig-secret { border: 1px solid var(--status-good-subtle); background: var(--status-good-bg); border-radius: var(--radius-md); padding: 14px 16px; display: flex; flex-direction: column; gap: 10px; }
.ig-secret-head { display: flex; gap: 10px; align-items: flex-start; }
.ig-secret-head p { margin: 2px 0 0; font-size: 13px; color: var(--text-muted); }
.ig-secret-icon { width: 18px; height: 18px; color: var(--status-good); flex: none; margin-top: 1px; }
.ig-secret-row { display: flex; gap: 8px; align-items: center; }
.ig-secret-value { flex: 1; min-width: 0; overflow-wrap: anywhere; background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-sm); padding: 8px 10px; }
.ig-secret > .ig-link { align-self: flex-start; }

.ig-fieldset { border: none; padding: 0; margin: 0; gap: 8px; }
.ig-indent { padding-left: 26px; }
.ig-callopt { margin-top: 6px; padding-top: 10px; border-top: 1px solid var(--border-color); }
.ig-numhint { margin: 0; }
.ig-numbers { display: flex; flex-direction: column; gap: 6px; padding-left: 26px; }
.ig-type { color: var(--text-muted); font-weight: 400; margin-left: 4px; }
.ig-indent .ig-type { margin-left: 0; color: var(--text-primary); }
.ig-form-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 12px; }

.ig-empty { margin: 0; text-align: center; color: var(--text-muted); font-size: 13px; padding: 18px; border: 1px dashed var(--border-color); border-radius: var(--radius-md); }
.ig-list { list-style: none; margin: 0; padding: 0; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: var(--bg-card); }
.ig-item { display: flex; flex-wrap: wrap; gap: 0 16px; align-items: flex-start; padding: 12px 16px; }
.ig-item + .ig-item { border-top: 1px solid var(--border-color); }
.ig-main { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 3px; }
.ig-name { font-weight: 600; font-size: 14px; display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.ig-meta { display: flex; flex-wrap: wrap; gap: 4px 14px; font-size: 12px; color: var(--text-muted); }
.ig-meta code { overflow-wrap: anywhere; }
.ig-reason { color: var(--status-bad); }
.ig-actions { display: flex; gap: 12px; flex: none; flex-wrap: wrap; justify-content: flex-end; }
.ig-link { background: none; border: none; padding: 0; font-size: 13px; color: var(--primary-color); cursor: pointer; white-space: nowrap; }
.ig-link:hover { text-decoration: underline; }
.ig-link.danger { color: var(--status-bad); }

.ig-test { flex-basis: 100%; margin-top: 10px; font-size: 13px; display: flex; flex-wrap: wrap; gap: 4px 10px; align-items: baseline; padding: 8px 10px; border-radius: var(--radius-sm); background: var(--bg-hover); }
.ig-test.good strong { color: var(--status-good); }
.ig-test.bad strong { color: var(--status-bad); }
.ig-test-err { color: var(--text-muted); }
.ig-details { flex-basis: 100%; font-size: 12px; }
.ig-details summary { cursor: pointer; color: var(--primary-color); }
.ig-details-label { font-size: 11px; font-weight: 600; text-transform: uppercase; letter-spacing: .04em; color: var(--text-muted); margin: 8px 0 4px; }
.ig pre { margin: 6px 0 0; padding: 8px 10px; background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-sm); max-height: 280px; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; }

.ig-filters { display: flex; gap: 8px; align-items: center; }
.ig-filters .input-field { width: auto; min-width: 150px; }
.ig-bulk { display: flex; justify-content: flex-end; }
.ig-dname { font-weight: 500; }
.ig-dname code { font-size: 13px; }
.ig-when { font-size: 12px; font-weight: 400; color: var(--text-muted); }
.ig-detail { flex-basis: 100%; display: flex; flex-direction: column; margin-top: 10px; padding: 10px 12px; background: var(--bg-hover); border-radius: var(--radius-sm); }
@media (max-width: 720px) {
  .ig-bar, .ig-item { flex-direction: column; align-items: stretch; }
  .ig-filters { flex-wrap: wrap; }
  .ig-secret-row { flex-direction: column; align-items: stretch; }
}
</style>
