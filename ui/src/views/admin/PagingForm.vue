<template>
  <FormPage
    :title="isNew ? 'New Page Group' : 'Edit Page Group'"
    subtitle="Phones that answer by themselves, on speaker."
    back-to="/admin/paging" back-label="Paging"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Create Page Group' : 'Save Changes'" @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="pg-name" name="name" required :error="errors.name">
        <input id="pg-name" v-model="form.name" class="input-field" placeholder="Warehouse">
      </FormField>
      <FormField label="Number to dial" for="pg-ext" name="extension" required :error="errors.extension"
        hint="Dial it to page the group.">
        <input id="pg-ext" v-model="form.extension" class="input-field mono" placeholder="800">
      </FormField>
      <FormField label="Description" for="pg-description" full optional>
        <input id="pg-description" v-model="form.description" class="input-field">
      </FormField>
      <label class="form-check">
        <input v-model="form.enabled" type="checkbox">
        <span class="form-check-text"><span class="form-check-title">Enabled</span></span>
      </label>
    </FormSection>

    <FormSection title="Phones" columns="1">
      <div class="ff" role="group" aria-label="Extensions">
        <div class="picker-head">
          <span class="ff-label">Extensions</span>
          <span class="picked">{{ picked.length }} chosen</span>
        </div>
        <input v-if="choices.length > 8" v-model="search" type="search" class="input-field" placeholder="Find by name or number" aria-label="Find an extension">
        <div class="picker">
          <label v-for="x in shown" :key="x.number" class="choice">
            <input v-model="picked" type="checkbox" :value="x.number">
            <span class="choice-number">{{ x.number }}</span>
            <span class="choice-name">{{ x.name }}</span>
          </label>
          <p v-if="!shown.length" class="picker-empty">{{ search ? 'No extension matches.' : 'There are no extensions yet.' }}</p>
        </div>
      </div>
      <div class="form-repeat">
        <span class="ff-label">Ranges</span>
        <p class="ff-hint">Everyone in a range is paged, extensions added later too.</p>
        <div v-for="(r, i) in ranges" :key="i" class="range" :data-field="`range-${i}`">
          <input v-model="r.from" class="input-field mono" inputmode="numeric" placeholder="1100" :aria-label="`Range ${i + 1}, from`">
          <span>to</span>
          <input v-model="r.to" class="input-field mono" inputmode="numeric" placeholder="1199" :aria-label="`Range ${i + 1}, to`">
          <button type="button" class="range-remove" title="Remove" :aria-label="`Remove range ${i + 1}`" @click="ranges.splice(i, 1)">×</button>
          <p v-if="errors[`range-${i}`]" class="ff-error" role="alert">{{ errors[`range-${i}`] }}</p>
        </div>
        <button type="button" class="form-add-btn" @click="ranges.push({ from: '', to: '' })">+ Add range</button>
      </div>
    </FormSection>

    <FormSection title="Paging">
      <FormField label="Caller name on the phones" for="pg-cid" full optional>
        <input id="pg-cid" v-model="form.caller_id_name" class="input-field" :placeholder="`Page ${form.name || 'group name'}`">
      </FormField>
      <label class="form-check">
        <input v-model="form.mute" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">One-way</span>
          <span class="form-check-desc">The phones can't talk back.</span>
        </span>
      </label>
      <label class="form-check">
        <input v-model="form.check_busy" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">Skip busy phones</span>
          <span class="form-check-desc">Phones already on a call aren't paged.</span>
        </span>
      </label>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { pagingAPI, extensionsAPI } from '@/services/api'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)

const loading = ref(!!route.params.id)
const saving = ref(false)
const saveError = ref('')
const search = ref('')
const extensions = ref([])
const form = ref({ name: '', extension: '', description: '', enabled: true, caller_id_name: '', mute: true, check_busy: true })
const picked = ref([]) // extension numbers
const ranges = ref([]) // { from, to }
const saved = ref([]) // the members as loaded, so one whose extension is gone still shows

const choices = computed(() => {
  const list = extensions.value.map((x) => ({ number: x.extension, name: x.effective_caller_id_name || x.name || '' }))
  const known = new Set(list.map((x) => x.number))
  const gone = extensionsLoaded.value ? 'No such extension' : ''
  return [...saved.value.filter((n) => !known.has(n)).map((number) => ({ number, name: gone })), ...list]
})
const extensionsLoaded = ref(false)
const shown = computed(() => {
  const q = search.value.trim().toLowerCase()
  return q ? choices.value.filter((x) => x.number.includes(q) || x.name.toLowerCase().includes(q)) : choices.value
})

const { dirty, markClean } = useUnsavedChanges(() => [form.value, [...picked.value].sort(), ranges.value])

const blankRange = (r) => !r.from.trim() && !r.to.trim()
const rangeError = (r) => {
  if (blankRange(r)) return ''
  const [from, to] = [r.from.trim(), r.to.trim()]
  if (!/^\d+$/.test(from) || !/^\d+$/.test(to)) return 'Enter the first and last extension.'
  if (Number(to) < Number(from)) return 'The last extension comes before the first.'
  return Number(to) - Number(from) >= 1000 ? 'A range covers at most 1000 numbers.' : ''
}
const { errors, count: errorCount, validate } = useFormErrors(() => ({
  name: form.value.name.trim() ? '' : 'Enter a name.',
  extension: /^[0-9*#]+$/.test(form.value.extension.trim()) ? '' : 'Enter the number to dial: digits, * and # only.',
  ...Object.fromEntries(ranges.value.map((r, i) => [`range-${i}`, rangeError(r)])),
}))

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  const members = [...picked.value, ...ranges.value.filter((r) => !blankRange(r)).map((r) => `${r.from.trim()}-${r.to.trim()}`)]
  const data = { ...form.value, destinations: members.map((destination) => ({ destination })) }
  try {
    if (isNew.value) await pagingAPI.create(data)
    else await pagingAPI.update(route.params.id, data)
    toast?.success(`Page group "${data.name.trim()}" ${isNew.value ? 'created' : 'saved'}`)
    markClean()
    router.push('/admin/paging')
  } catch (e) {
    saveError.value = e.message || "Couldn't save the page group"
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  extensionsAPI.list().then((r) => {
    extensions.value = Array.isArray(r.data) ? r.data : []
    extensionsLoaded.value = true
  }).catch(() => {})
  if (isNew.value) return
  try {
    const { data: g } = await pagingAPI.get(route.params.id)
    for (const k of Object.keys(form.value)) if (g[k] !== undefined && g[k] !== null) form.value[k] = g[k]
    const members = (g.destinations || []).map((d) => d.destination)
    ranges.value = members.filter((m) => m.includes('-')).map((m) => {
      const [from, to] = m.split('-')
      return { from: from.trim(), to: to.trim() }
    })
    picked.value = members.filter((m) => !m.includes('-'))
    saved.value = [...picked.value]
    markClean()
    loading.value = false
  } catch (e) {
    toast?.error(e.message || "Couldn't load the page group")
    router.replace('/admin/paging')
  }
})
</script>

<style scoped>
.picker-head { display: flex; justify-content: space-between; align-items: baseline; }
.picked { font-size: var(--text-xs); color: var(--text-secondary); }
.picker { max-height: 280px; overflow-y: auto; border: 1px solid var(--border-color); border-radius: var(--radius-sm); }
.choice { display: flex; align-items: center; gap: 10px; padding: 8px 12px; cursor: pointer; font-size: var(--text-sm); color: var(--text-primary); }
.choice + .choice { border-top: 1px solid var(--border-color); }
.choice:has(input:checked) { background: var(--primary-subtle); }
.choice input { margin: 0; accent-color: var(--primary-color); }
.choice-number { font-variant-numeric: tabular-nums; font-weight: 600; min-width: 5ch; }
.choice-name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text-secondary); }
.picker-empty { margin: 0; padding: 12px; font-size: var(--text-sm); color: var(--text-secondary); }
.range { display: grid; grid-template-columns: minmax(0, 140px) auto minmax(0, 140px) 34px; gap: 8px; align-items: center; font-size: var(--text-sm); color: var(--text-secondary); }
.range .ff-error { grid-column: 1 / -1; margin: 0; }
.ff-hint { margin: 0; }
.range-remove {
  width: 34px; height: 36px; border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  background: var(--bg-card); color: var(--text-secondary); cursor: pointer;
}
.range-remove:hover { border-color: var(--status-bad); color: var(--status-bad); }
</style>
