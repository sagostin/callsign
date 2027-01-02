<template>
  <div class="ug">
    <div class="ug-head">
      <div>
        <h2>Voicemail greetings</h2>
        <p class="ug-muted">What callers hear before they leave you a message. Type it and a voice reads it, or call *97 to record your own.</p>
      </div>
      <button v-if="!form" type="button" class="btn-primary" @click="edit(null)">New greeting</button>
    </div>

    <form v-if="form" class="ug-card ug-form" @submit.prevent="save(true)">
      <h3>{{ form.id ? `Edit "${form.was}"` : 'New greeting' }}</h3>
      <FormField label="Name" for="ug-name" optional>
        <input id="ug-name" v-model="form.name" class="ug-input" placeholder="Everyday, Away this week…">
      </FormField>
      <SpokenText ref="reader" v-model="form.speech" :api="userGreetingsAPI" :error="errors.text"
        placeholder="Hi, you've reached Jane Doe. I can't take your call right now. Please leave a message after the tone and I'll call you back." />
      <p v-if="problem" class="ug-bad" role="alert">{{ problem }}</p>
      <div class="ug-buttons">
        <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Making it…' : 'Save and use' }}</button>
        <button v-if="!form.active" type="button" class="btn-secondary" :disabled="saving" @click="save(false)">Save for later</button>
        <button type="button" class="btn-secondary" :disabled="saving" @click="cancel">Cancel</button>
      </div>
    </form>

    <p v-if="loadError" class="ug-bad" role="alert">Your greetings couldn't be loaded: {{ loadError }}</p>
    <p v-else-if="loaded && !greetings.length && !form" class="ug-card ug-muted">You haven't made a greeting yet.</p>
    <ul v-else class="ug-list">
      <li v-for="g in greetings" :key="g.id" class="ug-card">
        <div class="ug-info">
          <div class="ug-name">{{ g.name }} <span v-if="g.active" class="badge badge-good">In use</span></div>
          <p class="ug-text">{{ g.script_text }}</p>
          <p v-if="g.status === 'error'" class="ug-bad">It couldn't be made: {{ g.error || 'edit it and try again' }}</p>
          <p v-else-if="g.duration" class="ug-muted">{{ clock(g.duration) }}</p>
        </div>
        <div class="ug-actions">
          <button type="button" class="btn-secondary btn-sm" :disabled="g.status !== 'ready'" @click="play(g)">{{ playing === g.id ? 'Stop' : 'Play' }}</button>
          <button v-if="!g.active" type="button" class="btn-secondary btn-sm" :disabled="g.status !== 'ready'" @click="use(g)">Use</button>
          <button type="button" class="btn-secondary btn-sm" @click="edit(g)">Edit</button>
          <button type="button" class="btn-secondary btn-sm ug-delete" @click="remove(g)">Delete</button>
        </div>
      </li>
    </ul>
  </div>
</template>

<script setup>
import { inject, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import SpokenText from '@/components/audio/SpokenText.vue'
import { askFirst, askLeave } from '@/composables/useAsk'
import { useFormErrors, useUnsavedChanges } from '@/composables/useForm'
import { clock } from '@/composables/useAudioPlayer'
import { fetchMediaBlob } from '@/services/media'
import { userGreetingsAPI } from '@/services/api'

const toast = inject('toast', null)
const greetings = ref([])
const loaded = ref(false)
const loadError = ref('')
const form = ref(null)
const reader = ref(null)
const saving = ref(false)
const problem = ref('')

const load = async () => {
  try {
    greetings.value = (await userGreetingsAPI.list()).data || []
    loadError.value = ''
    loaded.value = true
  } catch (e) {
    loadError.value = e.message || 'try again in a moment'
  }
}
onMounted(load)

const { dirty, markClean } = useUnsavedChanges(() => form.value && [form.value.id, form.value.name, form.value.speech.text, form.value.speech.speed])
const { errors, validate, reset } = useFormErrors(() => ({ text: form.value ? reader.value?.problem || '' : '' }))

const edit = async (g) => {
  if (dirty.value && !(await askLeave())) return
  stop()
  problem.value = ''
  reset()
  form.value = null
  await nextTick()
  const voice = !g ? '' : g.profile_id ? `profile:${g.profile_id}|${g.voice_id === 'default' ? '' : g.voice_id}` : `flite|${g.voice_id === 'default' ? 'slt' : g.voice_id}`
  form.value = { id: g?.id, was: g?.name, active: g?.active, name: g?.name || '', speech: { text: g?.script_text || '', voice, speed: g?.speed || 1 } }
  markClean()
  window.scrollTo?.({ top: 0 })
}
const close = () => { form.value = null; markClean() }
const cancel = async () => { if (!dirty.value || await askLeave()) close() }

const save = async (andUse) => {
  if (saving.value || !validate()) return
  saving.value = true
  problem.value = ''
  const { text, ...voice } = reader.value.body()
  const data = { ...voice, script_text: text, name: form.value.name.trim() || text.split(/\s+/).slice(0, 5).join(' ') }
  try {
    const res = await (form.value.id ? userGreetingsAPI.update(form.value.id, { ...data, regenerate: true }) : userGreetingsAPI.create({ ...data, use: andUse }))
    const g = res.data
    form.value.id = g.id // trying again changes this one
    if (g.status === 'error') throw new Error(g.error || 'try again in a moment')
    if (andUse && !form.value.active && !res._meta?.active) await userGreetingsAPI.activate(g.id)
    toast?.success(andUse || form.value.active ? 'Callers hear the new greeting' : 'Greeting saved')
    close()
  } catch (e) {
    problem.value = `The greeting couldn't be made: ${e.message || 'try again in a moment'}`
  } finally {
    saving.value = false
    load()
  }
}

const use = async (g) => {
  try {
    await userGreetingsAPI.activate(g.id)
    toast?.success(`Callers now hear "${g.name}"`)
    load()
  } catch (e) {
    toast?.error(e.message, "The greeting couldn't be used")
  }
}

const remove = async (g) => {
  if (!(await askFirst(`Delete "${g.name}"?${g.active ? ' Callers will hear the standard greeting.' : ''}`, 'Delete'))) return
  try {
    await userGreetingsAPI.delete(g.id)
    if (playing.value === g.id) stop()
    if (form.value?.id === g.id) close()
    load()
  } catch (e) {
    toast?.error(e.message, "The greeting couldn't be deleted")
  }
}

const playing = ref(0)
let player = null
let url = ''
function stop() {
  player?.pause()
  player = null
  if (url) URL.revokeObjectURL(url)
  url = ''
  playing.value = 0
}
onBeforeUnmount(stop)
const play = async (g) => {
  const same = playing.value === g.id
  stop()
  if (same) return
  playing.value = g.id
  try {
    const blob = await fetchMediaBlob(`/user/greetings/${g.id}/stream`)
    if (playing.value !== g.id) return
    url = URL.createObjectURL(blob)
    player = new Audio(url)
    player.onended = stop
    await player.play()
  } catch (e) {
    if (playing.value !== g.id) return
    stop()
    toast?.error(e.message, "The greeting couldn't be played")
  }
}
</script>

<style scoped>
.ug { max-width: 760px; margin: 0 auto; }
.ug-head { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 12px 20px; margin-bottom: 20px; }
.ug-head > div { flex: 1 1 320px; }
.ug-head h2 { margin: 0 0 4px; }
.ug-muted { margin: 0; font-size: var(--text-sm); color: var(--text-muted); }
.ug-card { padding: 16px 18px; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: white; }
.ug-form { display: flex; flex-direction: column; gap: 14px; margin-bottom: 20px; }
.ug-form h3 { margin: 0; font-size: 16px; overflow-wrap: anywhere; }
.ug-input { width: 100%; padding: 8px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font: inherit; font-size: var(--text-sm); background: white; box-sizing: border-box; }
.ug-buttons, .ug-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.ug-list { display: flex; flex-direction: column; gap: 10px; margin: 0; padding: 0; list-style: none; }
.ug-list .ug-card { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px 20px; }
.ug-info { flex: 1 1 300px; min-width: 0; }
.ug-name { font-weight: 600; overflow-wrap: anywhere; }
.ug-text { display: -webkit-box; margin: 4px 0; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; font-size: var(--text-sm); overflow-wrap: anywhere; }
.ug-bad { margin: 0; font-size: var(--text-sm); color: var(--status-bad); overflow-wrap: anywhere; }
.ug-delete { color: var(--status-bad); }
</style>
