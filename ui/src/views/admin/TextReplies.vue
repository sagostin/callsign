<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Ready-made Replies</h2>
        <p class="text-muted text-sm intro">Answers people can put in a text with one click, then change before sending.</p>
      </div>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <form v-else class="card" @submit.prevent="save">
      <p v-if="!rows.length" class="text-muted text-sm">No replies yet.</p>
      <ol v-else>
        <li v-for="(r, i) in rows" :key="r.key">
          <div class="top">
            <input :ref="(el) => { inputs[r.key] = el }" v-model="r.title" class="input-field" maxlength="60" placeholder="Opening hours" :aria-label="`Title of reply ${i + 1}`" :readonly="!manage">
            <template v-if="manage">
              <button type="button" class="btn-icon" :disabled="!i" :aria-label="`Move ${r.title || 'this'} up`" title="Move up" @click="move(i, -1)"><ArrowUpIcon class="icon-sm" /></button>
              <button type="button" class="btn-icon" :disabled="i === rows.length - 1" :aria-label="`Move ${r.title || 'this'} down`" title="Move down" @click="move(i, 1)"><ArrowDownIcon class="icon-sm" /></button>
              <button type="button" class="btn-icon" :aria-label="`Remove ${r.title || 'this'}`" title="Remove" @click="rows.splice(i, 1)"><XIcon class="icon-sm" /></button>
            </template>
          </div>
          <textarea v-model="r.body" class="input-field" rows="3" maxlength="1000" placeholder="Hi {person}, we're open 9 to 5, Monday to Friday." :aria-label="`Text of reply ${i + 1}`" :readonly="!manage"></textarea>
        </li>
      </ol>
      <p v-if="rows.length && manage" class="text-muted text-sm">{name} becomes your organization's name and {person} the first name of whoever you're texting, if they're in your contacts.</p>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <div v-if="manage" class="foot">
        <button type="button" class="btn-secondary" :disabled="rows.length >= 100" @click="add"><PlusIcon class="btn-icon" /> Add reply</button>
        <button type="submit" class="btn-primary" :disabled="saving || !changed">{{ saving ? 'Saving…' : 'Save' }}</button>
      </div>
    </form>
  </div>
</template>

<script setup>
import { computed, inject, nextTick, onMounted, ref } from 'vue'
import { ArrowUp as ArrowUpIcon, ArrowDown as ArrowDownIcon, X as XIcon, Plus as PlusIcon } from 'lucide-vue-next'
import { messagingAPI } from '@/services/api'
import { can } from '@/services/access'

const toast = inject('toast')
const manage = can('messages', 'manage')
const loading = ref(true)
const loadError = ref('')
const error = ref('')
const saving = ref(false)
const rows = ref([])
const inputs = {}
let keys = 0
let stored = '[]'

// A row left empty isn't sent; one half filled in is, and is refused.
const sent = () => rows.value.map(({ title, body }) => ({ title: title.trim(), body: body.trim() })).filter((r) => r.title || r.body)
const changed = computed(() => JSON.stringify(sent()) !== stored)
const show = (list) => {
  rows.value = list.map(({ title, body }) => ({ title, body, key: ++keys }))
  stored = JSON.stringify(sent())
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    show((await messagingAPI.replies()).data)
  } catch (e) {
    loadError.value = e.response?.data?.error || e.message
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function add() {
  const key = ++keys
  rows.value.push({ title: '', body: '', key })
  await nextTick()
  inputs[key]?.focus()
}
function move(i, by) {
  const [r] = rows.value.splice(i, 1)
  rows.value.splice(i + by, 0, r)
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    show((await messagingAPI.saveReplies(sent())).data)
    toast?.success('Replies saved')
  } catch (e) {
    error.value = e.response?.data?.error || e.message
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.intro { max-width: 68ch; }
.card { max-width: 640px; padding: 20px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
.card > p { margin: 0 0 12px; }
ol { display: flex; flex-direction: column; gap: 20px; margin: 0 0 12px; padding: 0; list-style: none; }
li { display: flex; flex-direction: column; gap: 8px; }
.top { display: flex; align-items: center; gap: 4px; }
.top .input-field { flex: 1; min-width: 0; margin-right: 4px; font-weight: 600; }
li textarea { resize: vertical; }
.foot { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 8px; }
</style>
