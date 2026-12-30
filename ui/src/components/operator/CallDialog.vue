<!-- The operator panel's questions about one call: where to send it, or how
     to listen in. A native modal dialog, as AskDialog is. -->
<template>
  <dialog ref="box" class="cd" aria-labelledby="cd-title" @cancel.prevent="close" @close="close">
    <form v-if="call && kind === 'transfer'" @submit.prevent="transfer">
      <h2 id="cd-title">Transfer call</h2>
      <fieldset v-if="choices.length > 1" class="cd-set">
        <legend>Who goes to the new number</legend>
        <label v-for="p in choices" :key="p.uuid" class="cd-pick">
          <input v-model="party" type="radio" name="cd-party" :value="p.uuid" />
          <span>{{ partyName(p) }}</span>
        </label>
      </fieldset>
      <p v-else class="cd-text">{{ partyName(choices[0]) }} goes to the new number.</p>

      <label class="cd-field" for="cd-to">
        <span>Send to</span>
        <input id="cd-to" v-model="to" class="cd-input" type="text" autocomplete="off" placeholder="Name, extension or number" data-first />
      </label>
      <ul v-if="matches.length" class="cd-matches">
        <li v-for="d in matches" :key="d.kind + d.number">
          <button type="button" @click="to = d.number">
            <span class="cd-match-name">{{ d.name }}</span>
            <span class="cd-match-info">{{ d.kind }} {{ d.number }}</span>
          </button>
        </li>
      </ul>
      <p class="cd-hint">{{ toHint }}</p>
      <p v-if="error" class="cd-error" role="alert">{{ error }}</p>
      <div class="cd-buttons">
        <button type="button" class="btn btn-secondary" @click="close">Cancel</button>
        <button type="submit" class="btn btn-primary" :disabled="busy || !canSend">{{ anyway ? 'Transfer anyway' : 'Transfer' }}</button>
      </div>
    </form>

    <form v-else-if="call" @submit.prevent="listen">
      <h2 id="cd-title">Listen in</h2>
      <p v-if="phones === null" class="cd-text">Loading…</p>
      <template v-else-if="!phones.length">
        <p class="cd-text">No extension may listen to calls yet. Open an extension, or its profile, and turn on Monitor calls.</p>
      </template>
      <template v-else>
        <fieldset class="cd-set">
          <legend>How</legend>
          <label v-for="m in modes" :key="m.value" class="cd-pick">
            <input v-model="mode" type="radio" name="cd-mode" :value="m.value" />
            <span><strong>{{ m.label }}</strong><small>{{ m.help }}</small></span>
          </label>
        </fieldset>
        <label v-if="colleagues.length > 1" class="cd-field" for="cd-colleague">
          <span>Colleague</span>
          <select id="cd-colleague" v-model="party" class="cd-input">
            <option v-for="p in colleagues" :key="p.uuid" :value="p.uuid">{{ partyName(p) }}</option>
          </select>
        </label>
        <label class="cd-field" for="cd-phone">
          <span>Ring this phone</span>
          <select id="cd-phone" v-model="phone" class="cd-input">
            <option value="" disabled>Choose an extension</option>
            <option v-for="e in phones" :key="e.extension" :value="e.extension">{{ e.name && e.name !== e.extension ? `${e.name} (${e.extension})` : e.extension }}</option>
          </select>
        </label>
        <p class="cd-hint">Only extensions that may monitor calls are listed. The call's history shows who listened.</p>
      </template>
      <p v-if="error" class="cd-error" role="alert">{{ error }}</p>
      <div class="cd-buttons">
        <button type="button" class="btn btn-secondary" @click="close">Cancel</button>
        <button v-if="phones?.length" type="submit" class="btn btn-primary" :disabled="busy || !phone">Ring phone</button>
      </div>
    </form>
  </dialog>
</template>

<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { liveAPI } from '@/services/api'
import { partyName, transferParty } from './calls'

const props = defineProps({
  call: { type: Object, default: null },
  kind: { type: String, default: 'transfer' }, // or listen
  // [{ kind: 'Extension', name, number }]
  places: { type: Array, default: () => [] },
})
const emit = defineEmits(['close', 'done'])

const PHONE_KEY = 'operatorPanel.listenPhone'
const modes = [
  { value: 'listen', label: 'Listen', help: 'Nobody on the call hears you.' },
  { value: 'whisper', label: 'Whisper', help: 'Only your colleague hears you.' },
  { value: 'barge', label: 'Join in', help: 'Everyone on the call hears you.' },
]

const box = ref(null)
const party = ref('')
const to = ref('')
const mode = ref('listen')
const phone = ref('')
const phones = ref(null)
const busy = ref(false)
const error = ref('')
const anyway = ref(false) // it said what would go wrong, once

const colleagues = computed(() => (props.call?.parties || []).filter((p) => p.extension && p.up))
// Someone outside is who a transfer moves; between colleagues, either one.
const choices = computed(() => {
  const all = props.call?.parties || []
  const first = transferParty(props.call)
  return first?.extension ? all.filter((p) => p.up || p === first) : first ? [first] : []
})

const typed = computed(() => to.value.trim().toLowerCase())
const exact = computed(() => props.places.find((d) => d.number.toLowerCase() === typed.value))
const matches = computed(() => typed.value && !exact.value
  ? props.places.filter((d) => d.number.startsWith(typed.value) || d.name.toLowerCase().includes(typed.value)).slice(0, 6)
  : [])
const isNumber = computed(() => /^[+*#]?[\d\s().*#-]*\d[\d\s().*#-]*$/.test(typed.value))
const canSend = computed(() => !!exact.value || isNumber.value)
const toHint = computed(() => {
  if (exact.value) return `${exact.value.kind}: ${exact.value.name}`
  if (!typed.value) return 'You can also type an outside number.'
  if (isNumber.value) return 'Not one of your extensions or queues. It will be dialled as you typed it.'
  return matches.value.length ? 'Choose one from the list.' : 'Nothing by that name.'
})

watch(() => props.call && props.kind, async (now) => {
  if (!now) return box.value?.open && box.value.close()
  error.value = to.value = ''
  busy.value = false
  party.value = (now === 'listen' ? colleagues.value[0] : choices.value[0])?.uuid || ''
  await nextTick()
  if (!box.value) return
  if (!box.value.open) box.value.showModal()
  box.value.querySelector('[data-first]')?.focus()
  if (now === 'listen') loadPhones()
})

async function loadPhones() {
  mode.value = 'listen'
  phones.value = null
  try {
    const { data } = await liveAPI.getListeners()
    phones.value = data?.extensions || []
    nextTick(() => box.value?.querySelector('input[name=cd-mode]')?.focus())
    const last = localStorage.getItem(PHONE_KEY)
    phone.value = data?.mine || (phones.value.some((e) => e.extension === last) ? last : '')
      || (phones.value.length === 1 ? phones.value[0].extension : '')
  } catch (err) {
    phones.value = []
    error.value = err.response?.data?.error || err.message
  }
}

const close = () => { if (props.call) emit('close') }

watch(to, () => { anyway.value = false; error.value = '' })

async function send(action, message) {
  busy.value = true
  error.value = ''
  try {
    await action()
    emit('done', message)
  } catch (err) {
    error.value = err.response?.data?.error || err.message
    anyway.value = ['no_route', 'needs_code'].includes(err.response?.data?.code)
  } finally {
    busy.value = false
  }
}

const transfer = () => {
  const dest = exact.value?.number || to.value.trim()
  return send(() => liveAPI.transferCall(party.value, dest, anyway.value), `Call sent to ${exact.value ? exact.value.name : dest}`)
}

const listen = () => send(async () => {
  await liveAPI.listenToCall(party.value, mode.value, phone.value)
  localStorage.setItem(PHONE_KEY, phone.value)
}, `Ringing ${phone.value}. Answer to ${mode.value === 'barge' ? 'join the call' : 'listen'}.`)
</script>

<style scoped>
.cd { width: 440px; max-width: calc(100vw - 32px); max-height: calc(100dvh - 32px); margin: auto; padding: 22px 24px 20px; border: none; border-radius: var(--radius-md, 8px); background: #fff; color: var(--text-primary); box-shadow: 0 20px 60px rgba(0, 0, 0, .25); overflow-y: auto; }
.cd::backdrop { background: rgba(0, 0, 0, .5); }
.cd h2 { margin: 0; font-size: 17px; font-weight: 600; line-height: 1.35; letter-spacing: normal; }
.cd-text { margin: 10px 0 0; font-size: 14px; line-height: 1.5; overflow-wrap: anywhere; }
.cd-set { margin: 14px 0 0; padding: 0; border: none; min-width: 0; }
.cd-set legend, .cd-field > span { padding: 0; font-size: 13px; font-weight: 500; }
.cd-pick { display: flex; align-items: flex-start; gap: 10px; padding: 7px 0; font-size: 14px; cursor: pointer; overflow-wrap: anywhere; }
.cd-pick input { margin: 3px 0 0; flex: none; }
.cd-pick strong { font-weight: 500; }
.cd-pick small { display: block; font-size: 13px; color: var(--text-muted); }
.cd-field { display: block; margin-top: 14px; }
.cd-input { display: block; width: 100%; box-sizing: border-box; margin-top: 6px; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: var(--radius-sm, 6px); background: #fff; font: inherit; font-size: 14px; }
.cd-matches { margin: 6px 0 0; padding: 4px; list-style: none; border: 1px solid var(--border-color); border-radius: var(--radius-sm, 6px); }
.cd-matches button { display: flex; justify-content: space-between; gap: 12px; width: 100%; padding: 8px; border: none; border-radius: 4px; background: none; font: inherit; font-size: 14px; text-align: left; cursor: pointer; }
.cd-matches button:hover, .cd-matches button:focus-visible { background: var(--bg-hover); }
.cd-match-name { min-width: 0; overflow-wrap: anywhere; }
.cd-match-info { flex: none; color: var(--text-muted); }
.cd-hint { margin: 8px 0 0; font-size: 13px; line-height: 1.45; color: var(--text-muted); }
.cd-error { margin: 10px 0 0; font-size: 13px; color: var(--status-bad); overflow-wrap: anywhere; }
.cd-buttons { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 10px; margin-top: 20px; }
</style>
