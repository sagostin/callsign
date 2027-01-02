<template>
  <div class="mg">
    <span>{{ own ? 'Its own greeting' : 'The standard greeting' }}</span>
    <div class="mg-actions">
      <button v-if="own" type="button" class="btn-secondary btn-sm" :disabled="busy" @click="play">{{ playing ? 'Stop' : 'Play' }}</button>
      <button v-if="mayChange" type="button" class="btn-secondary btn-sm" :disabled="busy" @click="making = true">New greeting</button>
      <button v-if="own && mayChange" type="button" class="btn-secondary btn-sm" :disabled="busy" @click="reset">Use the standard one</button>
    </div>
    <RecordingDialog v-if="making" :api="audioAPI" :title="`Greeting for mailbox ${ext}`" :send="send"
      placeholder="Hello, you've reached Jane Doe. I can't take your call right now. Please leave a message after the tone."
      @saved="saved" @close="making = false" />
  </div>
</template>

<script setup>
// What a mailbox's callers hear before the beep: the standard greeting, or
// its own from text, the microphone or a file.
import { inject, onBeforeUnmount, ref, watch } from 'vue'
import RecordingDialog from '@/components/audio/RecordingDialog.vue'
import { audioAPI, voicemailAPI } from '@/services/api'
import { can } from '@/services/access'

const props = defineProps({ ext: { type: [String, Number], required: true } })
const toast = inject('toast', null)
const mayChange = can('voicemail', 'manage')
const own = ref(false)
const busy = ref(false)
const making = ref(false)
const playing = ref(false)

let player = null
let url = ''
function stop() {
  player?.pause()
  player = null
  if (url) URL.revokeObjectURL(url)
  url = ''
  playing.value = false
}
onBeforeUnmount(stop)

watch(() => props.ext, async (ext) => {
  stop()
  try {
    const res = await voicemailAPI.getBox(ext)
    if (ext === props.ext) own.value = !!res.data?.greeting_path
  } catch { own.value = false /* no mailbox yet */ }
}, { immediate: true })

async function play() {
  if (playing.value) return stop()
  playing.value = true
  try {
    const { data } = await voicemailAPI.greeting(props.ext)
    if (!playing.value) return
    url = URL.createObjectURL(data)
    player = new Audio(url)
    player.onended = stop
    await player.play()
  } catch {
    if (!playing.value) return
    stop()
    toast?.error("The greeting couldn't be played")
  }
}

const send = ({ spoken, file }) => (spoken ? voicemailAPI.speakGreeting(props.ext, spoken) : voicemailAPI.uploadGreeting(props.ext, file))
function saved() {
  stop()
  making.value = false
  own.value = true
  toast?.success('Callers hear the new greeting')
}

async function reset() {
  stop()
  busy.value = true
  try {
    await voicemailAPI.resetGreeting(props.ext)
    own.value = false
    toast?.success('Callers hear the standard greeting')
  } catch (e) {
    toast?.error(e.message, "The greeting couldn't be changed")
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.mg { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px 16px; padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); }
.mg-actions { display: flex; flex-wrap: wrap; gap: 6px; }
</style>
