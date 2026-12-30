<template>
  <div>
    <div class="view-header">
      <div class="header-content">
        <h2>Bridges</h2>
        <p class="text-muted text-sm">Extension numbers that ring a SIP address outside this system, like a door phone or another phone system.</p>
      </div>
      <div class="header-actions">
        <button v-if="canEdit" class="btn-primary" @click="open()"><PlusIcon class="btn-icon" /> Add Bridge</button>
      </div>
    </div>

    <p v-if="!canEdit" class="note">You can send calls to these from numbers, menus and schedules. Only a system admin can change them.</p>
    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>

    <DataTable v-else :columns="columns" :data="bridges" :actions="canEdit"
      :loading="!loaded" empty="A bridge is an extension number that rings a SIP address outside this system, such as a door phone." :add="canEdit ? 'Add Bridge' : ''" @add="open()">
      <template #name="{ row }">
        <span class="name">{{ row.name }}</span>
        <span v-if="row.description" class="sub">{{ row.description }}</span>
      </template>
      <template #address="{ row }">
        {{ row.address }}
        <span v-if="row.backup_address" class="sub">then {{ row.backup_address }}</span>
      </template>
      <template #ring_seconds="{ value }">{{ value }} s</template>
      <template #enabled="{ row }">
        <button class="status-badge" :class="row.enabled ? 'on' : 'off'" role="switch" :aria-checked="row.enabled"
          :aria-label="row.name" :disabled="!canEdit || busyId === row.id" @click="toggle(row)">{{ row.enabled ? 'On' : 'Off' }}</button>
      </template>
      <template #actions="{ row }">
        <button class="btn-link" @click="open(row)">Edit</button>
        <button class="btn-link danger" @click="remove(row)">Delete</button>
      </template>
    </DataTable>

    <div v-if="form" class="modal-overlay" @click.self="form = null" @keydown.esc="form = null">
      <form class="modal-card" @submit.prevent="save">
        <div class="modal-header">
          <h3>{{ form.id ? 'Edit Bridge' : 'Add Bridge' }}</h3>
          <button type="button" class="close-btn" aria-label="Close" @click="form = null">×</button>
        </div>
        <div class="modal-body">
          <div class="form-row">
            <div class="form-group grow">
              <label for="br-name">Name</label>
              <input id="br-name" v-model="form.name" class="input-field" placeholder="Front door">
            </div>
            <div class="form-group">
              <label for="br-extension">Extension</label>
              <input id="br-extension" v-model="form.extension" class="input-field" inputmode="numeric" placeholder="650">
            </div>
          </div>
          <div class="form-group">
            <label for="br-address">SIP address</label>
            <input id="br-address" v-model="form.address" class="input-field" placeholder="door@sip.example.com:5060">
            <span class="help-text">If the other side asks for a sign-in, <template v-if="canEdit">add it as a <router-link to="/system/trunks">trunk</router-link> instead</template><template v-else>it needs a trunk: ask your provider</template>.</span>
          </div>
          <div class="form-group">
            <label for="br-backup">Backup address</label>
            <input id="br-backup" v-model="form.backup_address" class="input-field" placeholder="Optional">
            <span class="help-text">Rung when the first address is busy or doesn't answer.</span>
          </div>
          <div class="form-row">
            <div class="form-group">
              <label for="br-transport">Transport</label>
              <select id="br-transport" v-model="form.transport" class="input-field">
                <option value="udp">UDP</option>
                <option value="tcp">TCP</option>
              </select>
            </div>
            <div class="form-group">
              <label for="br-ring">Ring for (seconds)</label>
              <input id="br-ring" v-model.number="form.ring_seconds" type="number" min="5" max="120" class="input-field">
            </div>
          </div>
          <div class="form-group">
            <label for="br-description">Notes</label>
            <input id="br-description" v-model="form.description" class="input-field">
          </div>
          <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
        </div>
        <div class="modal-footer">
          <button type="button" class="btn-secondary" @click="form = null">Cancel</button>
          <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
        </div>
      </form>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import { Plus as PlusIcon } from 'lucide-vue-next'
import DataTable from '../../components/common/DataTable.vue'
import { bridgesAPI } from '../../services/api'
import { usedByText } from '../../services/destinations'
import { useAuth } from '../../services/auth'

const toast = inject('toast')
const canEdit = useAuth().permissions.isSystemAdmin()

const columns = [
  { key: 'extension', label: 'Extension', width: '110px' },
  { key: 'name', label: 'Name' },
  { key: 'address', label: 'Rings' },
  { key: 'ring_seconds', label: 'For', width: '80px' },
  { key: 'enabled', label: 'Status', width: '90px' }
]

const bridges = ref([])
const loadError = ref('')
const loaded = ref(false)
const form = ref(null)
const formError = ref('')
const saving = ref(false)
const busyId = ref(null)

const load = async () => {
  try {
    bridges.value = (await bridgesAPI.list()).data || []
    loaded.value = true
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The bridges couldn't be loaded."
  }
}
onMounted(load)

const open = (b) => {
  form.value = b
    ? { id: b.id, name: b.name, extension: b.extension, address: b.address, backup_address: b.backup_address,
        transport: b.transport, ring_seconds: b.ring_seconds, description: b.description }
    : { name: '', extension: '', address: '', backup_address: '', transport: 'udp', ring_seconds: 30, description: '' }
  formError.value = ''
}

const save = async () => {
  const { id, ...data } = form.value
  data.ring_seconds = Number(data.ring_seconds) || 30
  saving.value = true
  formError.value = ''
  try {
    await (id ? bridgesAPI.update(id, data) : bridgesAPI.create(data))
    form.value = null
    toast?.success('Bridge saved')
    await load()
  } catch (e) {
    formError.value = e.message || "The bridge couldn't be saved."
  } finally {
    saving.value = false
  }
}

const toggle = async (b) => {
  busyId.value = b.id
  try {
    await bridgesAPI.update(b.id, { enabled: !b.enabled })
    await load()
  } catch (e) {
    toast?.error(e.message || "The bridge couldn't be changed.")
  } finally {
    busyId.value = null
  }
}

const remove = async (b) => {
  const usage = await usedByText('bridge', b.extension)
  if (!(await askFirst(`Delete the bridge "${b.name}" (${b.extension})?${usage ? `\n\n${usage}` : ''}`, 'Delete'))) return
  try {
    await bridgesAPI.delete(b.id)
    toast?.success('Bridge deleted')
    await load()
  } catch (e) {
    toast?.error(e.message || "The bridge couldn't be deleted.")
  }
}
</script>

<style scoped>
.btn-primary, .btn-secondary { display: flex; align-items: center; gap: 6px; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-icon { width: 14px; height: 14px; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.btn-link.danger { color: #dc2626; }
.note { font-size: 13px; color: var(--text-muted); margin: 0 0 16px; }
.name { font-weight: 600; }
.sub { display: block; font-size: 12px; color: var(--text-muted); }
.status-badge { border: none; padding: 4px 12px; border-radius: 4px; font-size: 12px; font-weight: 600; cursor: pointer; }
.status-badge:disabled { cursor: default; }
.status-badge.on { background: #dcfce7; color: #15803d; }
.status-badge.off { background: #f1f5f9; color: #64748b; }
.form-error { color: #b91c1c; font-size: 13px; }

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
.form-row .form-group.grow { flex: 2; }
.input-field { width: 100%; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; box-sizing: border-box; }
.input-field:focus { border-color: var(--primary-color); outline: none; }
.help-text { display: block; font-size: 12px; color: var(--text-muted); margin-top: 4px; }
</style>
