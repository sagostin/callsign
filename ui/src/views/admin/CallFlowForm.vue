<template>
  <FormPage
    :title="isNew ? 'New Call Flow' : 'Edit Call Flow'"
    subtitle="A number whose calls go to one of two or more destinations, switched by dialing a code or on the Call Flows page."
    back-to="/admin/call-flows?view=switches"
    back-label="Back to Call Flows"
    :loading="loading"
    :saving="saving"
    :dirty="dirty"
    :error="saveError"
    :error-count="errorCount"
    :save-label="isNew ? 'Create Call Flow' : 'Save Changes'"
    @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="cf-name" name="name" required :error="errors.name" full>
        <input id="cf-name" v-model="form.name" type="text" class="input-field" placeholder="e.g. Day/Night Mode" />
      </FormField>
      <FormField label="Extension" for="cf-ext" name="extension" required :error="errors.extension"
        hint="Route calls here; they follow the active state.">
        <input id="cf-ext" v-model="form.extension" type="text" class="input-field mono" inputmode="numeric" placeholder="e.g. 30" />
      </FormField>
      <FormField label="Toggle code" for="cf-fc" name="feature_code" optional :error="errors.feature_code"
        hint="Another code that picks this flow when switching it from a phone.">
        <input id="cf-fc" v-model="form.feature_code" type="text" class="input-field mono" placeholder="e.g. *30" />
      </FormField>
      <FormField label="Description" for="cf-desc" optional full>
        <textarea id="cf-desc" v-model="form.description" rows="2" class="input-field"></textarea>
      </FormField>
      <label class="form-check">
        <input type="checkbox" v-model="form.enabled" />
        <span class="form-check-text">
          <span class="form-check-title">Enabled</span>
          <span class="form-check-desc">When off, calls to the extension aren't answered by this flow.</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="States" columns="1"
      description="Calls go to the active state. Switching moves to the next state, wrapping round to the first; the first state is announced as day mode, the others as night mode.">
      <CallFlowStates
        :states="form.destinations"
        :errors="errors"
        :current-state="isNew ? null : currentState"
        :exclude="{ type: 'call_flow', value: savedExtension, id: isNew ? '' : route.params.id }"
      />
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { callFlowsAPI } from '../../services/api'
import FormPage from '../../components/forms/FormPage.vue'
import FormSection from '../../components/forms/FormSection.vue'
import FormField from '../../components/forms/FormField.vue'
import CallFlowStates from '../../components/common/CallFlowStates.vue'
import { useDestinations } from '../../services/destinations'
import { useUnsavedChanges, useFormErrors } from '../../composables/useForm'
import { defaultCallFlowStates, callFlowErrors } from '../../composables/callFlowForm'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)
const { findType } = useDestinations()

const saving = ref(false)
const loading = ref(false)
const saveError = ref('')
// The flow's own number as loaded, so a state can't point back at it.
const savedExtension = ref('')
const currentState = ref(null)

const form = ref({
  name: '',
  extension: '',
  feature_code: '',
  description: '',
  enabled: true,
  destinations: defaultCallFlowStates()
})

const { dirty, markClean } = useUnsavedChanges(form)
const { errors, count: errorCount, validate } = useFormErrors(() => callFlowErrors(form.value, findType))

const save = async () => {
  saveError.value = ''
  if (!validate()) return

  saving.value = true
  try {
    const payload = {
      name: form.value.name,
      extension: form.value.extension,
      feature_code: form.value.feature_code,
      description: form.value.description,
      enabled: form.value.enabled,
      destinations: form.value.destinations
    }

    if (isNew.value) {
      await callFlowsAPI.create(payload)
      toast?.success(`Call flow "${form.value.name}" created`)
    } else {
      await callFlowsAPI.update(route.params.id, payload)
      toast?.success(`Call flow "${form.value.name}" updated`)
    }

    markClean()
    router.push('/admin/call-flows?view=switches')
  } catch (err) {
    console.error('Failed to save call flow:', err)
    saveError.value = err.message || 'Failed to save call flow'
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  if (!isNew.value && route.params.id) {
    loading.value = true
    try {
      const res = await callFlowsAPI.get(route.params.id)
      const d = res.data
      savedExtension.value = d.extension || ''
      currentState.value = d.current_state || 0
      form.value = {
        name: d.name || '',
        extension: d.extension || '',
        feature_code: d.feature_code || '',
        description: d.description || '',
        enabled: d.enabled !== false,
        destinations: (d.destinations || []).map(dest => ({
          label: dest.label || '',
          dest_type: dest.dest_type || 'extension',
          dest_value: dest.dest_value || '',
          sound: dest.sound || ''
        }))
      }
      if (form.value.destinations.length < 2) {
        form.value.destinations = defaultCallFlowStates()
      }
      markClean()
    } catch (err) {
      console.error('Failed to load call flow:', err)
      toast?.error(err.message || 'Failed to load call flow')
    } finally {
      loading.value = false
    }
  }
})
</script>
