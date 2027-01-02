<template>
  <div class="st">
    <FormField class="st-full" label="What it says" :for="`${uid}-text`" name="text" required :error="error" :hint="hint">
      <textarea :id="`${uid}-text`" v-model="text" rows="5" class="st-input" :placeholder="placeholder"></textarea>
    </FormField>
    <FormField label="Voice" :for="`${uid}-voice`">
      <select :id="`${uid}-voice`" v-model="voice" class="st-input">
        <optgroup v-for="p in list.providers" :key="p.id" :label="p.name">
          <option v-for="v in list.voices.filter((x) => x.provider === p.id)" :key="v.voice_id" :value="`${p.id}|${v.voice_id}`">{{ v.name }}{{ `${p.id}|${v.voice_id}` === list.default ? ' (usual voice)' : '' }}</option>
        </optgroup>
        <option v-if="voice && !known" :value="voice">{{ loaded ? "A voice that isn't available any more" : 'The voice chosen before' }}</option>
      </select>
    </FormField>
    <FormField v-if="!builtIn(voice)" label="Speed" :for="`${uid}-speed`">
      <select :id="`${uid}-speed`" v-model.number="speed" class="st-input">
        <option :value="0.8">Slower</option>
        <option :value="1">Normal</option>
        <option :value="1.2">Faster</option>
        <option v-if="![0.8, 1, 1.2].includes(speed)" :value="speed">{{ speed }}×</option>
      </select>
    </FormField>
    <div class="st-full st-listen">
      <ListenButton :api="api" :voice="voice" :text="text.trim()" :speed="speed" quiet :disabled="!text.trim() || !known" @played="played" @failed="(why) => { failed = why }" />
      <span v-if="failed" class="st-failed" role="alert">It couldn't be played: {{ failed }}</span>
      <span v-else-if="left" class="st-note">{{ left }}</span>
    </div>
  </div>
</template>

<script setup>
// Text for a voice to read: what it says, whose voice, how fast, and a way to
// hear it first. v-model is {text, voice, speed}; a voice of '' becomes the
// tenant's usual one. api has voices() and listen().
import { computed, onMounted, ref, watch } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import ListenButton from './ListenButton.vue'
import { builtIn, charsLeft, leftNote, loadVoices, maxChars, splitVoice } from '@/composables/useVoices'

const props = defineProps({
  modelValue: { type: Object, required: true },
  api: { type: Object, required: true },
  error: { type: String, default: '' },
  placeholder: { type: String, default: "Thank you for calling. We're open Monday to Friday, nine to five." },
})
const emit = defineEmits(['update:modelValue'])
const part = (key) => computed({
  get: () => props.modelValue[key],
  set: (v) => emit('update:modelValue', { ...props.modelValue, [key]: v }),
})
const text = part('text')
const voice = part('voice')
const speed = part('speed')
const uid = `st-${Math.random().toString(36).slice(2, 9)}`

const FALLBACK = 'flite|slt'
const list = ref({ voices: [{ provider: 'flite', voice_id: 'slt', name: 'Woman, American' }], providers: [{ id: 'flite', name: 'Built-in voices' }], default: '' })
const loaded = ref(false)
const has = (v) => list.value.voices.some((x) => `${x.provider}|${x.voice_id}` === v)
const known = computed(() => has(voice.value))
const load = async () => {
  try {
    list.value = await loadVoices(props.api)
    loaded.value = true
  } catch { /* the built-in one is there */ }
}
// '' is the usual voice, here and when the form is emptied for another.
// 'profile:3|' is that provider's own usual voice.
const settle = () => {
  if (!voice.value) voice.value = has(list.value.default) ? list.value.default : FALLBACK
  else if (voice.value.endsWith('|')) {
    const v = voice.value + (list.value.providers.find((p) => `${p.id}|` === voice.value)?.usual || '')
    if (has(v)) voice.value = v
  }
}
onMounted(async () => { await load(); settle() })
watch(voice, () => loaded.value && settle())

const failed = ref('')
watch(() => props.modelValue, () => { failed.value = '' })
const heard = ref('') // it's kept, so saving it isn't counted again
const now = computed(() => JSON.stringify([text.value.trim(), voice.value, speed.value]))
const played = () => { heard.value = now.value; failed.value = ''; load() }

const limit = computed(() => maxChars(list.value, voice.value))
const left = computed(() => leftNote(list.value, voice.value))
const hint = computed(() => `${text.value.length.toLocaleString()} of ${limit.value.toLocaleString()} characters.${builtIn(voice.value) ? ' The built-in voice takes as long to make it as it takes to hear.' : ''}`)
const problem = computed(() => {
  const n = text.value.trim().length
  const rest = charsLeft(list.value, voice.value)
  if (!n) return 'Enter what it says'
  if (n > limit.value) return `This voice reads up to ${limit.value.toLocaleString()} characters`
  if (rest !== null && n > rest && heard.value !== now.value) return `There are ${rest.toLocaleString()} characters left this month. Shorten it, or choose a built-in voice`
  return ''
})
// What the API takes. A voice that's gone isn't sent, so the old one stays.
const body = () => {
  const [provider, voice_id] = splitVoice(voice.value || FALLBACK)
  return { text: text.value.trim(), ...(known.value ? { provider, voice_id, speed: speed.value } : {}) }
}
defineExpose({ problem, body })
</script>

<style scoped>
.st { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(220px, 100%), 1fr)); gap: 14px 20px; }
.st-full { grid-column: 1 / -1; }
.st-input { width: 100%; padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font: inherit; font-size: var(--text-sm); background: white; box-sizing: border-box; }
textarea.st-input { resize: vertical; line-height: 1.5; }
.st-listen { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 16px; }
.st-listen :deep(.listen) { font-size: var(--text-sm); }
.st-note { font-size: var(--text-sm); color: var(--text-muted); }
.st-failed { font-size: var(--text-sm); color: var(--status-bad); overflow-wrap: anywhere; }
</style>
