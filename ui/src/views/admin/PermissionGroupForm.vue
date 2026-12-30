<template>
  <FormPage
    :title="isNew ? 'New Permission Group' : 'Edit Permission Group'"
    back-to="/admin/permission-groups" back-label="Permission Groups"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Create Group' : 'Save Changes'" @save="save"
  >
    <FormSection v-if="isNew" title="Start from" description="Fills in the choices below, which you can then change." columns="1">
      <div class="starts">
        <button v-for="s in STARTS" :key="s.name" type="button" class="start" :aria-pressed="started === s.name" @click="start(s)">
          <strong>{{ s.name }}</strong><span>{{ s.description }}</span>
        </button>
      </div>
    </FormSection>

    <FormSection title="Details">
      <FormField label="Name" for="pg-name" name="name" required :error="errors.name">
        <input id="pg-name" v-model="form.name" class="input-field" maxlength="80">
      </FormField>
      <FormField label="Description" for="pg-description" optional>
        <input id="pg-description" v-model="form.description" class="input-field" maxlength="255">
      </FormField>
    </FormSection>

    <FormSection title="What its members can do" columns="1"
      :description="users ? `Changes apply right away to the ${users === 1 ? 'admin' : `${users} admins`} in it.` : ''">
      <div class="areas" data-field="areas">
        <fieldset v-for="a in areas" :key="a.key" class="area">
          <legend class="sr-only">{{ a.label }}</legend>
          <div class="area-text"><strong>{{ a.label }}</strong><span>{{ a.description }}</span></div>
          <div class="levels">
            <label v-for="l in LEVELS" :key="l.value" class="level" :class="[l.value || 'none', { on: (form.areas[a.key] || '') === l.value }]">
              <input v-model="form.areas[a.key]" type="radio" :name="`area-${a.key}`" :value="l.value">{{ l.label }}
            </label>
          </div>
        </fieldset>
      </div>
      <p v-if="errors.areas" class="ff-error" role="alert">{{ errors.areas }}</p>
      <p class="ff-hint">
        Admin users, permission groups, sign-in settings, API keys, integrations, the email server and the audit log stay with admins who have full access.
        A member linked to an extension also keeps its voicemail, messages and faxes, whatever is chosen here.
      </p>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { permissionGroupsAPI } from '@/services/api'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useFormErrors, useUnsavedChanges } from '@/composables/useForm'
import { STARTS } from './permissionGroupText'

const LEVELS = [{ value: '', label: 'No access' }, { value: 'view', label: 'View' }, { value: 'manage', label: 'Manage' }]

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)
const loading = ref(true)
const saving = ref(false)
const saveError = ref('')
const areas = ref([])
const users = ref(0)
const started = ref('')
const form = ref({ name: '', description: '', areas: {} })
const { dirty, markClean } = useUnsavedChanges(form)

const { errors, count: errorCount, validate } = useFormErrors(() => ({
  name: form.value.name.trim() ? '' : 'Enter a name.',
  areas: Object.values(form.value.areas).some(Boolean) ? '' : 'Open at least one area.',
}))

// Every area gets a value, so its radio buttons show one.
const all = (chosen) => Object.fromEntries(areas.value.map((a) => [a.key, chosen?.[a.key] || '']))
function start(s) {
  // Keep a name they typed; replace one a starting point filled in.
  const mine = form.value.name.trim() && form.value.name !== started.value
  form.value = { name: mine ? form.value.name : s.name, description: mine ? form.value.description : s.description, areas: all(s.areas) }
  started.value = s.name
}

async function save() {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  try {
    if (isNew.value) await permissionGroupsAPI.create(form.value)
    else await permissionGroupsAPI.update(route.params.id, form.value)
    toast?.success(`${form.value.name.trim()} ${isNew.value ? 'created' : 'saved'}`)
    markClean()
    router.push('/admin/permission-groups')
  } catch (e) {
    saveError.value = e.message || "Couldn't save the group"
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    const r = await permissionGroupsAPI.list()
    areas.value = r._meta?.areas || []
    const g = isNew.value ? null : (r.data || []).find((x) => String(x.id) === String(route.params.id))
    if (!isNew.value && !g) throw new Error("That group doesn't exist any more")
    users.value = g?.users || 0
    form.value = { name: g?.name || '', description: g?.description || '', areas: all(g?.areas) }
    markClean()
  } catch (e) {
    toast?.error(e.message || "Couldn't load the group")
    router.replace('/admin/permission-groups')
  } finally {
    loading.value = false
  }
})
</script>

<style scoped>
.starts { display: grid; grid-template-columns: repeat(auto-fit, minmax(160px, 1fr)); gap: 10px; }
.start {
  display: flex; flex-direction: column; gap: 4px; padding: 10px 12px; text-align: left; cursor: pointer; font: inherit;
  font-size: var(--text-sm); color: var(--text-primary);
  border: 1px solid var(--border-color); border-radius: var(--radius-md); background: var(--bg-card);
}
.start span { font-size: var(--text-xs); color: var(--text-muted); }
.start:hover { border-color: var(--border-hover); }
.start[aria-pressed="true"] { border-color: var(--primary-color); background: var(--primary-light); }
.areas { display: flex; flex-direction: column; }
.area {
  display: flex; align-items: center; justify-content: space-between; gap: 16px; margin: 0; padding: 12px 0; min-width: 0;
  border: none; border-top: 1px solid var(--border-color);
}
.area:first-child { border-top: none; padding-top: 0; }
.area-text { display: flex; flex-direction: column; gap: 2px; font-size: var(--text-sm); min-width: 0; }
.area-text span { font-size: var(--text-xs); color: var(--text-muted); }
.levels { display: flex; flex-shrink: 0; border: 1px solid var(--border-color); border-radius: var(--radius-sm); overflow: hidden; }
.level { padding: 6px 12px; font-size: var(--text-xs); color: var(--text-secondary); cursor: pointer; white-space: nowrap; }
.level + .level { border-left: 1px solid var(--border-color); }
.level input { position: absolute; opacity: 0; width: 1px; height: 1px; }
.level.on { font-weight: var(--font-semibold); color: var(--text-primary); background: var(--bg-hover); }
.level.on.view, .level.on.manage { color: var(--primary-color); background: var(--primary-light); }
.level:focus-within { outline: 2px solid var(--primary-color); outline-offset: -2px; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
@media (max-width: 640px) {
  .area { flex-direction: column; align-items: stretch; gap: 8px; }
  .level { flex: 1; text-align: center; padding: 9px 6px; }
}
</style>
