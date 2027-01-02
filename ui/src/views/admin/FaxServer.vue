<template>
  <div class="fax-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Fax Server</h2>
      </div>
      <div class="header-actions">
        <button class="btn-secondary" @click="showComposeModal = true">
          <SendIcon class="btn-icon" /> Send Fax
        </button>
        <button class="btn-primary" @click="$router.push('/admin/fax/new')">
          <PlusIcon class="btn-icon" /> New Fax Box
        </button>
      </div>
    </div>

    <div class="tabs" role="tablist">
      <button role="tab" class="tab" :aria-selected="pageView === 'boxes'" :class="{ active: pageView === 'boxes' }" @click="pageView = 'boxes'">Fax boxes</button>
      <button role="tab" class="tab" :aria-selected="pageView === 'live'" :class="{ active: pageView === 'live' }" @click="pageView = 'live'">Live</button>
      <button role="tab" class="tab" :aria-selected="pageView === 'delivery'" :class="{ active: pageView === 'delivery' }" @click="pageView = 'delivery'">Delivery</button>
      <button role="tab" class="tab" :aria-selected="pageView === 'policy'" :class="{ active: pageView === 'policy' }" @click="pageView = 'policy'">Negotiation</button>
    </div>

    <FaxLive v-if="pageView === 'live'" @view="handleViewFax" />
    <FaxPolicy v-else-if="pageView === 'policy'" />
    <FaxDelivery v-else-if="pageView === 'delivery'" />

    <template v-else>
    <!-- Stats -->
    <div class="stats-row">
      <div class="stat-card">
        <div class="stat-value">{{ servers.length }}</div>
        <div class="stat-label">Fax boxes</div>
      </div>
      <div class="stat-card">
        <div class="stat-value">{{ totalInbox }}</div>
        <div class="stat-label">Inbox</div>
      </div>
      <div class="stat-card">
        <div class="stat-value">{{ totalSent }}</div>
        <div class="stat-label">Sent today</div>
      </div>
      <button type="button" class="stat-card stat-link" :class="{ alert: pendingCount > 0 }" @click="pageView = 'live'">
        <div class="stat-value">{{ pendingCount }}</div>
        <div class="stat-label">Pending</div>
      </button>
    </div>

    <!-- Layout -->
    <div v-if="!servers.length" class="empty-state card-empty">
      <p>Add a fax box to receive faxes. To receive on a number, point the number (or an IVR option) at the box.</p>
    </div>
    <div v-else class="fax-layout">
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
          <div class="server-info">
            <div class="server-name">{{ server.name }}</div>
            <div class="server-did">{{ server.did }}</div>
          </div>
          <div class="server-badge" v-if="unreadByBox[server.id]">{{ unreadByBox[server.id] }}</div>
        </div>
      </div>

      <!-- Main Area -->
      <div v-if="activeServer" class="fax-main">
        <div class="server-header">
          <div class="server-details">
            <h3>{{ activeServer.name }}</h3>
            <div class="server-meta">
              <span><PhoneIcon /> {{ activeServer.did }}<template v-if="activeServer.extension"> · Ext. {{ activeServer.extension }}</template></span>
              <span v-if="activeServer.notify_emails?.length"><MailIcon /> {{ activeServer.notify_emails.join(', ') }}</span>
            </div>
          </div>
          <button class="btn-icon-sm" @click="$router.push(`/admin/fax/${activeServer.id}`)" title="Edit" :aria-label="`Edit ${activeServer.name}`">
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
        </div>

        <!-- Inbox Tab -->
        <div class="tab-content" v-if="activeTab === 'inbox'">
          <table v-stack class="fax-table">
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
                  <button :aria-label="`Delete the fax from ${fax.caller_number || 'an unknown number'}`" class="btn-link danger" @click="handleTrashFax(fax.id, 'inbound')"><TrashIcon /></button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <!-- Sent Tab -->
        <div class="tab-content" v-if="activeTab === 'sent'">
          <table v-stack class="fax-table">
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
                  <button :aria-label="`Delete the fax to ${fax.callee_number || 'an unknown number'}`" class="btn-link danger" @click="handleTrashFax(fax.id, 'outbound')"><TrashIcon /></button>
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
      </div>
    </div>
    </template>

    <SendFaxDialog v-if="showComposeModal" :default-box-id="activeServer?.id" @close="showComposeModal = false" @sent="onSent" />
    <FaxViewer v-if="viewingId" :job-id="viewingId" @close="viewingId = null" @changed="onViewerChanged" />
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { useRoute } from 'vue-router'
import { 
  Plus as PlusIcon, Send as SendIcon, Phone as PhoneIcon,
  Mail as MailIcon, Settings as SettingsIcon, Inbox as InboxIcon, Eye as EyeIcon,
  Download as DownloadIcon, Trash2 as TrashIcon, RefreshCw as RefreshIcon, X as XIcon,
  Forward as ForwardIcon
} from 'lucide-vue-next'
import { faxAPI } from '@/services/api'
import FaxViewer from '@/components/fax/FaxViewer.vue'
import SendFaxDialog from '@/components/fax/SendFaxDialog.vue'
import FaxPolicy from '@/components/fax/FaxPolicy.vue'
import FaxDelivery from '@/components/fax/FaxDelivery.vue'
import FaxMailbox from '@/components/fax/FaxMailbox.vue'
import FaxLive from '@/components/fax/FaxLive.vue'

const route = useRoute()
const activeTab = ref('inbox')
const pageView = ref('boxes')
const showComposeModal = ref(false)

// Server state - loaded from API
const servers = ref([])
const activeServer = ref(null)
// The bell links to a box's sent faxes, also from this page.
watch(() => route.query, (q) => {
  if (q.tab === 'sent') {
    pageView.value = 'boxes'
    activeTab.value = 'sent'
  }
  activeServer.value = servers.value.find((b) => b.id === Number(q.box)) || activeServer.value
}, { immediate: true })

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
  if (!(await askFirst(`Stop sending the fax to ${fax.callee_number}?`, 'Stop'))) return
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

// Data loading - atomic, predictable, fail loud
const loadServers = async () => {
  const { data } = await faxAPI.listBoxes()
  servers.value = data
  if (!activeServer.value && servers.value.length > 0) {
    // The box just added or edited, else the first
    activeServer.value = servers.value.find(b => b.id === Number(route.query.box)) || servers.value[0]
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
  await Promise.all([loadServers(), loadInbox(), loadSent()])
})

// Button handlers - each is a pure async operation with early exit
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
  if (!(await askFirst('Delete this fax?', 'Delete'))) return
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

.fax-layout { display: grid; grid-template-columns: 240px minmax(0, 1fr); gap: 20px; min-height: 400px; }

.fax-sidebar { background: white; border: 1px solid var(--border-color); border-radius: 8px; overflow: hidden; }
.sidebar-header { padding: 12px 16px; font-size: 12px; font-weight: 500; color: var(--text-muted); border-bottom: 1px solid var(--border-color); }
.server-item { display: flex; align-items: center; gap: 12px; padding: 12px 16px; cursor: pointer; border-bottom: 1px solid var(--border-color); transition: var(--transition-colors); }
.server-item:hover { background: #f8fafc; }
.server-item.active { background: #eff6ff; }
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

.fax-table { width: 100%; border-collapse: collapse; }
.fax-table tr:hover { background: #f8fafc; }
.fax-table tr.unread { font-weight: 600; background: #fefce8; }
.caller-id { font-family: monospace; }
.actions-cell { white-space: nowrap; }
.actions-cell .btn-link { display: inline-flex; margin-right: 8px; padding: 0; vertical-align: middle; }
.status-pill { font-size: 10px; font-weight: 600; padding: 3px 8px; border-radius: 4px; }
.fax-table .nowrap { white-space: nowrap; }
.fax-table .status-cell { min-width: 120px; }

/* Modal */
.modal-card { width: 90%; max-width: 480px; }
.file-upload { border: 2px dashed var(--border-color); border-radius: 8px; padding: 24px; text-align: center; }
.file-upload input { display: none; }
.file-label { color: var(--text-muted); cursor: pointer; font-size: 13px; }

@media (max-width: 760px) {
  .fax-layout { grid-template-columns: minmax(0, 1fr); min-height: 0; }
  .server-header { gap: 12px; }
  .server-meta { flex-wrap: wrap; gap: 4px 16px; }
}
</style>
