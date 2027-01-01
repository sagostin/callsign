<template>
  <div class="view-header">
    <div class="header-content">
      <h2>System Routing</h2>
      <p class="text-muted text-sm">How calls go out to your carriers, for every tenant, and what happens to calls no number takes. The numbers themselves are under <router-link to="/system/numbers">Numbers</router-link>.</p>
    </div>
    <div class="header-actions">
      <button class="btn-secondary" @click="recalculateOrder" v-if="activeTab === 'inbound'">
        <RefreshCwIcon class="btn-icon" /> Recalculate Order
      </button>
      <button class="btn-primary" v-if="activeTab === 'inbound'" @click="showInboundModal = true">+ Global Inbound</button>
    </div>
  </div>

  <!-- Stats Row -->
  <div class="stats-row">
    <div class="stat-card">
      <div class="stat-value">{{ inboundRoutes.length }}</div>
      <div class="stat-label">Inbound Routes</div>
    </div>
    <div class="stat-card">
      <div class="stat-value">{{ carrierCount ?? '–' }}</div>
      <div class="stat-label">Carrier Routes</div>
    </div>
    <div class="stat-card">
      <div class="stat-value">{{ enabledRoutesCount }}</div>
      <div class="stat-label">Own entries switched on</div>
    </div>
  </div>

  <div class="tabs">
    <button class="tab" :class="{ active: activeTab === 'inbound' }" @click="activeTab = 'inbound'">Global Inbound</button>
    <button class="tab" :class="{ active: activeTab === 'outbound' }" @click="activeTab = 'outbound'">Outbound</button>
    <button class="tab" :class="{ active: activeTab === 'emergency' }" @click="activeTab = 'emergency'">Emergency</button>
    <button class="tab" :class="{ active: activeTab === 'lists' }" @click="activeTab = 'lists'">Number Lists</button>
  </div>

  <div v-if="activeTab === 'lists'" class="tab-content"><NumberLists provider /></div>

  <!-- INBOUND ROUTES TAB -->
  <div class="tab-content" v-if="activeTab === 'inbound'">
    <div class="route-help">
      <InfoIcon class="help-icon" />
      <span>These take calls to numbers no tenant has. The first one that matches is used.</span>
    </div>

    <div class="routes-list">
      <div class="route-card" v-for="(route, idx) in inboundRoutes" :key="route.id" 
        :class="{ disabled: !route.enabled, dragging: dragIndex === idx && dragType === 'inbound', dragover: dragOverIndex === idx && dragType === 'inbound' }"
        draggable="true"
        @dragstart="onDragStart($event, idx, 'inbound')"
        @dragover.prevent="onDragOver($event, idx, 'inbound')"
        @dragleave="onDragLeave()"
        @drop="onDrop($event, idx, 'inbound')"
        @dragend="onDragEnd()">
        <div class="route-handle">
          <GripVerticalIcon class="grip-icon" />
          <span class="route-order">{{ idx + 1 }}</span>
        </div>
        
        <div class="route-main">
          <div class="route-name-row">
            <h4>{{ route.name }}</h4>
            <div class="route-badges">
              <span class="badge context">{{ route.context }}</span>
            </div>
          </div>
          
          <div class="route-conditions">
            <div class="condition" v-for="(cond, i) in route.conditions" :key="i">
              <span class="cond-var">{{ cond.variable }}</span>
              <span class="cond-op">{{ cond.operator }}</span>
              <span class="cond-val font-mono">{{ cond.value }}</span>
            </div>
          </div>
          
          <div class="route-actions-display">
            <ArrowRightIcon class="arrow-icon" />
            <div class="action-chain">
              <span class="action-item" v-for="(act, i) in route.actions" :key="i">
                <span class="action-app">{{ act.app }}</span>
                <span class="action-data" v-if="act.data">{{ act.data }}</span>
              </span>
            </div>
          </div>
        </div>

        <div class="route-controls">
          <label class="switch small">
            <input type="checkbox" v-model="route.enabled" :aria-label="`${route.name} is on`" @change="switchOn(route, () => systemAPI.updateDialplan(route.id, { enabled: route.enabled }))">
            <span class="slider round"></span>
          </label>
          <button :aria-label="`Edit ${route.name}`" class="btn-icon" @click="editInboundRoute(route)"><EditIcon class="icon-sm" /></button>
          <button :aria-label="`Delete ${route.name}`" class="btn-icon" @click="deleteInboundRoute(route)"><TrashIcon class="icon-sm text-bad" /></button>
        </div>
      </div>
      <p v-if="!inboundRoutes.length" class="no-routes">No global inbound routes. Most servers need none: a number under Numbers already takes its calls to its tenant.</p>
    </div>
  </div>

  <!-- EMERGENCY TAB -->
  <div class="tab-content" v-else-if="activeTab === 'emergency'">
    <EmergencyRoutes />
  </div>

  <!-- OUTBOUND ROUTES TAB -->
  <div class="tab-content" v-else-if="activeTab === 'outbound'">
    <CarrierRoutes @count="carrierCount = $event" />

    <details class="raw-outbound" :open="rawOpen" @toggle="rawOpen = $event.target.open">
      <summary>Advanced: raw dialplan entries ({{ outboundRoutes.length }})</summary>
      <div class="route-help">
        <InfoIcon class="help-icon" />
        <span>Hand-written dialplan entries, run in every tenant's dialplan. Prefer carrier routes above: these skip the prefix checks and failover. Calls are still held to each extension's call permissions.</span>
        <button class="btn-secondary btn-sm" style="margin-left:auto" @click="showOutboundModal = true">+ Raw entry</button>
      </div>
    <div class="routes-list">
      <div class="route-card" v-for="(route, idx) in outboundRoutes" :key="route.id"
        :class="{ disabled: !route.enabled, dragging: dragIndex === idx && dragType === 'outbound', dragover: dragOverIndex === idx && dragType === 'outbound' }"
        draggable="true"
        @dragstart="onDragStart($event, idx, 'outbound')"
        @dragover.prevent="onDragOver($event, idx, 'outbound')"
        @dragleave="onDragLeave()"
        @drop="onDrop($event, idx, 'outbound')"
        @dragend="onDragEnd()">
        <div class="route-handle">
          <GripVerticalIcon class="grip-icon" />
          <span class="route-order">{{ idx + 1 }}</span>
        </div>
        
        <div class="route-main">
          <div class="route-name-row">
            <h4>{{ route.name }}</h4>
            <div class="route-badges">
              <span class="badge gateway">{{ route.gateway }}</span>
              <span class="badge intl" v-if="route.international">International</span>
            </div>
          </div>
          
          <div class="route-pattern">
            <span class="pattern-label">Pattern:</span>
            <code class="pattern-regex">{{ route.pattern }}</code>
            <span class="pattern-desc" v-if="route.description">{{ route.description }}</span>
          </div>
          
          <div class="route-transforms" v-if="route.prepend || route.strip">
            <span class="transform" v-if="route.strip">Strip: {{ route.strip }} digits</span>
            <span class="transform" v-if="route.prepend">Prepend: {{ route.prepend }}</span>
          </div>
        </div>

        <div class="route-controls">
          <label class="switch small">
            <input type="checkbox" v-model="route.enabled" :aria-label="`${route.name} is on`" @change="switchOn(route, () => systemAPI.updateDialplan(route.id, { enabled: route.enabled }))">
            <span class="slider round"></span>
          </label>
          <button :aria-label="`Edit ${route.name}`" class="btn-icon" @click="editOutboundRoute(route)"><EditIcon class="icon-sm" /></button>
          <button :aria-label="`Delete ${route.name}`" class="btn-icon" @click="deleteOutboundRoute(route)"><TrashIcon class="icon-sm text-bad" /></button>
        </div>
      </div>
    </div>
  </details>
  </div>

  <!-- INBOUND ROUTE MODAL -->
  <div v-if="showInboundModal" class="modal-overlay" @click.self="showInboundModal = false">
    <div class="modal-card large">
      <div class="modal-header">
        <h3>{{ editingInbound ? 'Edit Global Inbound Route' : 'New Global Inbound Route' }}</h3>
        <button aria-label="Close" class="btn-icon" @click="showInboundModal = false"><XIcon class="icon-sm" /></button>
      </div>
      
      <div class="modal-body">
        <div class="form-row">
          <div class="form-group flex-2">
            <label for="system-routes-route-name">Route Name</label>
            <input id="system-routes-route-name" v-model="inboundForm.name" class="input-field" placeholder="e.g. Carrier Handover">
          </div>
          <div class="form-group">
            <label for="system-routes-context">Context</label>
            <input id="system-routes-context" v-model="inboundForm.context" class="input-field code" placeholder="public">
          </div>
        </div>

        <div class="divider"></div>

        <div class="form-section">
          <div class="section-header">
            <h4>Conditions</h4>
            <button class="btn-small" @click="addInboundCondition">+ Add Condition</button>
          </div>
          
          <div class="conditions-editor">
            <div class="condition-row" v-for="(cond, i) in inboundForm.conditions" :key="i">
              <select v-model="cond.variable" class="input-field">
                <option value="destination_number">destination_number</option>
                <option value="caller_id_number">caller_id_number</option>
                <option value="network_addr">network_addr</option>
                <option value="sip_user_agent">sip_user_agent</option>
              </select>
              <select v-model="cond.operator" class="input-field small">
                <option value="=~">matches regex</option>
                <option value="==">equals</option>
                <option value="!=">not equals</option>
              </select>
              <input v-model="cond.value" class="input-field code" placeholder="^\\+?1?(\\d{10})$">
              <button :aria-label="`Remove condition ${i + 1}`" class="btn-icon" @click="removeInboundCondition(i)"><XIcon class="icon-sm" /></button>
            </div>
          </div>
        </div>

        <div class="divider"></div>

        <div class="form-section">
          <div class="section-header">
            <h4>Actions</h4>
            <button class="btn-small" @click="addInboundAction">+ Add Action</button>
          </div>
          
          <div class="actions-editor">
            <div class="action-row" v-for="(act, i) in inboundForm.actions" :key="i">
              <select v-model="act.app" class="input-field">
                <optgroup label="Routing">
                  <option value="transfer">transfer</option>
                  <option value="bridge">bridge</option>
                </optgroup>
                <optgroup label="System">
                  <option value="log">log</option>
                  <option value="info">info</option>
                  <option value="system">system (exec)</option>
                </optgroup>
              </select>
              <input v-model="act.data" class="input-field flex-2" placeholder="application data">
              <button :aria-label="`Remove action ${i + 1}`" class="btn-icon" @click="removeInboundAction(i)"><XIcon class="icon-sm" /></button>
            </div>
          </div>
        </div>
      </div>

      <div class="modal-actions">
        <button class="btn-secondary" @click="showInboundModal = false">Cancel</button>
        <button class="btn-primary" @click="saveInboundRoute" :disabled="!inboundForm.name">Save Route</button>
      </div>
    </div>
  </div>

  <!-- OUTBOUND ROUTE MODAL -->
  <div v-if="showOutboundModal" class="modal-overlay" @click.self="showOutboundModal = false">
    <div class="modal-card">
      <div class="modal-header">
        <h3>{{ editingOutbound ? 'Edit Global Outbound Route' : 'New Global Outbound Route' }}</h3>
        <button aria-label="Close" class="btn-icon" @click="showOutboundModal = false"><XIcon class="icon-sm" /></button>
      </div>
      
      <div class="modal-body">
        <div class="form-group">
          <label for="system-routes-route-name-2">Route Name</label>
          <input id="system-routes-route-name-2" v-model="outboundForm.name" class="input-field" placeholder="e.g. Emergency Override">
        </div>

        <div class="form-group">
          <label for="system-routes-pattern">Pattern (Regex)</label>
          <input id="system-routes-pattern" v-model="outboundForm.pattern" class="input-field code" placeholder="^911$">
          <span class="help-text">Global regex match on dialed digits.</span>
        </div>

        <div class="form-row">
          <div class="form-group">
            <label for="system-routes-strip-digits">Strip Digits</label>
            <input id="system-routes-strip-digits" type="number" v-model="outboundForm.strip" class="input-field" placeholder="0">
          </div>
          <div class="form-group">
            <label for="system-routes-prepend">Prepend</label>
            <input id="system-routes-prepend" v-model="outboundForm.prepend" class="input-field code" placeholder="">
          </div>
        </div>

        <div class="form-group">
          <label for="system-routes-trunk">Trunk</label>
          <select id="system-routes-trunk" v-model="outboundForm.gateway" class="input-field">
            <option value="">Choose a trunk…</option>
            <option v-for="gw in gateways" :key="gw.id" :value="gw.gateway_name">{{ gw.name || gw.gateway_name }}</option>
          </select>
        </div>

        <div class="checkbox-group">
          <label class="checkbox-row">
            <input type="checkbox" v-model="outboundForm.continue">
            <span>Continue to tenant routes on failure</span>
          </label>
        </div>
      </div>

      <div class="modal-actions">
        <button class="btn-secondary" @click="showOutboundModal = false">Cancel</button>
        <button class="btn-primary" @click="saveOutboundRoute" :disabled="!outboundForm.name || !outboundForm.pattern">Save Route</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, inject } from 'vue'
const rawOpen = ref(false)
const carrierCount = ref(null)
import { 
  Info as InfoIcon, GripVertical as GripVerticalIcon,
  ArrowRight as ArrowRightIcon, Edit as EditIcon,
  Trash2 as TrashIcon, X as XIcon, RefreshCw as RefreshCwIcon
} from 'lucide-vue-next'
import { systemAPI } from '../../services/api'
import CarrierRoutes from '../../components/system/CarrierRoutes.vue'
import NumberLists from '@/components/routing/NumberLists.vue'
import EmergencyRoutes from '../../components/system/EmergencyRoutes.vue'

const toast = inject('toast', null)

const activeTab = ref('inbound')

// Drag and Drop State
const dragIndex = ref(null)
const dragOverIndex = ref(null)
const dragType = ref(null)

const onDragStart = (e, idx, type) => {
  dragIndex.value = idx
  dragType.value = type
  e.dataTransfer.effectAllowed = 'move'
}

const onDragOver = (e, idx, type) => {
  if (dragType.value !== type) return
  dragOverIndex.value = idx
  e.dataTransfer.dropEffect = 'move'
}

const onDragLeave = () => {
  dragOverIndex.value = null
}

const onDrop = (e, idx, type) => {
  if (dragType.value !== type || dragIndex.value === null) return
  
  const routes = type === 'inbound' ? inboundRoutes : outboundRoutes
  const fromIdx = dragIndex.value
  const toIdx = idx
  
  if (fromIdx !== toIdx) {
    const item = routes.value.splice(fromIdx, 1)[0]
    routes.value.splice(toIdx, 0, item)
  }
  
  dragIndex.value = null
  dragOverIndex.value = null
  dragType.value = null
}

const onDragEnd = () => {
  dragIndex.value = null
  dragOverIndex.value = null
  dragType.value = null
}

// An on/off switch in a list saves at once, and goes back if that fails.
const switchOn = async (item, save) => {
  try {
    await save()
  } catch (e) {
    item.enabled = !item.enabled
    toast?.error(e.message, `${item.name} couldn't be turned ${item.enabled ? 'off' : 'on'}`)
  }
}

// Computed: Total enabled routes
const enabledRoutesCount = computed(() => {
  const inEnabled = inboundRoutes.value.filter(r => r.enabled).length
  const outEnabled = outboundRoutes.value.filter(r => r.enabled).length
  return inEnabled + outEnabled
})

// Auto-recalculate dialplan order based on specificity
const recalculateOrder = async () => {
  // Sort by specificity: exact matches first, then prefixes, then wildcards
  const sortBySpecificity = (routes) => {
    return [...routes].sort((a, b) => {
      const aPattern = a.conditions?.[0]?.value || ''
      const bPattern = b.conditions?.[0]?.value || ''
      const aIsExact = !aPattern.includes('*') && !aPattern.includes('.')
      const bIsExact = !bPattern.includes('*') && !bPattern.includes('.')
      if (aIsExact && !bIsExact) return -1
      if (!aIsExact && bIsExact) return 1
      return bPattern.length - aPattern.length
    })
  }
  
  inboundRoutes.value = sortBySpecificity(inboundRoutes.value)
  outboundRoutes.value = sortBySpecificity(outboundRoutes.value)

  // Persist the new order to the backend
  try {
    const allRoutes = [...inboundRoutes.value, ...outboundRoutes.value]
    for (let i = 0; i < allRoutes.length; i++) {
      const route = allRoutes[i]
      if (route.id) {
        await systemAPI.updateDialplan(route.id, { dialplan_order: (i + 1) * 10 })
      }
    }
  } catch (e) {
    console.error('Failed to persist route order', e)
  }
}

// Inbound Routes (Global)
const showInboundModal = ref(false)
const editingInbound = ref(false)
const inboundForm = ref({
  dialplan_name: '',
  dialplan_context: 'public',
  enabled: true,
  details: [{ detail_type: 'condition', condition_field: 'destination_number', condition_expression: '', condition_expression_type: 'regex', condition_break: 'on-false' }, { detail_type: 'action', action_application: 'transfer', action_data: '' }]
})

const inboundRoutes = ref([])
const outboundRoutes = ref([])

const loadRoutes = async () => {
  try {
    const response = await systemAPI.listDialplans()
    const allRoutes = response.data || []
    
    // Map API format to UI format if needed, but lets try to align them
    // UI expects: name, context, enabled, conditions[], actions[]
    // API returns: Dialplan { Details: [] }
    
    // Helper to map DB model to UI model
    const mapRoute = (r) => {
      const conditions = r.Details.filter(d => d.detail_type === 'condition').map(d => ({
        variable: d.condition_field,
        operator: d.condition_expression_type === 'regex' ? '=~' : (d.condition_expression_type === 'negate' ? '!=' : '=='), // simplified assumptions for now
        value: d.condition_expression
      }))
      const actions = r.Details.filter(d => d.detail_type === 'action').map(d => ({
        app: d.action_application,
        data: d.action_data
      }))
      // If no conditions/actions found (e.g. empty), provide defaults
      if (conditions.length === 0) conditions.push({ variable: 'destination_number', operator: '=~', value: '' })
      if (actions.length === 0) actions.push({ app: 'transfer', data: '' })

      return {
        id: r.id,
        uuid: r.uuid,
        name: r.dialplan_name,
        context: r.dialplan_context,
        enabled: r.enabled,
        conditions,
        actions,
        // Keep original for updates
        _original: r
      }
    }

    inboundRoutes.value = allRoutes.filter(r => r.dialplan_context === 'public').map(mapRoute)
    outboundRoutes.value = allRoutes.filter(r => r.dialplan_context !== 'public').map(mapRoute)

  } catch (e) {
    console.error('Failed to load system routes', e)
  }
}

const addInboundCondition = () => inboundForm.value.details.push({ detail_type: 'condition', condition_field: 'destination_number', condition_expression: '', condition_expression_type: 'regex', condition_break: 'on-false' })
const removeInboundCondition = (i) => {
  const indexToRemove = inboundForm.value.details.findIndex(d => d.detail_type === 'condition' && inboundForm.value.details.indexOf(d) === i);
  if (indexToRemove !== -1) {
    inboundForm.value.details.splice(indexToRemove, 1);
  }
}
const addInboundAction = () => inboundForm.value.details.push({ detail_type: 'action', action_application: 'log', action_data: 'INFO' })
const removeInboundAction = (i) => {
  const indexToRemove = inboundForm.value.details.findIndex(d => d.detail_type === 'action' && inboundForm.value.details.indexOf(d) === i);
  if (indexToRemove !== -1) {
    inboundForm.value.details.splice(indexToRemove, 1);
  }
}

const editInboundRoute = (route) => {
  // Map UI object back to Form object (which should match API model structure ideally)
  const details = []
  route.conditions.forEach(c => details.push({ 
    detail_type: 'condition', 
    condition_field: c.variable, 
    condition_expression: c.value, 
    condition_expression_type: c.operator === '=~' ? 'regex' : (c.operator === '!=' ? 'negate' : 'exact'),
    condition_break: 'on-false' 
  }))
  route.actions.forEach(a => details.push({ 
    detail_type: 'action', 
    action_application: a.app, 
    action_data: a.data 
  }))

  inboundForm.value = {
    id: route.id,
    dialplan_name: route.name,
    dialplan_context: route.context,
    enabled: route.enabled,
    details: details
  }
  editingInbound.value = true
  showInboundModal.value = true
}

const deleteInboundRoute = async (route) => {
  if (await askFirst(`Delete global route "${route.name}"?`, 'Delete')) {
    try {
      await systemAPI.deleteDialplan(route.id)
      await loadRoutes()
    } catch (e) {
      console.error(e)
      toast?.error(e.message, "The route couldn't be deleted")
    }
  }
}

const saveInboundRoute = async () => {
    try {
        const payload = {
            dialplan_name: inboundForm.value.dialplan_name,
            dialplan_context: inboundForm.value.dialplan_context,
            enabled: inboundForm.value.enabled,
            details: inboundForm.value.details.map((d, i) => ({ ...d, detail_order: (i+1)*10 }))
        }

        if (editingInbound.value) {
            await systemAPI.updateDialplan(inboundForm.value.id, payload)
        } else {
            await systemAPI.createDialplan(payload)
        }
        await loadRoutes()
        showInboundModal.value = false
        editingInbound.value = false
        inboundForm.value = { dialplan_name: '', dialplan_context: 'public', enabled: true, details: [{ detail_type: 'condition', condition_field: 'destination_number', condition_expression: '', condition_expression_type: 'regex', condition_break: 'on-false' }, { detail_type: 'action', action_application: 'transfer', action_data: '' }] }
    } catch (e) {
        console.error(e)
        toast?.error(e.message, "The route couldn't be saved")
    }
}

// Outbound Routes (Global)
const showOutboundModal = ref(false)
const editingOutbound = ref(false)
const outboundForm = ref({ name: '', dialplan_context: 'default', enabled: true, pattern: '', strip: 0, prepend: '', gateway: '', continue: true, details: [] })
// Helper for outbound simplified UI (Pattern, Strip, Prepend, Gateway) -> Dialplan Details
// This logic is complex because 'outbound' UI is an abstraction over raw dialplan conditions/actions.
// For now, I'll stick to a simpler implementation or reuse the raw editor if the UI allows.
// Looking at the code, `SystemRoutes.vue` has a specific outbound modal with pattern/strip/prepend/gateway fields.
// I need to map these to Dialplan Details on save, and map back on edit.

const gateways = ref([])

const loadGateways = async () => {
  try {
    const response = await systemAPI.listGateways()
    gateways.value = response.data || []
  } catch (e) {
    console.error('Failed to load gateways', e)
  }
}

const editOutboundRoute = (route) => {
    // Reverse-map from dialplan conditions/actions to simplified outbound form
    const conds = route.conditions || []
    const acts = route.actions || []
    
    // Extract pattern from first condition
    const pattern = conds.length > 0 ? conds[0].value : ''
    
    // Extract gateway, strip, prepend from the bridge action
    let gateway = ''
    let strip = 0
    let prepend = ''
    let continueOnFail = true
    
    const bridgeAction = acts.find(a => a.app === 'bridge')
    if (bridgeAction && bridgeAction.data) {
        // Parse bridge string: sofia/gateway/NAME/PREPEND$1
        const gwMatch = bridgeAction.data.match(/sofia\/gateway\/([^\/]+)/)
        if (gwMatch) gateway = gwMatch[1]
    }
    
    // Look for set actions for strip/prepend
    acts.forEach(a => {
        if (a.app === 'set' && a.data) {
            if (a.data.includes('effective_caller_id')) return
            if (a.data.startsWith('sip_h_X-Prepend=')) prepend = a.data.split('=')[1] || ''
        }
    })
    
    // Check for strip_digits condition data
    conds.forEach(c => {
        if (c.variable === 'strip_digits' && c.value) {
            strip = parseInt(c.value) || 0
        }
    })
    
    outboundForm.value = {
        id: route.id,
        name: route.name,
        pattern: pattern,
        strip: strip,
        prepend: prepend,
        gateway: gateway,
        continue: continueOnFail,
        enabled: route.enabled
    }
    editingOutbound.value = true
    showOutboundModal.value = true
}

const deleteOutboundRoute = async (route) => {
    if (await askFirst(`Delete global route "${route.name}"?`, 'Delete')) {
        try {
            await systemAPI.deleteDialplan(route.id)
            await loadRoutes()
        } catch (e) {
            console.error(e)
        }
    }
}

const saveOutboundRoute = async () => {
    try {
        const form = outboundForm.value
        
        // Build dialplan details from simplified form
        const details = []
        
        // Condition: destination_number matches pattern
        details.push({
            detail_type: 'condition',
            condition_field: 'destination_number',
            condition_expression: form.pattern,
            condition_expression_type: 'regex',
            condition_break: 'on-false',
            detail_order: 10
        })
        
        // Action: set strip digits if needed
        if (form.strip && parseInt(form.strip) > 0) {
            details.push({
                detail_type: 'action',
                action_application: 'set',
                action_data: `effective_caller_id_number=\${caller_id_number:${form.strip}}`,
                detail_order: 20
            })
        }
        
        // Action: bridge to gateway
        let bridgeStr = `sofia/gateway/${form.gateway}/`
        if (form.prepend) bridgeStr += form.prepend
        bridgeStr += '$1'
        
        details.push({
            detail_type: 'action',
            action_application: 'bridge',
            action_data: bridgeStr,
            detail_order: 30
        })
        
        // Set continue on fail
        if (form.continue) {
            details.splice(details.length - 1, 0, {
                detail_type: 'action',
                action_application: 'set',
                action_data: 'continue_on_fail=true',
                detail_order: 25
            })
        }
        
        const payload = {
            dialplan_name: form.name,
            dialplan_context: 'default',
            enabled: form.enabled !== false,
            details: details
        }
        
        if (editingOutbound.value && form.id) {
            await systemAPI.updateDialplan(form.id, payload)
        } else {
            await systemAPI.createDialplan(payload)
        }
        
        await loadRoutes()
        showOutboundModal.value = false
        editingOutbound.value = false
        outboundForm.value = { name: '', pattern: '', strip: 0, prepend: '', gateway: '', continue: true, enabled: true }
    } catch (e) {
        console.error(e)
        toast?.error(e.message, "The outbound route couldn't be saved")
    }
}

// Initial Load
onMounted(() => {
  loadRoutes()
  loadGateways()
  systemAPI.listOutboundRoutes()
    .then((res) => { const d = res.data?.data ?? res.data; if (Array.isArray(d)) carrierCount.value = d.length })
    .catch(() => {})
})
</script>

<style scoped>
.no-routes { margin: 0; padding: 32px 20px; text-align: center; font-size: 13px; color: var(--text-muted); }
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }
.header-actions { display: flex; gap: 8px; }

/* Tabs */
.tabs { display: flex; gap: 2px; border-bottom: 1px solid var(--border-color); }
.tab { padding: 8px 16px; background: transparent; border: 1px solid transparent; border-bottom: none; cursor: pointer; font-size: 13px; font-weight: 500; color: var(--text-muted); border-radius: 4px 4px 0 0; }
.tab.active { background: white; border-color: var(--border-color); color: var(--primary-color); margin-bottom: -1px; }
.tab-content { background: white; border: 1px solid var(--border-color); border-top: none; padding: 20px; border-radius: 0 0 var(--radius-md) var(--radius-md); }

/* Route Help */
.route-help { display: flex; align-items: center; gap: 8px; padding: 12px; background: #eff6ff; border-radius: var(--radius-sm); margin-bottom: 16px; color: #1e40af; font-size: 13px; }
.help-icon { width: 16px; height: 16px; }

/* Routes List */
.routes-list { display: flex; flex-direction: column; gap: 12px; }
.route-card { display: flex; gap: 16px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; align-items: flex-start; }
.route-card.disabled { opacity: 0.5; background: var(--bg-app); }

.route-handle { display: flex; flex-direction: column; align-items: center; gap: 4px; color: var(--text-muted); cursor: grab; }
.route-handle:active { cursor: grabbing; }
.grip-icon { width: 16px; height: 16px; }

/* Drag and Drop States */
.route-card.dragging { opacity: 0.5; background: #e0e7ff; border-style: dashed; }
.route-card.dragover { border-color: var(--primary-color); border-width: 2px; background: #eff6ff; }
.route-order { font-size: 11px; font-weight: 700; background: var(--bg-app); padding: 2px 6px; border-radius: 3px; }

.route-main { flex: 1; }
.route-name-row { display: flex; align-items: center; gap: 12px; margin-bottom: 8px; }
.route-name-row h4 { font-size: 14px; font-weight: 600; margin: 0; }

.route-badges { display: flex; gap: 6px; }
.badge { font-size: 10px; padding: 2px 6px; border-radius: 3px; font-weight: 600; display: flex; align-items: center; gap: 4px; }
.badge.context { background: #f3e8ff; color: #7c3aed; }
.badge.gateway { background: #dbeafe; color: #1d4ed8; }
.badge.intl { background: #fee2e2; color: #dc2626; }

.route-conditions { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 8px; }
.condition { display: flex; align-items: center; gap: 4px; font-size: 12px; background: var(--bg-app); padding: 4px 8px; border-radius: 4px; }
.cond-var { color: #7c3aed; font-weight: 500; }
.cond-op { color: var(--text-muted); }
.cond-val { color: #059669; }

.route-actions-display { display: flex; align-items: center; gap: 8px; }
.arrow-icon { width: 16px; height: 16px; color: var(--text-muted); }
.action-chain { display: flex; flex-wrap: wrap; gap: 6px; }
.action-item { display: flex; gap: 4px; font-size: 12px; background: #ecfdf5; padding: 4px 8px; border-radius: 4px; }
.action-app { color: #059669; font-weight: 600; }
.action-data { color: var(--text-main); font-family: monospace; font-size: 11px; }

.route-pattern { display: flex; align-items: center; gap: 8px; margin-bottom: 6px; }
.pattern-label { font-size: 11px; color: var(--text-muted); }
.pattern-regex { background: #1e293b; color: #22d3ee; padding: 4px 8px; border-radius: 4px; font-size: 12px; }
.pattern-desc { font-size: 12px; color: var(--text-muted); }

.route-transforms { display: flex; gap: 12px; }
.transform { font-size: 11px; color: var(--text-muted); }

.route-controls { display: flex; align-items: center; gap: 8px; }

/* Settings Panel */

/* Buttons & Inputs (Shared with Routing.vue) */
.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; font-size: var(--text-sm); cursor: pointer; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm); font-size: var(--text-sm); font-weight: 500; color: var(--text-main); cursor: pointer; }
.btn-small { font-size: 11px; padding: 4px 8px; border: 1px solid var(--border-color); background: white; border-radius: 4px; cursor: pointer; }
.btn-icon { background: none; border: none; cursor: pointer; color: var(--text-muted); padding: 4px; }
.btn-icon:hover { color: var(--text-primary); }
.icon-sm { width: 16px; height: 16px; }
.text-bad { color: var(--status-bad); }

.form-group { display: flex; flex-direction: column; gap: 6px; margin-bottom: 12px; }
.form-row { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.flex-2 { flex: 2; }
.form-group > label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.input-field { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; }
.input-field.code { font-family: monospace; background: #f8fafc; }
.input-field.small { width: 120px; }
.input-field:focus { outline: none; border-color: var(--primary-color); }
.help-text { font-size: 11px; color: var(--text-muted); }
.divider { height: 1px; background: var(--border-color); margin: 16px 0; }

.checkbox-group { display: flex; flex-direction: column; gap: 8px; }
.checkbox-row { display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }

.form-section { margin-bottom: 16px; }
.section-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px; }
.section-header h4 { font-size: 13px; font-weight: 600; margin: 0; }

.conditions-editor, .actions-editor { display: flex; flex-direction: column; gap: 8px; }
.condition-row, .action-row { display: flex; gap: 8px; align-items: center; }
.condition-row .input-field, .action-row .input-field { flex: 1; }

.form-actions { display: flex; justify-content: flex-end; gap: 12px; margin-top: 20px; }

/* Stats Row */
.stats-row {
  display: flex;
  gap: 16px;
  margin-bottom: 20px;
}
.stat-card {
  flex: 1;
  background: white;
  border: 1px solid var(--border-color);
  border-radius: 8px;
  padding: 16px;
  text-align: center;
}
.stat-value {
  font-size: 28px;
  font-weight: 700;
  color: var(--text-primary);
}
.stat-label {
  font-size: 11px;
  color: var(--text-muted);
  text-transform: uppercase;
  margin-top: 4px;
}
.btn-secondary {
  display: flex;
  align-items: center;
  gap: 6px;
  background: white;
  border: 1px solid var(--border-color);
  padding: 8px 16px;
  border-radius: 6px;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
}
.btn-secondary:hover {
  border-color: var(--primary-color);
  color: var(--primary-color);
}
.btn-icon { width: 14px; height: 14px; }

@media (max-width: 768px) {
  .stats-row { flex-wrap: wrap; }
  .stat-card { min-width: 140px; }
  .view-header { flex-direction: column; gap: 12px; align-items: flex-start; }
  .header-actions { width: 100%; flex-wrap: wrap; }
}

/* Empty state */
.empty-state { text-align: center; padding: 40px 20px; color: var(--text-muted); }
.empty-state p { font-size: 14px; }

/* Modals */
.raw-outbound { margin-top: 8px; }
.raw-outbound summary { cursor: pointer; font-size: 13px; color: var(--text-muted); padding: 8px 0; }
.raw-outbound .route-help { display: flex; align-items: center; }
.modal-overlay { position: fixed; inset: 0; background: rgba(0,0,0,0.5); display: flex; align-items: center; justify-content: center; z-index: 1000; }
.modal-card { background: white; border-radius: var(--radius-md); width: 600px; max-height: 90vh; overflow-y: auto; box-shadow: 0 20px 60px rgba(0,0,0,0.15); }
.modal-card.small { width: 420px; }
.modal-card.large { width: 780px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 20px 24px 16px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; font-size: 16px; }
.modal-body { padding: 20px 24px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; padding: 16px 24px; border-top: 1px solid var(--border-color); }

.text-sm { font-size: 13px; }
</style>
