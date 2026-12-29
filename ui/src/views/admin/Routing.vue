<template>
  <div class="view-header">
    <div class="header-content">
      <h2>DIDs &amp; Routing</h2>
      <p class="text-muted text-sm">Where calls to your phone numbers go. Outside calls use your provider's routes; for special cases there are <router-link to="/admin/dial-plans">dial plans</router-link>.</p>
    </div>
  </div>

  <div class="tabs">
    <button class="tab" :class="{ active: activeTab === 'numbers' }" @click="activeTab = 'numbers'">Phone Numbers</button>
    <button class="tab" :class="{ active: activeTab === 'settings' }" @click="activeTab = 'settings'">Settings</button>
  </div>

  <!-- NUMBERS TAB -->
  <div class="tab-content" v-if="activeTab === 'numbers'">
    <div class="info-banner">
      <InfoIcon class="info-icon" />
      <span>Numbers are managed by your system administrator. You can assign locations and configure routing for assigned numbers.</span>
    </div>

    <div class="filter-bar">
      <div class="search-box">
        <SearchIcon class="search-icon" />
        <input type="text" v-model="numberSearch" placeholder="Search numbers..." class="search-input">
      </div>
      <select v-model="numberFilter" class="filter-select">
        <option value="">All Types</option>
        <option value="Voice">Voice</option>
        <option value="Fax">Fax</option>
        <option value="SMS">SMS</option>
      </select>
    </div>

    <DataTable :columns="numberColumns" :data="filteredNumbers" actions>
      <template #number="{ value }">
        <span class="font-mono font-semibold">{{ formatPhoneNumber(value) }}</span>
      </template>
      <template #capabilities="{ row }">
        <div class="cap-badges">
          <span class="cap-badge voice" v-if="row.voice">Voice</span>
          <span class="cap-badge sms" v-if="row.sms">SMS</span>
          <span class="cap-badge fax" v-if="row.fax || row.fax_detect_box_id || row.destination_type === 'fax_box'">Fax</span>
        </div>
      </template>
      <template #routing="{ value, row }">
        <div class="route-display">
          <span class="route-target">{{ numberRouteLabel(row) || '—' }}</span>
          <span class="route-context" v-if="row.caller_rules?.length">{{ row.caller_rules.length === 1 ? '1 caller rule' : `${row.caller_rules.length} caller rules` }}</span>
          <span class="route-context" v-if="row.fax_detect_box_id">faxes go to a fax box</span>
          <span class="route-context" v-if="row.context">ctx: {{ row.context }}</span>
        </div>
      </template>
      <template #smsProvider="{ value }">
        <span v-if="value" class="sms-provider-badge">{{ value }}</span>
        <span v-else class="sms-na">N/A</span>
      </template>
      <template #status="{ row }">
        <StatusBadge :status="row.enabled ? 'Active' : 'Disabled'" />
      </template>
      <template #actions="{ row }">
        <button class="btn-link" @click="editNumber(row)">Edit</button>
        <button class="btn-link" @click="viewNumberStats(row)">Stats</button>
      </template>
    </DataTable>
  </div>

  <!-- SETTINGS TAB -->
  <div class="tab-content settings-panel" v-else-if="activeTab === 'settings'">
    <div class="settings-section">
      <h3>Dialing Preferences</h3>
      <div class="settings-grid">
        <div class="form-group">
          <label>Primary Region</label>
          <select class="input-field" v-model="settings.region">
            <option value="nanp">North America (NANP)</option>
            <option value="uk">United Kingdom</option>
            <option value="eu">Europe (General)</option>
            <option value="au">Australia</option>
          </select>
          <span class="help-text">Defines 10/11 digit interpretation.</span>
        </div>
        <!-- Outbound Format removed - system-wide setting only -->
      </div>
    </div>

    <div class="settings-section">
      <h3>Default Contexts</h3>
      <div class="settings-grid">
        <div class="form-group">
          <label>Default Inbound Context</label>
          <input type="text" class="input-field code" v-model="settings.inboundContext" placeholder="public">
        </div>
        <div class="form-group">
          <label>Default Outbound Context</label>
          <input type="text" class="input-field code" v-model="settings.outboundContext" placeholder="default">
        </div>
      </div>
    </div>

    <div class="settings-section">
      <h3>International Dialing</h3>
      <div class="checkbox-group">
        <label class="checkbox-row">
          <input type="checkbox" v-model="settings.support011">
          <span>Support 011 prefix (convert to E.164)</span>
        </label>
        <label class="checkbox-row">
          <input type="checkbox" v-model="settings.blockIntlByDefault">
          <span>Block international by default (require profile permission)</span>
        </label>
      </div>
    </div>

    <div class="form-actions">
      <button class="btn-primary" @click="saveSettings">Save Settings</button>
    </div>
  </div>

  <!-- ADD NUMBER MODAL -->
  <div v-if="showAddNumberModal" class="modal-overlay" @click.self="showAddNumberModal = false">
    <div class="modal-card">
      <div class="modal-header">
        <h3>Add Phone Number</h3>
        <button class="btn-icon" @click="showAddNumberModal = false"><XIcon class="icon-sm" /></button>
      </div>
      
      <div class="modal-body">
        <div class="form-group">
          <label>Phone Number (DID)</label>
          <input v-model="newNumber.number" class="input-field code" placeholder="+14155551234">
        </div>
        
        <div class="form-group">
          <label>Capabilities</label>
          <div class="checkbox-group horizontal">
            <label class="checkbox-row"><input type="checkbox" v-model="newNumber.voice"> Voice</label>
            <label class="checkbox-row"><input type="checkbox" v-model="newNumber.sms"> SMS</label>
            <label class="checkbox-row"><input type="checkbox" v-model="newNumber.fax"> Fax</label>
          </div>
        </div>

        <div class="form-group">
          <label>Inbound Context</label>
          <input v-model="newNumber.context" class="input-field code" placeholder="public">
        </div>

        <div class="form-group">
          <label>Default Routing</label>
          <DestinationPicker
            v-model:type="newNumber.routeType"
            v-model:target="newNumber.target"
            label="Default routing"
            :extra-types="customChoice"
          />
        </div>
      </div>

      <div class="modal-actions">
        <button class="btn-secondary" @click="showAddNumberModal = false">Cancel</button>
        <button class="btn-primary" @click="saveNewNumber" :disabled="!newNumber.number">Add Number</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { Search as SearchIcon, Info as InfoIcon, X as XIcon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { routingAPI, numbersAPI, tenantSettingsAPI } from '../../services/api'
import DestinationPicker from '../../components/common/DestinationPicker.vue'
import { useDestinations } from '../../services/destinations'

const { describeDestination, refresh: refreshDestinations } = useDestinations()

// A raw dialplan action ("app data") instead of a destination; saved as
// destination_action.
const customChoice = [{ type: 'custom', label: 'Custom dialplan', target: 'text', placeholder: 'e.g. playback ivr/ivr-closed.wav' }]

// What a number's calls go to, e.g. "Queue 8000 · Support".
const numberRouteLabel = (n) => (n.destination_type === 'custom'
  ? `Custom: ${n.destination_action || ''}`
  : describeDestination(n.destination_type, n.destination_target))
import { formatPhoneNumber } from '../../utils/formatters'

const router = useRouter()
const activeTab = ref('numbers')

// Call Blocks State
const callBlocks = ref([])
const showBlockModal = ref(false)
const blockForm = ref({ number: '', match_type: 'exact', action: 'reject', notes: '' })

const loadCallBlocks = async () => {
  try {
    const response = await routingAPI.listBlocks()
    callBlocks.value = response.data || []
  } catch (e) {
    console.error('Failed to load call blocks', e)
  }
}

const saveBlock = async () => {
  try {
    await routingAPI.createBlock(blockForm.value)
    await loadCallBlocks()
    showBlockModal.value = false
    blockForm.value = { number: '', match_type: 'exact', action: 'reject', notes: '' }
  } catch (e) {
    console.error(e)
    console.error('Failed to create call block')
  }
}

const toggleBlock = async (block) => {
  try {
    await routingAPI.updateBlock(block.id, { ...block, enabled: !block.enabled })
    await loadCallBlocks()
  } catch (e) {
    console.error(e)
  }
}

const deleteBlock = async (block) => {
  if (!confirm(`Remove block on ${block.number}?`)) return
  try {
    await routingAPI.deleteBlock(block.id)
    await loadCallBlocks()
  } catch (e) {
    console.error(e)
    console.error('Failed to delete block')
  }
}

// Numbers
const numberSearch = ref('')
const numberFilter = ref('')
const showAddNumberModal = ref(false)
const newNumber = ref({ number: '', voice: true, sms: false, fax: false, context: 'public', routeType: 'extension', target: '' })
const numbers = ref([])

const numberColumns = [
  { key: 'destination_number', label: 'Number', width: '150px' },
  { key: 'capabilities', label: 'Capabilities', width: '140px' },
  { key: 'routing', label: 'Voice Routing', width: '160px' },
  { key: 'smsProvider', label: 'SMS Provider', width: '130px' },
  { key: 'carrier', label: 'Carrier', width: '100px' },
  { key: 'status', label: 'Status', width: '90px' }
]

const loadNumbers = async () => {
    try {
        const response = await numbersAPI.list()
        numbers.value = response.data || []
    } catch (e) {
        console.error('Failed to load numbers', e)
    }
}

const filteredNumbers = computed(() => {
  return numbers.value.filter(n => {
    const numStr = n.destination_number || ''
    const matchesSearch = numStr.includes(numberSearch.value)
    const matchesFilter = !numberFilter.value || 
      (numberFilter.value === 'Voice' && n.enabled) // Basic filter assumption
    return matchesSearch && matchesFilter
  })
})

const editNumber = (row) => router.push(`/admin/numbers/${row.id}`)
const viewNumberStats = (row) => console.warn(`Stats view not yet implemented for ${row.destination_number}`)

const saveNewNumber = async () => {
  try {
      const payload = {
        destination_number: newNumber.value.number,
        destination_type: newNumber.value.routeType,
        // The server builds the dialplan action from type + target; only a
        // custom route stores a raw "app data" action.
        ...(newNumber.value.routeType === 'custom'
          ? { destination_action: newNumber.value.target }
          : { destination_target: newNumber.value.target }),
        context: newNumber.value.context,
        enabled: true, // Auto enable
        // Other fields like voice/sms flags would need to be in model if we want to store them separately
        // For now, assuming standard setup
      }
      await numbersAPI.create(payload)
      await loadNumbers()
      refreshDestinations()
      showAddNumberModal.value = false
      newNumber.value = { number: '', voice: true, sms: false, fax: false, context: 'public', routeType: 'extension', target: '' }
  } catch (e) {
      console.error('Failed to create number:', e.response?.data || e.message)
  }
}

// Initial Load
onMounted(() => {
    loadNumbers()
    loadSettings()
})

// Settings
const settings = ref({
  region: 'nanp',
  format: 'e164',
  inboundContext: 'public',
  outboundContext: 'default',
  support011: true,
  blockIntlByDefault: true
})

const loadSettings = async () => {
  try {
    const response = await tenantSettingsAPI.get()
    const data = response.data
    // Merge fetched data with defaults (Early Exit if no data)
    if (!data) return
    settings.value = {
      region: data.region || 'nanp',
      format: data.format || 'e164',
      inboundContext: data.inbound_context || 'public',
      outboundContext: data.outbound_context || 'default',
      support011: data.support_011 ?? true,
      blockIntlByDefault: data.block_intl_by_default ?? true,
    }
  } catch (e) {
    console.error('Failed to load settings', e)
  }
}

const saveSettings = async () => {
  try {
    const payload = {
      region: settings.value.region,
      format: settings.value.format,
      inbound_context: settings.value.inboundContext,
      outbound_context: settings.value.outboundContext,
      support_011: settings.value.support011,
      block_intl_by_default: settings.value.blockIntlByDefault,
    }
    await tenantSettingsAPI.update(payload)
    // Visual feedback could be enhanced with a toast here
  } catch (e) {
    console.error('Failed to save settings', e)
    throw e // Fail Loud - propagate to caller
  }
}
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }

/* Tabs */
.tabs { display: flex; gap: 2px; border-bottom: 1px solid var(--border-color); }
.tab { padding: 8px 16px; background: transparent; border: 1px solid transparent; border-bottom: none; cursor: pointer; font-size: 13px; font-weight: 500; color: var(--text-muted); border-radius: 4px 4px 0 0; }
.tab.active { background: white; border-color: var(--border-color); color: var(--primary-color); margin-bottom: -1px; }
.tab-content { background: white; border: 1px solid var(--border-color); border-top: none; padding: 20px; border-radius: 0 0 var(--radius-md) var(--radius-md); }

/* Filter Bar */
.filter-bar { display: flex; gap: 12px; margin-bottom: 16px; }
.search-box { position: relative; flex: 1; max-width: 280px; }
.search-icon { position: absolute; left: 10px; top: 50%; transform: translateY(-50%); width: 16px; height: 16px; color: var(--text-muted); }
.search-input { width: 100%; padding: 8px 12px 8px 34px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); }
.filter-select { padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); background: white; }

/* Capability Badges */
.cap-badges { display: flex; gap: 4px; }
.cap-badge { font-size: 10px; padding: 2px 6px; border-radius: 3px; font-weight: 600; }
.cap-badge.voice { background: #dbeafe; color: #1d4ed8; }
.cap-badge.sms { background: #dcfce7; color: #16a34a; }
.cap-badge.fax { background: #fef3c7; color: #b45309; }

.route-display { display: flex; flex-direction: column; }
.route-target { font-weight: 500; }
.route-context { font-size: 10px; color: var(--text-muted); font-family: monospace; }

/* Settings Panel */
.settings-panel { max-width: 800px; }
.settings-section { margin-bottom: 24px; }
.settings-section h3 { font-size: 14px; font-weight: 600; margin-bottom: 12px; }
.settings-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; }

/* Buttons */
.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; font-size: var(--text-sm); cursor: pointer; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm); font-size: var(--text-sm); font-weight: 500; color: var(--text-main); cursor: pointer; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: var(--text-xs); margin-right: 8px; cursor: pointer; font-weight: 500; }
.btn-icon { background: none; border: none; cursor: pointer; color: var(--text-muted); padding: 4px; }
.btn-icon:hover { color: var(--text-primary); }
.icon-sm { width: 16px; height: 16px; }

/* Form Elements */
.form-group { display: flex; flex-direction: column; gap: 6px; margin-bottom: 12px; }
label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.input-field { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; }
.input-field.code { font-family: monospace; background: #f8fafc; }
.input-field:focus { outline: none; border-color: var(--primary-color); }
.help-text { font-size: 11px; color: var(--text-muted); }

.checkbox-group { display: flex; flex-direction: column; gap: 8px; }
.checkbox-group.horizontal { flex-direction: row; gap: 16px; }
.checkbox-row { display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }



.form-actions { display: flex; justify-content: flex-end; gap: 12px; margin-top: 20px; }

/* Modal */
.modal-overlay { position: fixed; inset: 0; z-index: 100; display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,0.5); backdrop-filter: blur(4px); padding: 24px; }
.modal-card { background: white; border-radius: var(--radius-md); box-shadow: var(--shadow-lg); width: 100%; max-width: 500px; max-height: 90vh; display: flex; flex-direction: column; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { font-size: 16px; font-weight: 700; margin: 0; }
.modal-body { padding: 20px; overflow-y: auto; flex: 1; }
.modal-actions { display: flex; justify-content: flex-end; gap: 12px; padding: 16px 20px; border-top: 1px solid var(--border-color); }

.font-mono { font-family: monospace; }
.font-semibold { font-weight: 600; }

.sms-provider-badge {
  font-size: 11px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 4px;
  background: #dbeafe;
  color: #2563eb;
}
.sms-na {
  font-size: 11px;
  color: var(--text-muted);
}
.info-banner {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 16px;
  background: #eff6ff;
  border: 1px solid #bfdbfe;
  border-radius: 6px;
  margin-bottom: 16px;
  color: #1e40af;
  font-size: 13px;
}
.info-banner .info-icon { width: 16px; height: 16px; flex-shrink: 0; }
</style>
