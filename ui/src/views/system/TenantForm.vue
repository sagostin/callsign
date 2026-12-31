<template>
  <SettingsLayout :key="tenantId" :title="tenant?.name || 'Tenant'" :subtitle="tenant?.domain" back-to="/system/tenants" back-label="Tenants" :groups="groups">
    <template #actions>
      <router-link :to="`/t/${tenantId}/admin`" class="btn btn-secondary">Open its admin pages</router-link>
    </template>
    <template #default="{ section }">
      <TenantBasics v-if="section === 'general'" :tenant-id="tenantId" @loaded="tenant = $event" />
      <TenantLimits v-else-if="section === 'limits'" :tenant-id="tenantId" />
      <template v-else-if="section === 'features'">
        <p v-if="modulesError" role="alert">{{ modulesError }} <button type="button" class="btn btn-secondary btn-sm" @click="loadModules">Try again</button></p>
        <p v-else-if="!modules.length" role="status">Loading…</p>
        <ModuleSwitches v-else title="Features" description="Turn whole features on or off for this tenant. &quot;Plan default&quot; follows its plan."
          :modules="modules" :save="saveModule" @update="modules = $event" />
      </template>
      <TenantRouting v-else-if="section === 'routing'" :tenant-id="tenantId" />
      <template v-else-if="section === 'server'">
        <TenantMove v-if="tenant" :key="tenant.id" :tenant="tenant" />
        <p v-else role="status">{{ loadError || 'Loading…' }}</p>
      </template>
      <TenantExports v-else-if="section === 'export'" :tenant-id="tenantId" />
      <template v-else-if="section === 'delete'">
        <TenantDelete v-if="tenant" :tenant="tenant" />
        <p v-else role="status">{{ loadError || 'Loading…' }}</p>
      </template>
    </template>
  </SettingsLayout>
</template>

<script setup>
import { ref, computed, watch } from 'vue'
import { useRoute } from 'vue-router'
import { Building, Package, Gauge, Trash2, Download, Split, Server } from 'lucide-vue-next'
import SettingsLayout from '@/components/settings/SettingsLayout.vue'
import ModuleSwitches from '@/components/settings/ModuleSwitches.vue'
import TenantBasics from '@/components/system/TenantBasics.vue'
import TenantLimits from '@/components/system/TenantLimits.vue'
import TenantRouting from '@/components/system/TenantRouting.vue'
import TenantMove from '@/components/system/TenantMove.vue'
import TenantExports from '@/components/system/TenantExports.vue'
import TenantDelete from '@/components/system/TenantDelete.vue'
import { useServers } from '@/composables/useServers'
import { systemAPI } from '@/services/api'

// One tenant, for the system admin. New ones come from the setup wizard.
const route = useRoute()
const tenantId = ref(route.params.id)
watch(() => route.params.id, (id) => { if (id) tenantId.value = id }) // gone while leaving the page
const tenant = ref(null) // as saved: the title, and what Delete names
const loadError = ref('')

const { servers, loadServers } = useServers()
loadServers()
const groups = computed(() => [
  { title: 'Tenant', items: [
    { id: 'general', label: 'General', icon: Building },
    { id: 'limits', label: 'Limits', icon: Gauge },
    { id: 'features', label: 'Features', icon: Package },
    { id: 'routing', label: 'Call routing', icon: Split },
    ...(servers.value.length ? [{ id: 'server', label: 'Server', icon: Server }] : []),
  ] },
  { title: 'Data', items: [
    { id: 'export', label: 'Export', icon: Download },
    { id: 'delete', label: 'Delete', icon: Trash2 },
  ] },
])

const modules = ref([])
const modulesError = ref('')
const loadModules = async () => {
  try {
    const res = await systemAPI.getTenantModules(tenantId.value)
    modules.value = Array.isArray(res.data) ? res.data : []
    modulesError.value = ''
  } catch (e) {
    modulesError.value = `The features couldn't be loaded: ${e.message}`
  }
}
const saveModule = (key, enabled) => systemAPI.setTenantModule(tenantId.value, key, enabled)

watch(tenantId, async (id) => {
  tenant.value = null
  modules.value = []
  loadError.value = ''
  loadModules()
  try {
    tenant.value = (await systemAPI.getTenant(id)).data
  } catch (e) {
    loadError.value = `The tenant couldn't be loaded: ${e.message}`
  }
}, { immediate: true })
</script>
