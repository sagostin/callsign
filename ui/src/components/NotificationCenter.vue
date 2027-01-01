<template>
  <div class="notification-center">
    <button class="notification-btn" type="button" @click="toggle" :class="{ 'has-unread': unread > 0 }" :aria-label="unread > 0 ? `Alerts, ${unread} new` : 'Alerts'" :aria-expanded="isOpen" title="Alerts">
      <BellIcon class="bell-icon" />
      <span v-if="unread > 0" class="badge" aria-hidden="true">{{ unread }}</span>
    </button>

    <Transition name="panel">
      <div v-if="isOpen" class="notification-panel">
        <div class="panel-header">
          <h4>Alerts</h4>
          <button class="close-btn" type="button" @click="isOpen = false" aria-label="Close alerts">
            <XIcon class="icon-sm" />
          </button>
        </div>

        <div class="notification-list" v-if="alerts.length">
          <router-link v-for="a in alerts" :key="a.id" :to="a.link" class="notification-item" :class="[a.kind, { unread: a.new }]" @click="isOpen = false">
            <span class="notification-icon" aria-hidden="true"><component :is="ICONS[a.kind] || AlertTriangle" /></span>
            <span class="notification-content">
              <span class="notification-title">{{ a.title }}<span v-if="a.new" class="sr-only"> (new)</span></span>
              <span class="notification-message">{{ a.message }}</span>
              <time class="notification-time" :datetime="a.at" :title="new Date(a.at).toLocaleString()">{{ ago(a.at, now) }}</time>
            </span>
          </router-link>
        </div>

        <div v-else class="empty-state">
          <BellOff class="empty-icon" />
          <p v-if="failed">The alerts can't be read at the moment.</p>
          <p v-else-if="system">Nothing wrong. Trouble with the servers and failed backups show up here.</p>
          <p v-else>Nothing in the last 7 days. Emergency calls, faxes that weren't sent and voicemails nobody on call took show up here.</p>
        </div>
      </div>
    </Transition>

    <div v-if="isOpen" class="overlay" @click="isOpen = false"></div>
  </div>
</template>

<script setup>
import { ref, computed, inject, watch, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import { Bell as BellIcon, BellOff, X as XIcon, PhoneCall, Voicemail, Printer, Server, DatabaseBackup, AlertTriangle } from 'lucide-vue-next'
import { bellAPI } from '@/services/api'
import { isSystemPath, activeTenantId } from '@/services/tenantContext'
import { ago, arrivals } from '@/services/bell'

const ICONS = { emergency: PhoneCall, voicemail: Voicemail, fax: Printer, server: Server, backup: DatabaseBackup }
const EVERY = 20000

const route = useRoute()
const toast = inject('toast', null)
const alerts = ref([])
const isOpen = ref(false)
const failed = ref(false)
const now = ref(Date.now())
const system = computed(() => isSystemPath(route.path))
// Whose alerts these are: a tenant's, or the system's.
const scope = computed(() => (system.value ? 'system' : activeTenantId(route.path)))
const unread = computed(() => alerts.value.filter((a) => a.new).length)

let shown = null // the ids listed before, null before the first answer
let timer = null

async function load() {
  clearTimeout(timer)
  const of = scope.value
  if (!of) return
  try {
    const list = (await bellAPI.list(of === 'system')).data || []
    if (scope.value !== of) return // another tenant's page by now
    for (const a of arrivals(shown, list)) {
      toast?.[a.kind === 'emergency' ? 'error' : 'warning'](a.message, a.title)
    }
    shown = list.map((a) => a.id)
    alerts.value = list
    failed.value = false
    now.value = Date.now()
    if (isOpen.value) markSeen()
  } catch {
    failed.value = true
  }
  if (scope.value === of && timer !== 'off') {
    clearTimeout(timer)
    timer = setTimeout(load, EVERY)
  }
}

// What was new stays marked while the panel is open.
function markSeen() {
  if (unread.value) bellAPI.seen(system.value, alerts.value[0].at).catch(() => {})
}

function toggle() {
  isOpen.value = !isOpen.value
  now.value = Date.now()
  if (isOpen.value) markSeen()
}

watch(isOpen, (open) => {
  if (!open) alerts.value = alerts.value.map((a) => ({ ...a, new: false }))
})

watch(scope, () => {
  isOpen.value = false
  alerts.value = []
  shown = null
  load()
})

const onKey = (e) => { if (e.key === 'Escape') isOpen.value = false }
const onShow = () => { if (!document.hidden) load() }

onMounted(() => {
  document.addEventListener('keydown', onKey)
  document.addEventListener('visibilitychange', onShow)
  load()
})
onUnmounted(() => {
  document.removeEventListener('keydown', onKey)
  document.removeEventListener('visibilitychange', onShow)
  clearTimeout(timer)
  timer = 'off'
})
</script>

<style scoped>
.notification-center {
  position: relative;
}

.notification-btn {
  position: relative;
  background: none;
  border: none;
  cursor: pointer;
  padding: 8px;
  border-radius: 8px;
  color: var(--text-muted);
  transition: all 0.2s;
}

.notification-btn:hover {
  background: var(--bg-app);
  color: var(--text-primary);
}

.notification-btn.has-unread {
  color: var(--primary-color);
}

.bell-icon {
  width: 20px;
  height: 20px;
}

.badge {
  position: absolute;
  top: 2px;
  right: 2px;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  font-size: 10px;
  font-weight: 700;
  color: white;
  background: #ef4444;
  border-radius: 9px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.overlay {
  position: fixed;
  inset: 0;
  z-index: 99;
}

.notification-panel {
  position: absolute;
  top: 100%;
  right: 0;
  margin-top: 8px;
  width: 380px;
  max-height: 480px;
  background: white;
  border: 1px solid var(--border-color);
  border-radius: 12px;
  box-shadow: 0 20px 40px rgba(0, 0, 0, 0.15);
  z-index: 100;
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.panel-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 14px 16px;
  border-bottom: 1px solid var(--border-color);
  background: var(--bg-app);
}

.panel-header h4 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
}

.close-btn {
  background: none;
  border: none;
  cursor: pointer;
  color: var(--text-muted);
  padding: 4px;
  display: flex;
}

.notification-list {
  flex: 1;
  overflow-y: auto;
}

.notification-item {
  display: flex;
  gap: 12px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--border-color);
  color: inherit;
  text-decoration: none;
  transition: background 0.2s;
}

.notification-item:hover {
  background: var(--bg-app);
}

.notification-item.unread {
  background: #f0f9ff;
}

.notification-item.unread:hover {
  background: #e0f2fe;
}

.notification-icon {
  flex-shrink: 0;
  width: 32px;
  height: 32px;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: #e2e8f0;
  color: #64748b;
}

.notification-icon svg {
  width: 16px;
  height: 16px;
}

.notification-item.emergency .notification-icon { background: #fee2e2; color: #dc2626; }
.notification-item.fax .notification-icon, .notification-item.server .notification-icon, .notification-item.backup .notification-icon, .notification-item.voicemail .notification-icon { background: #fef3c7; color: #b45309; }

.notification-content {
  flex: 1;
  min-width: 0;
}

.notification-title, .notification-message, .notification-time { display: block; }

.notification-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-primary);
  margin-bottom: 2px;
}

.notification-message {
  font-size: 12px;
  color: var(--text-muted);
  overflow-wrap: anywhere;
}

.notification-time {
  font-size: 10px;
  color: var(--text-muted);
  margin-top: 4px;
}

.empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 40px 20px;
  color: var(--text-muted);
}

.empty-icon {
  width: 40px;
  height: 40px;
  margin-bottom: 12px;
  opacity: 0.5;
}

.empty-state p {
  margin: 0;
  font-size: 13px;
}

.icon-sm { width: 16px; height: 16px; }

/* Transitions */
.panel-enter-active,
.panel-leave-active {
  transition: all 0.2s ease;
}

.panel-enter-from,
.panel-leave-to {
  opacity: 0;
  transform: translateY(-10px);
}

@media (max-width: 480px) {
  .notification-panel { position: fixed; top: 60px; left: 8px; right: 8px; width: auto; max-height: calc(100dvh - 80px); }
}
</style>
