<template>
  <div class="view-header">
    <div class="header-content">
      <h2>System Logs</h2>
      <p class="text-muted text-sm">What FreeSWITCH and CallSign are logging, as it happens. The latest 5,000 lines are kept until CallSign restarts.</p>
    </div>
    <div class="header-actions">
      <ServerPicker v-model="server" :servers="servers" />
      <div class="connection-status" :class="state.good ? 'online' : 'offline'" role="status">
        <span class="dot"></span>
        {{ state.text }}
      </div>
      <button v-if="refused" class="btn-secondary small" @click="connect">Try again</button>
      <button class="btn-secondary small" @click="togglePause">{{ paused ? 'Resume' : 'Pause' }}</button>
      <button class="btn-secondary small" @click="download" :disabled="!shown.length">Download</button>
      <button class="btn-secondary small" @click="clearLogs">Clear</button>
    </div>
  </div>

  <div class="logs-container">
    <div class="filter-bar">
      <select v-model="source" class="level-filter" aria-label="Source">
        <option value="">FreeSWITCH and CallSign</option>
        <option value="freeswitch">FreeSWITCH only</option>
        <option value="api">CallSign only</option>
      </select>
      <select v-model="level" class="level-filter" aria-label="Level">
        <option value="DEBUG">Everything, with debug</option>
        <option value="INFO">Info and worse</option>
        <option value="NOTICE">Notices and worse</option>
        <option value="WARNING">Warnings and errors</option>
        <option value="ERROR">Errors only</option>
      </select>
      <input v-model="search" type="text" class="search-input" aria-label="Search the lines" placeholder="Search messages, modules or a call's ID">
    </div>

    <div class="console-output" ref="consoleRef" tabindex="0" aria-label="Log lines" @scroll="onScroll">
      <div v-for="row in shown" :key="row.key" class="line">
        <span class="timestamp">{{ formatTime(row.timestamp) }}</span>
        <span class="level-badge" :class="(row.level || 'info').toLowerCase()">{{ row.badge || row.level }}</span>
        <span class="module" v-if="row.module">[{{ row.module }}]</span>
        <span class="message">{{ row.message }}<button v-if="row.call" class="call-link" title="Show only this call's lines" @click="search = row.call">{{ row.call.slice(0, 8) }}</button></span>
      </div>
      <div v-if="!shown.length" class="empty-console">{{ emptyText }}</div>
    </div>
    <button v-if="!following && shown.length" class="jump" @click="follow">Jump to the latest</button>

    <form class="command-bar" @submit.prevent="sendCommand">
      <span class="prompt">fs&gt;</span>
      <input
        v-model="command"
        type="text"
        class="command-input"
        aria-label="FreeSWITCH command"
        placeholder="FreeSWITCH command, such as sofia status. Commands are recorded in the audit log."
        autocomplete="off"
        spellcheck="false"
        :disabled="!connected"
        @keydown.up.prevent="recall(-1)"
        @keydown.down.prevent="recall(1)">
      <button class="btn-send" type="submit" :disabled="!connected || !command.trim()">Send</button>
    </form>
  </div>
</template>

<script setup>
import { ref, shallowRef, computed, onUnmounted, nextTick, watch } from 'vue'
import ServerPicker from '@/components/system/ServerPicker.vue'
import { useServerChoice } from '@/composables/useServerChoice'

const MAX_ROWS = 2000
const RANK = { DEBUG: 0, INFO: 1, NOTICE: 2, WARNING: 3, ERROR: 4 }

const rows = shallowRef([]) // log lines, and commands with their answers
const frozen = shallowRef(null) // what's shown while paused
const connected = ref(false)
const switchUp = ref(true)
const refused = ref('') // why the server won't show the logs
const command = ref('')
const source = ref('')
const level = ref('INFO')
const search = ref('')
const consoleRef = ref(null)
const following = ref(true)

const paused = computed(() => frozen.value !== null)

const shown = computed(() => {
  const text = search.value.trim().toLowerCase()
  return (frozen.value || rows.value).filter(row => {
    if (row.local) return true
    if (source.value && row.source !== source.value) return false
    if ((RANK[row.level] ?? 1) < RANK[level.value]) return false
    return !text || `${row.message} ${row.module || ''} ${row.call || ''}`.toLowerCase().includes(text)
  })
})

const waiting = computed(() => (servers.value.some((s) => s.name === server.value && s.state !== 'working') ? `${server.value} isn't running` : 'Connecting…'))

const state = computed(() => {
  if (refused.value) return { good: false, text: refused.value }
  if (!connected.value) return { good: false, text: waiting.value }
  if (!switchUp.value) return { good: false, text: 'FreeSWITCH isn\'t connected' }
  return { good: true, text: paused.value ? 'Paused' : 'Live' }
})

const emptyText = computed(() => {
  if (refused.value) return refused.value
  if (!connected.value) return waiting.value
  return rows.value.length ? 'No lines match.' : 'Nothing logged yet.'
})

// Another server's logs start afresh.
const { servers, server, loadServers } = useServerChoice(() => {
  const old = ws
  ws = null
  old?.close()
  rows.value = []
  frozen.value = null
  connected.value = false
  switchUp.value = true
  last = { seq: 0, time: 0 }
  if (!left) connect()
})

let ws = null
let retry = null
let left = false
let localKey = 0
let last = { seq: 0, time: 0 } // the newest line seen

const connect = () => {
  clearTimeout(retry)
  refused.value = ''
  const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  const socket = new WebSocket(`${protocol}//${window.location.host}/api/system/console${server.value ? `?server=${encodeURIComponent(server.value)}` : ''}`)
  ws = socket
  // The token goes in the first message, never in the address.
  socket.onopen = () => socket.send(JSON.stringify({ type: 'auth', token: localStorage.getItem('token') || '' }))
  socket.onmessage = (event) => receive(JSON.parse(event.data))
  socket.onclose = () => {
    if (ws !== socket) return
    connected.value = false
    if (left || refused.value) return
    retry = setTimeout(connect, 5000)
    if (servers.value.length) loadServers() // is it still running?
  }
}

const receive = (msg) => {
  if (msg.connected !== undefined) switchUp.value = msg.connected
  switch (msg.type) {
    case 'auth_success':
      connected.value = true
      if (servers.value.some((s) => s.name === server.value && s.state !== 'working')) loadServers() // it's back
      if (level.value === 'DEBUG') sendDebug()
      addLines(msg.lines || [])
      break
    case 'auth_error':
      refused.value = msg.message || 'The logs can\'t be shown'
      break
    case 'lines':
      addLines(msg.lines || [])
      break
    case 'response':
      addLocal('INFO', (msg.body || '').trimEnd() || '(no output)', 'reply')
      break
    case 'error':
      addLocal('ERROR', msg.message)
      break
  }
}

// addLines skips lines already here: a new connection starts with the
// recent ones. Numbers start over when CallSign restarts, times don't.
const addLines = (lines) => {
  const fresh = lines.filter(l => l.seq > last.seq || Date.parse(l.timestamp) > last.time)
  if (!fresh.length) return
  const newest = fresh[fresh.length - 1]
  last = { seq: newest.seq, time: Date.parse(newest.timestamp) }
  add(fresh.map(l => ({ ...l, key: `${l.timestamp}-${l.seq}` })))
}

const addLocal = (lvl, message, badge) => {
  add([{ key: `local-${++localKey}`, local: true, level: lvl, badge, message, timestamp: new Date().toISOString() }])
}

const add = (more) => {
  rows.value = [...rows.value, ...more].slice(-MAX_ROWS)
}

const follow = () => {
  following.value = true
  nextTick(() => {
    const el = consoleRef.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

// Scrolling up stops following; scrolling back to the end starts again.
const onScroll = () => {
  const el = consoleRef.value
  following.value = el.scrollHeight - el.scrollTop - el.clientHeight < 30
}

watch(shown, () => { if (following.value) follow() })

const sendDebug = () => {
  if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'debug', on: level.value === 'DEBUG' }))
}
watch(level, (now, before) => {
  if (connected.value && (now === 'DEBUG' || before === 'DEBUG')) sendDebug()
})

const history = []
let at = 0
const sendCommand = () => {
  const text = command.value.trim()
  if (!text || !connected.value || ws?.readyState !== WebSocket.OPEN) return
  if (paused.value) frozen.value = null // or the answer wouldn't show
  ws.send(JSON.stringify({ type: 'command', command: text }))
  addLocal('INFO', text, 'fs>')
  if (history[history.length - 1] !== text) history.push(text)
  at = history.length
  command.value = ''
  follow()
}

const recall = (by) => {
  at = Math.min(Math.max(at + by, 0), history.length)
  command.value = history[at] || ''
}

const togglePause = () => {
  frozen.value = paused.value ? null : rows.value
}

const clearLogs = () => {
  rows.value = []
  if (paused.value) frozen.value = []
}

const download = () => {
  const text = shown.value.map(r => `${r.timestamp} ${r.badge || r.level} ${r.module ? `[${r.module}] ` : ''}${r.message}${r.call ? ` (${r.call})` : ''}`).join('\n')
  const url = URL.createObjectURL(new Blob([text + '\n'], { type: 'text/plain' }))
  const a = document.createElement('a')
  a.href = url
  a.download = `callsign-logs-${server.value ? `${server.value}-` : ''}${new Date().toISOString().slice(0, 19).replace(/:/g, '-')}.txt`
  a.click()
  URL.revokeObjectURL(url)
}

const formatTime = (ts) => {
  const d = new Date(ts)
  return d.toLocaleTimeString('en-US', { hour12: false }) + '.' + String(d.getMilliseconds()).padStart(3, '0')
}

onUnmounted(() => {
  left = true
  clearTimeout(retry)
  ws?.close()
})
</script>

<style scoped>
.view-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: var(--spacing-lg);
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.connection-status {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 500;
  padding: 4px 10px;
  border-radius: 12px;
}
.connection-status.online { background: #dcfce7; color: #16a34a; }
.connection-status.offline { background: #fee2e2; color: #dc2626; }
.dot { width: 8px; height: 8px; border-radius: 50%; }
.connection-status.online .dot { background: #16a34a; animation: pulse 2s infinite; }
.connection-status.offline .dot { background: #dc2626; }
@keyframes pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.5; }
}

.logs-container {
  position: relative;
  background: #0d1117;
  border-radius: var(--radius-md);
  height: calc(100vh - 200px);
  overflow: hidden;
  display: flex;
  flex-direction: column;
  border: 1px solid #30363d;
}

.filter-bar {
  display: flex;
  gap: 12px;
  padding: 12px 16px;
  background: #161b22;
  border-bottom: 1px solid #30363d;
}

.level-filter, .search-input {
  background: #0d1117;
  border: 1px solid #30363d;
  border-radius: 6px;
  padding: 6px 12px;
  color: #c9d1d9;
  font-size: 12px;
}
.search-input { flex: 1; }
.level-filter:focus, .search-input:focus { outline: none; border-color: #58a6ff; }

.console-output {
  color: #c9d1d9;
  font-family: 'Fira Code', 'Consolas', monospace;
  font-size: 12px;
  overflow-y: auto;
  flex: 1;
  padding: 12px 16px;
  line-height: 1.6;
}

.line { display: flex; align-items: flex-start; gap: 8px; margin-bottom: 2px; }
.timestamp { color: #6e7681; min-width: 100px; }
.level-badge { 
  font-size: 10px; 
  font-weight: 700; 
  padding: 1px 6px; 
  border-radius: 3px; 
  text-transform: uppercase;
  min-width: 50px;
  text-align: center;
}
.level-badge.debug { background: #21262d; color: #8b949e; }
.level-badge.info { background: #1f3d5c; color: #58a6ff; }
.level-badge.notice { background: #1a3826; color: #3fb950; }
.level-badge.warning { background: #3b2e1a; color: #d29922; }
.level-badge.error { background: #492828; color: #f85149; }
.module { color: #a371f7; }
.message { color: #c9d1d9; flex: 1; min-width: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
.call-link { margin-left: 8px; padding: 0; background: none; border: none; color: #58a6ff; font: inherit; cursor: pointer; }
.call-link:hover { text-decoration: underline; }

.jump {
  position: absolute;
  bottom: 70px;
  left: 50%;
  transform: translateX(-50%);
  background: #1f6feb;
  color: white;
  border: none;
  border-radius: 14px;
  padding: 6px 14px;
  font-size: 12px;
  cursor: pointer;
}

.empty-console { color: #6e7681; font-style: italic; text-align: center; padding: 40px; }

.command-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 16px;
  background: #161b22;
  border-top: 1px solid #30363d;
}

.prompt { color: #3fb950; font-weight: 700; font-family: monospace; }

.command-input {
  flex: 1;
  background: #0d1117;
  border: 1px solid #30363d;
  border-radius: 6px;
  padding: 8px 12px;
  color: #c9d1d9;
  font-family: 'Fira Code', monospace;
  font-size: 13px;
}
.command-input:focus { outline: none; border-color: #58a6ff; }
.command-input:disabled { opacity: 0.5; }

.btn-send {
  background: #238636;
  color: white;
  border: none;
  padding: 8px 16px;
  border-radius: 6px;
  font-weight: 600;
  cursor: pointer;
}
.btn-send:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-send:hover:not(:disabled) { background: #2ea043; }

.btn-secondary {
  background: #21262d;
  border: 1px solid #30363d;
  color: #c9d1d9;
  padding: 6px 12px;
  border-radius: 6px;
  font-size: 12px;
  cursor: pointer;
}
.btn-secondary:hover:not(:disabled) { background: #30363d; }
.btn-secondary:disabled { opacity: 0.5; cursor: not-allowed; }

@media (max-width: 768px) {
  .view-header, .filter-bar { flex-direction: column; align-items: stretch; }
  .header-actions { flex-wrap: wrap; }
  .line { flex-wrap: wrap; }
  .message { flex-basis: 100%; }
}
</style>
