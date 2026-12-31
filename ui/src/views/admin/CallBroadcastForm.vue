<template>
  <div class="form-container">
    <div class="form-header">
      <h2>{{ isNew ? 'New Broadcast' : 'Edit Broadcast' }}</h2>
      <button class="btn-secondary" @click="router.back()">Cancel</button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }}</p>
    <form v-else class="form-card" @submit.prevent="save">
      <div class="form-group">
        <label for="bf-name">Name</label>
        <input id="bf-name" v-model="form.name" class="input-field" placeholder="Closed on Monday">
      </div>

      <fieldset class="form-group">
        <legend>Message</legend>
        <div class="choices">
          <label><input v-model="kind" type="radio" value="say"> Speak text</label>
          <label><input v-model="kind" type="radio" value="play"> Play a recording or phrase</label>
        </div>
        <textarea v-if="kind === 'say'" v-model="form.say" class="input-field" rows="3" maxlength="500" aria-label="Text to speak"
          placeholder="This is Harbour Dental. We are closed on Monday."></textarea>
        <ListenButton v-if="kind === 'say' && form.say.trim()" :text="form.say" />
        <AudioPicker v-else v-model="form.play" label="Recording" empty-label="Choose a recording" />
      </fieldset>

      <div class="form-group">
        <label for="bf-list">Who to call</label>
        <textarea id="bf-list" v-model="form.recipients" class="input-field" rows="7" :placeholder="locale.example"></textarea>
        <span class="help-text">One number or extension per line. {{ count }} {{ count === 1 ? 'line' : 'lines' }}.
          <button type="button" class="btn-link" @click="picker.click()">Read from a file</button></span>
        <input ref="picker" type="file" accept=".txt,.csv,text/plain,text/csv" hidden @change="readFile">
        <label class="check"><input v-model="form.international" type="checkbox"> Allow numbers in other countries</label>
      </div>

      <div class="form-row">
        <div class="form-group">
          <label for="bf-cid">Calls come from</label>
          <select id="bf-cid" v-model="form.caller_id" class="input-field">
            <option value="">Choose a number</option>
            <option v-for="n in numbers" :key="n" :value="n">{{ n }}</option>
          </select>
        </div>
        <div class="form-group">
          <label for="bf-cname">Caller name</label>
          <input id="bf-cname" v-model="form.caller_name" class="input-field" maxlength="60" placeholder="Your company's name">
        </div>
      </div>

      <fieldset class="form-group">
        <legend>Calling hours</legend>
        <label class="check"><input v-model="anyTime" type="checkbox"> Any time, day or night</label>
        <div v-if="!anyTime" class="hours">
          <input v-model="form.window_start" type="time" class="input-field" aria-label="From"> to
          <input v-model="form.window_end" type="time" class="input-field" aria-label="Until">
        </div>
        <label class="check"><input v-model="form.weekdays_only" type="checkbox"> Weekdays only</label>
        <span class="help-text">In this tenant's time zone. Outside these hours the broadcast waits.</span>
      </fieldset>

      <div class="form-row">
        <div class="form-group">
          <label for="bf-limit">Calls at once</label>
          <input id="bf-limit" v-model.number="form.concurrent_limit" type="number" min="1" max="50" class="input-field">
        </div>
        <div class="form-group">
          <label for="bf-ring">Ring for (seconds)</label>
          <input id="bf-ring" v-model.number="form.timeout" type="number" min="10" max="120" class="input-field">
        </div>
      </div>
      <div class="form-row">
        <div class="form-group">
          <label for="bf-tries">More tries if unanswered</label>
          <input id="bf-tries" v-model.number="form.retry_attempts" type="number" min="0" max="5" class="input-field">
        </div>
        <div v-if="form.retry_attempts > 0" class="form-group">
          <label for="bf-wait">Minutes between tries</label>
          <input id="bf-wait" v-model.number="form.retry_min" type="number" min="1" max="1440" class="input-field">
        </div>
      </div>

      <label class="check"><input v-model="form.opt_out" type="checkbox"> After the message, offer "press 9 to stop getting these calls"</label>

      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <div class="form-actions">
        <span class="help-text">Saving doesn't call anyone.</span>
        <button class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
      </div>
    </form>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AudioPicker from '../../components/flow/AudioPicker.vue'
import ListenButton from '@/components/audio/ListenButton.vue'
import { broadcastAPI, numbersAPI } from '../../services/api'
import { usePlayableAudio } from '../../composables/usePlayableAudio'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const route = useRoute()
const router = useRouter()
const toast = inject('toast')
const isNew = computed(() => !route.params.id)

const { loadAudio } = usePlayableAudio()
const numbers = ref([])
const picker = ref(null)
const kind = ref('say')
const anyTime = ref(false)
const saving = ref(false)
const error = ref('')
const loadError = ref('')

const form = ref({
  name: '', say: '', play: '', recipients: '', international: false, caller_id: '', caller_name: '',
  window_start: '09:00', window_end: '20:00', weekdays_only: false,
  concurrent_limit: 5, timeout: 30, retry_attempts: 0, retry_min: 5, opt_out: true
})

const lines = computed(() => form.value.recipients.split(/[\n,;]+/).map((s) => s.trim()).filter(Boolean))
const count = computed(() => lines.value.length)

onMounted(async () => {
  loadAudio()
  numbersAPI.list().then((res) => {
    const list = (res.data || []).filter((n) => n.enabled !== false).map((n) => n.destination_number).filter(Boolean)
    // Keep the saved choice visible even if the number has gone.
    numbers.value = [...new Set([...numbers.value, ...list])]
  }).catch(() => {})

  const source = route.params.id || route.query.copy
  if (!source) return
  try {
    const b = (await broadcastAPI.get(source)).data
    form.value = {
      name: isNew.value ? `${b.name} (copy)` : b.name, say: b.say, play: b.play, recipients: (b.recipients || []).join('\n'),
      international: b.international, caller_id: b.caller_id, caller_name: b.caller_name,
      window_start: b.window_start || '09:00', window_end: b.window_end || '20:00', weekdays_only: b.weekdays_only,
      concurrent_limit: b.concurrent_limit, timeout: b.timeout, retry_attempts: b.retry_attempts,
      retry_min: Math.round(b.retry_delay / 60), opt_out: b.opt_out
    }
    kind.value = b.play ? 'play' : 'say'
    anyTime.value = !b.window_start
    if (b.caller_id && !numbers.value.includes(b.caller_id)) numbers.value = [b.caller_id, ...numbers.value]
  } catch (e) {
    loadError.value = e.message || "The broadcast couldn't be loaded."
  }
})

const readFile = async (ev) => {
  const file = ev.target.files[0]
  ev.target.value = ''
  if (!file) return
  if (file.size > 1024 * 1024) {
    error.value = 'That file is over 1 MB. It should hold only phone numbers.'
    return
  }
  const text = (await file.text()).trim()
  form.value.recipients = [form.value.recipients.trim(), text].filter(Boolean).join('\n')
}

const save = async () => {
  const { retry_min, recipients, ...data } = form.value
  data.recipients = lines.value
  data.retry_delay = (Number(retry_min) || 5) * 60
  data.retry_attempts = Number(data.retry_attempts) || 0
  data.concurrent_limit = Number(data.concurrent_limit) || 0
  data.timeout = Number(data.timeout) || 0
  if (kind.value === 'say') data.play = ''
  else data.say = ''
  if (anyTime.value) data.window_start = data.window_end = ''
  saving.value = true
  error.value = ''
  try {
    const res = await (isNew.value ? broadcastAPI.create(data) : broadcastAPI.update(route.params.id, data))
    toast?.success('Broadcast saved')
    router.replace(`/admin/call-broadcast/${res.data.id}`)
  } catch (e) {
    error.value = e.message || "The broadcast couldn't be saved."
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.form-container { max-width: 640px; margin: 0 auto; }
.form-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 20px; }
.form-card { background: white; padding: 24px; border-radius: var(--radius-md); border: 1px solid var(--border-color); }
.form-group { margin: 0 0 20px; padding: 0; border: none; min-width: 0; }
.form-group > label:not(.check), legend { display: block; padding: 0; font-size: 11px; font-weight: 600; text-transform: uppercase; color: var(--text-muted); margin-bottom: 6px; }
.form-row { display: flex; gap: 16px; }
.form-row .form-group { flex: 1; }
.choices { display: flex; gap: 16px; margin-bottom: 8px; font-size: 13px; }
.check { display: flex; align-items: center; gap: 8px; font-size: 13px; margin-top: 8px; }
.hours { display: flex; align-items: center; gap: 8px; font-size: 13px; margin-top: 8px; }
.hours .input-field { width: 130px; }
.input-field { width: 100%; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; font-family: inherit; box-sizing: border-box; }
.input-field:focus { border-color: var(--primary-color); outline: none; }
.help-text { display: block; font-size: 12px; color: var(--text-muted); margin-top: 4px; }
.btn-primary, .btn-secondary { padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-link { background: none; border: none; padding: 0; color: var(--primary-color); font-size: 12px; cursor: pointer; }
.form-actions { display: flex; justify-content: flex-end; align-items: center; gap: 16px; margin-top: 20px; }
.form-error { color: #b91c1c; font-size: 13px; }
</style>
