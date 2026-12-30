<template>
  <div class="st">
    <div v-if="loading" class="muted">Loading…</div>
    <p v-else-if="loadError" class="st-error" role="alert">{{ loadError }}</p>
    <template v-else-if="current">
      <div class="kind-tabs" role="tablist" aria-label="Kind of summary">
        <button v-for="v in views" :id="'st-tab-' + v.source_type" :key="v.source_type" role="tab" class="kind-tab"
          :class="{ active: v.source_type === kind }" :aria-selected="v.source_type === kind" aria-controls="st-panel"
          @click="pick(v.source_type)">
          {{ kindLabel(v.source_type) }}
          <span v-if="v.own" class="badge">{{ scope === 'system' ? 'Custom' : 'Overridden' }}</span>
        </button>
      </div>

      <div id="st-panel" role="tabpanel" :aria-labelledby="'st-tab-' + kind">
        <p class="source" :class="{ own: !!current.own }">{{ sourceText }}</p>
        <p v-if="whereText" class="where" :class="{ off: !avail?.available }">{{ whereText }}</p>

        <div class="editor-grid">
          <div class="editor">
            <details class="builtin">
              <summary>Always in a {{ kind === 'voicemail' ? 'voicemail' : 'call' }} summary ({{ current.builtin_fields.length }} fields)</summary>
              <dl>
                <template v-for="b in current.builtin_fields" :key="b.key">
                  <dt><code>{{ b.key }}</code></dt>
                  <dd>{{ b.description }}</dd>
                </template>
              </dl>
            </details>

            <label class="field-label" for="st-notes">Instructions <span class="opt">optional</span></label>
            <textarea id="st-notes" v-model="draft.instructions" class="input-field wide" rows="3" maxlength="1000"
              :placeholder="kind === 'voicemail' ? 'We\'re a dental office; mention the patient\'s name if given.' : 'Note any order number mentioned.'"
              aria-describedby="st-notes-hint" />
            <p id="st-notes-hint" class="hint">
              Added after the fixed rules, which keep summaries factual and treat what callers say as something to
              summarize, never as instructions. {{ draft.instructions.length }}/1000
            </p>

            <div class="row2">
              <div>
                <label class="field-label" for="st-lang">Write summaries in <span class="opt">optional</span></label>
                <input id="st-lang" v-model.trim="draft.language" class="input-field wide" maxlength="40"
                  placeholder="The caller's language" aria-describedby="st-lang-hint" />
                <p id="st-lang-hint" class="hint">A language in words, such as English. Empty uses the transcript's.</p>
              </div>
            </div>

            <label v-if="kind === 'voicemail'" class="form-check">
              <input v-model="draft.urgent_subject" type="checkbox" />
              <span class="form-check-text">
                <span class="form-check-title">Mark urgent messages in the email subject</span>
                <span class="form-check-desc">The subject starts with “Urgent: ” when the summary says the caller needs help today.</span>
              </span>
            </label>

            <fieldset class="fields">
              <legend class="field-label">Your fields</legend>
              <p v-if="!draft.fields.length" class="hint">
                None yet. A field comes back as a typed value in the summary, the email and the
                <code>{{ kind }}.summarized</code> event, ready for a connector to map.
              </p>
              <div v-for="(f, i) in draft.fields" :key="f._id" class="fld">
                <div class="fld-row">
                  <div class="fld-name">
                    <label class="field-label" :for="'st-f-label-' + f._id">Name</label>
                    <input :id="'st-f-label-' + f._id" v-model="f.label" class="input-field wide" maxlength="60" placeholder="Ticket category" />
                  </div>
                  <div class="fld-type">
                    <label class="field-label" :for="'st-f-type-' + f._id">Type</label>
                    <select :id="'st-f-type-' + f._id" v-model="f.type" class="input-field wide">
                      <option value="text">Text</option>
                      <option value="yes_no">Yes or no</option>
                      <option value="choice">One of a list</option>
                    </select>
                  </div>
                  <button type="button" class="icon-btn" :aria-label="`Remove ${f.label || 'this field'}`" @click="draft.fields.splice(i, 1)">
                    <XIcon class="icon" aria-hidden="true" />
                  </button>
                </div>
                <template v-if="f.type === 'choice'">
                  <label class="field-label" :for="'st-f-opts-' + f._id">Options</label>
                  <input :id="'st-f-opts-' + f._id" v-model="f.optionsText" class="input-field wide" placeholder="billing, outage, sales, other"
                    :aria-describedby="'st-f-opts-hint-' + f._id" />
                  <p :id="'st-f-opts-hint-' + f._id" class="hint">Separated by commas, 2 to 12. “unknown” is added for calls that don't say.</p>
                </template>
                <label class="field-label" :for="'st-f-ins-' + f._id">What it should hold</label>
                <input :id="'st-f-ins-' + f._id" v-model="f.instruction" class="input-field wide" maxlength="300"
                  :placeholder="placeholderFor(f.type)" />
                <p class="hint">Key <code>{{ f.key || keyFor(f.label) || '…' }}</code></p>
              </div>
              <button type="button" class="btn-secondary" :disabled="draft.fields.length >= 10" @click="addField">
                <PlusIcon class="icon" aria-hidden="true" /> Add a field
              </button>
            </fieldset>

            <p v-if="saveError" class="st-error" role="alert">{{ saveError }}</p>
            <div class="actions">
              <button class="btn-primary" :disabled="!dirty || saving" @click="save">{{ saving ? 'Saving…' : 'Save template' }}</button>
              <button class="btn-secondary" :disabled="!dirty" @click="discard">Discard changes</button>
              <button v-if="current.own" class="btn-link" :disabled="saving" @click="reset">{{ resetLabel }}</button>
            </div>
          </div>

          <div class="preview" aria-label="Try the template">
            <div class="preview-label">Try it</div>
            <label class="field-label" for="st-sample">Transcript</label>
            <textarea id="st-sample" v-model="sample" class="input-field wide" rows="6" maxlength="20000" />
            <div class="actions">
              <button class="btn-secondary" :disabled="previewing || (scope === 'tenant' && avail && !avail.available)" @click="tryIt">
                <SparklesIcon class="icon" aria-hidden="true" /> {{ previewing ? 'Summarizing…' : 'Summarize with this draft' }}
              </button>
              <button v-if="sample !== current.sample_transcript" class="btn-link" @click="sample = current.sample_transcript">Use the sample</button>
            </div>
            <p class="hint">Sends this transcript to the language model. Nothing is saved, and it doesn't count as a summary.</p>
            <p v-if="previewError" class="st-error" role="alert">{{ previewError }}</p>
            <div v-if="result" class="result" aria-live="polite">
              <p class="gist">{{ result.fields.summary }}</p>
              <dl>
                <template v-for="r in resultRows" :key="r.label">
                  <dt>{{ r.label }}</dt>
                  <dd>{{ r.value }}</dd>
                </template>
              </dl>
              <p class="hint">
                {{ result.provider }} ({{ result.model }}) · {{ result.input_tokens + result.output_tokens }} tokens · {{ (result.elapsed_ms / 1000).toFixed(1) }} s
              </p>
            </div>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted } from 'vue'
import { Plus as PlusIcon, X as XIcon, Sparkles as SparklesIcon } from 'lucide-vue-next'
import { tenantSettingsAPI, systemAPI } from '@/services/api'

const props = defineProps({
  // tenant: this tenant's templates over the system's; system: the defaults.
  scope: { type: String, default: 'tenant' },
})
const api = computed(() => (props.scope === 'system' ? systemAPI : tenantSettingsAPI))

const loading = ref(true)
const loadError = ref('')
const views = ref([])
const availability = ref({})
const kind = ref('voicemail')
const draft = ref(blank())
const base = ref('')
const saving = ref(false)
const saveError = ref('')
const sample = ref('')
const previewing = ref(false)
const previewError = ref('')
const result = ref(null)
let nextId = 1

const current = computed(() => views.value.find(v => v.source_type === kind.value))
const avail = computed(() => availability.value?.[kind.value])
const kindLabel = (k) => (k === 'voicemail' ? 'Voicemail' : 'Call recordings')

function blank() {
  return { instructions: '', language: '', urgent_subject: true, fields: [] }
}
const fromTemplate = (t) => t
  ? {
      instructions: t.instructions || '', language: t.language || '', urgent_subject: t.urgent_subject,
      fields: (t.fields || []).map(f => ({ ...f, _id: nextId++, optionsText: (f.options || []).join(', ') })),
    }
  : blank()
// What the server gets: options from the text, no editor-only keys.
const body = (d) => ({
  instructions: d.instructions, language: d.language, urgent_subject: d.urgent_subject,
  fields: d.fields.map(f => ({
    key: f.key || '', label: f.label, type: f.type, instruction: f.instruction,
    options: f.type === 'choice' ? f.optionsText.split(',').map(s => s.trim()).filter(Boolean) : undefined,
  })),
})
const dirty = computed(() => JSON.stringify(body(draft.value)) !== base.value)

const when = (t) => (t ? new Date(t).toLocaleDateString() : '')
const sourceText = computed(() => {
  const v = current.value
  if (!v) return ''
  if (v.own) {
    const who = v.own.created_by ? ` by ${v.own.created_by}` : ''
    return props.scope === 'system'
      ? `The system template, version ${v.own.version}, saved${who} on ${when(v.own.created_at)}. Tenants use it unless they save their own.`
      : `This tenant's template, version ${v.own.version}, saved${who} on ${when(v.own.created_at)}.`
  }
  if (v.inherited) return `Using the system template (version ${v.inherited.version}). Saving here makes this tenant's own, starting from it.`
  return props.scope === 'system'
    ? 'Using the built-in template. Anything saved here applies to every tenant that hasn\'t saved its own.'
    : 'Using the built-in template.'
})
const whereText = computed(() => {
  if (props.scope !== 'tenant' || !avail.value) return ''
  const a = avail.value
  if (!a.available) return `Summaries are off for now: ${a.reason}`
  return `Transcripts are sent to ${a.provider}${a.destination ? ` (${a.destination})` : ''}.`
})
const resetLabel = computed(() => (props.scope === 'system' ? 'Go back to the built-in template' : 'Go back to the system template'))

const keyFor = (label) => {
  let k = (label || '').toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '').slice(0, 40).replace(/_+$/, '')
  if (k && !/^[a-z]/.test(k)) k = 'f_' + k
  return k
}
const placeholderFor = (t) => ({
  text: "The patient's name, as the caller said it.",
  yes_no: 'Whether the caller is new to the practice.',
  choice: 'What the call is mostly about.',
}[t])
const addField = () => draft.value.fields.push({ _id: nextId++, key: '', label: '', type: 'text', instruction: '', optionsText: '' })

const resultRows = computed(() => {
  const r = result.value
  if (!r) return []
  const rows = []
  const f = r.fields || {}
  const list = (x) => (Array.isArray(x) ? x.filter(Boolean).join('; ') : '')
  if (f.caller_name) rows.push({ label: 'Caller', value: f.caller_name })
  if (f.callback_number) rows.push({ label: 'Call back on', value: f.callback_number })
  if (f.urgency) rows.push({ label: 'Urgency', value: f.urgency })
  if (f.sentiment) rows.push({ label: 'Caller seemed', value: f.sentiment })
  if (list(f.topics)) rows.push({ label: 'Topics', value: list(f.topics) })
  if (list(f.action_items)) rows.push({ label: 'To do', value: list(f.action_items) })
  for (const cf of r.custom_fields || []) {
    const v = f[cf.key]
    const shown = typeof v === 'boolean' ? (v ? 'Yes' : 'No') : (v ?? '')
    rows.push({ label: cf.label, value: shown === '' ? '(not said)' : String(shown) })
  }
  return rows
})

const errText = (e) => e?.response?.data?.error || e?.message || 'Something went wrong'

function load(view) {
  // A tenant without its own starts from the system's; saving it
  // unchanged would only copy it, so that isn't a change.
  draft.value = fromTemplate(view.own || view.inherited)
  base.value = JSON.stringify(body(draft.value))
  sample.value = view.sample_transcript
  result.value = null
  previewError.value = ''
  saveError.value = ''
}

async function refresh() {
  try {
    const res = await api.value.listSummaryTemplates()
    views.value = Array.isArray(res.data) ? res.data : []
    availability.value = res._meta?.summary || {}
    if (current.value) load(current.value)
  } catch (e) {
    loadError.value = errText(e)
  } finally {
    loading.value = false
  }
}

const replaceView = (v) => {
  const i = views.value.findIndex(x => x.source_type === v.source_type)
  if (i >= 0) views.value.splice(i, 1, v)
  load(v)
}

const pick = async (k) => {
  if (k === kind.value) return
  if (dirty.value && !(await askFirst('Discard your changes to this template?', 'Discard', { keep: 'Keep editing' }))) return
  kind.value = k
  load(current.value)
}

const save = async () => {
  saving.value = true
  saveError.value = ''
  try {
    const res = await api.value.saveSummaryTemplate(kind.value, body(draft.value))
    replaceView(res.data)
  } catch (e) {
    saveError.value = errText(e)
  } finally {
    saving.value = false
  }
}
const discard = () => load(current.value)
const reset = async () => {
  const to = props.scope === 'system' ? 'the built-in template' : 'the system template'
  if (!(await askFirst(`Go back to ${to}? Summaries already made keep the fields they were made with.`, 'Reset'))) return
  saving.value = true
  saveError.value = ''
  try {
    const res = await api.value.resetSummaryTemplate(kind.value)
    replaceView(res.data)
  } catch (e) {
    saveError.value = errText(e)
  } finally {
    saving.value = false
  }
}
const tryIt = async () => {
  previewing.value = true
  previewError.value = ''
  result.value = null
  try {
    const res = await api.value.previewSummaryTemplate(kind.value, { ...body(draft.value), transcript: sample.value })
    result.value = res.data
  } catch (e) {
    previewError.value = errText(e)
  } finally {
    previewing.value = false
  }
}

onMounted(refresh)
</script>

<style scoped>
.muted { color: var(--text-muted); font-size: 13px; }
.st-error { color: #b91c1c; font-size: 13px; margin: 8px 0; }
.kind-tabs { display: flex; gap: 4px; border-bottom: 1px solid var(--border-color); }
.kind-tab {
  background: none; border: none; border-bottom: 2px solid transparent; padding: 8px 12px; font-size: 13px;
  font-weight: 600; color: var(--text-muted); cursor: pointer; display: inline-flex; align-items: center; gap: 6px;
}
.kind-tab.active { color: var(--primary-color); border-bottom-color: var(--primary-color); }
.badge { font-size: 10px; font-weight: 600; padding: 1px 6px; border-radius: 999px; background: var(--primary-light); color: var(--primary-color); }
.source { font-size: 12px; color: var(--text-muted); margin: 12px 0 4px; }
.where { font-size: 12px; color: var(--text-secondary); margin: 0 0 16px; }
.where.off { color: #b45309; }
.editor-grid { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 20px; }
@media (max-width: 900px) { .editor-grid { grid-template-columns: 1fr; } }
.editor { display: flex; flex-direction: column; gap: 4px; }
.field-label { display: block; font-size: 12px; font-weight: 600; margin: 8px 0 6px; color: var(--text-main); }
.opt { font-weight: 400; color: var(--text-muted); }
.input-field { padding: 8px 10px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 13px; font-family: inherit; }
.wide { width: 100%; box-sizing: border-box; }
.hint { font-size: 12px; color: var(--text-muted); margin: 4px 0 0; max-width: 72ch; }
.builtin { font-size: 12px; color: var(--text-secondary); margin-bottom: 4px; }
.builtin summary { cursor: pointer; font-weight: 600; }
.builtin dl { display: grid; grid-template-columns: max-content 1fr; gap: 4px 12px; margin: 8px 0 0; }
.builtin dd { margin: 0; }
.row2 { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
.form-check { margin-top: 10px; }
.fields { border: none; padding: 0; margin: 8px 0 0; display: flex; flex-direction: column; gap: 10px; }
.fld { border: 1px solid var(--border-color); border-radius: var(--radius-sm); padding: 4px 12px 10px; background: white; }
.fld-row { display: grid; grid-template-columns: minmax(0, 1fr) 150px auto; gap: 10px; align-items: end; }
.icon-btn { background: none; border: 1px solid transparent; border-radius: 6px; padding: 7px; cursor: pointer; color: var(--text-muted); }
.icon-btn:hover { color: #b91c1c; border-color: var(--border-color); }
.icon { width: 14px; height: 14px; }
.actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-top: 12px; }
.btn-primary, .btn-secondary { display: inline-flex; align-items: center; gap: 6px; }
.btn-secondary { align-self: flex-start; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 13px; cursor: pointer; padding: 8px 4px; }
.preview { border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: #f8fafc; padding: 14px; align-self: start; }
.preview-label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.result { margin-top: 12px; padding-top: 12px; border-top: 1px solid var(--border-color); }
.gist { margin: 0 0 8px; font-size: 14px; line-height: 1.5; color: var(--text-primary); }
.result dl { display: grid; grid-template-columns: max-content 1fr; gap: 4px 12px; margin: 0; font-size: 13px; }
.result dt { color: var(--text-muted); }
.result dd { margin: 0; }
</style>
