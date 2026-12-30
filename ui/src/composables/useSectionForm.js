// Loads and saves one settings section shown in a SectionForm.
//   load()      returns the form's values
//   save(form)  saves them, and returns what is stored now
//   rules(form) returns { field: message }
// A refusal that names a field ({ error, field }) shows beside that field.
import { ref, onMounted } from 'vue'
import { useUnsavedChanges, useFormErrors, useRefusals } from './useForm'

export function useSectionForm({ empty, load, save, rules }) {
  const form = ref({ ...empty })
  const loading = ref(true)
  const loadError = ref('')
  const saving = ref(false)
  const saved = ref(false)
  const error = ref('')
  let stored = { ...empty }

  const { dirty, markClean } = useUnsavedChanges(form, { sections: true })
  const { refuse, refusal } = useRefusals(form)
  const { errors, count: errorCount, validate, reset } = useFormErrors(() => {
    const out = { ...(rules?.(form.value) || {}) }
    for (const k of Object.keys(form.value)) out[k] = out[k] || refusal(k)
    return out
  })

  const show = (values) => {
    stored = { ...empty, ...values }
    form.value = { ...stored }
    markClean()
    reset()
  }
  async function refresh() {
    loading.value = true
    loadError.value = ''
    try {
      show(await load())
    } catch (e) {
      loadError.value = e.message || 'the server didn’t answer'
    } finally {
      loading.value = false
    }
  }
  async function submit() {
    if (saving.value) return
    error.value = ''
    saved.value = false
    if (!validate()) return
    saving.value = true
    try {
      show(await save(form.value))
      saved.value = true
    } catch (e) {
      const field = e.data?.field
      if (field && field in form.value) {
        refuse(field, e.message)
        validate()
      } else {
        error.value = e.message || 'Couldn’t save'
      }
    } finally {
      saving.value = false
    }
  }
  const undo = () => { error.value = ''; saved.value = false; show(stored) }

  onMounted(refresh)
  return { form, loading, loadError, saving, saved, error, dirty, errors, errorCount, refresh, submit, undo }
}
