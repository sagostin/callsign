<template>
  <div class="page-content wizard-page">
    <div class="view-header">
      <div class="view-header-content">
        <button class="back-link" @click="$router.push('/system/tenants')">← Back to tenants</button>
        <h1 class="view-header-title">New tenant</h1>
        <p class="view-header-subtitle">Set up a working tenant in one go. Nothing is created until you confirm on the last step.</p>
      </div>
    </div>

    <!-- Created -->
    <div v-if="created" class="card wizard-card done-card">
      <CheckCircleIcon class="done-icon" />
      <h2>{{ created.tenant.name }} is ready</h2>
      <p>
        {{ count(created.extensions, 'extension') }}, {{ count(created.mailboxes, 'mailbox', 'mailboxes') }}
        and {{ count(created.numbers, 'number') }} were created.
        The tenant's dashboard has a checklist of what's left to set up.
      </p>
      <p v-if="servers.length">It lives on {{ created.tenant.server }}: point <span class="mono">{{ created.tenant.domain }}</span> there.</p>
      <div class="done-actions">
        <button class="btn btn-primary" @click="$router.push(`/t/${created.tenant.id}/admin`)">Open the tenant's dashboard</button>
        <button class="btn btn-secondary" @click="$router.push(`/system/tenants/${created.tenant.id}`)">Tenant settings</button>
      </div>
    </div>

    <div v-else class="wizard">
      <ol class="wizard-steps" aria-label="Steps">
        <li v-for="(s, i) in steps" :key="s.id"
            :class="{ active: i === step, complete: i < step, invalid: i < step && stepErrors(i).length }">
          <button type="button" :disabled="i > furthest" :aria-current="i === step ? 'step' : undefined" @click="goTo(i)">
            <span class="step-num">{{ i + 1 }}</span>
            <span class="step-label">{{ s.label }}</span>
          </button>
        </li>
      </ol>

      <form class="card wizard-card" @submit.prevent="next" novalidate>
        <h2 class="step-title">{{ steps[step].title }}</h2>
        <p class="step-help">{{ steps[step].help }}</p>

        <!-- Basics -->
        <div v-if="steps[step].id === 'basics'" class="fields">
          <div class="form-group">
            <label class="form-label" for="ws-name">Name</label>
            <input id="ws-name" v-model="spec.name" class="input" placeholder="Acme Dental" autocomplete="off" @input="suggestDomain">
            <span v-if="err('name')" class="form-error">{{ err('name') }}</span>
          </div>
          <div class="form-group">
            <label class="form-label" for="ws-domain">SIP domain</label>
            <input id="ws-domain" v-model="spec.domain" class="input mono" placeholder="acme.pbx.example.com" autocomplete="off" @input="domainEdited = true">
            <span class="form-hint">Phones sign in as extension@domain. It can't be changed later without re-provisioning every phone.</span>
            <span v-if="err('domain')" class="form-error">{{ err('domain') }}</span>
          </div>
          <div class="form-group">
            <label class="form-label" for="ws-country">Country</label>
            <select id="ws-country" v-model="spec.country" class="select" @change="followCountry">
              <option v-for="c in countries" :key="c.code" :value="c.code">{{ c.name }} (+{{ c.calling_code }})</option>
            </select>
            <span class="form-hint">How its people dial, what callers hear while a phone rings, and how phones show the date.</span>
            <span v-if="err('country')" class="form-error">{{ err('country') }}</span>
          </div>
          <div class="form-group">
            <label class="form-label" for="ws-tz">Time zone</label>
            <select id="ws-tz" v-model="spec.timezone" class="select">
              <optgroup v-if="zonesThere.length" :label="country.name">
                <option v-for="tz in zonesThere" :key="tz" :value="tz">{{ tz.replace(/_/g, ' ') }}</option>
              </optgroup>
              <optgroup label="Others">
                <option v-for="tz in otherZones" :key="tz" :value="tz">{{ tz.replace(/_/g, ' ') }}</option>
              </optgroup>
            </select>
            <span class="form-hint">Business hours, call logs and voicemail times use this.</span>
            <span v-if="err('timezone')" class="form-error">{{ err('timezone') }}</span>
          </div>
          <div class="form-group">
            <label class="form-label" for="ws-desc">Description <span class="optional">optional</span></label>
            <input id="ws-desc" v-model="spec.description" class="input">
          </div>
          <div v-if="servers.length" class="form-group">
            <label class="form-label" for="ws-server">Server</label>
            <select id="ws-server" v-model="server" class="select">
              <option value="">The one with the fewest extensions</option>
              <option v-for="s in servers" :key="s.name" :value="s.name" :disabled="s.state !== 'working'">{{ s.name }}{{ s.state === 'working' ? '' : ' (not running)' }}</option>
            </select>
            <span class="form-hint">Its phones, calls and files are all there. The SIP domain has to point at it.</span>
          </div>
        </div>

        <!-- Plan and modules -->
        <div v-else-if="steps[step].id === 'plan'" class="fields">
          <div class="form-group">
            <label class="form-label" for="ws-plan">Plan</label>
            <select id="ws-plan" v-model="spec.profile_id" class="select" @change="check">
              <option :value="null">No plan (no limits, every module on)</option>
              <option v-for="p in profiles" :key="p.id" :value="p.id">{{ p.name }}</option>
            </select>
            <span v-if="err('profile_id')" class="form-error">{{ err('profile_id') }}</span>
          </div>
          <fieldset class="module-list">
            <legend class="form-label">Modules</legend>
            <p class="form-hint">Each module follows the plan unless you turn it on or off for this tenant.</p>
            <div v-for="m in plan?.modules || []" :key="m.key" class="module-row">
              <div class="module-info">
                <span class="module-name">{{ m.label }}</span>
                <span class="module-desc">{{ m.description }}</span>
              </div>
              <select class="select module-select" :aria-label="m.label"
                      :value="moduleChoice(m.key)" @change="setModule(m.key, $event.target.value)">
                <option value="">Plan default ({{ planDefault(m) ? 'on' : 'off' }})</option>
                <option value="on" :disabled="!m.allowed_by_plan && !planDefault(m)">On{{ !m.allowed_by_plan ? ' (not in plan)' : '' }}</option>
                <option value="off">Off</option>
              </select>
            </div>
            <span v-if="err('modules')" class="form-error">{{ err('modules') }}</span>
          </fieldset>
        </div>

        <!-- Extensions -->
        <div v-else-if="steps[step].id === 'extensions'" class="fields">
          <div class="field-row">
            <div class="form-group">
              <label class="form-label" for="ws-count">How many</label>
              <input id="ws-count" v-model.number="spec.extensions.count" type="number" min="0" max="500" class="input narrow">
              <span v-if="err('extensions.count')" class="form-error">{{ err('extensions.count') }}</span>
            </div>
            <div class="form-group">
              <label class="form-label" for="ws-start">Starting at</label>
              <input id="ws-start" v-model="spec.extensions.start" inputmode="numeric" class="input narrow mono" :disabled="!spec.extensions.count">
              <span v-if="err('extensions.start')" class="form-error">{{ err('extensions.start') }}</span>
            </div>
          </div>
          <p v-if="spec.extensions.count > 0 && rangeText" class="range-preview">{{ rangeText }}</p>
          <label class="check-row">
            <input v-model="spec.extensions.voicemail" type="checkbox" :disabled="!voicemailOn">
            <span>Give each extension a voicemail box</span>
          </label>
          <span v-if="!voicemailOn" class="form-hint">Voicemail is off for this tenant.</span>
          <span v-if="err('extensions.voicemail')" class="form-error">{{ err('extensions.voicemail') }}</span>
          <p class="form-hint">Each extension gets a random SIP password. Names and users can be added afterwards on the Extensions page.</p>
        </div>

        <!-- Starter setup and numbers -->
        <div v-else-if="steps[step].id === 'calls'" class="fields">
          <fieldset class="template-choice">
            <legend class="form-label">Incoming calls</legend>
            <label v-for="t in templates" :key="t.id" class="template-option" :class="{ selected: spec.template === t.id }">
              <input v-model="spec.template" type="radio" name="template" :value="t.id" @change="check">
              <span class="template-text">
                <span class="template-name">{{ t.name }}</span>
                <span class="template-desc">{{ t.desc }}</span>
              </span>
            </label>
            <span v-if="err('template')" class="form-error">{{ err('template') }}</span>
          </fieldset>
          <div class="form-group">
            <label class="form-label" for="ws-numbers">Phone numbers <span class="optional">optional</span></label>
            <textarea id="ws-numbers" v-model="numbersText" class="textarea mono" rows="3" :placeholder="country?.example"></textarea>
            <span class="form-hint">One per line. Numbers your carrier already sends to this system; they'll ring {{ spec.template === 'small_office' ? 'the business-hours rule' : 'the first extension' }}.</span>
            <span v-if="err('numbers')" class="form-error">{{ errs('numbers').join(' · ') }}</span>
          </div>
        </div>

        <!-- Admin -->
        <div v-else-if="steps[step].id === 'admin'" class="fields">
          <label class="check-row">
            <input v-model="withAdmin" type="checkbox">
            <span>Create a sign-in for the tenant's administrator</span>
          </label>
          <template v-if="withAdmin">
            <div class="form-group">
              <label class="form-label" for="ws-user">Username</label>
              <input id="ws-user" v-model="admin.username" class="input" autocomplete="off">
              <span v-if="err('admin.username')" class="form-error">{{ err('admin.username') }}</span>
            </div>
            <div class="form-group">
              <label class="form-label" for="ws-email">Email</label>
              <input id="ws-email" v-model="admin.email" type="email" class="input" autocomplete="off">
              <span v-if="err('admin.email')" class="form-error">{{ err('admin.email') }}</span>
            </div>
            <div class="form-group">
              <label class="form-label" for="ws-pass">Password</label>
              <div class="pass-row">
                <input id="ws-pass" v-model="admin.password" :type="showPass ? 'text' : 'password'" class="input mono" autocomplete="new-password">
                <button type="button" class="btn btn-secondary btn-sm" @click="showPass = !showPass">{{ showPass ? 'Hide' : 'Show' }}</button>
                <button type="button" class="btn btn-secondary btn-sm" @click="generatePassword">Generate</button>
              </div>
              <span class="form-hint">At least 8 characters. Share it with them yourself; no email is sent.</span>
              <span v-if="err('admin.password')" class="form-error">{{ err('admin.password') }}</span>
            </div>
          </template>
        </div>

        <!-- Review -->
        <div v-else-if="steps[step].id === 'review'" class="review">
          <div v-if="allErrors.length" class="review-errors" role="alert">
            <strong>Fix these first:</strong>
            <ul>
              <li v-for="(e, i) in allErrors" :key="i">
                <button type="button" class="link-btn" @click="goTo(stepOf(e.field))">{{ steps[stepOf(e.field)].label }}</button>: {{ e.message }}
              </li>
            </ul>
          </div>
          <dl v-if="plan" class="review-list">
            <dt>Tenant</dt><dd>{{ plan.name }} <span class="mono muted">{{ plan.domain }}</span></dd>
            <dt>Country</dt><dd>{{ plan.country }}</dd>
            <dt>Time zone</dt><dd>{{ plan.timezone }}</dd>
            <dt>Plan</dt><dd>{{ plan.plan_name || 'None' }}</dd>
            <dt>Modules</dt>
            <dd>
              <span v-for="m in plan.modules" :key="m.key" class="module-chip" :class="{ off: !m.enabled }">{{ m.label }}</span>
            </dd>
            <dt>Extensions</dt>
            <dd>
              <template v-if="plan.extensions?.length">
                {{ rangeOf(plan.extensions) }}<span v-if="plan.mailboxes">, each with a mailbox</span>
              </template>
              <template v-else>None</template>
            </dd>
            <template v-if="plan.ring_group">
              <dt>Reception</dt><dd>Ring group {{ plan.ring_group }} rings every extension at once</dd>
              <dt>Business hours</dt><dd>{{ plan.business_hours }} (rule {{ plan.hours_number }})</dd>
              <dt>After hours</dt><dd>{{ plan.general_mailbox ? `General mailbox ${plan.general_mailbox}` : 'Hang up' }}</dd>
            </template>
            <dt>Phone numbers</dt>
            <dd>
              <template v-if="plan.numbers?.length">
                <span class="mono">{{ plan.numbers.join(', ') }}</span>
                <div class="muted">Ring: {{ plan.main_destination }}</div>
              </template>
              <template v-else>None yet</template>
            </dd>
            <dt>Administrator</dt><dd>{{ plan.admin_username || 'None' }}</dd>
            <dt>Also</dt><dd class="muted">Feature codes, 10 park slots and the standard dial plan</dd>
          </dl>
        </div>

        <div class="wizard-actions">
          <button v-if="step > 0" type="button" class="btn btn-secondary" @click="goTo(step - 1)">Back</button>
          <span class="spacer"></span>
          <span v-if="checking" class="checking" aria-live="polite">Checking…</span>
          <button v-if="steps[step].id !== 'review'" type="submit" class="btn btn-primary" :disabled="checking">Next</button>
          <button v-else type="button" class="btn btn-primary" :disabled="creating || checking || allErrors.length > 0" @click="create">
            {{ creating ? 'Creating…' : 'Create tenant' }}
          </button>
        </div>
      </form>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted, inject } from 'vue'
import { CheckCircle as CheckCircleIcon } from 'lucide-vue-next'
import { systemAPI } from '@/services/api'
import { useAuth } from '@/services/auth'
import { useServers } from '@/composables/useServers'

const toast = inject('toast', null)

const steps = [
  { id: 'basics', label: 'Basics', title: 'Name and domain', help: 'Who this tenant is and where its phones sign in.', fields: ['name', 'domain', 'country', 'timezone'] },
  { id: 'plan', label: 'Plan', title: 'Plan and modules', help: 'The plan sets limits and which modules the tenant can use.', fields: ['profile_id', 'modules'] },
  { id: 'extensions', label: 'Extensions', title: 'Extensions', help: 'Create a block of extensions now, or skip and add them later.', fields: ['extensions.'] },
  { id: 'calls', label: 'Calls', title: 'Incoming calls', help: 'Where outside calls go. Everything here can be changed afterwards.', fields: ['template', 'numbers'] },
  { id: 'admin', label: 'Admin', title: 'Tenant administrator', help: 'Optional: someone at the tenant who manages it themselves.', fields: ['admin.'] },
  { id: 'review', label: 'Review', title: 'Review', help: 'This is everything that will be created.', fields: [] }
]

const templates = [
  { id: 'small_office', name: 'Small office', desc: 'A reception ring group of every extension during business hours (Mon–Fri 9–5), a general mailbox after hours.' },
  { id: 'blank', name: 'Ring the first extension', desc: 'No ring group or schedule; numbers ring the first extension. Build the call flow yourself.' }
]

const browserTz = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const timezones = (() => {
  let list = []
  try { list = Intl.supportedValuesOf('timeZone') } catch { /* older browsers */ }
  if (!list.length) list = ['UTC']
  if (!list.includes('UTC')) list = ['UTC', ...list]
  if (!list.includes(browserTz)) list = [browserTz, ...list]
  return list
})()

const spec = reactive({
  name: '', domain: '', description: '', country: '', timezone: browserTz, profile_id: null,
  modules: {},
  extensions: { start: '101', count: 5, voicemail: true },
  template: 'small_office'
})
const numbersText = ref('')
const { servers, loadServers } = useServers()
const server = ref('') // where it will live, when several share the load

// The country comes first: the time zone follows it.
const countries = ref([])
const country = computed(() => countries.value.find((c) => c.code === spec.country))
const zonesThere = computed(() => country.value?.time_zones || [])
const otherZones = computed(() => timezones.filter((z) => !zonesThere.value.includes(z)))
const followCountry = () => {
  if (zonesThere.value.includes(spec.timezone)) return
  spec.timezone = zonesThere.value.includes(browserTz) ? browserTz : zonesThere.value[0] || spec.timezone
}
const withAdmin = ref(false)
const admin = reactive({ username: '', email: '', password: '' })
const showPass = ref(false)
const domainEdited = ref(false)

const step = ref(0)
const furthest = ref(0)
const plan = ref(null)
const errors = ref([])
const checking = ref(false)
const creating = ref(false)
const created = ref(null)
const profiles = ref([])

const count = (n, one, many) => `${n} ${n === 1 ? one : (many || one + 's')}`

const payload = () => ({
  ...spec,
  numbers: numbersText.value.split(/[\n,]+/).map(s => s.trim()).filter(Boolean),
  admin: withAdmin.value ? { ...admin } : null
})

const stepOf = (field) => {
  const i = steps.findIndex(s => s.fields.some(f => f.endsWith('.') ? field.startsWith(f) : field === f))
  return i < 0 ? 0 : i
}
const stepErrors = (i) => errors.value.filter(e => stepOf(e.field) === i)
const errs = (field) => errors.value.filter(e => e.field === field).map(e => e.message)
const err = (field) => errs(field)[0] || ''
const allErrors = computed(() => errors.value)

// Ask the server to check the whole spec and return the plan.
const check = async () => {
  checking.value = true
  try {
    const res = await systemAPI.setupTenant(payload(), true, server.value)
    plan.value = res.data?.plan || res.data
    errors.value = []
  } catch (e) {
    // api.js rejects with { status, message, data }
    const body = e.data || e.response?.data
    if (body?.code === 'setup_invalid') {
      errors.value = body.errors || []
      plan.value = body.plan || plan.value
    } else {
      toast?.error(e.message || 'Couldn\'t check the setup')
      throw e
    }
  } finally {
    checking.value = false
  }
}

const goTo = (i) => {
  if (i <= furthest.value) step.value = i
}

const next = async () => {
  try { await check() } catch { return }
  if (stepErrors(step.value).length) return
  step.value++
  furthest.value = Math.max(furthest.value, step.value)
}

const create = async () => {
  creating.value = true
  try {
    const res = await systemAPI.setupTenant(payload(), false, server.value)
    created.value = res.data?.result
    // The tenant picker caches the list; add the new tenant to it.
    useAuth().fetchAvailableTenants()
    toast?.success(`${created.value.tenant.name} created`)
  } catch (e) {
    // api.js rejects with { status, message, data }
    const body = e.data || e.response?.data
    if (body?.code === 'setup_invalid') {
      errors.value = body.errors || []
    } else {
      toast?.error(e.message || 'Couldn\'t create the tenant')
    }
  } finally {
    creating.value = false
  }
}

// The domain follows the name until it's edited by hand.
const suggestDomain = () => {
  if (domainEdited.value) return
  const slug = spec.name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')
  const base = location.hostname && !/^[\d.]+$/.test(location.hostname) && location.hostname !== 'localhost' ? location.hostname : 'pbx.local'
  spec.domain = slug ? `${slug}.${base}` : ''
}

const planDefault = (m) => m.plan_value ?? m.default
const moduleChoice = (key) => spec.modules[key] === true ? 'on' : spec.modules[key] === false ? 'off' : ''
const setModule = (key, v) => {
  if (v === '') delete spec.modules[key]
  else spec.modules[key] = v === 'on'
  check().catch(() => {})
}
const voicemailOn = computed(() => {
  const m = plan.value?.modules?.find(x => x.key === 'voicemail')
  return m ? m.enabled : true
})

const rangeOf = (list) => list.length === 1 ? list[0] : `${list[0]}–${list[list.length - 1]} (${list.length})`
const rangeText = computed(() => {
  const start = parseInt(spec.extensions.start, 10)
  const n = spec.extensions.count
  if (!n || isNaN(start)) return ''
  return n === 1 ? `Extension ${start}` : `Extensions ${start} to ${start + n - 1}`
})

const generatePassword = () => {
  const chars = 'abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789'
  const buf = new Uint32Array(16)
  crypto.getRandomValues(buf)
  admin.password = Array.from(buf, v => chars[v % chars.length]).join('')
  showPass.value = true
}

onMounted(async () => {
  loadServers()
  systemAPI.listOutboundRoutes().then((r) => {
    countries.value = r._meta?.countries || []
    spec.country ||= r._meta?.country || ''
    followCountry()
  }).catch(() => { /* the server uses its own */ })
  try {
    const res = await systemAPI.listProfiles()
    const d = res.data
    profiles.value = Array.isArray(d) ? d : (d?.data || d?.profiles || [])
  } catch { /* plan list is optional */ }
})
</script>

<style scoped>
.wizard-page { max-width: 880px; }
.back-link {
  background: none; border: none; padding: 0; margin-bottom: var(--spacing-2);
  color: var(--text-muted); font-size: var(--text-sm); cursor: pointer;
}
.back-link:hover { color: var(--text-primary); }

.wizard-steps {
  display: flex; gap: var(--spacing-1); list-style: none; padding: 0; margin: 0 0 var(--spacing-4);
  overflow-x: auto;
}
.wizard-steps li { flex: 1 1 auto; min-width: 0; }
.wizard-steps button {
  width: 100%; display: flex; align-items: center; gap: var(--spacing-2);
  padding: var(--spacing-2) var(--spacing-3); border: none; background: none;
  border-bottom: 2px solid var(--border-color); color: var(--text-muted);
  font-size: var(--text-sm); cursor: pointer; text-align: left;
}
.wizard-steps button:disabled { cursor: default; opacity: 0.6; }
.wizard-steps li.complete button { color: var(--text-secondary); border-bottom-color: var(--primary-color); }
.wizard-steps li.active button { color: var(--text-primary); font-weight: var(--font-semibold); border-bottom-color: var(--primary-color); }
.wizard-steps li.invalid button { border-bottom-color: var(--status-bad); }
.step-num {
  flex: none; width: 22px; height: 22px; border-radius: 50%; display: grid; place-items: center;
  font-size: var(--text-xs); background: var(--bg-hover); border: 1px solid var(--border-color);
}
.wizard-steps li.active .step-num, .wizard-steps li.complete .step-num {
  background: var(--primary-color); border-color: var(--primary-color); color: white;
}
.step-label { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }

.wizard-card { padding: var(--spacing-6); }
.step-title { margin: 0 0 var(--spacing-1); font-size: var(--text-lg); }
.step-help { margin: 0 0 var(--spacing-5); color: var(--text-muted); font-size: var(--text-sm); }
.fields { display: flex; flex-direction: column; gap: var(--spacing-4); max-width: 560px; }
.field-row { display: flex; gap: var(--spacing-4); flex-wrap: wrap; }
.narrow { width: 120px; }
.mono { font-family: var(--font-mono, monospace); }
.muted { color: var(--text-muted); }
.optional { font-weight: normal; color: var(--text-muted); font-size: var(--text-xs); margin-left: var(--spacing-1); }
.range-preview { margin: 0; font-size: var(--text-sm); color: var(--text-secondary); }
.check-row { display: flex; align-items: center; gap: var(--spacing-2); font-size: var(--text-sm); cursor: pointer; }
.pass-row { display: flex; gap: var(--spacing-2); }

.module-list, .template-choice { border: none; padding: 0; margin: 0; display: flex; flex-direction: column; gap: var(--spacing-2); }
.module-list .form-hint { margin: 0 0 var(--spacing-1); }
.module-row {
  display: flex; align-items: center; gap: var(--spacing-3); justify-content: space-between;
  padding: var(--spacing-2) 0; border-bottom: 1px solid var(--border-color);
}
.module-info { display: flex; flex-direction: column; min-width: 0; }
.module-name { font-size: var(--text-sm); font-weight: var(--font-medium); }
.module-desc { font-size: var(--text-xs); color: var(--text-muted); }
.module-select { width: 190px; flex: none; }

.template-option {
  display: flex; gap: var(--spacing-3); align-items: flex-start; cursor: pointer;
  padding: var(--spacing-3); border: 1px solid var(--border-color); border-radius: var(--radius-md);
}
.template-option.selected { border-color: var(--primary-color); background: var(--primary-light); }
.template-option input { margin-top: 3px; }
.template-text { display: flex; flex-direction: column; gap: 2px; }
.template-name { font-weight: var(--font-medium); font-size: var(--text-sm); }
.template-desc { font-size: var(--text-xs); color: var(--text-muted); }

.review-errors {
  border: 1px solid var(--status-bad); border-radius: var(--radius-md); padding: var(--spacing-3) var(--spacing-4);
  margin-bottom: var(--spacing-4); font-size: var(--text-sm);
}
.review-errors ul { margin: var(--spacing-2) 0 0; padding-left: var(--spacing-5); }
.link-btn { background: none; border: none; padding: 0; color: var(--primary-color); text-decoration: underline; cursor: pointer; font: inherit; }
.review-list { display: grid; grid-template-columns: 140px 1fr; gap: var(--spacing-2) var(--spacing-4); margin: 0; font-size: var(--text-sm); }
.review-list dt { color: var(--text-muted); }
.review-list dd { margin: 0; }
.module-chip {
  display: inline-block; margin: 0 var(--spacing-1) var(--spacing-1) 0; padding: 1px var(--spacing-2);
  border-radius: var(--radius-full); background: var(--bg-hover); font-size: var(--text-xs);
}
.module-chip.off { text-decoration: line-through; color: var(--text-muted); }

.wizard-actions { display: flex; align-items: center; gap: var(--spacing-3); margin-top: var(--spacing-6); padding-top: var(--spacing-4); border-top: 1px solid var(--border-color); }
.spacer { flex: 1; }
.checking { font-size: var(--text-xs); color: var(--text-muted); }

.done-card { text-align: center; padding: var(--spacing-8) var(--spacing-6); }
.done-icon { width: 40px; height: 40px; color: var(--status-good); }
.done-card h2 { margin: var(--spacing-3) 0 var(--spacing-2); }
.done-card p { color: var(--text-secondary); max-width: 520px; margin: 0 auto; }
.done-actions { display: flex; gap: var(--spacing-3); justify-content: center; margin-top: var(--spacing-5); flex-wrap: wrap; }

@media (max-width: 640px) {
  .step-label { display: none; }
  .wizard-steps li.active .step-label { display: inline; }
  .review-list { grid-template-columns: 1fr; }
  .review-list dd { margin-bottom: var(--spacing-2); }
  .module-row { flex-direction: column; align-items: stretch; }
  .module-select { width: 100%; }
}
</style>
