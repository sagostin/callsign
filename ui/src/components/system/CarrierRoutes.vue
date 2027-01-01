<template>
  <section class="carrier-routes">
    <div class="cr-head">
      <div>
        <h3>Carrier routes</h3>
        <p class="text-muted text-sm">Which outside numbers go to which trunk. Every tenant uses these, tried top to bottom, after any routing rules of its own. The first one that matches takes the call. A route matches the number in international format (+1415…, +4420…, worked out from the tenant's country) or exactly the digits dialled. Emergency numbers try the Emergency tab's routes first.</p>
      </div>
      <div class="cr-buttons">
        <button class="btn-secondary" @click="openUsual">Add usual routes</button>
        <button class="btn-primary" @click="openNew">+ Add route</button>
      </div>
    </div>

    <div v-if="loadError" class="cr-error">{{ loadError }}</div>
    <div v-else-if="!routes.length" class="cr-empty">No carrier routes yet. Outside calls have nowhere to go until you add one.</div>

    <table v-else class="cr-table">
      <thead>
        <tr><th>#</th><th>Route</th><th>Matches</th><th>Class</th><th>Trunk</th><th>Sends</th><th>On</th><th></th></tr>
      </thead>
      <tbody>
        <tr v-for="r in routes" :key="r.id" :class="{ off: !r.enabled }">
          <td class="num">{{ r.order }}</td>
          <td><strong>{{ r.name }}</strong><div v-if="r.description" class="text-muted text-xs">{{ r.description }}</div><div v-if="r.only_picked" class="text-muted text-xs">only when a tenant's rule picks it</div><div v-if="r.needs_code" class="text-muted text-xs">asks for {{ r.any_code ? 'any code, for the call record' : 'an account code' }}{{ r.tags?.length ? ` tagged ${r.tags.join(' or ')}` : '' }}</div></td>
          <td><code>{{ matchText(r) }}</code><div v-if="r.match_on === 'dialled'" class="text-muted text-xs">as dialled</div><div v-if="r.number_list_id" class="text-muted text-xs">{{ r.not_on_list ? 'not on' : 'on' }} the list {{ listName(r.number_list_id) }}</div></td>
          <td><span class="cls" :class="r.toll_allow">{{ r.toll_allow || '—' }}</span></td>
          <td>
            <span v-if="gatewayName(r.gateway_id)">{{ gatewayName(r.gateway_id) }}</span>
            <span v-else class="warn">No trunk: not used</span>
            <div v-if="r.list_trunks" class="text-muted text-xs">unless the list names others</div>
            <div v-if="r.gateway_2_id" class="text-muted text-xs">then {{ gatewayName(r.gateway_2_id) || '?' }}</div>
          </td>
          <td class="text-sm">{{ sendsText(r) }}</td>
          <td>
            <input type="checkbox" class="cr-on" :checked="r.enabled" :aria-label="`${r.name} is on`" @change="toggle(r)">
          </td>
          <td class="actions">
            <button class="btn-link" @click="openEdit(r)">Edit</button>
            <button class="btn-link danger" @click="askDelete(r)">Delete</button>
          </td>
        </tr>
      </tbody>
    </table>

    <!-- Edit dialog (on <body>, so the sidebar and header can't cover it) -->
    <Teleport to="body">
    <div v-if="form" class="modal-overlay" @click.self="form = null">
      <div class="modal-card" role="dialog" aria-modal="true" :aria-label="form.id ? 'Edit carrier route' : 'New carrier route'">
        <div class="modal-header">
          <h3>{{ form.id ? 'Edit carrier route' : 'New carrier route' }}</h3>
          <button class="btn-icon" aria-label="Close" @click="form = null">✕</button>
        </div>
        <div class="modal-body">
          <FormField label="Name" for="cr-name" required>
            <input id="cr-name" v-model="form.name" class="input-field" placeholder="e.g. Long distance">
          </FormField>
          <FormField label="Description" for="cr-desc" optional>
            <input id="cr-desc" v-model="form.description" class="input-field">
          </FormField>

          <FormField label="Match" for="cr-on" :hint="form.match_on === 'dialled'
            ? 'The digits as typed, in any country: 9 for an outside line, or a branch\'s 4-digit numbers. A tenant\'s own extensions and feature codes come first. Call permissions and blocks apply to the number left after removing digits.'
            : 'What people dial becomes + and the country code first, so one route works for tenants in any country.'">
            <select id="cr-on" v-model="form.match_on" class="input-field">
              <option value="e164">The number in international format</option>
              <option value="dialled">Exactly what was dialled</option>
            </select>
          </FormField>
          <div class="cr-mode">
            <label><input type="radio" value="digits" v-model="mode"> Prefix and length</label>
            <label><input type="radio" value="pattern" v-model="mode"> Pattern</label>
          </div>
          <div v-if="mode === 'digits'" class="cr-row3">
            <FormField label="Starts with" for="cr-prefix" :hint="form.match_on === 'dialled' ? 'The first digits typed. Empty: any.' : form.number_list_id ? `+${locale.calling_code || '44'} for one country, + for anywhere. Empty: any number on the list.` : `+${locale.calling_code || '44'} for one country, + for anywhere. Empty: short numbers without +.`">
              <input id="cr-prefix" v-model="form.digit_prefix" class="input-field code" inputmode="tel" :placeholder="form.match_on === 'dialled' ? '9' : `+${locale.calling_code || '44'}`">
            </FormField>
            <FormField label="Shortest" for="cr-min" hint="Digits, prefix included; the + doesn't count.">
              <input id="cr-min" type="number" min="1" max="20" v-model.number="form.digit_min" class="input-field">
            </FormField>
            <FormField label="Longest" for="cr-max">
              <input id="cr-max" type="number" min="1" max="20" v-model.number="form.digit_max" class="input-field">
            </FormField>
          </div>
          <FormField v-else label="Pattern" for="cr-pattern" hint="A regular expression on the dialled number; the first (group) is what gets sent.">
            <input id="cr-pattern" v-model="form.dial_string" class="input-field code" :placeholder="`^\\+(${locale.calling_code || '44'}\\d+)$`">
          </FormField>

          <ListMatch v-model:list="form.number_list_id" v-model:not="form.not_on_list" v-model:trunks="form.list_trunks" :lists="lists" />

          <div class="cr-row2">
            <FormField label="Remove first digits" for="cr-strip" hint="From the number sent; the + counts as one.">
              <input id="cr-strip" type="number" min="0" v-model.number="form.strip_digits" class="input-field">
            </FormField>
            <FormField label="Add in front" for="cr-prepend">
              <input id="cr-prepend" v-model="form.prepend_digits" class="input-field code" placeholder="+">
            </FormField>
          </div>
          <p v-if="mode === 'digits'" class="cr-example">Calls to <code>{{ example }}</code> send <code>{{ exampleSent }}</code></p>

          <div class="cr-row2">
            <FormField label="Trunk" for="cr-gw" required>
              <select id="cr-gw" v-model.number="form.gateway_id" class="input-field">
                <option :value="0" disabled>Pick a trunk…</option>
                <option v-for="g in gateways" :key="g.id" :value="g.id">{{ g.name || g.gateway_name }}{{ g.enabled === false ? ' (off)' : '' }}</option>
              </select>
            </FormField>
            <FormField label="If it fails, try" for="cr-gw2" optional>
              <select id="cr-gw2" v-model.number="form.gateway_2_id" class="input-field">
                <option :value="0">No failover</option>
                <option v-for="g in gateways" :key="g.id" :value="g.id" :disabled="g.id === form.gateway_id">{{ g.name || g.gateway_name }}</option>
              </select>
            </FormField>
          </div>

          <div class="cr-row2">
            <FormField label="Call class" for="cr-class" hint="International is worked out from the number and each tenant's country. Premium limits the route to unrestricted extensions.">
              <select id="cr-class" v-model="form.toll_allow" class="input-field">
                <option value="">Work it out from the prefix</option>
                <option v-for="c in classes" :key="c" :value="c">{{ c }}</option>
              </select>
            </FormField>
            <FormField label="Order" for="cr-order" hint="Lower is tried first.">
              <input id="cr-order" type="number" v-model.number="form.order" class="input-field">
            </FormField>
          </div>
          <FormField label="Used by" for="cr-picked" :hint="form.only_picked ? 'Allow it to a tenant under Tenants → Call Routing; its admins can then send calls to it.' : ''">
            <select id="cr-picked" v-model="form.only_picked" class="input-field">
              <option :value="false">Every tenant's calls</option>
              <option :value="true">Only calls a tenant's own rule sends here</option>
            </select>
          </FormField>
          <div class="cr-row2">
            <FormField label="Account code" for="cr-code" :hint="form.needs_code && !form.any_code ? 'Each tenant sets its own codes. One with no code that works can\'t use this route, and can\'t lift this.' : ''">
              <select id="cr-code" v-model="form.needs_code" class="input-field">
                <option :value="false">Not needed</option>
                <option :value="true">Callers enter one first</option>
              </select>
            </FormField>
            <FormField v-if="form.needs_code && !form.any_code" label="Only codes tagged" for="cr-tags" optional hint="Commas between tags. Empty: any of the tenant's codes.">
              <input id="cr-tags" v-model="form.tagsText" class="input-field" autocomplete="off" spellcheck="false">
            </FormField>
          </div>
          <CodeKind v-if="form.needs_code" v-model:any="form.any_code" v-model:min="form.code_min" v-model:max="form.code_max" right="One of the tenant's account codes" />
          <label class="checkbox-row"><input type="checkbox" v-model="form.enabled"> <span>Route is on</span></label>
          <p v-if="formError" class="cr-error" role="alert">{{ formError }}</p>
        </div>
        <div class="modal-actions">
          <button class="btn-secondary" @click="form = null">Cancel</button>
          <button class="btn-primary" :disabled="saving" @click="save">{{ saving ? 'Saving…' : 'Save route' }}</button>
        </div>
      </div>
    </div>

    </Teleport>

    <!-- Usual routes -->
    <Teleport to="body">
    <div v-if="usual" class="modal-overlay" @click.self="usual = null">
      <div class="modal-card small" role="dialog" aria-modal="true" aria-label="Add usual routes">
        <div class="modal-header"><h3>Add usual routes</h3></div>
        <div class="modal-body">
          <p class="text-sm">Emergency, national and international calls for one country, all on one trunk. Routes you have already stay; those with no trunk get this one.</p>
          <FormField label="Country" for="cu-country">
            <select id="cu-country" v-model="usual.country" class="input-field">
              <option v-for="c in countries" :key="c.code" :value="c.code">{{ c.name }} (+{{ c.calling_code }})</option>
            </select>
          </FormField>
          <FormField label="Trunk" for="cu-gw">
            <select id="cu-gw" v-model.number="usual.gateway_id" class="input-field">
              <option :value="0" disabled>{{ gateways.length ? 'Pick a trunk…' : 'Add a trunk first' }}</option>
              <option v-for="g in gateways" :key="g.id" :value="g.id">{{ g.gateway_name }}{{ g.enabled === false ? ' (off)' : '' }}</option>
            </select>
          </FormField>
          <p v-if="usual.error" class="cr-error" role="alert">{{ usual.error }}</p>
        </div>
        <div class="modal-actions">
          <button class="btn-secondary" @click="usual = null">Cancel</button>
          <button class="btn-primary" :disabled="saving || !usual.gateway_id" @click="addUsual">{{ saving ? 'Adding…' : 'Add routes' }}</button>
        </div>
      </div>
    </div>
    </Teleport>

    <!-- Delete dialog -->
    <Teleport to="body">
    <div v-if="deleting" class="modal-overlay" @click.self="deleting = null">
      <div class="modal-card small" role="dialog" aria-modal="true" aria-label="Delete carrier route">
        <div class="modal-header"><h3>Delete “{{ deleting.name }}”?</h3></div>
        <div class="modal-body"><p>Numbers it matched go to the next route that matches them, or nowhere.</p></div>
        <div class="modal-actions">
          <button class="btn-secondary" @click="deleting = null">Cancel</button>
          <button class="btn-danger" @click="remove">Delete</button>
        </div>
      </div>
    </div>
    </Teleport>
  </section>
</template>

<script setup>
import { ref, computed, onMounted, onBeforeUnmount, inject } from 'vue'
import { systemAPI, systemNumberListsAPI } from '@/services/api'
import FormField from '@/components/forms/FormField.vue'
import CodeKind from '@/components/forms/CodeKind.vue'
import ListMatch from '@/components/forms/ListMatch.vue'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const emit = defineEmits(['count'])
const toast = inject('toast', null)
const routes = ref([])
const classes = ref(['local', 'domestic', 'international', 'emergency', 'premium'])
const gateways = ref([])
const lists = ref([])
const listName = (id) => lists.value.find((l) => l.id === id)?.name || '(gone)'
const loadError = ref('')
const form = ref(null)
const mode = ref('digits')
const formError = ref('')
const saving = ref(false)
const deleting = ref(null)
const countries = ref([])
const home = ref('')
const usual = ref(null)
const openUsual = () => { usual.value = { country: home.value, gateway_id: gateways.value.length === 1 ? gateways.value[0].id : 0, error: '' } }
async function addUsual() {
  saving.value = true
  try {
    const { country, gateway_id } = usual.value
    const { added, changed } = (await systemAPI.addUsualRoutes({ country, gateway_id })).data
    usual.value = null
    const said = [added && `${added} added`, changed && `${changed} given the trunk`].filter(Boolean).join(', ')
    toast?.success(said ? `Routes: ${said}` : 'You have all of them already')
    await load()
  } catch (e) {
    usual.value.error = e.message || "The routes couldn't be added"
  } finally {
    saving.value = false
  }
}

const asList = (d) => (Array.isArray(d) ? d : Array.isArray(d?.data) ? d.data : [])

async function load() {
  loadError.value = ''
  try {
    const [r, g, l] = await Promise.all([systemAPI.listOutboundRoutes(), systemAPI.listGateways(), systemNumberListsAPI.list()])
    lists.value = (l.data || []).map((x) => ({ id: x.id, name: x.name, enabled: x.entries > 0, names_trunks: x.trunk_names?.length > 0 }))
    routes.value = asList(r.data ?? r)
    emit('count', routes.value.length)
    countries.value = r._meta?.countries || []
    home.value = r._meta?.country || ''
    if (Array.isArray(r.data?.classes ?? r.classes)) classes.value = r.data?.classes ?? r.classes
    gateways.value = asList(g.data ?? g).filter((x) => !x.tenant_id) // a tenant's trunk carries only its own calls
  } catch (e) {
    loadError.value = e.message || 'Could not load carrier routes'
  }
}
// Escape closes whichever dialog is open.
const onKey = (e) => {
  if (e.key !== 'Escape') return
  if (deleting.value) deleting.value = null
  else if (usual.value && !saving.value) usual.value = null
  else if (form.value && !saving.value) form.value = null
}
onMounted(() => { load(); window.addEventListener('keydown', onKey) })
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

const gatewayName = (id) => {
  const g = gateways.value.find((x) => x.id === id)
  return g ? g.name || g.gateway_name : ''
}
const matchText = (r) => {
  if (r.dial_string) return r.dial_string
  const len = r.digit_min === r.digit_max ? `${r.digit_min}` : `${r.digit_min}–${r.digit_max}`
  return r.digit_prefix ? `${r.digit_prefix}… (${len} digits)` : `any ${len} digits`
}
const sendsText = (r) => {
  const parts = []
  if (r.strip_digits) parts.push(`remove ${r.strip_digits}`)
  if (r.prepend_digits) parts.push(`add ${r.prepend_digits}`)
  return parts.length ? parts.join(', ') : 'as dialled'
}

// A sample number for the "Calls to … send …" line. Lengths count digits,
// not the +.
const example = computed(() => {
  const f = form.value
  if (!f) return ''
  const prefix = f.digit_prefix || ''
  const plus = prefix.startsWith('+') ? '+' : ''
  const digits = prefix.slice(plus.length)
  const len = Math.max(Number(f.digit_max) || 0, digits.length)
  return plus + (digits + (locale.example.slice(1).startsWith(digits) ? locale.example.slice(1 + digits.length) : '') + '0123456789012345').slice(0, len)
})
const exampleSent = computed(() => {
  const f = form.value
  if (!f) return ''
  return (f.prepend_digits || '') + example.value.slice(Math.max(0, Number(f.strip_digits) || 0))
})

function openNew() {
  formError.value = ''
  mode.value = 'digits'
  const next = routes.value.reduce((m, r) => Math.max(m, r.order || 0), 0) + 10
  form.value = { name: '', description: '', match_on: 'e164', digit_prefix: `+${locale.calling_code}`, digit_min: locale.calling_code === '1' ? 11 : 7, digit_max: locale.calling_code === '1' ? 11 : 15, dial_string: '', strip_digits: 0,
    prepend_digits: '', gateway_id: gateways.value[0]?.id || 0, gateway_2_id: 0, toll_allow: '', order: next, enabled: true, only_picked: false, needs_code: false, any_code: false, code_min: 0, code_max: 0, tagsText: '',
    number_list_id: 0, not_on_list: false, list_trunks: false }
}
function openEdit(r) {
  formError.value = ''
  mode.value = r.dial_string ? 'pattern' : 'digits'
  form.value = { ...r, match_on: r.match_on || 'e164', gateway_2_id: r.gateway_2_id || 0, needs_code: !!r.needs_code, number_list_id: r.number_list_id || 0, tagsText: (r.tags || []).join(', ') }
}
const payload = (f) => ({
  name: f.name, description: f.description, match_on: f.match_on || 'e164', digit_prefix: mode.value === 'digits' ? f.digit_prefix : '',
  digit_min: Number(f.digit_min) || 0, digit_max: Number(f.digit_max) || 0, dial_string: mode.value === 'pattern' ? f.dial_string : '',
  strip_digits: Number(f.strip_digits) || 0, prepend_digits: f.prepend_digits, gateway_id: Number(f.gateway_id) || 0,
  gateway_2_id: Number(f.gateway_2_id) || null, toll_allow: f.toll_allow, order: Number(f.order) || 0, enabled: !!f.enabled, only_picked: !!f.only_picked,
  number_list_id: f.number_list_id || null, not_on_list: !!f.not_on_list, list_trunks: !!f.list_trunks,
  needs_code: !!f.needs_code, any_code: !!f.any_code, code_min: Number(f.code_min) || 0, code_max: Number(f.code_max) || 0, tags: (f.tagsText ?? (f.tags || []).join(',')).split(',').map((t) => t.trim()).filter(Boolean),
})

async function save() {
  formError.value = ''
  saving.value = true
  try {
    const f = form.value
    if (f.number_list_id < 0) throw new Error('Pick a number list')
    if (f.id) await systemAPI.updateOutboundRoute(f.id, payload(f))
    else await systemAPI.createOutboundRoute(payload(f))
    form.value = null
    toast?.success('Carrier route saved')
    await load()
  } catch (e) {
    formError.value = e.data?.error || e.message || 'Could not save the route'
  } finally {
    saving.value = false
  }
}
async function toggle(r) {
  try {
    await systemAPI.updateOutboundRoute(r.id, { ...payload({ ...r, gateway_2_id: r.gateway_2_id || 0 }), enabled: !r.enabled,
      digit_prefix: r.digit_prefix, dial_string: r.dial_string })
    await load()
  } catch (e) {
    toast?.error(e.data?.error || e.message || 'Could not change the route')
    await load()
  }
}
const askDelete = (r) => { deleting.value = r }
async function remove() {
  try {
    await systemAPI.deleteOutboundRoute(deleting.value.id)
    toast?.success('Carrier route deleted')
  } catch (e) {
    toast?.error(e.data?.error || e.message || 'Could not delete the route')
  }
  deleting.value = null
  await load()
}
</script>

<style scoped>
.carrier-routes { margin-bottom: 24px; }
/* Inputs and buttons are styled per page in this app, so carry our own. */
.input-field { width: 100%; box-sizing: border-box; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: var(--radius-sm, 6px); font-size: 14px; background: #fff; }
.input-field.code { font-family: ui-monospace, monospace; background: #f8fafc; }
.input-field:focus { outline: none; border-color: var(--primary-color); box-shadow: 0 0 0 3px rgba(79, 70, 229, .12); }
.btn-primary, .btn-secondary, .btn-danger { padding: 8px 16px; border-radius: var(--radius-sm, 6px); font-size: var(--text-sm, 13px); font-weight: 500; cursor: pointer; white-space: nowrap; }
.btn-primary { background: var(--primary-color); color: #fff; border: none; }
.btn-primary:disabled { opacity: .5; cursor: not-allowed; }
.btn-secondary { background: #fff; color: var(--text-main); border: 1px solid var(--border-color); }
.btn-danger { background: #dc2626; color: #fff; border: none; }
.cr-on { display: inline-flex; width: 16px; height: 16px; accent-color: var(--primary-color); cursor: pointer; }
.cr-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 12px; }
@media (max-width: 768px) { .cr-head { flex-direction: column; } }
.cr-buttons { display: flex; flex-wrap: wrap; gap: 8px; }
.cr-head h3 { margin: 0 0 4px; }
.cr-head p { margin: 0; max-width: 62ch; }
.cr-table { width: 100%; border-collapse: collapse; background: var(--bg-card, #fff); border: 1px solid var(--border-color); border-radius: var(--radius-md, 8px); overflow: hidden; }
.cr-table th { text-align: left; font-size: 11px; text-transform: uppercase; letter-spacing: .04em; color: var(--text-muted); padding: 8px 10px; border-bottom: 1px solid var(--border-color); }
.cr-table td { padding: 10px; border-bottom: 1px solid var(--border-color); vertical-align: top; font-size: 13px; }
.cr-table tr:last-child td { border-bottom: none; }
.cr-table tr.off td { opacity: .55; }
.cr-table .num { color: var(--text-muted); width: 36px; }
.cr-table .actions { white-space: nowrap; text-align: right; }
.cls { font-size: 11px; font-weight: 600; padding: 2px 6px; border-radius: 4px; background: #eef2ff; color: #3730a3; }
.cls.international, .cls.premium { background: #fee2e2; color: #b91c1c; }
.cls.emergency { background: #fef3c7; color: #92400e; }
.warn { color: #b45309; font-size: 12px; }
.btn-link { background: none; border: none; color: var(--primary-color, #4f46e5); cursor: pointer; font-size: 13px; padding: 2px 6px; }
.btn-link.danger { color: #dc2626; }
.cr-empty, .cr-error { padding: 12px 14px; border-radius: 8px; font-size: 13px; }
.cr-empty { background: #fffbeb; color: #92400e; }
.cr-error { background: #fef2f2; color: #b91c1c; }
.cr-mode { display: flex; gap: 16px; margin: 4px 0 10px; font-size: 13px; }
.cr-row2 { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.cr-row3 { display: grid; grid-template-columns: 2fr 1fr 1fr; gap: 12px; }
.cr-example { font-size: 13px; color: var(--text-muted); margin: 0 0 12px; }
.modal-overlay { position: fixed; inset: 0; background: rgba(0,0,0,.5); display: flex; align-items: center; justify-content: center; z-index: 2000; padding: 16px; }
.modal-card { background: #fff; border-radius: var(--radius-md, 8px); width: 620px; max-height: 90vh; overflow-y: auto; box-shadow: 0 20px 60px rgba(0,0,0,.15); }
.modal-card.small { width: 420px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 18px 22px 12px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; }
.modal-body { padding: 16px 22px; display: flex; flex-direction: column; gap: 10px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; padding: 14px 22px; border-top: 1px solid var(--border-color); }
.checkbox-row { display: flex; gap: 8px; align-items: center; font-size: 13px; margin-top: 4px; }
</style>
