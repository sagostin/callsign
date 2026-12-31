<template>
  <form class="ph-form" @submit.prevent="save">
    <h3>{{ phrase ? `Edit "${phrase.name}"` : 'New phrase' }}</h3>
    <FormField label="Name" for="ph-name" required :error="errors.name">
      <input id="ph-name" v-model="name" class="input-field" placeholder="Place in line">
    </FormField>
    <FormField label="Note" for="ph-note" optional>
      <input id="ph-note" v-model="note" class="input-field" placeholder="Played when joining a queue">
    </FormField>

    <div class="wide">
      <h4>What callers hear, in order</h4>
      <ol class="pieces">
        <li v-for="(p, i) in pieces" :key="p.key" class="piece">
          <div class="piece-head">
            <span class="piece-kind">{{ i + 1 }}. {{ kindOf(p).label }}</span>
            <button type="button" class="step" :disabled="i === 0" :aria-label="`Move piece ${i + 1} up`" @click="move(i, -1)">↑</button>
            <button type="button" class="step" :disabled="i === pieces.length - 1" :aria-label="`Move piece ${i + 1} down`" @click="move(i, 1)">↓</button>
            <button type="button" class="btn-link text-bad" :aria-label="`Remove piece ${i + 1}`" @click="pieces.splice(i, 1)">Remove</button>
          </div>

          <template v-if="p.type === 'text'">
            <textarea v-model="p.text" class="input-field" rows="2" maxlength="1000" :aria-label="`Text of piece ${i + 1}`" placeholder="You are caller number"></textarea>
            <VoicePicker :id="`ph-voice-${p.key}`" v-model="p.voice" :listen="false" />
          </template>
          <AudioPicker v-else-if="p.type === 'sound'" v-model="p.sound" :phrases="false" :system="system" :label="`Recording of piece ${i + 1}`" empty-label="Choose a recording" />
          <div v-else-if="p.type === 'value'" class="pair">
            <label>What
              <select class="input-field" :value="isListed(p) ? p.value : OTHER" @change="pickValue(p, $event.target.value)">
                <option v-for="v in VALUES" :key="v.value" :value="v.value">{{ v.label }}{{ v.where ? ` (${v.where})` : '' }}</option>
                <option :value="OTHER">Something else…</option>
              </select>
            </label>
            <label>Read it
              <select v-model="p.format" class="input-field">
                <option v-for="f in FORMATS" :key="f.value" :value="f.value">{{ f.label }}</option>
              </select>
            </label>
            <label v-if="!isListed(p)" class="both">Value
              <input v-model="p.value" class="input-field" maxlength="200" placeholder="${balance}">
              <span class="note">A name your menu sets, such as <code>${balance}</code> from a web request, or something fixed. Dates are written 2026-03-01 or 2026-03-01 15:30.</span>
            </label>
          </div>
          <label v-else class="pause">For
            <input v-model.number="p.seconds" type="number" min="0.1" max="10" step="0.1" class="input-field"> seconds
          </label>
          <p v-if="tried && problem(p)" class="text-bad text-sm" role="alert">{{ problem(p) }}</p>
        </li>
      </ol>
      <p v-if="errors.pieces && !pieces.length" class="text-bad text-sm" role="alert">{{ errors.pieces }}</p>
      <div class="add">
        <span class="text-muted text-sm">Add</span>
        <button v-for="k in PIECES" :key="k.type" type="button" class="btn-secondary" @click="add(k)">{{ k.label }}</button>
      </div>
      <p class="text-muted text-xs">Text can hold a value too: <code>Hello ${caller_name}</code>. If a call has nothing for a value, that part is left out.</p>
    </div>

    <div class="buttons wide">
      <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
      <button type="button" class="btn-secondary" @click="cancel">Cancel</button>
      <ListenButton v-if="pieces.length && !pieces.some(problem)" :make="() => api.listenPhrase(body())" :text="JSON.stringify(body())" />
    </div>
  </form>
</template>

<script setup>
// One message made of recordings, spoken text, values and pauses.
import { inject, ref } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import AudioPicker from '@/components/flow/AudioPicker.vue'
import ListenButton from './ListenButton.vue'
import VoicePicker from './VoicePicker.vue'
import { FORMATS, PIECES, VALUES } from './phrases'
import { useFormErrors, useUnsavedChanges } from '@/composables/useForm'
import { askLeave } from '@/composables/useAsk'

const props = defineProps({
  api: { type: Object, required: true },
  phrase: { type: Object, default: null },
  system: { type: Boolean, default: false },
})
const emit = defineEmits(['saved', 'close'])
const toast = inject('toast', null)

const OTHER = '__other__'
let next = 0
const keyed = (p) => ({ voice: '', ...p, key: ++next, seconds: (p.ms || 500) / 1000 })
const name = ref(props.phrase?.name || '')
const note = ref(props.phrase?.description || '')
const pieces = ref((props.phrase?.pieces || []).map(keyed))
const saving = ref(false)
const tried = ref(false)

const kindOf = (p) => PIECES.find((k) => k.type === p.type) || { label: p.type }
const isListed = (p) => VALUES.some((v) => v.value === p.value)
const pickValue = (p, v) => {
  const known = VALUES.find((x) => x.value === v)
  p.value = known ? v : ''
  if (known) p.format = known.format
}
const add = (kind) => pieces.value.push(keyed({ type: kind.type, ...kind.make() }))
const move = (i, by) => pieces.value.splice(i + by, 0, pieces.value.splice(i, 1)[0])

const problem = (p) => {
  if (p.type === 'text' && !p.text.trim()) return 'Enter the text to read'
  if (p.type === 'sound' && !p.sound) return 'Choose a recording'
  if (p.type === 'value' && !p.value.trim()) return 'Enter the value to read'
  if (p.type === 'pause' && !(p.seconds >= 0.1 && p.seconds <= 10)) return 'A pause can be 0.1 to 10 seconds'
  return ''
}
const body = () => pieces.value.map((p) => ({
  text: { type: p.type, text: (p.text || '').trim(), voice: p.voice },
  sound: { type: p.type, sound: p.sound },
  value: { type: p.type, value: (p.value || '').trim(), format: p.format },
  pause: { type: p.type, ms: Math.round(p.seconds * 1000) },
}[p.type]))

const { dirty, markClean } = useUnsavedChanges(() => [name.value, note.value, body()])
const { errors, validate } = useFormErrors(() => ({
  name: name.value.trim() ? '' : 'Give the phrase a name',
  pieces: !pieces.value.length ? 'Add at least one piece' : pieces.value.some(problem) ? 'A piece needs something' : '',
}))

const cancel = async () => {
  if (dirty.value && !(await askLeave())) return
  emit('close')
}
const save = async () => {
  tried.value = true
  if (saving.value || !validate()) return
  saving.value = true
  const data = { name: name.value.trim(), description: note.value.trim(), pieces: body() }
  try {
    await (props.phrase ? props.api.updatePhrase(props.phrase.id, data) : props.api.addPhrase(data))
    markClean()
    toast?.success('Phrase saved')
    emit('saved')
  } catch (e) {
    toast?.error(e.message, "The phrase couldn't be saved")
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.ph-form { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(260px, 100%), 1fr)); gap: 14px 20px; padding: 18px; margin-bottom: 20px; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: white; }
.ph-form h3 { grid-column: 1 / -1; margin: 0; font-size: 16px; overflow-wrap: anywhere; }
.ph-form h4 { margin: 0 0 8px; font-size: var(--text-sm); }
.wide { grid-column: 1 / -1; min-width: 0; }
.input-field { width: 100%; padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font: inherit; font-size: var(--text-sm); background: white; box-sizing: border-box; }
.pieces { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 10px; }
.piece { display: flex; flex-direction: column; gap: 8px; padding: 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: var(--bg-app, #f8fafc); }
.piece-head { display: flex; align-items: center; gap: 6px; }
.piece-kind { margin-right: auto; font-size: var(--text-sm); font-weight: 600; }
.piece > .field-group { margin: 0; max-width: 360px; }
.step { width: 30px; height: 30px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: white; cursor: pointer; }
.step:disabled { opacity: .4; cursor: default; }
.btn-link { background: none; border: none; padding: 4px; font-size: var(--text-xs); font-weight: 500; cursor: pointer; }
.pair { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(200px, 100%), 1fr)); gap: 10px; }
.pair label { display: flex; flex-direction: column; gap: 4px; font-size: var(--text-xs); font-weight: 600; color: var(--text-muted); min-width: 0; }
.pair .input-field { font-weight: 400; color: var(--text-primary); }
.pair .both { grid-column: 1 / -1; }
.note { font-weight: 400; }
.pause { display: flex; align-items: center; gap: 8px; font-size: var(--text-sm); }
.pause .input-field { width: 90px; }
.add { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin: 12px 0 8px; }
.buttons { display: flex; align-items: center; gap: 12px; }
.buttons :deep(.listen) { align-self: center; }
</style>
