<template>
  <div class="email-templates">
    <div v-if="loading" class="muted">Loading…</div>
    <template v-else-if="current">
      <div class="kind-tabs" role="tablist">
        <button
          v-for="t in templates"
          :key="t.kind"
          role="tab"
          class="kind-tab"
          :class="{ active: t.kind === activeKind }"
          :aria-selected="t.kind === activeKind"
          @click="pick(t.kind)"
        >
          {{ t.label }}
          <span v-if="t.customised" class="badge">{{ scope === 'system' ? 'Custom' : 'Overridden' }}</span>
        </button>
      </div>

      <p class="muted help">{{ current.help }}</p>
      <p class="source" :class="{ own: current.customised }">{{ sourceText }}</p>

      <div class="editor-grid">
        <div class="editor">
          <label class="field-label" for="et-subject">Subject</label>
          <input
            id="et-subject"
            ref="subjectEl"
            v-model="draft.subject"
            class="input-field wide"
            maxlength="255"
            @focus="lastField = 'subject'"
          >

          <label class="field-label" for="et-body">Body</label>
          <textarea
            id="et-body"
            ref="bodyEl"
            v-model="draft.body"
            class="input-field wide body"
            rows="11"
            @focus="lastField = 'body'"
          />

          <p v-if="unknown.length" class="warn">
            Unknown placeholder{{ unknown.length > 1 ? 's' : '' }}:
            <code v-for="u in unknown" :key="u">{{ '{' + u + '}' }}</code>
          </p>

          <div class="vars">
            <span class="field-label">Placeholders — click to insert</span>
            <div class="chips">
              <button
                v-for="v in current.variables"
                :key="v.name"
                type="button"
                class="chip"
                :title="v.label"
                @click="insert(v.name)"
              >{{ '{' + v.name + '}' }}</button>
            </div>
          </div>

          <div class="actions">
            <button class="btn-primary" :disabled="!dirty || saving || unknown.length > 0" @click="save">
              {{ saving ? 'Saving…' : 'Save template' }}
            </button>
            <button class="btn-secondary" :disabled="!dirty" @click="discard">Discard changes</button>
            <button class="btn-secondary" :disabled="testing || unknown.length > 0" @click="sendTest">
              {{ testing ? 'Sending…' : 'Send me a test' }}
            </button>
            <button
              v-if="current.customised"
              class="btn-link"
              @click="resetToDefault"
            >{{ resetLabel }}</button>
          </div>
        </div>

        <div class="preview" aria-label="Preview with sample values">
          <div class="preview-label">Preview (sample values)</div>
          <div class="preview-subject">{{ preview.subject }}</div>
          <pre class="preview-body">{{ preview.body }}</pre>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, inject, nextTick } from 'vue'
import { tenantSettingsAPI, systemAPI } from '@/services/api'

// scope "tenant" edits the signed-in tenant's templates, which override
// the system's; "system" edits the system-wide ones every tenant inherits.
const props = defineProps({ scope: { type: String, default: 'tenant' } })
const api = props.scope === 'system' ? systemAPI : tenantSettingsAPI

const toast = inject('toast', null)
const templates = ref([])
const activeKind = ref('')
const draft = ref({ subject: '', body: '' })
const loading = ref(true)
const saving = ref(false)
const testing = ref(false)
const lastField = ref('body')
const subjectEl = ref(null)
const bodyEl = ref(null)

const current = computed(() => templates.value.find((t) => t.kind === activeKind.value))
const dirty = computed(() => !!current.value &&
  (draft.value.subject !== current.value.subject || draft.value.body !== current.value.body))
const inheritedName = computed(() =>
  current.value?.inherited_from === 'system' ? 'the system wording' : 'the built-in wording')
const sourceText = computed(() => {
  if (!current.value) return ''
  if (props.scope === 'system') {
    return current.value.customised
      ? 'System wording. Every tenant uses it unless the tenant overrides it.'
      : 'Using the built-in wording. Change it here to change it for every tenant that hasn’t overridden it.'
  }
  return current.value.customised
    ? 'This tenant’s own wording, overriding ' + inheritedName.value + '.'
    : 'Using ' + inheritedName.value + '. Saving a change here overrides it for this tenant only.'
})
const resetLabel = computed(() => 'Use ' + inheritedName.value)

const placeholder = /\{([a-z_]+)\}/g
const unknown = computed(() => {
  if (!current.value) return []
  const known = new Set(current.value.variables.map((v) => v.name))
  const found = new Set()
  for (const m of `${draft.value.subject}\n${draft.value.body}`.matchAll(placeholder)) {
    if (!known.has(m[1])) found.add(m[1])
  }
  return [...found].sort()
})

const fill = (text) => {
  const samples = Object.fromEntries((current.value?.variables || []).map((v) => [v.name, v.sample]))
  return text.replace(placeholder, (m, name) => (name in samples ? samples[name] : m))
}
const preview = computed(() => ({
  subject: fill(draft.value.subject).replace(/[\r\n\t]+/g, ' '),
  body: fill(draft.value.body)
}))

const pick = async (kind) => {
  if (dirty.value && !(await askFirst('Discard your unsaved changes to this template?', 'Discard', { keep: 'Keep editing' }))) return
  activeKind.value = kind
  discard()
}

const discard = () => {
  if (!current.value) return
  draft.value = { subject: current.value.subject, body: current.value.body }
}

const insert = async (name) => {
  const token = `{${name}}`
  const field = lastField.value
  const el = field === 'subject' ? subjectEl.value : bodyEl.value
  const text = draft.value[field]
  const start = el?.selectionStart ?? text.length
  const end = el?.selectionEnd ?? text.length
  draft.value[field] = text.slice(0, start) + token + text.slice(end)
  await nextTick()
  if (el) {
    el.focus()
    el.setSelectionRange(start + token.length, start + token.length)
  }
}

const replace = (saved) => {
  templates.value = templates.value.map((t) => (t.kind === saved.kind ? saved : t))
}

const save = async () => {
  saving.value = true
  try {
    const res = await api.updateEmailTemplate(activeKind.value, draft.value)
    replace(res.data)
    discard()
    toast?.success(res.data.customised ? 'Template saved' : `Same as ${inheritedName.value}, so nothing is overridden`)
  } catch (e) {
    toast?.error(e.message, 'Could not save the template')
  } finally {
    saving.value = false
  }
}

const resetToDefault = async () => {
  if (!(await askFirst(`Drop this wording and use ${inheritedName.value}?`, 'Reset'))) return
  try {
    const res = await api.resetEmailTemplate(activeKind.value)
    replace(res.data)
    discard()
    toast?.success(`Now using ${inheritedName.value}`)
  } catch (e) {
    toast?.error(e.message, 'Could not reset the template')
  }
}

const sendTest = async () => {
  testing.value = true
  try {
    const res = await api.testEmailTemplate(activeKind.value, draft.value)
    toast?.success(`Test sent to ${res.data?.recipient || 'your email'}`)
  } catch (e) {
    toast?.error(e.message, 'Test email not sent')
  } finally {
    testing.value = false
  }
}

onMounted(async () => {
  try {
    const res = await api.listEmailTemplates()
    templates.value = res.data || []
    activeKind.value = templates.value[0]?.kind || ''
    discard()
  } catch (e) {
    toast?.error(e.message, 'Could not load email templates')
  } finally {
    loading.value = false
  }
})
</script>

<style scoped>
.muted { color: var(--text-muted); font-size: 13px; }
.help { margin: 12px 0 4px; }
.source { font-size: 12px; color: var(--text-muted); margin: 0 0 16px; }
.source.own { color: var(--primary-color); }
.kind-tabs { display: flex; flex-wrap: wrap; gap: 4px; border-bottom: 1px solid var(--border-color); }
.kind-tab {
  background: none; border: none; border-bottom: 2px solid transparent;
  padding: 8px 14px; font-size: 13px; font-weight: 500; color: var(--text-muted);
  cursor: pointer; display: flex; align-items: center; gap: 6px; margin-bottom: -1px;
}
.kind-tab.active { color: var(--primary-color); border-bottom-color: var(--primary-color); }
.badge {
  font-size: 10px; font-weight: 600; padding: 1px 6px; border-radius: 999px;
  background: var(--primary-light); color: var(--primary-color);
}
.editor-grid { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 20px; }
@media (max-width: 1100px) { .editor-grid { grid-template-columns: 1fr; } }
.field-label { display: block; font-size: 12px; font-weight: 600; margin: 0 0 6px; color: var(--text-main); }
.input-field {
  padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  font-size: 14px; font-family: inherit; box-sizing: border-box;
}
.input-field:focus { outline: none; border-color: var(--primary-color); }
.input-field.wide { width: 100%; margin-bottom: 14px; }
.input-field.body { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 13px; line-height: 1.5; resize: vertical; }
.warn { color: #b45309; font-size: 13px; margin: -6px 0 12px; }
.warn code { margin-left: 6px; }
.vars { margin-bottom: 16px; }
.chips { display: flex; flex-wrap: wrap; gap: 6px; }
.chip {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px;
  padding: 3px 8px; border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  background: #f8fafc; cursor: pointer; color: var(--text-main);
}
.chip:hover { border-color: var(--primary-color); color: var(--primary-color); }
.actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.btn-primary {
  background: var(--primary-color); color: white; border: none; padding: 8px 16px;
  border-radius: var(--radius-sm); font-size: var(--text-sm); font-weight: 500; cursor: pointer;
}
.btn-secondary {
  background: white; border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm);
  font-size: var(--text-sm); font-weight: 500; color: var(--text-main); cursor: pointer;
}
.btn-primary:disabled, .btn-secondary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 13px; cursor: pointer; padding: 8px 4px; }
.preview { border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: #f8fafc; padding: 14px; align-self: start; }
.preview-label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); margin-bottom: 10px; }
.preview-subject { font-weight: 600; font-size: 14px; margin-bottom: 10px; padding-bottom: 10px; border-bottom: 1px solid var(--border-color); word-break: break-word; }
.preview-body { white-space: pre-wrap; word-break: break-word; font-family: inherit; font-size: 13px; line-height: 1.5; margin: 0; }
</style>
