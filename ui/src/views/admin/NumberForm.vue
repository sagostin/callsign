<template>
  <FormPage
    title="Add Number"
    subtitle="A phone number from your carrier, and where its incoming calls go first."
    back-to="/admin/routing"
    back-label="Numbers"
    :loading="loading"
    :disabled="!trunkChoices.length"
    :saving="isSaving"
    saving-label="Adding…"
    :dirty="dirty"
    :error="errorMessage || notAllowed"
    :error-count="errorCount"
    save-label="Add Number"
    @save="saveNumber"
  >
    <FormSection title="Number">
      <FormField label="Phone number" for="num-number" name="destinationNumber" required :error="errors.destinationNumber"
        hint="With + and the country code. Without +, it's read the way your country writes numbers.">
        <input id="num-number" type="tel" v-model="form.destinationNumber" class="input-field mono" :placeholder="locale.example">
      </FormField>
      <FormField label="Description" for="num-desc" optional>
        <input id="num-desc" type="text" v-model="form.description" class="input-field" placeholder="Main line, Support, etc.">
      </FormField>
      <FormField v-if="trunkChoices.length" label="Arrives on" for="num-trunk" full :hint="form.ownTrunkId === 0 ? '' : 'The trunk of your own that brings its calls.'">
        <select id="num-trunk" v-model="form.ownTrunkId" class="input-field">
          <option v-for="t in trunkChoices" :key="t.id" :value="t.id">{{ t.name }}</option>
        </select>
      </FormField>
    </FormSection>

    <FormSection title="Initial routing" columns="1" description="You can add time-based and caller-based rules after the number is created.">
      <FormField label="Send calls to" name="destination" required full :error="errors.destination">
        <DestinationPicker
          v-model:type="form.destinationType"
          v-model:target="form.destinationTarget"
          label="Initial routing"
        />
      </FormField>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { numbersAPI } from '@/services/api'
import DestinationPicker from '@/components/common/DestinationPicker.vue'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'
import { useDestinations } from '@/services/destinations'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const router = useRouter()
const { findType } = useDestinations()

const form = ref({
  destinationNumber: '',
  description: '',
  destinationType: 'extension',
  destinationTarget: '',
  ownTrunkId: null // 0 is the provider's trunks
})

const loading = ref(true)
const notAllowed = ref('')
const trunkChoices = ref([])
onMounted(async () => {
  try {
    const { _meta } = await numbersAPI.list()
    trunkChoices.value = [...(_meta?.own_trunks || []), ...(_meta?.may_add ? [{ id: 0, name: "Your provider's trunks" }] : [])]
    if (trunkChoices.value.length) {
      form.value.ownTrunkId = _meta?.may_add ? 0 : trunkChoices.value[0].id
      markClean()
    } else notAllowed.value = 'Your provider adds your numbers. Ask them for a new one.'
  } catch (e) {
    notAllowed.value = e.message || "What you may add couldn't be loaded."
  } finally {
    loading.value = false
  }
})

const isSaving = ref(false)
const errorMessage = ref('')

const { dirty, markClean } = useUnsavedChanges(form)
// A target is needed unless the type takes none (hang up).
const { errors, count: errorCount, validate } = useFormErrors(() => {
  const f = form.value
  const num = f.destinationNumber?.trim() || ''
  return {
    destinationNumber: !num ? 'Enter the phone number.'
      : /^\+?[0-9\s().-]+$/.test(num) ? '' : 'Use digits only (spaces, dashes and a leading + are fine).',
    destination: !f.destinationType || (findType(f.destinationType)?.target !== 'none' && !f.destinationTarget)
      ? 'Choose where calls to this number go.' : '',
  }
})

const saveNumber = async () => {
  if (isSaving.value) return
  errorMessage.value = ''
  if (!validate()) return

  isSaving.value = true
  errorMessage.value = ''

  try {
    const payload = {
      destination_number: form.value.destinationNumber.trim(),
      description: form.value.description.trim(),
      destination_type: form.value.destinationType,
      destination_target: form.value.destinationTarget,
      own_trunk_id: form.value.ownTrunkId || null,
      enabled: true
    }

    await numbersAPI.create(payload)
    markClean()
    router.push('/admin/routing')
  } catch (err) {
    errorMessage.value = err.message || 'Failed to create number. Please try again.'
  } finally {
    isSaving.value = false
  }
}
</script>
