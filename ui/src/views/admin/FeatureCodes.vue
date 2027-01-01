<template>
  <div class="feature-codes-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Feature Codes</h2>
        <p class="text-muted text-sm">Configure feature codes for call forwarding, voicemail, parking, and more.</p>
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
      <p class="text-muted text-sm" style="margin-bottom: 16px;">Enable or disable groups of feature codes. Enabling a module provisions its default codes; disabling removes them.</p>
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

    <!-- Stats Row -->
    <div class="stats-row">
      <div class="stat-card">
        <div class="stat-value">{{ featureCodes.length }}</div>
        <div class="stat-label">Total Codes</div>
      </div>
      <div class="stat-card">
        <div class="stat-value">{{ customCodes.length }}</div>
        <div class="stat-label">Custom</div>
      </div>
      <div class="stat-card">
        <div class="stat-value">{{ enabledCodes.length }}</div>
        <div class="stat-label">Enabled</div>
      </div>
    </div>

    <!-- Filter & Search -->
    <div class="toolbar">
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
    <div class="table-container">
      <table class="data-table">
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
                (regex)
              </span>
            </td>
            <td>{{ code.name }}</td>
            <td>
              <span class="action-badge" :class="getActionClass(code.action)">
                <component :is="getActionIcon(code.action)" class="action-icon" />
                {{ codeLabel(code) }}
              </span>
              <span v-if="paramSummary(code)" class="param-summary">{{ paramSummary(code) }}</span>
              <span v-if="codeModuleOff(code)" class="module-off" :title="`${codeModuleOff(code)} is turned off for this tenant, so this code doesn't run`">
                {{ codeModuleOff(code) }} off
              </span>
            </td>
            <td>
              <span class="status-badge" :class="code.enabled ? 'enabled' : 'disabled'">
                {{ code.enabled ? 'Enabled' : 'Disabled' }}
              </span>
            </td>
            <td class="actions-cell">
              <button class="btn-icon" @click="$router.push(`/admin/feature-codes/${code.id}`)" title="Edit" :aria-label="`Edit ${code.name}`">
                <EditIcon />
              </button>
              <button class="btn-icon" @click="toggleEnabled(code)" :title="code.enabled ? 'Disable' : 'Enable'" :aria-label="`${code.enabled ? 'Turn off' : 'Turn on'} ${code.name}`">
                <ToggleRightIcon v-if="code.enabled" class="text-good" />
                <ToggleLeftIcon v-else class="text-muted" />
              </button>
              <button class="btn-icon danger" @click="confirmDelete(code)" title="Delete" :aria-label="`Delete ${code.name}`">
                <TrashIcon />
              </button>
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
  Edit as EditIcon, Trash as TrashIcon, ToggleLeft as ToggleLeftIcon,
  ToggleRight as ToggleRightIcon, PhoneOff as PhoneOffIcon,
  Phone, Voicemail, BellOff, ArrowRightLeft, ParkingCircle, PhoneIncoming,
  Mic, Users, Webhook, Code, Settings, Package as PackageIcon,
  LogIn, LogOut, Video, Hash, AudioLines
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

const customCodes = computed(() => featureCodes.value.filter(c => c.action === 'custom' || c.action === 'webhook'))
const enabledCodes = computed(() => featureCodes.value.filter(c => c.enabled))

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

const getActionClass = (action) => {
  const classes = {
    voicemail: 'action-voicemail',
    call_forward: 'action-forward',
    dnd: 'action-dnd',
    park: 'action-park',
    park_slot: 'action-park',
    park_retrieve: 'action-park',
    pickup: 'action-pickup',
    intercom: 'action-intercom',
    queue_login: 'action-queue',
    queue_logout: 'action-queue',
    conference: 'action-conference',
    speed_dial: 'action-default',
    record: 'action-record'
  }
  return classes[action] || 'action-default'
}

const getActionIcon = (action) => {
  const icons = {
    voicemail: Voicemail,
    call_forward: ArrowRightLeft,
    dnd: BellOff,
    call_flow_toggle: Settings,
    caller_id_block: Phone,
    caller_id_show: Phone,
    call_return: PhoneIncoming,
    monitor: Mic,
    park: ParkingCircle,
    park_slot: ParkingCircle,
    park_retrieve: ParkingCircle,
    pickup: PhoneIncoming,
    intercom: Mic,
    page_group: Users,
    transfer: Phone,
    record: Mic,
    speed_dial: Hash,
    queue_login: LogIn,
    queue_logout: LogOut,
    conference: Video,
    audio_test: AudioLines,
    webhook: Webhook,
    lua: Code,
    custom: Settings
  }
  return icons[action] || Phone
}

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
.view-header { display: flex; flex-wrap: wrap; gap: 12px; justify-content: space-between; align-items: center; margin-bottom: 20px; }
.header-content h2 { margin: 0 0 4px; }
.header-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.btn-primary, .btn-secondary, .btn-danger { display: flex; align-items: center; gap: 6px; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-danger { background: #dc2626; color: white; }
.btn-icon { width: 14px; height: 14px; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }

.stats-row { display: flex; gap: 16px; margin-bottom: 20px; }
.stat-card { flex: 1; background: white; border: 1px solid var(--border-color); border-radius: 8px; padding: 16px; text-align: center; }
.stat-value { font-size: 28px; font-weight: 700; color: var(--text-primary); }
.stat-label { font-size: 11px; color: var(--text-muted); text-transform: uppercase; margin-top: 4px; }

.toolbar { display: flex; gap: 12px; margin-bottom: 16px; }
.search-box { position: relative; flex: 1; max-width: 300px; }
.search-icon { position: absolute; left: 10px; top: 50%; transform: translateY(-50%); width: 16px; height: 16px; color: var(--text-muted); }
.search-input { width: 100%; padding: 8px 10px 8px 36px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; }
.filter-select { padding: 8px 12px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; min-width: 150px; }

.table-container { background: white; border: 1px solid var(--border-color); border-radius: 8px; overflow: hidden; }
.data-table { width: 100%; border-collapse: collapse; font-size: 13px; }
.data-table th { text-align: left; padding: 12px 16px; font-size: 10px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); border-bottom: 1px solid var(--border-color); background: #f8fafc; }
.data-table td { padding: 12px 16px; border-bottom: 1px solid var(--border-color); }
.data-table tr:hover { background: #f8fafc; }
.data-table tr.disabled { opacity: 0.6; }

.code-badge { background: #1e293b; color: #fff; padding: 4px 10px; border-radius: 4px; font-family: monospace; font-size: 13px; font-weight: 600; }
.regex-hint { font-size: 10px; color: var(--text-muted); margin-left: 6px; }

.action-badge { display: inline-flex; align-items: center; gap: 6px; padding: 4px 10px; border-radius: 4px; font-size: 11px; font-weight: 600; }
.action-icon { width: 12px; height: 12px; }
.action-voicemail { background: #dbeafe; color: #1d4ed8; }
.action-forward { background: #dcfce7; color: #16a34a; }
.action-dnd { background: #fee2e2; color: #dc2626; }
.action-park { background: #fef3c7; color: #d97706; }
.action-pickup { background: #e9d5ff; color: #9333ea; }
.action-intercom { background: #cffafe; color: #0891b2; }
.action-queue { background: #fef9c3; color: #a16207; }
.action-conference { background: #ede9fe; color: #7c3aed; }
.action-record { background: #fce7f3; color: #db2777; }
.action-default { background: #f1f5f9; color: #475569; }

/* Modules Panel */
.modules-panel { background: white; border: 1px solid var(--border-color); border-radius: 10px; padding: 20px; margin-bottom: 20px; }
.panel-title { margin: 0 0 4px; font-size: 16px; }
.modules-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(240px, 1fr)); gap: 12px; }
.module-card { border: 1px solid var(--border-color); border-radius: 8px; padding: 12px 14px; transition: all 0.15s ease; }
.module-card.active { border-color: var(--primary-color); background: #f0f9ff; }
.module-header { display: flex; justify-content: space-between; align-items: center; }
.module-info { display: flex; flex-direction: column; }
.module-label { font-size: 13px; font-weight: 600; color: var(--text-primary); }
.module-count { font-size: 10px; color: var(--text-muted); }
.module-desc { font-size: 11px; color: var(--text-muted); margin: 6px 0 0; }
.module-toggle { background: none; border: none; cursor: pointer; padding: 0; color: var(--text-muted); }
.module-toggle svg { width: 24px; height: 24px; }
.module-toggle.on { color: var(--primary-color); }
.module-toggle:disabled { opacity: 0.5; cursor: wait; }

.status-badge { padding: 4px 8px; border-radius: 4px; font-size: 10px; font-weight: 700; }
.status-badge.enabled { background: #dcfce7; color: #16a34a; }
.status-badge.disabled { background: #f1f5f9; color: #94a3b8; }

.actions-cell { white-space: nowrap; }
.actions-cell > * { display: inline-flex !important; vertical-align: middle; }
.actions-cell > * + * { margin-left: 4px; }
.actions-cell .btn-icon { width: 32px; height: 32px; background: white; border: 1px solid var(--border-color); border-radius: 6px; display: flex; align-items: center; justify-content: center; cursor: pointer; color: var(--text-muted); transition: all 0.15s ease; }
.actions-cell .btn-icon:hover { color: var(--primary-color); border-color: var(--primary-color); background: #f0f9ff; }
.actions-cell .btn-icon.danger:hover { color: #dc2626; border-color: #dc2626; background: #fef2f2; }
.actions-cell .btn-icon svg { width: 16px; height: 16px; }
.text-good { color: #16a34a; }
.text-muted { color: #94a3b8; }

.empty-row { text-align: center; padding: 40px !important; color: var(--text-muted); }
.empty-icon { width: 48px; height: 48px; margin-bottom: 12px; opacity: 0.5; }

/* Modal */
.modal-overlay { position: fixed; inset: 0; background: rgba(0,0,0,0.5); z-index: 100; display: flex; align-items: center; justify-content: center; }
.modal-card { background: white; border-radius: 12px; width: 90%; max-width: 480px; }
.modal-card.modal-sm { max-width: 400px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header.danger { background: #fef2f2; border-bottom-color: #fecaca; }
.modal-header.danger h3 { color: #dc2626; }
.modal-header h3 { margin: 0; font-size: 16px; }
.modal-body { padding: 20px; max-height: 60vh; overflow-y: auto; }
.modal-footer { display: flex; justify-content: flex-end; gap: 10px; padding: 16px 20px; border-top: 1px solid var(--border-color); }

@media (max-width: 768px) {
  .stats-row { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
</style>
