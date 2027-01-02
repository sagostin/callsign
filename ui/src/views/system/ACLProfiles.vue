<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Access Control</h2>
      <p>Lists of addresses that may sign in or send calls. Your trunks' addresses are added to <strong>providers</strong> by themselves; one you deny there stays out.</p>
    </div>
    <div class="header-actions">
      <button class="btn-primary" @click="openCreate">+ New List</button>
    </div>
  </div>

  <div class="acl-grid" v-if="acls.length > 0">
    <div class="acl-card" v-for="acl in acls" :key="acl.id" :class="{ disabled: !acl.enabled }">
      <div class="acl-header">
        <div class="acl-info">
          <h4>{{ acl.name }}</h4>
          <span class="acl-desc">{{ acl.description }}</span>
        </div>
        <div class="acl-badges">
          <span class="badge" :class="acl.default === 'allow' ? 'badge-good' : 'badge-neutral'">
            {{ acl.default === 'allow' ? 'Allows others' : 'Denies others' }}
          </span>
        </div>
      </div>
      
      <div class="nodes-list" v-if="acl.nodes && acl.nodes.length > 0">
        <div class="node-item" v-for="node in acl.nodes.slice(0, 5)" :key="node.id" :class="node.type">
          <span class="badge" :class="node.type === 'allow' ? 'badge-good' : 'badge-bad'">{{ node.type === 'allow' ? 'Allow' : 'Deny' }}</span>
          <code class="node-cidr">{{ node.cidr || node.domain }}</code>
          <span class="node-desc" v-if="node.description">{{ node.description }}</span>
        </div>
        <div class="node-more" v-if="acl.nodes.length > 5">
          +{{ acl.nodes.length - 5 }} more
        </div>
      </div>
      <div class="nodes-empty" v-else>
        No addresses yet
      </div>

      <div class="acl-controls">
        <label class="switch small">
          <input type="checkbox" v-model="acl.enabled" :aria-label="`${acl.name} is on`" @change="toggleACL(acl)">
          <span class="slider round"></span>
        </label>
        <button :aria-label="`Edit ${acl.name}`" class="btn-icon" @click="editACL(acl)"><EditIcon class="icon-sm" /></button>
        <button :aria-label="`Delete ${acl.name}`" class="btn-icon" @click="deleteACL(acl)"><TrashIcon class="icon-sm text-bad" /></button>
      </div>
    </div>
  </div>

  <div v-else class="empty-state">
    <ShieldIcon class="empty-icon" />
    <p>No access lists yet.</p>
    <button class="btn-secondary" @click="openCreate">New list</button>
  </div>

  <!-- ACL MODAL -->
  <div v-if="showModal" class="modal-overlay" @click.self="showModal = false">
    <div class="modal-card large">
      <div class="modal-header">
        <h3>{{ isEditing ? 'Edit access list' : 'New access list' }}</h3>
        <button aria-label="Close" class="btn-icon" @click="showModal = false"><XIcon class="icon-sm" /></button>
      </div>
      
      <div class="modal-body">
        <div class="form-row">
          <div class="form-group flex-2">
            <label for="acl-name">Name</label>
            <input id="acl-name" v-model="form.name" class="input-field" placeholder="e.g. trunks, domains">
          </div>
          <div class="form-group">
            <label for="acl-default-action">Other addresses</label>
            <select id="acl-default-action" v-model="form.default" class="input-field">
              <option value="deny">Deny</option>
              <option value="allow">Allow</option>
            </select>
          </div>
        </div>

        <div class="form-group">
          <label for="acl-description">Description</label>
          <input id="acl-description" v-model="form.description" class="input-field" placeholder="Offices that may sign in">
        </div>

        <div class="divider"></div>

        <div class="form-section">
          <div class="section-header">
            <h4>Addresses</h4>
            <button class="btn-small" @click="addNode">+ Add address</button>
          </div>
          <p class="help-text">An address, or a range such as 192.168.1.0/24. The first one that matches decides.</p>
          
          <div class="nodes-editor">
            <div class="node-row" v-for="(node, i) in formNodes" :key="i">
              <select v-model="node.type" class="input-field small" :aria-label="`Address ${i + 1}: allow or deny`">
                <option value="allow">Allow</option>
                <option value="deny">Deny</option>
              </select>
              <input v-model="node.cidr" class="input-field code flex-2" placeholder="192.168.1.0/24" :aria-label="`Address ${i + 1}`">
              <input v-model="node.description" class="input-field" placeholder="Note" :aria-label="`Note on address ${i + 1}`">
              <input v-model.number="node.priority" type="number" class="input-field tiny" placeholder="100" title="Order" :aria-label="`Order of address ${i + 1}`">
              <button :aria-label="`Remove entry ${i + 1}`" class="btn-icon" @click="removeNode(i)"><XIcon class="icon-sm" /></button>
            </div>
          </div>
        </div>
      </div>

      <div class="modal-actions">
        <button class="btn-secondary" @click="showModal = false">Cancel</button>
        <button class="btn-primary" @click="saveACL" :disabled="saving || !form.name">
          {{ saving ? 'Saving…' : 'Save list' }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import { 
  Shield as ShieldIcon, Edit as EditIcon,
  Trash2 as TrashIcon, X as XIcon
} from 'lucide-vue-next'
import { systemAPI } from '../../services/api'

const toast = inject('toast', null)

const acls = ref([])
const loading = ref(true)
const showModal = ref(false)
const isEditing = ref(false)
const saving = ref(false)

const defaultForm = () => ({
  name: '',
  description: '',
  default: 'deny',
  enabled: true
})

const form = ref(defaultForm())
const formNodes = ref([])

const loadACLs = async () => {
  loading.value = true
  try {
    const response = await systemAPI.listACLs()
    acls.value = response.data || []
  } catch (e) {
    console.error('Failed to load ACLs:', e)
  } finally {
    loading.value = false
  }
}

onMounted(loadACLs)

const openCreate = () => {
  form.value = defaultForm()
  formNodes.value = [{ type: 'allow', cidr: '', description: '', priority: 100 }]
  isEditing.value = false
  showModal.value = true
}

const editACL = (acl) => {
  form.value = { ...acl }
  formNodes.value = (acl.nodes || []).map(n => ({ ...n }))
  if (formNodes.value.length === 0) {
    formNodes.value = [{ type: 'allow', cidr: '', description: '', priority: 100 }]
  }
  isEditing.value = true
  showModal.value = true
}

const saveACL = async () => {
  saving.value = true
  try {
    // Build payload with nodes inline — backend handles them atomically
    const payload = {
      ...form.value,
      nodes: formNodes.value.filter(n => n.cidr)
    }

    if (isEditing.value && form.value.id) {
      await systemAPI.updateACL(form.value.id, payload)
    } else {
      await systemAPI.createACL(payload)
    }
    await loadACLs()
    showModal.value = false
  } catch (e) {
    toast?.error(e.message, "The access list couldn't be saved")
  } finally {
    saving.value = false
  }
}

const deleteACL = async (acl) => {
  if (!(await askFirst(`Delete ACL "${acl.name}"? This cannot be undone.`, 'Delete'))) return
  try {
    await systemAPI.deleteACL(acl.id)
    await loadACLs()
  } catch (e) {
    toast?.error(e.message, "The access list couldn't be deleted")
  }
}

const toggleACL = async (acl) => {
  try {
    await systemAPI.updateACL(acl.id, { enabled: acl.enabled })
  } catch (e) {
    acl.enabled = !acl.enabled
    toast?.error(e.message, "The access list couldn't be updated")
  }
}

const addNode = () => formNodes.value.push({ type: 'allow', cidr: '', description: '', priority: 100 })
const removeNode = (i) => formNodes.value.splice(i, 1)
</script>

<style scoped>
.form-group { margin-bottom: 16px; }

.acl-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(380px, 1fr)); gap: 16px; }

.acl-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; display: flex; flex-direction: column; gap: 12px; }
.acl-card.disabled { opacity: 0.5; }

.acl-header { display: flex; justify-content: space-between; align-items: flex-start; }
.acl-info h4 { font-size: 15px; font-weight: 600; margin: 0 0 2px; }
.acl-desc { font-size: 12px; color: var(--text-muted); }

.acl-badges { display: flex; gap: 6px; }

.nodes-list { display: flex; flex-direction: column; gap: 6px; }
.node-item { display: flex; align-items: center; gap: 8px; font-size: 12px; background: var(--bg-app); padding: 6px 10px; border-radius: 4px; }
.node-item.allow .node-type { color: #16a34a; }
.node-item.deny .node-type { color: #dc2626; }
.node-cidr { background: var(--bg-muted); color: var(--text-primary); padding: 2px 6px; border-radius: 3px; font-size: 11px; }
.node-desc { color: var(--text-muted); flex: 1; text-align: right; }
.node-more { font-size: 11px; color: var(--text-muted); padding: 4px 10px; }

.nodes-empty { font-size: 12px; color: var(--text-muted); padding: 8px 0; }

.acl-controls { display: flex; align-items: center; gap: 8px; justify-content: flex-end; padding-top: 8px; border-top: 1px solid var(--border-color); }

.empty-state { text-align: center; padding: 60px; color: var(--text-muted); background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); }
.empty-icon { width: 48px; height: 48px; margin-bottom: 16px; opacity: 0.5; }

/* Modal */
.modal-card { width: 100%; max-width: 520px; display: flex; flex-direction: column; }
.modal-card.large { max-width: 680px; }

/* Form Elements */
.form-row { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.flex-2 { flex: 2; }
label { font-size: 13px; font-weight: 500; color: var(--text-primary); }
.input-field.small { width: 90px; }
.input-field.tiny { width: 60px; text-align: center; }
.divider { height: 1px; background: var(--border-color); margin: 16px 0; }

.form-section { margin-bottom: 16px; }
.section-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px; }
.section-header h4 { font-size: 13px; font-weight: 600; margin: 0; }

.nodes-editor { display: flex; flex-direction: column; gap: 8px; }
.node-row { display: flex; gap: 8px; align-items: center; }

/* Buttons */
.icon-sm { width: 16px; height: 16px; }
.text-bad { color: var(--status-bad); }

/* Toggle Switch */
.switch { position: relative; display: inline-block; width: 34px; height: 20px; }
.switch.small { width: 30px; height: 18px; }
.switch input { opacity: 0; width: 0; height: 0; }
.slider { position: absolute; cursor: pointer; top: 0; left: 0; right: 0; bottom: 0; background-color: #ccc; border-radius: 34px; transition: 0.3s; }
.slider:before { position: absolute; content: ""; height: 14px; width: 14px; left: 2px; bottom: 2px; background-color: white; border-radius: 50%; transition: 0.3s; }
.switch.small .slider:before { height: 12px; width: 12px; }
.switch input:checked + .slider { background-color: var(--primary-color); }
.switch input:checked + .slider:before { transform: translateX(14px); }
.switch.small input:checked + .slider:before { transform: translateX(12px); }

@media (max-width: 768px) {
  .form-row { grid-template-columns: minmax(0, 1fr); gap: 0; }
  .node-row { flex-wrap: wrap; padding-bottom: 8px; border-bottom: 1px solid var(--border-color); }
  .node-row .input-field:not(.small, .tiny) { flex: 1 1 150px; min-width: 0; }
}
</style>
