<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Security</h2>
      <p class="text-muted text-sm">Addresses that keep trying wrong SIP passwords, or numbers that don't exist, are blocked for a while.</p>
    </div>
    <div class="header-actions">
      <button class="btn-secondary" @click="loadAll">
        <RefreshCwIcon class="btn-icon" /> Refresh
      </button>
    </div>
  </div>

  <!-- Sentry status -->
  <div v-for="[name, sentry] in sentries" :key="name" class="sentry-status" :class="sentryClass(sentry)">
    <strong v-if="name">{{ name }}: </strong>
    <template v-if="!sentry">Loading IP sentry status…</template>
    <template v-else-if="sentry.unread">{{ sentry.unread }}</template>
    <template v-else-if="!sentry.enabled">
      The IP sentry is off (<code>SENTRY_ENABLED=false</code>). Only fail2ban bans reported from the host are shown.
    </template>
    <template v-else-if="sentry.problem">
      <strong>Attackers aren't blocked.</strong> Bans are only written down: {{ sentry.problem }}
    </template>
    <template v-else-if="!sentry.enforcing">
      <strong>Attackers aren't blocked.</strong> Bans are only written down, as <code>SENTRY_BACKEND=log-only</code> says in <code>.env</code>.
      Change it to <code>auto</code> and run <code>docker compose up -d api</code>.
    </template>
    <template v-else>
      <strong>Attackers are blocked.</strong> {{ sentry.fail_threshold }} failures within {{ time(sentry.fail_window) }} close the SIP ports
      ({{ (sentry.ports || []).join(', ') }}) to an address for {{ ladder(sentry) }}. The website stays open to it.
    </template>
  </div>

  <!-- Manual ban -->
  <form v-if="canBan" class="ban-form" @submit.prevent="banIP">
    <h2 class="ban-form-title">Ban an address</h2>
    <label class="field field-ip">
      <span class="form-label">IP address</span>
      <input v-model.trim="banForm.ip" placeholder="203.0.113.7" class="input font-mono" required autocomplete="off" spellcheck="false" />
    </label>
    <label class="field field-reason">
      <span class="form-label">Reason <span class="optional">optional</span></span>
      <input v-model.trim="banForm.reason" placeholder="Shown in the ban history" class="input" />
    </label>
    <label class="field field-duration">
      <span class="form-label">Duration</span>
      <select v-model="banForm.duration" class="input">
        <option value="1h">1 hour</option>
        <option value="24h">24 hours</option>
        <option value="168h">7 days</option>
        <option value="">Permanent</option>
      </select>
    </label>
    <button type="submit" class="btn btn-danger ban-submit" :disabled="banning">{{ banning ? 'Banning…' : 'Ban IP' }}</button>
  </form>

  <!-- Stats Row -->
  <div class="stats-row">
    <div class="stat-card">
      <div class="stat-value">{{ bannedCount }}</div>
      <div class="stat-label">Currently banned</div>
    </div>
    <div class="stat-card">
      <div class="stat-value">{{ unbannedCount }}</div>
      <div class="stat-label">Unbanned today</div>
    </div>
    <div class="stat-card">
      <div class="stat-value">{{ totalBans }}</div>
      <div class="stat-label">Total bans</div>
    </div>
  </div>

  <!-- Filter Tabs -->
  <div class="tabs">
    <button class="tab" :class="{ active: statusFilter === 'banned' }" @click="statusFilter = 'banned'">
      Currently Banned
    </button>
    <button class="tab" :class="{ active: statusFilter === 'all' }" @click="statusFilter = 'all'">
      All History
    </button>
  </div>

  <!-- Banned IPs Table -->
  <div>
    <DataTable :columns="columns" :data="filteredIPs" :loading="loading">
      <template #ip="{ value }">
        <span class="ip-badge font-mono">{{ value }}</span>
      </template>
      <template #source="{ value }">
        <span>{{ { sentry: 'Automatic', manual: 'By hand' }[value] || value || 'fail2ban' }}</span>
      </template>
      <template #extension="{ value, row }">
        <span class="text-muted">{{ [value, row.domain].filter(Boolean).join('@') || '—' }}</span>
      </template>
      <template #banned_at="{ value }">
        <span class="text-muted">{{ formatDate(value) }}</span>
      </template>
      <template #expires_at="{ value, row }">
        <span class="text-muted">{{ row.status !== 'banned' ? '—' : (value ? formatDate(value) : 'Never') }}</span>
      </template>
      <template #status="{ value }">
        <StatusBadge :status="value === 'banned' ? 'Banned' : 'Unbanned'" />
      </template>
      <template #actions="{ row }">
        <button
          v-if="row.status === 'banned'"
          class="btn-link"
          @click="unbanIP(row)"
        >
          Unban
        </button>
        <span v-else class="text-muted text-sm">—</span>
      </template>
      <template #empty>
        <ShieldCheckIcon class="empty-icon" />
        <p>{{ statusFilter === 'banned' ? 'No addresses are banned now.' : 'No address has been banned.' }}</p>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, reactive, computed, onMounted, inject } from 'vue'
import { RefreshCw as RefreshCwIcon, ShieldCheck as ShieldCheckIcon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { systemAPI } from '../../services/api'
import { useServers } from '@/composables/useServers'

const toast = inject('toast', null)

const loading = ref(false)
const bannedIPs = ref([])
const statusFilter = ref('banned')
// By server, with a name when several share the load: they have the same bans,
// but each blocks them itself.
const sentries = ref([['', null]])
const { servers, loadServers } = useServers()
const canBan = computed(() => sentries.value.some(([, s]) => s?.enabled))
const banning = ref(false)
const banForm = reactive({ ip: '', reason: '', duration: '24h' })

// "1h0m0s" as Go writes it
const time = (duration) => {
  const [, h, m, s] = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(duration || '') || []
  const parts = [[h, 'hour'], [m, 'minute'], [s, 'second']].filter(([n]) => Number(n))
  return parts.map(([n, unit]) => `${n} ${unit}${Number(n) === 1 ? '' : 's'}`).join(' ') || duration
}

const ladder = (sentry) => {
  const steps = (sentry.ban_durations || []).map(time)
  if (sentry.permanent) return [...steps, 'good'].join(', then ')
  return steps.length > 1 ? `${steps.join(', then ')} each time after that` : steps[0]
}

const sentryClass = (sentry) => {
  if (sentry?.unread) return 'is-warn'
  if (!sentry?.enabled) return 'is-off'
  return sentry.enforcing ? 'is-on' : 'is-warn'
}

const columns = [
  { key: 'ip', label: 'IP Address', width: '150px' },
  { key: 'source', label: 'Source', width: '120px' },
  { key: 'reason', label: 'Reason', width: '200px' },
  { key: 'extension', label: 'Tried as', width: '160px' },
  { key: 'banned_at', label: 'Banned At', width: '180px' },
  { key: 'expires_at', label: 'Expires', width: '180px' },
  { key: 'status', label: 'Status', width: '100px' },
  { key: 'actions', label: '', width: '100px' }
]

const filteredIPs = computed(() => {
  if (statusFilter.value === 'all') return bannedIPs.value
  return bannedIPs.value.filter(ip => ip.status === statusFilter.value)
})

const bannedCount = computed(() =>
  bannedIPs.value.filter(ip => ip.status === 'banned').length
)

const unbannedCount = computed(() => {
  const today = new Date().toDateString()
  return bannedIPs.value.filter(ip =>
    ip.status === 'unbanned' && ip.unbanned_at && new Date(ip.unbanned_at).toDateString() === today
  ).length
})

const totalBans = computed(() => bannedIPs.value.length)

const loadBannedIPs = async () => {
  loading.value = true
  try {
    const response = await systemAPI.listBannedIPs({ status: 'all' })
    bannedIPs.value = response.data || []
  } catch (error) {
    console.error('Failed to load banned IPs:', error)
  } finally {
    loading.value = false
  }
}

const loadStatus = async () => {
  await loadServers()
  const names = servers.value.length ? servers.value.map((s) => s.name) : ['']
  sentries.value = await Promise.all(names.map(async (name) => {
    try {
      const response = await systemAPI.getSecurityStatus(name || undefined)
      return [name, response.data || { enabled: false }]
    } catch (error) {
      return [name, { unread: `Its state couldn't be read: ${apiError(error)}` }]
    }
  }))
}

const loadAll = () => Promise.all([loadStatus(), loadBannedIPs()])

const apiError = (error) => error.response?.data?.error || error.message

const banIP = async () => {
  if (!banForm.ip) return
  banning.value = true
  try {
    await systemAPI.banIP({ ip: banForm.ip, reason: banForm.reason, duration: banForm.duration })
    banForm.ip = ''
    banForm.reason = ''
    await loadAll()
  } catch (error) {
    toast?.error(apiError(error), "The address couldn't be banned")
  } finally {
    banning.value = false
  }
}

const unbanIP = async (ip) => {
  if (!(await askFirst(`Unban IP ${ip.ip}? This will allow traffic from this IP again.`, 'Unban', { danger: false }))) return

  try {
    await systemAPI.unbanIP(ip.ip)
    await loadAll()
  } catch (error) {
    console.error('Failed to unban IP:', error)
    toast?.error(apiError(error), "The address couldn't be unbanned")
  }
}

const formatDate = (dateStr) => {
  if (!dateStr) return '—'
  const date = new Date(dateStr)
  return date.toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' })
}

onMounted(() => {
  loadAll()
})
</script>

<style scoped>
.sentry-status {
  border: 1px solid var(--border-color);
  border-radius: 8px;
  padding: 12px 16px;
  margin-bottom: 16px;
  font-size: 13px;
  background: var(--bg-secondary);
}
.sentry-status.is-on { border-color: #86efac; background: #f0fdf4; }
.sentry-status.is-warn { border-color: #fcd34d; background: #fffbeb; }
.sentry-status code { font-size: 12px; }

.ban-form {
  display: grid;
  grid-template-columns: minmax(160px, 1fr) minmax(200px, 2fr) 150px auto;
  align-items: end;
  gap: var(--spacing-3);
  margin-bottom: var(--spacing-6);
  padding: var(--spacing-4);
  background: var(--bg-card);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-lg);
}
.ban-form-title {
  grid-column: 1 / -1;
  margin: 0;
  font-size: var(--text-sm);
  font-weight: var(--font-semibold);
  color: var(--text-primary);
}
.ban-form .field {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-1);
  min-width: 0;
}
.ban-form .form-label { margin: 0; }
.ban-form .optional { font-weight: var(--font-normal); color: var(--text-muted); }
.ban-submit { height: 38px; }

@media (max-width: 768px) {
  .ban-form { grid-template-columns: 1fr; }
}
.icon-lg { width: 24px; height: 24px; }
.text-bad { color: #ef4444; }
.text-good { color: #22c55e; }
.text-warning { color: #f59e0b; }

.ip-badge {
  background: #fef2f2;
  color: #dc2626;
  padding: 4px 8px;
  border-radius: 4px;
  font-size: 13px;
}
.source-badge {
  background: var(--bg-secondary);
  padding: 4px 8px;
  border-radius: 4px;
  font-size: 12px;
}
.icon-xs { width: 12px; height: 12px; }

.empty-icon { width: 48px; height: 48px; color: #22c55e; }
</style>
