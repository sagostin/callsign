<template>
  <div class="cs-form cos">
    <div class="view-header">
      <div class="header-content">
        <h2>Classes of service</h2>
        <p class="text-muted text-sm">
          Named sets of the calls an extension may make. Point extensions at one, and change what they can dial in one place.
          The API's reset action can switch a phone between them, for example when a room is checked in or out.
        </p>
      </div>
      <div class="header-actions">
        <button v-if="!form" class="btn-primary" type="button" @click="startCreate">+ New class of service</button>
      </div>
    </div>

    <section v-if="form" class="fs cos-form" :aria-label="form.id ? 'Edit class of service' : 'New class of service'">
      <div class="fs-head">
        <div>
          <h4 class="fs-title">{{ form.id ? `Edit ${form.originalName}` : 'New class of service' }}</h4>
          <p class="fs-desc">Emergency numbers can always be dialled, whatever is chosen here.</p>
        </div>
      </div>
      <div class="fs-body fs-cols-2">
        <label class="ff">
          <span class="ff-label">Name</span>
          <input v-model="form.name" class="input-field" maxlength="80" placeholder="Local calls only" @input="suggestKey" />
        </label>
        <label class="ff">
          <span class="ff-label">Key</span>
          <input v-model.trim="form.key" class="input-field mono" maxlength="40" spellcheck="false" placeholder="local" @input="keyEdited = true" />
          <span class="ff-hint">What the API uses to pick it. Lowercase letters, digits, - and _.</span>
        </label>
        <label class="ff ff--full">
          <span class="ff-label">Description <span class="ff-opt">optional</span></span>
          <input v-model="form.description" class="input-field" maxlength="255" />
        </label>
        <label class="ff ff--full">
          <span class="ff-label">Tags <span class="ff-opt">optional</span></span>
          <input v-model="form.tagsText" class="input-field" spellcheck="false" placeholder="sales, long-distance" />
          <span class="ff-hint">Its extensions count as having these tags in routing rules. Separate them with commas.</span>
        </label>

        <fieldset class="ff ff--full cos-fieldset">
          <legend class="ff-label">Calls allowed</legend>
          <label class="form-check">
            <input type="radio" value="all" v-model="form.mode" />
            <span class="form-check-text">
              <span class="form-check-title">Every call</span>
              <span class="form-check-desc">Including call types added to the outbound routes later.</span>
            </span>
          </label>
          <label class="form-check">
            <input type="radio" value="some" v-model="form.mode" />
            <span class="form-check-text">
              <span class="form-check-title">National calls, and</span>
              <span class="form-check-desc">Numbers in the tenant's own country, plus what's ticked below.</span>
            </span>
          </label>
          <div v-if="form.mode === 'some'" class="cos-classes">
            <label v-for="cl in extraClasses" :key="cl" class="form-check">
              <input type="checkbox" :value="cl" v-model="form.classes" />
              <span class="form-check-text"><span class="form-check-title">{{ classLabel(cl) }}</span></span>
            </label>
          </div>
          <label class="form-check">
            <input type="radio" value="none" v-model="form.mode" />
            <span class="form-check-text">
              <span class="form-check-title">Internal and emergency only</span>
              <span class="form-check-desc">Other extensions of this tenant, and emergency numbers.</span>
            </span>
          </label>
        </fieldset>
      </div>
      <p v-if="formError" class="ff-error cos-error" role="alert">{{ formError }}</p>
      <div class="cos-actions">
        <button class="btn btn-secondary" type="button" @click="form = null">Cancel</button>
        <button class="btn btn-primary" type="button" :disabled="saving" @click="save">{{ saving ? 'Saving…' : 'Save' }}</button>
      </div>
    </section>

    <DataTable :columns="columns" :data="list" actions>
      <template #name="{ row }">
        <span class="cos-name">{{ row.name }}</span>
        <span class="muted mono">{{ row.key }}</span>
      </template>
      <template #toll_allow="{ row }">{{ describe(row.toll_allow) }}<span v-if="row.tags?.length" class="muted cos-tags">Tags: {{ row.tags.join(', ') }}</span></template>
      <template #extensions="{ row }">
        <router-link v-if="row.extensions" :to="{ path: '/admin/extensions' }">{{ row.extensions }}</router-link>
        <span v-else class="muted">None</span>
      </template>
      <template #actions="{ row }">
        <button class="btn-link" type="button" @click="startEdit(row)">Edit</button>
        <button class="btn-link text-bad" type="button" :disabled="row.extensions > 0"
          :title="row.extensions > 0 ? 'Extensions use it' : ''" @click="remove(row)">Delete</button>
      </template>
    </DataTable>
    <p v-if="loaded && !list.length && !form" class="empty">
      No classes of service yet. Extensions follow their profile or their own call permissions until they get one.
    </p>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import DataTable from '../../components/common/DataTable.vue'
import { classesOfServiceAPI } from '../../services/api'

const toast = inject('toast')
const columns = [
  { key: 'name', label: 'Name' },
  { key: 'toll_allow', label: 'Calls allowed' },
  { key: 'extensions', label: 'Extensions' },
]
const NATIONAL = ['local', 'domestic']
const LABELS = { international: 'International numbers', toll_free: 'Toll-free numbers', premium: 'Premium-rate numbers' }

const list = ref([])
const callClasses = ref([])
const loaded = ref(false)
const form = ref(null)
const formError = ref('')
const saving = ref(false)
const keyEdited = ref(false)

const extraClasses = computed(() => callClasses.value.filter(c => !NATIONAL.includes(c)))
const classLabel = (c) => LABELS[c] || `${c.replace(/_/g, ' ')} calls`

const split = (t) => (t || '').split(',').map(s => s.trim()).filter(Boolean)
function describe(t) {
  if (!t) return 'Every call'
  if (t === 'none') return 'Internal and emergency only'
  const extra = split(t).filter(c => !NATIONAL.includes(c) && c !== 'emergency').map(c => classLabel(c).toLowerCase())
  return extra.length ? `National, ${extra.join(', ')}` : 'National calls'
}

const load = async () => {
  try {
    const res = await classesOfServiceAPI.list()
    list.value = res.data || []
    callClasses.value = res._meta?.call_classes || ['local', 'domestic', 'international']
  } catch (err) {
    toast?.error(err.response?.data?.error || 'Couldn\'t load classes of service')
  } finally {
    loaded.value = true
  }
}

const startCreate = () => {
  formError.value = ''
  keyEdited.value = false
  form.value = { id: null, name: '', key: '', description: '', tagsText: '', mode: 'some', classes: [] }
}
const startEdit = (row) => {
  formError.value = ''
  keyEdited.value = true
  const t = row.toll_allow || ''
  form.value = {
    id: row.id, originalName: row.name, name: row.name, key: row.key, description: row.description || '', tagsText: (row.tags || []).join(', '),
    mode: t === '' ? 'all' : t === 'none' ? 'none' : 'some',
    classes: split(t).filter(c => !NATIONAL.includes(c) && c !== 'emergency'),
  }
}
const suggestKey = () => {
  if (keyEdited.value || form.value.id) return
  form.value.key = form.value.name.toLowerCase().trim().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '').slice(0, 40)
}

const tollAllow = (f) => {
  if (f.mode === 'all') return ''
  if (f.mode === 'none') return 'none'
  return [...NATIONAL, 'emergency', ...f.classes].join(',')
}

const save = async () => {
  const f = form.value
  formError.value = ''
  if (!f.name.trim() || !f.key) {
    formError.value = 'Give it a name and a key.'
    return
  }
  saving.value = true
  const body = { name: f.name, key: f.key, description: f.description, toll_allow: tollAllow(f), tags: f.tagsText.split(',').map(t => t.trim()).filter(Boolean) }
  try {
    if (f.id) await classesOfServiceAPI.update(f.id, body)
    else await classesOfServiceAPI.create(body)
    toast?.success(f.id ? 'Class of service saved. Phones use it from their next call.' : 'Class of service created')
    form.value = null
    await load()
  } catch (err) {
    formError.value = err.response?.data?.error || 'Couldn\'t save'
  } finally {
    saving.value = false
  }
}

const remove = async (row) => {
  if (!confirm(`Delete ${row.name}?`)) return
  try {
    await classesOfServiceAPI.delete(row.id)
    toast?.success('Deleted')
    await load()
  } catch (err) {
    toast?.error(err.response?.data?.error || 'Couldn\'t delete')
  }
}

onMounted(load)
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; gap: 16px; margin-bottom: 16px; }
.header-content p { max-width: 70ch; }
.btn-primary { white-space: nowrap; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 600; cursor: pointer; }
.btn-link:disabled { color: var(--text-muted); cursor: not-allowed; }
.text-bad { color: var(--status-bad); }
.cos-form { display: flex; flex-direction: column; gap: 14px; margin-bottom: 20px; }
.cos-fieldset { border: none; padding: 0; margin: 0; gap: 8px; }
.cos-classes { display: flex; flex-direction: column; gap: 6px; padding-left: 28px; }
.cos-error { margin: 0; }
.cos-actions { display: flex; justify-content: flex-end; gap: 8px; }
.cos-tags { display: block; }
.cos-name { font-weight: 600; display: block; }
.muted { font-size: 12px; color: var(--text-muted); }
.mono { font-family: var(--font-mono, ui-monospace, monospace); }
.empty { color: var(--text-muted); font-size: 13px; padding: 16px 0; }
</style>
