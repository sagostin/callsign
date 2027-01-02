<template>
  <form class="rec-form" @submit.prevent="save">
    <h3 :id="headingId">{{ title ? title : recording ? `Edit "${recording.name}"` : 'New recording' }}</h3>
    <div class="ways" role="group" aria-label="How to make it">
      <label v-for="w in ways" :key="w.id"><input v-model="way" type="radio" name="way" :value="w.id"> {{ w.label }}</label>
    </div>

    <FormField v-if="!send" :full="use" label="Name" for="rec-name" name="name" :required="way !== 'text'" :optional="way === 'text'" :error="errors.name">
      <input id="rec-name" v-model="name" class="input-field" :placeholder="way === 'text' && words(speech.text) || 'Opening hours'">
    </FormField>
    <FormField v-if="!send && !use" label="Note" for="rec-note" optional>
      <input id="rec-note" v-model="note" class="input-field" placeholder="Played in the evening menu">
    </FormField>

    <FormField v-if="way === 'file'" label="Audio" full :error="errors.audio">
      <AudioDrop :picked="file ? file.name : ''" @files="pick" />
    </FormField>
    <FormField v-else-if="way === 'mic'" label="Audio" full :error="errors.audio">
      <AudioRecorder @record-complete="(blob) => { spoken = blob }" />
    </FormField>
    <SpokenText v-else-if="way === 'text'" ref="reader" v-model="speech" class="wide" :api="api" :placeholder="placeholder" :error="errors.text" />
    <p v-if="recording && way !== 'keep'" class="text-muted text-sm wide">Everything that plays this recording plays the new audio.</p>

    <p v-if="problem" class="problem wide" role="alert">{{ problem }}</p>
    <div class="buttons wide">
      <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? (way === 'text' ? 'Making it…' : 'Saving…') : use ? 'Save and use' : 'Save' }}</button>
      <button type="button" class="btn-secondary" @click="cancel">Cancel</button>
    </div>
  </form>
</template>

<script setup>
// A recording: uploaded, spoken into the microphone or made from text. In a
// dialog (use) it's finished before it's saved, as it is played right away.
import { computed, inject, onMounted, ref } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import AudioRecorder from '@/components/common/AudioRecorder.vue'
import AudioDrop from './AudioDrop.vue'
import SpokenText from './SpokenText.vue'
import { useFormErrors, useUnsavedChanges } from '@/composables/useForm'
import { tooBig } from '@/composables/useAudioPlayer'
import { askLeave } from '@/composables/useAsk'

const props = defineProps({
  api: { type: Object, required: true },
  recording: { type: Object, default: null },
  start: { type: String, default: 'file' }, // how a new one is made at first
  use: { type: Boolean, default: false },
  title: { type: String, default: '' },
  headingId: { type: String, default: undefined },
  placeholder: { type: String, default: undefined },
  // Saves it somewhere else, without a name: gets {file} or {spoken}
  send: { type: Function, default: null },
})
const emit = defineEmits(['saved', 'close'])
const toast = inject('toast', null)

const old = props.recording
const ways = [
  ...(old && !old.text ? [{ id: 'keep', label: 'Keep its audio' }] : []),
  { id: 'text', label: old?.text ? 'Text read by a voice' : 'Have a voice read text' },
  { id: 'mic', label: 'Record it now' },
  { id: 'file', label: 'Upload a file' },
]
const way = ref(old ? (old.text ? 'text' : 'keep') : props.start)
const name = ref(old?.name || '')
const note = ref(old?.description || '')
const file = ref(null)
const spoken = ref(null)
const reader = ref(null)
const problem = ref('')
const speech = ref({
  text: old?.text || '',
  voice: old?.text ? `${old.profile_id ? `profile:${old.profile_id}` : 'flite'}|${old.voice_id && old.voice_id !== 'default' ? old.voice_id : old.profile_id ? '' : 'slt'}` : '',
  speed: old?.speed || 1,
})
const saving = ref(false)

// Its first words, for one that isn't named
const words = (text) => text.trim().split(/\s+/).slice(0, 6).join(' ').replace(/[.,;:!?]+$/, '').slice(0, 60)

const { dirty, markClean } = useUnsavedChanges(() => [way.value, name.value, note.value, speech.value.text, speech.value.speed, !!file.value, !!spoken.value])
const { errors, validate } = useFormErrors(() => ({
  name: props.send || name.value.trim() || way.value === 'text' ? '' : 'Give the recording a name',
  audio: way.value === 'file' && !file.value ? 'Choose an audio file' : way.value === 'mic' && !spoken.value ? 'Record something first' : '',
  text: way.value !== 'text' ? '' : reader.value?.problem || '',
}))

const pick = ([f]) => {
  const big = tooBig(f)
  if (big) return toast?.error(big)
  file.value = f
  if (!name.value.trim()) name.value = f.name.replace(/\.[^.]+$/, '').replace(/[_-]+/g, ' ').trim()
}

const cancel = async () => {
  if (dirty.value && !(await askLeave())) return
  emit('close')
}

// A recording being made from text, once it's done.
const made = async (id) => {
  for (let i = 0; i < 180; i++) {
    const r = ((await props.api.list()).data || []).find((x) => x.id === id)
    if (!r) throw new Error('The recording was deleted')
    if (r.status === 'failed') throw new Error(r.error || "The voice couldn't read it")
    if (!r.status) return
    await new Promise((done) => setTimeout(done, 1000))
  }
  throw new Error("It's taking too long. It will be on the Audio page when it's done")
}

let kept = old?.id || 0 // one whose text couldn't be read is tried again
const save = async () => {
  if (saving.value || !validate()) return
  saving.value = true
  problem.value = ''
  const info = { name: name.value.trim() || words(speech.value.text), description: note.value.trim() }
  const audio = way.value === 'file' ? file.value : way.value === 'mic' ? new File([spoken.value], 'recording.webm') : null
  try {
    if (props.send) {
      await props.send(way.value === 'text' ? { spoken: reader.value.body() } : { file: audio })
    } else if (way.value === 'text') {
      const body = { ...info, ...reader.value.body() }
      const res = await (kept ? props.api.update(kept, body) : props.api.speak(body))
      kept = kept || res.data?.id
      if (props.use) await made(kept)
    } else if (kept) {
      if (audio) await props.api.replaceFile(kept, audio)
      await props.api.update(kept, info)
    } else {
      kept = (await props.api.upload(audio, info)).data?.id
    }
    markClean()
    if (!props.send) toast?.success(way.value === 'text' && !props.use ? 'Saved. The voice is reading it now' : 'Recording saved')
    emit('saved', kept)
  } catch (e) {
    problem.value = `${props.send ? "The greeting couldn't be saved" : "The recording couldn't be saved"}: ${e.message || 'try again in a moment'}`
  } finally {
    saving.value = false
  }
}
defineExpose({ cancel })
</script>

<style scoped>
.rec-form { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(260px, 100%), 1fr)); gap: 14px 20px; padding: 18px; margin-bottom: 20px; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: white; }
.rec-form h3 { grid-column: 1 / -1; margin: 0; font-size: 16px; overflow-wrap: anywhere; }
.ways { grid-column: 1 / -1; display: flex; flex-wrap: wrap; gap: 8px 18px; font-size: var(--text-sm); }
.ways label { display: inline-flex; align-items: center; gap: 6px; cursor: pointer; }
.rec-form :deep(.ff--full), .wide { grid-column: 1 / -1; }
.wide { margin: 0; }
.input-field { width: 100%; padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font: inherit; font-size: var(--text-sm); background: white; box-sizing: border-box; }
.problem { font-size: var(--text-sm); color: var(--status-bad); overflow-wrap: anywhere; }
.buttons { display: flex; gap: 10px; }
</style>
