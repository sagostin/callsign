<template>
  <FormPage
    :title="isNew ? 'New Speed Dial List' : 'Edit Speed Dial List'"
    subtitle="Short codes anyone in the company can dial."
    back-to="/admin/speed-dials" back-label="Speed Dials"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Create List' : 'Save Changes'" @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="sd-name" name="name" required :error="errors.name">
        <input id="sd-name" v-model="form.name" class="input-field" placeholder="Suppliers">
      </FormField>
      <FormField label="Prefix" for="sd-prefix" name="prefix" required :error="errors.prefix"
        hint="Starts with * or #. People dial it and then the slot.">
        <input id="sd-prefix" v-model="form.prefix" class="input-field mono" placeholder="*0">
      </FormField>
      <FormField label="Description" for="sd-description" full optional>
        <input id="sd-description" v-model="form.description" class="input-field">
      </FormField>
      <label class="form-check">
        <input v-model="form.enabled" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">Enabled</span>
          <span class="form-check-desc">Turned off, its codes stop working and the numbers are kept.</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="Numbers" columns="1">
      <div class="form-repeat">
        <div v-for="(e, i) in form.entries" :key="i" class="entry" :data-field="`entry-${i}`">
          <div class="entry-fields">
            <label class="entry-slot"><span>Slot</span>
              <input v-model.number="e.slot" type="number" min="0" max="999" class="input-field" :aria-label="`Slot of number ${i + 1}`">
            </label>
            <label class="entry-name"><span>Name</span>
              <input v-model="e.label" class="input-field" :aria-label="`Name of number ${i + 1}`">
            </label>
            <label class="entry-dest"><span>Number or extension</span>
              <input v-model="e.destination" class="input-field" type="tel" list="sd-extensions" :aria-label="`Number or extension ${i + 1}`">
            </label>
            <button type="button" class="entry-remove" title="Remove" :aria-label="`Remove number ${i + 1}`" @click="form.entries.splice(i, 1)">×</button>
          </div>
          <p v-if="errors[`entry-${i}`]" class="ff-error" role="alert">{{ errors[`entry-${i}`] }}</p>
          <p v-else-if="form.prefix && Number.isInteger(e.slot)" class="ff-hint">Dial {{ form.prefix.trim() }}{{ e.slot }}</p>
        </div>
        <div v-if="!form.entries.length" class="form-repeat-empty">No numbers yet.</div>
        <button type="button" class="form-add-btn" @click="addEntry">+ Add number</button>
      </div>
      <datalist id="sd-extensions">
        <option v-for="x in extensions" :key="x.id" :value="x.extension">{{ extensionName(x) }}</option>
      </datalist>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { speedDialsAPI, extensionsAPI } from '@/services/api'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)

const loading = ref(true)
const saving = ref(false)
const saveError = ref('')
const extensions = ref([])
const form = ref({ name: '', prefix: '', description: '', enabled: true, entries: [] })

const extensionName = (x) => x.effective_caller_id_name || x.name || ''
const { dirty, markClean } = useUnsavedChanges(form)

// Rows left empty aren't saved.
const isBlank = (e) => !e.label.trim() && !e.destination.trim()
const rowError = (e, i) => {
  if (isBlank(e)) return ''
  if (!Number.isInteger(e.slot) || e.slot < 0 || e.slot > 999) return 'The slot is a number from 0 to 999.'
  if (form.value.entries.some((o, j) => j < i && !isBlank(o) && o.slot === e.slot)) return `Slot ${e.slot} is used twice.`
  if (!/^\+?\d{1,20}$/.test(e.destination.replace(/[\s().-]/g, ''))) return 'Enter a phone number or an extension.'
  return ''
}
const { errors, count: errorCount, validate } = useFormErrors(() => ({
  name: form.value.name.trim() ? '' : 'Enter a name.',
  prefix: /^[*#][0-9*#]{0,5}$/.test(form.value.prefix.trim()) ? '' : 'Start with * or #, like *0, with at most 6 keys.',
  ...Object.fromEntries(form.value.entries.map((e, i) => [`entry-${i}`, rowError(e, i)])),
}))

const addEntry = () => {
  const slots = form.value.entries.map((e) => (Number.isInteger(e.slot) ? e.slot : 0))
  form.value.entries.push({ slot: Math.max(0, ...slots) + 1, label: '', destination: '' })
}

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  const data = { ...form.value, entries: form.value.entries.filter((e) => !isBlank(e)) }
  try {
    if (isNew.value) await speedDialsAPI.create(data)
    else await speedDialsAPI.update(route.params.id, data)
    toast?.success(`Speed dial list "${data.name.trim()}" ${isNew.value ? 'created' : 'saved'}`)
    markClean()
    router.push('/admin/speed-dials')
  } catch (e) {
    saveError.value = e.message || "Couldn't save the list"
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  extensionsAPI.list().then((r) => { extensions.value = Array.isArray(r.data) ? r.data : [] }).catch(() => {})
  try {
    if (isNew.value) {
      // *0 is the speed dial code every tenant starts with.
      const { data } = await speedDialsAPI.list()
      if (!data?.length) form.value.prefix = '*0'
    } else {
      const { data: g } = await speedDialsAPI.get(route.params.id)
      form.value = {
        name: g.name, prefix: g.prefix, description: g.description || '', enabled: g.enabled,
        entries: (g.entries || []).map((e) => ({ slot: e.slot, label: e.label || '', destination: e.destination || '' })),
      }
    }
    markClean()
  } catch (e) {
    if (!isNew.value) {
      toast?.error(e.message || "Couldn't load the list")
      router.replace('/admin/speed-dials')
    }
  } finally {
    loading.value = false
  }
})
</script>

<style scoped>
.entry { display: flex; flex-direction: column; gap: 4px; }
.entry-fields { display: grid; grid-template-columns: 84px 1fr 1fr 34px; gap: 8px; align-items: end; }
.entry-fields label { display: flex; flex-direction: column; gap: 4px; font-size: var(--text-xs); color: var(--text-secondary); min-width: 0; }
.entry-remove {
  width: 34px; height: 36px; border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  background: var(--bg-card); color: var(--text-secondary); cursor: pointer;
}
.entry-remove:hover { border-color: var(--status-bad); color: var(--status-bad); }
.ff-error, .ff-hint { margin: 0; }
@media (max-width: 640px) {
  .entry-fields { grid-template-columns: 84px 1fr 34px; }
  .entry-dest { grid-column: 1 / -1; order: 1; }
}
</style>
