<template>
  <div class="page-content">
    <!-- View Header -->
    <div class="view-header">
      <div class="view-header-content">
        <h1 class="view-header-title">Dashboard</h1>
        <p class="view-header-subtitle">Live calls, registrations and alerts for this tenant</p>
      </div>
      <div class="view-header-actions">
        <button class="btn btn-secondary" @click="refreshData">
          <RefreshCwIcon class="btn-icon" :class="{ 'animate-spin': isRefreshing }" />
          <span class="hide-mobile">Refresh</span>
        </button>
      </div>
    </div>

    <!-- Stats Grid -->
    <div class="stats-grid">
      <StatCard 
        label="Active Calls" 
        :value="stats.activeCalls" 
        :subtext="stats.activeCallsSub"
        iconName="calls"
        variant="info"
      />
      <StatCard 
        label="Registrations" 
        :value="stats.registrations" 
        :subtext="stats.registrationsSub"
        iconName="users"
        variant="success"
      />
      <StatCard 
        label="Failed Calls (1h)" 
        :value="stats.failedCalls" 
        :subtext="stats.failedCallsSub"
        iconName="alert"
        :variant="failedCallsVariant"
      />
      <StatCard 
        label="System Health" 
        :value="stats.health" 
        :subtext="stats.healthSub"
        iconName="activity"
        variant="success"
      />
    </div>

    <!-- Setup checklist: shown until everything is done -->
    <section v-if="checklistOpen" class="panel setup-panel" aria-labelledby="setup-title">
      <div class="panel-header">
        <div class="panel-header-content">
          <ListChecksIcon class="panel-icon" />
          <h3 id="setup-title" class="panel-title">Finish setting up</h3>
        </div>
        <span class="setup-progress">{{ checklistDone }} of {{ checklist.length }} done</span>
      </div>
      <ul class="setup-list">
        <li v-for="item in checklist" :key="item.id" class="setup-item" :class="item.status">
          <span class="setup-status" :title="statusLabel[item.status]">
            <CheckCircleIcon v-if="item.status === 'done'" />
            <AlertTriangleIcon v-else-if="item.status === 'warning'" />
            <HelpCircleIcon v-else-if="item.status === 'unknown'" />
            <CircleIcon v-else />
            <span class="sr-only">{{ statusLabel[item.status] }}</span>
          </span>
          <div class="setup-text">
            <span class="setup-title">{{ item.title }}</span>
            <span class="setup-detail">{{ item.detail }}</span>
          </div>
          <span v-if="item.system_only && !isSystemAdmin && item.status !== 'done'" class="setup-note">Ask your provider</span>
          <router-link v-else-if="item.status !== 'done'" class="btn btn-sm btn-secondary" :to="tenantLink(item.link)">
            {{ item.link_label }}
          </router-link>
        </li>
      </ul>
    </section>

    <!-- Dashboard Panels -->
    <div class="dashboard-panels">
      <!-- Recent Alerts Panel -->
      <div class="panel">
        <div class="panel-header">
          <div class="panel-header-content">
            <AlertTriangleIcon class="panel-icon" />
            <h3 class="panel-title">Recent Alerts</h3>
          </div>
          <button class="btn btn-sm btn-ghost" @click="$router.push('/admin/audit-log')">
            View All
            <ArrowRightIcon class="btn-icon-sm" />
          </button>
        </div>
        <div class="panel-body">
          <div class="alert-list">
            <div 
              v-for="alert in recentAlerts" 
              :key="alert.id" 
              class="alert-item"
              :class="alert.severity"
            >
              <div class="alert-icon">
                <AlertCircleIcon v-if="alert.severity === 'bad'" />
                <AlertTriangleIcon v-else />
              </div>
              <div class="alert-content">
                <div class="alert-message">{{ alert.message }}</div>
                <div v-if="alert.detail" class="alert-detail">{{ alert.detail }}</div>
                <div class="alert-meta">
                  <span v-if="alert.who">{{ alert.who }}</span>
                  <span v-if="alert.ip" class="alert-ip">{{ alert.ip }}</span>
                  <time :datetime="alert.iso" :title="alert.absolute">{{ alert.time }}</time>
                </div>
              </div>
            </div>
            <div v-if="recentAlerts.length === 0" class="empty-state-compact">
              <CheckCircleIcon class="empty-icon-small" />
              <span>No recent alerts</span>
            </div>
          </div>
        </div>
      </div>

      <!-- Live Calls Panel -->
      <div class="panel">
        <div class="panel-header">
          <div class="panel-header-content">
            <PhoneIcon class="panel-icon" />
            <h3 class="panel-title">Live Calls</h3>
          </div>
          <span class="live-indicator">
            <span class="live-dot"></span>
            Live
          </span>
        </div>
        <div class="panel-body">
          <div v-if="liveCalls.length > 0" class="live-calls-list">
            <div 
              v-for="call in liveCalls" 
              :key="call.id" 
              class="live-call-item"
            >
              <div class="call-parties">
                <div class="call-party">
                  <span class="party-label">From</span>
                  <span class="party-number">{{ call.from }}</span>
                </div>
                <ArrowRightIcon class="call-arrow" />
                <div class="call-party">
                  <span class="party-label">To</span>
                  <span class="party-number">{{ call.to }}</span>
                </div>
              </div>
              <div class="call-duration">{{ call.duration }}</div>
            </div>
          </div>
          <div v-else class="empty-state-compact">
            <PhoneOffIcon class="empty-icon-small" />
            <span>No active calls</span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, reactive, onMounted, onUnmounted, computed } from 'vue'
import { useRoute } from 'vue-router'
import StatCard from '../../components/features/StatCard.vue'
import { systemAPI, auditLogAPI, tenantSettingsAPI } from '../../services/api'
import { 
  RefreshCw as RefreshCwIcon,
  ArrowRight as ArrowRightIcon,
  AlertTriangle as AlertTriangleIcon,
  AlertCircle as AlertCircleIcon,
  CheckCircle as CheckCircleIcon,
  Phone as PhoneIcon,
  PhoneOff as PhoneOffIcon,
  ListChecks as ListChecksIcon,
  Circle as CircleIcon,
  HelpCircle as HelpCircleIcon
} from 'lucide-vue-next'

// Setup checklist (GET /tenant/setup-checklist)
const route = useRoute()
const checklist = ref([])
const statusLabel = { done: 'Done', todo: 'To do', warning: 'Needs attention', unknown: "Can't check right now" }
const checklistDone = computed(() => checklist.value.filter(i => i.status === 'done').length)
const checklistOpen = computed(() => checklist.value.some(i => i.status === 'todo' || i.status === 'warning'))
const isSystemAdmin = (() => {
  try { return JSON.parse(localStorage.getItem('user') || '{}').role === 'system_admin' } catch { return false }
})()
const tenantLink = (link) => {
  const [path, query] = (link || '').split('?')
  return { path: `/t/${route.params.tenantId}/admin/${path}`, query: Object.fromEntries(new URLSearchParams(query || '')) }
}
const fetchChecklist = async () => {
  try {
    const res = await tenantSettingsAPI.setupChecklist()
    checklist.value = Array.isArray(res.data) ? res.data : (res.data?.data || [])
  } catch (err) {
    console.error('Failed to load setup checklist:', err)
  }
}

const stats = reactive({
  activeCalls: '—',
  activeCallsSub: '',
  registrations: '—',
  registrationsSub: '',
  failedCalls: '—',
  failedCallsSub: '',
  health: '—',
  healthSub: ''
})

const isRefreshing = ref(false)
const recentAlerts = ref([])
const liveCalls = ref([])
let refreshTimer = null

const failedCallsVariant = computed(() => {
  const failed = parseInt(stats.failedCalls) || 0
  if (failed === 0) return 'success'
  if (failed < 5) return 'warning'
  return 'error'
})

const fetchOverview = async () => {
  try {
    const res = await systemAPI.getStats()
    const d = res.data || {}
    stats.activeCalls = String(d.active_calls ?? d.channels ?? '0')
    stats.activeCallsSub = d.peak_calls ? `Peak: ${d.peak_calls} today` : ''
    stats.registrations = String(d.registrations ?? d.registered_devices ?? '0')
    const total = d.total_devices || d.registrations || 0
    const pct = total > 0 ? Math.round((d.registrations || 0) / total * 100) : 0
    stats.registrationsSub = total > 0 ? `${pct}% Online` : ''
    stats.failedCalls = String(d.failed_calls_1h ?? d.failed_calls ?? '0')
    stats.failedCallsSub = d.failed_reason || ''
    stats.health = d.health_status || 'Operational'
    stats.healthSub = d.uptime ? `Uptime: ${d.uptime}` : ''
  } catch (err) {
    console.error('Failed to load overview stats:', err)
  }
}

const fetchAlerts = async () => {
  try {
    const res = await auditLogAPI.list({ limit: 5, severity: 'warning,critical' })
    // The response interceptor unwraps { data: [...] }; accept either shape.
    const body = res.data
    const items = Array.isArray(body) ? body : (Array.isArray(body?.data) ? body.data : [])
    recentAlerts.value = items.slice(0, 4).map(a => {
      const dt = new Date(a.created_at)
      const valid = !isNaN(dt)
      return {
        id: a.id,
        // Audit rows carry no severity: a failure is critical, a successful
        // delete/config change a warning (matches the audit log page).
        severity: a.success === false ? 'bad' : 'warn',
        message: auditTitle(a),
        detail: auditDetail(a),
        who: a.username ? (a.user_role ? `${a.username} (${a.user_role})` : a.username) : (a.user_id ? `User #${a.user_id}` : 'System'),
        ip: a.ip_address || '',
        iso: valid ? dt.toISOString() : '',
        absolute: valid ? dt.toLocaleString() : '',
        time: valid ? relativeTime(dt) : ''
      }
    })
  } catch (err) {
    console.error('Failed to load alerts:', err)
  }
}

const ACTION_LABELS = {
  create: 'Created', update: 'Updated', delete: 'Deleted',
  login: 'Sign-in', logout: 'Sign-out', export: 'Exported', import: 'Imported',
  config: 'Changed configuration', call: 'Call event', read: 'Viewed'
}

const auditTitle = (a) => {
  const action = ACTION_LABELS[a.action] || a.action || 'Event'
  // "voicemail/boxes" → "voicemail boxes", "ring-groups" → "ring groups"
  const resource = a.resource ? a.resource.replace(/[_/-]/g, ' ') : ''
  const failed = a.success === false ? 'Failed: ' : ''
  if (a.action === 'login' || a.action === 'logout') return `${failed}${action}`
  return `${failed}${action}${resource ? ' ' + resource : ''}${a.resource_id ? ' #' + a.resource_id : ''}`
}

// One line of context: the error for a failure, else a name from the
// stored values (what was deleted or changed), if any.
const auditDetail = (a) => {
  if (a.error) return a.error
  for (const raw of [a.old_value, a.new_value, a.metadata]) {
    if (!raw) continue
    let v = raw
    if (typeof v === 'string') { try { v = JSON.parse(v) } catch { continue } }
    if (!v || typeof v !== 'object') continue
    const name = v.name || v.display_name || v.extension || v.username || v.description
    if (name) return String(name)
  }
  return ''
}

const relativeTime = (dt) => {
  const diffMin = Math.max(0, Math.round((Date.now() - dt) / 60000))
  if (diffMin < 1) return 'just now'
  if (diffMin < 60) return `${diffMin} min${diffMin === 1 ? '' : 's'} ago`
  const h = Math.round(diffMin / 60)
  if (h < 24) return `${h}h ago`
  const d = Math.round(h / 24)
  return `${d}d ago`
}

const fetchLiveCalls = async () => {
  try {
    const res = await systemAPI.getChannels()
    const calls = res.data?.channels || res.data || []
    liveCalls.value = calls.slice(0, 5).map((c, i) => ({
      id: c.uuid || i,
      from: c.caller_id_number || c.cid_num || '—',
      to: c.destination || c.dest || '—',
      duration: formatDuration(c.elapsed || c.duration || 0)
    }))
  } catch (err) {
    liveCalls.value = []
  }
}

const formatDuration = (sec) => {
  const m = Math.floor(sec / 60)
  const s = String(sec % 60).padStart(2, '0')
  return `${m}:${s}`
}

const refreshData = async () => {
  isRefreshing.value = true
  await Promise.all([fetchOverview(), fetchAlerts(), fetchLiveCalls(), fetchChecklist()])
  setTimeout(() => { isRefreshing.value = false }, 500)
}

onMounted(() => {
  fetchOverview()
  fetchAlerts()
  fetchChecklist()
  fetchLiveCalls()
  refreshTimer = setInterval(() => {
    fetchOverview()
    fetchLiveCalls()
  }, 15000)
})

onUnmounted(() => {
  if (refreshTimer) clearInterval(refreshTimer)
})
</script>

<style scoped>
/* Stats Grid */
.stats-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: var(--spacing-5);
  margin-bottom: var(--spacing-6);
}

/* Dashboard Panels */
.dashboard-panels {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: var(--spacing-6);
}

/* Setup checklist */
.setup-panel { margin-bottom: var(--spacing-6); }
.setup-progress { font-size: var(--text-sm); color: var(--text-muted); }
.setup-list { list-style: none; margin: 0; padding: 0; }
.setup-item {
  display: flex; align-items: center; gap: var(--spacing-3);
  padding: var(--spacing-3) var(--spacing-5); border-bottom: 1px solid var(--border-color);
}
.setup-item:last-child { border-bottom: none; }
.setup-status { flex: none; display: flex; }
.setup-status svg { width: 20px; height: 20px; color: var(--text-muted); }
.setup-item.done .setup-status svg { color: var(--status-good); }
.setup-item.warning .setup-status svg { color: var(--status-warn, #d97706); }
.setup-text { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.setup-title { font-size: var(--text-sm); font-weight: var(--font-medium); color: var(--text-primary); }
.setup-item.done .setup-title { color: var(--text-muted); }
.setup-detail { font-size: var(--text-xs); color: var(--text-muted); }
.setup-item.done .setup-detail { display: none; }
.setup-note { font-size: var(--text-xs); color: var(--text-muted); white-space: nowrap; }
.setup-item .btn { flex: none; white-space: nowrap; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; }
@media (max-width: 640px) {
  .setup-item { flex-wrap: wrap; align-items: flex-start; padding: var(--spacing-3) var(--spacing-4); }
  .setup-text { flex-basis: calc(100% - 20px - var(--spacing-3)); }
  .setup-item .btn, .setup-note { margin-left: calc(20px + var(--spacing-3)); }
}

/* Panel Customization */
.panel {
  background: var(--bg-card);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-sm);
  overflow: hidden;
}

.panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--spacing-4) var(--spacing-5);
  background: var(--bg-hover);
  border-bottom: 1px solid var(--border-color);
}

.panel-header-content {
  display: flex;
  align-items: center;
  gap: var(--spacing-2);
}

.panel-icon {
  width: 18px;
  height: 18px;
  color: var(--text-secondary);
}

.panel-title {
  font-size: var(--text-sm);
  font-weight: var(--font-semibold);
  color: var(--text-primary);
  margin: 0;
}

.panel-body {
  padding: var(--spacing-4);
}

/* Live Indicator */
.live-indicator {
  display: flex;
  align-items: center;
  gap: var(--spacing-1-5);
  font-size: var(--text-xs);
  font-weight: var(--font-semibold);
  color: var(--status-good);
  text-transform: uppercase;
  letter-spacing: var(--tracking-wider);
}

.live-dot {
  width: 8px;
  height: 8px;
  background: var(--status-good);
  border-radius: var(--radius-full);
  animation: pulse 2s cubic-bezier(0.4, 0, 0.6, 1) infinite;
}

@keyframes pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.5; }
}

/* Alert List */
.alert-list {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-2);
}

.alert-item {
  display: flex;
  align-items: flex-start;
  gap: var(--spacing-3);
  padding: var(--spacing-3);
  background: var(--bg-hover);
  border-radius: var(--radius-md);
  transition: transform var(--transition-fast);
}

.alert-item:hover {
  transform: translateX(2px);
}

.alert-item.bad {
  background: var(--status-bad-subtle);
  border-left: 3px solid var(--status-bad);
}

.alert-item.warn {
  background: var(--status-warn-subtle);
  border-left: 3px solid var(--status-warn);
}

.alert-icon {
  width: 16px;
  height: 16px;
  flex-shrink: 0;
  margin-top: 2px;
}

.alert-item.bad .alert-icon {
  color: var(--status-bad);
}

.alert-item.warn .alert-icon {
  color: var(--status-warn);
}

.alert-content {
  flex: 1;
  min-width: 0;
}

.alert-message {
  font-size: var(--text-sm);
  font-weight: var(--font-medium);
  color: var(--text-primary);
  line-height: var(--leading-snug);
}

.alert-detail {
  font-size: var(--text-xs);
  color: var(--text-secondary);
  margin-top: var(--spacing-0-5);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.alert-meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--spacing-1) var(--spacing-3);
  font-size: var(--text-xs);
  color: var(--text-muted);
  margin-top: var(--spacing-0-5);
}

.alert-ip {
  font-family: var(--font-mono, monospace);
}

/* Live Calls List */
.live-calls-list {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-2);
}

.live-call-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--spacing-3);
  background: var(--bg-hover);
  border-radius: var(--radius-md);
  transition: all var(--transition-fast);
}

.live-call-item:hover {
  background: var(--border-light);
}

.call-parties {
  display: flex;
  align-items: center;
  gap: var(--spacing-3);
  flex: 1;
  min-width: 0;
}

.call-party {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.party-label {
  font-size: var(--text-xs);
  color: var(--text-muted);
  text-transform: uppercase;
  letter-spacing: var(--tracking-wider);
}

.party-number {
  font-size: var(--text-sm);
  font-weight: var(--font-medium);
  color: var(--text-primary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.call-arrow {
  width: 14px;
  height: 14px;
  color: var(--text-muted);
  flex-shrink: 0;
}

.call-duration {
  font-family: var(--font-mono);
  font-size: var(--text-sm);
  font-weight: var(--font-semibold);
  color: var(--text-secondary);
  padding-left: var(--spacing-3);
  border-left: 1px solid var(--border-color);
  margin-left: var(--spacing-3);
}

/* Empty State Compact */
.empty-state-compact {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--spacing-2);
  padding: var(--spacing-8);
  color: var(--text-muted);
  font-size: var(--text-sm);
}

.empty-icon-small {
  width: 20px;
  height: 20px;
}

/* Button Icons */
.btn-icon {
  width: 16px;
  height: 16px;
}

.btn-icon-sm {
  width: 14px;
  height: 14px;
}

/* Mobile Responsive */
@media (max-width: 1024px) {
  .dashboard-panels {
    gap: var(--spacing-4);
  }
}

@media (max-width: 768px) {
  .stats-grid {
    grid-template-columns: repeat(2, 1fr);
    gap: var(--spacing-4);
  }
  
  .dashboard-panels {
    grid-template-columns: 1fr;
  }
  
  .panel-header {
    padding: var(--spacing-3) var(--spacing-4);
  }
  
  .panel-body {
    padding: var(--spacing-3);
  }
}

@media (max-width: 480px) {
  .stats-grid {
    grid-template-columns: 1fr;
  }
  
  .call-parties {
    flex-direction: column;
    align-items: flex-start;
    gap: var(--spacing-2);
  }
  
  .call-arrow {
    transform: rotate(90deg);
  }
  
  .call-duration {
    border-left: none;
    border-top: 1px solid var(--border-color);
    padding-left: 0;
    padding-top: var(--spacing-2);
    margin-left: 0;
    margin-top: var(--spacing-2);
  }
  
  .live-call-item {
    flex-direction: column;
    align-items: flex-start;
  }
}
</style>
