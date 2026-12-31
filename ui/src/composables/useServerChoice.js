import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useServers } from '@/composables/useServers'

// For pages that show what one server is doing. The choice is in the address
// (?server=), so it can be linked to; without one, it's the server that
// answers. server is '' when one works alone, and then there's no choice.
// load is called with it once it's known, and after each change.
export function useServerChoice(load) {
  const route = useRoute()
  const router = useRouter()
  const { servers, here, loadServers } = useServers()
  const known = ref(false)
  const server = computed({
    get: () => {
      if (!servers.value.length) return ''
      const asked = String(route.query.server || '')
      return servers.value.some((s) => s.name === asked) ? asked : here.value
    },
    set: (name) => router.replace({ query: { ...route.query, server: name } }),
  })
  watch(() => (known.value ? server.value : null), (name) => { if (name !== null) load(name) })
  onMounted(async () => {
    await loadServers()
    known.value = true
  })
  return { servers, server, loadServers }
}
