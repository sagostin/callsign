<template>
  <section class="alerts">
    <h3>Emergency call alerts</h3>
    <p class="hint">When someone dials an emergency number, these people are told right away who called, from where, and the number to call back. The call itself is never held up.</p>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <form v-else-if="form" @submit.prevent="save">
      <div class="form-group">
        <label for="ea-emails">Email</label>
        <textarea id="ea-emails" v-model="form.emails" class="input-field" rows="3" placeholder="frontdesk@example.com" spellcheck="false" />
        <span class="hint">One address a line.</span>
      </div>
      <div class="form-group">
        <label for="ea-phones">Text message</label>
        <textarea id="ea-phones" v-model="form.phones" class="input-field" rows="2" :placeholder="locale.example" inputmode="tel" :disabled="!numbers.length && !form.phones" />
        <span class="hint">{{ numbers.length || form.phones ? 'One mobile number a line.' : 'You need a number with texting turned on to send texts.' }}</span>
      </div>
      <div v-if="form.phones.trim()" class="form-group">
        <label for="ea-from">Send texts from</label>
        <select id="ea-from" v-model="form.text_from" class="input-field">
          <option value="">Choose a number</option>
          <option v-for="n in numbers" :key="n.id" :value="n.destination_number">{{ n.destination_number }}</option>
        </select>
      </div>
      <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
      <div class="actions">
        <button type="submit" class="btn-primary" :disabled="saving || !dirty">{{ saving ? 'Saving…' : 'Save alerts' }}</button>
        <button type="button" class="btn-secondary" :disabled="testing || dirty || nobody" @click="test">{{ testing ? 'Sending…' : 'Send a test' }}</button>
      </div>
      <ul v-if="results.length" class="results" aria-live="polite">
        <li v-for="d in results" :key="d.kind + d.to" :class="d.status">{{ d.to }}: {{ outcome(d) }}</li>
      </ul>
    </form>

    <template v-if="calls.length">
      <h4>Emergency calls</h4>
      <ul class="calls">
        <li v-for="c in calls" :key="c.id">
          <div class="top">
            <strong>{{ c.caller_name ? `${c.caller_name} (${c.extension})` : c.extension || 'Unknown caller' }} dialled {{ c.number }}</strong>
            <span class="hint">{{ new Date(c.started_at).toLocaleString() }}{{ c.number === '933' ? ' · address check' : '' }}</span>
          </div>
          <span>{{ [c.location_name, c.address].filter(Boolean).join(', ') || 'No location set up' }}</span>
          <ul v-if="c.deliveries?.length" class="results">
            <li v-for="d in c.deliveries" :key="d.kind + d.to" :class="d.status">{{ d.to }}: {{ outcome(d) }}</li>
          </ul>
          <span v-else class="hint">Nobody was on the list to be told.</span>
        </li>
      </ul>
    </template>
  </section>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { emergencyAPI, messagingNumbersAPI } from '../../services/api'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const toast = inject('toast')
const form = ref(null)
const saved = ref('')
const numbers = ref([])
const calls = ref([])
const results = ref([])
const loadError = ref('')
const formError = ref('')
const saving = ref(false)
const testing = ref(false)

const lines = (s) => s.split(/[\n,;]+/).map((v) => v.trim()).filter(Boolean)
const dirty = computed(() => JSON.stringify(form.value) !== saved.value)
const nobody = computed(() => !lines(form.value.emails).length && !lines(form.value.phones).length)
const outcome = (d) => ({ sent: 'emailed', queued: 'text sent to the carrier queue', sending: 'sending' })[d.status] || `failed${d.error ? `, ${d.error}` : ''}`

const show = (a) => {
  form.value = { emails: (a.emails || []).join('\n'), phones: (a.phones || []).join('\n'), text_from: a.text_from || '' }
  saved.value = JSON.stringify(form.value)
}

const load = async () => {
  try {
    show((await emergencyAPI.getAlerts()).data)
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The alerts couldn't be loaded."
  }
  emergencyAPI.calls().then((r) => { calls.value = r.data || [] }).catch(() => {})
  messagingNumbersAPI.list().then((r) => { numbers.value = r.data || [] }).catch(() => {})
}
onMounted(load)

const save = async () => {
  saving.value = true
  formError.value = ''
  results.value = []
  try {
    show((await emergencyAPI.updateAlerts({ emails: lines(form.value.emails), phones: lines(form.value.phones), text_from: form.value.text_from })).data)
    toast?.success('Emergency alerts saved')
  } catch (e) {
    formError.value = e.message || "The alerts couldn't be saved."
  } finally {
    saving.value = false
  }
}

const test = async () => {
  testing.value = true
  formError.value = ''
  try {
    results.value = (await emergencyAPI.testAlerts()).data || []
  } catch (e) {
    formError.value = e.message || "The test couldn't be sent."
  } finally {
    testing.value = false
  }
}
</script>

<style scoped>
.alerts { margin-top: 32px; padding-top: 24px; border-top: 1px solid var(--border-color); }
h3 { margin: 0 0 4px; font-size: 16px; font-weight: 600; }
h4 { margin: 28px 0 8px; font-size: 14px; font-weight: 600; }
.hint { display: block; margin: 4px 0 0; font-size: 12px; line-height: 1.5; color: var(--text-muted); max-width: 65ch; }
form { max-width: 480px; margin-top: 16px; }
.form-group { margin-bottom: 16px; }
.form-group label { display: block; font-size: 12px; font-weight: 600; margin-bottom: 6px; }
.input-field { width: 100%; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font: inherit; font-size: 13px; box-sizing: border-box; }
.input-field:focus { border-color: var(--primary-color); outline: none; }
.actions { display: flex; gap: 10px; }
.btn-primary, .btn-secondary { padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-primary:disabled, .btn-secondary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.form-error, .results .failed { color: #b91c1c; }
.form-error { font-size: 13px; }
.results { list-style: none; margin: 8px 0 0; padding: 0; font-size: 12px; color: var(--text-muted); }
.calls { list-style: none; margin: 0; padding: 0; border: 1px solid var(--border-color); border-radius: 8px; background: white; font-size: 13px; }
.calls > li { padding: 14px 16px; border-top: 1px solid var(--border-color); }
.calls > li:first-child { border-top: none; }
.top { display: flex; justify-content: space-between; flex-wrap: wrap; gap: 4px 16px; margin-bottom: 2px; }
.top .hint { margin: 0; }
</style>
