<template>
  <div class="mn">
    <div class="view-header">
      <div class="header-content">
        <h2>Messaging Numbers</h2>
        <p class="text-muted text-sm">Where texts to each of your numbers go: the CallSign inbox, your own systems, email.</p>
      </div>
    </div>

    <div v-if="error" class="ff-error mn-error" role="alert">{{ error }}</div>

    <div v-if="loaded && !numbers.length" class="mn-empty">
      <MessageSquareIcon class="mn-empty-icon" aria-hidden="true" />
      <h3>No texting numbers yet</h3>
      <p>Your system administrator turns texting on for your numbers. They'll appear here.</p>
    </div>

    <ul v-else-if="numbers.length" class="mn-list">
      <li v-for="n in numbers" :key="n.id" class="mn-item">
        <div class="mn-main">
          <div class="mn-number">
            <span class="mono">{{ n.destination_number }}</span>
            <span v-if="n.description" class="mn-desc">{{ n.description }}</span>
          </div>
          <div class="mn-meta">
            <span>{{ inboxLabel(n) }}</span>
            <span :class="{ 'mn-warn': needsIntegration(n) }">{{ deliveryLabel(n) }}</span>
            <span v-if="n.sms_email_to">Email to {{ n.sms_email_to }}</span>
          </div>
          <div v-if="n.sms_mode === 'dedicated'" class="mn-meta">
            <span v-if="!assignments[n.id]?.length" class="mn-warn">No owner yet: texts to this number can't be delivered</span>
            <span v-else>For {{ assignments[n.id].map(a => extName(a.extension_id)).join(', ') }}</span>
          </div>
          <div v-else class="mn-meta">
            <span v-if="!assignments[n.id]?.length">Worked by admins only</span>
            <span v-else>Members: {{ assignments[n.id].map(a => extName(a.extension_id)).join(', ') }}</span>
          </div>
        </div>
        <button class="btn btn-secondary btn-sm" type="button" @click="open(n)">Settings</button>
      </li>
    </ul>

    <!-- Settings -->
    <div v-if="form" class="modal-overlay" @click.self="form = null">
      <div class="modal mn-modal cs-form" role="dialog" aria-modal="true" :aria-label="`Texting settings for ${form.number}`">
        <div class="modal-header">
          <h3 class="modal-title">Texting on <span class="mono">{{ form.number }}</span></h3>
        </div>
        <div class="modal-body">
          <fieldset class="ff mn-fieldset">
            <legend class="ff-label">Inbox</legend>
            <label class="form-check">
              <input type="radio" value="shared" v-model="form.sms_mode" />
              <span class="form-check-text">
                <span class="form-check-title">Shared inbox</span>
                <span class="form-check-desc">One conversation per sender, worked by the members you choose. Admins see it too.</span>
              </span>
            </label>
            <label class="form-check">
              <input type="radio" value="dedicated" v-model="form.sms_mode" />
              <span class="form-check-text">
                <span class="form-check-title">Personal number</span>
                <span class="form-check-desc">One person's: only they (and admins) see its conversations.</span>
              </span>
            </label>
          </fieldset>

          <fieldset v-if="form.sms_mode === 'shared'" class="ff mn-fieldset">
            <legend class="ff-label">Members <span class="ff-opt">optional</span></legend>
            <p class="ff-hint mn-hint">Who works this inbox. With none, only admins do.</p>
            <input v-if="extensions.length > 8" v-model="memberFilter" class="input-field mn-filter" placeholder="Find an extension" aria-label="Find an extension" />
            <div class="mn-members">
              <label v-for="e in filteredExtensions" :key="e.id" class="form-check">
                <input type="checkbox" :value="e.id" v-model="form.members" />
                <span class="form-check-text"><span class="form-check-title">{{ extLabel(e) }}</span></span>
              </label>
              <p v-if="!filteredExtensions.length" class="ff-hint">No extensions match.</p>
            </div>
          </fieldset>

          <label v-if="form.sms_mode === 'dedicated'" class="ff">
            <span class="ff-label">Owner</span>
            <select v-model="form.extension_id" class="input-field">
              <option :value="null" disabled>Choose an extension</option>
              <option v-for="e in extensions" :key="e.id" :value="e.id">{{ extLabel(e) }}</option>
            </select>
          </label>

          <fieldset class="ff mn-fieldset">
            <legend class="ff-label">Texts that arrive</legend>
            <label class="form-check">
              <input type="radio" value="inbox" v-model="form.sms_delivery" />
              <span class="form-check-text">
                <span class="form-check-title">Keep them in CallSign</span>
                <span class="form-check-desc">Your integrations still get them, if you've set any up.</span>
              </span>
            </label>
            <label class="form-check">
              <input type="radio" value="webhook" v-model="form.sms_delivery" />
              <span class="form-check-text">
                <span class="form-check-title">Only send them to your integrations</span>
                <span class="form-check-desc">For an app that keeps the conversation itself. CallSign doesn't store them.</span>
              </span>
            </label>
            <p v-if="form.sms_delivery === 'webhook' && !integrationFor(form.number)" class="mn-note" role="status">
              No integration takes <code>message.received</code> for this number yet, so texts will stay in the CallSign inbox until one does.
              <router-link to="/admin/settings?section=integrations">Set one up</router-link>
            </p>
          </fieldset>

          <label class="ff">
            <span class="ff-label">Also email them to <span class="ff-opt">optional</span></span>
            <input v-model="form.sms_email_to" class="input-field" placeholder="frontdesk@example.com" autocomplete="off" />
            <span class="ff-hint">Up to 5 addresses, separated by commas. Pictures are attached. The wording is in Tenant Settings, Email templates.</span>
          </label>

          <p v-if="formError" class="ff-error" role="alert">{{ formError }}</p>
        </div>
        <div class="modal-footer">
          <button class="btn btn-secondary" type="button" @click="form = null">Cancel</button>
          <button class="btn btn-primary" type="button" :disabled="saving" @click="save">{{ saving ? 'Saving…' : 'Save' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { hasFullAccess } from '@/services/access'
import { ref, computed, onMounted } from 'vue'
import { MessageSquare as MessageSquareIcon } from 'lucide-vue-next'
import { messagingNumbersAPI, extensionsAPI, tenantSettingsAPI } from '@/services/api'

const numbers = ref([])
const assignments = ref({})
const extensions = ref([])
const subscriptions = ref([])
const loaded = ref(false)
const error = ref('')
const form = ref(null)
const formError = ref('')
const saving = ref(false)
const memberFilter = ref('')
const filteredExtensions = computed(() => {
  const q = memberFilter.value.trim().toLowerCase()
  return q ? extensions.value.filter(e => extLabel(e).toLowerCase().includes(q)) : extensions.value
})

const errText = (e) => e.response?.data?.error || e.message || 'Unknown error'
const extLabel = (e) => [e.extension, e.effective_caller_id_name || e.name || e.display_name].filter(Boolean).join(' · ')
const extName = (id) => { const e = extensions.value.find(x => x.id === id); return e ? extLabel(e) : `extension ${id}` }
const inboxLabel = (n) => n.sms_mode === 'dedicated' ? 'Personal number' : 'Shared inbox'
const deliveryLabel = (n) => {
  if (n.sms_delivery !== 'webhook') return 'Kept in CallSign'
  return integrationFor(n.destination_number) ? 'Only to your integrations' : 'Only to your integrations (none set up: kept in CallSign)'
}
const needsIntegration = (n) => n.sms_delivery === 'webhook' && !integrationFor(n.destination_number)

// integrationFor: an enabled subscription that takes message.received
// for this number.
const integrationFor = (number) => subscriptions.value.some(s => s.enabled &&
  (s.events || []).some(e => e === '*' || e === 'message.*' || e === 'message.received') &&
  (!s.numbers?.length || s.numbers.includes(number)))

const load = async () => {
  error.value = ''
  try {
    const { data } = await messagingNumbersAPI.list()
    numbers.value = Array.isArray(data) ? data : []
    const lists = await Promise.all(numbers.value.map(n => messagingNumbersAPI.listAssignments(n.id).then(r => r.data || []).catch(() => [])))
    assignments.value = Object.fromEntries(numbers.value.map((n, i) => [n.id, lists[i]]))
  } catch (e) {
    error.value = `Couldn't load the numbers: ${errText(e)}`
  } finally {
    loaded.value = true
  }
}

onMounted(async () => {
  await load()
  try {
    const { data } = await extensionsAPI.list()
    extensions.value = Array.isArray(data) ? data : (data?.extensions || [])
  } catch { /* the picker stays empty */ }
  if (hasFullAccess()) try {
    const { data } = await tenantSettingsAPI.listSubscriptions()
    subscriptions.value = data || []
  } catch { /* no integrations to check */ }
})

const open = (n) => {
  formError.value = ''
  form.value = {
    id: n.id, number: n.destination_number,
    sms_mode: n.sms_mode === 'dedicated' ? 'dedicated' : 'shared',
    sms_delivery: n.sms_delivery === 'webhook' ? 'webhook' : 'inbox',
    sms_email_to: n.sms_email_to || '',
    extension_id: assignments.value[n.id]?.[0]?.extension_id ?? null,
    members: (assignments.value[n.id] || []).map(a => a.extension_id),
    assigned: assignments.value[n.id] || [],
  }
  memberFilter.value = ''
}

const save = async () => {
  const f = form.value
  if (f.sms_mode === 'dedicated' && !f.extension_id) {
    formError.value = 'Choose the extension the number belongs to'
    return
  }
  // The members it should end up with: the owner, or the chosen members.
  const want = f.sms_mode === 'dedicated' ? [f.extension_id] : f.members
  saving.value = true
  formError.value = ''
  try {
    // Remove first: a personal number takes one owner only.
    for (const a of f.assigned.filter(a => !want.includes(a.extension_id))) {
      await messagingNumbersAPI.unassignNumber(f.id, a.id)
    }
    await messagingNumbersAPI.configureSms(f.id, { sms_mode: f.sms_mode, sms_delivery: f.sms_delivery, sms_email_to: f.sms_email_to })
    for (const id of want.filter(id => !f.assigned.some(a => a.extension_id === id))) {
      await messagingNumbersAPI.assignNumber(f.id, { extension_id: id, is_default: f.sms_mode === 'dedicated' })
    }
    form.value = null
    await load()
  } catch (e) {
    formError.value = errText(e)
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.mn { display: flex; flex-direction: column; gap: 16px; }
.mn .view-header { margin-bottom: 4px; }
.mono { font-family: var(--font-mono); }
.mn-error { margin: 0; }
.mn-hint { margin: 0 0 8px; }
.mn-filter { margin-bottom: 8px; }
.mn-members { max-height: 220px; overflow-y: auto; display: flex; flex-direction: column; gap: 2px; padding-right: 4px; }
.mn-empty { text-align: center; padding: 56px 20px; border: 1px dashed var(--border-color); border-radius: var(--radius-md); background: var(--bg-card); color: var(--text-muted); }
.mn-empty h3 { margin: 10px 0 4px; font-size: 15px; color: var(--text-primary); }
.mn-empty p { margin: 0; font-size: 13px; }
.mn-empty-icon { width: 32px; height: 32px; }

.mn-list { list-style: none; margin: 0; padding: 0; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: var(--bg-card); }
.mn-item { display: flex; gap: 16px; align-items: center; padding: 14px 16px; }
.mn-item + .mn-item { border-top: 1px solid var(--border-color); }
.mn-main { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 4px; }
.mn-number { display: flex; align-items: baseline; gap: 10px; font-weight: 600; font-size: 14px; }
.mn-desc { font-weight: 400; font-size: 13px; color: var(--text-muted); }
.mn-meta { display: flex; flex-wrap: wrap; gap: 4px 16px; font-size: 12px; color: var(--text-muted); }
.mn-warn { color: var(--status-warn); }

.mn-modal { max-width: 520px; width: 100%; }
.mn-modal .modal-body { display: flex; flex-direction: column; gap: 18px; }
.mn-fieldset { border: none; padding: 0; margin: 0; gap: 8px; }
.mn-note { margin: 4px 0 0 26px; font-size: 12px; line-height: 1.5; color: var(--text-muted); padding: 8px 10px; border-radius: var(--radius-sm); background: var(--status-warn-bg); }
.mn-note code { font-family: var(--font-mono); font-size: 11px; }
.mn-note a { color: var(--primary-color); }
@media (max-width: 640px) {
  .mn-item { flex-direction: column; align-items: stretch; }
}
</style>
