<template>
  <p class="text-muted text-sm intro">{{ system
    ? "Recordings every tenant can use in its menus, queues and announcements. Tenants hear them and choose them, and can't change them."
    : 'Greetings and announcements for your menus, queues and call rules. Shared ones come from your provider: you can use them, not change them.' }}</p>

  <RecordingForm v-if="form" start="text" :key="form.id || 'new'" :api="api" :recording="form.id ? form : null" @saved="saved" @close="close" />

  <div class="listing">
    <div class="bar">
      <input v-model="search" type="search" class="input-field search" placeholder="Search recordings…" aria-label="Search recordings">
      <button v-if="!form" type="button" class="btn-primary" @click="form = {}">Add recording</button>
    </div>
    <p v-if="error" class="text-bad text-sm" role="alert">{{ error }} <button type="button" class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <p v-else-if="!shown.length" class="text-muted text-sm">{{ list.length ? 'No recordings match.' : 'There are no recordings yet. Upload one, record it here, or have a voice read your text.' }}</p>
    <DataTable v-else :columns="columns" :data="shown" actions>
      <template #name="{ row }">
        <span class="stack">
          <span class="name">{{ row.name }}</span>
          <span v-if="row.description" class="text-muted text-xs">{{ row.description }}</span>
          <span v-if="row.text" class="text-muted text-xs says" :title="row.text">“{{ row.text }}”</span>
          <span v-if="row.status === 'failed'" class="text-bad text-xs">{{ row.path ? "The new version couldn't be made, so the old one still plays" : "It couldn't be made" }}: {{ row.error }}</span>
        </span>
      </template>
      <template #seconds="{ row }">
        <span v-if="row.status === 'making'" role="status">Being made…</span>
        <span v-else>{{ clock(row.seconds) || '—' }}</span>
      </template>
      <template #whose="{ row }"><span class="tag" :class="{ shared: row.shared }">{{ row.shared ? 'Shared' : 'Yours' }}</span></template>
      <template #actions="{ row }">
        <button v-if="row.path" type="button" class="btn-link" :aria-label="`${playing === key(row) ? 'Stop' : 'Play'} ${row.name}`" @click="toggle(key(row), api.streamPath(row.id))">{{ playing === key(row) ? 'Stop' : 'Play' }}</button>
        <button v-if="row.path" type="button" class="btn-link" :aria-label="`Download ${row.name}`" @click="download(row)">Download</button>
        <template v-if="!row.shared">
          <button type="button" class="btn-link" :disabled="row.status === 'making'" :aria-label="`Edit ${row.name}`" @click="edit(row)">Edit</button>
          <button type="button" class="btn-link text-bad" :aria-label="`Delete ${row.name}`" @click="remove(row)">Delete</button>
        </template>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { computed, inject, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import DataTable from '@/components/common/DataTable.vue'
import RecordingForm from './RecordingForm.vue'
import { askFirst } from '@/composables/useAsk'
import { clock, useAudioPlayer } from '@/composables/useAudioPlayer'
import { downloadMedia } from '@/services/media'

const props = defineProps({
  api: { type: Object, required: true },
  system: { type: Boolean, default: false },
  adding: { type: Boolean, default: false }, // open the form at once
})
const toast = inject('toast', null)
const route = useRoute()
const router = useRouter()
const { playing, toggle, stop } = useAudioPlayer()

const list = ref([])
const loading = ref(true)
const error = ref('')
const search = ref('')
const form = ref(props.adding ? {} : null)
let timer = null
let gone = false

const columns = [
  { key: 'name', label: 'Recording' },
  { key: 'seconds', label: 'Length', width: '120px' },
  ...(props.system ? [] : [{ key: 'whose', label: 'Whose', width: '110px' }]),
]
const key = (r) => `rec-${r.id}`

const load = async () => {
  clearTimeout(timer)
  try {
    const { data } = await props.api.list()
    list.value = data || []
    error.value = ''
  } catch (e) {
    error.value = e.message || "The recordings couldn't be loaded."
  } finally {
    loading.value = false
  }
  // A voice is reading: look again soon.
  if (!gone && list.value.some((r) => r.status === 'making')) timer = setTimeout(load, 2000)
}
onMounted(load)
onBeforeUnmount(() => { gone = true; clearTimeout(timer) })

const shown = computed(() => {
  const w = search.value.trim().toLowerCase()
  return w ? list.value.filter((r) => `${r.name} ${r.description} ${r.text || ''}`.toLowerCase().includes(w)) : list.value
})

// "+ Recording" at the top of the page, while this one is open
watch(() => props.adding, (now) => { if (now && !form.value) form.value = {} })
const close = () => {
  form.value = null
  if (route.query.add) router.replace({ query: { tab: 'recordings' } })
}
const saved = () => { close(); stop(); load() }
const edit = (r) => {
  form.value = r
  window.scrollTo({ top: 0, behavior: 'smooth' })
}
const download = async (r) => {
  try {
    await downloadMedia(props.api.streamPath(r.id), { download: true }, `${r.name}.wav`)
  } catch (e) {
    toast?.error(e.message, "It couldn't be downloaded")
  }
}
const remove = async (r) => {
  if (!(await askFirst(`Delete "${r.name}"? This can't be undone.`, 'Delete'))) return
  try {
    stop()
    await props.api.remove(r.id)
    if (form.value?.id === r.id) form.value = null
    toast?.success('Recording deleted')
  } catch (e) {
    toast?.error(e.message, "The recording couldn't be deleted")
  }
  load()
}
</script>

<style scoped src="./audio.css"></style>
<style scoped>
.says { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
</style>
