<template>
  <form class="rec-form" @submit.prevent="save">
    <h3>{{ recording ? `Edit "${recording.name}"` : 'New recording' }}</h3>
    <div class="ways" role="group" aria-label="How to make it">
      <label v-for="w in ways" :key="w.id"><input v-model="way" type="radio" name="way" :value="w.id"> {{ w.label }}</label>
    </div>

    <FormField label="Name" for="rec-name" required :error="errors.name">
      <input id="rec-name" v-model="name" class="input-field" placeholder="Opening hours">
    </FormField>
    <FormField label="Note" for="rec-note" optional>
      <input id="rec-note" v-model="note" class="input-field" placeholder="Played in the evening menu">
    </FormField>

    <FormField v-if="way === 'file'" label="Audio" full :error="errors.audio">
      <AudioDrop :picked="file ? file.name : ''" @files="pick" />
    </FormField>
    <FormField v-else-if="way === 'mic'" label="Audio" full :error="errors.audio">
      <AudioRecorder @record-complete="(blob) => { spoken = blob }" />
    </FormField>
    <template v-else-if="way === 'text'">
      <FormField label="What it says" for="rec-text" full required :error="errors.text" :hint="textHint">
        <textarea id="rec-text" v-model="text" rows="5" class="input-field" placeholder="Thank you for calling. We're open Monday to Friday, nine to five."></textarea>
      </FormField>
      <FormField label="Voice" for="rec-voice">
        <select id="rec-voice" v-model="voice" class="input-field">
          <optgroup v-for="p in providers" :key="p.id" :label="p.name">
            <option v-for="v in voices.filter((x) => x.provider === p.id)" :key="v.voice_id" :value="`${p.id}|${v.voice_id}`">{{ v.name }}</option>
          </optgroup>
          <option v-if="!known" :value="voice">A voice that isn't available any more</option>
        </select>
      </FormField>
      <FormField v-if="!builtIn" label="Speed" for="rec-speed">
        <select id="rec-speed" v-model.number="speed" class="input-field">
          <option :value="0.8">Slower</option>
          <option :value="1">Normal</option>
          <option :value="1.2">Faster</option>
          <option v-if="![0.8, 1, 1.2].includes(speed)" :value="speed">{{ speed }}×</option>
        </select>
      </FormField>
    </template>
    <p v-if="recording && way !== 'keep'" class="text-muted text-sm wide">Everything that plays this recording plays the new audio.</p>

    <div class="buttons wide">
      <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
      <button type="button" class="btn-secondary" @click="cancel">Cancel</button>
    </div>
  </form>
</template>

<script setup>
// A recording: uploaded, spoken into the microphone or made from text.
import { computed, inject, onMounted, ref } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import AudioRecorder from '@/components/common/AudioRecorder.vue'
import AudioDrop from './AudioDrop.vue'
import { useFormErrors, useUnsavedChanges } from '@/composables/useForm'
import { tooBig } from '@/composables/useAudioPlayer'
import { askLeave } from '@/composables/useAsk'

const props = defineProps({
  api: { type: Object, required: true },
  recording: { type: Object, default: null },
})
const emit = defineEmits(['saved', 'close'])
const toast = inject('toast', null)

const old = props.recording
const ways = [
  ...(old && !old.text ? [{ id: 'keep', label: 'Keep its audio' }] : []),
  { id: 'file', label: 'Upload a file' },
  { id: 'mic', label: 'Record it now' },
  { id: 'text', label: old?.text ? 'Text read by a voice' : 'Have a voice read text' },
]
const way = ref(old ? (old.text ? 'text' : 'keep') : 'file')
const name = ref(old?.name || '')
const note = ref(old?.description || '')
const file = ref(null)
const spoken = ref(null)
const text = ref(old?.text || '')
const voice = ref(old?.text ? `${old.profile_id ? `profile:${old.profile_id}` : 'flite'}|${old.voice_id && old.voice_id !== 'default' ? old.voice_id : 'slt'}` : 'flite|slt')
const speed = ref(old?.speed || 1)
const saving = ref(false)

const voices = ref([{ provider: 'flite', voice_id: 'slt', name: 'Woman, American' }])
const providers = ref([{ id: 'flite', name: 'Built-in voices' }])
const known = computed(() => voices.value.some((v) => `${v.provider}|${v.voice_id}` === voice.value))
onMounted(async () => {
  try {
    const res = await props.api.voices()
    voices.value = res.data || []
    providers.value = res._meta?.providers || providers.value
  } catch { /* the built-in one is there */ }
})

const builtIn = computed(() => voice.value.startsWith('flite|'))
const limit = computed(() => (builtIn.value ? 1200 : 5000))
const textHint = computed(() => `${text.value.length} of ${limit.value} characters.${builtIn.value ? ' The built-in voice takes as long to make it as it takes to hear.' : ''}`)

const { dirty, markClean } = useUnsavedChanges(() => [way.value, name.value, note.value, text.value, voice.value, speed.value, !!file.value, !!spoken.value])
const { errors, validate } = useFormErrors(() => ({
  name: name.value.trim() ? '' : 'Give the recording a name',
  audio: way.value === 'file' && !file.value ? 'Choose an audio file' : way.value === 'mic' && !spoken.value ? 'Record something first' : '',
  text: way.value !== 'text' ? '' : !text.value.trim() ? 'Enter what it says' : text.value.length > limit.value ? `This voice reads up to ${limit.value} characters` : '',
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

const save = async () => {
  if (saving.value || !validate()) return
  saving.value = true
  const words = { name: name.value.trim(), description: note.value.trim() }
  const audio = way.value === 'file' ? file.value : way.value === 'mic' ? new File([spoken.value], 'recording.webm') : null
  try {
    if (way.value === 'text') {
      const [provider, voice_id] = voice.value.split('|')
      const body = { ...words, text: text.value.trim() }
      if (known.value || !old) Object.assign(body, { provider, voice_id, speed: speed.value })
      await (old ? props.api.update(old.id, body) : props.api.speak(body))
    } else if (old) {
      if (audio) await props.api.replaceFile(old.id, audio)
      await props.api.update(old.id, words)
    } else {
      await props.api.upload(audio, words)
    }
    markClean()
    toast?.success(way.value === 'text' ? 'Saved. The voice is reading it now' : 'Recording saved')
    emit('saved')
  } catch (e) {
    toast?.error(e.message, "The recording couldn't be saved")
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.rec-form { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(260px, 100%), 1fr)); gap: 14px 20px; padding: 18px; margin-bottom: 20px; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: white; }
.rec-form h3 { grid-column: 1 / -1; margin: 0; font-size: 16px; overflow-wrap: anywhere; }
.ways { grid-column: 1 / -1; display: flex; flex-wrap: wrap; gap: 8px 18px; font-size: var(--text-sm); }
.ways label { display: inline-flex; align-items: center; gap: 6px; cursor: pointer; }
.rec-form :deep(.ff--full), .wide { grid-column: 1 / -1; }
.wide { margin: 0; }
.input-field { width: 100%; padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font: inherit; font-size: var(--text-sm); background: white; box-sizing: border-box; }
.buttons { display: flex; gap: 10px; }
</style>
