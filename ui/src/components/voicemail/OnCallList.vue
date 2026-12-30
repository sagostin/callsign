<template>
  <div class="overlay" @click.self="close" @keydown.esc="close">
    <div class="card" role="dialog" aria-modal="true" aria-labelledby="oc-title">
      <header>
        <h3 id="oc-title">On-call list for {{ box.owner ? `${box.owner} (${box.ext})` : `mailbox ${box.ext}` }}</h3>
        <button type="button" class="icon-btn" aria-label="Close" @click="close"><X /></button>
      </header>

      <div v-if="loadError" class="body"><p class="form-error" role="alert">{{ loadError }} <button type="button" class="btn-link" @click="load">Try again</button></p></div>
      <div v-else-if="!form" class="body"><p class="hint">Loading…</p></div>
      <form v-else @submit.prevent="save">
        <div class="body">
          <label class="check"><input v-model="form.enabled" type="checkbox"> Tell people when a new message is left</label>
          <p class="hint">People are told one after the other until someone takes the message. Someone who is called hears it and presses 2 to take it. Opening the message also stops the alerts.</p>

          <h4>Who to tell, in order</h4>
          <p v-if="form.rotate && firstNow && !dirty" class="hint">{{ firstNow }} is first right now.</p>
          <ol v-if="form.contacts.length" class="people">
            <li v-for="(p, i) in form.contacts" :key="p.key">
              <input v-model="p.name" class="input-field" :aria-label="`Name of person ${i + 1}`" placeholder="Name" maxlength="60">
              <input v-model="p.number" class="input-field" :aria-label="`Number of person ${i + 1}`" :placeholder="`Extension or ${locale.example}`" inputmode="tel">
              <select v-model="p.by" class="input-field" :aria-label="`How person ${i + 1} is told`">
                <option value="call">Call</option>
                <option value="text">Text</option>
                <option value="both">Text, then call</option>
              </select>
              <span class="row-btns">
                <button type="button" class="icon-btn" :disabled="i === 0" :aria-label="`Move ${p.name || 'person'} up`" @click="move(i, -1)"><ArrowUp /></button>
                <button type="button" class="icon-btn" :disabled="i === form.contacts.length - 1" :aria-label="`Move ${p.name || 'person'} down`" @click="move(i, 1)"><ArrowDown /></button>
                <button type="button" class="icon-btn" :aria-label="`Remove ${p.name || 'person'}`" @click="form.contacts.splice(i, 1)"><Trash2 /></button>
              </span>
            </li>
          </ol>
          <p v-else class="hint">Nobody yet.</p>
          <button type="button" class="btn-secondary" :disabled="form.contacts.length >= 20" @click="add">Add a person</button>

          <div class="grid">
            <div class="form-group">
              <label for="oc-rotate">Whose turn is first</label>
              <select id="oc-rotate" v-model="form.rotate" class="input-field" @change="startToday">
                <option value="">Always the first person</option>
                <option value="daily">Changes every day</option>
                <option value="weekly">Changes every week</option>
              </select>
            </div>
            <template v-if="form.rotate">
              <div class="form-group">
                <label for="oc-from">The first person starts on</label>
                <input id="oc-from" v-model="form.rotate_from" type="date" class="input-field" required>
              </div>
              <div class="form-group">
                <label for="oc-hour">Handover at</label>
                <select id="oc-hour" v-model.number="form.rotate_hour" class="input-field">
                  <option v-for="h in 24" :key="h" :value="h - 1">{{ hourLabel(h - 1) }}</option>
                </select>
              </div>
            </template>
          </div>

          <div class="grid">
            <div class="form-group">
              <label for="oc-rounds">Go through the list</label>
              <select id="oc-rounds" v-model.number="form.rounds" class="input-field">
                <option v-for="n in 5" :key="n" :value="n">{{ n === 1 ? 'Once' : n === 2 ? 'Twice' : `${n} times` }}</option>
              </select>
            </div>
            <div class="form-group">
              <label for="oc-wait">Minutes to wait</label>
              <input id="oc-wait" v-model.number="form.wait_minutes" type="number" min="1" max="60" class="input-field" required>
              <span class="hint">After a text, and before starting the list again. An unanswered call goes straight to the next person.</span>
            </div>
          </div>

          <div v-if="callsOut || texts" class="grid">
            <div v-if="callsOut" class="form-group">
              <label for="oc-cid">Call from</label>
              <select id="oc-cid" v-model="form.call_from" class="input-field">
                <option value="">Choose a number</option>
                <option v-for="n in withSaved(numbers, form.call_from)" :key="n" :value="n">{{ n }}</option>
              </select>
            </div>
            <div v-if="texts" class="form-group">
              <label for="oc-text">Text from</label>
              <select id="oc-text" v-model="form.text_from" class="input-field">
                <option value="">{{ textNumbers.length ? 'Choose a number' : 'No number has texting on' }}</option>
                <option v-for="n in withSaved(textNumbers, form.text_from)" :key="n" :value="n">{{ n }}</option>
              </select>
            </div>
          </div>

          <div class="form-group">
            <label for="oc-email">If nobody takes it, email</label>
            <input id="oc-email" v-model="form.missed_email" type="email" class="input-field" placeholder="Optional">
          </div>
          <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
        </div>
        <footer>
          <button type="button" class="btn-secondary" @click="close">Cancel</button>
          <button type="submit" class="btn-primary" :disabled="saving || !dirty">{{ saving ? 'Saving…' : 'Save' }}</button>
        </footer>
      </form>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, inject, onMounted } from 'vue'
import { X, ArrowUp, ArrowDown, Trash2 } from 'lucide-vue-next'
import { voicemailAPI, numbersAPI, messagingNumbersAPI } from '../../services/api'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const props = defineProps({ box: { type: Object, required: true } })
const emit = defineEmits(['close', 'saved'])
const toast = inject('toast')

const form = ref(null)
const saved = ref('')
const firstNow = ref('')
const numbers = ref([])
const textNumbers = ref([])
const loadError = ref('')
const formError = ref('')
const saving = ref(false)
let key = 0

const body = () => ({ ...form.value, contacts: form.value.contacts.map(({ name, number, by }) => ({ name, number, by })) })
const dirty = computed(() => !!form.value && JSON.stringify(body()) !== saved.value)
const callsOut = computed(() => form.value.contacts.some((p) => p.by !== 'text' && p.number.replace(/\D/g, '').length > 6))
const texts = computed(() => form.value.contacts.some((p) => p.by !== 'call'))
// A saved choice stays visible even if the number has gone.
const withSaved = (list, v) => (v && !list.includes(v) ? [v, ...list] : list)
const hourLabel = (h) => new Date(2026, 0, 1, h).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })

const show = (res) => {
  const l = res.data
  form.value = {
    enabled: !!l.enabled, contacts: (l.contacts || []).map((p) => ({ ...p, key: ++key })),
    rounds: l.rounds, wait_minutes: l.wait_minutes, rotate: l.rotate || '', rotate_from: l.rotate_from || '', rotate_hour: l.rotate_hour || 0,
    call_from: l.call_from || '', text_from: l.text_from || '', missed_email: l.missed_email || '',
  }
  firstNow.value = res._meta?.first_now || ''
  saved.value = JSON.stringify(body())
}

const load = async () => {
  try {
    show(await voicemailAPI.getOnCall(props.box.ext))
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The on-call list couldn't be loaded."
  }
  numbersAPI.list().then((r) => { numbers.value = (r.data || []).filter((n) => n.enabled !== false).map((n) => n.destination_number) }).catch(() => {})
  messagingNumbersAPI.list().then((r) => { textNumbers.value = (r.data || []).map((n) => n.destination_number) }).catch(() => {})
}
onMounted(load)

const add = () => {
  form.value.contacts.push({ name: '', number: '', by: 'call', key: ++key })
  if (form.value.contacts.length === 1 && !saved.value.includes('"name"')) form.value.enabled = true
}
const move = (i, by) => {
  const [p] = form.value.contacts.splice(i, 1)
  form.value.contacts.splice(i + by, 0, p)
}
const startToday = () => {
  if (!form.value.rotate || form.value.rotate_from) return
  const d = new Date()
  form.value.rotate_from = [d.getFullYear(), d.getMonth() + 1, d.getDate()].map((n) => String(n).padStart(2, '0')).join('-')
  form.value.rotate_hour = 9
}

const close = async () => {
  if (dirty.value && !(await askFirst('Close without saving? Your changes will be lost.', 'Close'))) return
  emit('close')
}

const save = async () => {
  saving.value = true
  formError.value = ''
  try {
    show(await voicemailAPI.updateOnCall(props.box.ext, body()))
    toast?.success(form.value.enabled ? 'On-call list saved' : 'On-call list saved, and turned off')
    emit('saved')
  } catch (e) {
    formError.value = e.message || "The on-call list couldn't be saved."
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.overlay { position: fixed; inset: 0; z-index: var(--z-modal, 1050); display: flex; align-items: center; justify-content: center; padding: 16px; background: rgba(0, 0, 0, 0.5); }
.card { background: white; border-radius: var(--radius-md); width: 100%; max-width: 680px; max-height: 90vh; display: flex; flex-direction: column; }
form { display: flex; flex-direction: column; min-height: 0; }
header, footer { display: flex; align-items: center; gap: 12px; padding: 16px 20px; }
header { justify-content: space-between; border-bottom: 1px solid var(--border-color); }
footer { justify-content: flex-end; border-top: 1px solid var(--border-color); }
h3 { margin: 0; font-size: 16px; font-weight: 700; }
h4 { margin: 24px 0 8px; font-size: 14px; font-weight: 600; }
.body { padding: 20px; overflow-y: auto; }
.check { display: flex; align-items: center; gap: 8px; font-size: 14px; font-weight: 500; cursor: pointer; }
.hint { display: block; margin: 6px 0; font-size: 12px; line-height: 1.5; color: var(--text-muted); max-width: 65ch; }
.people { list-style: none; margin: 0 0 12px; padding: 0; display: flex; flex-direction: column; gap: 8px; }
.people li { display: grid; grid-template-columns: 1fr 1.4fr 140px auto; gap: 8px; align-items: center; }
.row-btns { display: flex; }
.icon-btn { display: flex; padding: 6px; border: none; border-radius: 6px; background: none; color: var(--text-muted); cursor: pointer; }
.icon-btn:hover:not(:disabled) { background: var(--bg-app); color: var(--text-primary); }
.icon-btn:disabled { opacity: 0.3; cursor: not-allowed; }
.icon-btn svg { width: 16px; height: 16px; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 0 16px; margin-top: 20px; }
.form-group { margin-bottom: 12px; min-width: 0; }
.form-group label { display: block; font-size: 12px; font-weight: 600; margin-bottom: 6px; }
.input-field { width: 100%; min-width: 0; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; background: white; font: inherit; font-size: 13px; box-sizing: border-box; }
.input-field:focus { border-color: var(--primary-color); outline: none; }
.btn-primary, .btn-secondary { padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-primary:disabled, .btn-secondary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.form-error { font-size: 13px; color: #b91c1c; }
@media (max-width: 640px) {
  .people li { grid-template-columns: 1fr 1fr; padding-bottom: 12px; border-bottom: 1px solid var(--border-color); }
}
</style>
