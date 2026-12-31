<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Servers</h2>
      <p class="text-muted text-sm">
        <template v-if="sharing">These servers share the load: each tenant's phones, calls and files are on one of them.</template>
        <template v-else>One server works at a time. A standby has a copy of its database and files, and takes over when you tell it to.</template>
      </p>
    </div>
  </div>

  <p v-if="error" class="sv-error" role="alert">{{ error }}</p>
  <p v-if="loading" class="text-muted">Loading…</p>

  <section v-for="s in servers" :key="s.name" class="sv-panel" :aria-labelledby="`sv-${s.name}`">
    <div class="sv-head">
      <h3 :id="`sv-${s.name}`" class="sv-name">{{ s.name }}</h3>
      <StatusBadge :status="states[s.state].label" :type="states[s.state].type" />
      <button v-if="(s.state === 'stopped' || s.state === 'lost') && !s.tenants" class="btn btn-secondary btn-sm sv-remove" @click="forget(s)">Remove</button>
    </div>
    <p class="text-muted text-sm sv-about">{{ about(s) }}</p>
    <p v-if="s.state !== 'working' && s.state !== 'waiting' && s.address && s.tenants" class="sv-bad sv-about" role="alert">
      {{ s.tenants === 1 ? 'The tenant' : `The ${s.tenants.toLocaleString()} tenants` }} on it can't call until it's back.
    </p>
    <p v-if="s.note" class="sv-bad sv-about" role="alert">{{ s.note }}</p>

    <template v-else-if="s.standby">
      <dl class="sv-facts">
        <div><dt>Database</dt><dd :class="{ 'sv-bad': !s.database?.connected }">{{ database(s.database) }}</dd></div>
        <div class="sv-wide"><dt>Files last copied</dt><dd :class="{ 'sv-bad': s.files_problem }">{{ s.files_at ? when(s.files_at) : 'Not yet' }}</dd></div>
      </dl>
      <p v-if="s.database?.broken" class="sv-bad sv-about">
        It was away too long and can't catch up. Set it up again with <code>./standby.sh allow</code> here and <code>./standby.sh join</code> there.
      </p>
      <p v-if="s.files_problem" class="sv-bad sv-about">Copying files failed: {{ s.files_problem }}</p>
    </template>

    <template v-if="s.state === 'working' && now[s.name]">
      <p v-if="now[s.name].problem" class="sv-bad sv-about" role="alert">{{ now[s.name].problem }}</p>
      <dl v-else class="sv-facts">
        <div><dt>FreeSWITCH</dt><dd :class="{ 'sv-bad': !now[s.name].stats.esl_connected }">{{ now[s.name].stats.esl_connected ? 'Connected' : 'Not connected' }}</dd></div>
        <div><dt>Calls</dt><dd>{{ live(s, now[s.name].fs?.active_calls) }}</dd></div>
        <div><dt>Phones and apps signed in</dt><dd>{{ live(s, now[s.name].stats.registrations) }}</dd></div>
        <div><dt>Tenants</dt><dd>{{ (s.address ? s.tenants : now[s.name].stats.tenants || 0).toLocaleString() }}</dd></div>
        <div v-if="!sharing"><dt>Extensions</dt><dd>{{ (now[s.name].stats.extensions || 0).toLocaleString() }}</dd></div>
      </dl>
      <details v-if="now[s.name].fs?.freeswitch_status || now[s.name].fs?.sofia_status" class="sv-details">
        <summary>What FreeSWITCH says</summary>
        <pre v-if="now[s.name].fs.freeswitch_status">{{ now[s.name].fs.freeswitch_status }}</pre>
        <pre v-if="now[s.name].fs.sofia_status">{{ now[s.name].fs.sofia_status }}</pre>
      </details>
    </template>
  </section>
</template>

<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import { systemAPI } from '@/services/api'
import { askFirst } from '@/composables/useAsk'

const states = {
  working: { label: 'Working', type: 'success' },
  waiting: { label: 'Waiting', type: 'neutral' },
  stopped: { label: 'Stopped', type: 'neutral' },
  lost: { label: 'Not heard from', type: 'error' },
}

const servers = ref([])
const now = ref({}) // by server: its stats and what its FreeSWITCH says, or the problem
const sharing = computed(() => servers.value.filter((s) => s.address).length > 1)
const loading = ref(true)
const error = ref('')
let timer = null
let gone = false

const when = (v) => new Date(v).toLocaleString()
const live = (s, n) => (now.value[s.name].stats.esl_connected ? (n || 0).toLocaleString() : '—')
const database = (c) => {
  if (c?.broken) return 'Has to be copied again'
  if (!c?.connected) return 'Not following'
  return c.behind < 1024 * 1024 ? 'Up to date' : `${(c.behind / 1024 / 1024).toLocaleString(undefined, { maximumFractionDigits: 0 })} MB behind`
}
const about = (s) => ({
  working: `Started ${when(s.started_at)}.${sharing.value && s.leads ? ' It leads: what is done once for all servers, it does.' : ''}`,
  waiting: `Waiting since ${when(s.started_at)}.`,
  stopped: `Stopped ${when(s.stopped_at || s.last_seen)}.`,
  lost: `Last heard from ${when(s.last_seen)}. It didn't stop properly, or can't reach ${s.standby ? 'this server' : 'the database'}.`,
}[s.state])

async function load() {
  clearTimeout(timer)
  try {
    const list = (await systemAPI.listServers()).data || []
    const answers = await Promise.all(list.filter((s) => s.state === 'working').map(async (s) => {
      const of = s.address ? s.name : undefined
      try {
        const [stats, status] = await Promise.all([systemAPI.getStats(of), systemAPI.getStatus(of)])
        return [s.name, { stats: stats.data, fs: status.data?.freeswitch || null }]
      } catch (e) {
        return [s.name, { problem: e.message }]
      }
    }))
    now.value = Object.fromEntries(answers)
    servers.value = list
    error.value = ''
  } catch (e) {
    error.value = "Couldn't load the servers: " + e.message
  } finally {
    loading.value = false
  }
  if (!gone) timer = setTimeout(load, 10000)
}

async function forget(s) {
  if (!(await askFirst(`Remove "${s.name}" from the list? It comes back if it starts again.`, 'Remove'))) return
  try {
    await systemAPI.forgetServer(s.name)
    await load()
  } catch (e) {
    error.value = `Couldn't remove "${s.name}": ` + e.message
  }
}

onMounted(load)
onUnmounted(() => { gone = true; clearTimeout(timer) })
</script>

<style scoped>
.sv-panel {
  background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md, 8px);
  padding: 16px 20px; margin-bottom: 16px;
}
.sv-head { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.sv-name { margin: 0; font-size: 15px; overflow-wrap: anywhere; }
.sv-remove { margin-left: auto; }
.sv-about { margin: 6px 0 0; }
.sv-error, .sv-bad { color: var(--color-danger, #b42318); }
.sv-facts { display: grid; grid-template-columns: repeat(auto-fill, minmax(140px, 1fr)); gap: 12px 20px; margin: 16px 0 0; }
.sv-wide { grid-column: span 2; }
.sv-facts dt { font-size: 12px; color: var(--text-muted); }
.sv-facts dd { margin: 2px 0 0; font-weight: 600; }
.sv-details { margin-top: 16px; font-size: 13px; }
.sv-details summary { cursor: pointer; }
.sv-details pre {
  margin: 8px 0 0; padding: 10px; max-height: 260px; overflow: auto; font-size: 12px;
  background: var(--bg-app); border-radius: var(--radius-sm);
}
</style>
