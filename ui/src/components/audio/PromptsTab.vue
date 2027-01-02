<template>
  <p class="text-muted text-sm intro">{{ system
    ? 'The phrases the phone system says by itself, such as "Please enter your PIN". Replace one and every tenant hears yours, except those that have replaced it themselves.'
    : 'The phrases the phone system says by itself, such as "Please enter your PIN". Replace one and only your callers hear yours.' }}</p>

  <div class="listing">
    <div class="bar">
      <input v-model="search" type="search" class="input-field search" placeholder="Search prompts, such as password…" aria-label="Search prompts">
      <select v-model="group" class="input-field" aria-label="Show">
        <option value="">All prompts ({{ list.length }})</option>
        <option value="*">Replaced ({{ list.filter((p) => p.replaced).length }})</option>
        <option v-for="g in groups" :key="g" :value="g">{{ g }}</option>
      </select>
      <select v-if="packs.length > 1" v-model="pack" class="input-field" aria-label="Voice" @change="load">
        <option v-for="p in packs" :key="p.value" :value="p.value">{{ p.label }}</option>
      </select>
    </div>
    <p v-if="error" class="text-bad text-sm" role="alert">{{ error }} <button type="button" class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <p v-else-if="!shown.length" class="text-muted text-sm">{{ list.length ? 'No prompts match.' : 'No sounds are installed on the phone system.' }}</p>
    <template v-else>
      <DataTable :columns="columns" :data="page" actions>
        <template #name="{ row }">
          <span class="stack"><span class="name">{{ row.name }}</span><span class="text-muted text-xs file">{{ row.path }}</span></span>
        </template>
        <template #replaced="{ row }">
          <span v-if="row.replaced" class="tag" :class="{ shared: !mine(row) }">{{ mine(row) ? 'By you' : 'By your provider' }}</span>
          <span v-else class="text-muted">Original</span>
        </template>
        <template #actions="{ row }">
          <button type="button" class="btn-link" :aria-label="`${playing === row.path ? 'Stop' : 'Play'} ${row.name}`" @click="toggle(row.path, api.promptPath, { pack, path: row.path })">{{ playing === row.path ? 'Stop' : 'Play' }}</button>
          <button type="button" class="btn-link" :disabled="busy === row.path" :aria-label="`Replace ${row.name}`" @click="open(row)">{{ busy === row.path ? 'Replacing…' : 'Replace' }}</button>
          <button v-if="mine(row)" type="button" class="btn-link" :aria-label="`Restore the original of ${row.name}`" @click="restore(row)">Restore original</button>
        </template>
      </DataTable>
      <p v-if="shown.length > page.length" class="more"><button type="button" class="btn-secondary" @click="count += 50">Show more ({{ shown.length - page.length }} left)</button></p>
    </template>
  </div>

  <dialog ref="box" class="replace" aria-labelledby="replace-title" @close="target = null">
    <form v-if="target" @submit.prevent="replace">
      <h2 id="replace-title">Replace "{{ target.name }}"</h2>
      <p class="text-muted text-sm">{{ system ? 'Every tenant hears it from the next call.' : 'Your callers hear it from the next call.' }} You can restore the original at any time.</p>
      <AudioDrop :picked="audio?.name || ''" @files="([f]) => pick(f)" />
      <p class="text-muted text-sm or">or record it now</p>
      <AudioRecorder @record-complete="recorded" />
      <div class="buttons">
        <button type="button" class="btn-secondary" @click="box.close()">Cancel</button>
        <button type="submit" class="btn-primary" :disabled="!audio || !!busy">{{ busy ? 'Replacing…' : 'Replace' }}</button>
      </div>
    </form>
  </dialog>
</template>

<script setup>
import { computed, inject, nextTick, onMounted, ref, watch } from 'vue'
import DataTable from '@/components/common/DataTable.vue'
import AudioRecorder from '@/components/common/AudioRecorder.vue'
import AudioDrop from './AudioDrop.vue'
import { askFirst } from '@/composables/useAsk'
import { tooBig, useAudioPlayer } from '@/composables/useAudioPlayer'

const props = defineProps({
  api: { type: Object, required: true },
  system: { type: Boolean, default: false },
})
const toast = inject('toast', null)
const { playing, toggle, stop } = useAudioPlayer()

const list = ref([])
const packs = ref([])
// Here, as a template can't reach File.
const recorded = (blob) => { audio.value = new File([blob], 'Your recording') }
const pack = ref('')
const loading = ref(true)
const error = ref('')
const search = ref('')
const group = ref('')
const count = ref(50)
const busy = ref('')
const box = ref(null)
const target = ref(null)
const audio = ref(null)

const columns = [
  { key: 'name', label: 'Prompt' },
  { key: 'group', label: 'Used for', width: '170px' },
  { key: 'replaced', label: 'Replaced', width: '150px' },
]

const load = async () => {
  try {
    const res = await props.api.prompts(pack.value || undefined)
    list.value = res.data || []
    packs.value = res._meta?.packs || []
    pack.value = res._meta?.pack || ''
    error.value = ''
  } catch (e) {
    error.value = e.message || "The prompts couldn't be loaded."
  } finally {
    loading.value = false
  }
}
onMounted(load)
watch([search, group, pack], () => { count.value = 50 })

const groups = computed(() => [...new Set(list.value.map((p) => p.group))])
const shown = computed(() => {
  const words = search.value.toLowerCase().split(/\s+/).filter(Boolean)
  return list.value.filter((p) => {
    if (group.value === '*' ? !p.replaced : group.value && p.group !== group.value) return false
    const all = `${p.name} ${p.path}`.toLowerCase()
    return words.every((w) => all.includes(w))
  })
})
const page = computed(() => shown.value.slice(0, count.value))
const mine = (p) => p.replaced === (props.system ? 'system' : 'tenant')

const open = async (p) => {
  stop()
  audio.value = null
  target.value = p
  await nextTick()
  box.value.showModal()
}
const pick = (f) => {
  const big = tooBig(f)
  if (big) return toast?.error(big)
  audio.value = f
}
const replace = async () => {
  const p = target.value
  busy.value = p.path
  try {
    await props.api.replacePrompt(pack.value, p.path, audio.value)
    box.value.close()
    toast?.success(`"${p.name}" is replaced`)
    await load()
  } catch (e) {
    box.value.close()
    toast?.error(e.message, "The prompt couldn't be replaced")
  } finally {
    busy.value = ''
  }
}
const restore = async (p) => {
  if (!(await askFirst(`Restore the original of "${p.name}"? Your recording is deleted.`, 'Restore'))) return
  stop()
  try {
    await props.api.restorePrompt(pack.value, p.path)
    toast?.success('The original plays again')
  } catch (e) {
    toast?.error(e.message, "The prompt couldn't be restored")
  }
  load()
}
</script>

<style scoped src="./audio.css"></style>
<style scoped>
.file { overflow-wrap: anywhere; }
.more { margin: 16px 0 0; text-align: center; }
.replace { width: 480px; max-width: calc(100vw - 32px); max-height: calc(100dvh - 32px); margin: auto; padding: 22px 24px 20px; border: none; border-radius: var(--radius-md); box-shadow: 0 20px 60px rgba(0, 0, 0, .25); overflow-y: auto; }
.replace::backdrop { background: rgba(0, 0, 0, .5); }
.replace h2 { margin: 0 0 8px; font-size: 17px; overflow-wrap: anywhere; }
form > .text-muted { margin: 0 0 14px; }
.replace .or { text-align: center; margin: 10px 0; }
.buttons { display: flex; justify-content: flex-end; gap: 10px; margin-top: 18px; }
</style>
