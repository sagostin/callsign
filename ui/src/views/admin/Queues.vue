<template>
  <div class="queues-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Queues</h2>
        <p class="text-muted text-sm">Callers wait in line here until an agent is free. To ring several phones at once without a line, use a <router-link to="/admin/ring-groups">ring group</router-link>.</p>
      </div>
      <div class="header-actions">
        <button class="btn-primary" @click="$router.push('/admin/queues/new')">
          <PlusIcon class="btn-icon" /> New Queue
        </button>
      </div>
    </div>

    <!-- Stats Cards -->
    <div class="stats-row">
      <div class="stat-card">
        <div class="stat-value">{{ queues.length }}</div>
        <div class="stat-label">Call Queues</div>
      </div>
      <div class="stat-card highlight">
        <div class="stat-value">{{ totalAgents }}</div>
        <div class="stat-label">Total Agents</div>
      </div>
      <div class="stat-card" :class="{ 'alert': waitingCalls > 0 }">
        <div class="stat-value">{{ waitingCalls }}</div>
        <div class="stat-label">Waiting Calls</div>
      </div>
    </div>

    <p v-if="!isLoading && !queues.length" class="empty">No queues yet.</p>
    <div v-else class="queue-list">
      <div class="queue-grid">
        <div v-for="queue in queues" :key="queue.id" class="queue-card" :class="{ 'has-waiting': queue.waiting > 0 }">
          <div class="queue-header">
            <div class="queue-info">
              <h4>{{ queue.name }}</h4>
              <span class="queue-ext">Ext. {{ queue.extension }}</span>
            </div>
            <div class="queue-status" :class="queue.status.toLowerCase()">{{ queue.status }}</div>
          </div>
          <div class="queue-stats">
            <div class="queue-stat">
              <span class="stat-num">{{ queue.agents }}</span>
              <span class="stat-lbl">Agents</span>
            </div>
            <div class="queue-stat">
              <span class="stat-num">{{ queue.waiting }}</span>
              <span class="stat-lbl">Waiting</span>
            </div>
            <div class="queue-stat">
              <span class="stat-num">{{ queue.avgWait }}</span>
              <span class="stat-lbl">Avg Wait</span>
            </div>
          </div>
          <div class="queue-footer">
            <span class="strategy-badge">{{ queueStrategyLabel(queue.strategy) }}</span>
            <div class="queue-actions">
              <button class="btn-icon-sm" @click="$router.push(`/admin/queues/${queue.id}`)" :title="`Edit ${queue.name}`">
                <EditIcon />
              </button>
              <button class="btn-icon-sm" title="Open on the wallboard" @click="$router.push(`/admin/queues/wallboard?queue=${queue.id}`)">
                <BarChartIcon />
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>

  </div>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { 
  Plus as PlusIcon, 
  Edit as EditIcon,
  BarChart2 as BarChartIcon
} from 'lucide-vue-next'
import { queuesAPI, liveAPI } from '@/services/api'

const toast = inject('toast')

const isLoading = ref(false)

const queues = ref([])

onMounted(fetchQueues)

async function fetchQueues() {
  isLoading.value = true
  try {
    // Waiting counts and wait times come from the live stats, which cover
    // enabled queues.
    const [response, stats] = await Promise.all([
      queuesAPI.list(),
      liveAPI.getQueueStats().catch(() => ({ data: [] }))
    ])
    const live = new Map((stats.data || []).map(s => [s.id, s]))
    queues.value = (response.data || []).map(q => ({
      id: q.id,
      name: q.name,
      extension: q.extension,
      agents: q.agents?.length || 0,
      waiting: live.get(q.id)?.waiting_calls || 0,
      avgWait: formatWaitTime(live.get(q.id)?.avg_wait_time),
      strategy: q.strategy || 'longest-idle-agent',
      status: q.enabled === false ? 'Disabled' : (q.agents?.length ? 'Active' : 'Idle')
    }))
  } catch (error) {
    toast?.error(error.message, 'Failed to load queues')
    queues.value = []
  } finally {
    isLoading.value = false
  }
}

function formatWaitTime(seconds) {
  if (!seconds) return '0:00'
  const mins = Math.floor(seconds / 60)
  const secs = seconds % 60
  return `${mins}:${secs.toString().padStart(2, '0')}`
}

const totalAgents = computed(() => {
  return queues.value.reduce((sum, q) => sum + q.agents, 0)
})

const waitingCalls = computed(() => {
  return queues.value.reduce((sum, q) => sum + q.waiting, 0)
})

const queueStrategyLabel = (s) => ({
  'ring-all': 'Ring All', 'longest-idle-agent': 'Longest Idle Agent', 'round-robin': 'Round Robin',
  'top-down': 'Top Down', 'agent-with-least-talk-time': 'Least Talk Time',
  'agent-with-fewest-calls': 'Fewest Calls', 'sequentially-by-agent-order': 'Sequential by Agent Order',
  'ring-progressively': 'Ring Progressively', random: 'Random'
}[s] || s)

</script>

<style scoped>
.queues-page { padding: 0; }

.view-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 20px;
}
.header-content h2 { margin: 0 0 4px; }

.header-actions { display: flex; gap: 8px; }

.btn-primary, .btn-secondary {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 16px;
  border-radius: 6px;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  border: none;
}
.btn-primary { background: var(--primary-color); color: white; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-icon { width: 14px; height: 14px; }

/* Stats */
.stats-row { display: flex; gap: 16px; margin-bottom: 20px; }
.stat-card {
  flex: 1;
  background: white;
  border: 1px solid var(--border-color);
  border-radius: 8px;
  padding: 16px;
  text-align: center;
}
.stat-card.highlight { border-color: var(--primary-color); background: #f0f9ff; }
.stat-card.alert { border-color: #f59e0b; background: #fffbeb; }
.stat-value { font-size: 28px; font-weight: 700; color: var(--text-primary); }
.stat-label { font-size: 11px; color: var(--text-muted); text-transform: uppercase; margin-top: 4px; }

.empty { padding: 40px 16px; margin: 0; text-align: center; color: var(--text-muted); background: white; border: 1px dashed var(--border-color); border-radius: 8px; }

/* Queue Grid */
.queue-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(280px, 1fr)); gap: 16px; }

.queue-card {
  background: white;
  border: 1px solid var(--border-color);
  border-radius: 8px;
  overflow: hidden;
  transition: all 0.2s;
}
.queue-card:hover { box-shadow: 0 4px 12px rgba(0,0,0,0.08); }
.queue-card.has-waiting { border-left: 3px solid #f59e0b; }

.queue-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  padding: 14px;
  background: #f8fafc;
  border-bottom: 1px solid var(--border-color);
}
.queue-info h4 { margin: 0 0 4px; font-size: 14px; }
.queue-ext { font-size: 11px; color: var(--text-muted); font-family: monospace; }
.queue-status {
  font-size: 10px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 4px;
  text-transform: uppercase;
}
.queue-status.active { background: #dcfce7; color: #16a34a; }
.queue-status.idle { background: #f1f5f9; color: #64748b; }

.queue-stats {
  display: flex;
  padding: 14px;
  gap: 20px;
}
.queue-stat { text-align: center; flex: 1; }
.stat-num { display: block; font-size: 20px; font-weight: 700; color: var(--text-primary); }
.stat-lbl { font-size: 10px; color: var(--text-muted); text-transform: uppercase; }

.queue-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 10px 14px;
  background: #f8fafc;
  border-top: 1px solid var(--border-color);
}
.strategy-badge {
  font-size: 10px;
  background: #eff6ff;
  color: #3b82f6;
  padding: 3px 8px;
  border-radius: 4px;
  font-weight: 500;
}
.queue-actions { display: flex; gap: 4px; }
.btn-icon-sm {
  width: 28px;
  height: 28px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: white;
  border: 1px solid var(--border-color);
  border-radius: 4px;
  cursor: pointer;
  color: var(--text-muted);
}
.btn-icon-sm:hover { color: var(--primary-color); border-color: var(--primary-color); }
.btn-icon-sm svg { width: 14px; height: 14px; }

@media (max-width: 640px) {
  .view-header { flex-wrap: wrap; gap: 12px; }
  .stats-row { flex-wrap: wrap; }
  .stat-card { flex: 1 1 90px; }
}
</style>
