<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Numbers</h2>
      <p class="text-muted text-sm">Where calls to your phone numbers go. Outside calls use your provider's routes; for special cases there are <router-link to="/admin/dial-plans">dial plans</router-link>.</p>
      <p class="text-muted text-sm">Who may call abroad is set by each extension's permissions or its <router-link to="/admin/classes-of-service">class of service</router-link>. How numbers are dialled follows the country in <router-link to="/admin/settings">Settings</router-link>.</p>
    </div>
  </div>

  <div class="panel">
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
        <button class="btn-link" @click="viewCalls(row)">Calls</button>
      </template>
    </DataTable>
  </div>

  <!-- ADD NUMBER MODAL -->
  <div v-if="showAddNumberModal" class="modal-overlay" @click.self="showAddNumberModal = false">
    <div class="modal-card">
      <div class="modal-header">
        <h3>Add Phone Number</h3>
        <button aria-label="Close" class="btn-icon" @click="showAddNumberModal = false"><XIcon class="icon-sm" /></button>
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
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { Search as SearchIcon, Info as InfoIcon, X as XIcon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { routingAPI, numbersAPI } from '../../services/api'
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
  if (!(await askFirst(`Remove block on ${block.number}?`, 'Remove'))) return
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
const viewCalls = (row) => router.push({ path: '/admin/cdr', query: { number: row.destination_number } })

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
})

</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }

.panel { background: white; border: 1px solid var(--border-color); padding: 20px; border-radius: var(--radius-md); }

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

.checkbox-group { display: flex; flex-direction: column; gap: 8px; }
.checkbox-group.horizontal { flex-direction: row; gap: 16px; }
.checkbox-row { display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }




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
