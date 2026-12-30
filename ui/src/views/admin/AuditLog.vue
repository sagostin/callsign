<template>
  <div class="audit-log-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Audit Log</h2>
        <p class="text-muted text-sm">Track all administrative actions and system changes.</p>
      </div>
      <div class="header-actions">
        <button class="btn-secondary" :disabled="exporting || !total" @click="exportLogs">
          <DownloadIcon class="btn-icon" /> Export
        </button>
      </div>
    </div>

    <!-- Stats Row -->
    <div class="stats-row">
      <div class="stat-card">
        <div class="stat-icon total"><ActivityIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ counts.all ?? '–' }}</span>
          <span class="stat-label">Total Events</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon today"><ClockIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ counts.today ?? '–' }}</span>
          <span class="stat-label">Today</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon security"><ShieldIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ counts.security ?? '–' }}</span>
          <span class="stat-label">Security Events</span>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon config"><SettingsIcon class="icon" /></div>
        <div class="stat-info">
          <span class="stat-value">{{ counts.configuration ?? '–' }}</span>
          <span class="stat-label">Config Changes</span>
        </div>
      </div>
    </div>

    <!-- Filters -->
    <div class="filter-bar">
      <div class="search-box">
        <SearchIcon class="search-icon" />
        <input v-model="searchQuery" class="search-input" type="search" aria-label="Search the audit log" placeholder="Search by user, action, or resource...">
      </div>
      <select v-model="categoryFilter" class="filter-select" aria-label="Category">
        <option value="">All Categories</option>
        <option value="security">Security</option>
        <option value="configuration">Configuration</option>
        <option value="user">User Management</option>
        <option value="telephony">Telephony</option>
      </select>
      <select v-model="severityFilter" class="filter-select" aria-label="Severity">
        <option value="">All Severity</option>
        <option value="info">Info</option>
        <option value="warning">Warning</option>
        <option value="critical">Critical</option>
      </select>
      <select v-model="dateFilter" class="filter-select" aria-label="When">
        <option value="today">Today</option>
        <option value="week">Last 7 days</option>
        <option value="month">Last 30 days</option>
        <option value="all">All time</option>
      </select>
    </div>

    <!-- Logs List -->
    <div class="logs-container">
      <div class="logs-timeline">
        <div 
          class="log-entry" 
          v-for="log in logs"
          :key="log.id"
          :class="log.severity"
        >
          <div class="log-icon" :class="log.category">
            <UserIcon v-if="log.category === 'user'" class="icon-sm" />
            <ShieldIcon v-else-if="log.category === 'security'" class="icon-sm" />
            <SettingsIcon v-else-if="log.category === 'configuration'" class="icon-sm" />
            <PhoneIcon v-else-if="log.category === 'telephony'" class="icon-sm" />
            <ActivityIcon v-else class="icon-sm" />
          </div>
          
          <div class="log-content">
            <div class="log-header">
              <span class="log-action">{{ log.action }}</span>
              <span class="log-time">{{ log.time }}</span>
            </div>
            <div class="log-details">
              <span class="log-user"><UserIcon class="detail-icon" /> {{ log.user }}</span>
              <span class="log-resource" v-if="log.resource">
                <FolderIcon class="detail-icon" /> {{ log.resource.replace(/gateway/g, 'trunk') }}
              </span>
              <span class="log-ip" v-if="log.ip">
                <GlobeIcon class="detail-icon" /> {{ log.ip }}
              </span>
              <span class="log-ua" v-if="log.userAgent">
                <MonitorIcon class="detail-icon" /> {{ log.userAgent }}
              </span>
            </div>
            <div class="log-description" v-if="log.description">
              {{ log.description }}
            </div>
            <div class="log-changes" v-if="log.changes">
              <button class="expand-btn" @click="log.expanded = !log.expanded">
                <ChevronDownIcon class="icon-xs" :class="{ rotated: log.expanded }" />
                View Changes
              </button>
              <div class="changes-content" v-if="log.expanded">
                <div class="change-item" v-for="(change, key) in log.changes" :key="key">
                  <span class="change-key">{{ key }}:</span>
                  <span class="change-old">{{ change.old }}</span>
                  <ArrowRightIcon class="change-arrow" />
                  <span class="change-new">{{ change.new }}</span>
                </div>
              </div>
            </div>
          </div>

          <div class="log-severity">
            <span class="severity-badge" :class="log.severity">{{ log.severity }}</span>
          </div>
        </div>
      </div>

      <div class="empty-state" v-if="!logs.length">
        <ActivityIcon class="empty-icon" />
        <p>{{ loading ? 'Loading…' : loadError || 'No entries match.' }}</p>
      </div>
    </div>

    <!-- Pagination -->
    <div class="pagination" v-if="total">
      <span class="page-info">{{ (page - 1) * limit + 1 }} to {{ (page - 1) * limit + logs.length }} of {{ total }}</span>
      <div class="page-controls">
        <button class="page-btn" aria-label="Newer entries" title="Newer" :disabled="page === 1 || loading" @click="goTo(page - 1)"><ChevronLeftIcon class="icon-sm" /></button>
        <span class="page-number">Page {{ page }} of {{ pages }}</span>
        <button class="page-btn" aria-label="Older entries" title="Older" :disabled="page >= pages || loading" @click="goTo(page + 1)"><ChevronRightIcon class="icon-sm" /></button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, inject, watch, onBeforeUnmount } from 'vue'
import {
  Activity as ActivityIcon, Clock as ClockIcon, Shield as ShieldIcon, 
  Settings as SettingsIcon, Search as SearchIcon, Download as DownloadIcon,
  User as UserIcon, Phone as PhoneIcon, Folder as FolderIcon, Globe as GlobeIcon,
  Monitor as MonitorIcon,
  ChevronDown as ChevronDownIcon, ChevronLeft as ChevronLeftIcon, 
  ChevronRight as ChevronRightIcon, ArrowRight as ArrowRightIcon
} from 'lucide-vue-next'
import { auditLogAPI } from '@/services/api'

const toast = inject('toast')
const loading = ref(false)
const searchQuery = ref('')
const categoryFilter = ref('')
const severityFilter = ref('')
const dateFilter = ref('week')
const page = ref(1)
const total = ref(0)
const limit = 50

const logs = ref([])
const loadError = ref('')
const pages = computed(() => Math.max(1, Math.ceil(total.value / limit)))

const daysAgo = (n) => { const d = new Date(); d.setHours(0, 0, 0, 0); d.setDate(d.getDate() - n); return d.toISOString() }
const DAYS = { today: 0, week: 7, month: 30 }

// The server does the filtering, so it covers every entry and not one page.
const filters = () => {
  const params = {}
  if (searchQuery.value.trim()) params.q = searchQuery.value.trim()
  if (categoryFilter.value) params.category = categoryFilter.value
  if (severityFilter.value) params.severity = severityFilter.value
  if (dateFilter.value in DAYS) params.since = daysAgo(DAYS[dateFilter.value])
  return params
}

let asked = 0 // only the last request counts: an earlier one may answer later

// Load audit logs from API
const loadAuditLogs = async () => {
  const mine = ++asked
  loading.value = true
  loadError.value = ''
  try {
    const response = await auditLogAPI.list({ ...filters(), page: page.value, limit })
    if (mine !== asked) return
    const data = response.data
    
    const items = data?.data || data || []
    logs.value = items.map(log => {
      // Map severity
      const severity = log.success === false ? 'critical' : (['delete', 'config'].includes(log.action) ? 'warning' : 'info')
      // Build verbose description from action + resource
      const description = buildDescription(log)
      // Parse old/new values into changes map
      const changes = buildChanges(log.old_value, log.new_value)

      return {
        id: log.id,
        action: formatAction(log.action, log.resource),
        user: log.username || `User #${log.user_id}`,
        category: log.category,
        severity,
        time: formatTime(log.created_at),
        ip: log.ip_address || '',
        userAgent: log.user_agent || '',
        resource: log.resource ? `${log.resource}${log.resource_id ? ' #' + log.resource_id : ''}` : '',
        description,
        changes,
        expanded: false
      }
    })
    total.value = response._meta?.total ?? logs.value.length
  } catch (e) {
    if (mine !== asked) return
    logs.value = []
    total.value = 0
    loadError.value = `The audit log couldn't be loaded: ${e.message}`
  } finally {
    if (mine === asked) loading.value = false
  }
}

const goTo = (n) => { page.value = n; loadAuditLogs() }

let typing
watch([categoryFilter, severityFilter, dateFilter], () => goTo(1))
watch(searchQuery, () => { clearTimeout(typing); typing = setTimeout(() => goTo(1), 300) })
onBeforeUnmount(() => clearTimeout(typing))

const counts = ref({})
const loadCounts = () => Promise.all(Object.entries({ all: {}, today: { since: daysAgo(0) }, security: { category: 'security' }, configuration: { category: 'configuration' } })
  .map(async ([name, params]) => {
    try { counts.value[name] = (await auditLogAPI.list({ ...params, limit: 1 }))._meta.total } catch { /* stays "–" */ }
  }))

const formatTime = (dateStr) => {
  if (!dateStr) return ''
  const date = new Date(dateStr)
  return date.toLocaleString('en-US', {
    month: 'short', day: 'numeric', year: 'numeric',
    hour: 'numeric', minute: '2-digit', second: '2-digit', hour12: true
  })
}

onMounted(() => { loadAuditLogs(); loadCounts() })

const exporting = ref(false)

const exportLogs = async () => {
  if (exporting.value) return
  exporting.value = true
  try {
    const response = await auditLogAPI.export(filters())
    const blob = response.data
    downloadFile(blob, buildExportFilename())
    toast?.success('Audit logs exported successfully')
  } catch (e) {
    console.error('Export failed:', e)
    toast?.error('Failed to export audit logs')
  } finally {
    exporting.value = false
  }
}

function buildExportFilename() {
  const timestamp = new Date().toISOString().slice(0, 10)
  return `audit-logs-${timestamp}.csv`
}

function downloadFile(blob, filename) {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

// --- Helper functions for verbose audit data ---

function formatAction(action, resource) {
  const actionLabels = {
    create: 'Created', update: 'Updated', delete: 'Deleted',
    login: 'Logged In', logout: 'Logged Out',
    export: 'Exported', import: 'Imported',
    config: 'Configuration Changed', call: 'Call Event'
  }
  const label = actionLabels[action] || action
  // "system/gateways" reads as "System trunks"
  const words = resource ? resource.replace(/gateway/g, 'trunk').replace(/[_/-]/g, ' ') : ''
  const resourceLabel = words.charAt(0).toUpperCase() + words.slice(1)
  return resourceLabel ? `${label} ${resourceLabel}` : label
}

function buildDescription(log) {
  const parts = []
  if (log.username) parts.push(`By ${log.username}`)
  if (log.user_role) parts.push(`(${log.user_role})`)
  if (log.resource && log.resource_id) parts.push(`— ${log.resource.replace(/gateway/g, 'trunk')} #${log.resource_id}`)
  if (log.error) parts.push(`Error: ${log.error}`)
  return parts.join(' ')
}

function buildChanges(oldVal, newVal) {
  if (!oldVal && !newVal) return null
  try {
    const oldObj = oldVal ? (typeof oldVal === 'string' ? JSON.parse(oldVal) : oldVal) : {}
    const newObj = newVal ? (typeof newVal === 'string' ? JSON.parse(newVal) : newVal) : {}
    const changes = {}
    const allKeys = new Set([...Object.keys(oldObj), ...Object.keys(newObj)])
    for (const key of allKeys) {
      // Skip internal/meta fields
      if (['id', 'created_at', 'updated_at', 'deleted_at', 'uuid'].includes(key)) continue
      const o = oldObj[key]
      const n = newObj[key]
      if (JSON.stringify(o) !== JSON.stringify(n)) {
        changes[key] = { old: o ?? '(empty)', new: n ?? '(empty)' }
      }
    }
    return Object.keys(changes).length > 0 ? changes : null
  } catch {
    return null
  }
}
</script>

<style scoped>
.audit-log-page { padding: 0; }

.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }
.header-content h2 { margin: 0 0 4px; }
.header-actions { display: flex; gap: 12px; }

/* Stats */
.stats-row { display: grid; grid-template-columns: repeat(4, 1fr); gap: 16px; margin-bottom: var(--spacing-lg); }
.stat-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; display: flex; align-items: center; gap: 12px; }
.stat-icon { width: 40px; height: 40px; border-radius: 10px; display: flex; align-items: center; justify-content: center; }
.stat-icon .icon { width: 20px; height: 20px; }
.stat-icon.total { background: #f3e8ff; color: #7c3aed; }
.stat-icon.today { background: #dbeafe; color: #2563eb; }
.stat-icon.security { background: #fee2e2; color: #dc2626; }
.stat-icon.config { background: #dcfce7; color: #16a34a; }
.stat-info { display: flex; flex-direction: column; }
.stat-value { font-size: 20px; font-weight: 700; }
.stat-label { font-size: 12px; color: var(--text-muted); }

/* Filters */
.filter-bar { display: flex; gap: 12px; margin-bottom: 16px; flex-wrap: wrap; }
.search-box { position: relative; flex: 1; min-width: 200px; max-width: 320px; }
.search-icon { position: absolute; left: 12px; top: 50%; transform: translateY(-50%); width: 16px; height: 16px; color: var(--text-muted); }
.search-input { width: 100%; padding: 10px 12px 10px 38px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 13px; }
.filter-select { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 13px; background: white; }

/* Logs Container */
.logs-container { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow: hidden; }

.logs-timeline { display: flex; flex-direction: column; }

.log-entry {
  display: flex;
  gap: 16px;
  padding: 16px 20px;
  border-bottom: 1px solid var(--border-color);
  border-left: 3px solid transparent;
  transition: background 0.15s;
}
.log-entry:last-child { border-bottom: none; }
.log-entry:hover { background: var(--bg-app); }
.log-entry.info { border-left-color: #3b82f6; }
.log-entry.warning { border-left-color: #f59e0b; }
.log-entry.critical { border-left-color: #ef4444; }

.log-icon { width: 36px; height: 36px; border-radius: 8px; display: flex; align-items: center; justify-content: center; flex-shrink: 0; }
.log-icon.security { background: #fee2e2; color: #dc2626; }
.log-icon.configuration { background: #dcfce7; color: #16a34a; }
.log-icon.user { background: #dbeafe; color: #2563eb; }
.log-icon.telephony { background: #f3e8ff; color: #7c3aed; }

.log-content { flex: 1; min-width: 0; }
.log-header { display: flex; justify-content: space-between; margin-bottom: 4px; }
.log-action { font-weight: 600; font-size: 14px; }
.log-time { font-size: 12px; color: var(--text-muted); }

.log-details { display: flex; gap: 16px; margin-bottom: 6px; flex-wrap: wrap; }
.log-details > span { display: flex; align-items: center; gap: 4px; font-size: 12px; color: var(--text-muted); }
.detail-icon { width: 12px; height: 12px; }

.log-description { font-size: 13px; color: var(--text-muted); }

.log-changes { margin-top: 8px; }
.expand-btn { display: flex; align-items: center; gap: 4px; background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; padding: 4px 0; }
.expand-btn .icon-xs { transition: transform 0.2s; }
.expand-btn .rotated { transform: rotate(180deg); }

.changes-content { margin-top: 8px; padding: 12px; background: var(--bg-app); border-radius: 6px; }
.change-item { display: flex; align-items: center; gap: 8px; font-size: 12px; margin-bottom: 4px; }
.change-item:last-child { margin-bottom: 0; }
.change-key { font-weight: 600; min-width: 120px; }
.change-old { color: #dc2626; text-decoration: line-through; }
.change-arrow { width: 12px; height: 12px; color: var(--text-muted); }
.change-new { color: #16a34a; font-weight: 500; }

.log-severity { flex-shrink: 0; }
.severity-badge { font-size: 10px; font-weight: 700; padding: 4px 10px; border-radius: 4px; text-transform: uppercase; }
.severity-badge.info { background: #dbeafe; color: #2563eb; }
.severity-badge.warning { background: #fef3c7; color: #b45309; }
.severity-badge.critical { background: #fee2e2; color: #dc2626; }

.empty-state { text-align: center; padding: 48px; color: var(--text-muted); }
.empty-icon { width: 48px; height: 48px; opacity: 0.3; margin-bottom: 16px; }

/* Pagination */
.pagination { display: flex; justify-content: space-between; align-items: center; padding: 16px; background: white; border: 1px solid var(--border-color); border-top: none; border-radius: 0 0 var(--radius-md) var(--radius-md); }
.page-info { font-size: 12px; color: var(--text-muted); }
.page-controls { display: flex; align-items: center; gap: 8px; }
.page-btn { width: 32px; height: 32px; border: 1px solid var(--border-color); background: white; border-radius: 6px; cursor: pointer; display: flex; align-items: center; justify-content: center; }
.page-btn:disabled { opacity: 0.5; cursor: not-allowed; }
.page-number { font-size: 13px; font-weight: 600; padding: 0 8px; }

/* Buttons */
.btn-secondary { display: flex; align-items: center; gap: 6px; background: white; border: 1px solid var(--border-color); padding: 10px 16px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.btn-icon { width: 16px; height: 16px; }

.icon-sm { width: 16px; height: 16px; }
.icon-xs { width: 12px; height: 12px; }
.icon { width: 20px; height: 20px; }

@media (max-width: 768px) {
  .stats-row { grid-template-columns: repeat(2, 1fr); }
  .filter-bar { flex-direction: column; }
  .search-box { max-width: none; }
}
</style>
