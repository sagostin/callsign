<template>
  <button type="button" class="listen" :aria-pressed="!!state" @click="toggle">
    {{ state === 'making' ? 'Making it…' : state === 'playing' ? 'Stop' : 'Listen' }}
  </button>
</template>

<script setup>
// Plays text as callers will hear it.
import { inject, onBeforeUnmount, ref, watch } from 'vue'
import { audioAPI, sharedAudioAPI } from '@/services/api'
import { mediaMessage } from '@/services/media'

const props = defineProps({
  voice: { type: String, default: '' }, // '' = the company's
  text: { type: String, default: '' }, // '' = a sample sentence
  system: { type: Boolean, default: false }, // for every tenant
  make: { type: Function, default: null }, // gets other audio to play
})
const toast = inject('toast', null)
const state = ref('') // making | playing
let player = null
let url = ''
let turn = 0

const stop = () => {
  turn++
  player?.pause()
  player = null
  if (url) URL.revokeObjectURL(url)
  url = ''
  state.value = ''
}

const toggle = async () => {
  if (state.value) return stop()
  const mine = ++turn
  state.value = 'making'
  try {
    const { data } = await (props.make ? props.make() : (props.system ? sharedAudioAPI : audioAPI).listen(props.voice, props.text))
    if (mine !== turn) return
    url = URL.createObjectURL(data)
    player = new Audio(url)
    player.onended = stop
    state.value = 'playing'
    await player.play()
  } catch (e) {
    if (mine !== turn) return
    stop()
    toast?.error((await mediaMessage(e)) || 'Try again in a moment', "It couldn't be played")
  }
}

watch(() => [props.voice, props.text], stop)
onBeforeUnmount(stop)
</script>

<style scoped>
.listen { flex: 0 0 auto; align-self: flex-start; background: none; border: none; padding: 4px 0; color: var(--primary-color); font: inherit; font-size: 12px; font-weight: 600; cursor: pointer; }
.listen:hover { text-decoration: underline; }
</style>
