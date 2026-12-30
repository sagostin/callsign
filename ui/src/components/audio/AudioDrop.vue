<template>
  <!-- Files are dropped here, or chosen with the button. -->
  <div class="drop" :class="{ over }" @dragenter.prevent="over = true" @dragover.prevent="over = true" @dragleave.self="over = false" @drop.prevent="onDrop">
    <input ref="input" type="file" class="file" accept="audio/*,.wav,.mp3,.m4a,.ogg,.flac,.aac,.wma" :multiple="multiple" tabindex="-1" aria-hidden="true" @change="onPick">
    <button type="button" class="btn-secondary" :disabled="!!busy" @click="input.click()">{{ busy || button }}</button>
    <span class="text-muted text-sm">{{ picked || `or drop ${multiple ? 'them' : 'it'} here. MP3, WAV, M4A and other common formats, up to ${MAX_AUDIO_MB} MB${multiple ? ' each' : ''}.` }}</span>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { MAX_AUDIO_MB } from '@/composables/useAudioPlayer'

const props = defineProps({
  multiple: { type: Boolean, default: false },
  button: { type: String, default: 'Choose a file' },
  busy: { type: String, default: '' },   // what it's doing, while it is
  picked: { type: String, default: '' }, // the file chosen, when it waits for Save
})
const emit = defineEmits(['files'])
const input = ref(null)
const over = ref(false)

const send = (list) => {
  const files = [...(list || [])]
  if (files.length && !props.busy) emit('files', props.multiple ? files : files.slice(0, 1))
}
const onPick = (e) => {
  send(e.target.files)
  e.target.value = '' // so the same file can be chosen again
}
const onDrop = (e) => {
  over.value = false
  send(e.dataTransfer?.files)
}
</script>

<style scoped>
.drop { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; padding: 14px; border: 1px dashed var(--border-color); border-radius: var(--radius-md); background: var(--bg-app, #f8fafc); }
.drop.over { border-color: var(--primary-color); background: #eef2ff; }
.drop span { flex: 1 1 200px; min-width: 0; overflow-wrap: anywhere; }
.file { display: none; }
</style>
