<template>
  <div class="view-header">
    <div class="header-content">
      <button class="back-link" @click="$router.push('/admin/devices')">← Back to Devices</button>
      <h2>Device Templates</h2>
      <p class="text-muted text-sm">Provisioning templates for phone models. System templates come with CallSign; copy one to customise it.</p>
    </div>
    <div class="header-actions">
      <button class="btn-primary" @click="openCreate()">+ New Template</button>
    </div>
  </div>

  <div class="filters">
    <input v-model="search" type="search" class="input-field search" placeholder="Search name, model…" aria-label="Search templates">
    <select v-model="manufacturerFilter" class="input-field" aria-label="Manufacturer">
      <option value="">All manufacturers</option>
      <option v-for="m in manufacturers" :key="m" :value="m">{{ m }}</option>
    </select>
    <select v-model="scopeFilter" class="input-field" aria-label="Scope">
      <option value="">System and yours</option>
      <option value="system">System only</option>
      <option value="mine">Yours only</option>
    </select>
  </div>

  <div v-if="isLoading" class="empty-state">Loading templates…</div>
  <div v-else-if="!filtered.length" class="empty-state">
    {{ templates.length ? 'No templates match the filters.' : 'No templates yet.' }}
  </div>

  <div v-else class="templates-grid">
    <div class="template-card" v-for="template in filtered" :key="template.id">
      <div class="card-header">
        <div class="icon-box">
          <FileCode class="icon" />
        </div>
        <div class="card-actions">
          <button class="btn-icon" :aria-label="`Actions for ${template.name}`" @click.stop="toggleDropdown(template.id)">
            <MoreVertical class="icon-sm" />
          </button>
          <div v-if="activeDropdown === template.id" class="dropdown-menu">
            <button @click="cloneTemplate(template)">Make a copy</button>
            <button v-if="template.source_key || template.parent_id" @click="openCompare(template)">Compare</button>
            <button @click="exportTemplate(template)">Export JSON</button>
            <button v-if="!template.is_system_scope" class="text-bad" @click="deleteTemplate(template)">Delete</button>
          </div>
        </div>
      </div>
      <div class="card-body">
        <h3>{{ template.name }}</h3>
        <p class="model">{{ [template.manufacturer, template.model].filter(Boolean).join(' ') || 'Any model' }}<template v-if="template.family"> · {{ template.family }}</template></p>
        <div class="tags">
          <span class="tag" :class="template.is_system_scope ? 'system' : 'mine'">{{ template.is_system_scope ? 'System' : 'Yours' }}</span>
          <span v-if="template.source_key" class="tag" :title="template.source_key">Built in</span>
          <span v-if="template.modified" class="tag warn">Changed from original</span>
          <span v-if="template.update_available" class="tag warn">Newer original</span>
          <span v-if="!template.enabled" class="tag">Disabled</span>
          <span class="tag devices">
            <PhoneIcon class="tag-icon" />
            {{ template.device_count || 0 }}
          </span>
        </div>
        <div class="master-ref" v-if="parentName(template)">
          <span class="ref-label">Copied from:</span>
          <span class="ref-value">{{ parentName(template) }}</span>
        </div>
      </div>
      <div class="card-footer">
        <button class="btn-secondary full-width" @click="$router.push(`/admin/devices/templates/${template.id}`)">
          <SettingsIcon class="btn-icon-left" />
          {{ template.is_system_scope ? 'View' : 'Edit' }}
        </button>
      </div>
    </div>
  </div>

  <!-- Create Template Modal -->
  <div class="modal-overlay" v-if="showCreateModal" @click.self="showCreateModal = false">
    <div class="modal-card" role="dialog" aria-modal="true" aria-labelledby="create-tpl-title">
      <div class="modal-header">
        <h3 id="create-tpl-title">New Template</h3>
        <button class="btn-icon" aria-label="Close" @click="showCreateModal = false"><XIcon class="icon-sm" /></button>
      </div>

      <div class="modal-body">
        <div class="form-group">
          <label for="new-tpl-base">Start from</label>
          <select id="new-tpl-base" class="input-field" v-model="newTemplateBase">
            <option value="">Blank template</option>
            <optgroup v-for="group in baseGroups" :key="group.name" :label="group.name">
              <option v-for="t in group.items" :key="t.id" :value="t.id">{{ t.name }}{{ t.is_system_scope ? '' : ' (yours)' }}</option>
            </optgroup>
          </select>
          <span class="help-text">The copy keeps a link to the template it came from, so you can compare them later.</span>
        </div>

        <div class="form-group">
          <label for="new-tpl-name">Template name</label>
          <input id="new-tpl-name" type="text" class="input-field" placeholder="e.g. Sales Department Yealink" v-model="newTemplateName">
        </div>

        <div class="form-group">
          <label for="new-tpl-desc">Description (optional)</label>
          <textarea id="new-tpl-desc" class="input-field" rows="2" placeholder="What is this template for?" v-model="newTemplateDesc"></textarea>
        </div>
      </div>

      <div class="modal-actions">
        <button class="btn-secondary" @click="showCreateModal = false">Cancel</button>
        <button class="btn-primary" @click="confirmCreate" :disabled="creating || !newTemplateName.trim()">{{ creating ? 'Creating…' : 'Create template' }}</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, onUnmounted, inject } from 'vue'
import { useRouter } from 'vue-router'
import { FileCode, MoreVertical, Phone as PhoneIcon, Settings as SettingsIcon, X as XIcon } from 'lucide-vue-next'
import { deviceTemplatesAPI } from '@/services/api'

const toast = inject('toast')
const router = useRouter()
const templates = ref([])
const isLoading = ref(false)
const search = ref('')
const manufacturerFilter = ref('')
const scopeFilter = ref('')

onMounted(async () => {
  await fetchTemplates()
  document.addEventListener('click', closeDropdown)
})

onUnmounted(() => {
  document.removeEventListener('click', closeDropdown)
})

const closeDropdown = () => {
  activeDropdown.value = null
}

async function fetchTemplates() {
  isLoading.value = true
  try {
    const response = await deviceTemplatesAPI.list({ all: true })
    templates.value = (response.data || []).map(t => ({ ...t, is_system_scope: t.tenant_id == null }))
  } catch (error) {
    toast?.error(error.message, 'Failed to load templates')
    templates.value = []
  } finally {
    isLoading.value = false
  }
}

const byId = computed(() => Object.fromEntries(templates.value.map(t => [t.id, t])))
const parentName = (t) => (t.parent_id && byId.value[t.parent_id]?.name) || null

const manufacturers = computed(() =>
  [...new Set(templates.value.map(t => t.manufacturer).filter(Boolean))].sort())

const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  return templates.value.filter(t => {
    if (manufacturerFilter.value && t.manufacturer !== manufacturerFilter.value) return false
    if (scopeFilter.value === 'system' && !t.is_system_scope) return false
    if (scopeFilter.value === 'mine' && t.is_system_scope) return false
    if (!q) return true
    return [t.name, t.manufacturer, t.model, t.family, t.description].some(v => v && v.toLowerCase().includes(q))
  })
})

const baseGroups = computed(() => {
  const groups = {}
  for (const t of templates.value) {
    const key = t.manufacturer || 'Other'
    ;(groups[key] ||= []).push(t)
  }
  return Object.keys(groups).sort().map(name => ({ name, items: groups[name] }))
})

const showCreateModal = ref(false)
const creating = ref(false)
const newTemplateBase = ref('')
const newTemplateName = ref('')
const newTemplateDesc = ref('')

function openCreate(base = null) {
  newTemplateBase.value = base ? base.id : ''
  newTemplateName.value = base ? `${base.name} (copy)` : ''
  newTemplateDesc.value = ''
  showCreateModal.value = true
}

const confirmCreate = async () => {
  if (!newTemplateName.value.trim()) return
  creating.value = true
  try {
    const payload = { name: newTemplateName.value.trim(), description: newTemplateDesc.value }
    if (newTemplateBase.value) payload.clone_from_id = newTemplateBase.value
    const res = await deviceTemplatesAPI.create(payload)
    toast?.success('Template created')
    showCreateModal.value = false
    router.push(`/admin/devices/templates/${res.data.id}`)
  } catch (error) {
    toast?.error(error.message, 'Failed to create template')
  } finally {
    creating.value = false
  }
}

const activeDropdown = ref(null)

const toggleDropdown = (id) => {
  activeDropdown.value = activeDropdown.value === id ? null : id
}

const openCompare = (t) => {
  activeDropdown.value = null
  router.push({ path: `/admin/devices/templates/${t.id}`, query: { tab: 'compare' } })
}

const deleteTemplate = async (t) => {
  activeDropdown.value = null
  if (await askFirst(`Delete "${t.name}"?`, 'Delete')) {
    try {
      await deviceTemplatesAPI.delete(t.id)
      toast?.success(`Template "${t.name}" deleted`)
      await fetchTemplates()
    } catch (error) {
      toast?.error(error.message, 'Failed to delete template')
    }
  }
}

const cloneTemplate = (t) => {
  activeDropdown.value = null
  openCreate(t)
}

const exportTemplate = async (t) => {
  if (!t?.id) return
  activeDropdown.value = null

  try {
    const response = await deviceTemplatesAPI.export(t.id, 'json')
    const blob = response.data
    if (!blob) {
      throw new Error('Empty response from server')
    }
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `${t.name.replace(/\s+/g, '_')}_template.json`
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
    URL.revokeObjectURL(url)
  } catch (error) {
    toast?.error(error.message || 'Failed to export template', 'Export Failed')
  }
}
</script>

<style scoped>
.view-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: var(--spacing-lg);
}

.header-content {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.back-link {
  background: none;
  border: none;
  color: var(--text-muted);
  cursor: pointer;
  padding: 0;
  font-size: var(--text-xs);
  text-align: left;
  margin-bottom: 4px;
}
.back-link:hover { text-decoration: underline; color: var(--primary-color); }

.templates-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
  gap: var(--spacing-lg);
}

.template-card {
  background: white;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  overflow: hidden;
  box-shadow: var(--shadow-sm);
  transition: transform var(--transition-fast), box-shadow var(--transition-fast);
}

.template-card:hover {
  transform: translateY(-2px);
  box-shadow: var(--shadow-md);
}

.card-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  padding: var(--spacing-md);
  background: var(--bg-app);
  border-bottom: 1px solid var(--border-color);
}

.icon-box {
  width: 40px;
  height: 40px;
  background: white;
  border-radius: var(--radius-sm);
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--primary-color);
  border: 1px solid var(--border-color);
}

.card-actions {
  position: relative;
}

.btn-icon {
  background: none;
  border: none;
  cursor: pointer;
  color: var(--text-muted);
  padding: 4px;
  border-radius: 4px;
}
.btn-icon:hover { 
  background: white; 
  color: var(--text-primary); 
}

.dropdown-menu {
  position: absolute;
  right: 0;
  top: 100%;
  margin-top: 4px;
  background: white;
  border: 1px solid var(--border-color);
  box-shadow: var(--shadow-md);
  border-radius: var(--radius-sm);
  min-width: 120px;
  z-index: 20;
  overflow: hidden;
}

.dropdown-menu button {
  display: block;
  width: 100%;
  text-align: left;
  padding: 8px 12px;
  border: none;
  background: none;
  font-size: 12px;
  cursor: pointer;
  color: var(--text-main);
}
.dropdown-menu button:hover { background: var(--bg-app); }
.dropdown-menu button.text-bad { color: var(--status-bad); }

.card-body {
  padding: var(--spacing-md);
}

.card-body h3 {
  font-size: var(--text-md);
  font-weight: 600;
  margin-bottom: 4px;
  color: var(--text-primary);
}

.model {
  font-size: var(--text-sm);
  color: var(--text-muted);
  margin-bottom: 12px;
}

.tags {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.tag {
  font-size: 11px;
  background: var(--bg-app);
  padding: 4px 8px;
  border-radius: 4px;
  color: var(--text-main);
  border: 1px solid var(--border-color);
  display: flex;
  align-items: center;
  gap: 4px;
}

.tag-label {
  color: var(--text-muted);
}
.tag-value {
  font-weight: 600;
  font-family: monospace;
}

.tag.devices {
  background: #eef2ff;
  border-color: #c7d2fe;
  color: #4338ca;
}

.tag-icon {
  width: 12px;
  height: 12px;
}

.master-ref {
  display: flex;
  gap: 6px;
  font-size: 11px;
  padding: 8px;
  background: #fefce8;
  border: 1px solid #fde68a;
  border-radius: 4px;
}
.ref-label { color: #92400e; }
.ref-value { color: #78350f; font-weight: 500; }

.card-footer {
  padding: var(--spacing-md);
  border-top: 1px solid var(--border-color);
}

.btn-primary {
  background-color: var(--primary-color);
  color: white;
  border: none;
  padding: 8px 16px;
  border-radius: var(--radius-sm);
  font-weight: 500;
  font-size: var(--text-sm);
  cursor: pointer;
}
.btn-primary:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.btn-secondary {
  background: white;
  border: 1px solid var(--border-color);
  padding: 8px 16px;
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  font-weight: 500;
  color: var(--text-main);
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
}
.btn-secondary:hover {
  border-color: var(--primary-color);
  color: var(--primary-color);
}

.full-width { width: 100%; }

.btn-icon-left {
  width: 14px;
  height: 14px;
}

.icon { width: 20px; height: 20px; }
.icon-sm { width: 16px; height: 16px; }

/* Modal Styles */
.modal-overlay {
  position: fixed;
  inset: 0;
  background: rgba(0,0,0,0.5);
  backdrop-filter: blur(4px);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 100;
  padding: 24px;
}

.modal-card {
  background: white;
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-lg);
  width: 100%;
  max-width: 480px;
}

.modal-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 16px 20px;
  border-bottom: 1px solid var(--border-color);
}

.modal-header h3 {
  font-size: 16px;
  font-weight: 700;
  margin: 0;
}

.modal-body {
  padding: 20px;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.modal-actions {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
  padding: 16px 20px;
  border-top: 1px solid var(--border-color);
}

.form-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

label {
  font-size: 11px;
  font-weight: 700;
  text-transform: uppercase;
  color: var(--text-muted);
}

.input-field {
  padding: 10px 12px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  font-size: 14px;
}
.input-field:focus {
  outline: none;
  border-color: var(--primary-color);
}

textarea.input-field {
  resize: vertical;
  min-height: 60px;
}

.help-text {
  font-size: 11px;
  color: var(--text-muted);
}

.filters { display: flex; gap: 8px; flex-wrap: wrap; margin-bottom: var(--spacing-lg); }
.filters .input-field { padding: 8px 10px; font-size: 13px; background: var(--bg-card); }
.filters .search { flex: 1 1 240px; max-width: 360px; }
.empty-state { padding: 40px; text-align: center; color: var(--text-muted); border: 1px dashed var(--border-color); border-radius: var(--radius-md); }
.tag.system { background: var(--status-neutral-bg); }
.tag.mine { background: var(--tenant-admin-bg); border-color: transparent; color: var(--tenant-admin-color); }
.tag.warn { background: var(--status-warn-bg); border-color: transparent; color: var(--status-warn); }
</style>
