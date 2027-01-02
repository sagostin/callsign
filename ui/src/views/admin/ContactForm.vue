<template>
  <FormPage
    :title="isNew ? 'New Contact' : 'Edit Contact'"
    back-to="/admin/contacts" back-label="Contacts"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Create Contact' : 'Save Changes'" @save="save"
  >
    <FormSection title="Who it is">
      <FormField label="First name" for="ct-first" name="name" :error="errors.name">
        <input id="ct-first" v-model="form.first_name" class="input-field" maxlength="128" autocomplete="off">
      </FormField>
      <FormField label="Last name" for="ct-last">
        <input id="ct-last" v-model="form.last_name" class="input-field" maxlength="128" autocomplete="off">
      </FormField>
      <FormField label="Company" for="ct-company">
        <input id="ct-company" v-model="form.company" class="input-field" maxlength="128" autocomplete="off">
      </FormField>
      <FormField label="Job title" for="ct-title" optional>
        <input id="ct-title" v-model="form.title" class="input-field" maxlength="128" autocomplete="off">
      </FormField>
      <FormField label="Name on calls" for="ct-display" optional full hint="Left empty, calls show the first and last name, or the company.">
        <input id="ct-display" v-model="form.display_name" class="input-field" maxlength="128" autocomplete="off">
      </FormField>
    </FormSection>

    <FormSection title="How to reach them">
      <FormField label="Phone" for="ct-phone" name="phone" :error="errors.phone">
        <input id="ct-phone" v-model="form.phone" class="input-field" type="tel" maxlength="60" :placeholder="locale.example">
      </FormField>
      <FormField label="Mobile" for="ct-mobile">
        <input id="ct-mobile" v-model="form.mobile_phone" class="input-field" type="tel" maxlength="60">
      </FormField>
      <FormField label="Other phone" for="ct-other" optional>
        <input id="ct-other" v-model="form.phone_alt" class="input-field" type="tel" maxlength="60">
      </FormField>
      <FormField label="Email" for="ct-email" optional>
        <input id="ct-email" v-model="form.email" class="input-field" type="email" maxlength="255">
      </FormField>
      <FormField label="Notes" for="ct-notes" full optional>
        <textarea id="ct-notes" v-model="form.notes" class="input-field" rows="3" maxlength="2000"></textarea>
      </FormField>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { contactsAPI } from '@/services/api'
import { labelOf } from '@/services/contacts'
import { useLocale } from '@/services/locale'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'

const FIELDS = ['first_name', 'last_name', 'display_name', 'company', 'title', 'phone', 'mobile_phone', 'phone_alt', 'email', 'notes']

const toast = inject('toast', null)
const locale = useLocale()
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)
const loading = ref(false)
const saving = ref(false)
const saveError = ref('')
const form = ref(Object.fromEntries(FIELDS.map((f) => [f, ''])))
const { dirty, markClean } = useUnsavedChanges(form)
const has = (...fields) => fields.some((f) => form.value[f].trim())
const { errors, count: errorCount, validate } = useFormErrors(() => ({
  name: has('first_name', 'last_name', 'display_name', 'company') ? '' : 'Enter a name or a company.',
  phone: has('phone', 'mobile_phone', 'phone_alt', 'email') ? '' : 'Enter a phone number or an email address.',
}))

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  try {
    if (isNew.value) await contactsAPI.create(form.value)
    else await contactsAPI.update(route.params.id, form.value)
    toast?.success(`${labelOf(form.value)} ${isNew.value ? 'added' : 'saved'}`)
    markClean()
    router.push('/admin/contacts')
  } catch (err) {
    saveError.value = err.message || "The contact couldn't be saved"
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  if (isNew.value) return
  loading.value = true
  try {
    const { data } = await contactsAPI.get(route.params.id)
    form.value = Object.fromEntries(FIELDS.map((f) => [f, data[f] || '']))
    markClean()
  } catch (err) {
    saveError.value = err.message || "The contact couldn't be loaded"
  } finally {
    loading.value = false
  }
})
</script>
