<template>
  <div>
    <div class="view-header">
      <div class="header-content">
        <router-link to="/admin/conferences" class="text-sm">Back to Conferences</router-link>
        <h2>{{ room?.name || 'Conference' }}</h2>
        <p v-if="room" class="text-muted text-sm">
          Ext. {{ room.extension }}<template v-if="info">, running for {{ clock(info.run_time_seconds + age()) }}</template>
        </p>
      </div>
      <div v-if="info" class="header-actions">
        <button v-if="canRecord" class="btn btn-secondary" :disabled="!!busy" @click="toggleRecording">
          <CircleIcon class="icon" :class="{ bad: info.recording }" /> {{ info.recording ? 'Stop recording' : 'Record' }}
        </button>
        <button class="btn btn-secondary" :disabled="!!busy" @click="toggleLock">
          <component :is="info.locked ? UnlockIcon : LockIcon" class="icon" /> {{ info.locked ? 'Unlock' : 'Lock' }}
        </button>
        <button class="btn btn-secondary" :disabled="!!busy" title="Moderators aren't muted" @click="act('all', () => conferencesAPI.muteAll(info.name), 'Everyone but moderators is muted')">
          <MicOffIcon class="icon" /> Mute all
        </button>
        <button class="btn btn-secondary" :disabled="!!busy" @click="act('all', () => conferencesAPI.unmuteAll(info.name), 'Everyone can talk')">
          <MicIcon class="icon" /> Unmute all
        </button>
      </div>
    </div>

    <div v-if="failed" class="notice" role="status">
      <AlertIcon class="icon" /> {{ loaded ? `Not updating: ${failed}. What you see may be out of date.` : `Couldn't load the conference: ${failed}` }}
    </div>
    <p v-if="info?.waiting_for_moderator" class="notice" role="status">
      <AlertIcon class="icon" /> Waiting for a moderator. Everyone hears hold music until one joins.
    </p>
    <p v-if="info?.locked" class="notice" role="status"><LockIcon class="icon" /> The room is locked. Nobody else can join.</p>

    <section v-if="loaded" class="card" aria-label="People in the room">
      <p v-if="!info" class="empty text-muted">Nobody is in this room right now. People show up here when they join.</p>
      <div v-else class="table-wrap">
        <table>
          <thead><tr><th>Person</th><th>Status</th><th>In the room</th><th><span class="sr-only">Actions</span></th></tr></thead>
          <tbody>
            <tr v-for="m in members" :key="m.id">
              <td>
                <strong>{{ title(m) }}</strong>
                <span class="sub">{{ [m.moderator && 'Moderator', title(m) !== number(m) && number(m)].filter(Boolean).join(', ') }}</span>
              </td>
              <td><span class="state" :class="m.muted ? 'bad' : m.talking ? 'good' : 'off'"><span class="dot"></span>{{ m.muted ? 'Muted' : m.talking ? 'Talking' : 'Listening' }}</span></td>
              <td class="num">{{ clock(m.seconds + age()) }}</td>
              <td class="right">
                <button class="btn btn-secondary btn-small" :disabled="!!busy" :aria-label="`${m.muted ? 'Unmute' : 'Mute'} ${title(m)}`" @click="toggleMute(m)">{{ m.muted ? 'Unmute' : 'Mute' }}</button>
                <button class="btn btn-secondary btn-small" :disabled="!!busy" :aria-label="`Remove ${title(m)}`" @click="remove(m)">Remove</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, inject } from 'vue'
import { useRoute } from 'vue-router'
import {
  Mic as MicIcon, MicOff as MicOffIcon, Lock as LockIcon, LockOpen as UnlockIcon, Circle as CircleIcon, TriangleAlert as AlertIcon
} from 'lucide-vue-next'
import { conferencesAPI } from '../../services/api'
import { isModuleEnabled } from '@/services/modules'
import { usePolling, clock, callerNumber as number } from '@/composables/useLiveConferences'

const toast = inject('toast')
const route = useRoute()

const room = ref(null)
const info = ref(null) // what's going on in it, null while empty
const busy = ref('')

const { refresh, loaded, failed, age } = usePolling(async () => {
  const conf = room.value || (await conferencesAPI.get(route.params.id)).data
  const { data } = await conferencesAPI.listLive()
  return () => {
    room.value = conf
    info.value = (data || []).find(l => l.conference_id === conf.id) || null
  }
}, 2000)

const members = computed(() => [...(info.value?.members || [])].sort((a, b) => b.moderator - a.moderator || a.id - b.id))
const canRecord = computed(() => isModuleEnabled('recording') || info.value?.recording)

const title = (m) => m.caller_id_name && m.caller_id_name !== m.caller_id_number ? m.caller_id_name : number(m)

const act = async (key, request, done) => {
  busy.value = key
  try {
    await request()
    toast?.success(done)
  } catch (err) {
    toast?.error(err.message, "That didn't work")
  }
  await refresh()
  busy.value = ''
}

const toggleMute = (m) => act(m.id,
  () => m.muted ? conferencesAPI.unmuteMember(info.value.name, m.id) : conferencesAPI.muteMember(info.value.name, m.id),
  `${title(m)} is ${m.muted ? 'unmuted' : 'muted'}`)

const remove = async (m) => {
  const room = info.value.name
  if (!(await askFirst(`Remove ${title(m)} from the conference? Their call ends.`, 'Remove'))) return
  return act(m.id, () => conferencesAPI.kickMember(room, m.id), `${title(m)} was removed`)
}

const toggleLock = () => act('lock',
  () => info.value.locked ? conferencesAPI.unlockConference(info.value.name) : conferencesAPI.lockConference(info.value.name),
  info.value.locked ? 'The room is open again' : 'The room is locked')

const toggleRecording = () => act('record',
  () => info.value.recording ? conferencesAPI.stopRecording(info.value.name) : conferencesAPI.startRecording(info.value.name),
  info.value.recording ? 'Recording stopped' : 'Recording started')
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
.notice { margin-top: 0; }
</style>
