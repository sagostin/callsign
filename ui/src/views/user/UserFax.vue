<template>
  <div class="fax-page">
    <div class="view-header">
      <div class="header-content">
        <h2>My Faxes</h2>
        <p class="text-muted text-sm">Send and receive faxes from your assigned fax number.</p>
      </div>
      <button v-if="boxes.length" class="btn-primary" @click="openSend()">
        <SendIcon class="btn-icon" />
        Send New Fax
      </button>
    </div>

    <p v-if="loaded && !boxes.length" class="no-box">You have no fax box yet. An administrator can give your extension one under Fax Server.</p>

    <!-- Stats Row -->
    <div class="stats-row">
      <div class="stat-card">
        <div class="stat-icon inbox"><InboxIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ inboxData.length }}</span>
          <span class="stat-label">Inbox</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon sent"><SendIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ sentData.filter(f => f.status === 'complete').length }}</span>
          <span class="stat-label">Sent</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon pending"><ClockIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ pendingFaxes.length }}</span>
          <span class="stat-label">Pending</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon fax-number"><PhoneIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value mono">{{ myFaxNumbers || '—' }}</span>
          <span class="stat-label">{{ boxes.length > 1 ? 'Your fax numbers' : 'Your fax number' }}</span>
        </div>
      </div>
    </div>

    <!-- Tabs -->
    <div class="tabs">
      <button class="tab" :class="{ active: activeTab === 'inbox' }" @click="activeTab = 'inbox'">
        <InboxIcon class="tab-icon" /> Inbox
        <span class="tab-badge" v-if="unreadCount">{{ unreadCount }}</span>
      </button>
      <button class="tab" :class="{ active: activeTab === 'sent' }" @click="activeTab = 'sent'">
        <SendIcon class="tab-icon" /> Sent
      </button>
      <button class="tab" :class="{ active: activeTab === 'pending' }" @click="activeTab = 'pending'">
        <ClockIcon class="tab-icon" /> Pending
        <span class="tab-badge" v-if="pendingFaxes.length">{{ pendingFaxes.length }}</span>
      </button>
    </div>

    <!-- INBOX TAB -->
    <div class="tab-content" v-if="activeTab === 'inbox'">
      <div class="inbox-filter">
        <label><input type="checkbox" v-model="unreadOnly" /> Unread only</label>
      </div>
      <p v-if="!shownInbox.length" class="inbox-empty">{{ unreadOnly ? 'No unread faxes.' : 'No faxes received yet.' }}</p>
      <div class="fax-list">
        <div class="fax-item" v-for="fax in shownInbox" :key="fax.id" :class="{ unread: !fax.read }">
          <div class="fax-icon incoming">
            <FileDownIcon class="icon-sm" />
          </div>
          <div class="fax-main">
            <div class="fax-header">
              <span class="fax-from">{{ fax.from }}</span>
              <span class="fax-date">{{ fax.date }}</span>
            </div>
            <div class="fax-meta">
              <span class="meta-item"><FileIcon class="meta-icon" /> {{ fax.pages }} {{ fax.pages === 1 ? 'page' : 'pages' }}</span>
              <span class="meta-item"><InboxIcon class="meta-icon" /> {{ fax.box }}</span>
              <span v-if="fax.receiving" class="fax-flag">Receiving…</span>
              <span v-else-if="fax.partial" class="fax-flag warn">Partly received</span>
              <span v-else-if="fax.failed" class="fax-flag bad">Failed</span>
            </div>
          </div>
          <div class="fax-actions">
            <button class="action-btn" @click="viewFax(fax)" title="View" :disabled="fax.receiving"><EyeIcon class="icon-sm" /></button>
            <button class="action-btn" @click="downloadFax(fax)" title="Download"><DownloadIcon class="icon-sm" /></button>
            <button class="action-btn" @click="forwardFax(fax)" title="Forward"><ForwardIcon class="icon-sm" /></button>
            <button class="action-btn danger" @click="deleteFax(fax)" title="Delete"><TrashIcon class="icon-sm" /></button>
          </div>
        </div>
      </div>
    </div>

    <!-- SENT TAB -->
    <div class="tab-content" v-else-if="activeTab === 'sent'">
      <p v-if="!sentData.length" class="inbox-empty">No faxes sent yet.</p>
      <div class="fax-list">
        <div class="fax-item" v-for="fax in sentData" :key="fax.id">
          <div class="fax-icon outgoing">
            <FileUpIcon class="icon-sm" />
          </div>
          <div class="fax-main">
            <div class="fax-header">
              <span class="fax-to">To: {{ fax.to }}</span>
              <span class="fax-date">{{ fax.date }}</span>
            </div>
            <div class="fax-meta">
              <span class="meta-item"><FileIcon class="meta-icon" /> {{ fax.pages }} {{ fax.pages === 1 ? 'page' : 'pages' }}</span>
              <span class="status-badge" :class="fax.status">{{ statusLabel(fax.status) }}</span>
              <span v-if="fax.error && fax.status !== 'complete'" class="meta-item">{{ fax.error }}</span>
            </div>
          </div>
          <div class="fax-actions">
            <button class="action-btn" @click="viewFax(fax)" title="View"><EyeIcon class="icon-sm" /></button>
            <button class="action-btn" @click="resendFax(fax)" title="Send again" v-if="fax.status === 'failed' || fax.status === 'cancelled'"><RefreshCwIcon class="icon-sm" /></button>
            <button class="action-btn" @click="forwardFax(fax)" title="Forward" v-if="fax.status === 'complete'"><ForwardIcon class="icon-sm" /></button>
            <button class="action-btn danger" @click="deleteFax(fax)" title="Delete"><TrashIcon class="icon-sm" /></button>
          </div>
        </div>
      </div>
    </div>

    <!-- PENDING TAB -->
    <div class="tab-content" v-else-if="activeTab === 'pending'">
      <div class="fax-list" v-if="pendingFaxes.length">
        <div class="fax-item pending" v-for="fax in pendingFaxes" :key="fax.id">
          <div class="fax-icon processing">
            <LoaderIcon class="icon-sm" :class="{ spinning: fax.status === 'sending' }" />
          </div>
          <div class="fax-main">
            <div class="fax-header">
              <span class="fax-to">To: {{ fax.to }}</span>
              <span class="fax-status">{{ fax.statusText }}</span>
            </div>
            <div class="fax-meta">
              <span class="meta-item"><FileIcon class="meta-icon" /> {{ fax.pages }} {{ fax.pages === 1 ? 'page' : 'pages' }}</span>
              <span v-if="fax.error" class="meta-item">Last try: {{ fax.error }}</span>
            </div>
          </div>
          <div class="fax-actions">
            <button class="action-btn" @click="viewFax(fax)" title="View"><EyeIcon class="icon-sm" /></button>
            <button class="action-btn danger" @click="cancelFax(fax)" title="Cancel"><XIcon class="icon-sm" /></button>
          </div>
        </div>
      </div>
      <div class="empty-state" v-else>
        <ClockIcon class="empty-icon" />
        <p>No faxes waiting to be sent</p>
      </div>
    </div>

    <!-- SEND / FORWARD -->
    <SendFaxDialog v-if="sendOpen" :forward-job="forwarding" @close="sendOpen = false" @sent="onSent" />

    <!-- VIEW FAX -->
    <FaxViewer v-if="viewingFax" :job-id="viewingFax.id" @close="viewingFax = null" @changed="onViewerChanged" />
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, onBeforeUnmount, inject } from 'vue'
import {
  Send as SendIcon, Inbox as InboxIcon, Clock as ClockIcon, Phone as PhoneIcon,
  FileDown as FileDownIcon, FileUp as FileUpIcon, File as FileIcon,
  Eye as EyeIcon, Download as DownloadIcon, Forward as ForwardIcon, Trash2 as TrashIcon,
  RefreshCw as RefreshCwIcon, Loader as LoaderIcon, X as XIcon
} from 'lucide-vue-next'
import { faxAPI } from '../../services/api'
import FaxViewer from '@/components/fax/FaxViewer.vue'
import SendFaxDialog from '@/components/fax/SendFaxDialog.vue'

const toast = inject('toast')
const activeTab = ref('inbox')
const viewingFax = ref(null)
const sendOpen = ref(false)
const forwarding = ref(null)

const boxes = ref([])
const loaded = ref(false)
const myFaxNumbers = computed(() => boxes.value.map(b => b.did).filter(Boolean).join(', '))

const inboxData = ref([])
const sentData = ref([])
const pendingFaxes = ref([])

const unreadCount = computed(() => inboxData.value.filter(f => !f.read).length)
const unreadOnly = ref(false)
const shownInbox = computed(() => unreadOnly.value ? inboxData.value.filter(f => !f.read) : inboxData.value)

const when = (t) => t ? new Date(t).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }) : ''
const errMsg = (err, fallback) => err?.response?.data?.error || err?.message || fallback
const statusLabel = (s) => ({ complete: 'Sent', failed: 'Failed', cancelled: 'Cancelled' }[s] || s)

const pendingText = (f) => {
  if (f.status === 'sending') return f.attempts > 1 ? `Sending (attempt ${f.attempts})` : 'Sending…'
  if (f.status === 'retry' && f.next_retry_at) return `Trying again at ${new Date(f.next_retry_at).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}`
  return 'Waiting to send'
}

const fetchInbox = async () => {
  try {
    const res = await faxAPI.listInbox()
    const data = res.data || []
    inboxData.value = data.map(f => ({
      id: f.id,
      date: when(f.started_at || f.created_at),
      from: [f.caller_id_name, f.caller_number].filter(Boolean).join(' · ') || 'Unknown',
      pages: f.pages || 0,
      box: f.fax_box?.name || 'Fax',
      read: !!f.read_at,
      partial: !!f.partial,
      failed: f.status === 'failed',
      receiving: f.status === 'receiving'
    }))
  } catch (err) {
    inboxData.value = []
  }
}

// Sent and pending both come from the outbound list.
const fetchOutbound = async () => {
  try {
    const res = await faxAPI.listSent({ limit: 200 })
    const rows = (res.data || []).map(f => ({
      id: f.id,
      date: when(f.completed_at || f.created_at),
      to: f.callee_number || '',
      pages: f.pages || 0,
      status: f.status,
      attempts: f.attempts || 0,
      next_retry_at: f.next_retry_at,
      error: f.last_error || '',
      label: `the fax to ${f.callee_number}`,
    }))
    const waiting = ['queued', 'sending', 'retry']
    pendingFaxes.value = rows.filter(r => waiting.includes(r.status)).map(r => ({ ...r, statusText: pendingText(r) }))
    sentData.value = rows.filter(r => !waiting.includes(r.status))
  } catch (err) {
    sentData.value = []
    pendingFaxes.value = []
  }
}

const fetchBoxes = async () => {
  try {
    const res = await faxAPI.listBoxes()
    boxes.value = res.data || []
    loaded.value = true
  } catch { boxes.value = [] }
}

const refresh = () => Promise.all([fetchInbox(), fetchOutbound()])

// While faxes are on their way, check on them.
let timer = null
onMounted(async () => {
  await Promise.all([fetchBoxes(), refresh()])
  timer = setInterval(() => { if (pendingFaxes.value.length) fetchOutbound() }, 5000)
})
onBeforeUnmount(() => clearInterval(timer))

const openSend = () => { forwarding.value = null; sendOpen.value = true }
const forwardFax = (fax) => {
  forwarding.value = { id: fax.id, label: fax.label || `the fax from ${fax.from}`, pages: fax.pages }
  sendOpen.value = true
}
const onSent = () => {
  activeTab.value = 'pending'
  fetchOutbound()
}

// The viewer loads the fax, which marks it read on the server.
const viewFax = (fax) => { viewingFax.value = fax }
const onViewerChanged = (job) => {
  const row = inboxData.value.find(f => f.id === job?.id)
  if (row) row.read = !!job.read_at
}

const downloadFax = async (fax) => {
  try {
    const res = await faxAPI.download(fax.id)
    const url = window.URL.createObjectURL(res.data)
    const a = document.createElement('a')
    a.href = url
    a.download = `fax-${fax.id}.pdf`
    a.click()
    window.URL.revokeObjectURL(url)
  } catch (err) {
    toast?.error(errMsg(err, 'Download failed'))
  }
}

const deleteFax = async (fax) => {
  if (!(await askFirst('Delete this fax?', 'Delete'))) return
  try {
    await faxAPI.delete(fax.id)
    inboxData.value = inboxData.value.filter(f => f.id !== fax.id)
    sentData.value = sentData.value.filter(f => f.id !== fax.id)
    toast?.success('Fax deleted')
  } catch (err) {
    toast?.error(errMsg(err, 'Failed to delete fax'))
  }
}

const resendFax = async (fax) => {
  try {
    await faxAPI.resend(fax.id)
    toast?.success(`Sending the fax to ${fax.to} again`)
    activeTab.value = 'pending'
    fetchOutbound()
  } catch (err) {
    toast?.error(errMsg(err, 'Failed to send the fax again'))
  }
}

const cancelFax = async (fax) => {
  if (!(await askFirst(`Stop sending the fax to ${fax.to}?`, 'Stop'))) return
  try {
    await faxAPI.cancel(fax.id)
    toast?.success('Fax cancelled')
    fetchOutbound()
  } catch (err) {
    toast?.error(errMsg(err, 'Failed to cancel the fax'))
  }
}
</script>

<style scoped>
.fax-page { padding: 0; }

.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }
.header-content h2 { margin: 0 0 4px; }

/* Stats */
.stats-row { display: grid; grid-template-columns: repeat(4, 1fr); gap: 16px; margin-bottom: var(--spacing-lg); }
.stat-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; display: flex; align-items: center; gap: 12px; }
.stat-icon { width: 40px; height: 40px; border-radius: 10px; display: flex; align-items: center; justify-content: center; }
.stat-icon .icon { width: 20px; height: 20px; }
.stat-icon.inbox { background: #dbeafe; color: #2563eb; }
.stat-icon.sent { background: #dcfce7; color: #16a34a; }
.stat-icon.pending { background: #fef3c7; color: #b45309; }
.stat-icon.fax-number { background: #f3e8ff; color: #7c3aed; }
.stat-info { display: flex; flex-direction: column; }
.stat-value { font-size: 18px; font-weight: 700; }
.stat-value.mono { font-family: monospace; font-size: 14px; }
.stat-label { font-size: 12px; color: var(--text-muted); }

/* Tabs */
.tabs { display: flex; gap: 2px; border-bottom: 1px solid var(--border-color); }
.tab { display: flex; align-items: center; gap: 6px; padding: 10px 16px; background: transparent; border: 1px solid transparent; border-bottom: none; cursor: pointer; font-size: 13px; font-weight: 500; color: var(--text-muted); border-radius: 4px 4px 0 0; }
.tab.active { background: white; border-color: var(--border-color); color: var(--primary-color); margin-bottom: -1px; }
.tab-icon { width: 16px; height: 16px; }
.tab-badge { background: #ef4444; color: white; font-size: 10px; font-weight: 700; padding: 2px 6px; border-radius: 10px; }
.tab-content { background: white; border: 1px solid var(--border-color); border-top: none; padding: 20px; border-radius: 0 0 var(--radius-md) var(--radius-md); min-height: 300px; }

/* Fax List */
.fax-list { display: flex; flex-direction: column; gap: 8px; }

.fax-item {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 16px;
  background: var(--bg-app);
  border-radius: var(--radius-sm);
  transition: all 0.15s;
}
.fax-item:hover { background: #f1f5f9; }
.fax-item.unread { background: #eff6ff; border-left: 3px solid var(--primary-color); }
.fax-item.pending { background: #fef3c7; }
.fax-flag { font-size: 11px; font-weight: 600; padding: 1px 8px; border-radius: 999px; background: #e0e7ff; color: #3730a3; }
.fax-flag.warn { background: #fef3c7; color: #92400e; }
.fax-flag.bad { background: #fee2e2; color: #991b1b; }
.inbox-filter { display: flex; justify-content: flex-end; padding: 8px 0; font-size: 13px; color: var(--text-muted); }
.inbox-filter label { display: flex; align-items: center; gap: 6px; cursor: pointer; }
.inbox-empty { padding: 32px; text-align: center; color: var(--text-muted); font-size: 13px; }

.fax-icon { flex-shrink: 0; width: 40px; height: 40px; border-radius: 10px; display: flex; align-items: center; justify-content: center; }
.fax-icon.incoming { background: #dcfce7; color: #16a34a; }
.fax-icon.outgoing { background: #dbeafe; color: #2563eb; }
.fax-icon.processing { background: #fef3c7; color: #b45309; }

.fax-main { flex: 1; }
.fax-header { display: flex; justify-content: space-between; margin-bottom: 4px; }
.fax-from, .fax-to { font-weight: 600; font-size: 14px; }
.fax-date { font-size: 12px; color: var(--text-muted); }
.fax-status { font-size: 12px; color: var(--text-muted); font-style: italic; }

.fax-meta { display: flex; gap: 16px; }
.meta-item { display: flex; align-items: center; gap: 4px; font-size: 12px; color: var(--text-muted); }
.meta-icon { width: 12px; height: 12px; }

.status-badge { font-size: 10px; font-weight: 700; padding: 3px 8px; border-radius: 4px; text-transform: uppercase; }
.status-badge.complete, .status-badge.sent { background: #dcfce7; color: #16a34a; }
.status-badge.cancelled { background: #f1f5f9; color: #475569; }
.status-badge.failed { background: #fee2e2; color: #dc2626; }

.progress-bar { height: 4px; background: rgba(0,0,0,0.1); border-radius: 2px; margin: 8px 0; overflow: hidden; }
.progress-bar.small { height: 3px; margin: 4px 0; }
.progress-fill { height: 100%; background: var(--primary-color); border-radius: 2px; transition: width 0.3s; }

.fax-actions { display: flex; gap: 4px; }
.action-btn { width: 32px; height: 32px; border-radius: 6px; border: 1px solid var(--border-color); background: white; cursor: pointer; display: flex; align-items: center; justify-content: center; color: var(--text-muted); transition: all 0.15s; }
.action-btn:hover { border-color: var(--primary-color); color: var(--primary-color); }
.action-btn.danger:hover { border-color: #ef4444; color: #ef4444; }

.empty-state { text-align: center; padding: 48px; color: var(--text-muted); }
.empty-icon { width: 48px; height: 48px; opacity: 0.3; margin-bottom: 16px; }

/* Send Fax Modal */
.send-fax-body { display: flex; gap: 24px; }
.send-form { flex: 1; }

.preview-panel { width: 280px; background: var(--bg-app); border-radius: var(--radius-sm); display: flex; flex-direction: column; }
.preview-header { display: flex; justify-content: space-between; padding: 12px; border-bottom: 1px solid var(--border-color); font-size: 12px; font-weight: 600; }
.preview-pages { color: var(--text-muted); }
.preview-content { flex: 1; display: flex; flex-direction: column; align-items: center; justify-content: center; padding: 16px; min-height: 300px; }

.preview-loading, .preview-empty { display: flex; flex-direction: column; align-items: center; gap: 12px; color: var(--text-muted); font-size: 12px; text-align: center; }
.preview-spinner { width: 32px; height: 32px; }
.preview-empty-icon { width: 48px; height: 48px; opacity: 0.3; }
.processing-progress { display: flex; align-items: center; gap: 8px; width: 100%; }

.preview-ready { width: 100%; }
.preview-page { background: white; border: 1px solid var(--border-color); border-radius: 4px; overflow: hidden; margin-bottom: 12px; }
.preview-image { width: 100%; display: block; }
.preview-nav { display: flex; align-items: center; justify-content: center; gap: 12px; font-size: 11px; color: var(--text-muted); }
.preview-nav button { width: 28px; height: 28px; border-radius: 4px; border: 1px solid var(--border-color); background: white; cursor: pointer; display: flex; align-items: center; justify-content: center; }
.preview-nav button:disabled { opacity: 0.5; cursor: not-allowed; }

/* File Drop Zone */
.file-drop-zone {
  border: 2px dashed var(--border-color);
  border-radius: var(--radius-sm);
  padding: 24px;
  text-align: center;
  cursor: pointer;
  transition: all 0.2s;
}
.file-drop-zone:hover, .file-drop-zone.dragover { border-color: var(--primary-color); background: var(--primary-light); }
.file-drop-zone.has-files { border-style: solid; padding: 12px; }

.drop-placeholder { display: flex; flex-direction: column; align-items: center; gap: 8px; color: var(--text-muted); }
.upload-icon { width: 32px; height: 32px; opacity: 0.5; }

.file-list { display: flex; flex-direction: column; gap: 8px; }
.file-item { display: flex; align-items: center; gap: 10px; padding: 8px; background: white; border-radius: 4px; }
.file-icon { width: 20px; height: 20px; color: var(--primary-color); }
.file-info { flex: 1; text-align: left; }
.file-name { font-size: 13px; font-weight: 500; display: block; }
.file-size { font-size: 11px; color: var(--text-muted); }
.remove-file { width: 20px; height: 20px; border: none; background: none; cursor: pointer; color: var(--text-muted); display: flex; align-items: center; justify-content: center; }
.remove-file:hover { color: #ef4444; }

/* Fax Viewer */
.fax-viewer { display: flex; flex-direction: column; align-items: center; }
.viewer-page { background: white; border: 1px solid var(--border-color); border-radius: 4px; margin-bottom: 16px; overflow: hidden; max-height: 60vh; overflow-y: auto; }
.viewer-image { width: 100%; max-width: 600px; display: block; }
.viewer-pdf { width: 100%; height: 600px; border: none; }
.viewer-nav { display: flex; align-items: center; gap: 16px; }
.viewer-nav button { width: 32px; height: 32px; border-radius: 4px; border: 1px solid var(--border-color); background: white; cursor: pointer; display: flex; align-items: center; justify-content: center; }

/* Form */
.form-group { display: flex; flex-direction: column; gap: 6px; margin-bottom: 16px; }
.form-group label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.input-field { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; }
.input-field.textarea { resize: vertical; min-height: 60px; }
.checkbox-row { display: flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }

/* Modal */
.modal-overlay { position: fixed; inset: 0; z-index: 100; display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,0.5); }
.modal-card { background: white; border-radius: var(--radius-md); width: 100%; max-width: 480px; max-height: 90vh; display: flex; flex-direction: column; }
.modal-card.large { max-width: 720px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { font-size: 16px; font-weight: 700; margin: 0; }
.modal-body { padding: 20px; overflow-y: auto; }
.modal-actions { display: flex; justify-content: flex-end; gap: 12px; padding: 16px 20px; border-top: 1px solid var(--border-color); }

/* Buttons */
.btn-primary { display: flex; align-items: center; gap: 6px; background-color: var(--primary-color); color: white; border: none; padding: 10px 20px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-secondary { display: flex; align-items: center; gap: 6px; background: white; border: 1px solid var(--border-color); padding: 10px 20px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.btn-icon { background: none; border: none; cursor: pointer; color: var(--text-muted); padding: 4px; width: 16px; height: 16px; }

.icon-sm { width: 16px; height: 16px; }
.icon-xs { width: 12px; height: 12px; }
.icon { width: 20px; height: 20px; }

.spinning { animation: spin 1s linear infinite; }
@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }

.no-box { margin: 0 0 16px; padding: 12px 16px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 13px; color: var(--text-muted); }

@media (max-width: 768px) {
  .stats-row { grid-template-columns: 1fr 1fr; gap: 12px; }
  .stat-card { padding: 12px; min-width: 0; }
  .stat-info { min-width: 0; }
  .stat-value { overflow-wrap: anywhere; }
  .tab { padding: 10px 8px; }
  .tab-icon { display: none; }
  .tab-content { padding: 12px; }
  .fax-item { flex-wrap: wrap; gap: 12px; padding: 12px; }
  .fax-main { min-width: 0; flex: 1 1 0; }
  .fax-header, .fax-meta { flex-wrap: wrap; gap: 4px 12px; }
  .fax-actions { flex-basis: 100%; justify-content: flex-end; gap: 8px; }
  .action-btn { width: 40px; height: 40px; }
}
</style>
