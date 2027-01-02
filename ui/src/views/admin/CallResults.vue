<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Call Results</h2>
        <p class="text-muted text-sm intro">How a call turned out. People pick one in the softphone or the call history, and you can filter and report by it.</p>
      </div>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <form v-else class="card" @submit.prevent="save">
      <p v-if="!rows.length" class="text-muted text-sm">
        No results yet. <button type="button" class="btn-link for-managers" @click="suggest">Start with common ones</button>
      </p>
      <ol v-else>
        <li v-for="(r, i) in rows" :key="r.key">
          <input :ref="(el) => { inputs[r.key] = el }" v-model="r.name" class="input-field" maxlength="40" :aria-label="`Result ${i + 1}`" :readonly="!manage" @keydown.enter.prevent="add(i + 1)">
          <template v-if="manage">
            <button type="button" class="btn-icon" :disabled="!i" :aria-label="`Move ${r.name || 'this'} up`" title="Move up" @click="move(i, -1)"><ArrowUpIcon class="icon-sm" /></button>
            <button type="button" class="btn-icon" :disabled="i === rows.length - 1" :aria-label="`Move ${r.name || 'this'} down`" title="Move down" @click="move(i, 1)"><ArrowDownIcon class="icon-sm" /></button>
            <button type="button" class="btn-icon" :aria-label="`Remove ${r.name || 'this'}`" title="Remove" @click="rows.splice(i, 1)"><XIcon class="icon-sm" /></button>
          </template>
        </li>
      </ol>
      <p v-if="rows.length && manage" class="text-muted text-sm">A new name also changes past calls. Past calls keep a result you remove.</p>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <div v-if="manage" class="foot">
        <button type="button" class="btn-secondary" :disabled="rows.length >= 50" @click="add(rows.length)"><PlusIcon class="btn-icon" /> Add result</button>
        <button type="submit" class="btn-primary" :disabled="saving || !changed">{{ saving ? 'Saving…' : 'Save' }}</button>
      </div>
    </form>
  </div>
</template>

<script setup>
import { computed, inject, nextTick, onMounted, ref } from 'vue'
import { ArrowUp as ArrowUpIcon, ArrowDown as ArrowDownIcon, X as XIcon, Plus as PlusIcon } from 'lucide-vue-next'
import { cdrAPI } from '@/services/api'
import { can } from '@/services/access'

const toast = inject('toast')
const manage = can('history', 'manage')
const loading = ref(true)
const loadError = ref('')
const error = ref('')
const saving = ref(false)
const rows = ref([])
const inputs = {}
let keys = 0
let stored = '[]'

const sent = () => rows.value.map(({ id, name }) => ({ id, name: name.trim() })).filter((r) => r.name)
const changed = computed(() => JSON.stringify(sent()) !== stored)
const show = (list) => {
  rows.value = list.map(({ id, name }) => ({ id, name, key: ++keys }))
  stored = JSON.stringify(sent())
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    show((await cdrAPI.results()).data)
  } catch (e) {
    loadError.value = e.message
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function add(at) {
  const key = ++keys
  rows.value.splice(at, 0, { id: 0, name: '', key })
  await nextTick()
  inputs[key]?.focus()
}
function suggest() {
  rows.value = ['Sold', 'Call back', 'Not interested', 'Left a message', 'Wrong number'].map((name) => ({ id: 0, name, key: ++keys }))
}
function move(i, by) {
  const [r] = rows.value.splice(i, 1)
  rows.value.splice(i + by, 0, r)
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    show((await cdrAPI.saveResults(sent())).data)
    toast?.success('Results saved')
  } catch (e) {
    error.value = e.response?.data?.error || e.message
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.intro { max-width: 68ch; }
.card { max-width: 560px; padding: 20px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
.card > p { margin: 0 0 12px; }
ol { display: flex; flex-direction: column; gap: 8px; margin: 0 0 12px; padding: 0; list-style: none; }
li { display: flex; align-items: center; gap: 4px; }
li .input-field { flex: 1; min-width: 0; margin-right: 4px; }
.foot { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 8px; }
</style>
