<template>
  <div>
    <div class="view-header">
      <div class="header-content">
        <h2>Dial Plans</h2>
        <p class="text-muted text-sm">Your own rules for numbers people dial. They run in order, after extensions, groups, queues, feature codes and outbound routes.</p>
      </div>
      <button class="btn-primary" @click="router.push('/admin/dial-plans/new')"><PlusIcon class="btn-icon" /> New Dial Plan</button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>

    <DataTable v-else :columns="columns" :data="plans" actions
      empty="A dial plan says what happens to a number people dial, when nothing else here covers it." add="New Dial Plan" @add="router.push('/admin/dial-plans/new')">
      <template #dialplan_name="{ row }">
        <span class="name">{{ row.dialplan_name || '(no name)' }}</span>
        <span v-if="row.description" class="sub">{{ row.description }}</span>
        <span v-if="row.dialplan_context === 'public' && row.dialplan_xml" class="sub">For calls from outside, to numbers that aren't in your list</span>
        <span v-else-if="row.dialplan_context === 'public'" class="sub warn">Calls don't use this old inbound route. Set where the number goes under <router-link to="/admin/routing">Numbers</router-link>, then delete it.</span>
        <span v-else-if="row.dialplan_context === 'default'" class="sub warn">Calls don't use this one. To use it, open it and save it.</span>
        <span v-else-if="!row.dialplan_xml && !row.details?.length" class="sub warn">Does nothing yet: it has no pattern or actions.</span>
      </template>
      <template #match="{ row }">
        <span v-if="row.dialplan_xml" class="sub">Written as XML</span>
        <template v-else>
          <span v-for="d in conditions(row)" :key="d.id" class="line"><template v-if="d.condition_field !== 'destination_number'">{{ d.condition_field }} </template><code>{{ d.condition_expression }}</code></span>
        </template>
      </template>
      <template #does="{ row }">
        <template v-if="!row.dialplan_xml">
          <span v-for="d in actions(row).slice(0, 3)" :key="d.id" class="line">{{ d.action_application }} <code v-if="d.action_data">{{ d.action_data }}</code></span>
          <span v-if="actions(row).length > 3" class="sub">and {{ actions(row).length - 3 }} more</span>
        </template>
      </template>
      <template #enabled="{ row }">
        <button class="status-badge" :class="row.enabled ? 'on' : 'off'" role="switch" :aria-checked="row.enabled"
          :aria-label="row.dialplan_name" :disabled="busyId === row.id" @click="toggle(row)">{{ row.enabled ? 'On' : 'Off' }}</button>
      </template>
      <template #actions="{ row }">
        <button class="btn-link" @click="router.push(`/admin/dial-plans/${row.id}`)">Edit</button>
        <button v-if="canWriteXml || !row.dialplan_xml" class="btn-link danger" @click="remove(row)">Delete</button>
      </template>
    </DataTable>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import { useRouter } from 'vue-router'
import { Plus as PlusIcon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import { dialPlansAPI } from '../../services/api'
import { useAuth } from '../../services/auth'

const router = useRouter()
const toast = inject('toast')
const canWriteXml = useAuth().permissions.isSystemAdmin()

const columns = [
  { key: 'dialplan_order', label: 'Order', width: '80px' },
  { key: 'dialplan_name', label: 'Name' },
  { key: 'match', label: 'When' },
  { key: 'does', label: 'Does' },
  { key: 'enabled', label: 'Status', width: '90px' }
]

const plans = ref([])
const loading = ref(true)
const loadError = ref('')
const busyId = ref(null)

const conditions = (p) => (p.details || []).filter(d => d.detail_type === 'condition')
const actions = (p) => (p.details || []).filter(d => d.detail_type === 'action')

const load = async () => {
  try {
    plans.value = (await dialPlansAPI.list()).data || []
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The dial plans couldn't be loaded."
  } finally {
    loading.value = false
  }
}
onMounted(load)

const toggle = async (p) => {
  busyId.value = p.id
  try {
    await dialPlansAPI.update(p.id, { enabled: !p.enabled })
    p.enabled = !p.enabled
  } catch (e) {
    toast?.error(e.message, "The dial plan couldn't be changed")
  } finally {
    busyId.value = null
  }
}

const remove = async (p) => {
  if (!(await askFirst(`Delete the dial plan "${p.dialplan_name || '(no name)'}"?`, 'Delete'))) return
  try {
    await dialPlansAPI.delete(p.id)
    toast?.success('Dial plan deleted')
    await load()
  } catch (e) {
    toast?.error(e.message, "The dial plan couldn't be deleted")
  }
}
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; gap: 16px; margin-bottom: var(--spacing-lg); }
.btn-primary { display: flex; align-items: center; gap: 6px; flex-shrink: 0; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; background: var(--primary-color); color: white; }
.btn-icon { width: 14px; height: 14px; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.btn-link.danger { color: #dc2626; }
.name { font-weight: 600; }
.line { display: block; font-size: 12px; overflow-wrap: anywhere; }
.sub { display: block; font-size: 12px; color: var(--text-muted); }
.sub.warn { color: #b45309; }
.status-badge { border: none; padding: 4px 12px; border-radius: 4px; font-size: 12px; font-weight: 600; cursor: pointer; }
.status-badge:disabled { cursor: default; }
.status-badge.on { background: #dcfce7; color: #15803d; }
.status-badge.off { background: #f1f5f9; color: #64748b; }
.form-error { color: #b91c1c; font-size: 13px; }
</style>
