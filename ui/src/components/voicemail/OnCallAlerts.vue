<template>
  <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button type="button" class="btn-link" @click="load">Try again</button></p>
  <p v-else-if="alerts && !alerts.length" class="hint empty">No alerts yet. To set one up, open a mailbox's on-call list with the bell button on the Voicemail Boxes tab.</p>
  <ul v-else-if="alerts" class="alerts">
    <li v-for="a in alerts" :key="a.id">
      <div class="top">
        <strong>{{ a.from_name && a.from_name !== a.from ? `${a.from_name} (${a.from})` : a.from || 'Unknown caller' }}</strong>
        <span class="state" :class="a.status">{{ state(a) }}</span>
      </div>
      <div class="hint">{{ a.mailbox_name }} · {{ new Date(a.recorded_at).toLocaleString() }} · {{ a.duration }} seconds</div>
      <ol v-if="a.steps?.length" class="steps">
        <li v-for="(s, i) in a.steps" :key="i"><time>{{ time(s.at) }}</time> {{ s.name }} ({{ s.number }}): {{ s.result }}</li>
      </ol>
      <button v-if="open.includes(a.status)" type="button" class="btn-link" :disabled="stopping === a.id" @click="stop(a)">Stop telling people</button>
    </li>
  </ul>
</template>

<script setup>
import { ref, inject, onMounted, onUnmounted } from 'vue'
import { voicemailAPI } from '../../services/api'

const toast = inject('toast')
const alerts = ref(null)
const loadError = ref('')
const stopping = ref(0)
const open = ['waiting', 'calling', 'talking']

const time = (t) => new Date(t).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
const state = (a) => ({
  waiting: a.next_at && new Date(a.next_at) > Date.now() ? `Next at ${time(a.next_at)}` : 'Next person shortly',
  calling: 'Telling someone now', talking: 'Someone is on the call', taken: `Taken by ${a.taken_by}`, listened: 'Message was opened',
  missed: 'Nobody took it', cancelled: 'Stopped',
})[a.status] || a.status

const load = async () => {
  try {
    alerts.value = (await voicemailAPI.listOnCallAlerts()).data || []
    loadError.value = ''
  } catch (e) {
    if (!alerts.value) loadError.value = e.message || "The alerts couldn't be loaded."
  }
}
const stop = async (a) => {
  stopping.value = a.id
  try {
    await voicemailAPI.stopOnCallAlert(a.id)
  } catch (e) {
    toast?.error(e.message, "Couldn't stop the alert")
  }
  stopping.value = 0
  load()
}
let timer
onMounted(() => { load(); timer = setInterval(load, 10000) })
onUnmounted(() => clearInterval(timer))
</script>

<style scoped>
.alerts, .steps { list-style: none; margin: 0; padding: 0; }
.alerts > li { padding: 14px 0; border-top: 1px solid var(--border-color); font-size: 13px; }
.alerts > li:first-child { border-top: none; padding-top: 0; }
.top { display: flex; justify-content: space-between; flex-wrap: wrap; gap: 4px 16px; }
.state { font-weight: 600; color: var(--text-muted); }
.state.taken, .state.listened { color: #15803d; }
.state.missed { color: #b91c1c; }
.state.waiting, .state.calling, .state.talking { color: #b45309; }
.hint { margin: 2px 0 0; font-size: 12px; line-height: 1.5; color: var(--text-muted); }
.empty { font-size: 13px; }
.steps { margin-top: 8px; line-height: 1.7; }
.steps time { display: inline-block; min-width: 68px; color: var(--text-muted); }
.btn-link { margin-top: 6px; padding: 0; background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 600; cursor: pointer; }
.form-error { font-size: 13px; color: #b91c1c; }
</style>
