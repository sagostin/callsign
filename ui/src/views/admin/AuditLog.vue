<template>
  <div class="audit-log-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Audit Log</h2>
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
        <span class="stat-value">{{ counts.all ?? '–' }}</span>
        <span class="stat-label">Total events</span>
      </div>
      <div class="stat-card">
        <span class="stat-value">{{ counts.today ?? '–' }}</span>
        <span class="stat-label">Today</span>
      </div>
      <div class="stat-card">
        <span class="stat-value">{{ counts.security ?? '–' }}</span>
        <span class="stat-label">Security events</span>
      </div>
      <div class="stat-card">
        <span class="stat-value">{{ counts.configuration ?? '–' }}</span>
        <span class="stat-label">Config changes</span>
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
          <div class="log-content">
            <div class="log-header">
              <span class="log-action">{{ log.action }}<span v-if="log.severity !== 'info'" class="badge" :class="log.severity === 'critical' ? 'badge-bad' : 'badge-warn'">{{ log.severity === 'critical' ? 'Critical' : 'Warning' }}</span></span>
              <span class="log-time">{{ log.time }}</span>
            </div>
            <div class="log-details">
              <span class="log-user">{{ log.user }}</span>
              <span class="log-resource" v-if="log.resource">
                {{ log.resource.replace(/gateway/g, 'trunk') }}
              </span>
              <span class="log-ip" v-if="log.ip">
                {{ log.ip }}
              </span>
              <span class="log-ua" v-if="log.userAgent" :title="log.userAgent">
                {{ browser(log.userAgent) }}
              </span>
            </div>
            <div class="log-description" v-if="log.description && !log.description.startsWith(`By ${log.user} `)">
              {{ log.description }}
            </div>
            <div class="log-changes" v-if="log.changes">
              <button class="expand-btn" @click="log.expanded = !log.expanded">
                <ChevronDownIcon class="icon-xs" :class="{ rotated: log.expanded }" />
                What changed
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
import { Activity as ActivityIcon, Search as SearchIcon, Download as DownloadIcon, ChevronDown as ChevronDownIcon, ChevronLeft as ChevronLeftIcon, ChevronRight as ChevronRightIcon, ArrowRight as ArrowRightIcon } from 'lucide-vue-next'
import { auditLogAPI } from '@/services/api'
import { browser } from '@/utils/browser'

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
  return date.toLocaleString([], {
    month: 'short', day: 'numeric', year: 'numeric',
    hour: 'numeric', minute: '2-digit', second: '2-digit'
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
    login: 'Signed in', logout: 'Signed out',
    export: 'Exported', import: 'Imported',
    config: 'Configuration Changed', call: 'Call Event'
  }
  const label = actionLabels[action] || action
  if (action === 'login' || action === 'logout') return label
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

/* Stats */

/* Filters */
.search-input { width: 100%; }

/* Logs Container */
.logs-container { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow: hidden; }

.logs-timeline { display: flex; flex-direction: column; }

.log-entry {
  display: flex;
  gap: 16px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--border-color);
  transition: background 0.15s;
}
.log-entry:last-child { border-bottom: none; }
.log-entry:hover { background: var(--bg-app); }


.log-content { flex: 1; min-width: 0; }
.log-header { display: flex; justify-content: space-between; margin-bottom: 4px; }
.log-action { display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 14px; color: var(--text-primary); }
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

.icon-sm { width: 16px; height: 16px; }
.icon-xs { width: 12px; height: 12px; }
.icon { width: 20px; height: 20px; }
</style>
