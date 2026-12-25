<template>
  <section class="sessions">
    <div class="sessions-head">
      <div>
        <h3 class="sessions-title">Where you're signed in</h3>
        <p class="text-muted text-sm">
          Each browser or app that's signed in as you. Sign out one you don't recognise, or all of them but this one.
        </p>
      </div>
      <button v-if="others > 0" class="btn-secondary" :disabled="busy" @click="endOthers">
        Sign out everywhere else
      </button>
    </div>

    <p v-if="error" class="text-bad text-sm">{{ error }}</p>
    <p v-else-if="loading" class="text-muted text-sm">Loading…</p>
    <ul v-else class="session-list">
      <li v-for="s in sessions" :key="s.id" class="session-row">
        <MonitorIcon class="session-icon" aria-hidden="true" />
        <div class="session-info">
          <span class="session-device">
            {{ device(s.user_agent) }}
            <span v-if="s.current" class="badge badge-good">This browser</span>
          </span>
          <span class="text-muted text-sm">
            {{ s.ip || 'Unknown address' }} · signed in {{ when(s.created_at) }} · last used {{ when(s.last_seen_at) }}
          </span>
        </div>
        <button v-if="!s.current" class="btn-link" :disabled="busy" @click="end(s)">Sign out</button>
      </li>
    </ul>
  </section>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { Monitor as MonitorIcon } from 'lucide-vue-next'
import { authAPI } from '@/services/api'

const sessions = ref([])
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const others = computed(() => sessions.value.filter(s => !s.current).length)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const r = await authAPI.sessions()
    sessions.value = Array.isArray(r.data) ? r.data : []
  } catch (e) {
    error.value = e.message || "Couldn't load your sign-ins"
  } finally {
    loading.value = false
  }
}

async function end(s) {
  busy.value = true
  try {
    await authAPI.endSession(s.id)
    await load()
  } catch (e) {
    error.value = e.message || "Couldn't sign that browser out"
  } finally {
    busy.value = false
  }
}

async function endOthers() {
  busy.value = true
  try {
    await authAPI.endOtherSessions()
    await load()
  } catch (e) {
    error.value = e.message || "Couldn't sign the others out"
  } finally {
    busy.value = false
  }
}

// A short name for a browser from its user agent.
function device(ua) {
  if (!ua) return 'Unknown browser'
  const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome'
    : /Safari\//.test(ua) ? 'Safari' : ''
  const os = /iPhone|iPad/.test(ua) ? 'iOS' : /Android/.test(ua) ? 'Android' : /Mac OS X/.test(ua) ? 'macOS'
    : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : ''
  if (browser && os) return `${browser} on ${os}`
  return browser || os || ua.slice(0, 60)
}

function when(t) {
  if (!t) return ''
  const d = new Date(t)
  const mins = Math.round((Date.now() - d.getTime()) / 60000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins} min ago`
  if (mins < 24 * 60) return `${Math.round(mins / 60)} h ago`
  return d.toLocaleDateString()
}

onMounted(load)
</script>

<style scoped>
.sessions-head {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: var(--spacing-4);
  margin-bottom: var(--spacing-4);
}
.sessions-title {
  margin: 0 0 4px;
  font-size: var(--text-base);
}
.session-list {
  list-style: none;
  margin: 0;
  padding: 0;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
}
.session-row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 14px;
}
.session-row + .session-row {
  border-top: 1px solid var(--border-color);
}
.session-icon {
  width: 18px;
  height: 18px;
  color: var(--text-muted);
  flex-shrink: 0;
}
.session-info {
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: 1;
  min-width: 0;
}
.session-device {
  display: flex;
  align-items: center;
  gap: 8px;
  font-weight: 500;
}
.btn-link {
  background: none;
  border: none;
  color: var(--primary-color);
  cursor: pointer;
  font: inherit;
  padding: 4px 6px;
}
.btn-link:disabled {
  opacity: 0.5;
  cursor: default;
}
</style>
