<template>
  <SectionForm :loading="first" :load-error="loadError" :saving="busy" :saved="saved" :dirty="dirty" :error="error"
    :error-count="tried ? problems : 0" @save="submit" @undo="undo" @retry="start">
    <FormSection v-if="title" :title="title" :description="description">
      <InheritedSettings :scope="scope" :settings="shown" :busy="busy" @set="set" />
    </FormSection>
    <InheritedSettings v-else :scope="scope" :settings="shown" :busy="busy" @set="set" />
  </SectionForm>
</template>

<script setup>
// The settings a scope passes down, or some of them (`only` a module), with
// their Save button.
import { computed, onMounted, ref } from 'vue'
import SectionForm from './SectionForm.vue'
import InheritedSettings from './InheritedSettings.vue'
import FormSection from '@/components/forms/FormSection.vue'
import { useInheritedSettings } from '@/composables/useInheritedSettings'
import { hasFullAccess } from '@/services/access'
import { showProblem, useUnsavedChanges } from '@/composables/useForm'

const props = defineProps({
  scope: { type: String, required: true },
  load: { type: Function, required: true },
  save: { type: Function, required: true }, // (module, key, value, locked) => the new list
  only: { type: String, default: '' },
  title: { type: String, default: '' },
  description: { type: String, default: '' },
})
const emit = defineEmits(['saved'])

const first = ref(true)
const loadError = ref('')
const error = ref('')
const saved = ref(false)
const tried = ref(false)
const s = useInheritedSettings(async () => {
  try {
    const res = await props.load()
    loadError.value = ''
    return res
  } catch (e) {
    loadError.value = e.message || 'the server didn’t answer'
    return []
  }
}, props.save)
const { busy, dirty, problems, set } = s
// How people sign in is for admins with full access.
const shown = computed(() => s.settings.value.filter((x) => (!props.only || x.module === props.only) && (x.module !== 'sign_in' || hasFullAccess())))
useUnsavedChanges(() => (dirty.value ? s.changes() : {}), { sections: true })

async function start() {
  first.value = true
  await s.refresh()
  first.value = false
}
onMounted(start)
const undo = () => { s.undo(); error.value = ''; tried.value = false }
async function submit() {
  error.value = ''
  saved.value = false
  tried.value = true
  if (busy.value) return
  if (problems.value) return showProblem()
  try {
    await s.submit()
    saved.value = true
    tried.value = false
  } catch (e) {
    error.value = e.message
  }
  emit('saved')
}
defineExpose({ dirty })
</script>
