<template>
  <div ref="page" class="wallboard">
    <div class="view-header">
      <div class="header-content">
        <h2>Queue Wallboard</h2>
        <p class="text-muted text-sm">Who is waiting, what each agent is doing, and callbacks you've promised.</p>
      </div>
      <div class="header-actions">
        <select v-if="board.queues.length > 1" v-model="picked" class="queue-picker" aria-label="Queue">
          <option value="">All queues</option>
          <option v-for="q in board.queues" :key="q.id" :value="String(q.id)">{{ q.name }}</option>
        </select>
        <button v-if="canFullscreen" class="btn btn-secondary" @click="toggleFullscreen">
          <component :is="fullscreen ? MinimizeIcon : MaximizeIcon" class="icon" />
          {{ fullscreen ? 'Exit full screen' : 'Full screen' }}
        </button>
      </div>
    </div>

    <div v-if="notice" class="notice" role="status">
      <AlertIcon class="icon" /> {{ notice }}
    </div>

    <p v-if="!loaded && !failed" class="text-muted">Loading…</p>

    <template v-if="loaded">
      <div class="totals">
        <div class="total" :class="{ warn: waitingCount > 0 }">
          <span class="total-value">{{ board.live ? waitingCount : '–' }}</span>
          <span class="total-label">Waiting</span>
        </div>
        <div class="total" :class="{ warn: waitingCount > 0 }">
          <span class="total-value">{{ board.live ? clock(longestWait) : '–' }}</span>
          <span class="total-label">Longest wait</span>
        </div>
        <div class="total">
          <span class="total-value">{{ board.live ? `${readyCount}/${signedInCount}` : '–' }}</span>
          <span class="total-label">Agents ready</span>
        </div>
        <div class="total">
          <span class="total-value">{{ openCallbacks.length }}</span>
          <span class="total-label">Callbacks to make</span>
        </div>
      </div>

      <div v-if="board.queues.length === 0" class="card empty">
        <p>There are no queues turned on.</p>
        <router-link to="/admin/queues/new" class="btn btn-primary">Add a queue</router-link>
      </div>

      <section v-for="q in queues" :key="q.id" class="card" :aria-label="q.name">
        <header class="card-head">
          <h3>{{ q.name }}</h3>
          <span class="ext">Ext. {{ q.extension }}</span>
          <span class="spacer"></span>
          <span class="text-muted text-sm">Average wait, last hour: {{ q.avg_wait_time ? clock(q.avg_wait_time) : '–' }}</span>
        </header>
        <div class="columns">
          <div class="column">
            <h4>Waiting<span v-if="board.live"> ({{ q.waiting.length }})</span></h4>
            <ol v-if="q.waiting.length" class="rows">
              <li v-for="(w, i) in q.waiting" :key="i" class="row">
                <span class="who">
                  <strong>{{ w.name && w.name !== w.number ? w.name : phone(w.number) }}</strong>
                  <span v-if="w.name && w.name !== w.number" class="sub">{{ phone(w.number) }}</span>
                </span>
                <span class="time">{{ clock(w.waited + age) }}</span>
              </li>
            </ol>
            <p v-else class="text-muted text-sm">{{ board.live ? 'Nobody is waiting.' : 'Not known right now.' }}</p>
          </div>
          <div class="column">
            <h4>Agents</h4>
            <ul v-if="q.agents.length" class="rows">
              <li v-for="a in q.agents" :key="a.id" class="row" :class="{ dim: a.state === 'signed_out' }">
                <span class="who">
                  <strong>{{ a.name || `Ext. ${a.extension}` }}</strong>
                  <span v-if="a.name" class="sub">{{ a.extension }}</span>
                </span>
                <span class="state" :class="STATES[a.state]?.tone">
                  <span class="dot"></span>{{ stateText(a) }}
                </span>
                <span class="time">{{ stateTime(a) }}</span>
                <span class="act">
                  <button
                    v-if="a.signed_in && board.live"
                    class="btn btn-secondary btn-small"
                    :disabled="busy === `agent-${a.id}`"
                    :aria-label="`${a.paused ? 'Resume' : 'Pause'} ${a.name || a.extension}`"
                    :title="a.paused ? 'Send them calls again, in all their queues' : 'Stop sending them calls, in all their queues'"
                    @click="togglePause(q, a)"
                  >{{ a.paused ? 'Resume' : 'Pause' }}</button>
                </span>
              </li>
            </ul>
            <p v-else class="text-muted text-sm">
              This queue has no agents. <router-link :to="`/admin/queues/${q.id}`">Add some</router-link>
            </p>
          </div>
        </div>
      </section>

      <section v-if="callbacks.length" class="card" aria-label="Callbacks">
        <header class="card-head">
          <h3>Callbacks</h3>
          <span class="text-muted text-sm">Open ones, and those that ended in the last day.</span>
        </header>
        <div class="table-wrap">
          <table>
            <thead>
              <tr><th>Caller</th><th>Queue</th><th>Asked</th><th>Status</th><th>Tries</th><th><span class="sr-only">Actions</span></th></tr>
            </thead>
            <tbody>
              <tr v-for="cb in callbacks" :key="cb.id" :class="{ dim: cb.completed_at }">
                <td>
                  <span class="who">
                    <strong>{{ cb.caller_name && cb.caller_name !== cb.caller_number ? cb.caller_name : phone(cb.callback_number) }}</strong>
                    <span v-if="cb.caller_name && cb.caller_name !== cb.caller_number" class="sub">{{ phone(cb.callback_number) }}</span>
                  </span>
                </td>
                <td>{{ cb.queue_name }}</td>
                <td class="nowrap">{{ when(cb.requested_at) }}</td>
                <td>
                  <strong class="cb-status" :class="CALLBACK[cb.status]?.tone">{{ CALLBACK[cb.status]?.label || cb.status }}</strong>
                  <span class="sub">{{ callbackDetail(cb) }}</span>
                </td>
                <td>{{ cb.attempts }} of {{ cb.max_attempts }}</td>
                <td class="right">
                  <button
                    v-if="cb.status === 'pending'"
                    class="btn btn-secondary btn-small"
                    :disabled="busy === `cb-${cb.id}`"
                    @click="cancelCallback(cb)"
                  >Cancel</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </template>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, inject, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { TriangleAlert as AlertIcon, Maximize2 as MaximizeIcon, Minimize2 as MinimizeIcon } from 'lucide-vue-next'
import { queuesAPI } from '@/services/api'
import { formatPhoneNumber } from '@/utils/formatters'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()

const POLL_MS = 3000

const board = ref({ live: false, queues: [], callbacks: [] })
const loaded = ref(false)
const failed = ref('') // why the last refresh didn't work
const busy = ref('')
const fetchedAt = ref(0)
const now = ref(Date.now())

// ============ Loading ============

let latest = 0
async function load() {
  const mine = ++latest
  try {
    const { data } = await queuesAPI.wallboard()
    if (mine !== latest) return
    board.value = data
    fetchedAt.value = now.value = Date.now()
    loaded.value = true
    failed.value = ''
  } catch (err) {
    if (mine === latest) failed.value = err.message || 'No answer'
  }
}

let timer, ticker
async function poll() {
  if (!document.hidden) await load()
  if (timer !== null) timer = setTimeout(poll, POLL_MS)
}
const onVisible = () => { if (!document.hidden) load() }

onMounted(() => {
  poll()
  ticker = setInterval(() => { now.value = Date.now() }, 1000)
  document.addEventListener('visibilitychange', onVisible)
  document.addEventListener('fullscreenchange', onFullscreen)
})
onUnmounted(() => {
  clearTimeout(timer)
  timer = null
  clearInterval(ticker)
  document.removeEventListener('visibilitychange', onVisible)
  document.removeEventListener('fullscreenchange', onFullscreen)
})

const notice = computed(() => {
  if (failed.value) return loaded.value ? `Not updating: ${failed.value}. What you see may be out of date.` : `Couldn't load the wallboard: ${failed.value}`
  if (loaded.value && !board.value.live) return "The phone system isn't answering, so callers and agents can't be shown right now."
  return ''
})

// ============ Which queue ============

const picked = ref(String(route.query.queue || ''))
watch(picked, id => router.replace({ query: { ...route.query, queue: id || undefined } }))
watch(() => route.query.queue, id => { picked.value = String(id || '') })

// Those doing something come first, signed-out agents last.
const ORDER = ['ringing', 'talking', 'ready', 'wrap_up', 'held', 'other_call', 'break', 'unknown', 'signed_out']
const queues = computed(() => board.value.queues
  .filter(q => !pickedQueue.value || q.id === pickedQueue.value.id)
  .map(q => ({ ...q, agents: [...q.agents].sort((a, b) => ORDER.indexOf(a.state) - ORDER.indexOf(b.state)) })))
const pickedQueue = computed(() => board.value.queues.find(q => String(q.id) === picked.value))
const callbacks = computed(() => board.value.callbacks.filter(cb => !pickedQueue.value || cb.queue_id === pickedQueue.value.id))
const openCallbacks = computed(() => callbacks.value.filter(cb => !cb.completed_at))

// ============ Totals ============

const age = computed(() => Math.max(0, Math.floor((now.value - fetchedAt.value) / 1000)))
const waitingCount = computed(() => queues.value.reduce((n, q) => n + q.waiting.length, 0))
const longestWait = computed(() => waitingCount.value
  ? Math.max(...queues.value.flatMap(q => q.waiting.map(w => w.waited))) + age.value : 0)
// Someone in several queues is one agent.
const agentsBy = test => new Set(queues.value.flatMap(q => q.agents.filter(test).map(a => a.extension))).size
const readyCount = computed(() => agentsBy(a => a.state === 'ready'))
const signedInCount = computed(() => agentsBy(a => a.state !== 'signed_out' && a.state !== 'unknown'))

// ============ Wording ============

const STATES = {
  ready: { label: 'Ready', tone: 'good' },
  ringing: { label: 'Ringing', tone: 'warn' },
  talking: { label: 'On a queue call', tone: 'info' },
  other_call: { label: 'On another call', tone: 'info' },
  wrap_up: { label: 'Wrapping up', tone: 'warn' },
  held: { label: "Didn't take a call", tone: 'warn' },
  break: { label: 'On break', tone: 'off' },
  signed_out: { label: 'Signed out', tone: 'off' },
  unknown: { label: 'Not known', tone: 'off' }
}
const CALLBACK = {
  pending: { label: 'Waiting', tone: 'warn' },
  calling: { label: 'Ringing them', tone: 'info' },
  connected: { label: 'Answered', tone: 'info' },
  completed: { label: 'Done', tone: 'good' },
  failed: { label: 'Not reached', tone: 'bad' },
  expired: { label: 'Expired', tone: 'bad' },
  cancelled: { label: 'Cancelled', tone: 'off' }
}

const stateText = a => {
  const label = STATES[a.state]?.label || a.state
  return a.paused && a.state !== 'break' && a.state !== 'unknown' ? `${label}, then on break` : label
}
// Wrap-up and a missed call count down to the next offer; the rest count up.
const stateTime = a => {
  if (a.ready_in > 0) return `${clock(Math.max(0, a.ready_in - age.value))} left`
  return a.for >= 0 && a.state !== 'signed_out' ? clock(a.for + age.value) : ''
}

function clock(seconds) {
  const s = Math.max(0, Math.floor(seconds || 0))
  const two = n => String(n).padStart(2, '0')
  const h = Math.floor(s / 3600)
  const m = Math.floor(s / 60) % 60
  return h ? `${h}:${two(m)}:${two(s % 60)}` : `${m}:${two(s % 60)}`
}

// Extensions stay as they are.
const phone = n => {
  if (!n || /^(anonymous|unknown|restricted|private|0+)$/i.test(n)) return 'Withheld number'
  return /^\+?\d{10,15}$/.test(n) ? formatPhoneNumber(n) : n
}

const when = at => {
  const d = new Date(at)
  const time = d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
  return d.toDateString() === new Date(now.value).toDateString()
    ? time : `${d.toLocaleDateString([], { month: 'short', day: 'numeric' })}, ${time}`
}

const callbackDetail = cb => {
  if (cb.status !== 'pending') return cb.result
  const later = cb.next_at && new Date(cb.next_at) > now.value
  const next = later ? `Next try at ${when(cb.next_at)}` : 'Called when an agent is free'
  return cb.result ? `${cb.result}. ${next}` : next
}

// ============ Actions ============

async function act(key, request, done, wrong) {
  busy.value = key
  try {
    await request()
    toast?.success(done)
  } catch (err) {
    toast?.error(err.message, wrong)
  }
  await load()
  busy.value = ''
}

const togglePause = (q, a) => act(`agent-${a.id}`,
  () => a.paused ? queuesAPI.unpauseAgent(q.id, a.id) : queuesAPI.pauseAgent(q.id, a.id),
  `${a.name || a.extension} is ${a.paused ? 'taking calls again' : 'on break'}`,
  `Couldn't ${a.paused ? 'resume' : 'pause'} them`)

const cancelCallback = async (cb) => {
  if (!(await askFirst(`Cancel the callback to ${phone(cb.callback_number)}? They were told they'd be called, and won't be.`, 'Cancel it', { keep: 'Keep it' }))) return
  return act(`cb-${cb.id}`, () => queuesAPI.cancelCallback(cb.queue_id, cb.id), 'Callback cancelled', "Couldn't cancel the callback")
}

// ============ Full screen ============

const page = ref(null)
const fullscreen = ref(false)
const canFullscreen = !!document.fullscreenEnabled
const onFullscreen = () => { fullscreen.value = document.fullscreenElement === page.value }
const toggleFullscreen = () => (fullscreen.value ? document.exitFullscreen() : page.value.requestFullscreen()).catch(() => {})
</script>

<style scoped>
.wallboard:fullscreen { background: var(--bg-app); padding: var(--spacing-xl); overflow-y: auto; font-size: 1.15rem; }

.view-header { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: var(--spacing-md); margin-bottom: var(--spacing-lg); }
.view-header h2 { margin: 0 0 4px; }
.header-actions { display: flex; align-items: center; gap: var(--spacing-sm); }
.queue-picker { min-width: 180px; max-width: 100%; padding: 8px 12px; font: inherit; font-size: var(--text-sm); color: var(--text-primary); background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-sm); }
.queue-picker:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 1px; }
.icon { width: 16px; height: 16px; flex-shrink: 0; }

.notice { display: flex; align-items: center; gap: var(--spacing-sm); padding: var(--spacing-3) var(--spacing-md); margin-bottom: var(--spacing-lg); background: var(--status-warn-bg); color: var(--status-warn); border-radius: var(--radius-md); font-size: var(--text-sm); }

.totals { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: var(--spacing-md); margin-bottom: var(--spacing-lg); }
.total { background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: var(--spacing-md); }
.total.warn { background: var(--status-warn-subtle); border-color: var(--status-warn); }
.total-value { display: block; font-size: var(--text-4xl); font-weight: var(--font-bold); line-height: var(--leading-tight); color: var(--text-primary); font-variant-numeric: tabular-nums; }
.total.warn .total-value { color: var(--status-warn); }
.total-label { font-size: var(--text-sm); color: var(--text-muted); }

.card { background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md); margin-bottom: var(--spacing-lg); overflow: hidden; }
.card-head { display: flex; flex-wrap: wrap; align-items: baseline; gap: var(--spacing-sm); padding: var(--spacing-3) var(--spacing-lg); border-bottom: 1px solid var(--border-color); background: var(--bg-hover); }
.card-head h3 { margin: 0; font-size: var(--text-base); color: var(--text-primary); }
.ext { font-family: var(--font-mono); font-size: var(--text-xs); color: var(--text-muted); }
.spacer { flex: 1; }
.empty { padding: var(--spacing-xl); text-align: center; }

.columns { display: grid; grid-template-columns: minmax(0, 2fr) minmax(0, 3fr); }
.column { padding: var(--spacing-md) var(--spacing-lg); }
.column + .column { border-left: 1px solid var(--border-color); }
.column h4 { margin: 0 0 var(--spacing-sm); font-size: var(--text-sm); color: var(--text-secondary); }
.rows { list-style: none; margin: 0; padding: 0; }
.row { display: flex; align-items: center; gap: var(--spacing-3); min-height: 48px; border-top: 1px solid var(--border-light); }
.row:first-child { border-top: none; }
.who { flex: 1; min-width: 0; display: flex; flex-direction: column; }
.who strong { color: var(--text-primary); font-weight: var(--font-semibold); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sub { display: block; font-size: var(--text-xs); color: var(--text-muted); }
.time { min-width: 5.5em; text-align: right; font-variant-numeric: tabular-nums; color: var(--text-secondary); white-space: nowrap; }
.act { min-width: 78px; text-align: right; }
.btn-small { padding: 4px 10px; font-size: var(--text-xs); }

.state { display: inline-flex; align-items: center; gap: 6px; font-size: var(--text-sm); font-weight: var(--font-medium); white-space: nowrap; }
.dot { width: 8px; height: 8px; border-radius: 50%; background: currentColor; }
.good { color: var(--status-good); }
.warn { color: var(--status-warn); }
.info { color: var(--status-info); }
.bad { color: var(--status-bad); }
.off { color: var(--status-neutral); }
.dim .who strong, .dim td { color: var(--text-muted); }

.table-wrap { overflow-x: auto; }
table { width: 100%; border-collapse: collapse; font-size: var(--text-sm); }
th { text-align: left; padding: var(--spacing-sm) var(--spacing-md); font-size: var(--text-xs); font-weight: var(--font-semibold); color: var(--text-muted); border-bottom: 1px solid var(--border-color); }
td { padding: var(--spacing-3) var(--spacing-md); border-top: 1px solid var(--border-light); vertical-align: middle; }
th:first-child, td:first-child { padding-left: var(--spacing-lg); }
.nowrap { white-space: nowrap; }
.right { text-align: right; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }

@media (max-width: 900px) {
  .columns { grid-template-columns: minmax(0, 1fr); }
  .column + .column { border-left: none; border-top: 1px solid var(--border-color); }
}
@media (max-width: 560px) {
  .column { padding: var(--spacing-md); }
  .column .time { min-width: 0; }
  /* An agent: name and button, then state and time under them. */
  ul.rows .row { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 4px var(--spacing-3); padding: var(--spacing-sm) 0; }
  ul.rows .who { grid-area: 1 / 1; }
  ul.rows .act { grid-area: 1 / 2; }
  ul.rows .state { grid-area: 2 / 1; }
  ul.rows .time { grid-area: 2 / 2; }
}
</style>
