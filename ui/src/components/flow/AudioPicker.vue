<template>
  <div class="audio-picker">
    <div class="ap-row">
      <select class="ap-control" :value="selectValue" :aria-label="label" @change="onSelect($event.target.value)">
        <option value="">{{ emptyLabel }}</option>
        <option v-if="unknown" :value="modelValue">{{ modelValue }} (not found)</option>
        <optgroup v-if="audio.library.length" label="Recordings">
          <option v-for="f in audio.library" :key="'l' + f.id" :value="f.path">{{ f.name }}{{ f.shared ? ' (shared)' : '' }}</option>
        </optgroup>
        <optgroup v-if="phrases && audio.phrases.length" label="Phrases">
          <option v-for="p in audio.phrases" :key="'p' + p.id" :value="`phrase:${p.id}`">{{ p.name }}{{ p.shared ? ' (shared)' : '' }}</option>
        </optgroup>
        <optgroup v-if="audio.recordings.length" label="Older recordings">
          <option v-for="r in audio.recordings" :key="'r' + r.id" :value="`recording:${r.id}`">{{ r.name }}</option>
        </optgroup>
        <optgroup v-if="audio.customSounds.length" label="Your sounds">
          <option v-for="p in audio.customSounds" :key="'c' + p" :value="`custom:${p}`">{{ p }}</option>
        </optgroup>
        <optgroup label="Tones">
          <option v-for="t in TONES" :key="t.value" :value="t.value">{{ t.label }}</option>
        </optgroup>
        <option :value="SYSTEM">System sound…</option>
      </select>
      <button
        v-if="canPreview"
        type="button"
        class="ap-preview"
        :title="playing ? 'Stop' : 'Preview'"
        @click="togglePreview"
      >{{ playing ? '■' : '▶' }}</button>
      <button v-if="canMake" type="button" class="ap-new" title="Have a voice read text, record it now or upload a file" @click="making = true">New…</button>
    </div>
    <template v-if="isSystem">
      <input
        class="ap-control ap-search"
        :list="listId"
        :value="systemValue"
        placeholder="Search sounds, e.g. ivr/ivr-welcome.wav"
        aria-label="System sound"
        @change="onSystem($event.target.value)"
      />
      <datalist :id="listId">
        <option v-for="p in audio.systemSounds" :key="p" :value="p" />
      </datalist>
      <span v-if="systemValue && audio.systemSounds.length && !audio.systemSounds.includes(systemValue)" class="ap-warn">
        Not in the installed sound pack
      </span>
    </template>
    <RecordingDialog v-if="making" :api="system ? sharedAudioAPI : audioAPI" @close="making = false" @saved="use" />
  </div>
</template>

<script setup>
// Pick something an IVR can play: a phrase (phrase:<id>), a recording of the Audio page (stored as the
// absolute path FreeSWITCH plays, /usr/share/freeswitch/sounds/tenants/<id>/
// media/recording/<file>, or sounds/shared/media/<file> for a shared one), one of the tenant's uploaded sounds (custom:<path>), a
// stock FreeSWITCH sound (ivr/ivr-welcome.wav, played in the caller's
// language) or a tone. The lists come from the IVR editor (inject
// 'flowAudio'), loaded once per page.
import { computed, inject, onBeforeUnmount, reactive, ref } from 'vue'
import { audioAPI, recordingsAPI, sharedAudioAPI } from '@/services/api'
import { fetchMediaBlob } from '@/services/media'
import { can } from '@/services/access'
import RecordingDialog from '@/components/audio/RecordingDialog.vue'

const props = defineProps({
  modelValue: { type: String, default: '' },
  emptyLabel: { type: String, default: 'None' },
  label: { type: String, default: 'Sound' },
  phrases: { type: Boolean, default: true }, // offer phrases too
  system: { type: Boolean, default: false }, // for every tenant
})
const emit = defineEmits(['update:modelValue'])

const audio = inject('flowAudio', reactive({ library: [], recordings: [], customSounds: [], systemSounds: [], phrases: [], loading: false }))

const SYSTEM = '__system__'
const TONES = [
  { value: 'silence_stream://1000', label: 'Silence (1 s)' },
  { value: 'tone_stream://%(250,50,440)', label: 'Beep' },
  { value: 'tone_stream://%(100,0,600);%(100,0,800)', label: 'Confirmation tone' },
]
const listId = `ap-sounds-${Math.random().toString(36).slice(2, 9)}`
const systemMode = ref(false)

const isPhrase = computed(() => props.modelValue.startsWith('phrase:'))
const phrase = computed(() => audio.phrases.find((p) => `phrase:${p.id}` === props.modelValue) || null)
const isRecording = computed(() => props.modelValue.startsWith('recording:'))
const libraryFile = computed(() => audio.library.find((f) => f.path === props.modelValue) || null)
const isLibrary = computed(() => !!libraryFile.value || /^\/usr\/share\/freeswitch\/sounds\/(tenants\/\d+\/(media|greetings)|shared\/media)\//.test(props.modelValue))
const isCustom = computed(() => props.modelValue.startsWith('custom:'))
const isTone = computed(() => TONES.some((t) => t.value === props.modelValue) || /^(tone|silence)_stream:\/\//.test(props.modelValue))
const isSystem = computed(() => systemMode.value || (!!props.modelValue && !isLibrary.value && !isPhrase.value && !isRecording.value && !isCustom.value && !isTone.value))
const systemValue = computed(() => (isSystem.value ? props.modelValue : ''))

const unknown = computed(() => {
  const v = props.modelValue
  if (!v || isSystem.value) return false
  if (isLibrary.value) return !audio.loading && !libraryFile.value
  if (isPhrase.value) return !audio.loading && !phrase.value
  if (isRecording.value) return !audio.loading && !audio.recordings.some((r) => `recording:${r.id}` === v)
  if (isCustom.value) return !audio.loading && !audio.customSounds.some((p) => `custom:${p}` === v)
  return !TONES.some((t) => t.value === v)
})

const selectValue = computed(() => (isSystem.value ? SYSTEM : props.modelValue))

function onSelect(v) {
  stopPreview()
  if (v === SYSTEM) {
    systemMode.value = true
    return
  }
  systemMode.value = false
  emit('update:modelValue', v)
}

function onSystem(v) {
  stopPreview()
  emit('update:modelValue', String(v || '').trim())
}

// Preview recordings and older recordings (what the API streams
// to tenant admins).
const playing = ref(false)
let player = null
let turn = 0
let objectUrl = null
const canPreview = computed(() => (libraryFile.value || phrase.value || isRecording.value) && !unknown.value)

async function togglePreview() {
  if (playing.value) return stopPreview()
  const mine = ++turn
  playing.value = true
  try {
    const api = props.system ? sharedAudioAPI : audioAPI
    const blob = phrase.value
      ? (await api.listenPhrase(phrase.value.pieces)).data
      : libraryFile.value
      ? await fetchMediaBlob(api.streamPath(libraryFile.value.id))
      : (await recordingsAPI.stream(props.modelValue.slice('recording:'.length))).data
    if (mine !== turn) return
    objectUrl = URL.createObjectURL(blob)
    player = new Audio(objectUrl)
    player.onended = stopPreview
    await player.play()
  } catch {
    if (mine === turn) stopPreview()
  }
}

function stopPreview() {
  turn++
  if (player) player.pause()
  player = null
  if (objectUrl) URL.revokeObjectURL(objectUrl)
  objectUrl = null
  playing.value = false
}

// A recording made here goes on the Audio page, and is chosen.
const making = ref(false)
const canMake = computed(() => !!audio.reload && (props.system || can('audio', 'manage')))
async function use(id) {
  making.value = false
  await audio.reload()
  const f = audio.library.find((x) => x.id === id)
  if (f) onSelect(f.path)
}

onBeforeUnmount(stopPreview)
</script>

<style scoped>
.audio-picker { display: flex; flex-direction: column; gap: 6px; }
.ap-row { display: flex; gap: 6px; align-items: center; }
.ap-control {
  width: 100%; padding: 8px 10px; border: 1px solid #e2e8f0; border-radius: 6px;
  font-size: 13px; box-sizing: border-box; background: white;
}
.ap-control:focus { outline: none; border-color: #6366f1; }
.ap-preview {
  flex: 0 0 auto; width: 34px; height: 34px; border: 1px solid #e2e8f0; border-radius: 6px;
  background: white; cursor: pointer; font-size: 12px;
}
.ap-new { flex: 0 0 auto; height: 34px; padding: 0 10px; border: 1px solid #e2e8f0; border-radius: 6px; background: white; font: inherit; font-size: 12px; font-weight: 600; cursor: pointer; }
.ap-preview:hover, .ap-new:hover { border-color: #6366f1; color: #6366f1; }
.ap-hint, .ap-warn { font-size: 11px; color: #64748b; }
.ap-warn { color: #b45309; }
</style>
