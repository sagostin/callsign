<template>
  <div class="view-header">
    <div class="header-left">
      <button class="back-link" @click="$router.push('/admin/devices/templates')">← Back to Templates</button>
      <h2>{{ isNew ? 'New Template' : (form.name || 'Template') }}</h2>
      <div v-if="!isNew && loaded" class="badges">
        <span v-if="readOnly" class="badge badge-neutral">System template (read-only)</span>
        <span v-else class="badge badge-info">Your template</span>
        <span v-if="template.source_key" class="badge badge-info" :title="template.source_key">Built in</span>
        <span v-if="template.modified" class="badge badge-warn">Changed from original</span>
        <span v-if="template.update_available" class="badge badge-warn">Newer original available</span>
        <span v-if="template.device_count" class="badge badge-neutral">{{ template.device_count }} device{{ template.device_count === 1 ? '' : 's' }}</span>
      </div>
    </div>
    <div class="header-actions">
      <button v-if="!isNew && loaded" class="btn-secondary" :disabled="copying" @click="makeCopy">
        {{ copying ? 'Copying…' : 'Make a copy' }}
      </button>
      <button v-if="!readOnly" class="btn-primary" :disabled="saving || !dirty || !form.name.trim()" @click="saveTemplate">
        {{ saving ? 'Saving…' : (isNew ? 'Create template' : 'Save changes') }}
      </button>
    </div>
  </div>

  <div v-if="loadError" class="load-error">{{ loadError }}</div>

  <div v-else class="template-editor">
    <aside class="editor-sidebar">
      <div class="form-group">
        <label for="tpl-name">Name</label>
        <input id="tpl-name" v-model="form.name" type="text" class="input-field" :disabled="readOnly">
      </div>
      <div class="form-group">
        <label for="tpl-desc">Description</label>
        <textarea id="tpl-desc" v-model="form.description" rows="2" class="input-field" :disabled="readOnly"></textarea>
      </div>
      <div class="form-row">
        <div class="form-group">
          <label for="tpl-mfr">Manufacturer</label>
          <input id="tpl-mfr" v-model="form.manufacturer" type="text" class="input-field" :disabled="readOnly" placeholder="Yealink">
        </div>
        <div class="form-group">
          <label for="tpl-model">Model</label>
          <input id="tpl-model" v-model="form.model" type="text" class="input-field" :disabled="readOnly" placeholder="T54W">
        </div>
      </div>
      <div class="form-row">
        <div class="form-group">
          <label for="tpl-family">Family</label>
          <input id="tpl-family" v-model="form.family" type="text" class="input-field" :disabled="readOnly" placeholder="T5x">
        </div>
        <div class="form-group">
          <label for="tpl-type">File type</label>
          <select id="tpl-type" v-model="form.config_type" class="input-field" :disabled="readOnly">
            <option value="cfg">cfg (text)</option>
            <option value="xml">xml</option>
            <option value="json">json</option>
          </select>
        </div>
      </div>
      <label class="check-row">
        <input v-model="form.enabled" type="checkbox" :disabled="readOnly">
        <span>Enabled</span>
      </label>

      <p v-if="readOnly" class="hint">
        System templates are shared by every tenant. Make a copy to change one; the copy stays linked to the
        original so you can compare them.
      </p>
      <p v-else-if="template.source_key" class="hint">
        Copied from <code>{{ template.source_key }}</code>. Use <strong>Compare</strong> to see what you changed.
      </p>
    </aside>

    <section class="editor-main">
      <div class="tabs" role="tablist">
        <button role="tab" :aria-selected="tab === 'edit'" :class="{ active: tab === 'edit' }" @click="tab = 'edit'">
          {{ readOnly ? 'Template' : 'Edit' }}
        </button>
        <button
          v-if="canCompare" role="tab" :aria-selected="tab === 'compare'"
          :class="{ active: tab === 'compare' }" @click="tab = 'compare'"
        >Compare</button>
        <button role="tab" :aria-selected="tab === 'help'" :class="{ active: tab === 'help' }" @click="tab = 'help'">Variables</button>
      </div>

      <div v-show="tab === 'edit'" class="code-editor">
        <div class="editor-header">
          <span>{{ lineCount }} lines · Go template</span>
          <span v-if="dirty && !readOnly" class="unsaved">Unsaved changes</span>
        </div>
        <textarea
          v-model="form.config_template"
          class="code-area"
          spellcheck="false"
          :readonly="readOnly"
          aria-label="Template content"
          @keydown.tab.prevent="insertTab"
        ></textarea>
      </div>

      <div v-if="tab === 'compare' && canCompare" class="pane">
        <TemplateDiff
          :template-id="template.id"
          :has-source="!!template.source_key"
          :has-parent="!!template.parent_id"
          :is-original="readOnly"
          :version="diffVersion"
        />
      </div>

      <div v-if="tab === 'help'" class="pane help">
        <p>Templates use Go <code>text/template</code> syntax. The data is the device being provisioned:</p>
        <table class="vars">
          <tbody>
            <tr><td><code v-pre>{{$.MAC}}</code></td><td>Device MAC (lower case, no separators)</td></tr>
            <tr><td><code v-pre>{{$.Domain}}</code>, <code v-pre>{{$.Server}}</code></td><td>Tenant domain / SIP server</td></tr>
            <tr><td><code v-pre>{{range $i, $row := $.LineList}}…{{end}}</code></td><td>Each SIP line, in order</td></tr>
            <tr><td><code>$row.UserID</code>, <code>$row.AuthUser</code>, <code>$row.Password</code></td><td>Line credentials</td></tr>
            <tr><td><code>$row.DisplayName</code>, <code>$row.Label</code>, <code>$row.Server</code>, <code>$row.Port</code>, <code>$row.Transport</code></td><td>Line display and server</td></tr>
            <tr><td><code>(index $.Lines 1).Password</code></td><td>A specific line</td></tr>
            <tr><td><code v-pre>{{range $i, $k := index $.Keys "line"}}</code></td><td>BLF / speed-dial keys: <code>$k.ID</code>, <code>$k.Type</code>, <code>$k.Value</code>, <code>$k.Label</code></td></tr>
            <tr><td><code>$.Settings.yealink_time_format</code></td><td>Vendor settings: the built-in defaults, overridden by the device profile's config overrides</td></tr>
          </tbody>
        </table>
        <p>Helpers: <code>isset</code>, <code>truthy</code>, <code>eqs</code>, <code>numlt/numle/numgt/numge</code>,
          <code>add/sub/mul</code>, <code>upper/lower/replace</code>, <code>substr</code>, <code>seq</code>.</p>
      </div>
    </section>
  </div>
</template>

<script setup>
import { askFirst, askLeave } from '@/composables/useAsk'
import { ref, computed, watch, inject, onMounted, onBeforeUnmount } from 'vue'
import { useRoute, useRouter, onBeforeRouteLeave } from 'vue-router'
import { deviceTemplatesAPI } from '@/services/api'
import TemplateDiff from '@/components/devices/TemplateDiff.vue'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()

const isNew = computed(() => route.params.id === 'new')
const template = ref({})
const loaded = ref(false)
const loadError = ref('')
const saving = ref(false)
const copying = ref(false)
const tab = ref('edit')
const diffVersion = ref(0)

const emptyForm = () => ({
  name: '', description: '', manufacturer: '', model: '', family: '',
  config_type: 'cfg', enabled: true, config_template: '',
})
const form = ref(emptyForm())
const saved = ref(JSON.stringify(form.value))

const readOnly = computed(() => !isNew.value && loaded.value && template.value.tenant_id == null)
const canCompare = computed(() => !isNew.value && (template.value.source_key || template.value.parent_id))
const dirty = computed(() => JSON.stringify(form.value) !== saved.value)
const lineCount = computed(() => form.value.config_template ? form.value.config_template.split('\n').length : 0)

function fill(t) {
  template.value = t
  form.value = {
    name: t.name || '', description: t.description || '', manufacturer: t.manufacturer || '',
    model: t.model || '', family: t.family || '', config_type: t.config_type || 'cfg',
    enabled: t.enabled !== false, config_template: t.config_template || '',
  }
  saved.value = JSON.stringify(form.value)
}

async function load() {
  loadError.value = ''
  loaded.value = false
  tab.value = 'edit'
  if (isNew.value) {
    template.value = {}
    form.value = emptyForm()
    saved.value = JSON.stringify(form.value)
    loaded.value = true
    return
  }
  try {
    const res = await deviceTemplatesAPI.get(route.params.id)
    fill(res.data)
    loaded.value = true
    if (route.query.tab === 'compare' && canCompare.value) tab.value = 'compare'
  } catch (e) {
    loadError.value = e.message || 'Template not found'
  }
}

async function saveTemplate() {
  saving.value = true
  try {
    if (isNew.value) {
      const res = await deviceTemplatesAPI.create({ ...form.value })
      saved.value = JSON.stringify(form.value)
      toast?.success('Template created')
      router.replace(`/admin/devices/templates/${res.data.id}`)
    } else {
      const res = await deviceTemplatesAPI.update(template.value.id, { ...form.value })
      fill({ ...template.value, ...res.data })
      diffVersion.value++
      toast?.success('Template saved')
    }
  } catch (e) {
    toast?.error(e.message, 'Could not save template')
  } finally {
    saving.value = false
  }
}

async function makeCopy() {
  if (dirty.value && !readOnly.value && !(await askFirst('Copy the saved version? Your unsaved changes are not included.', 'Copy', { danger: false }))) return
  copying.value = true
  try {
    const res = await deviceTemplatesAPI.create({ clone_from_id: template.value.id, name: `${template.value.name} (copy)` })
    toast?.success('Copy created — you can edit it now')
    router.push(`/admin/devices/templates/${res.data.id}`)
  } catch (e) {
    toast?.error(e.message, 'Could not copy template')
  } finally {
    copying.value = false
  }
}

function insertTab(e) {
  if (readOnly.value) return
  const el = e.target
  const { selectionStart: s, selectionEnd: end } = el
  const v = form.value.config_template
  form.value.config_template = v.slice(0, s) + '\t' + v.slice(end)
  requestAnimationFrame(() => { el.selectionStart = el.selectionEnd = s + 1 })
}

const beforeUnload = (e) => {
  if (dirty.value && !readOnly.value) { e.preventDefault(); e.returnValue = '' }
}
onMounted(() => window.addEventListener('beforeunload', beforeUnload))
onBeforeUnmount(() => window.removeEventListener('beforeunload', beforeUnload))
onBeforeRouteLeave(async () => {
  if (dirty.value && !readOnly.value && !saving.value) {
    return (await askLeave())
  }
})

watch(() => route.params.id, (id) => { if (id) load() }, { immediate: true })
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: var(--spacing-lg); }
.header-left { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.header-left h2 { margin: 0; }
.header-actions { display: flex; gap: 8px; flex-shrink: 0; }
.back-link {
  background: none; border: none; color: var(--text-muted); cursor: pointer; padding: 0;
  font-size: var(--text-xs); text-align: left;
}
.back-link:hover { text-decoration: underline; color: var(--primary-color); }
.badges { display: flex; flex-wrap: wrap; gap: 6px; }

.load-error {
  padding: 24px; border: 1px solid var(--border-color); border-radius: var(--radius-md);
  background: var(--status-bad-subtle); color: var(--status-bad);
}

.template-editor { display: grid; grid-template-columns: 300px minmax(0, 1fr); gap: var(--spacing-lg); min-height: calc(100vh - 220px); }
@media (max-width: 960px) { .template-editor { grid-template-columns: 1fr; } }

.editor-sidebar {
  background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md);
  padding: var(--spacing-lg); display: flex; flex-direction: column; gap: 14px; align-self: start;
}
.form-group { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.form-row { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
.form-group label { font-size: 12px; font-weight: 600; color: var(--text-secondary); }
.input-field {
  padding: 8px; border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  font-size: var(--text-sm); background: var(--bg-card); color: var(--text-main); width: 100%; box-sizing: border-box;
}
.input-field:disabled { background: var(--bg-app); color: var(--text-muted); }
.check-row { display: flex; gap: 8px; align-items: center; font-size: 13px; color: var(--text-main); }
.hint { margin: 0; font-size: 12px; line-height: 1.5; color: var(--text-muted); }
.hint code { font-size: 11px; }

.editor-main {
  background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md);
  display: flex; flex-direction: column; min-width: 0; overflow: hidden;
}
.tabs { display: flex; gap: 2px; padding: 0 12px; border-bottom: 1px solid var(--border-color); background: var(--bg-app); }
.tabs button {
  background: none; border: none; border-bottom: 2px solid transparent; padding: 10px 14px;
  font-size: 13px; font-weight: 500; color: var(--text-muted); cursor: pointer; margin-bottom: -1px;
}
.tabs button.active { color: var(--primary-color); border-bottom-color: var(--primary-color); }
.tabs button:focus-visible { outline: 2px solid var(--primary-color); outline-offset: -2px; }

.code-editor { flex: 1; display: flex; flex-direction: column; min-height: 0; }
.editor-header {
  display: flex; justify-content: space-between; padding: 6px 16px; font-size: 12px;
  color: var(--text-muted); border-bottom: 1px solid var(--border-color);
}
.unsaved { color: var(--status-warn); font-weight: 600; }
.code-area {
  flex: 1; min-height: 60vh; background: #1e1e1e; color: #d4d4d4;
  font-family: 'Fira Code', ui-monospace, monospace; font-size: 13px; line-height: 1.5;
  padding: 16px; border: none; resize: none; outline: none; tab-size: 4; white-space: pre; overflow: auto;
}
.code-area[readonly] { color: #bdbdbd; }

.pane { padding: 16px; overflow: auto; }
.help { font-size: 13px; color: var(--text-main); line-height: 1.6; }
.help p { margin: 0 0 12px; }
.vars { border-collapse: collapse; width: 100%; margin-bottom: 12px; }
.vars td { padding: 6px 8px; border-bottom: 1px solid var(--border-color); vertical-align: top; }
.vars td:first-child { width: 45%; }
.help code { font-size: 12px; background: var(--bg-app); padding: 1px 4px; border-radius: 3px; }
</style>
