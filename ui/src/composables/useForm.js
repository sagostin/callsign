// Shared state for create/edit forms: unsaved-change tracking and inline
// validation. Used with components/forms/FormPage, FormSection and FormField.
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { askLeave } from './useAsk'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'

const snapshot = (value) => JSON.stringify(value ?? null)

// Tracks whether `source` (a ref or getter) has changed since the last
// markClean(). Call markClean() once the record has loaded and again after a
// successful save. With `guard` on (the default) leaving the page — by route
// change or closing the tab — asks first while there are unsaved changes.
// `sections` also asks when only ?section= changes (a SettingsLayout page).
export function useUnsavedChanges(source, { guard = true, sections = false } = {}) {
  const read = typeof source === 'function' ? source : () => source.value
  const baseline = ref(snapshot(read()))
  const dirty = computed(() => snapshot(read()) !== baseline.value)

  const markClean = () => { baseline.value = snapshot(read()) }

  if (guard) {
    onBeforeRouteLeave(() => {
      if (!dirty.value) return true
      return askLeave()
    })
    if (sections) {
      onBeforeRouteUpdate((to, from) => {
        if (!dirty.value || to.query.section === from.query.section) return true
        return askLeave()
      })
    }
    const onUnload = (e) => {
      if (!dirty.value) return
      e.preventDefault()
      e.returnValue = ''
    }
    onMounted(() => window.addEventListener('beforeunload', onUnload))
    onBeforeUnmount(() => window.removeEventListener('beforeunload', onUnload))
  }

  return { dirty, markClean }
}

// Inline validation. `rules` returns { field: 'message' | '' }. Errors stay
// hidden until the first validate() (the first save attempt), so a fresh form
// isn't covered in red; after that they update as the user types.
export function useFormErrors(rules) {
  const attempted = ref(false)
  const all = computed(() => {
    const out = {}
    for (const [k, v] of Object.entries(rules() || {})) if (v) out[k] = v
    return out
  })
  const errors = computed(() => (attempted.value ? all.value : {}))
  // count is what the user sees (0 until the first save attempt); isValid
  // and validate() always look at every rule.
  const count = computed(() => Object.keys(errors.value).length)
  const isValid = computed(() => Object.keys(all.value).length === 0)

  // Marks the form as submitted; returns whether it may be saved. Moves focus
  // to the first field in error (by its [data-field] or #id).
  function validate() {
    attempted.value = true
    if (isValid.value) return true
    const first = Object.keys(all.value)[0]
    requestAnimationFrame(() => {
      const el = document.querySelector(`[data-field="${first}"] :is(input, select, textarea)`) || document.getElementById(first)
      el?.focus?.()
    })
    return false
  }

  const reset = () => { attempted.value = false }

  return { errors, count, isValid, validate, reset }
}

// What the server refused about one field ("another trunk has that name"),
// shown by the field until its value changes. Use refusal('name') in the
// rules given to useFormErrors, and refuse('name', message) after a save.
export function useRefusals(form) {
  const refused = ref({})
  const refuse = (field, message) => { refused.value = { ...refused.value, [field]: { value: form.value[field], message } } }
  const refusal = (field) => {
    const r = refused.value[field]
    return r && r.value === form.value[field] ? r.message : ''
  }
  return { refuse, refusal }
}

// Brings the first message about a field into view, on a page whose Save is
// far from it.
export function showProblem() {
  requestAnimationFrame(() => document.querySelector('.is-problem, .ch-error, .text-bad[role=alert]')?.scrollIntoView({ block: 'center' }))
}
