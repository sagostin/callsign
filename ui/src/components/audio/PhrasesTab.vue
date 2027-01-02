<template>
  <p class="text-muted text-sm intro">{{ system
    ? 'Messages made of several pieces, for every tenant to use. Tenants hear them and choose them, and can\'t change them.'
    : 'One message made of several pieces: recordings, text read by a voice, and values from the call, such as "You are caller 3 in line". Choose a phrase wherever you\'d choose a recording.' }}</p>

  <PhraseForm v-if="form" :key="form.id || 'new'" :api="api" :system="system" :phrase="form.id ? form : null" @saved="saved" @close="form = null" />

  <div class="listing">
    <div class="bar">
      <input v-model="search" type="search" class="input-field search" placeholder="Search phrases…" aria-label="Search phrases">
      <button v-if="!form" type="button" class="btn-primary" @click="form = {}">Add phrase</button>
    </div>
    <p v-if="error" class="text-bad text-sm" role="alert">{{ error }} <button type="button" class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <p v-else-if="!shown.length" class="text-muted text-sm">{{ list.length ? 'No phrases match.' : 'There are no phrases yet.' }}</p>
    <DataTable v-else :columns="columns" :data="shown" actions>
      <template #name="{ row }">
        <span class="stack">
          <span class="name">{{ row.name }}</span>
          <span v-if="row.description" class="text-muted text-xs">{{ row.description }}</span>
          <span class="text-muted text-xs says">{{ describe(row) }}</span>
        </span>
      </template>
      <template #whose="{ row }"><span class="tag" :class="{ shared: row.shared }">{{ row.shared ? 'Shared' : 'Yours' }}</span></template>
      <template #actions="{ row }">
        <ListenButton class="row-listen" :aria-label="`Listen to ${row.name}`" :make="() => api.listenPhrase(row.pieces)" />
        <template v-if="!row.shared">
          <button type="button" class="btn-link" :aria-label="`Edit ${row.name}`" @click="edit(row)">Edit</button>
          <button type="button" class="btn-link text-bad" :aria-label="`Delete ${row.name}`" @click="remove(row)">Delete</button>
        </template>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { computed, inject, onMounted, provide, ref } from 'vue'
import DataTable from '@/components/common/DataTable.vue'
import ListenButton from './ListenButton.vue'
import PhraseForm from './PhraseForm.vue'
import { describePieces } from './phrases'
import { askFirst } from '@/composables/useAsk'
import { usePlayableAudio } from '@/composables/usePlayableAudio'

const props = defineProps({
  api: { type: Object, required: true },
  system: { type: Boolean, default: false },
})
const toast = inject('toast', null)
const { audio, loadAudio } = usePlayableAudio({ system: props.system })
const voices = ref({ voices: [], providers: [], default: '' })
provide('flowVoices', voices)

const list = ref([])
const loading = ref(true)
const error = ref('')
const search = ref('')
const form = ref(null)

const columns = [
  { key: 'name', label: 'Phrase' },
  ...(props.system ? [] : [{ key: 'whose', label: 'Whose', width: '110px' }]),
]
const soundName = (ref) => audio.library.find((f) => f.path === ref)?.name || audio.recordings.find((r) => `recording:${r.id}` === ref)?.name || (/_stream:/.test(ref) ? 'tone' : ref.split('/').pop())
const describe = (p) => describePieces(p.pieces, soundName)

const load = async () => {
  try {
    list.value = (await props.api.phrases()).data || []
    error.value = ''
  } catch (e) {
    error.value = e.message || "The phrases couldn't be loaded."
  } finally {
    loading.value = false
  }
}
onMounted(async () => {
  load()
  loadAudio()
  try {
    const res = await props.api.voices()
    voices.value = { voices: res.data || [], providers: res._meta?.providers || [], default: props.system ? '' : res._meta?.default || '', spoken: res._meta?.spoken }
  } catch { /* the company's voice can still be used */ }
})

const shown = computed(() => {
  const w = search.value.trim().toLowerCase()
  return w ? list.value.filter((p) => `${p.name} ${p.description} ${describe(p)}`.toLowerCase().includes(w)) : list.value
})
const saved = () => { form.value = null; load() }
const edit = (p) => {
  form.value = p
  window.scrollTo({ top: 0, behavior: 'smooth' })
}
const remove = async (p) => {
  if (!(await askFirst(`Delete "${p.name}"? This can't be undone.`, 'Delete'))) return
  try {
    await props.api.removePhrase(p.id)
    if (form.value?.id === p.id) form.value = null
    toast?.success('Phrase deleted')
  } catch (e) {
    toast?.error(e.message, "The phrase couldn't be deleted")
  }
  load()
}
</script>

<style scoped src="./audio.css"></style>
<style scoped>
.says { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.row-listen { font-size: var(--text-xs); font-weight: 500; }
</style>
