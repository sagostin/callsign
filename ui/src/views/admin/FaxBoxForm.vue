<template>
  <FormPage
    :title="isNew ? 'New Fax Box' : 'Edit Fax Box'"
    subtitle="Receives faxes and keeps them, and sends faxes from its number."
    :back-to="backTo" back-label="Fax Server"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Create Fax Box' : 'Save Changes'" @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="fb-name" name="name" required :error="errors.name">
        <input id="fb-name" v-model="form.name" type="text" class="input-field" placeholder="Sales fax">
      </FormField>
      <FormField label="Extension" for="fb-ext" name="extension" optional :error="errors.extension"
        hint="The person on this extension sees the box's faxes in their portal. Admins see every box.">
        <input id="fb-ext" v-model.trim="form.extension" type="text" class="input-field" list="fb-extensions" autocomplete="off">
        <datalist id="fb-extensions">
          <option v-for="e in extensions" :key="e.id" :value="e.extension">{{ e.name }}</option>
        </datalist>
      </FormField>
    </FormSection>

    <FormSection title="Sending">
      <FormField label="Number" for="fb-did" optional
        hint="Faxes go out from this number. To receive faxes on it, open the number and point it at this box.">
        <select id="fb-did" v-model="form.did" class="input-field">
          <option value="">None</option>
          <option v-if="form.did && !numbers.some((n) => n.value === form.did)" :value="form.did">{{ form.did }}</option>
          <option v-for="n in numbers" :key="n.value" :value="n.value">{{ n.label }}</option>
        </select>
      </FormField>
      <FormField label="Caller ID name" for="fb-cid" optional>
        <input id="fb-cid" v-model="form.caller_id_name" type="text" class="input-field">
      </FormField>
      <FormField label="Page header" for="fb-header" optional full hint="Printed at the top of each page you send.">
        <input id="fb-header" v-model="form.header" type="text" class="input-field">
      </FormField>
    </FormSection>

    <FormSection title="Receiving">
      <label class="form-check">
        <input v-model="form.email_on_receive" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">Email received faxes</span>
          <span class="form-check-desc">The box's Delivery tab can also send faxes to other places.</span>
        </span>
      </label>
      <FormField v-if="form.email_on_receive" label="Email to" for="fb-emails" name="emails" optional full :error="errors.emails"
        hint="One or more addresses, with commas between them.">
        <input id="fb-emails" v-model="form.emails" type="text" inputmode="email" class="input-field" placeholder="fax@example.com" autocomplete="off" spellcheck="false">
      </FormField>
      <FormField label="Keep faxes for (days)" for="fb-days" name="retention_days" optional :error="errors.retention_days" :hint="daysHint">
        <input id="fb-days" v-model="form.retention_days" type="text" inputmode="numeric" class="input-field" :disabled="!!retention?.locked_by">
      </FormField>
    </FormSection>

    <FormSection v-if="!isNew" title="Delete">
      <div class="ff-full">
        <p class="text-muted text-sm del-text">Numbers and menus that send faxes to this box stop receiving them. Faxes already here stay in the log.</p>
        <button type="button" class="btn-secondary danger" :disabled="deleting" @click="remove">Delete fax box</button>
      </div>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { numbersAPI, extensionsAPI, faxAPI, tenantSettingsAPI } from '@/services/api'
import { formatPhoneNumber } from '@/utils/formatters'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)
const backTo = computed(() => (isNew.value ? '/admin/fax' : `/admin/fax?box=${route.params.id}`))

const loading = ref(!!route.params.id)
const saving = ref(false)
const saveError = ref('')
const numbers = ref([])
const extensions = ref([])
const retention = ref(null) // the tenant's own setting
const savedDays = ref('')

const form = ref({
  name: '',
  extension: '',
  did: '',
  caller_id_name: '',
  header: '',
  email_on_receive: true,
  emails: '',
  retention_days: '',
})

const daysHint = computed(() => {
  if (retention.value?.locked_by) return "This is set for everyone and can't be changed here."
  const v = retention.value?.value
  const usual = v === undefined || v === null ? "the tenant's setting" : +v === 0 ? "the tenant's setting, which keeps them for good" : `the tenant's setting, ${v} days`
  return `Older faxes are deleted, with their documents. 0 keeps them for good; empty follows ${usual}.`
})
const emailList = () => form.value.emails.split(/[,;\s]+/).filter(Boolean)

const { dirty, markClean } = useUnsavedChanges(form)
const { errors, count: errorCount, validate } = useFormErrors(() => {
  const f = form.value
  const bad = f.email_on_receive ? emailList().find((a) => !/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(a)) : ''
  const days = String(f.retention_days).trim()
  return {
    name: f.name.trim() ? '' : 'Give the fax box a name',
    extension: /^[0-9*#]*$/.test(f.extension) ? '' : 'An extension is made of digits',
    emails: bad ? `"${bad}" isn't an email address` : '',
    retention_days: !days || (/^\d+$/.test(days) && +days <= 3650) ? '' : 'Enter a number of days up to 3650, or leave it empty',
  }
})

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  const f = form.value
  const data = {
    name: f.name.trim(),
    extension: f.extension,
    did: f.did,
    caller_id_name: f.caller_id_name.trim(),
    header: f.header.trim(),
    email_on_receive: f.email_on_receive,
    notify_emails: emailList(),
  }
  // Only when it changed: a locked value refuses any write.
  const days = String(f.retention_days).trim()
  if (days !== savedDays.value) data.retention_days = days === '' ? null : Number(days)
  try {
    const { data: box } = isNew.value ? await faxAPI.createBox(data) : await faxAPI.updateBox(route.params.id, data)
    toast?.success(`Fax box "${data.name}" ${isNew.value ? 'created' : 'saved'}`)
    markClean()
    router.push(`/admin/fax?box=${box.id}`)
  } catch (e) {
    saveError.value = e.message || "Couldn't save the fax box"
  } finally {
    saving.value = false
  }
}

const deleting = ref(false)
const remove = async () => {
  if (!(await askFirst(`Delete the fax box "${form.value.name}"? Faxes sent to it are refused from now on.`, 'Delete'))) return
  deleting.value = true
  try {
    await faxAPI.deleteBox(route.params.id)
    markClean()
    toast?.success('Fax box deleted')
    router.push('/admin/fax')
  } catch (e) {
    toast?.error(e.message || "Couldn't delete the fax box")
  } finally {
    deleting.value = false
  }
}

const loadLists = async () => {
  const [n, e, s] = await Promise.allSettled([numbersAPI.list(), extensionsAPI.list(), tenantSettingsAPI.listSettingValues()])
  if (n.status === 'fulfilled') {
    numbers.value = (n.value.data || []).filter((x) => x.destination_number)
      .map((x) => ({ value: x.destination_number, label: formatPhoneNumber(x.destination_number) }))
  }
  if (e.status === 'fulfilled') {
    extensions.value = (e.value.data || []).map((x) => ({ id: x.id, extension: x.extension, name: x.effective_caller_id_name || '' }))
  }
  if (s.status === 'fulfilled') retention.value = (s.value.data || []).find((x) => x.module === 'fax' && x.key === 'retention_days') || null
}

onMounted(async () => {
  loadLists()
  if (isNew.value) return
  try {
    const { data: b } = await faxAPI.getBox(route.params.id)
    savedDays.value = b.retention_days === null || b.retention_days === undefined ? '' : String(b.retention_days)
    form.value = {
      name: b.name || '',
      extension: b.extension || '',
      did: b.did || '',
      caller_id_name: b.caller_id_name || '',
      header: b.header || '',
      email_on_receive: b.email_on_receive !== false,
      emails: (b.notify_emails || []).join(', '),
      retention_days: savedDays.value,
    }
    markClean()
    loading.value = false
  } catch (e) {
    toast?.error(e.message || "Couldn't load the fax box")
    router.replace('/admin/fax')
  }
})
</script>
