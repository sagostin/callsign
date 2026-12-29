<template>
  <FormPage
    :title="isNew ? 'New Dial Plan' : 'Edit Dial Plan'"
    back-to="/admin/dial-plans"
    back-label="Back to Dial Plans"
    :loading="loading"
    :disabled="loadFailed"
    :saving="saving"
    :dirty="dirty"
    :error="saveError"
    :error-count="errorCount"
    :save-label="isNew ? 'Create Dial Plan' : 'Save Changes'"
    :subtitle="subtitle"
    @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="dp-name" name="name" required :error="errors.name">
        <input id="dp-name" v-model="form.name" class="input-field" placeholder="Door opener">
      </FormField>
      <FormField label="Order" for="dp-order" name="order" :error="errors.order"
        :hint="savedContext === 'public' ? 'Lower runs first.' : 'Lower runs first. The built-in rule for 3 to 5 digit numbers is at 900, so stay below it.'">
        <input id="dp-order" v-model.number="form.order" type="number" min="1" class="input-field">
      </FormField>
      <FormField label="Description" for="dp-description" optional full>
        <input id="dp-description" v-model="form.description" class="input-field">
      </FormField>
      <label class="form-check">
        <input v-model="form.enabled" type="checkbox">
        <span class="form-check-text"><span class="form-check-title">Enabled</span></span>
      </label>
      <label v-if="!form.useXml" class="form-check">
        <input v-model="form.continue" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">Keep going after a match</span>
          <span class="form-check-desc">Also run the plans after this one.</span>
        </span>
      </label>
      <label v-if="canWriteXml" class="form-check">
        <input v-model="form.useXml" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">Write the XML by hand</span>
          <span class="form-check-desc">Used in place of the conditions and actions. System admins only.</span>
        </span>
      </label>
    </FormSection>

    <FormSection v-if="form.useXml" title="XML" columns="1">
      <FormField label="Extension XML" for="dp-xml" name="xml" full :error="errors.xml"
        :hint="canWriteXml ? 'One or more <extension> elements.' : 'Only a system admin can change this.'">
        <textarea id="dp-xml" v-model="form.xml" class="input-field xml" rows="16" spellcheck="false" :readonly="!canWriteXml"></textarea>
      </FormField>
    </FormSection>

    <FormSection v-else-if="keptRows.length" title="Conditions and actions" columns="1"
      description="This plan uses options this form can't show, so its rows stay as they are. You can still change the details above.">
      <div>
        <code v-for="(d, i) in keptRows" :key="i" class="kept">{{ d.detail_type }}: {{ d.condition_field || d.action_application }} {{ d.condition_expression || d.action_data }}</code>
      </div>
    </FormSection>

    <template v-else>
      <FormSection title="When" columns="1" description="All of these have to match.">
        <div class="form-repeat" data-field="conditions">
          <div v-for="(c, i) in form.conditions" :key="i" class="row">
            <select v-model="c.field" class="input-field row-what" :aria-label="`Condition ${i + 1} looks at`">
              <option v-for="f in fieldsFor(c.field)" :key="f.value" :value="f.value">{{ f.label }}</option>
            </select>
            <input v-model="c.expression" class="input-field mono row-value" :aria-label="`Condition ${i + 1} pattern`" placeholder="^7850$" spellcheck="false">
            <button type="button" class="row-btn row-btn--danger" :disabled="form.conditions.length === 1" :aria-label="`Remove condition ${i + 1}`" title="Remove" @click="form.conditions.splice(i, 1)">×</button>
          </div>
          <p v-if="errors.conditions" class="row-error" role="alert">{{ errors.conditions }}</p>
          <button type="button" class="form-add-btn" @click="form.conditions.push({ field: 'destination_number', expression: '' })">+ Add condition</button>
          <p class="help">A regular expression: <code>^7850$</code> is the number 7850, and <code>^78(\d{2})$</code> is 78 and two digits, which actions can use as <code>$1</code>. With several conditions, <code>$1</code> comes from the last one.</p>
        </div>
      </FormSection>

      <FormSection title="Do this" columns="1" description="Actions run from top to bottom.">
        <div class="form-repeat" data-field="actions">
          <div v-for="(a, i) in form.actions" :key="i" class="row">
            <select v-model="a.app" class="input-field row-what" :aria-label="`Action ${i + 1}`">
              <option v-for="o in appsFor(a.app)" :key="o.value" :value="o.value">{{ o.label }}</option>
            </select>
            <input v-model="a.data" class="input-field mono row-value" :aria-label="`Action ${i + 1} value`" :placeholder="apps.find(o => o.value === a.app)?.example" spellcheck="false">
            <button type="button" class="row-btn" :disabled="i === 0" :aria-label="`Move action ${i + 1} up`" title="Move up" @click="move(i, -1)">↑</button>
            <button type="button" class="row-btn" :disabled="i === form.actions.length - 1" :aria-label="`Move action ${i + 1} down`" title="Move down" @click="move(i, 1)">↓</button>
            <button type="button" class="row-btn row-btn--danger" :disabled="form.actions.length === 1" :aria-label="`Remove action ${i + 1}`" title="Remove" @click="form.actions.splice(i, 1)">×</button>
          </div>
          <p v-if="errors.actions" class="row-error" role="alert">{{ errors.actions }}</p>
          <button type="button" class="form-add-btn" @click="form.actions.push({ app: 'answer', data: '' })">+ Add action</button>
        </div>
      </FormSection>
    </template>
  </FormPage>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import FormPage from '../../components/forms/FormPage.vue'
import FormSection from '../../components/forms/FormSection.vue'
import FormField from '../../components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '../../composables/useForm'
import { dialPlansAPI } from '../../services/api'
import { useAuth } from '../../services/auth'

const route = useRoute()
const router = useRouter()
const toast = inject('toast')
const canWriteXml = useAuth().permissions.isSystemAdmin()
const isNew = computed(() => !route.params.id)

const loading = ref(!isNew.value)
const loadFailed = ref(false)
const saving = ref(false)
const saveError = ref('')

const fields = [
  { value: 'destination_number', label: 'Number dialled' },
  { value: 'caller_id_number', label: "Caller's number" },
  { value: 'caller_id_name', label: "Caller's name" },
]
const apps = [
  { value: 'answer', label: 'Answer', example: 'Nothing needed' },
  { value: 'transfer', label: 'Send to a number', example: '1002' },
  { value: 'bridge', label: 'Ring an extension', example: 'user/1002@${domain_name}' },
  { value: 'playback', label: 'Play a sound', example: 'ivr/ivr-welcome_to_freeswitch.wav' },
  { value: 'sleep', label: 'Wait (milliseconds)', example: '1000' },
  { value: 'set', label: 'Set a variable', example: 'call_timeout=20' },
  { value: 'export', label: 'Set a variable on both sides', example: 'call_timeout=20' },
  { value: 'conference', label: 'Join a conference', example: '${domain_name}-3000@default' },
  { value: 'callcenter', label: 'Join a queue', example: 'support@${domain_name}' },
  { value: 'valet_park', label: 'Park the call', example: '${domain_name} 5901' },
  { value: 'record_session', label: 'Record', example: '${recordings_dir}/${domain_name}/${uuid}.wav' },
  { value: 'respond', label: 'Refuse with a SIP code', example: '404 Not Found' },
  { value: 'hangup', label: 'Hang up', example: 'NORMAL_CLEARING' },
]
// Anything else a plan was saved with stays selectable.
const withSaved = (list, value) => (!value || list.some(o => o.value === value) ? list : [...list, { value, label: value }])
const fieldsFor = (value) => withSaved(fields, value)
const appsFor = (value) => withSaved(apps, value)

const form = ref({
  name: '', description: '', order: 100, enabled: true, continue: false, useXml: false, xml: '',
  conditions: [{ field: 'destination_number', expression: '' }],
  actions: [{ app: 'transfer', data: '' }],
})
// The plan's context as saved. "default" is one calls don't use.
const savedContext = ref('')
const subtitle = computed(() => savedContext.value !== 'public' ? ''
  : form.value.useXml ? "For calls from outside, to numbers that aren't in your list."
    : "An old inbound route, which calls don't use. Set where the number goes under DIDs & Routing.")
// Rows this form can't show without changing what they do.
const keptRows = ref([])

const { dirty, markClean } = useUnsavedChanges(form)

const patternError = (p) => {
  try {
    // (?i) and the like are fine on the switch but not in a browser.
    new RegExp(p.replace(/^\(\?[a-z]+\)/, ''))
    return ''
  } catch {
    return `"${p}" isn't a valid pattern.`
  }
}
const NO_VALUE = ['answer', 'pre_answer', 'ring_ready', 'hangup', 'park']
const editsRows = computed(() => !form.value.useXml && !keptRows.value.length)
const { errors, count: errorCount, validate } = useFormErrors(() => {
  const f = form.value
  const bad = f.conditions.map(c => c.expression && patternError(c.expression)).find(Boolean)
  return {
    name: f.name.trim() ? '' : 'Enter a name.',
    order: Number.isInteger(f.order) && f.order > 0 ? '' : 'Enter a whole number, 1 or more.',
    xml: f.useXml && !f.xml.trim() ? 'Enter the XML.' : '',
    conditions: !editsRows.value ? '' : f.conditions.some(c => !c.expression) ? 'Enter a pattern for every condition.' : bad || '',
    actions: editsRows.value && f.actions.some(a => !a.data.trim() && !NO_VALUE.includes(a.app)) ? 'Fill in every action that needs a value.' : '',
  }
})

// Conditions, then actions, with nothing unusual about them.
const isPlain = (rows) => {
  const firstAction = rows.findIndex(d => d.detail_type !== 'condition')
  return rows.every((d, i) => d.enabled !== false && !d.detail_group &&
    ['condition', 'action'].includes(d.detail_type) &&
    (!d.condition_break || d.condition_break === 'on-false') &&
    (d.detail_type === 'condition') === (firstAction === -1 || i < firstAction))
}

onMounted(async () => {
  if (isNew.value) return
  try {
    const p = (await dialPlansAPI.get(route.params.id)).data
    const rows = p.details || []
    savedContext.value = p.dialplan_context
    if (!isPlain(rows)) keptRows.value = rows
    const conditions = rows.filter(d => d.detail_type === 'condition').map(d => ({ field: d.condition_field, expression: d.condition_expression }))
    const actions = rows.filter(d => d.detail_type === 'action').map(d => ({ app: d.action_application, data: d.action_data || '' }))
    form.value = {
      name: p.dialplan_name || '',
      description: p.description || '',
      order: p.dialplan_order,
      enabled: p.enabled,
      continue: p.continue,
      useXml: !!p.dialplan_xml,
      xml: p.dialplan_xml || '',
      conditions: conditions.length ? conditions : form.value.conditions,
      actions: actions.length ? actions : form.value.actions,
    }
    markClean()
  } catch (e) {
    loadFailed.value = true
    saveError.value = e.message || "The dial plan couldn't be loaded."
  } finally {
    loading.value = false
  }
})

const move = (i, by) => {
  const list = form.value.actions
  ;[list[i], list[i + by]] = [list[i + by], list[i]]
}

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  const f = form.value
  const payload = {
    dialplan_name: f.name.trim(),
    description: f.description,
    dialplan_order: f.order,
    enabled: f.enabled,
    continue: f.continue,
  }
  // Empty means the company's own context, which its calls use.
  if (isNew.value || savedContext.value === 'default') payload.dialplan_context = ''
  if (canWriteXml) payload.dialplan_xml = f.useXml ? f.xml : ''
  if (editsRows.value) {
    payload.details = [
      ...f.conditions.map(c => ({ detail_type: 'condition', condition_field: c.field, condition_expression: c.expression, condition_break: 'on-false' })),
      ...f.actions.map(a => ({ detail_type: 'action', action_application: a.app, action_data: a.data.trim() })),
    ].map((d, i) => ({ ...d, detail_order: (i + 1) * 10, enabled: true }))
  }
  saving.value = true
  try {
    await (isNew.value ? dialPlansAPI.create(payload) : dialPlansAPI.update(route.params.id, payload))
    toast?.success('Dial plan saved')
    markClean()
    router.push('/admin/dial-plans')
  } catch (e) {
    saveError.value = e.message || "The dial plan couldn't be saved."
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.row { display: flex; gap: 8px; align-items: center; }
.row-what { width: 230px; flex-shrink: 0; }
.row-value { flex: 1; min-width: 0; }
.row-btn {
  width: 30px; height: 34px; flex-shrink: 0;
  border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  background: var(--bg-card); color: var(--text-secondary); cursor: pointer;
}
.row-btn:hover:not(:disabled) { border-color: var(--primary-color); color: var(--primary-color); }
.row-btn:disabled { opacity: 0.35; cursor: default; }
.row-btn--danger:hover:not(:disabled) { border-color: var(--status-bad); color: var(--status-bad); }
.row-error { margin: 0; font-size: 12px; color: var(--status-bad); }
.help { margin: 4px 0 0; font-size: 12px; color: var(--text-muted); }
.xml { width: 100%; font-family: monospace; font-size: 13px; resize: vertical; }
.kept { display: block; font-size: 12px; overflow-wrap: anywhere; }
@media (max-width: 640px) {
  .row { flex-wrap: wrap; }
  .row-what { width: auto; flex: 1; }
  .row-value { flex-basis: 100%; order: 3; }
}
</style>
