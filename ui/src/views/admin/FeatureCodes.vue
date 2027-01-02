<template>
  <div class="feature-codes-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Feature Codes</h2>
        <p>Codes people dial, such as *97 for their voicemail.</p>
      </div>
      <div class="header-actions">
        <button class="btn-secondary" @click="showModulesPanel = !showModulesPanel">
          <PackageIcon class="btn-icon" /> {{ showModulesPanel ? 'Hide Modules' : 'Manage Modules' }}
        </button>
        <button class="btn-secondary" @click="refreshData" :disabled="loading">
          <RefreshCwIcon class="btn-icon" :class="{ 'spin': loading }" /> Refresh
        </button>
        <button class="btn-primary" @click="$router.push('/admin/feature-codes/new')">
          <PlusIcon class="btn-icon" /> Add Feature Code
        </button>
      </div>
    </div>

    <!-- Module Management Panel -->
    <div v-if="showModulesPanel" class="modules-panel">
      <h3 class="panel-title">Feature Code Modules</h3>
      <p class="text-muted text-sm">Turning a module on adds its usual codes; turning it off removes them.</p>
      <div class="modules-grid">
        <div v-for="mod in modules" :key="mod.module" class="module-card" :class="{ active: mod.enabled }">
          <div class="module-header">
            <div class="module-info">
              <span class="module-label">{{ mod.label }}</span>
              <span class="module-count">{{ mod.code_count }} code{{ mod.code_count !== 1 ? 's' : '' }}</span>
            </div>
            <button :aria-label="`${mod.label} codes`" class="module-toggle" role="switch" :aria-checked="mod.enabled" :class="{ on: mod.enabled }" @click="toggleModule(mod)" :disabled="togglingModule === mod.module">
              <ToggleRightIcon v-if="mod.enabled" />
              <ToggleLeftIcon v-else />
            </button>
          </div>
          <p class="module-desc">{{ mod.description }}</p>
        </div>
      </div>
    </div>


    <!-- Filter & Search -->
    <div class="filter-bar">
      <div class="search-box">
        <SearchIcon class="search-icon" />
        <input v-model="searchQuery" placeholder="Search codes..." aria-label="Search codes" class="search-input" />
      </div>
      <select v-model="filterAction" aria-label="Filter by action" class="filter-select">
        <option value="">All Actions</option>
        <option v-for="action in actionTypes" :key="action.value" :value="action.value">
          {{ action.label }}
        </option>
      </select>
    </div>

    <!-- Feature Codes Table -->
    <div class="table-wrap">
      <table v-stack class="data-table">
        <thead>
          <tr>
            <th>Code</th>
            <th>Name</th>
            <th>Action</th>
            <th>Status</th>
            <th>Actions</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="code in filteredCodes" :key="code.id" :class="{ disabled: !code.enabled }">
            <td>
              <code class="code-badge">{{ code.code }}</code>
              <span v-if="code.code_regex" class="regex-hint" :title="code.code_regex">
                pattern
              </span>
            </td>
            <td>{{ code.name }}</td>
            <td>
              {{ codeLabel(code) }}
              <span v-if="paramSummary(code)" class="param-summary">{{ paramSummary(code) }}</span>
              <span v-if="codeModuleOff(code)" class="module-off" :title="`${codeModuleOff(code)} is turned off for this tenant, so this code doesn't run`">
                {{ codeModuleOff(code) }} off
              </span>
            </td>
            <td>
              <span class="badge" :class="code.enabled ? 'badge-good' : 'badge-neutral'">
                {{ code.enabled ? 'On' : 'Off' }}
              </span>
            </td>
            <td class="actions-cell">
              <button class="btn-link" :aria-label="`Edit ${code.name}`" @click="$router.push(`/admin/feature-codes/${code.id}`)">Edit</button>
              <button class="btn-link" :aria-label="`${code.enabled ? 'Turn off' : 'Turn on'} ${code.name}`" @click="toggleEnabled(code)">{{ code.enabled ? 'Turn off' : 'Turn on' }}</button>
              <button class="btn-link text-bad" :aria-label="`Delete ${code.name}`" @click="confirmDelete(code)">Delete</button>
            </td>
          </tr>
          <tr v-if="filteredCodes.length === 0">
            <td colspan="5" class="empty-row">
              <PhoneOffIcon class="empty-icon" />
              <p>No feature codes found</p>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- Delete Confirmation -->
    <div v-if="showDeleteModal" class="modal-overlay" @click.self="showDeleteModal = false">
      <div class="modal-card modal-sm">
        <div class="modal-header danger">
          <h3>Delete Feature Code</h3>
        </div>
        <div class="modal-body">
          <p>Are you sure you want to delete <strong>{{ deleteTarget?.name }}</strong> ({{ deleteTarget?.code }})?</p>
          <p class="text-muted">This action cannot be undone.</p>
        </div>
        <div class="modal-footer">
          <button class="btn-secondary" @click="showDeleteModal = false">Cancel</button>
          <button class="btn-danger" @click="deleteCode" :disabled="deleting">
            {{ deleting ? 'Deleting...' : 'Delete' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { hasFullAccess } from '@/services/access'
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, inject } from 'vue'
import {
  Plus as PlusIcon, RefreshCw as RefreshCwIcon, Search as SearchIcon,
  ToggleLeft as ToggleLeftIcon,
  ToggleRight as ToggleRightIcon, PhoneOff as PhoneOffIcon,
  Package as PackageIcon,
} from 'lucide-vue-next'
import { featureCodesAPI, tenantSettingsAPI } from '../../services/api'
import { actionTypes, formatAction, paramVisible } from './featureCodeText'
import { useModules } from '../../services/modules'
import { formatPhoneNumber } from '../../utils/formatters'

const toast = inject('toast')
const { isModuleEnabled, loadModules, moduleState } = useModules()

const featureCodes = ref([])
const modules = ref([])
const functions = ref([]) // typed feature functions with option schemas (GET /feature-codes/functions)
const loading = ref(false)
const searchQuery = ref('')
const filterAction = ref('')
const showDeleteModal = ref(false)
const showModulesPanel = ref(false)
const deleting = ref(false)
const deleteTarget = ref(null)
const togglingModule = ref(null)

const functionByKey = (key) => functions.value.find(f => f.key === key)
const moduleLabel = (key) => moduleState.modules.find(m => m.key === key)?.label || key
const codeLabel = (code) => functionByKey(code.function)?.label || formatAction(code.action)

// "Ask which mailbox · PIN: Always" from the code's typed params.
const paramSummary = (code) => {
  const fn = functionByKey(code.function)
  if (!fn || !code.params) return ''
  return fn.params
    .filter(p => paramVisible(p, code.params) && code.params[p.key])
    .filter(p => !['on_success', 'on_failure', 'timeout_ms'].includes(p.key))
    .map(p => {
      const v = code.params[p.key]
      if (p.type === 'enum') return p.options.find(o => o.value === v)?.label || v
      if (p.type === 'connector') return `To ${connectors.value.find(c => String(c.id) === v)?.name || 'a connector'}`
      if (p.type === 'own_number') return `Shows ${formatPhoneNumber(v)}`
      if (p.type === 'collect') {
        try { return 'Asks for ' + JSON.parse(v).map(f => f.name).join(', ') } catch { return '' }
      }
      return `${p.label} ${v}`
    })
    .filter(Boolean)
    .join(' · ')
}

const codeModuleOff = (code) => {
  const fn = functionByKey(code.function)
  return fn && !isModuleEnabled(fn.module) ? moduleLabel(fn.module) : ''
}


const filteredCodes = computed(() => {
  let codes = featureCodes.value
  if (searchQuery.value) {
    const q = searchQuery.value.toLowerCase()
    codes = codes.filter(c => 
      c.code.toLowerCase().includes(q) ||
      c.name.toLowerCase().includes(q) ||
      c.action.toLowerCase().includes(q) ||
      codeLabel(c).toLowerCase().includes(q)
    )
  }
  if (filterAction.value) {
    codes = codes.filter(c => c.action === filterAction.value)
  }
  return codes.sort((a, b) => a.order - b.order)
})

// The tenant's connectors, to name the ones codes use.
const connectors = ref([])
const loadConnectors = async () => {
  if (!hasFullAccess()) return
  try {
    const res = await tenantSettingsAPI.listConnectors()
    connectors.value = Array.isArray(res.data) ? res.data : []
  } catch { connectors.value = [] }
}
const loadData = async () => {
  loadConnectors()
  loading.value = true
  try {
    const [codesRes, modulesRes, fnRes] = await Promise.all([
      featureCodesAPI.list(),
      featureCodesAPI.listModules(),
      featureCodesAPI.listFunctions().catch(() => ({ data: [] })),
      loadModules(true)
    ])
    // The API interceptor may already have unwrapped {data: [...]}.
    const list = (res) => Array.isArray(res) ? res : Array.isArray(res?.data) ? res.data : []
    featureCodes.value = list(codesRes)
    modules.value = list(modulesRes)
    // Functions without settings come back with params: null.
    functions.value = list(fnRes).map(fn => ({ ...fn, params: fn.params || [] }))
  } catch (error) {
    toast.error('Failed to load feature codes')
    console.error(error)
  } finally {
    loading.value = false
  }
}

const toggleModule = async (mod) => {
  togglingModule.value = mod.module
  if (mod.enabled && !(await askFirst(`Remove the ${mod.label} codes? Any digits or options you changed on them are lost; turning the group back on restores the defaults.`, 'Remove'))) {
    togglingModule.value = null
    return
  }
  try {
    if (mod.enabled) {
      await featureCodesAPI.deprovision([mod.module])
      toast.success(`${mod.label} module disabled`)
    } else {
      await featureCodesAPI.provision([mod.module])
      toast.success(`${mod.label} module enabled`)
    }
    await loadData()
  } catch (error) {
    toast.error(`Failed to toggle ${mod.label}`)
  } finally {
    togglingModule.value = null
  }
}

const refreshData = () => loadData()

const toggleEnabled = async (code) => {
  try {
    await featureCodesAPI.update(code.id, { ...code, enabled: !code.enabled })
    code.enabled = !code.enabled
    toast.success(`Feature code ${code.enabled ? 'enabled' : 'disabled'}`)
  } catch (error) {
    toast.error('Failed to update feature code')
  }
}

const confirmDelete = (code) => {
  deleteTarget.value = code
  showDeleteModal.value = true
}

const deleteCode = async () => {
  deleting.value = true
  try {
    await featureCodesAPI.delete(deleteTarget.value.id)
    toast.success('Feature code deleted')
    showDeleteModal.value = false
    loadData()
  } catch (error) {
    toast.error('Failed to delete feature code')
  } finally {
    deleting.value = false
  }
}

onMounted(() => {
  loadData()
})
</script>

<style scoped>
.feature-codes-page { padding: 0; }
.param-summary { display: block; margin-top: 4px; font-size: 12px; color: var(--text-muted); }
.module-off { display: inline-block; margin-top: 4px; padding: 1px 6px; border-radius: 4px; font-size: 11px; background: #fef3c7; color: #92400e; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }

.search-input { width: 100%; }
.filter-select { min-width: 150px; }
.data-table tr.disabled { opacity: 0.6; }

.code-badge { font-family: var(--font-mono); font-size: 13px; font-weight: 600; color: var(--text-primary); }
.regex-hint { font-size: 10px; color: var(--text-muted); margin-left: 6px; }


/* Modules Panel */
.modules-panel { background: white; border: 1px solid var(--border-color); border-radius: 10px; padding: 20px; margin-bottom: 20px; }
.panel-title { margin: 0 0 4px; font-size: 16px; }
.modules-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(240px, 1fr)); gap: 12px; }
.module-card { border: 1px solid var(--border-color); border-radius: 8px; padding: 12px 14px; transition: var(--transition-colors); }
.module-card.active { border-color: var(--primary-color); }
.module-header { display: flex; justify-content: space-between; align-items: center; }
.module-info { display: flex; flex-direction: column; }
.module-label { font-size: 13px; font-weight: 600; color: var(--text-primary); }
.module-count { font-size: 10px; color: var(--text-muted); }
.module-desc { font-size: 11px; color: var(--text-muted); margin: 6px 0 0; }
.module-toggle { background: none; border: none; cursor: pointer; padding: 0; color: var(--text-muted); }
.module-toggle svg { width: 24px; height: 24px; }
.module-toggle.on { color: var(--primary-color); }
.module-toggle:disabled { opacity: 0.5; cursor: wait; }


.text-good { color: #16a34a; }
.text-muted { color: #94a3b8; }

.empty-row { text-align: center; padding: 40px !important; color: var(--text-muted); }
.empty-icon { width: 48px; height: 48px; margin-bottom: 12px; opacity: 0.5; }

/* Modal */
.modal-card { width: 90%; max-width: 480px; }
.modal-card.modal-sm { max-width: 400px; }
.modal-header.danger { background: #fef2f2; border-bottom-color: #fecaca; }
.modal-header.danger h3 { color: #dc2626; }
</style>
