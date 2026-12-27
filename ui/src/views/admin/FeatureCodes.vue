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
        <button class="btn-primary" @click="openCreateModal">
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
            <button class="module-toggle" :class="{ on: mod.enabled }" @click="toggleModule(mod)" :disabled="togglingModule === mod.module">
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
      <div class="stat-card highlight">
        <div class="stat-value">{{ enabledCodes.length }}</div>
        <div class="stat-label">Enabled</div>
      </div>
    </div>

    <!-- Filter & Search -->
    <div class="toolbar">
      <div class="search-box">
        <SearchIcon class="search-icon" />
        <input v-model="searchQuery" placeholder="Search codes..." class="search-input" />
      </div>
      <select v-model="filterAction" class="filter-select">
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
              <button class="btn-icon" @click="openEditModal(code)" title="Edit">
                <EditIcon />
              </button>
              <button class="btn-icon" @click="toggleEnabled(code)" :title="code.enabled ? 'Disable' : 'Enable'">
                <ToggleRightIcon v-if="code.enabled" class="text-good" />
                <ToggleLeftIcon v-else class="text-muted" />
              </button>
              <button class="btn-icon danger" @click="confirmDelete(code)" title="Delete">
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

    <!-- Create/Edit Modal -->
    <div v-if="showModal" class="modal-overlay" @click.self="closeModal">
      <div class="modal-card modal-lg">
        <div class="modal-header">
          <h3>{{ isEditing ? 'Edit Feature Code' : 'Create Feature Code' }}</h3>
          <button class="close-btn" @click="closeModal">×</button>
        </div>
        <div class="modal-body">
          <div class="form-row">
            <div class="form-group">
              <label>Feature Code *</label>
              <input v-model="form.code" class="input-field" placeholder="*72" />
              <span v-if="pressedDuringCall" class="help-text">Pressed on the keypad during a call: * or #, then up to 7 more keys</span>
              <span v-else class="help-text">E.g., *72, *98, #123</span>
            </div>
            <div v-if="!pressedDuringCall || form.code_regex" class="form-group">
              <label>Regex Pattern (optional)</label>
              <input v-model="form.code_regex" class="input-field mono" placeholder="^\*72(\d+)$" />
              <span class="help-text">For codes with variable parts</span>
            </div>
          </div>
          <div v-if="numberClash" class="fn-warning">{{ numberClash }}</div>

          <div class="form-group">
            <label>Name *</label>
            <input v-model="form.name" class="input-field" placeholder="Call Forward Enable" />
          </div>

          <div class="form-group">
            <label>Description</label>
            <input v-model="form.description" class="input-field" placeholder="Enable call forwarding to a destination" />
          </div>

          <div class="form-row">
            <div class="form-group">
              <label>What it does *</label>
              <select :value="selectedKind" @change="selectKind($event.target.value)" class="input-field">
                <optgroup v-if="functions.length" label="Features">
                  <option v-for="fn in offeredFunctions" :key="fn.key" :value="'fn:' + fn.key">{{ fn.label }}</option>
                </optgroup>
                <optgroup label="Other actions">
                  <option v-for="action in legacyActionTypes" :key="action.value" :value="'action:' + action.value">
                    {{ action.label }}
                  </option>
                </optgroup>
              </select>
              <span v-if="selectedFunction" class="help-text">{{ selectedFunction.description }}</span>
            </div>
            <div class="form-group">
              <label>Order</label>
              <input v-model.number="form.order" type="number" class="input-field" placeholder="100" />
            </div>
          </div>

          <!-- Typed options of the selected feature -->
          <div v-if="selectedFunction" class="fn-options">
            <div v-if="selectedModuleOff" class="fn-warning">
              {{ selectedModuleOff }} is turned off for this tenant (Tenant Settings → Modules), so this code won't run until it's turned back on.
            </div>
            <div v-for="param in visibleParams" :key="param.key" class="form-group">
              <label>{{ param.label }}</label>
              <template v-if="param.type === 'enum'">
                <div class="choice-list">
                  <label v-for="opt in param.options" :key="opt.value" class="choice" :class="{ selected: form.params[param.key] === opt.value }">
                    <input type="radio" :name="'p-' + param.key" :value="opt.value" v-model="form.params[param.key]" />
                    <span class="choice-text">
                      <span class="choice-label">{{ opt.label }}</span>
                      <span v-if="opt.help" class="choice-help">{{ opt.help }}</span>
                    </span>
                  </label>
                </div>
              </template>
              <template v-else-if="param.type === 'connector'">
                <select v-model="form.params[param.key]" class="input-field">
                  <option value="" disabled>Choose a connector</option>
                  <option v-for="c in connectors" :key="c.id" :value="String(c.id)">{{ c.name }}{{ c.enabled ? '' : ' (off)' }} · {{ connectorHost(c) }}</option>
                </select>
                <span v-if="connectorsLoaded && !connectors.length" class="help-text">
                  This tenant has no connectors yet: add one under Integrations, then come back.
                </span>
              </template>
              <template v-else-if="param.type === 'own_number'">
                <select v-model="form.params[param.key]" class="input-field" :aria-label="param.label">
                  <option value="" disabled>Choose a number</option>
                  <option v-if="form.params[param.key] && numbersLoaded && !numbers.some(n => n.destination_number === form.params[param.key])" :value="form.params[param.key]">{{ formatPhoneNumber(form.params[param.key]) }} (no longer yours)</option>
                  <option v-for="n in numbers" :key="n.id" :value="n.destination_number">{{ formatPhoneNumber(n.destination_number) }}{{ n.description ? ` · ${n.description}` : '' }}</option>
                </select>
                <span v-if="numbersLoaded && !numbers.length" class="help-text">This tenant has no phone numbers yet.</span>
              </template>
              <CollectFields v-else-if="param.type === 'collect'" v-model="form.params[param.key]" />
              <textarea v-else-if="param.key === 'commands'" v-model="form.params[param.key]" class="input-field mono" rows="4"
                placeholder="answer&#10;playback ivr/ivr-welcome.wav&#10;transfer 1001 XML ${domain_name}"></textarea>
              <input v-else-if="param.type === 'text'" v-model="form.params[param.key]" class="input-field"
                :class="{ mono: ['path', 'request_key'].includes(param.key) }"
                :placeholder="textPlaceholders[param.key] || param.default || ''" />
              <input v-else v-model="form.params[param.key]" class="input-field mono"
                :inputmode="param.type === 'digits' ? 'numeric' : 'tel'" placeholder="1001" />
              <span v-if="param.help" class="help-text">{{ param.help }}</span>
            </div>
            <div v-if="needsCapture" class="fn-warning">
              {{ needsCapture }} is read from the digits dialled after the code, so set a regex pattern with a capture group,
              e.g. <code>{{ capturePatternExample }}</code>.
              <button v-if="form.code && !form.code_regex" type="button" class="btn-use" @click="form.code_regex = capturePatternExample">Use this pattern</button>
            </div>
          </div>

          <!-- Action-specific fields -->
          <div v-if="showActionData" class="form-group">
            <label>Action Data</label>
            <input v-model="form.action_data" class="input-field" :placeholder="getActionDataPlaceholder()" />
            <span class="help-text">{{ getActionDataHelp() }}</span>
          </div>

          <!-- Park-specific fields -->
          <div v-if="parkTimeoutShown" class="form-row">
            <div v-if="!form.function" class="form-group">
              <label>Park Lot Name</label>
              <input v-model="form.park_lot_name" class="input-field" placeholder="default" />
            </div>
            <div class="form-group">
              <label for="park-return">Send back after (seconds)</label>
              <input id="park-return" type="number" min="0" max="3600" class="input-field" :value="form.park_timeout || ''" placeholder="Tenant's setting" @input="form.park_timeout = Number($event.target.value) || 0" />
              <span class="help-text">A call nobody picks up rings whoever parked it. Empty follows Tenant Settings.</span>
            </div>
          </div>

          <!-- Webhook fields -->
          <div v-if="!form.function && form.action === 'webhook'" class="form-row">
            <div class="form-group flex-2">
              <label>Webhook URL</label>
              <input v-model="form.webhook_url" class="input-field" placeholder="https://example.com/hook" />
            </div>
            <div class="form-group">
              <label>Method</label>
              <select v-model="form.webhook_method" class="input-field">
                <option value="POST">POST</option>
                <option value="GET">GET</option>
              </select>
            </div>
          </div>

          <div class="form-row">
            <div class="form-group checkbox-group">
              <label class="checkbox-label">
                <input type="checkbox" v-model="form.enabled" />
                <span>Enabled</span>
              </label>
            </div>
            <div class="form-group checkbox-group" v-if="!form.function && form.action === 'park'">
              <label class="checkbox-label">
                <input type="checkbox" v-model="form.park_announce" />
                <span>Announce Slot Number</span>
              </label>
            </div>
          </div>
        </div>
        <div class="modal-footer">
          <button class="btn-secondary" @click="closeModal">Cancel</button>
          <button class="btn-primary" @click="saveCode" :disabled="saving">
            {{ saving ? 'Saving...' : (isEditing ? 'Update' : 'Create') }}
          </button>
        </div>
      </div>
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
import { ref, computed, onMounted, inject, watch } from 'vue'
import {
  Plus as PlusIcon, RefreshCw as RefreshCwIcon, Search as SearchIcon,
  Edit as EditIcon, Trash as TrashIcon, ToggleLeft as ToggleLeftIcon,
  ToggleRight as ToggleRightIcon, PhoneOff as PhoneOffIcon,
  Phone, Voicemail, BellOff, ArrowRightLeft, ParkingCircle, PhoneIncoming,
  Mic, Users, Webhook, Code, Settings, Package as PackageIcon,
  LogIn, LogOut, Video, Hash, AudioLines
} from 'lucide-vue-next'
import { featureCodesAPI, dialCodesAPI, tenantSettingsAPI, numbersAPI } from '../../services/api'
import CollectFields from '../../components/featurecodes/CollectFields.vue'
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
const showModal = ref(false)
const showDeleteModal = ref(false)
const showModulesPanel = ref(false)
const isEditing = ref(false)
const saving = ref(false)
const deleting = ref(false)
const deleteTarget = ref(null)
const togglingModule = ref(null)

const defaultForm = {
  code: '',
  code_regex: '',
  name: '',
  description: '',
  action: 'voicemail',
  function: 'voicemail.check',
  params: {},
  action_data: '',
  order: 100,
  enabled: true,
  park_lot_name: 'default',
  park_timeout: 0,
  park_announce: true,
  webhook_url: '',
  webhook_method: 'POST'
}

const form = ref({ ...defaultForm })
const editingId = ref(null)

// Warn while typing when the code (or its pattern) would take a number
// something else in the tenant already answers. Saving is refused too.
const numberClash = ref('')
let clashTimer = null
watch(() => [showModal.value, form.value.code, form.value.code_regex], ([open, code, regex]) => {
  clearTimeout(clashTimer)
  numberClash.value = ''
  if (!open || !code) return
  clashTimer = setTimeout(async () => {
    try {
      const params = { number: code, exclude_kind: 'feature_code' }
      if (regex) params.regex = regex
      if (editingId.value) params.exclude_id = editingId.value
      const res = await dialCodesAPI.check(params)
      const c = res.data?.conflicts?.[0]
      numberClash.value = c ? c.reason : ''
    } catch { /* a bad pattern is reported on save */ }
  }, 400)
})

const actionTypes = [
  { value: 'voicemail', label: 'Voicemail', icon: 'Voicemail' },
  { value: 'call_forward', label: 'Call Forward', icon: 'ArrowRightLeft' },
  { value: 'dnd', label: 'Do Not Disturb', icon: 'BellOff' },
  { value: 'call_flow_toggle', label: 'Call Flow Toggle', icon: 'Settings' },
  { value: 'caller_id_block', label: 'Hide Caller ID', icon: 'Phone' },
  { value: 'caller_id_show', label: 'Show Another Number', icon: 'Phone' },
  { value: 'call_return', label: 'Call Return', icon: 'PhoneIncoming' },
  { value: 'monitor', label: 'Call Monitoring', icon: 'Mic' },
  { value: 'park', label: 'Valet Park (Auto)', icon: 'ParkingCircle' },
  { value: 'park_slot', label: 'Park to Slot', icon: 'ParkingCircle' },
  { value: 'park_retrieve', label: 'Retrieve from Slot', icon: 'ParkingCircle' },
  { value: 'pickup', label: 'Call Pickup', icon: 'PhoneIncoming' },
  { value: 'intercom', label: 'Intercom', icon: 'Mic' },
  { value: 'page_group', label: 'Page Group', icon: 'Users' },
  { value: 'transfer', label: 'Transfer', icon: 'Phone' },
  { value: 'record', label: 'Recording', icon: 'Mic' },
  { value: 'speed_dial', label: 'Speed Dial', icon: 'Hash' },
  { value: 'queue_login', label: 'Agent Login', icon: 'LogIn' },
  { value: 'queue_logout', label: 'Agent Logout', icon: 'LogOut' },
  { value: 'conference', label: 'Conference', icon: 'Video' },
  { value: 'audio_test', label: 'Audio Test', icon: 'AudioLines' },
  { value: 'webhook', label: 'Webhook', icon: 'Webhook' },
  { value: 'lua', label: 'Lua Script', icon: 'Code' },
  { value: 'custom', label: 'Custom', icon: 'Settings' }
]

// Actions that a typed function now covers aren't offered as raw actions,
// except the one an untyped code being edited still has.
const legacyActionTypes = computed(() => {
  const covered = new Set(functions.value.map(f => f.action))
  return actionTypes.filter(a => !covered.has(a.value) || (!form.value.function && a.value === form.value.action))
})

const parkTimeoutShown = computed(() => form.value.function
  ? ['park.auto', 'park.slot'].includes(form.value.function)
  : ['park', 'park_slot'].includes(form.value.action))

const functionByKey = (key) => functions.value.find(f => f.key === key)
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

const paramVisible = (param, params) =>
  !param.show_when || Object.entries(param.show_when).every(([dep, vals]) => vals.includes(params[dep]))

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
      if (p.type === 'connector') return `To ${connectors.value.find(c => String(c.id) === v)?.name || 'connector ' + v}`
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

const showActionData = computed(() => {
  return !form.value.function && ['call_forward', 'transfer', 'lua', 'custom', 'pickup'].includes(form.value.action)
})

// The tenant's connectors, for request codes.
const connectors = ref([])
const connectorsLoaded = ref(false)
const connectorHost = (c) => { try { return new URL(c.url).host } catch { return c.url } }
const loadConnectors = async () => {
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

const loadData = async () => {
  loadConnectors()
  loadNumbers()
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
  if (mod.enabled && !window.confirm(
    `Remove the ${mod.label} codes? Any digits or options you changed on them are lost; turning the group back on restores the defaults.`
  )) {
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

const formatAction = (action) => {
  const type = actionTypes.find(t => t.value === action)
  return type?.label || action
}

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

const getActionDataPlaceholder = () => {
  const placeholders = {
    call_forward: 'enable or disable',
    transfer: '1001 XML default',
    lua: 'script_name.lua',
    custom: 'action1,action2',
    pickup: 'group or directed'
  }
  return placeholders[form.value.action] || ''
}

const getActionDataHelp = () => {
  const help = {
    call_forward: 'Set to "enable" or "disable" for toggle behavior',
    transfer: 'Extension Context Profile format',
    lua: 'Name of Lua script to execute',
    pickup: '"group" for group pickup, or leave empty for directed'
  }
  return help[form.value.action] || ''
}

const openCreateModal = () => {
  form.value = { ...defaultForm, params: {} }
  const fn = functionByKey(defaultForm.function)
  if (fn) form.value.params = defaultParams(fn)
  else form.value.function = ''
  isEditing.value = false
  editingId.value = null
  showModal.value = true
}

const openEditModal = (code) => {
  form.value = { ...code, function: code.function || '', params: { ...(code.params || {}) } }
  isEditing.value = true
  editingId.value = code.id
  showModal.value = true
}

const closeModal = () => {
  showModal.value = false
  form.value = { ...defaultForm, params: {} }
}

const saveCode = async () => {
  if (!form.value.code || !form.value.name || !form.value.action) {
    toast.error('Please fill in required fields')
    return
  }

  saving.value = true
  try {
    if (isEditing.value) {
      await featureCodesAPI.update(editingId.value, form.value)
      toast.success('Feature code updated')
    } else {
      await featureCodesAPI.create(form.value)
      toast.success('Feature code created')
    }
    closeModal()
    loadData()
  } catch (error) {
    toast.error(error.message || 'Failed to save feature code')
  } finally {
    saving.value = false
  }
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
.btn-use { display: block; margin-top: 8px; padding: 6px 12px; border: 1px solid var(--border-color); border-radius: 6px; background: white; color: var(--text-primary); font-size: 12px; font-weight: 500; cursor: pointer; }
.param-summary { display: block; margin-top: 4px; font-size: 12px; color: var(--text-muted); }
.module-off { display: inline-block; margin-top: 4px; padding: 1px 6px; border-radius: 4px; font-size: 11px; background: #fef3c7; color: #92400e; }
.fn-options { border: 1px solid var(--border-color); border-radius: 8px; padding: 12px 14px; margin-bottom: 14px; background: #f8fafc; }
.fn-warning { font-size: 12px; color: #92400e; background: #fef3c7; border-radius: 6px; padding: 8px 10px; margin-bottom: 10px; }
.choice-list { display: flex; flex-direction: column; gap: 6px; }
.fn-options .form-group label.choice { display: flex; flex-direction: row; align-items: flex-start; gap: 8px; margin: 0; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; background: white; cursor: pointer; text-transform: none; letter-spacing: normal; font-weight: 400; color: var(--text-primary); }
.fn-options .form-group label.choice.selected { border-color: var(--primary-color); background: #f0f9ff; }
.fn-options .choice input { width: auto; margin-top: 2px; flex: none; }
.choice-text { display: flex; flex-direction: column; }
.choice-label { font-size: 13px; font-weight: 500; }
.choice-help { font-size: 12px; color: var(--text-muted); }
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 20px; }
.header-content h2 { margin: 0 0 4px; }
.header-actions { display: flex; gap: 8px; }
.btn-primary, .btn-secondary, .btn-danger { display: flex; align-items: center; gap: 6px; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-danger { background: #dc2626; color: white; }
.btn-icon { width: 14px; height: 14px; }
.spin { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }

.stats-row { display: flex; gap: 16px; margin-bottom: 20px; }
.stat-card { flex: 1; background: white; border: 1px solid var(--border-color); border-radius: 8px; padding: 16px; text-align: center; }
.stat-card.highlight { border-color: var(--primary-color); background: #f0f9ff; }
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

.scope-badge { padding: 4px 8px; border-radius: 4px; font-size: 10px; font-weight: 700; text-transform: uppercase; }
.scope-badge.global { background: #dbeafe; color: #1d4ed8; }
.scope-badge.tenant { background: #f1f5f9; color: #475569; }

.status-badge { padding: 4px 8px; border-radius: 4px; font-size: 10px; font-weight: 700; }
.status-badge.enabled { background: #dcfce7; color: #16a34a; }
.status-badge.disabled { background: #f1f5f9; color: #94a3b8; }

.actions-cell { display: flex; gap: 4px; }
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
.modal-card.modal-lg { max-width: 640px; }
.modal-card.modal-sm { max-width: 400px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header.danger { background: #fef2f2; border-bottom-color: #fecaca; }
.modal-header.danger h3 { color: #dc2626; }
.modal-header h3 { margin: 0; font-size: 16px; }
.close-btn { width: 28px; height: 28px; border: none; background: #f1f5f9; border-radius: 6px; font-size: 18px; cursor: pointer; }
.modal-body { padding: 20px; max-height: 60vh; overflow-y: auto; }
.modal-footer { display: flex; justify-content: flex-end; gap: 10px; padding: 16px 20px; border-top: 1px solid var(--border-color); }
.form-group { margin-bottom: 16px; }
.form-group label { display: block; font-size: 11px; font-weight: 600; text-transform: uppercase; color: var(--text-muted); margin-bottom: 6px; }
.form-row { display: flex; gap: 12px; }
.form-row .form-group { flex: 1; }
.form-row .form-group.flex-2 { flex: 2; }
.input-field { width: 100%; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; box-sizing: border-box; }
.input-field.mono { font-family: monospace; }
.help-text { font-size: 11px; color: var(--text-muted); margin-top: 4px; display: block; }
.checkbox-group { display: flex; align-items: center; }
.checkbox-label { display: flex; align-items: center; gap: 8px; cursor: pointer; font-size: 13px; }
.checkbox-label input { width: 16px; height: 16px; }
</style>
