import { ref } from 'vue'
import { systemAPI } from '@/services/api'

// The servers that share the load. Empty when one works alone, and then
// nothing asks which server something is on.
export function useServers() {
  const servers = ref([])
  const here = ref('') // the one that answers this page
  const load = async () => {
    try {
      const { data, _meta } = await systemAPI.listServers()
      const sharing = (data || []).filter((s) => s.address)
      here.value = _meta?.here || ''
      servers.value = sharing.length > 1 ? sharing : []
    } catch { /* the page just doesn't say */ }
  }
  return { servers, here, loadServers: load }
}
