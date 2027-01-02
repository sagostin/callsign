<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Skills</h2>
        <p class="text-muted text-sm intro">What some agents can do that a caller may need, such as a language. Numbers, caller rules and menu keys say which skill their callers need. Each queue rings its agents who have it first.</p>
      </div>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <form v-else class="card" @submit.prevent="save">
      <p v-if="!rows.length" class="text-muted text-sm">No skills yet.</p>
      <ul v-else class="skills">
        <li v-for="(s, i) in rows" :key="s.key">
          <div class="top">
            <input :ref="(el) => { inputs[s.key] = el }" v-model="s.name" class="input-field" maxlength="40" :aria-label="`Skill ${i + 1}`" placeholder="Spanish" :readonly="!manage" @keydown.enter.prevent>
            <button v-if="manage" type="button" class="btn-icon" :aria-label="`Remove ${s.name || 'this skill'}`" title="Remove" @click="rows.splice(i, 1)"><XIcon class="icon-sm" /></button>
          </div>
          <ul class="people" :aria-label="`People with ${s.name || 'this skill'}`">
            <li v-for="id in s.people" :key="id">
              {{ nameOf(id) }}
              <button v-if="manage" type="button" :aria-label="`Remove ${nameOf(id)}`" title="Remove" @click="s.people = s.people.filter((p) => p !== id)"><XIcon class="icon-sm" /></button>
            </li>
            <li v-if="!s.people.length" class="nobody">Nobody yet</li>
          </ul>
          <select v-if="manage" class="input-field" :aria-label="`Add someone to ${s.name || 'this skill'}`" value="" @change="addPerson(s, $event)">
            <option value="" disabled>Add a person…</option>
            <option v-for="e in people.filter((p) => !s.people.includes(p.id))" :key="e.id" :value="e.id">{{ e.label }}</option>
          </select>
        </li>
      </ul>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <div v-if="manage" class="foot">
        <button type="button" class="btn-secondary" :disabled="rows.length >= 20" @click="add"><PlusIcon class="btn-icon" /> Add skill</button>
        <button type="submit" class="btn-primary" :disabled="saving || !changed">{{ saving ? 'Saving…' : 'Save' }}</button>
      </div>
    </form>
  </div>
</template>

<script setup>
import { computed, inject, nextTick, onMounted, ref } from 'vue'
import { X as XIcon, Plus as PlusIcon } from 'lucide-vue-next'
import { queuesAPI, extensionsAPI } from '@/services/api'
import { can } from '@/services/access'

const toast = inject('toast')
const manage = can('inbound', 'manage')
const loading = ref(true)
const loadError = ref('')
const error = ref('')
const saving = ref(false)
const rows = ref([])
const people = ref([])
const inputs = {}
let keys = 0
const stored = ref('[]')

const sent = () => rows.value.map((s) => ({ id: s.id, name: s.name.trim(), extension_ids: s.people }))
const changed = computed(() => JSON.stringify(sent()) !== stored.value)
const nameOf = (id) => people.value.find((p) => p.id === id)?.label || 'Someone'
const show = (list) => {
  rows.value = list.map((s) => ({ id: s.id, name: s.name, people: s.extension_ids || [], key: ++keys }))
  stored.value = JSON.stringify(sent())
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const [skills, exts] = await Promise.all([queuesAPI.skills(), extensionsAPI.list()])
    people.value = (Array.isArray(exts.data) ? exts.data : exts.data?.data || []).map((e) => {
      const name = e.effective_caller_id_name || [e.first_name, e.last_name].filter(Boolean).join(' ')
      return { id: e.id, label: name ? `${name} (${e.extension})` : e.extension }
    })
    show(skills.data)
  } catch (e) {
    loadError.value = e.message
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function add() {
  const key = ++keys
  rows.value.push({ id: 0, name: '', people: [], key })
  await nextTick()
  inputs[key]?.focus()
}
function addPerson(s, event) {
  s.people.push(Number(event.target.value))
  event.target.value = ''
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    show((await queuesAPI.saveSkills(sent())).data)
    toast?.success('Skills saved')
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
ul { margin: 0; padding: 0; list-style: none; }
.skills { margin-bottom: 16px; }
.skills > li { padding: 16px 0; border-bottom: 1px solid var(--border-color); }
.skills > li:first-child { padding-top: 0; }
.top { display: flex; align-items: center; gap: 8px; }
.top .input-field { flex: 1; min-width: 0; font-weight: 600; }
.people { display: flex; flex-wrap: wrap; gap: 8px; margin: 12px 0; font-size: var(--text-sm); }
.people li { display: flex; align-items: center; gap: 4px; padding: 4px 8px; border-radius: 6px; background: var(--bg-app); }
.people button { display: flex; padding: 2px; border: none; background: none; color: var(--text-muted); cursor: pointer; }
.people button svg { width: 14px; height: 14px; }
.people button:hover { color: var(--text-primary); }
.people .nobody { padding-left: 0; background: none; color: var(--text-muted); }
.foot { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 8px; }
</style>
