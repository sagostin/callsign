<template>
  <section v-if="queues.length || error" class="cq" aria-labelledby="qr-title">
    <div class="cq-head">
      <div>
        <h3 id="qr-title">Queues</h3>
        <p class="cq-desc">
          What became of callers who joined a queue. Days and hours are in {{ zone.replace(/_/g, ' ') }} time.
          Callers rung back at their request count only towards the agent they spoke to.
        </p>
      </div>
      <div class="cq-controls">
        <label class="cq-field">
          <span>Queue</span>
          <select v-model="queue" class="input-field">
            <option value="">All</option>
            <option v-for="q in queues" :key="q.id" :value="q.id">{{ q.name }}{{ q.deleted ? ' (deleted)' : '' }}</option>
          </select>
        </label>
        <label class="cq-field">
          <span>Group by</span>
          <select v-model="by" class="input-field">
            <option value="queue">Queue</option>
            <option value="day">Day</option>
            <option value="hour">Hour of the day</option>
          </select>
        </label>
        <label class="cq-field">
          <span>Answer within</span>
          <select v-model.number="within" class="input-field">
            <option v-for="n in [10, 20, 30, 45, 60, 120, 300]" :key="n" :value="n">{{ time(n) }}</option>
          </select>
        </label>
        <button class="btn-secondary" type="button" @click="exportCsv(by)">Export CSV</button>
      </div>
    </div>

    <p v-if="error" class="cq-error" role="alert">{{ error }}</p>
    <p v-else-if="!sum.calls && !agents.length && !callbacks.asked" class="cq-empty">No queue calls in this period.</p>

    <template v-else>
      <div class="cq-kpis">
        <div class="cq-kpi">
          <span class="cq-kpi-label">Answered</span>
          <span class="cq-kpi-value">{{ sum.answered_pct }}%</span>
          <span class="cq-kpi-sub">{{ sum.answered.toLocaleString() }} of {{ count(sum.calls, 'call') }}</span>
        </div>
        <div class="cq-kpi">
          <span class="cq-kpi-label">Answered within {{ time(within) }}</span>
          <span class="cq-kpi-value">{{ sum.within_pct }}%</span>
          <span class="cq-kpi-sub">of all calls</span>
        </div>
        <div class="cq-kpi">
          <span class="cq-kpi-label">Hung up waiting</span>
          <span class="cq-kpi-value">{{ sum.abandoned_pct }}%</span>
          <span class="cq-kpi-sub">{{ sum.abandoned ? `${count(sum.abandoned, 'call')}, after ${time(sum.avg_abandoned_wait_sec)} on average` : 'none' }}</span>
        </div>
        <div class="cq-kpi">
          <span class="cq-kpi-label">Average wait</span>
          <span class="cq-kpi-value">{{ sum.answered ? time(sum.avg_wait_sec) : '—' }}</span>
          <span class="cq-kpi-sub">for an answer; longest wait {{ time(sum.max_wait_sec) }}</span>
        </div>
      </div>
      <p v-if="callbacks.asked" class="cq-desc qr-note">
        {{ count(callbacks.asked, 'caller') }} asked to be rung back instead of waiting; {{ callbacks.spoken }} of them spoke to an agent.
      </p>

      <div v-if="rows.length" class="cq-table-wrap">
        <table v-stack class="cq-table">
          <thead>
            <tr>
              <th>{{ groupLabel }}</th>
              <th class="num">Calls</th>
              <th class="num">Answered</th>
              <th class="num">Within {{ time(within) }}</th>
              <th class="num">Hung up</th>
              <th class="num" title="Waited too long, no agents were signed in, or pressed a key to leave">Sent on</th>
              <th class="num">Avg wait</th>
              <th class="num">Longest</th>
              <th v-if="by === 'queue' && surveys.answered" class="num">Survey</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="r.key">
              <td>{{ by === 'hour' ? hour(r.key) : r.name }}</td>
              <td class="num">{{ r.calls }}</td>
              <td class="num">{{ r.answered }}</td>
              <td class="num">{{ r.within_pct }}%</td>
              <td class="num">{{ r.abandoned }}</td>
              <td class="num">{{ r.sent_on }}</td>
              <td class="num">{{ r.answered ? time(r.avg_wait_sec) : '—' }}</td>
              <td class="num">{{ time(r.max_wait_sec) }}</td>
              <td v-if="by === 'queue' && surveys.answered" class="num">{{ score(r) }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <template v-if="agents.length">
        <div class="qr-subhead">
          <h4 class="cq-sub">Agents</h4>
          <button class="btn-secondary" type="button" @click="exportCsv('agent')">Export agents</button>
        </div>
        <div class="cq-table-wrap">
          <table v-stack class="cq-table">
            <thead>
              <tr>
                <th>Agent</th>
                <th class="num">Calls answered</th>
                <th class="num">Of those, callbacks</th>
                <th class="num">Avg talk</th>
                <th class="num">Total talk</th>
                <th v-if="surveys.answered" class="num">Survey</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="a in agents" :key="a.agent">
                <td>{{ a.name || 'Unknown' }}</td>
                <td class="num">{{ a.calls }}</td>
                <td class="num">{{ a.callbacks }}</td>
                <td class="num">{{ time(a.avg_talk_sec) }}</td>
                <td class="num">{{ time(a.total_talk_sec) }}</td>
                <td v-if="surveys.answered" class="num">{{ score(a) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>

      <template v-if="surveys.asked">
        <h4 class="cq-sub">Survey</h4>
        <p class="cq-desc qr-note">{{ surveys.answered }} of {{ count(surveys.asked, 'caller') }} asked gave an answer. Scores are out of 5.</p>
        <div v-if="surveys.questions.length" class="cq-table-wrap">
          <table v-stack class="cq-table">
            <thead><tr><th>Question</th><th class="num">Answers</th><th class="num">Average</th></tr></thead>
            <tbody>
              <tr v-for="q in surveys.questions" :key="q.name">
                <td>{{ q.name }}</td><td class="num">{{ q.answers }}</td><td class="num">{{ q.average.toFixed(1) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>

      <template v-if="gaveUp.length">
        <h4 class="cq-sub">Last callers who hung up waiting</h4>
        <div class="cq-table-wrap">
          <table v-stack class="cq-table">
            <thead>
              <tr><th>When</th><th>Caller</th><th>Queue</th><th class="num">Waited</th></tr>
            </thead>
            <tbody>
              <tr v-for="v in gaveUp" :key="v.id">
                <td class="qr-when">{{ when(v.joined_at) }}</td>
                <td>{{ caller(v) }}</td>
                <td>{{ queueName(v.queue_id) }}</td>
                <td class="num">{{ time(v.wait_sec) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </template>
  </section>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import { reportsAPI } from '@/services/api'

const props = defineProps({ start: { type: String, default: '' }, end: { type: String, default: '' } })

const by = ref('queue')
const queue = ref('')
const within = ref(20)
const error = ref('')
const zone = ref('')
const sum = ref({})
const rows = ref([])
const agents = ref([])
const queues = ref([])
const callbacks = ref({ asked: 0, spoken: 0 })
const surveys = ref({ asked: 0, answered: 0, questions: [] })
const gaveUp = ref([])

const groupLabel = computed(() => ({ queue: 'Queue', day: 'Date', hour: 'Hour' })[by.value])

const params = () => ({ start: props.start, end: props.end, within: within.value, ...(queue.value ? { queue: queue.value } : {}) })

let asked = 0
async function load() {
  if (!props.start || !props.end) return
  const mine = ++asked
  try {
    const { data } = await reportsAPI.queues({ ...params(), by: by.value })
    if (mine !== asked) return // the filters changed meanwhile
    error.value = ''
    zone.value = data.time_zone
    sum.value = data.summary
    rows.value = data.rows
    agents.value = data.agents
    callbacks.value = data.callbacks
    surveys.value = data.surveys
    gaveUp.value = data.abandoned
    queues.value = data.queues
    // A deleted queue drops out of the list outside the days it had calls.
    if (queue.value && !data.queues.some((q) => q.id === queue.value)) queue.value = ''
  } catch (e) {
    if (mine === asked) error.value = e.message || "Couldn't load the queue report"
  }
}
watch(() => [props.start, props.end, by.value, queue.value, within.value], load, { immediate: true })

const count = (n, word) => `${n.toLocaleString()} ${word}${n === 1 ? '' : 's'}`
function time(sec) {
  const s = Math.round(sec || 0)
  if (s < 60) return `${s} s`
  if (s < 3600) return s % 60 ? `${Math.floor(s / 60)} min ${s % 60} s` : `${s / 60} min`
  const m = Math.round(s / 60)
  return `${Math.floor(m / 60)} h ${m % 60} min`
}
const score = (r) => (r.survey_answers ? r.survey.toFixed(1) : '—')
const hour = (h) => `${h}:00–${h}:59`
const when = (at) => new Date(at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short', timeZone: zone.value })
const caller = (v) => (v.caller_name && v.caller_name !== v.caller_number ? `${v.caller_name} (${v.caller_number})` : v.caller_number) || 'Unknown'
const queueName = (id) => queues.value.find((q) => q.id === id)?.name || '—'

async function exportCsv(what) {
  try {
    const res = await reportsAPI.export({ type: 'queues', ...params(), by: what })
    const url = URL.createObjectURL(new Blob([res.data], { type: 'text/csv' }))
    const a = document.createElement('a')
    a.href = url
    a.download = `queues-by-${what}-${props.start}-to-${props.end}.csv`
    a.click()
    URL.revokeObjectURL(url)
  } catch (e) {
    error.value = e.message || "Couldn't export"
  }
}
</script>

<style scoped src="./report.css"></style>
<style scoped>
.qr-when { white-space: nowrap; }
.qr-note { margin-bottom: 16px; }
.qr-subhead { display: flex; justify-content: space-between; align-items: flex-end; margin: 20px 0 8px; }
.qr-subhead .cq-sub { margin: 0; }
</style>
