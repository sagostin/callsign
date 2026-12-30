<template>
  <div class="callblock-page">
    <div class="view-header">
      <div class="header-content">
        <h2>{{ provider ? 'Block List' : 'Call Block' }}</h2>
        <p v-if="provider" class="text-muted text-sm intro">Numbers blocked for every tenant. Tenants can't turn these off. They see that the provider's list stopped a call, but not your notes. Emergency calls and extensions are never blocked.</p>
        <p v-else class="text-muted text-sm intro">Refuse calls from numbers you don't want, and stop calls to numbers nobody should dial.<template v-if="providerBlocks"> Your provider also blocks some numbers for everyone. Call history says when it stopped a call.</template></p>
      </div>
      <div class="header-actions">
        <button class="btn-secondary for-managers" @click="openImport"><UploadIcon class="btn-icon" /> Import</button>
        <button class="btn-primary" @click="openRule()"><PlusIcon class="btn-icon" /> Block Number</button>
      </div>
    </div>

    <div class="stats-row">
      <div class="stat-card">
        <div class="stat-value">{{ activeCount }}</div>
        <div class="stat-label">Active Rules</div>
      </div>
      <div class="stat-card">
        <div class="stat-value">{{ totalHits }}</div>
        <div class="stat-label">Calls Stopped</div>
      </div>
    </div>

    <div class="toolbar">
      <div class="tabs">
        <button v-for="t in tabs" :key="t.key" class="tab" :class="{ active: filter === t.key }" :aria-pressed="filter === t.key" @click="filter = t.key">
          {{ t.label }}
        </button>
      </div>
      <input v-model="search" class="input-field search" placeholder="Search numbers and notes" aria-label="Search numbers and notes">
    </div>

    <p v-if="loadError" class="load-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <div v-else class="table-container">
      <DataTable :columns="columns" :data="shown" actions
      :loading="!loaded" :filtered="rules.length > 0" empty="No numbers are blocked. Block one to refuse its calls, or to stop calls to it." add="Block Number" @add="openRule()">
        <template #number="{ row }">
          <span class="number-value">{{ numberText(row) }}</span>
          <span v-if="matchLabel[row.match_type]" class="match-badge">{{ matchLabel[row.match_type] }}</span>
          <span v-if="row.notes" class="notes">{{ row.notes }}</span>
        </template>
        <template #direction="{ value }">{{ directionLabel[value] || value }}</template>
        <template #action="{ value }">{{ actionLabel[value] || value }}</template>
        <template #hits="{ row }">
          {{ row.hits }}
          <span v-if="row.last_hit_at" class="notes">last {{ new Date(row.last_hit_at).toLocaleString([], { dateStyle: 'short', timeStyle: 'short' }) }}</span>
        </template>
        <template #enabled="{ row }">
          <button class="status-badge" :class="row.enabled ? 'on' : 'off'" role="switch" :aria-checked="row.enabled"
            :aria-label="`Rule for ${numberText(row)}`" :disabled="busyId === row.id" @click="toggle(row)">
            {{ row.enabled ? 'On' : 'Off' }}
          </button>
        </template>
        <template #actions="{ row }">
          <button class="btn-link" @click="openRule(row)">Edit</button>
          <button class="btn-link danger" @click="remove(row)">Delete</button>
        </template>
      </DataTable>
    </div>

    <!-- Rule -->
    <div v-if="showRule" class="modal-overlay" @click.self="showRule = false" @keydown.esc="showRule = false">
      <form class="modal-card" @submit.prevent="save">
        <div class="modal-header">
          <h3>{{ form.id ? 'Edit Rule' : 'Block Number' }}</h3>
          <button type="button" class="close-btn" aria-label="Close" @click="showRule = false">×</button>
        </div>
        <div class="modal-body">
          <div class="form-row">
            <div class="form-group">
              <label for="cb-direction">Stop calls</label>
              <select id="cb-direction" v-model="form.direction" class="input-field" @change="directionChanged">
                <option value="inbound">From this number</option>
                <option value="outbound">To this number</option>
                <option value="both">From and to this number</option>
              </select>
            </div>
            <div class="form-group">
              <label for="cb-match">Match</label>
              <select id="cb-match" v-model="form.match_type" class="input-field">
                <option value="exact">One number</option>
                <option value="prefix">Numbers starting with</option>
                <option v-if="form.direction === 'inbound'" value="anonymous">Callers without a number</option>
                <option value="regex">Regular expression</option>
              </select>
            </div>
          </div>
          <div v-if="form.match_type !== 'anonymous'" class="form-group">
            <label for="cb-number">{{ form.match_type === 'regex' ? 'Pattern' : 'Number' }}</label>
            <input id="cb-number" v-model="form.number" class="input-field" :placeholder="numberHelp.placeholder">
            <span class="help-text">{{ numberHelp.text }}</span>
          </div>
          <p v-else class="help-text">Blocks callers who hide their number or whose carrier doesn't send one.</p>
          <div class="form-group">
            <label for="cb-action">The caller gets</label>
            <select id="cb-action" v-model="form.action" class="input-field">
              <option value="reject">Call declined</option>
              <option value="busy">Busy</option>
              <option v-if="form.action === 'hangup'" value="hangup">Call rejected</option>
            </select>
          </div>
          <div class="form-group">
            <label for="cb-notes">Notes</label>
            <input id="cb-notes" v-model="form.notes" class="input-field" placeholder="Why it's blocked">
          </div>
          <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn-secondary" @click="showRule = false">Cancel</button>
          <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : form.id ? 'Save' : 'Block' }}</button>
        </div>
      </form>
    </div>

    <!-- Import -->
    <div v-if="showImport" class="modal-overlay" @click.self="showImport = false" @keydown.esc="showImport = false">
      <form class="modal-card" @submit.prevent="runImport">
        <div class="modal-header">
          <h3>Import Numbers</h3>
          <button type="button" class="close-btn" aria-label="Close" @click="showImport = false">×</button>
        </div>
        <div class="modal-body">
          <div class="form-group">
            <label for="cb-import">Numbers, one per line</label>
            <textarea id="cb-import" v-model="imported.text" class="input-field" rows="8" :placeholder="`${locale.example}\n${locale.example.slice(0, -4)}*`"></textarea>
            <span class="help-text">{{ provider ? 'Write each with + and the country code. ' : '' }}End a line with * to block every number that starts that way. Up to 1000 at a time.</span>
          </div>
          <div class="form-row">
            <div class="form-group">
              <label for="cb-import-direction">Stop calls</label>
              <select id="cb-import-direction" v-model="imported.direction" class="input-field">
                <option value="inbound">From these numbers</option>
                <option value="outbound">To these numbers</option>
                <option value="both">From and to these numbers</option>
              </select>
            </div>
            <div class="form-group">
              <label for="cb-import-action">The caller gets</label>
              <select id="cb-import-action" v-model="imported.action" class="input-field">
                <option value="reject">Call declined</option>
                <option value="busy">Busy</option>
              </select>
            </div>
          </div>
          <div v-if="skipped.length" class="form-error" role="alert">
            {{ skipped.length }} not added:
            <ul><li v-for="(s, i) in skipped" :key="i"><strong>{{ s.number }}</strong>: {{ s.error }}</li></ul>
          </div>
          <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn-secondary" @click="showImport = false">{{ skipped.length ? 'Close' : 'Cancel' }}</button>
          <button type="submit" class="btn-primary" :disabled="saving || !imported.text.trim()">{{ saving ? 'Importing…' : 'Import' }}</button>
        </div>
      </form>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, inject } from 'vue'
import { Plus as PlusIcon, Upload as UploadIcon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import { routingAPI, systemAPI } from '../../services/api'
import { useLocale } from '@/services/locale'

const locale = useLocale()

// The provider's list, for every tenant, or the tenant's own.
const props = defineProps({ provider: Boolean })
const blocksAPI = props.provider ? systemAPI : routingAPI

const toast = inject('toast')

const rules = ref([])
const loaded = ref(false)
const loadError = ref('')
const providerBlocks = ref(false)
const filter = ref('all')
const search = ref('')
const busyId = ref(null)

const tabs = [
  { key: 'all', label: 'All' },
  { key: 'inbound', label: 'Incoming' },
  { key: 'outbound', label: 'Outgoing' }
]
const columns = [
  { key: 'number', label: 'Number' },
  { key: 'direction', label: 'Calls', width: '130px' },
  { key: 'action', label: 'Caller Gets', width: '120px' },
  { key: 'hits', label: 'Stopped', width: '190px' },
  { key: 'enabled', label: 'Status', width: '90px' }
]
const directionLabel = { inbound: 'Incoming', outbound: 'Outgoing', both: 'Both' }
const actionLabel = { reject: 'Declined', busy: 'Busy', hangup: 'Rejected' }
const matchLabel = { prefix: 'Starts with', regex: 'Pattern' }

const numberText = (r) => (r.match_type === 'anonymous' ? 'Callers without a number' : r.number)
// The API client puts the server's reason in message.
const errorText = (e, fallback) => e.message || fallback

const activeCount = computed(() => rules.value.filter(r => r.enabled).length)
const totalHits = computed(() => rules.value.reduce((n, r) => n + (r.hits || 0), 0))
const shown = computed(() => {
  const q = search.value.trim().toLowerCase()
  return rules.value.filter(r =>
    (filter.value === 'all' || r.direction === filter.value || r.direction === 'both') &&
    (!q || numberText(r).toLowerCase().includes(q) || (r.notes || '').toLowerCase().includes(q)))
})

const load = async () => {
  try {
    const res = await blocksAPI.listBlocks()
    rules.value = res.data || []
    providerBlocks.value = !!res._meta?.provider_blocks
    loaded.value = true
    loadError.value = ''
  } catch (e) {
    loadError.value = errorText(e, "The rules couldn't be loaded.")
  }
}
onMounted(load)

// One rule
const showRule = ref(false)
const saving = ref(false)
const formError = ref('')
const form = ref({})

const numberHelp = computed(() => ({
  prefix: { placeholder: locale.example.slice(0, -4), text: `Start with + and the country code. ${locale.example.slice(0, -4)} blocks every number that begins that way.` },
  regex: { placeholder: `^\\+?${locale.example.slice(1, -4)}\\d{4}$`, text: 'Matched against the number as the carrier sends it, so allow for a missing +.' }
}[form.value.match_type] || { placeholder: locale.example, text: props.provider ? 'With + and the country code.' : 'Written as you would dial it, or with + and the country code.' }))

const openRule = (rule) => {
  form.value = rule
    ? { id: rule.id, number: rule.number, direction: rule.direction, match_type: rule.match_type, action: rule.action, notes: rule.notes }
    : { number: '', direction: 'inbound', match_type: 'exact', action: 'reject', notes: '' }
  formError.value = ''
  showRule.value = true
}

const directionChanged = () => {
  if (form.value.direction !== 'inbound' && form.value.match_type === 'anonymous') form.value.match_type = 'exact'
}

const save = async () => {
  const { id, ...data } = form.value
  saving.value = true
  formError.value = ''
  try {
    await (id ? blocksAPI.updateBlock(id, data) : blocksAPI.createBlock(data))
    showRule.value = false
    toast?.success(id ? 'Rule saved' : 'Number blocked')
    await load()
  } catch (e) {
    formError.value = errorText(e, "The rule couldn't be saved.")
  } finally {
    saving.value = false
  }
}

const toggle = async (rule) => {
  busyId.value = rule.id
  try {
    await blocksAPI.updateBlock(rule.id, { enabled: !rule.enabled })
    await load()
  } catch (e) {
    toast?.error(errorText(e, "The rule couldn't be changed."))
  } finally {
    busyId.value = null
  }
}

const remove = async (rule) => {
  if (!(await askFirst(`Delete the rule for ${numberText(rule)}? Calls will go through again${props.provider ? ' for every tenant, unless a tenant blocks it too' : ''}.`, 'Delete'))) return
  try {
    await blocksAPI.deleteBlock(rule.id)
    toast?.success('Rule deleted')
    await load()
  } catch (e) {
    toast?.error(errorText(e, "The rule couldn't be deleted."))
  }
}

// Import
const showImport = ref(false)
const imported = ref({})
const skipped = ref([])

const openImport = () => {
  imported.value = { text: '', direction: 'inbound', action: 'reject' }
  skipped.value = []
  formError.value = ''
  showImport.value = true
}

const runImport = async () => {
  saving.value = true
  formError.value = ''
  skipped.value = []
  try {
    const { text, direction, action } = imported.value
    const { data } = await blocksAPI.importBlocks({ numbers: text.split('\n'), direction, action, notes: 'Imported' })
    if (data.added) toast?.success(`${data.added} ${data.added === 1 ? 'number' : 'numbers'} blocked`)
    // Leave the ones that need fixing.
    skipped.value = data.skipped || []
    imported.value.text = skipped.value.map(s => s.number).join('\n')
    if (!skipped.value.length) showImport.value = false
    await load()
  } catch (e) {
    formError.value = errorText(e, "The numbers couldn't be imported.")
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; gap: 16px; flex-wrap: wrap; margin-bottom: 20px; }
.header-content h2 { margin: 0 0 4px; }
.intro { max-width: 76ch; margin: 0; }
.header-actions { display: flex; gap: 8px; }
.btn-primary, .btn-secondary { display: flex; align-items: center; gap: 6px; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-icon { width: 14px; height: 14px; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.btn-link.danger { color: #dc2626; }

.stats-row { display: flex; gap: 16px; margin-bottom: 20px; }
.stat-card { flex: 1; background: white; border: 1px solid var(--border-color); border-radius: 8px; padding: 16px; text-align: center; }
.stat-value { font-size: 28px; font-weight: 700; color: var(--text-primary); }
.stat-label { font-size: 11px; color: var(--text-muted); text-transform: uppercase; margin-top: 4px; }

.toolbar { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; margin-bottom: 12px; }
.tabs { display: flex; gap: 4px; }
.tab { padding: 8px 14px; background: transparent; border: 1px solid transparent; border-radius: 6px; font-size: 13px; font-weight: 500; color: var(--text-muted); cursor: pointer; }
.tab.active { background: white; border-color: var(--border-color); color: var(--primary-color); }
.search { max-width: 260px; }

.table-container { background: white; border: 1px solid var(--border-color); border-radius: 8px; overflow: hidden; }
.number-value { font-weight: 600; }
.match-badge { margin-left: 8px; font-size: 11px; background: #dbeafe; color: #1d4ed8; padding: 2px 6px; border-radius: 4px; }
.notes { display: block; font-size: 12px; color: var(--text-muted); }
.status-badge { border: none; padding: 4px 12px; border-radius: 4px; font-size: 12px; font-weight: 600; cursor: pointer; }
.status-badge.on { background: #dcfce7; color: #15803d; }
.status-badge.off { background: #f1f5f9; color: #64748b; }

.load-error, .form-error { color: #b91c1c; font-size: 13px; }
.form-error ul { margin: 6px 0 0; padding-left: 18px; max-height: 140px; overflow-y: auto; }

.modal-overlay { position: fixed; inset: 0; background: rgba(0,0,0,0.5); z-index: 100; display: flex; align-items: center; justify-content: center; }
.modal-card { background: white; border-radius: 12px; width: 90%; max-width: 480px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; font-size: 16px; }
.close-btn { width: 28px; height: 28px; border: none; background: #f1f5f9; border-radius: 6px; font-size: 18px; cursor: pointer; }
.modal-body { padding: 20px; max-height: 65vh; overflow-y: auto; }
.modal-footer { display: flex; justify-content: flex-end; gap: 10px; padding: 16px 20px; border-top: 1px solid var(--border-color); }
.form-group { margin-bottom: 16px; }
.form-group label { display: block; font-size: 11px; font-weight: 600; text-transform: uppercase; color: var(--text-muted); margin-bottom: 6px; }
.form-row { display: flex; gap: 12px; }
.form-row .form-group { flex: 1; min-width: 0; }
.input-field { width: 100%; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; box-sizing: border-box; }
.input-field:focus { border-color: var(--primary-color); outline: none; }
.help-text { font-size: 12px; color: var(--text-muted); margin: 4px 0 0; display: block; }
p.help-text { margin-bottom: 16px; }
</style>
