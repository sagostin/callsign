<template>
  <div>
    <div class="view-header">
      <div class="header-content">
        <h2>Conferences</h2>
        <p class="text-muted text-sm">Rooms people dial into, who is in them now, and past conferences.</p>
      </div>
      <router-link to="/admin/conferences/new" class="btn btn-primary"><PlusIcon class="icon" /> New Conference</router-link>
    </div>

    <div v-if="failed" class="notice" role="status">
      <AlertIcon class="icon" /> Can't tell who is in a room right now: {{ failed }}
    </div>

    <div class="tabs" role="tablist">
      <button class="tab" role="tab" :aria-selected="tab === 'rooms'" :class="{ active: tab === 'rooms' }" @click="tab = 'rooms'">Rooms</button>
      <button class="tab" role="tab" :aria-selected="tab === 'history'" :class="{ active: tab === 'history' }" @click="showHistory">History</button>
    </div>

    <section v-if="tab === 'rooms'" class="card" aria-label="Rooms">
      <p v-if="loading" class="empty text-muted">Loading…</p>
      <div v-else-if="!rooms.length" class="empty">
        <p>There are no conference rooms yet.</p>
        <router-link to="/admin/conferences/new" class="btn btn-primary">Add a room</router-link>
      </div>
      <div v-else class="table-wrap">
        <table>
          <thead><tr><th>Room</th><th>Extension</th><th>Now</th><th><span class="sr-only">Actions</span></th></tr></thead>
          <tbody>
            <tr v-for="r in rooms" :key="r.id">
              <td>
                <strong>{{ r.name }}</strong>
                <span class="sub">{{ settings(r) }}</span>
                <span v-if="r.dial_in?.length" class="sub">{{ r.dial_in.map(formatPhoneNumber).join(', ') }}</span>
              </td>
              <td class="mono">{{ r.extension }}</td>
              <td>
                <span class="state" :class="now(r).tone"><span class="dot"></span>{{ now(r).text }}</span>
                <span v-if="now(r).detail" class="sub">{{ now(r).detail }}</span>
              </td>
              <td class="right">
                <router-link v-if="live[r.id]" :to="`/admin/conferences/${r.id}/live`" class="btn btn-primary btn-small for-viewers">Manage live</router-link>
                <router-link :to="`/admin/conferences/${r.id}`" class="btn btn-secondary btn-small" :aria-label="`Edit ${r.name}`">Edit</router-link>
                <button class="btn btn-secondary btn-small" :aria-label="`Delete ${r.name}`" @click="remove(r)">Delete</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <section v-else class="card" aria-label="History">
      <p v-if="historyState" class="empty text-muted">{{ historyState }}</p>
      <div v-else class="table-wrap">
        <table>
          <thead><tr><th>Started</th><th>Room</th><th>Length</th><th>Most at once</th><th>Recorded</th><th><span class="sr-only">Actions</span></th></tr></thead>
          <tbody>
            <template v-for="s in history" :key="s.id">
              <tr>
                <td class="num">{{ when(s.start_time) }}</td>
                <td><strong>{{ s.title || 'Deleted room' }}</strong><span class="sub mono">{{ s.extension }}</span></td>
                <td class="num">{{ clock(s.seconds) }}<span v-if="!s.end_time" class="sub">Still going</span></td>
                <td class="num">{{ s.max_members }}</td>
                <td>{{ s.recording ? 'Yes' : 'No' }}</td>
                <td class="right">
                  <button class="btn btn-secondary btn-small" :aria-expanded="opened === s.id" @click="openSession(s)">
                    {{ opened === s.id ? 'Hide people' : 'People' }}
                  </button>
                </td>
              </tr>
              <tr v-if="opened === s.id" class="people">
                <td colspan="6">
                  <p v-if="!people" class="text-muted">Loading…</p>
                  <ul v-else>
                    <li v-for="p in people" :key="p.id">
                      <strong>{{ caller(p) }}</strong>
                      <span v-if="p.moderator" class="good">Moderator</span>
                      <span class="text-muted num">{{ time(p.join_time) }} to {{ p.leave_time ? time(p.leave_time) : 'now' }}</span>
                    </li>
                  </ul>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, inject, onMounted } from 'vue'
import { Plus as PlusIcon, TriangleAlert as AlertIcon } from 'lucide-vue-next'
import { conferencesAPI } from '@/services/api'
import { usedByText } from '@/services/destinations'
import { formatPhoneNumber } from '@/utils/formatters'
import { usePolling, clock, callerNumber } from '@/composables/useLiveConferences'

const toast = inject('toast')
const tab = ref('rooms')

// ============ Rooms ============

const rooms = ref([])
const loading = ref(true)
const loadRooms = async () => {
  try {
    rooms.value = (await conferencesAPI.list()).data || []
  } catch (err) {
    toast?.error(err.message, "Couldn't load the conferences")
  } finally {
    loading.value = false
  }
}
onMounted(loadRooms)

const live = ref({}) // by room id
const { loaded, failed, age } = usePolling(async () => {
  const { data } = await conferencesAPI.listLive()
  return () => { live.value = Object.fromEntries((data || []).map(l => [l.conference_id, l])) }
}, 5000)

const now = (r) => {
  const l = live.value[r.id]
  if (!loaded.value || failed.value) return { text: 'Not known', tone: 'off' }
  if (!l) return r.enabled ? { text: 'Empty', tone: 'off' } : { text: 'Turned off', tone: 'off' }
  const people = l.member_count === 1 ? '1 person' : `${l.member_count} people`
  const detail = [clock(l.run_time_seconds + age()), l.recording && 'recording', l.locked && 'locked'].filter(Boolean).join(', ')
  return l.waiting_for_moderator
    ? { text: `${people} waiting for a moderator`, tone: 'warn', detail }
    : { text: people, tone: 'good', detail }
}

const settings = (r) => [
  r.has_pin ? 'PIN' : 'No PIN',
  r.max_members && `up to ${r.max_members} people`,
  r.wait_for_moderator && 'waits for a moderator',
  r.mute_on_join && 'joins muted',
  r.record_conference && 'recorded',
].filter(Boolean).join(', ')

const remove = async (r) => {
  const usage = await usedByText('conference', r.extension || r.id)
  if (!(await askFirst(`Delete conference "${r.name}"?${usage ? `\n\n${usage}` : ''}`, 'Delete'))) return
  try {
    await conferencesAPI.delete(r.id)
    toast?.success(`Conference "${r.name}" deleted`)
    await loadRooms()
  } catch (err) {
    toast?.error(err.message, "Couldn't delete the conference")
  }
}

// ============ History ============

const history = ref([])
const historyState = ref('Loading…')
const opened = ref(null)
const people = ref(null)

const showHistory = async () => {
  tab.value = 'history'
  opened.value = null
  try {
    history.value = (await conferencesAPI.getSessions('all')).data || []
    historyState.value = history.value.length ? '' : 'No conferences yet. They show up here once someone has joined a room.'
  } catch (err) {
    historyState.value = `Couldn't load the history: ${err.message}`
  }
}

const openSession = async (s) => {
  if (opened.value === s.id) { opened.value = null; return }
  opened.value = s.id
  people.value = null
  try {
    const { data } = await conferencesAPI.getSessionParticipants(s.id)
    if (opened.value === s.id) people.value = data || []
  } catch (err) {
    opened.value = null
    toast?.error(err.message, "Couldn't load who was in it")
  }
}

const caller = (p) => {
  const number = callerNumber(p)
  return p.caller_id_name && p.caller_id_name !== p.caller_id_number ? `${p.caller_id_name} (${number})` : number
}
const time = (at) => new Date(at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
const when = (at) => `${new Date(at).toLocaleDateString([], { month: 'short', day: 'numeric' })}, ${time(at)}`
</script>

<style scoped>
.view-header { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: var(--spacing-md); margin-bottom: var(--spacing-lg); }
.view-header h2 { margin: 0 0 4px; }
.header-actions { display: flex; flex-wrap: wrap; gap: var(--spacing-sm); }
.icon { width: 16px; height: 16px; flex-shrink: 0; }
.notice { display: flex; align-items: center; gap: var(--spacing-sm); padding: var(--spacing-3) var(--spacing-md); margin-bottom: var(--spacing-lg); background: var(--status-warn-bg); color: var(--status-warn); border-radius: var(--radius-md); font-size: var(--text-sm); }
.card { background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow: hidden; }
.empty { padding: var(--spacing-xl); text-align: center; }
.table-wrap { overflow-x: auto; }
table { width: 100%; border-collapse: collapse; font-size: var(--text-sm); }
th { text-align: left; padding: var(--spacing-sm) var(--spacing-md); font-size: var(--text-xs); font-weight: var(--font-semibold); color: var(--text-muted); border-bottom: 1px solid var(--border-color); background: var(--bg-hover); }
td { padding: var(--spacing-3) var(--spacing-md); border-top: 1px solid var(--border-light); vertical-align: middle; }
td strong { color: var(--text-primary); font-weight: var(--font-semibold); }
.sub { display: block; font-size: var(--text-xs); color: var(--text-muted); }
.mono { font-family: var(--font-mono); }
.num { font-variant-numeric: tabular-nums; white-space: nowrap; }
.right { text-align: right; white-space: nowrap; }
.btn-small { padding: 4px 10px; font-size: var(--text-xs); }
.btn + .btn { margin-left: 6px; }
.header-actions .btn + .btn { margin-left: 0; }
.state { display: inline-flex; align-items: center; gap: 6px; font-weight: var(--font-medium); white-space: nowrap; }
.dot { width: 8px; height: 8px; border-radius: 50%; background: currentColor; }
.good { color: var(--status-good); }
.warn { color: var(--status-warn); }
.bad { color: var(--status-bad); }
.off { color: var(--status-neutral); }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
.state { white-space: normal; }
.dot { flex-shrink: 0; }
.tabs { display: flex; gap: 2px; margin-bottom: var(--spacing-md); border-bottom: 1px solid var(--border-color); }
.tab { padding: 10px 16px; background: none; border: none; border-bottom: 2px solid transparent; margin-bottom: -1px; cursor: pointer; font: inherit; font-size: var(--text-sm); font-weight: var(--font-medium); color: var(--text-muted); }
.tab.active { color: var(--primary-color); border-bottom-color: var(--primary-color); }
.people td { background: var(--bg-hover); border-top: none; }
.people ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; }
.people li { display: flex; flex-wrap: wrap; gap: var(--spacing-3); }
</style>
