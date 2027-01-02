<template>
  <div class="voicemail-manager">
    <div class="view-header">
      <div class="header-content">
        <h2>Voicemail</h2>
        <p class="text-muted text-sm">Mailboxes, who is told about new messages, and the emails they send.</p>
      </div>
      <div class="header-actions">
        <button class="btn-secondary" @click="openSettings">
          <SettingsIcon class="btn-icon" /> Settings
        </button>
        <button class="btn-primary" @click="showAddModal = true">
          <PlusIcon class="btn-icon" /> Add Voicemail Box
        </button>
      </div>
    </div>

    <!-- Stats Row -->
    <div class="stats-row">
      <div class="stat-card">
        <div class="stat-icon total"><InboxIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ boxes.length }}</span>
          <span class="stat-label">Total Boxes</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon messages"><MailIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ totalMessages }}</span>
          <span class="stat-label">Messages{{ emailInfo.stored_bytes ? `, ${size(emailInfo.stored_bytes)}` : '' }}</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon delivered"><CheckCircleIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ emailInfo.sent_today ?? '–' }}</span>
          <span class="stat-label">Emailed Today</span>
        </div>
      </div>
      <button type="button" class="stat-card clickable" @click="activeTab = 'emails'">
        <div class="stat-icon failed"><AlertCircleIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ emailInfo.failed_week ?? '–' }}</span>
          <span class="stat-label">Emails Failed This Week</span>
        </div>
      </button>
    </div>

    <!-- Tabs -->
    <div class="tabs">
      <button class="tab" :class="{ active: activeTab === 'boxes' }" @click="activeTab = 'boxes'">
        <InboxIcon class="tab-icon" /> Voicemail Boxes
      </button>
      <button class="tab" :class="{ active: activeTab === 'oncall' }" @click="activeTab = 'oncall'">
        <BellRingIcon class="tab-icon" /> On-call Alerts
      </button>
      <button class="tab" :class="{ active: activeTab === 'emails' }" @click="activeTab = 'emails'">
        <SendIcon class="tab-icon" /> Emails
        <span class="tab-badge" v-if="emailInfo.failed_week">{{ emailInfo.failed_week }}</span>
      </button>
    </div>

    <!-- VOICEMAIL BOXES TAB -->
    <div class="tab-content" v-if="activeTab === 'boxes'">
      <div class="filter-bar">
        <div class="search-box">
          <SearchIcon class="search-icon" />
          <input aria-label="Search by extension or owner" v-model="searchQuery" class="search-input" placeholder="Search by extension or owner...">
        </div>
        <select aria-label="Status" v-model="typeFilter" class="filter-select">
          <option value="">All Statuses</option>
          <option value="active">Active</option>
          <option value="full">Full</option>
          <option value="disabled">Disabled</option>
        </select>
      </div>

      <div class="boxes-table">
        <table>
          <thead>
            <tr>
              <th>Extension</th>
              <th>Owner</th>
              <th>Notification Email</th>
              <th>Storage Usage</th>
              <th>Status</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="box in filteredBoxes" :key="box.ext" :class="{ 'high-usage': box.usage > 80 }">
              <td class="mono">{{ box.ext }}</td>
              <td>{{ box.owner || '—' }}</td>
              <td class="email-cell">{{ box.email || '—' }}</td>
              <td>
                <div class="usage-bar">
                  <div class="bar-fill" :style="{ width: box.usage + '%' }" :class="{ high: box.usage > 80 }"></div>
                </div>
                <span class="usage-text">{{ box.newCount }} new · {{ box.count }} / {{ box.maxMessages }} msgs</span>
              </td>
              <td>
                <span class="status-badge" :class="box.status">{{ box.status }}</span>
                <span v-if="box.onCall" class="status-badge on-call">On call</span>
              </td>
              <td class="actions-cell">
                <button class="action-btn" @click="editBox(box)" title="Edit"><EditIcon class="icon-sm" /></button>
                <button class="action-btn" @click="onCallBox = box" title="On-call list" :aria-label="`On-call list for mailbox ${box.ext}`"><BellRingIcon class="icon-sm" /></button>
                <button class="action-btn danger" @click="deleteBox(box)" title="Delete"><TrashIcon class="icon-sm" /></button>
              </td>
            </tr>
            <tr v-if="!isLoading && filteredBoxes.length === 0">
              <td colspan="6" class="empty-cell">No voicemail boxes{{ searchQuery || typeFilter ? ' match the filter' : ' yet' }}.</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- ON-CALL ALERTS TAB -->
    <div class="tab-content" v-else-if="activeTab === 'oncall'">
      <OnCallAlerts />
    </div>

    <!-- EMAILS TAB -->
    <div class="tab-content" v-else-if="activeTab === 'emails'">
      <VoicemailEmails :emails="emails" :info="emailInfo" :load-error="emailError" @reload="reloadEmails" />
    </div>

    <!-- SETTINGS MODAL -->
    <div v-if="showSettingsModal" class="modal-overlay" @click.self="closeSettings">
      <div class="modal-card modal-wide">
        <div class="modal-header">
          <h3>Voicemail Settings</h3>
          <button aria-label="Close" class="btn-icon" @click="closeSettings"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <p class="settings-intro">
            Defaults for every mailbox in this tenant. A mailbox can set its own where shown in its edit form.
            Values locked by the plan or system can't be changed here.
          </p>
          <DefaultsForm ref="defaults" scope="tenant" only="voicemail" :load="tenantSettingsAPI.listSettingValues" :save="tenantSettingsAPI.setSettingValue" @saved="fetchVoicemailBoxes" />
        </div>
      </div>
    </div>

    <OnCallList v-if="onCallBox" :box="onCallBox" @close="onCallBox = null" @saved="onCallBox = null; fetchVoicemailBoxes()" />

    <!-- ADD/EDIT BOX MODAL -->
    <div v-if="showAddModal" class="modal-overlay" @click.self="closeModal">
      <div class="modal-card">
        <div class="modal-header">
          <h3>{{ editingBox ? 'Edit Voicemail Box' : 'Add Voicemail Box' }}</h3>
          <button aria-label="Close" class="btn-icon" @click="closeModal"><XIcon class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <div class="form-row">
            <div class="form-group">
              <label for="voicemail-boxes-extension">Extension *</label>
              <input id="voicemail-boxes-extension" v-model="boxForm.ext" class="input-field mono" placeholder="101" :disabled="!!editingBox">
            </div>
            <div class="form-group">
              <label for="voicemail-boxes-max-messages">Max Messages</label>
              <input id="voicemail-boxes-max-messages" v-model="boxForm.maxMessages" type="number" min="1" class="input-field"
                :placeholder="`Tenant default: ${inheritedFor(editingBox).max_messages ?? '…'}`">
            </div>
          </div>
          <div class="form-group">
            <label for="voicemail-boxes-notification-email">Notification Email</label>
            <input id="voicemail-boxes-notification-email" v-model="boxForm.email" type="email" class="input-field" placeholder="user@company.com">
          </div>
          <div class="form-group">
            <label for="voicemail-boxes-pin">PIN</label>
            <input id="voicemail-boxes-pin" v-model="boxForm.pin" type="password" inputmode="numeric" autocomplete="new-password" class="input-field"
              :placeholder="editingBox ? (editingBox.hasPin ? 'Leave blank to keep the current PIN' : 'No PIN set') : 'Digits only'">
          </div>
          <div class="form-group">
            <label for="voicemail-boxes-attach-the-recording">Attach the recording to notification emails</label>
            <select id="voicemail-boxes-attach-the-recording" v-model="boxForm.attachFile" class="input-field">
              <option value="inherit">Tenant default ({{ inheritedFor(editingBox).attach_file === false ? 'no' : 'yes' }})</option>
              <option value="on">Yes</option>
              <option value="off">No</option>
            </select>
          </div>
          <div v-if="editingBox" class="form-group" role="group" aria-label="Greeting">
            <span class="group-title">Greeting</span>
            <MailboxGreeting :ext="editingBox.ext" />
          </div>
          <label class="checkbox-row">
            <input type="checkbox" v-model="boxForm.enabled"> Enabled
          </label>
        </div>
        <div class="modal-actions">
          <button class="btn-secondary" @click="closeModal">Cancel</button>
          <button class="btn-primary" @click="saveBox">{{ editingBox ? 'Save Changes' : 'Create Box' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst, askLeave } from '@/composables/useAsk'
import { ref, computed, watch, onMounted, inject } from 'vue'
import { useRoute } from 'vue-router'
import {
  Inbox as InboxIcon, Mail as MailIcon, CheckCircle as CheckCircleIcon, 
  AlertCircle as AlertCircleIcon, Send as SendIcon,
  Search as SearchIcon, Edit as EditIcon, Trash2 as TrashIcon, X as XIcon,
  Settings as SettingsIcon, Plus as PlusIcon, BellRing as BellRingIcon
} from 'lucide-vue-next'
import { voicemailAPI, tenantSettingsAPI } from '@/services/api'
import DefaultsForm from '@/components/settings/DefaultsForm.vue'
import MailboxGreeting from '@/components/voicemail/MailboxGreeting.vue'
import OnCallList from '@/components/voicemail/OnCallList.vue'
import VoicemailEmails from '@/components/voicemail/VoicemailEmails.vue'
import OnCallAlerts from '@/components/voicemail/OnCallAlerts.vue'

const toast = inject('toast')
const isLoading = ref(false)

const activeTab = ref('boxes')
// The bell links to the on-call alerts.
const route = useRoute()
watch(() => route.query.tab, (t) => { if (t === 'oncall') activeTab.value = t }, { immediate: true })
const searchQuery = ref('')
const typeFilter = ref('')
const showSettingsModal = ref(false)
const showAddModal = ref(false)
const editingBox = ref(null)
const onCallBox = ref(null) // whose on-call list is open

// Tenant voicemail defaults, in the Settings dialog.
const defaults = ref(null)
const openSettings = () => { showSettingsModal.value = true }
const closeSettings = async () => {
  if (defaults.value?.dirty && !(await askLeave())) return
  showSettingsModal.value = false
}

// maxMessages '' and attachFile 'inherit' leave the mailbox on the tenant's
// default (sent as null).
const emptyBoxForm = () => ({ ext: '', email: '', pin: '', maxMessages: '', attachFile: 'inherit', enabled: true })
// What a mailbox gets when a field is left unset: the list reports it per box.
const tenantInherited = ref({})
const inheritedFor = (box) => box?.inherited || tenantInherited.value
const boxForm = ref(emptyBoxForm())

const boxes = ref([])
const emails = ref(null) // null until loaded
const emailInfo = ref({})
const emailError = ref('')

onMounted(async () => {
  fetchEmails()
  await fetchVoicemailBoxes()
})

async function fetchEmails() {
  try {
    const res = await voicemailAPI.listEmails()
    emails.value = res.data || []
    emailInfo.value = res._meta || {}
    emailError.value = ''
  } catch (error) {
    emailError.value = error.message || "The emails couldn't be loaded."
  }
}
// An email sent again can take its message with it ("delete after emailing").
const reloadEmails = () => Promise.all([fetchEmails(), fetchVoicemailBoxes()])

const size = (b) => (b >= 2 ** 30 ? `${(b / 2 ** 30).toFixed(1)} GB` : `${Math.max(1, Math.round(b / 2 ** 20))} MB`)

async function fetchVoicemailBoxes() {
  isLoading.value = true
  try {
    const response = await voicemailAPI.listBoxes()
    // The response interceptor unwraps { data: [...] }; accept either shape.
    const body = response?.data
    const list = Array.isArray(body) ? body : (Array.isArray(body?.data) ? body.data : [])
    boxes.value = list.map(b => {
      const count = (b.new_messages || 0) + (b.saved_messages || 0)
      const maxMessages = b.effective?.max_messages ?? b.max_messages ?? 50
      const usage = Math.min(100, Math.round((count / maxMessages) * 100))
      return {
        ext: b.extension,
        owner: b.owner_name || '',
        email: b.email || '',
        newCount: b.new_messages || 0,
        count,
        maxMessages,
        usage,
        attachFile: b.effective ? b.effective.attach_file : b.attach_file !== false,
        ownMaxMessages: b.max_messages ?? null,
        ownAttachFile: b.attach_file ?? null,
        inherited: b.inherited || null,
        enabled: b.enabled !== false,
        hasPin: !!b.has_pin,
        onCall: !!b.on_call,
        status: b.enabled === false ? 'disabled' : (usage >= 90 ? 'full' : 'active')
      }
    })
    tenantInherited.value = list[0]?.inherited || {}
  } catch (error) {
    toast?.error(error.message, 'Failed to load voicemail boxes')
    boxes.value = []
  } finally {
    isLoading.value = false
  }
}

const totalMessages = computed(() => boxes.value.reduce((sum, b) => sum + b.count, 0))

const filteredBoxes = computed(() => {
  return boxes.value.filter(box => {
    const matchesSearch = !searchQuery.value || 
      box.ext.includes(searchQuery.value) ||
      box.owner.toLowerCase().includes(searchQuery.value.toLowerCase())
    const matchesType = !typeFilter.value || box.status === typeFilter.value
    return matchesSearch && matchesType
  })
})

const editBox = (box) => {
  editingBox.value = box
  boxForm.value = {
    ext: box.ext, email: box.email, pin: '', enabled: box.enabled,
    maxMessages: box.ownMaxMessages ?? '',
    attachFile: box.ownAttachFile === null ? 'inherit' : (box.ownAttachFile ? 'on' : 'off'),
  }
  showAddModal.value = true
}

const deleteBox = async (box) => {
  if (await askFirst(`Delete voicemail box ${box.ext} and its messages? This can't be undone.`, 'Delete')) {
    try {
      await voicemailAPI.deleteBox(box.ext)
      toast?.success(`Voicemail box ${box.ext} deleted`)
      await fetchVoicemailBoxes()
    } catch (error) {
      toast?.error(error.message, 'Failed to delete voicemail box')
    }
  }
}

const saveBox = async () => {
  try {
    const ext = String(boxForm.value.ext || '').trim()
    if (!ext) {
      toast?.warning('Extension is required')
      return
    }
    if (boxForm.value.pin && !/^\d+$/.test(boxForm.value.pin)) {
      toast?.warning('PIN must be digits only')
      return
    }
    const data = {
      extension: ext,
      email: boxForm.value.email,
      max_messages: boxForm.value.maxMessages === '' || boxForm.value.maxMessages === null ? null : Number(boxForm.value.maxMessages),
      attach_file: boxForm.value.attachFile === 'inherit' ? null : boxForm.value.attachFile === 'on',
      enabled: !!boxForm.value.enabled,
    }
    if (boxForm.value.pin) data.pin = boxForm.value.pin

    if (editingBox.value) {
      await voicemailAPI.updateBox(editingBox.value.ext, data)
      toast?.success('Voicemail box updated')
    } else {
      await voicemailAPI.createBox(data)
      toast?.success('Voicemail box created')
    }
    
    await fetchVoicemailBoxes()
    closeModal()
  } catch (error) {
    toast?.error(error.message, 'Failed to save voicemail box')
  }
}

const closeModal = () => {
  showAddModal.value = false
  editingBox.value = null
  boxForm.value = emptyBoxForm()
}

</script>

<style scoped>
.voicemail-manager { padding: 0; }

.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }
.header-content h2 { margin: 0 0 4px; }
.header-actions { display: flex; gap: 12px; }

/* Stats */
.stats-row { display: grid; grid-template-columns: repeat(4, 1fr); gap: 16px; margin-bottom: var(--spacing-lg); }
.stat-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; display: flex; align-items: center; gap: 12px; }
.stat-card.clickable { cursor: pointer; font: inherit; text-align: left; color: inherit; transition: all 0.15s; }
.stat-card.clickable:hover { border-color: var(--primary-color); }
.stat-icon { width: 40px; height: 40px; border-radius: 10px; display: flex; align-items: center; justify-content: center; }
.stat-icon .icon { width: 20px; height: 20px; }
.stat-icon.total { background: #dbeafe; color: #2563eb; }
.stat-icon.messages { background: #f3e8ff; color: #7c3aed; }
.stat-icon.delivered { background: #dcfce7; color: #16a34a; }
.stat-icon.failed { background: #fee2e2; color: #dc2626; }
.stat-info { display: flex; flex-direction: column; }
.stat-value { font-size: 20px; font-weight: 700; }
.stat-label { font-size: 12px; color: var(--text-muted); }

/* Tabs */
.tabs { display: flex; gap: 2px; border-bottom: 1px solid var(--border-color); }
.tab { display: flex; align-items: center; gap: 6px; padding: 10px 16px; background: transparent; border: 1px solid transparent; border-bottom: none; cursor: pointer; font-size: 13px; font-weight: 500; color: var(--text-muted); border-radius: 4px 4px 0 0; }
.tab.active { background: white; border-color: var(--border-color); color: var(--primary-color); margin-bottom: -1px; }
.tab-icon { width: 16px; height: 16px; }
.tab-badge { background: #ef4444; color: white; font-size: 10px; font-weight: 700; padding: 2px 6px; border-radius: 10px; }
.tab-content { background: white; border: 1px solid var(--border-color); border-top: none; padding: 20px; border-radius: 0 0 var(--radius-md) var(--radius-md); min-height: 300px; }

/* Filter Bar */
.filter-bar { display: flex; gap: 12px; margin-bottom: 16px; }
.search-box { position: relative; flex: 1; max-width: 300px; }
.search-icon { position: absolute; left: 12px; top: 50%; transform: translateY(-50%); width: 16px; height: 16px; color: var(--text-muted); }
.search-input { width: 100%; padding: 10px 12px 10px 38px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 13px; }
.filter-select { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 13px; background: white; }

/* Boxes Table */
.boxes-table { overflow-x: auto; }
.boxes-table table { width: 100%; border-collapse: collapse; }
.boxes-table th { text-align: left; padding: 12px; font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); border-bottom: 2px solid var(--border-color); }
.boxes-table td { padding: 12px; border-bottom: 1px solid var(--border-color); font-size: 13px; }
.boxes-table tr:hover { background: var(--bg-app); }
.boxes-table tr.high-usage { background: #fef2f2; }
.boxes-table td.empty-cell { text-align: center; color: var(--text-muted); padding: 24px; }
.mono { font-family: monospace; font-weight: 600; }

.type-badge { font-size: 10px; font-weight: 600; padding: 3px 8px; border-radius: 4px; text-transform: uppercase; }
.type-badge.standard { background: #dbeafe; color: #2563eb; }
.type-badge.shared { background: #fef3c7; color: #b45309; }
.type-badge.room { background: #f3e8ff; color: #7c3aed; }

.email-cell { max-width: 200px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.usage-bar { height: 6px; width: 100px; background: var(--bg-app); border-radius: 4px; overflow: hidden; margin-bottom: 4px; }
.bar-fill { height: 100%; background: var(--status-good); transition: width 0.3s; }
.bar-fill.high { background: var(--status-bad); }
.usage-text { font-size: 11px; color: var(--text-muted); }

.status-badge { font-size: 10px; font-weight: 600; padding: 3px 8px; border-radius: 4px; text-transform: uppercase; }
.status-badge.active { background: #dcfce7; color: #16a34a; }
.status-badge.full { background: #fee2e2; color: #dc2626; }
.status-badge.on-call { margin-left: 6px; background: #dbeafe; color: #1d4ed8; }
.status-badge.disabled { background: var(--bg-app); color: var(--text-muted); }

.actions-cell { white-space: nowrap; }
.actions-cell > * { display: inline-flex !important; vertical-align: middle; }
.actions-cell > * + * { margin-left: 4px; }
.action-btn { width: 28px; height: 28px; border-radius: 6px; border: 1px solid var(--border-color); background: white; cursor: pointer; display: flex; align-items: center; justify-content: center; color: var(--text-muted); transition: all 0.15s; }
.action-btn:hover { border-color: var(--primary-color); color: var(--primary-color); }
.action-btn.danger:hover { border-color: #ef4444; color: #ef4444; }

/* Settings Section */
.settings-section { margin-bottom: 24px; }
.settings-section h4 { margin: 0 0 12px; font-size: 14px; padding-bottom: 8px; border-bottom: 1px solid var(--border-color); }

/* Form */
.form-row { display: flex; gap: 12px; }
.form-group { display: flex; flex-direction: column; gap: 6px; margin-bottom: 16px; flex: 1; }
.form-group label, .group-title { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.input-field { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; }
.checkbox-row { display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }

/* Modal */
.modal-overlay { position: fixed; inset: 0; z-index: var(--z-modal, 1050); display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,0.5); }
.modal-card { background: white; border-radius: var(--radius-md); width: 100%; max-width: 480px; max-height: 90vh; display: flex; flex-direction: column; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { font-size: 16px; font-weight: 700; margin: 0; }
.modal-body { padding: 20px; overflow-y: auto; }
.modal-actions { display: flex; justify-content: flex-end; gap: 12px; padding: 16px 20px; border-top: 1px solid var(--border-color); }

/* Buttons */
.btn-primary { display: flex; align-items: center; gap: 6px; background-color: var(--primary-color); color: white; border: none; padding: 10px 20px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; }
.btn-secondary { display: flex; align-items: center; gap: 6px; background: white; border: 1px solid var(--border-color); padding: 10px 16px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.btn-secondary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-icon { width: 16px; height: 16px; }

.icon-sm { width: 16px; height: 16px; }
.icon { width: 20px; height: 20px; }

@media (max-width: 768px) {
  .stats-row { grid-template-columns: repeat(2, 1fr); }
}
.modal-card.modal-wide { max-width: 680px; }
.settings-intro { font-size: 13px; color: var(--text-muted); margin: 0 0 16px; }

@media (max-width: 768px) {
  .modal-overlay { padding: 12px; }
  .form-row { flex-direction: column; gap: 0; }
}
</style>
