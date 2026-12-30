<template>
  <CallDialog small :title="`${event.title}: what happens`" :error="error" :saving="saving" @close="emit('close')" @save="save">
    <p class="ch-hint">For calls that none of the rules above it take.</p>
    <div class="choices">
      <label class="ch-check"><input v-model="choice" type="radio" value="follow"> The tenant's default{{ inherited ? ` (send to ${who(inherited)})` : ' (voicemail)' }}</label>
      <label class="ch-check"><input v-model="choice" type="radio" value="voicemail"> Voicemail</label>
      <label class="ch-check"><input v-model="choice" type="radio" value="send"> Send the call to…</label>
      <div v-if="choice === 'send'" class="under">
        <SendTo v-model="to" />
        <p class="ch-hint">Voicemail follows if nobody answers there. Outside numbers need this extension's permission to call them.</p>
      </div>
      <label v-if="event.key === 'no_answer'" class="ch-check"><input v-model="choice" type="radio" value="end"> End the call</label>
    </div>
  </CallDialog>
</template>

<script setup>
// The extension's own setting for busy, no answer or nothing signed in: the
// one star codes change too.
import { computed, ref } from 'vue'
import CallDialog from './CallDialog.vue'
import SendTo from './SendTo.vue'
import { useCallHandlingText } from '@/services/callHandling'

const props = defineProps({
  event: { type: Object, required: true },
  ext: { type: Object, required: true }, // as the API has it
  settings: { type: Array, required: true }, // its inherited settings
  saver: { type: Function, required: true }, // (fields) => Promise
})
const emit = defineEmits(['close'])
const { who } = useCallHandlingText()

const FIELDS = {
  on_phone: ['forward_busy', 'forward_busy_enabled', 'forward_busy_destination'],
  no_answer: ['forward_no_answer', 'forward_no_answer_enabled', 'forward_no_answer_destination'],
  offline: ['forward_not_registered', 'forward_user_not_registered_enabled', 'forward_user_not_registered_destination'],
}
const [key, onField, destField] = FIELDS[props.event.key]
const inherited = computed(() => props.settings.find((s) => s.key === key)?.inherited || '')

const now = (() => {
  const e = props.ext
  const own = e[onField]
  if (own && e[destField]) return ['send', e[destField]]
  if (props.event.key === 'no_answer') {
    if (e.no_answer_action === 'hangup') return ['end', '']
    if (['forward', 'queue'].includes(e.no_answer_action) && e.no_answer_forward_to) return ['send', e.no_answer_forward_to]
  }
  return [own === false ? 'voicemail' : 'follow', '']
})()
const choice = ref(now[0])
const to = ref(now[1])
const error = ref('')
const saving = ref(false)

async function save() {
  error.value = ''
  if (choice.value === 'send' && !to.value) { error.value = 'Choose where to send the call'; return }
  const fields = { [key]: { send: to.value, voicemail: '' }[choice.value] ?? null }
  if (props.event.key === 'no_answer') Object.assign(fields, { no_answer_action: choice.value === 'end' ? 'hangup' : 'voicemail', no_answer_forward_to: '' })
  saving.value = true
  try {
    await props.saver(fields)
    emit('close')
  } catch (e) {
    error.value = e.data?.error || e.message || "Couldn't save"
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.choices { display: flex; flex-direction: column; gap: 12px; }
.under { display: flex; flex-direction: column; gap: 6px; margin-left: 24px; }
</style>
