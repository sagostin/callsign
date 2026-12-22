// Load and save one scope's inherited settings for <InheritedSettings>.
// load() returns the API response; save(module, key, value, locked) sets
// or clears one value and returns the scope's refreshed list.
import { ref } from 'vue'

const listOf = (res) => (Array.isArray(res) ? res : Array.isArray(res?.data) ? res.data : [])

export function useInheritedSettings(load, save, toast) {
  const settings = ref([])
  const loading = ref(false)
  const busy = ref(null)

  async function refresh() {
    loading.value = true
    try {
      settings.value = listOf(await load())
    } catch (e) {
      toast?.error?.(e.message || 'Failed to load settings')
    } finally {
      loading.value = false
    }
  }

  async function set(s, value, locked) {
    busy.value = `${s.module}.${s.key}`
    try {
      settings.value = listOf(await save(s.module, s.key, value, locked))
      toast?.success?.(value === null ? `${s.label}: inheriting again` : `${s.label} saved`)
    } catch (e) {
      toast?.error?.(e.response?.data?.error || e.message || `Failed to save ${s.label}`)
      await refresh() // put the control back
    } finally {
      busy.value = null
    }
  }

  return { settings, loading, busy, refresh, set }
}
