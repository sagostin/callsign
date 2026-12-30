<template>
  <FormPage
    :title="isNew ? 'New Feature Code' : 'Edit Feature Code'"
    subtitle="Something people dial, or press during a call, to use a feature."
    back-to="/admin/feature-codes" back-label="Feature Codes"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Create Code' : 'Save Changes'" @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="fc-name" name="name" required :error="errors.name">
        <input id="fc-name" v-model="form.name" class="input-field" placeholder="Check voicemail">
      </FormField>
      <FormField label="Description" for="fc-description" optional>
        <input id="fc-description" v-model="form.description" class="input-field">
      </FormField>
      <FormField label="Code" for="fc-code" name="code" required :error="errors.code"
        :hint="pressedDuringCall ? 'Pressed on the keypad during a call: * or #, then up to 7 more keys.' : 'Starts with * or #, like *98.'">
        <input id="fc-code" v-model="form.code" class="input-field mono" placeholder="*98">
      </FormField>
      <FormField v-if="!pressedDuringCall || form.code_regex" label="Pattern" for="fc-pattern" name="code_regex" optional :error="errors.code_regex"
        hint="A regular expression, for a code with digits after it.">
        <input id="fc-pattern" v-model="form.code_regex" class="input-field mono" spellcheck="false" placeholder="^\*72(\d+)$">
      </FormField>
      <p v-if="numberClash" class="note" role="alert">{{ numberClash }}</p>
      <label class="form-check">
        <input v-model="form.enabled" type="checkbox">
        <span class="form-check-text"><span class="form-check-title">Enabled</span></span>
      </label>
    </FormSection>

    <FormSection title="What it does">
      <FormField label="Feature" for="fc-kind" full :hint="selectedFunction?.description">
        <select id="fc-kind" :value="selectedKind" class="input-field" @change="selectKind($event.target.value)">
          <optgroup v-if="functions.length" label="Features">
            <option v-for="fn in offeredFunctions" :key="fn.key" :value="'fn:' + fn.key">{{ fn.label }}</option>
          </optgroup>
          <optgroup v-if="legacyActionTypes.length" label="Other actions">
            <option v-for="a in legacyActionTypes" :key="a.value" :value="'action:' + a.value">{{ a.label }}</option>
          </optgroup>
        </select>
      </FormField>
      <p v-if="selectedModuleOff" class="note">
        {{ selectedModuleOff }} is turned off for this tenant (Tenant Settings → Modules), so this code won't run until it's turned back on.
      </p>

      <template v-if="selectedFunction">
        <template v-for="p in visibleParams" :key="p.key">
          <fieldset v-if="p.type === 'enum'" class="choices">
            <legend class="ff-label">{{ p.label }}</legend>
            <label v-for="opt in p.options" :key="opt.value" class="form-check">
              <input v-model="form.params[p.key]" type="radio" :name="'p-' + p.key" :value="opt.value">
              <span class="form-check-text">
                <span class="form-check-title">{{ opt.label }}</span>
                <span v-if="opt.help" class="form-check-desc">{{ opt.help }}</span>
              </span>
            </label>
            <p v-if="p.help" class="ff-hint">{{ p.help }}</p>
          </fieldset>
          <div v-else-if="p.type === 'collect'" class="ff ff--full" role="group" :aria-label="p.label">
            <span class="ff-label">{{ p.label }}</span>
            <CollectFields v-model="form.params[p.key]" />
            <p v-if="p.help" class="ff-hint">{{ p.help }}</p>
          </div>
          <FormField v-else :label="p.label" :for="'p-' + p.key" :full="p.type !== 'digits'" :hint="paramHint(p)">
            <select v-if="p.type === 'connector'" :id="'p-' + p.key" v-model="form.params[p.key]" class="input-field">
              <option value="" disabled>Choose a connector</option>
              <option v-if="!hasFullAccess() && form.params[p.key]" :value="form.params[p.key]">The one chosen already</option>
              <option v-for="c in connectors" :key="c.id" :value="String(c.id)">{{ c.name }}{{ c.enabled ? '' : ' (off)' }} · {{ connectorHost(c) }}</option>
            </select>
            <select v-else-if="p.type === 'own_number'" :id="'p-' + p.key" v-model="form.params[p.key]" class="input-field">
              <option value="" disabled>Choose a number</option>
              <option v-if="form.params[p.key] && numbersLoaded && !numbers.some((n) => n.destination_number === form.params[p.key])" :value="form.params[p.key]">{{ formatPhoneNumber(form.params[p.key]) }} (no longer yours)</option>
              <option v-for="n in numbers" :key="n.id" :value="n.destination_number">{{ formatPhoneNumber(n.destination_number) }}{{ n.description ? ` · ${n.description}` : '' }}</option>
            </select>
            <textarea v-else-if="p.key === 'commands'" :id="'p-' + p.key" v-model="form.params[p.key]" class="input-field mono" rows="4"
              placeholder="answer&#10;playback ivr/ivr-welcome.wav&#10;transfer 1001 XML ${domain_name}" />
            <input v-else :id="'p-' + p.key" v-model="form.params[p.key]" class="input-field"
              :class="{ mono: p.type !== 'text' || ['path', 'request_key'].includes(p.key) }"
              :inputmode="p.type === 'text' ? undefined : p.type === 'digits' ? 'numeric' : 'tel'"
              :placeholder="p.type === 'text' ? textPlaceholders[p.key] || p.default || '' : ''">
          </FormField>
        </template>
        <div v-if="needsCapture" class="note">
          {{ needsCapture }} is read from the digits dialled after the code, so the pattern needs a group, like
          <code>{{ capturePatternExample }}</code>.
          <button v-if="form.code && !form.code_regex" type="button" class="btn btn-secondary" @click="form.code_regex = capturePatternExample">Use this pattern</button>
        </div>
      </template>

      <template v-else>
        <FormField v-if="showActionData" label="Data" for="fc-data" full :hint="ACTION_DATA[form.action]?.hint">
          <input id="fc-data" v-model="form.action_data" class="input-field mono" :placeholder="ACTION_DATA[form.action]?.example">
        </FormField>
        <template v-if="form.action === 'webhook'">
          <FormField label="Address" for="fc-url">
            <input id="fc-url" v-model="form.webhook_url" type="url" class="input-field" placeholder="https://example.com/hook">
          </FormField>
          <FormField label="Method" for="fc-method">
            <select id="fc-method" :value="form.webhook_method || 'POST'" class="input-field" @change="form.webhook_method = $event.target.value"><option>POST</option><option>GET</option></select>
          </FormField>
        </template>
        <FormField v-if="parkTimeoutShown" label="Parking lot" for="fc-lot">
          <input id="fc-lot" v-model="form.park_lot_name" class="input-field" placeholder="default">
        </FormField>
        <label v-if="form.action === 'park'" class="form-check">
          <input v-model="form.park_announce" type="checkbox">
          <span class="form-check-text"><span class="form-check-title">Say the slot number</span></span>
        </label>
      </template>

      <FormField v-if="parkTimeoutShown" label="Send back after (seconds)" for="fc-return" name="park_timeout" :error="errors.park_timeout"
        hint="A call nobody picks up rings whoever parked it. Empty follows Tenant Settings.">
        <input id="fc-return" type="number" min="0" max="3600" class="input-field" :value="form.park_timeout || ''" placeholder="Tenant's setting" @input="form.park_timeout = Number($event.target.value) || 0">
      </FormField>
      <FormField label="Order" for="fc-order" name="order" :error="errors.order" hint="When two patterns match, the lower number is tried first.">
        <input id="fc-order" v-model.number="form.order" type="number" min="1" class="input-field">
      </FormField>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { hasFullAccess } from '@/services/access'
import { ref, computed, watch, onMounted, onBeforeUnmount, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { featureCodesAPI, dialCodesAPI, tenantSettingsAPI, numbersAPI } from '@/services/api'
import { useModules } from '@/services/modules'
import { formatPhoneNumber } from '@/utils/formatters'
import CollectFields from '@/components/featurecodes/CollectFields.vue'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'
import { actionTypes, paramVisible } from './featureCodeText'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const { isModuleEnabled, loadModules, moduleState } = useModules()
const isNew = computed(() => !route.params.id)

const loading = ref(true)
const saving = ref(false)
const saveError = ref('')
const functions = ref([]) // typed features with their options (GET /feature-codes/functions)
const form = ref({
  code: '', code_regex: '', name: '', description: '',
  action: 'voicemail', function: 'voicemail.check', params: {},
  action_data: '', order: 100, enabled: true,
  park_lot_name: 'default', park_timeout: 0, park_announce: true,
  webhook_url: '', webhook_method: 'POST',
})

const { dirty, markClean } = useUnsavedChanges(form)
const { errors, count: errorCount, validate } = useFormErrors(() => {
  const f = form.value
  const order = Number(f.order)
  return {
    name: f.name.trim() ? '' : 'Enter a name.',
    code: !f.code.trim() ? 'Enter the code people dial.'
      : f.code_regex || /^[*#].+/.test(f.code.trim()) ? '' : 'Start with * or #, then at least one more key.',
    order: Number.isInteger(order) && order >= 1 ? '' : 'Enter a whole number from 1.',
    park_timeout: f.park_timeout >= 0 && f.park_timeout <= 3600 ? '' : 'At most 3600 seconds.',
  }
})

// Says while typing when the code would take a number something else in the
// tenant already answers. Saving is refused too.
const numberClash = ref('')
let clashTimer = null
watch(() => [loading.value, form.value.code, form.value.code_regex], ([busy, code, regex]) => {
  clearTimeout(clashTimer)
  numberClash.value = ''
  if (busy || !code) return
  clashTimer = setTimeout(async () => {
    try {
      const params = { number: code, exclude_kind: 'feature_code' }
      if (regex) params.regex = regex
      if (!isNew.value) params.exclude_id = route.params.id
      const res = await dialCodesAPI.check(params)
      numberClash.value = res.data?.conflicts?.[0]?.reason || ''
    } catch { /* a bad pattern is reported on save */ }
  }, 400)
})
onBeforeUnmount(() => clearTimeout(clashTimer))

const functionByKey = (key) => functions.value.find((f) => f.key === key)
// Actions that a typed function now covers aren't offered as raw actions,
// except the one an untyped code being edited still has.
const legacyActionTypes = computed(() => {
  const covered = new Set(functions.value.map(f => f.action))
  return actionTypes.filter(a => !covered.has(a.value) || (!form.value.function && a.value === form.value.action))
})

const parkTimeoutShown = computed(() => form.value.function
  ? ['park.auto', 'park.slot'].includes(form.value.function)
  : ['park', 'park_slot'].includes(form.value.action))

// The old webhook function is kept for codes that use it, not offered for
// new ones: they send a request to a connector.
const offeredFunctions = computed(() =>
  functions.value.filter(f => f.key !== 'webhook.call' || form.value?.function === 'webhook.call'))
const selectedFunction = computed(() => form.value.function ? functionByKey(form.value.function) : null)
// These codes ask for a number after the code, so a pattern isn't allowed.
const pressedDuringCall = computed(() => ['transfer.blind', 'transfer.attended', 'recording.call'].includes(form.value.function))
const selectedKind = computed(() => form.value.function ? 'fn:' + form.value.function : 'action:' + form.value.action)

const moduleLabel = (key) => moduleState.modules.find(m => m.key === key)?.label || key
const selectedModuleOff = computed(() => {
  const fn = selectedFunction.value
  return fn && !isModuleEnabled(fn.module) ? moduleLabel(fn.module) : ''
})

const visibleParams = computed(() => {
  const fn = selectedFunction.value
  return fn ? fn.params.filter(p => paramVisible(p, form.value.params)) : []
})

// The function's capture ("mailbox number", "extension"...) when a visible
// option reads the digits after the code but the pattern has no group.
const needsCapture = computed(() => {
  const fn = selectedFunction.value
  if (!fn || /\((?!\?:)/.test(form.value.code_regex || '')) return ''
  const reads = visibleParams.value.some(p =>
    p.type === 'enum' && ['from_digits', 'slot'].includes(form.value.params[p.key]))
  if (!reads) return ''
  const what = fn.capture || 'The number'
  return what.charAt(0).toUpperCase() + what.slice(1)
})
const capturePatternExample = computed(() => {
  const code = (form.value.code || '*80').replace(/[*#+]/g, c => '\\' + c)
  return `^${code}(\\d+)$`
})

const defaultParams = (fn) => {
  const out = {}
  for (const p of fn.params) if (p.default) out[p.key] = p.default
  return out
}

const selectKind = (value) => {
  const [kind, key] = value.split(/:(.*)/)
  if (kind === 'fn') {
    const fn = functionByKey(key)
    form.value.function = key
    form.value.action = fn.action
    form.value.params = defaultParams(fn)
  } else {
    form.value.function = ''
    form.value.action = key
    form.value.params = {}
  }
}

const showActionData = computed(() => form.value.action in ACTION_DATA)
const ACTION_DATA = {
  call_forward: { example: 'enable or disable', hint: '"enable" or "disable".' },
  transfer: { example: '1001 XML default', hint: 'Extension, dial plan type and context.' },
  lua: { example: 'script_name.lua', hint: 'The script to run.' },
  custom: { example: 'action1,action2' },
  pickup: { example: 'group or directed', hint: '"group" picks up a call in your group; empty asks for an extension.' },
}

// The tenant's connectors, for request codes.
const connectors = ref([])
const connectorsLoaded = ref(false)
const connectorHost = (c) => { try { return new URL(c.url).host } catch { return c.url } }
const loadConnectors = async () => {
  if (!hasFullAccess()) return // the saved choice stays as it is
  try {
    const res = await tenantSettingsAPI.listConnectors()
    connectors.value = Array.isArray(res.data) ? res.data : []
  } catch { connectors.value = [] } finally { connectorsLoaded.value = true }
}
// The tenant's phone numbers, for codes that show one of them.
const numbers = ref([])
const numbersLoaded = ref(false)
const loadNumbers = async () => {
  try {
    const res = await numbersAPI.list()
    numbers.value = Array.isArray(res.data) ? res.data : []
    numbersLoaded.value = true
  } catch { numbers.value = [] }
}
const textPlaceholders = {
  show_name: 'e.g. Sales',
  url: 'https://example.com/hook?from=${caller_id}',
  request_key: 'room_status',
  path: '/rooms/${extension}',
  on_success: 'Thank you. Your request was sent.',
  on_failure: 'Sorry, that request could not be completed.',
}

const paramHint = (p) => {
  if (p.type === 'connector' && !hasFullAccess()) return form.value.params[p.key] ? '' : 'Only an admin with full access can choose a connector.'
  if (p.type === 'connector' && connectorsLoaded.value && !connectors.value.length) return 'This tenant has no connectors yet: add one under Integrations, then come back.'
  if (p.type === 'own_number' && numbersLoaded.value && !numbers.value.length) return 'This tenant has no phone numbers yet.'
  return p.help || ''
}

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  const data = { ...form.value, code: form.value.code.trim(), name: form.value.name.trim() }
  try {
    if (isNew.value) await featureCodesAPI.create(data)
    else await featureCodesAPI.update(route.params.id, data)
    toast?.success(`${data.name} (${data.code}) ${isNew.value ? 'created' : 'saved'}`)
    markClean()
    router.push('/admin/feature-codes')
  } catch (e) {
    saveError.value = e.message || "Couldn't save the feature code"
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  loadConnectors()
  loadNumbers()
  try {
    const [fns, code] = await Promise.all([
      featureCodesAPI.listFunctions(),
      isNew.value ? null : featureCodesAPI.get(route.params.id),
      loadModules(true),
    ])
    // Features without settings come back with params: null.
    functions.value = (fns.data || []).map((fn) => ({ ...fn, params: fn.params || [] }))
    if (code) {
      // Empty fields are left out of the answer: show them empty, not as a new code's defaults.
      for (const [k, v] of Object.entries(form.value)) form.value[k] = code.data[k] ?? (typeof v === 'string' ? '' : v)
      form.value.function = code.data.function || ''
      form.value.params = { ...(code.data.params || {}) }
    } else form.value.params = defaultParams(functionByKey(form.value.function))
    markClean()
    loading.value = false
  } catch (e) {
    toast?.error(e.message || "Couldn't load the feature code")
    router.replace('/admin/feature-codes')
  }
})
</script>

<style scoped>
.note {
  grid-column: 1 / -1; margin: 0; padding: 10px 12px; border-radius: var(--radius-sm); font-size: var(--text-sm); line-height: 1.45;
  background: var(--status-warn-bg, #fef3c7); color: var(--status-warn, #92400e);
}
.note .btn { display: block; margin-top: 8px; }
.choices { grid-column: 1 / -1; border: 0; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 10px; min-width: 0; }
.choices legend { padding: 0; margin-bottom: 8px; }
</style>
