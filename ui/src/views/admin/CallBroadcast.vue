<template>
  <div>
    <div class="view-header">
      <div class="header-content">
        <h2>Call Broadcast</h2>
        <p class="text-muted text-sm">Call a list of people and play them a message.</p>
      </div>
      <div class="header-actions">
        <button v-if="enabled && tab === 'broadcasts'" class="btn-primary" @click="router.push('/admin/call-broadcast/new')">
          <PlusIcon class="btn-icon" /> New Broadcast
        </button>
      </div>
    </div>

    <p v-if="!enabled" class="note">
      Call broadcast is turned off for this tenant. Turn it on in <router-link to="/admin/settings">Tenant Settings</router-link>, under Modules.
    </p>

    <div class="tabs" role="tablist">
      <button role="tab" :aria-selected="tab === 'broadcasts'" class="tab" :class="{ active: tab === 'broadcasts' }" @click="tab = 'broadcasts'">Broadcasts</button>
      <button role="tab" :aria-selected="tab === 'optouts'" class="tab" :class="{ active: tab === 'optouts' }" @click="tab = 'optouts'">Do not call</button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>

    <DataTable v-else-if="tab === 'broadcasts'" :columns="columns" :data="rows" actions
      :loading="!loaded" empty="A broadcast calls a list of people and plays them a message." :add="enabled ? 'New Broadcast' : ''" @add="router.push('/admin/call-broadcast/new')">
      <template #name="{ row }">
        <router-link class="name" :to="`/admin/call-broadcast/${row.id}`">{{ row.name }}</router-link>
        <span v-if="row.note" class="sub warn">{{ row.note }}</span>
        <span v-else-if="row.scheduled_local" class="sub">Starts {{ localTime(row.scheduled_local) }}</span>
        <span v-else-if="row.waiting" class="sub">Waiting for calling hours</span>
      </template>
      <template #status="{ value }"><StatusBadge :status="value" /></template>
      <template #progress="{ row }">{{ row.total - row.counts.pending - row.counts.calling }} of {{ row.total }}</template>
      <template #actions="{ row }">
        <button class="btn-link" @click="router.push(`/admin/call-broadcast/${row.id}`)">Open</button>
        <button v-if="row.status !== 'running'" class="btn-link danger" @click="remove(row)">Delete</button>
      </template>
    </DataTable>

    <template v-else>
      <p class="note">Broadcasts skip these numbers. People who press 9 after a message are added here.</p>
      <form class="add" @submit.prevent="addOptOut">
        <label for="bc-optout" class="sr-only">Number</label>
        <input id="bc-optout" v-model="newNumber" class="input-field" placeholder="Phone number">
        <button class="btn-primary" :disabled="!newNumber.trim() || adding">{{ adding ? 'Adding…' : 'Add' }}</button>
      </form>
      <DataTable :columns="optOutColumns" :data="optOuts" actions pagination :page-size="25" empty="Nobody is on the list.">
        <template #created_at="{ value }">{{ new Date(value).toLocaleDateString() }}</template>
        <template #campaign_id="{ value }">{{ value ? 'Pressed 9 on a call' : 'Added by hand' }}</template>
        <template #actions="{ row }">
          <button class="btn-link danger" @click="removeOptOut(row)">Remove</button>
        </template>
      </DataTable>
    </template>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, onUnmounted, inject } from 'vue'
import { useRouter } from 'vue-router'
import { Plus as PlusIcon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { broadcastAPI } from '../../services/api'
import { isModuleEnabled } from '../../services/modules'

const router = useRouter()
const toast = inject('toast')
const enabled = computed(() => isModuleEnabled('call_broadcast'))
const tab = ref('broadcasts')

const columns = [
  { key: 'name', label: 'Name' },
  { key: 'status', label: 'Status', width: '130px' },
  { key: 'progress', label: 'Called', width: '130px' },
  { key: 'answered', label: 'Answered', width: '100px' }
]
const optOutColumns = [
  { key: 'number', label: 'Number' },
  { key: 'campaign_id', label: 'How' },
  { key: 'created_at', label: 'Since' }
]

const campaigns = ref([])
const optOuts = ref([])
const loadError = ref('')
const loaded = ref(false)
const newNumber = ref('')
const adding = ref(false)

const rows = computed(() => campaigns.value.map((c) => ({
  ...c, total: c.counts.total, progress: c.counts.progress, answered: c.counts.answered
})))

const localTime = (s) => new Date(s).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })

const load = async () => {
  try {
    const [list, outs] = await Promise.all([broadcastAPI.list(), broadcastAPI.listOptOuts()])
    campaigns.value = list.data || []
    optOuts.value = outs.data || []
    loadError.value = ''
    loaded.value = true
  } catch (e) {
    loadError.value = e.message || "The broadcasts couldn't be loaded."
  }
}

// Follow broadcasts under way.
let timer = null
onMounted(() => {
  load()
  timer = setInterval(() => {
    if (!document.hidden && campaigns.value.some((c) => c.status === 'running' || c.status === 'scheduled')) load()
  }, 10000)
})
onUnmounted(() => clearInterval(timer))

const remove = async (row) => {
  if (!(await askFirst(`Delete "${row.name}" and its results?`, 'Delete'))) return
  try {
    await broadcastAPI.delete(row.id)
    toast?.success('Broadcast deleted')
    await load()
  } catch (e) {
    toast?.error(e.message || "The broadcast couldn't be deleted.")
  }
}

const addOptOut = async () => {
  adding.value = true
  try {
    optOuts.value = (await broadcastAPI.addOptOuts([newNumber.value])).data || []
    newNumber.value = ''
  } catch (e) {
    toast?.error(e.message || "The number couldn't be added.")
  } finally {
    adding.value = false
  }
}

const removeOptOut = async (row) => {
  if (!(await askFirst(`Let broadcasts call ${row.number} again?`, 'Allow calls', { danger: false }))) return
  try {
    await broadcastAPI.removeOptOut(row.id)
    optOuts.value = optOuts.value.filter((o) => o.id !== row.id)
  } catch (e) {
    toast?.error(e.message || "The number couldn't be removed.")
  }
}
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; }
.btn-primary { display: flex; align-items: center; gap: 6px; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; background: var(--primary-color); color: white; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-icon { width: 14px; height: 14px; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.btn-link.danger { color: #dc2626; }
.tabs { display: flex; gap: 4px; border-bottom: 1px solid var(--border-color); margin-bottom: 16px; }
.tab { background: none; border: none; border-bottom: 2px solid transparent; padding: 8px 12px; font-size: 13px; font-weight: 500; color: var(--text-muted); cursor: pointer; }
.tab.active { color: var(--primary-color); border-bottom-color: var(--primary-color); }
.note { font-size: 13px; color: var(--text-muted); margin: 0 0 16px; }
.name { font-weight: 600; color: inherit; }
.sub { display: block; font-size: 12px; color: var(--text-muted); }
.sub.warn { color: #b45309; }
.add { display: flex; gap: 8px; margin-bottom: 16px; max-width: 360px; }
.input-field { flex: 1; min-width: 0; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; }
.form-error { color: #b91c1c; font-size: 13px; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
</style>
