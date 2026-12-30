<template>
  <p class="text-muted text-sm intro">{{ system
    ? "What callers hear while they wait. Tenants can use these playlists, and hear the one you choose here unless they choose or upload their own."
    : 'What callers hear while they wait. Make playlists of your own, or use the shared ones from your provider.' }} Tracks play one after the other, over and over.</p>

  <p v-if="error" class="text-bad text-sm" role="alert">{{ error }} <button type="button" class="btn-link" @click="load">Try again</button></p>
  <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
  <template v-else>
    <div class="panel hold">
      <label for="hold-default">Callers on hold hear</label>
      <select id="hold-default" class="input-field" v-model="wanted" :disabled="def.locked || busyDefault">
        <option v-if="!system" value="">{{ `Your provider's choice (${label(def.inherited)})` }}</option>
        <option v-for="o in options" :key="o.value" :value="o.value">{{ o.label }}</option>
      </select>
      <button v-if="wanted !== chosen" type="button" class="btn-primary" :disabled="busyDefault" @click="setDefault">{{ busyDefault ? 'Saving…' : 'Save' }}</button>
      <p class="text-muted text-sm">
        <template v-if="def.locked">Your provider chose this for everyone.</template>
        <template v-else>Extensions, extension profiles, queues and conferences can have music of their own.</template>
      </p>
    </div>

    <form class="bar new" @submit.prevent="create">
      <input v-model="newName" class="input-field search" aria-label="Name of the new playlist" placeholder="New playlist, such as Quiet piano">
      <button type="submit" class="btn-primary" :disabled="!newName.trim() || creating">Add playlist</button>
    </form>

    <section v-for="p in list" :key="id(p)" class="panel playlist" :aria-label="p.name">
      <header>
        <h3>{{ p.name }}</h3>
        <span v-if="!system" class="tag" :class="{ shared: p.shared }">{{ p.shared ? 'Shared' : 'Yours' }}</span>
        <StatusBadge v-if="p.plays" status="Callers hear this" type="success" />
        <span v-if="!p.shared && p.key !== '_main'" class="tools">
          <button type="button" class="btn-link" :aria-label="`Rename ${p.name}`" @click="rename(p)">Rename</button>
          <button type="button" class="btn-link text-bad" :aria-label="`Delete playlist ${p.name}`" @click="remove(p)">Delete</button>
        </span>
      </header>
      <ul v-if="p.tracks?.length">
        <li v-for="t in p.tracks" :key="t.name">
          <span class="track">{{ t.name }}</span>
          <span class="text-muted text-sm len">{{ clock(t.seconds) }}</span>
          <button type="button" class="btn-link" :aria-label="`${playing === trackKey(p, t) ? 'Stop' : 'Play'} ${t.name}`" @click="play(p, t)">{{ playing === trackKey(p, t) ? 'Stop' : 'Play' }}</button>
          <button v-if="!p.shared" type="button" class="btn-link text-bad" :aria-label="`Delete ${t.name}`" @click="removeTrack(p, t)">Delete</button>
        </li>
      </ul>
      <p v-else class="text-muted text-sm">No tracks yet, so nothing can play it.</p>
      <AudioDrop v-if="!p.shared" multiple button="Add tracks" :busy="adding[id(p)] || ''" @files="(f) => add(p, f)" />
    </section>
  </template>
</template>

<script setup>
import { computed, inject, onMounted, reactive, ref, watch } from 'vue'
import StatusBadge from '@/components/common/StatusBadge.vue'
import AudioDrop from './AudioDrop.vue'
import { askFirst, askText } from '@/composables/useAsk'
import { clock, tooBig, useAudioPlayer } from '@/composables/useAudioPlayer'

const props = defineProps({
  api: { type: Object, required: true },
  system: { type: Boolean, default: false },
})
const toast = inject('toast', null)
const { playing, toggle, stop } = useAudioPlayer()

const list = ref([])
const def = ref({ options: [] })
const loading = ref(true)
const error = ref('')
const newName = ref('')
const creating = ref(false)
const busyDefault = ref(false)
const adding = reactive({}) // playlist → what's going on

const id = (p) => `${p.shared ? 's' : 'o'}-${p.key}`
const trackKey = (p, t) => `${id(p)}/${t.name}`

const load = async () => {
  try {
    const res = await props.api.playlists()
    list.value = res.data || []
    def.value = res._meta?.default || { options: [] }
    error.value = ''
  } catch (e) {
    error.value = e.message || "The music couldn't be loaded."
  } finally {
    loading.value = false
  }
}
onMounted(load)

const all = computed(() => def.value.options || [])
// "Automatic" isn't offered twice.
const options = computed(() => all.value.filter((o) => props.system || o.value !== 'auto' || def.value.inherited !== 'auto' || def.value.own === 'auto'))
const label = (v) => all.value.find((o) => o.value === v)?.label || 'the usual music'
const chosen = computed(() => {
  const d = def.value
  if (d.locked) return d.inherited
  return d.own ?? (props.system ? d.inherited : '')
})

const wanted = ref('')
watch(chosen, (v) => { wanted.value = v }, { immediate: true })
const setDefault = async () => {
  busyDefault.value = true
  try {
    await props.api.setDefault(wanted.value || null)
    toast?.success('Callers on hold hear it from the next call')
  } catch (err) {
    toast?.error(err.message, "It couldn't be saved")
  } finally {
    busyDefault.value = false
  }
  load()
}

const run = async (work, done, failed) => {
  try {
    await work()
    if (done) toast?.success(done)
    return true
  } catch (e) {
    toast?.error(e.message, failed)
    return false
  } finally {
    await load()
  }
}

const create = async () => {
  creating.value = true
  if (await run(() => props.api.addPlaylist(newName.value.trim()), 'Playlist added. Now add its tracks', "The playlist couldn't be added")) newName.value = ''
  creating.value = false
}
const rename = async (p) => {
  const name = await askText(`Rename "${p.name}"`, 'New name', 'Rename')
  if (name) await run(() => props.api.renamePlaylist(p.key, name), 'Playlist renamed', "The playlist couldn't be renamed")
}
const remove = async (p) => {
  const n = p.tracks?.length || 0
  if (!(await askFirst(`Delete the playlist "${p.name}"? ${n ? `Its ${n === 1 ? 'track goes' : `${n} tracks go`} too. ` : ''}This can't be undone.`, 'Delete'))) return
  stop()
  await run(() => props.api.removePlaylist(p.key), 'Playlist deleted', "The playlist couldn't be deleted")
}

const add = async (p, files) => {
  const at = id(p)
  const failed = []
  let done = 0
  for (const [i, f] of files.entries()) {
    adding[at] = files.length > 1 ? `Adding ${i + 1} of ${files.length}…` : 'Adding…'
    const big = tooBig(f)
    if (big) { failed.push(big); continue }
    try {
      await props.api.addTrack(p.key, f)
      done++
    } catch (e) {
      failed.push(`${f.name}: ${e.message}`)
    }
  }
  delete adding[at]
  if (done) toast?.success(done === 1 ? 'Track added' : `${done} tracks added`)
  for (const m of failed) toast?.error(m, "A track wasn't added")
  load()
}
const play = (p, t) => toggle(trackKey(p, t), props.api.trackPath(p.key), { name: t.name, ...(p.shared ? { shared: 1 } : {}) })
const removeTrack = async (p, t) => {
  if (!(await askFirst(`Delete "${t.name}" from ${p.name}? This can't be undone.`, 'Delete'))) return
  stop()
  await run(() => props.api.removeTrack(p.key, t.name), 'Track deleted', "The track couldn't be deleted")
}
</script>

<style scoped src="./audio.css"></style>
<style scoped>
.hold { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; margin-bottom: 16px; }
.hold label { font-weight: 600; font-size: var(--text-sm); }
.hold select { flex: 0 1 560px; min-width: 0; }
.hold p { flex-basis: 100%; margin: 0; }
.new .btn-primary { margin-left: 0; }
.playlist { margin-bottom: 16px; }
.playlist header { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 10px; margin-bottom: 8px; }
.playlist h3 { margin: 0; font-size: 16px; overflow-wrap: anywhere; }
.tools { margin-left: auto; }
.playlist ul { list-style: none; margin: 0 0 14px; padding: 0; }
.playlist li { display: flex; align-items: center; gap: 4px; padding: 6px 0; border-bottom: 1px solid var(--border-light, #eef2f7); font-size: var(--text-sm); }
.track { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.len { min-width: 44px; text-align: right; font-variant-numeric: tabular-nums; }
.playlist li .btn-link { margin-left: 10px; }
</style>
