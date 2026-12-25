<template>
  <div class="view-container">
    <div class="page-header">
      <h2>Contacts</h2>
      <button class="btn-primary" @click="openForm()">+ Add Contact</button>
    </div>

    <div class="tabs">
      <button class="tab" :class="{ active: activeTab === 'added' }" @click="activeTab = 'added'">My Contacts</button>
      <button class="tab" :class="{ active: activeTab === 'local' }" @click="activeTab = 'local'">Company Directory</button>
      <button class="tab" :class="{ active: activeTab === 'speed-dials' }" @click="activeTab = 'speed-dials'">Speed Dials</button>
      <button class="tab" :class="{ active: activeTab === 'system' }" @click="activeTab = 'system'">System Resources</button>
    </div>

    <div v-if="activeTab === 'added'">
      <input v-if="contacts.added.length > 6" v-model="search" class="input-field search" type="search" placeholder="Search contacts" aria-label="Search contacts">
      <div class="contact-list">
       <div v-if="contacts.added.length === 0" class="empty-state">
         No contacts yet. Contacts you add are yours alone; your company's shared contacts show here too.
       </div>
       <div v-else-if="shownContacts.length === 0" class="empty-state">No contacts match "{{ search }}".</div>
       <div class="contact-card" v-for="c in shownContacts" :key="(c.shared ? 's' : 'p') + c.id">
        <div class="avatar bg-indigo-100 text-indigo-600">{{ c.initials }}</div>
        <div class="info">
           <div class="name">{{ c.name }} <span v-if="c.shared" class="shared-tag" title="Your company's shared contact">Shared</span></div>
           <div class="ext">{{ c.number || c.email }}</div>
           <div v-if="c.company" class="ext">{{ c.company }}</div>
        </div>
        <div class="actions">
           <template v-if="c.number">
             <button class="btn-icon" @click="dialContact(c.number)" title="Call from this browser" aria-label="Call from this browser"><Phone class="icon-sm" /></button>
             <button class="btn-icon" @click="ringMyPhone(dialable(c.number))" :disabled="ringing === dialable(c.number)" title="Ring my desk phone, then connect" aria-label="Ring my desk phone, then connect"><PhoneForwarded class="icon-sm" /></button>
             <button class="btn-icon" @click="messageContact(c.number)" title="Message" aria-label="Message"><MessageSquare class="icon-sm" /></button>
           </template>
           <button v-if="!c.shared" class="btn-icon" @click="openForm(c)" :title="`Edit ${c.name}`" :aria-label="`Edit ${c.name}`"><Pencil class="icon-sm" /></button>
        </div>
      </div>
      </div>
    </div>

    <div v-if="form" class="modal-overlay" @click.self="form = null" @keydown.esc="form = null">
      <form class="modal-card" @submit.prevent="saveContact" role="dialog" aria-modal="true" aria-labelledby="contact-form-title">
        <div class="modal-header">
          <h3 id="contact-form-title">{{ form.id ? 'Edit contact' : 'New contact' }}</h3>
          <button type="button" class="btn-icon" @click="form = null" aria-label="Close"><X class="icon-sm" /></button>
        </div>
        <div class="modal-body">
          <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          <div class="form-group">
            <label for="cf-name">Name</label>
            <input id="cf-name" ref="nameInput" v-model="form.name" class="input-field" maxlength="128" autocomplete="off" required>
          </div>
          <div class="form-row">
            <div class="form-group">
              <label for="cf-phone">Phone</label>
              <input id="cf-phone" v-model="form.phone" class="input-field" type="tel" maxlength="40" placeholder="+1 604 555 0100">
            </div>
            <div class="form-group">
              <label for="cf-email">Email</label>
              <input id="cf-email" v-model="form.email" class="input-field" type="email" maxlength="255">
            </div>
          </div>
          <div class="form-group">
            <label for="cf-company">Company</label>
            <input id="cf-company" v-model="form.company" class="input-field" maxlength="128">
          </div>
          <div class="form-group">
            <label for="cf-notes">Notes</label>
            <textarea id="cf-notes" v-model="form.notes" class="input-field" rows="3" maxlength="2000"></textarea>
          </div>
        </div>
        <div class="modal-actions">
          <button v-if="form.id" type="button" class="btn-secondary danger" @click="deleteContact" :disabled="saving">Delete</button>
          <button type="button" class="btn-secondary" @click="form = null">Cancel</button>
          <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
        </div>
      </form>
    </div>

    <div class="contact-list" v-if="activeTab === 'local'">
      <div class="contact-card" v-for="c in contacts.local" :key="c.id">
        <div class="avatar">{{ c.initials }}</div>
        <div class="info">
           <div class="name">{{ c.name }}</div>
           <div class="ext">Ext. {{ c.ext }}</div>
        </div>
        <div class="actions">
           <button class="btn-icon" @click="dialContact(c.ext)" title="Call from this browser" aria-label="Call from this browser"><Phone class="icon-sm" /></button>
           <button class="btn-icon" @click="ringMyPhone(c.ext)" :disabled="ringing === c.ext" title="Ring my desk phone, then connect" aria-label="Ring my desk phone, then connect"><PhoneForwarded class="icon-sm" /></button>
           <button class="btn-icon" @click="messageContact(c.ext)" title="Message" aria-label="Message"><MessageSquare class="icon-sm" /></button>
        </div>
      </div>
    </div>

    <!-- Speed Dials Tab -->
    <div class="speed-dials-content" v-if="activeTab === 'speed-dials'">
      <div class="speed-dial-group" v-for="group in speedDialGroups" :key="group.id">
        <div class="group-header">
          <h3>{{ group.name }}</h3>
          <span class="prefix-badge">Prefix: {{ group.prefix }}</span>
        </div>
        <div class="contact-list">
          <div class="contact-card speed-dial" v-for="entry in group.entries" :key="entry.code">
            <div class="avatar speed-code">
              <Zap class="icon-sm" />
            </div>
            <div class="info">
               <div class="name">{{ entry.label }}</div>
               <div class="ext">Dial: {{ group.prefix }}{{ entry.code }} → {{ entry.destination }}</div>
            </div>
            <div class="actions">
               <button class="btn-icon" @click="dialSpeedDial(group.prefix, entry.code)"><Phone class="icon-sm" /></button>
            </div>
          </div>
        </div>
      </div>
      <div v-if="speedDialGroups.length === 0" class="empty-state">
        No speed dials configured. Contact your administrator.
      </div>
    </div>

    <div class="contact-list" v-if="activeTab === 'system'">
      <div v-if="contacts.system.length === 0" class="empty-state">No system resources available.</div>
      <div class="contact-card" v-for="c in contacts.system" :key="c.id">
        <div class="avatar bg-purple-100 text-purple-600"><Bot class="icon-sm" /></div>
        <div class="info">
           <div class="name">{{ c.name }}</div>
           <div class="ext">{{ c.type }} • Ext. {{ c.ext }}</div>
        </div>
        <div class="actions">
           <button class="btn-icon" @click="dialContact(c.ext)"><Phone class="icon-sm" /></button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, nextTick, onMounted, inject } from 'vue'
import { useRouter } from 'vue-router'
import { Phone, PhoneForwarded, MessageSquare, Bot, Zap, Pencil, X } from 'lucide-vue-next'
import { useClickToCall } from '../../composables/useClickToCall'
import { useAuth } from '@/services/auth'
import { extensionsAPI, extensionPortalAPI, speedDialsAPI, queuesAPI, ringGroupsAPI } from '../../services/api'

const router = useRouter()
const toast = inject('toast')
const { ringMyPhone, ringing } = useClickToCall()
const activeTab = ref('local')
const loading = ref(false)

const contacts = ref({
  added: [],
  local: [],
  system: []
})

const speedDialGroups = ref([])

const fetchContacts = async () => {
  loading.value = true
  try {
    // Company directory from extensions
    const extRes = await extensionsAPI.list()
    const exts = extRes.data?.extensions || extRes.data || []
    const me = useAuth().state.user?.extension
    contacts.value.local = exts.filter(e => e.extension !== me).map((e, i) => ({
      id: e.id || i,
      name: e.effective_caller_id_name || e.description || `Ext ${e.extension}`,
      ext: e.extension,
      initials: (e.effective_caller_id_name || e.description || 'X').split(' ').map(w => w[0]).join('').slice(0, 2).toUpperCase()
    }))
  } catch (err) {
    console.error('Failed to load directory:', err)
  }

  try {
    // Personal contacts
    // The extension's own contacts, then the company's shared ones.
    const contactRes = await extensionPortalAPI.getContacts()
    const list = contactRes.data?.contacts || contactRes.data || []
    contacts.value.added = list.map(c => ({
      ...c,
      number: c.phone,
      initials: initialsOf(c.name)
    }))
  } catch (err) {
    console.error('Failed to load personal contacts:', err)
  }

  try {
    // Speed dials
    const sdRes = await speedDialsAPI.list()
    speedDialGroups.value = (sdRes.data?.groups || sdRes.data || []).map(g => ({
      id: g.id,
      name: g.name,
      prefix: g.prefix || g.dial_prefix || '',
      entries: (g.entries || []).map(e => ({
        code: e.code || e.speed_code,
        label: e.label || e.name,
        destination: e.destination || e.number
      }))
    }))
  } catch (err) {
    console.error('Failed to load speed dials:', err)
  }

  // System resources (queues + ring groups)
  try {
    const systemContacts = []
    try {
      const qRes = await queuesAPI.list()
      const queues = qRes.data || []
      queues.forEach(q => {
        systemContacts.push({
          id: `queue-${q.id}`,
          name: q.name || `Queue ${q.extension}`,
          ext: q.extension || q.dial_code || '',
          type: 'Queue'
        })
      })
    } catch { /* queues optional */ }
    try {
      const rgRes = await ringGroupsAPI.list()
      const rgs = rgRes.data || []
      rgs.forEach(rg => {
        systemContacts.push({
          id: `rg-${rg.id}`,
          name: rg.name || `Ring Group ${rg.extension}`,
          ext: rg.extension || rg.dial_code || '',
          type: 'Ring Group'
        })
      })
    } catch { /* ring groups optional */ }
    contacts.value.system = systemContacts
  } catch {
    contacts.value.system = []
  }

  loading.value = false
}

onMounted(fetchContacts)

const dialSpeedDial = (prefix, code) => {
  router.push({ path: '/dialer', query: { dial: `${prefix}${code}` } })
}

const dialContact = (number) => {
  router.push({ path: '/dialer', query: { dial: dialable(number) } })
}

const messageContact = (number) => {
  router.push({ path: '/messages', query: { to: number } })
}

function initialsOf(name) {
  return (name || '?').split(/\s+/).filter(Boolean).map(w => w[0]).join('').slice(0, 2).toUpperCase()
}

// dialable is a number as the phone system takes it: no spaces, dashes or
// brackets.
function dialable(number) {
  return (number || '').replace(/[^0-9+*#]/g, '')
}

const search = ref('')
const shownContacts = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return contacts.value.added
  return contacts.value.added.filter(c =>
    [c.name, c.company, c.email, c.number].some(v => (v || '').toLowerCase().includes(q)) ||
    (dialable(q) && dialable(c.number).includes(dialable(q))))
})

// The add/edit form: null when closed.
const form = ref(null)
const formError = ref('')
const saving = ref(false)
const nameInput = ref(null)

function openForm(c = null) {
  form.value = c
    ? { id: c.id, name: c.name, phone: c.phone || '', email: c.email || '', company: c.company || '', notes: c.notes || '' }
    : { id: null, name: '', phone: '', email: '', company: '', notes: '' }
  formError.value = ''
  activeTab.value = 'added'
  nextTick(() => nameInput.value?.focus())
}

async function saveContact() {
  const { id, ...data } = form.value
  saving.value = true
  formError.value = ''
  try {
    if (id) await extensionPortalAPI.updateContact(id, data)
    else await extensionPortalAPI.createContact(data)
    toast?.success(id ? 'Contact saved' : 'Contact added')
    form.value = null
    await fetchContacts()
  } catch (err) {
    formError.value = err.message || "Couldn't save the contact"
  } finally {
    saving.value = false
  }
}

async function deleteContact() {
  if (!window.confirm(`Delete ${form.value.name}?`)) return
  saving.value = true
  try {
    await extensionPortalAPI.deleteContact(form.value.id)
    toast?.success('Contact deleted')
    form.value = null
    await fetchContacts()
  } catch (err) {
    formError.value = err.message || "Couldn't delete the contact"
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.page-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 24px; }
.page-header h2 { font-size: 20px; font-weight: 700; }
.page-header h2 { font-size: 20px; font-weight: 700; }
.btn-primary { background: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: 6px; font-weight: 600; cursor: pointer; }

.tabs { display: flex; gap: 16px; border-bottom: 1px solid var(--border-color); margin-bottom: 24px; }
.tab { background: none; border: none; padding-bottom: 12px; cursor: pointer; color: var(--text-muted); font-weight: 500; font-size: 14px; border-bottom: 2px solid transparent; }
.tab.active { color: var(--primary-color); border-bottom-color: var(--primary-color); }

.contact-list { display: grid; grid-template-columns: repeat(auto-fill, minmax(300px, 1fr)); gap: 16px; }
.search { width: 100%; max-width: 320px; margin-bottom: 16px; }
.shared-tag { font-size: 10px; font-weight: 600; text-transform: uppercase; letter-spacing: 0.04em; color: var(--text-muted); background: var(--bg-app); border-radius: 4px; padding: 1px 6px; margin-left: 4px; vertical-align: middle; }
.form-error { color: var(--status-bad, #b91c1c); font-size: 13px; margin: 0 0 12px; }
.form-group { display: flex; flex-direction: column; gap: 6px; margin-bottom: 12px; }
.form-row { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.form-group label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.input-field { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; font-family: inherit; }
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm); font-size: 14px; font-weight: 500; color: var(--text-main); cursor: pointer; }
.btn-secondary.danger { color: var(--status-bad, #b91c1c); margin-right: auto; }
.modal-overlay { position: fixed; inset: 0; z-index: 100; display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,0.5); padding: 16px; }
.modal-card { background: white; border-radius: var(--radius-md); box-shadow: var(--shadow-lg); width: 100%; max-width: 480px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { font-size: 16px; font-weight: 700; margin: 0; }
.modal-body { padding: 20px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 12px; padding: 16px 20px; border-top: 1px solid var(--border-color); }
@media (max-width: 520px) { .form-row { grid-template-columns: 1fr; } }
.empty-state { grid-column: 1 / -1; padding: 40px; text-align: center; color: var(--text-muted); font-style: italic; background: var(--bg-app); border-radius: 8px; }

.contact-card {
  background: white; border: 1px solid var(--border-color); padding: 16px; border-radius: var(--radius-md);
  display: flex; align-items: center; gap: 12px;
}
.avatar { flex-shrink: 0; width: 40px; height: 40px; background: #e2e8f0; border-radius: 50%; display: flex; align-items: center; justify-content: center; font-weight: 700; color: #475569; }
.avatar.speed-code { background: #fef3c7; color: #b45309; }
.info { flex: 1; min-width: 0; }
.info .ext { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.name { font-weight: 600; font-size: 14px; }
.ext { font-size: 12px; color: var(--text-muted); }

.actions { display: flex; gap: 4px; }
.btn-icon { background: none; border: none; cursor: pointer; color: var(--text-muted); padding: 6px; border-radius: 4px; }
.btn-icon:hover { background: #f1f5f9; color: var(--primary-color); }
.btn-icon:disabled { opacity: 0.5; cursor: progress; }
.icon-sm { width: 16px; height: 16px; }

/* Speed Dials Section */
.speed-dials-content { display: flex; flex-direction: column; gap: 24px; }
.group-header { display: flex; align-items: center; gap: 12px; margin-bottom: 12px; }
.group-header h3 { font-size: 14px; font-weight: 700; color: var(--text-primary); margin: 0; }
.prefix-badge { font-size: 11px; font-family: monospace; font-weight: 600; background: #fef3c7; color: #b45309; padding: 3px 8px; border-radius: 4px; }
.contact-card.speed-dial { border-left: 3px solid #f59e0b; }
</style>

