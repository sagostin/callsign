<template>
  <div class="fax-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Fax Server</h2>
        <p class="text-muted text-sm">Manage virtual fax machines and view fax logs.</p>
      </div>
      <div class="header-actions">
        <button class="btn-secondary" @click="showComposeModal = true">
          <SendIcon class="btn-icon" /> Send Fax
        </button>
        <button class="btn-primary" @click="showNewServerModal = true">
          <PlusIcon class="btn-icon" /> New Fax Box
        </button>
      </div>
    </div>

    <div class="page-tabs" role="tablist">
      <button role="tab" :aria-selected="pageView === 'boxes'" :class="{ active: pageView === 'boxes' }" @click="pageView = 'boxes'">Fax boxes</button>
      <button role="tab" :aria-selected="pageView === 'live'" :class="{ active: pageView === 'live' }" @click="pageView = 'live'">Live</button>
      <button role="tab" :aria-selected="pageView === 'delivery'" :class="{ active: pageView === 'delivery' }" @click="pageView = 'delivery'">Delivery</button>
      <button role="tab" :aria-selected="pageView === 'policy'" :class="{ active: pageView === 'policy' }" @click="pageView = 'policy'">Negotiation</button>
    </div>

    <FaxLive v-if="pageView === 'live'" @view="handleViewFax" />
    <FaxPolicy v-else-if="pageView === 'policy'" />
    <FaxDelivery v-else-if="pageView === 'delivery'" />

    <template v-else>
    <!-- Stats -->
    <div class="stats-row">
      <div class="stat-card">
        <div class="stat-value">{{ servers.length }}</div>
        <div class="stat-label">Fax Boxes</div>
      </div>
      <div class="stat-card highlight">
        <div class="stat-value">{{ totalInbox }}</div>
        <div class="stat-label">Inbox</div>
      </div>
      <div class="stat-card">
        <div class="stat-value">{{ totalSent }}</div>
        <div class="stat-label">Sent Today</div>
      </div>
      <button type="button" class="stat-card stat-link" :class="{ alert: pendingCount > 0 }" @click="pageView = 'live'">
        <div class="stat-value">{{ pendingCount }}</div>
        <div class="stat-label">Pending</div>
      </button>
    </div>

    <!-- Layout -->
    <div class="fax-layout">
      <!-- Sidebar -->
      <div class="fax-sidebar">
        <div class="sidebar-header">Fax Boxes</div>
        <div 
          v-for="server in servers" 
          :key="server.id"
          class="server-item"
          :class="{ active: activeServer?.id === server.id }"
          @click="activeServer = server"
        >
          <div class="server-icon">
            <PrinterIcon />
          </div>
          <div class="server-info">
            <div class="server-name">{{ server.name }}</div>
            <div class="server-did">{{ server.did }}</div>
          </div>
          <div class="server-badge" v-if="unreadByBox[server.id]">{{ unreadByBox[server.id] }}</div>
        </div>
      </div>

      <!-- Main Area -->
      <div class="fax-main" v-if="!activeServer">
        <p class="fax-empty">Add a fax box to receive faxes. To receive on a number, point the number (or an IVR option) at the box.</p>
      </div>
      <div class="fax-main" v-else>
        <div class="server-header">
          <div class="server-details">
            <h3>{{ activeServer.name }}</h3>
            <div class="server-meta">
              <span><PhoneIcon /> {{ activeServer.did }}<template v-if="activeServer.extension"> · Ext. {{ activeServer.extension }}</template></span>
              <span v-if="activeServer.notify_emails?.length"><MailIcon /> {{ activeServer.notify_emails.join(', ') }}</span>
            </div>
          </div>
          <button class="btn-icon-sm" @click="editServer(activeServer)" title="Edit">
            <SettingsIcon />
          </button>
        </div>

        <!-- Tabs -->
        <div class="tabs">
          <button class="tab" :class="{ active: activeTab === 'inbox' }" @click="activeTab = 'inbox'">
            <InboxIcon class="tab-icon" /> Inbox
          </button>
          <button class="tab" :class="{ active: activeTab === 'sent' }" @click="activeTab = 'sent'">
            <SendIcon class="tab-icon" /> Sent
          </button>
          <button class="tab" :class="{ active: activeTab === 'delivery' }" @click="activeTab = 'delivery'">
            <ForwardIcon class="tab-icon" /> Delivery
          </button>
          <button class="tab" :class="{ active: activeTab === 'email' }" @click="activeTab = 'email'">
            <MailIcon class="tab-icon" /> Email to fax
          </button>
          <button class="tab" :class="{ active: activeTab === 'settings' }" @click="activeTab = 'settings'">
            <SettingsIcon class="tab-icon" /> Settings
          </button>
        </div>

        <!-- Inbox Tab -->
        <div class="tab-content" v-if="activeTab === 'inbox'">
          <table class="fax-table">
            <thead>
              <tr>
                <th></th>
                <th>From</th>
                <th>Date/Time</th>
                <th>Pages</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!boxInbox.length"><td colspan="5" class="fax-empty">No faxes received in this box yet.</td></tr>
              <tr v-for="fax in boxInbox" :key="fax.id" :class="{ unread: !fax.read_at }">
                <td><span class="unread-dot" v-if="!fax.read_at" title="Unread"></span></td>
                <td>
                  <span class="caller-id">{{ [fax.caller_id_name, fax.caller_number].filter(Boolean).join(' · ') || 'Unknown' }}</span>
                  <span v-if="fax.phase === 'BRIDGED'" class="fax-flag">{{ fax.status === 'bridging' ? 'Passing to fax machine…' : fax.status === 'failed' ? 'Fax machine didn\'t answer' : 'Passed to fax machine' }}</span>
                  <span v-else-if="fax.status === 'receiving'" class="fax-flag">Receiving…</span>
                  <span v-else-if="fax.partial" class="fax-flag warn">Partly received</span>
                  <span v-else-if="fax.status === 'failed'" class="fax-flag bad">Failed</span>
                </td>
                <td class="nowrap">{{ when(fax.started_at || fax.created_at) }}</td>
                <td class="nowrap">{{ fax.phase === 'BRIDGED' ? '—' : `${fax.pages || 0} ${fax.pages === 1 ? 'page' : 'pages'}` }}</td>
                <td class="actions-cell">
                  <button class="btn-link" @click="handleViewFax(fax.id)" :disabled="['receiving', 'bridging'].includes(fax.status)"><EyeIcon /> View</button>
                  <button class="btn-link" @click="handleDownloadPdf(fax.id)" :disabled="!fax.pages"><DownloadIcon /> PDF</button>
                  <button class="btn-link danger" @click="handleTrashFax(fax.id, 'inbound')"><TrashIcon /></button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <!-- Sent Tab -->
        <div class="tab-content" v-if="activeTab === 'sent'">
          <table class="fax-table">
            <thead>
              <tr>
                <th>To</th>
                <th>Pages</th>
                <th>Status</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="!boxSent.length"><td colspan="4" class="fax-empty">No faxes sent from this box yet.</td></tr>
              <tr v-for="fax in boxSent" :key="fax.id">
                <td>
                  <span class="caller-id">{{ fax.callee_number }}</span>
                  <div class="fax-when">{{ when(fax.created_at) }}</div>
                </td>
                <td class="nowrap">{{ fax.pages || 0 }} {{ fax.pages === 1 ? 'page' : 'pages' }}</td>
                <td class="status-cell">
                  <span class="status-pill" :class="fax.status">{{ sentStatus(fax) }}</span>
                  <div v-if="fax.last_error && fax.status !== 'complete' && fax.last_error !== sentStatus(fax)" class="fax-err">{{ fax.last_error }}</div>
                </td>
                <td class="actions-cell">
                  <button class="btn-link" @click="handleViewFax(fax.id)"><EyeIcon /> View</button>
                  <button v-if="['queued', 'sending', 'retry'].includes(fax.status)" class="btn-link" @click="handleCancelFax(fax)"><XIcon /> Cancel</button>
                  <button v-if="['failed', 'cancelled'].includes(fax.status) && fax.phase !== 'BRIDGED'" class="btn-link" @click="handleRetryFax(fax.id)"><RefreshIcon /> Resend</button>
                  <button class="btn-link danger" @click="handleTrashFax(fax.id, 'outbound')"><TrashIcon /></button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <!-- Delivery Tab -->
        <div class="tab-content" v-if="activeTab === 'delivery'">
          <FaxDelivery :box-id="activeServer.id" :key="activeServer.id" />
        </div>

        <div class="tab-content" v-if="activeTab === 'email'">
          <FaxMailbox :box-id="activeServer.id" :key="activeServer.id" />
        </div>

        <!-- Settings Tab -->
        <div class="tab-content" v-if="activeTab === 'settings'">
          <div class="settings-grid">
            <div class="form-group">
              <label>Fax Box Name</label>
              <input v-model="activeServer.name" class="input-field">
            </div>
            <div class="form-group">
              <label>Assigned DID</label>
              <input v-model="activeServer.did" class="input-field">
            </div>
            <div class="form-group">
              <label>Extension</label>
              <input v-model="activeServer.ext" class="input-field">
            </div>
            <div class="form-group">
              <label>Email Notification</label>
              <input v-model="activeServer.email" class="input-field">
            </div>
            <div class="form-group">
              <label>Keep faxes for (days)</label>
              <input type="number" min="0" max="3650" v-model.number="activeServer.retention_days" class="input-field" :placeholder="tenantRetention === null ? 'Tenant default' : `Tenant default: ${tenantRetention}`">
              <span class="field-help">Older faxes are deleted, with their documents. 0 keeps them for good; blank follows the tenant's setting.</span>
            </div>
            <div class="form-group">
              <label class="checkbox-label">
                <input type="checkbox" v-model="activeServer.emailOnReceive">
                Email on Receive
              </label>
            </div>
          </div>
          <div class="settings-footer">
            <button class="btn-primary" @click="handleSaveSettings">Save Settings</button>
          </div>
        </div>
      </div>
    </div>
    </template>

    <SendFaxDialog v-if="showComposeModal" :default-box-id="activeServer?.id" @close="showComposeModal = false" @sent="onSent" />
    <FaxViewer v-if="viewingId" :job-id="viewingId" @close="viewingId = null" @changed="onViewerChanged" />
  </div>
</template>

<script setup>
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { 
  Plus as PlusIcon, Send as SendIcon, Printer as PrinterIcon, Phone as PhoneIcon,
  Mail as MailIcon, Settings as SettingsIcon, Inbox as InboxIcon, Eye as EyeIcon,
  Download as DownloadIcon, Trash2 as TrashIcon, RefreshCw as RefreshIcon, X as XIcon,
  Forward as ForwardIcon,
} from 'lucide-vue-next'
import { faxAPI, tenantSettingsAPI } from '@/services/api'
import FaxViewer from '@/components/fax/FaxViewer.vue'
import SendFaxDialog from '@/components/fax/SendFaxDialog.vue'
import FaxPolicy from '@/components/fax/FaxPolicy.vue'
import FaxDelivery from '@/components/fax/FaxDelivery.vue'
import FaxMailbox from '@/components/fax/FaxMailbox.vue'
import FaxLive from '@/components/fax/FaxLive.vue'

const activeTab = ref('inbox')
const pageView = ref('boxes')
const showComposeModal = ref(false)
const showNewServerModal = ref(false)

// Server state - loaded from API
const servers = ref([])
const activeServer = ref(null)

// Fax data - loaded from API
const inboxData = ref([])
const sentData = ref([])


// Computed aggregates from server data
const unreadByBox = computed(() => {
  const out = {}
  for (const f of inboxData.value) if (!f.read_at && f.fax_box_id && f.status !== 'receiving') out[f.fax_box_id] = (out[f.fax_box_id] || 0) + 1
  return out
})
const totalInbox = computed(() => Object.values(unreadByBox.value).reduce((a, b) => a + b, 0))
const boxInbox = computed(() => inboxData.value.filter(f => f.fax_box_id === activeServer.value?.id))
const totalSent = computed(() => {
  const today = new Date().toDateString()
  return sentData.value.filter(f => f.success && new Date(f.created_at).toDateString() === today).length
})
const pendingCount = computed(() => sentData.value.filter(f => ['queued', 'sending', 'retry'].includes(f.status)).length)
const boxSent = computed(() => sentData.value.filter(f => f.fax_box_id === activeServer.value?.id))
const sentStatus = (f) => {
  if (f.phase === 'BRIDGED') return { bridging: 'Fax machine sending…', complete: 'Sent by fax machine', failed: 'Fax machine call failed' }[f.status] || f.status
  if (f.status === 'retry' && f.next_retry_at) return `Retry at ${new Date(f.next_retry_at).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}`
  if (f.status === 'sending' && f.attempts > 1) return `Sending (attempt ${f.attempts})`
  return { complete: 'Sent', queued: 'Queued', sending: 'Sending', failed: 'Failed', cancelled: 'Cancelled' }[f.status] || f.status
}
const onSent = () => { activeTab.value = 'sent'; loadSent() }
const handleCancelFax = async (fax) => {
  if (!confirm(`Stop sending the fax to ${fax.callee_number}?`)) return
  await faxAPI.cancel(fax.id)
  await loadSent()
}
let sentTimer = null
onMounted(() => {
  sentTimer = setInterval(() => { if (pendingCount.value) loadSent() }, 5000)
})
onBeforeUnmount(() => clearInterval(sentTimer))
const when = (t) => t ? new Date(t).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }) : ''
const viewingId = ref(null)
const onViewerChanged = (job) => {
  const row = inboxData.value.find(f => f.id === job?.id)
  if (row) row.read_at = job.read_at
}

// Each box's stored retention, and what a box without its own gets.
let savedRetention = {}
const tenantRetention = ref(null)
const loadTenantRetention = async () => {
  try {
    const { data } = await tenantSettingsAPI.listSettingValues()
    tenantRetention.value = data.find(s => s.module === 'fax' && s.key === 'retention_days')?.value ?? null
  } catch { /* the placeholder just doesn't say */ }
}

// Data loading - atomic, predictable, fail loud
const loadServers = async () => {
  const { data } = await faxAPI.listBoxes()
  servers.value = data
  savedRetention = Object.fromEntries(data.map(b => [b.id, b.retention_days ?? null]))
  if (!activeServer.value && servers.value.length > 0) {
    activeServer.value = servers.value[0]
  }
}

const loadInbox = async () => {
  const { data } = await faxAPI.listInbox({ limit: 200 })
  inboxData.value = data
}

const loadSent = async () => {
  const { data } = await faxAPI.listSent({ limit: 200 })
  sentData.value = data
}

onMounted(async () => {
  loadTenantRetention()
  await Promise.all([loadServers(), loadInbox(), loadSent()])
})

// Button handlers - each is a pure async operation with early exit
const handleSaveSettings = async () => {
  if (!activeServer.value) return
  try {
    const { retention_days, ...box } = activeServer.value
    const days = retention_days === '' || retention_days === undefined ? null : retention_days
    // Only when it changed: a locked value refuses any write.
    if (days !== savedRetention[box.id]) box.retention_days = days
    await faxAPI.updateBox(box.id, box)
    savedRetention[box.id] = days
  } catch (e) {
    alert(e.response?.data?.error || "Couldn't save the fax box.")
  }
}


const handleViewFax = (faxId) => { viewingId.value = faxId }

const handleDownloadPdf = async (faxId) => {
  const { data } = await faxAPI.download(faxId)
  const url = URL.createObjectURL(data)
  const link = document.createElement('a')
  link.href = url
  link.download = `fax-${faxId}.pdf`
  link.click()
}

const handleTrashFax = async (faxId, direction) => {
  if (!confirm('Delete this fax?')) return
  await faxAPI.delete(faxId)
  if (direction === 'inbound') {
    inboxData.value = inboxData.value.filter(f => f.id !== faxId)
  } else {
    sentData.value = sentData.value.filter(f => f.id !== faxId)
  }
}

const handleRetryFax = async (faxId) => {
  await faxAPI.resend(faxId)
  await loadSent()
}

const editServer = (server) => { /* open edit modal */ }
</script>

<style scoped>
.fax-page { padding: 0; }
.fax-err { font-size: 12px; color: var(--text-muted); margin-top: 2px; }
.fax-when { font-size: 12px; color: var(--text-muted); margin-top: 2px; white-space: nowrap; }
.status-pill.retry, .status-pill.queued, .status-pill.sending { background: #fef3c7; color: #92400e; }
.status-pill.complete { background: #dcfce7; color: #166534; }
.status-pill.failed { background: #fee2e2; color: #991b1b; }
.status-pill.cancelled { background: #f1f5f9; color: #475569; }
.fax-empty { padding: 32px; text-align: center; color: var(--text-muted); font-size: 13px; }
.unread-dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; background: var(--primary-color); }
.fax-flag { margin-left: 8px; font-size: 11px; font-weight: 600; padding: 1px 8px; border-radius: 999px; background: #e0e7ff; color: #3730a3; }
.fax-flag.warn { background: #fef3c7; color: #92400e; }
.fax-flag.bad { background: #fee2e2; color: #991b1b; }
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 20px; }
.header-content h2 { margin: 0 0 4px; }
.header-actions { display: flex; gap: 8px; }
.btn-primary, .btn-secondary { display: flex; align-items: center; gap: 6px; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-icon { width: 14px; height: 14px; }

.stats-row { display: flex; gap: 16px; margin-bottom: 20px; }
.stat-card { flex: 1; background: white; border: 1px solid var(--border-color); border-radius: 8px; padding: 16px; text-align: center; }
.stat-card.highlight { border-color: var(--primary-color); background: #f0f9ff; }
.stat-card.alert { border-color: #f59e0b; background: #fffbeb; }
.stat-link { font: inherit; cursor: pointer; }
.stat-link:hover { border-color: var(--primary-color); }
.field-help { display: block; font-size: 12px; color: var(--text-muted); margin-top: 4px; }
.stat-value { font-size: 28px; font-weight: 700; color: var(--text-primary); }
.stat-label { font-size: 11px; color: var(--text-muted); text-transform: uppercase; margin-top: 4px; }

.page-tabs { display: flex; gap: 4px; border-bottom: 1px solid var(--border-color); margin-bottom: 16px; }
.page-tabs button { background: none; border: none; border-bottom: 2px solid transparent; padding: 8px 14px; font-size: 13px; font-weight: 500; color: var(--text-muted); cursor: pointer; margin-bottom: -1px; }
.page-tabs button.active { color: var(--primary-color); border-bottom-color: var(--primary-color); }
.fax-layout { display: grid; grid-template-columns: 240px minmax(0, 1fr); gap: 20px; min-height: 400px; }

.fax-sidebar { background: white; border: 1px solid var(--border-color); border-radius: 8px; overflow: hidden; }
.sidebar-header { background: #f8fafc; padding: 12px 16px; font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); border-bottom: 1px solid var(--border-color); }
.server-item { display: flex; align-items: center; gap: 12px; padding: 12px 16px; cursor: pointer; border-bottom: 1px solid var(--border-color); transition: all 0.2s; }
.server-item:hover { background: #f8fafc; }
.server-item.active { background: #eff6ff; border-left: 3px solid var(--primary-color); }
.server-icon { width: 32px; height: 32px; background: #f1f5f9; border-radius: 6px; display: flex; align-items: center; justify-content: center; color: var(--text-muted); }
.server-icon svg { width: 16px; height: 16px; }
.server-info { flex: 1; }
.server-name { font-size: 13px; font-weight: 600; color: var(--text-primary); }
.server-did { font-size: 11px; color: var(--text-muted); }
.server-badge { background: var(--primary-color); color: white; font-size: 10px; font-weight: 600; padding: 2px 6px; border-radius: 10px; }

.fax-main { display: flex; flex-direction: column; }
.server-header { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 16px; }
.server-details h3 { margin: 0 0 4px; font-size: 16px; }
.server-meta { display: flex; gap: 16px; font-size: 12px; color: var(--text-muted); }
.server-meta span { display: flex; align-items: center; gap: 4px; }
.server-meta svg { width: 12px; height: 12px; }
.btn-icon-sm { width: 32px; height: 32px; background: white; border: 1px solid var(--border-color); border-radius: 6px; display: flex; align-items: center; justify-content: center; cursor: pointer; color: var(--text-muted); }
.btn-icon-sm:hover { color: var(--primary-color); border-color: var(--primary-color); }
.btn-icon-sm svg { width: 14px; height: 14px; }

.tabs { display: flex; gap: 2px; border-bottom: 1px solid var(--border-color); }
.tab { display: flex; align-items: center; gap: 6px; padding: 10px 16px; background: transparent; border: 1px solid transparent; border-bottom: none; cursor: pointer; font-size: 13px; font-weight: 500; color: var(--text-muted); border-radius: 6px 6px 0 0; }
.tab.active { background: white; border-color: var(--border-color); color: var(--primary-color); margin-bottom: -1px; }
.tab-icon { width: 14px; height: 14px; }
.tab-content { background: white; border: 1px solid var(--border-color); border-top: none; padding: 20px; border-radius: 0 0 8px 8px; flex: 1; overflow-x: auto; }

.fax-table { width: 100%; border-collapse: collapse; }
.fax-table th { text-align: left; padding: 10px 12px; font-size: 10px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); border-bottom: 1px solid var(--border-color); }
.fax-table td { padding: 12px 10px; border-bottom: 1px solid var(--border-color); font-size: 13px; }
.fax-table tr:hover { background: #f8fafc; }
.fax-table tr.unread { font-weight: 600; background: #fefce8; }
.caller-id { font-family: monospace; }
.actions-cell { white-space: nowrap; }
.actions-cell .btn-link { display: inline-flex; margin-right: 8px; padding: 0; vertical-align: middle; }
.btn-link { display: flex; align-items: center; gap: 4px; background: none; border: none; color: var(--primary-color); font-size: 11px; font-weight: 500; cursor: pointer; }
.btn-link svg { width: 12px; height: 12px; }
.btn-link.danger { color: #ef4444; }
.status-pill { font-size: 10px; font-weight: 600; padding: 3px 8px; border-radius: 4px; }
.fax-table .nowrap { white-space: nowrap; }
.fax-table .status-cell { min-width: 120px; }

.settings-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; max-width: 600px; }
.form-group { margin-bottom: 0; }
.form-group label { display: block; font-size: 11px; font-weight: 600; text-transform: uppercase; color: var(--text-muted); margin-bottom: 6px; }
.input-field { width: 100%; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; box-sizing: border-box; }
.checkbox-label { display: flex !important; align-items: center; gap: 8px; font-size: 12px !important; cursor: pointer; text-transform: none !important; }
.settings-footer { margin-top: 20px; padding-top: 16px; border-top: 1px solid var(--border-color); }

/* Modal */
.modal-overlay { position: fixed; inset: 0; background: rgba(0,0,0,0.5); z-index: 100; display: flex; align-items: center; justify-content: center; }
.modal-card { background: white; border-radius: 12px; width: 90%; max-width: 480px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; font-size: 16px; }
.close-btn { width: 28px; height: 28px; border: none; background: #f1f5f9; border-radius: 6px; font-size: 18px; cursor: pointer; }
.modal-body { padding: 20px; }
.modal-body .form-group { margin-bottom: 16px; }
.modal-footer { display: flex; justify-content: flex-end; gap: 10px; padding: 16px 20px; border-top: 1px solid var(--border-color); }
.file-upload { border: 2px dashed var(--border-color); border-radius: 8px; padding: 24px; text-align: center; }
.file-upload input { display: none; }
.file-label { color: var(--text-muted); cursor: pointer; font-size: 13px; }
</style>
