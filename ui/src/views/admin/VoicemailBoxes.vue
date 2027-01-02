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
        <span class="stat-value">{{ boxes.length }}</span>
        <span class="stat-label">Total boxes</span>
      </div>
      <div class="stat-card">
        <span class="stat-value">{{ totalMessages }}</span>
        <span class="stat-label">Messages{{ emailInfo.stored_bytes ? `, ${size(emailInfo.stored_bytes)}` : '' }}</span>
      </div>
      <div class="stat-card">
        <span class="stat-value">{{ emailInfo.sent_today ?? '–' }}</span>
        <span class="stat-label">Emailed today</span>
      </div>
      <button type="button" class="stat-card clickable" @click="activeTab = 'emails'">
        <span class="stat-value">{{ emailInfo.failed_week ?? '–' }}</span>
        <span class="stat-label">Emails failed this week</span>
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

      <div class="boxes-table table-wrap">
        <table v-stack>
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
                <StatusBadge :status="box.status" />
                <span v-if="box.onCall" class="badge badge-info on-call">On call</span>
              </td>
              <td class="actions-cell">
                <button class="btn-link" :aria-label="`Edit mailbox ${box.ext}`" @click="editBox(box)">Edit</button>
                <button class="btn-link" :aria-label="`On-call list for mailbox ${box.ext}`" @click="onCallBox = box">On-call list</button>
                <button class="btn-link text-bad" :aria-label="`Delete mailbox ${box.ext}`" @click="deleteBox(box)">Delete</button>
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
import StatusBadge from '@/components/common/StatusBadge.vue'
import { askFirst, askLeave } from '@/composables/useAsk'
import { ref, computed, watch, onMounted, inject } from 'vue'
import { useRoute } from 'vue-router'
import { Inbox as InboxIcon, Send as SendIcon, Search as SearchIcon, X as XIcon, Settings as SettingsIcon, Plus as PlusIcon, BellRing as BellRingIcon } from 'lucide-vue-next'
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
.form-group { margin-bottom: 16px; }
.voicemail-manager { padding: 0; }

/* Stats */

/* Tabs */
.tab-badge { background: #ef4444; color: white; font-size: 10px; font-weight: 700; padding: 2px 6px; border-radius: 10px; }

/* Filter Bar */
.search-input { width: 100%; }

/* Boxes Table */
.boxes-table tr.high-usage { background: #fef2f2; }
.boxes-table td.empty-cell { text-align: center; color: var(--text-muted); padding: 24px; }
.mono { font-family: monospace; font-weight: 600; }

.type-badge { font-size: 12px; font-weight: 500; padding: 3px 8px; border-radius: 4px; text-transform: capitalize; }
.type-badge.standard { background: #dbeafe; color: #2563eb; }
.type-badge.shared { background: #fef3c7; color: #b45309; }
.type-badge.room { background: #f3e8ff; color: #7c3aed; }

.email-cell { max-width: 200px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.usage-bar { height: 6px; width: 100px; background: var(--bg-app); border-radius: 4px; overflow: hidden; margin-bottom: 4px; }
.bar-fill { height: 100%; background: var(--status-good); transition: width 0.3s; }
.bar-fill.high { background: var(--status-bad); }
.usage-text { font-size: 11px; color: var(--text-muted); }

.on-call { margin-left: 6px; }

.actions-cell { white-space: nowrap; }
.actions-cell > * { display: inline-flex !important; vertical-align: middle; }
.action-btn { width: 28px; height: 28px; border-radius: 6px; border: 1px solid var(--border-color); background: white; cursor: pointer; display: flex; align-items: center; justify-content: center; color: var(--text-muted); transition: var(--transition-colors); }
.action-btn:hover { border-color: var(--primary-color); color: var(--primary-color); }
.action-btn.danger:hover { border-color: #ef4444; color: #ef4444; }

/* Settings Section */
.settings-section { margin-bottom: 24px; }
.settings-section h4 { margin: 0 0 12px; font-size: 14px; padding-bottom: 8px; border-bottom: 1px solid var(--border-color); }

/* Form */
.form-row { display: flex; gap: 12px; }
.form-group { flex: 1; }
.group-title { font-size: 12px; font-weight: 500; color: var(--text-muted); }
.checkbox-row { display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }

/* Modal */
.modal-card { width: 100%; max-width: 480px; display: flex; flex-direction: column; }

/* Buttons */

.icon-sm { width: 16px; height: 16px; }
.icon { width: 20px; height: 20px; }
.modal-card.modal-wide { max-width: 680px; }
.settings-intro { font-size: 13px; color: var(--text-muted); margin: 0 0 16px; }

@media (max-width: 768px) {
  .form-row { flex-direction: column; gap: 0; }
}
</style>
