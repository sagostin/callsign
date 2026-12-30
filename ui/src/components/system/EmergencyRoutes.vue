<template>
  <section class="emergency-routes">
    <div class="er-head">
      <div>
        <h3>Emergency routes</h3>
        <p>Which trunks carry calls to emergency numbers. The closest route to the caller is used: their location's, then their tenant's, then their country's, then everyone's. If its trunks fail, the wider ones are tried, then carrier routes that take the number.</p>
      </div>
      <button class="btn-primary" :disabled="!loaded" @click="open()">+ Add route</button>
    </div>

    <p v-if="loadError" class="er-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <template v-else-if="loaded">
      <p v-if="!routes.length" class="er-empty">None yet, so emergency calls use the carrier routes. Usually only 911 has one.</p>
      <table v-else class="er-table">
        <thead><tr><th>For</th><th>Trunks, in order</th><th></th></tr></thead>
        <tbody>
          <tr v-for="r in routes" :key="r.id">
            <td><strong>{{ scopeName(r) }}</strong><div class="sub">{{ scopeKind(r) }}</div></td>
            <td>
              <span v-for="(id, i) in r.gateway_ids" :key="id">{{ i ? ', then ' : '' }}<span :class="{ warn: !trunk(id)?.enabled }">{{ trunkName(id) }}</span></span>
            </td>
            <td class="actions">
              <button class="btn-link" @click="open(r)">Edit</button>
              <button class="btn-link danger" @click="remove(r)">Delete</button>
            </td>
          </tr>
        </tbody>
      </table>

      <h4>Where calls go now</h4>
      <p v-if="checkError" class="er-error" role="alert">{{ checkError }}</p>
      <template v-else>
        <p v-if="gapCount" class="er-empty">{{ gapCount === 1 ? '1 tenant has' : `${gapCount} tenants have` }} an emergency number that goes nowhere.</p>
        <table v-if="tenants.length" class="er-table">
          <thead><tr><th>Tenant</th><th>From</th><th>Numbers</th></tr></thead>
          <tbody>
            <template v-for="t in tenants" :key="t.id">
              <tr v-for="(p, i) in t.places" :key="t.id + '-' + p.location_id">
                <td><strong v-if="!i">{{ t.name }}</strong></td>
                <td>{{ p.name || 'No locations' }}<span v-if="p.name && p.default" class="sub"> (default)</span></td>
                <td>
                  <div v-for="n in p.numbers" :key="n.number">
                    <code class="num">{{ n.number }}</code>
                    <span v-if="n.works"> {{ n.trunks.join(', then ') }} <span class="sub">by {{ n.route }}</span></span>
                    <span v-else class="bad"> goes nowhere</span>
                  </div>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
        <p class="sub">This checks that a route exists and its trunks are turned on. It doesn't place a call or ask the carrier.</p>
      </template>
    </template>

    <Teleport to="body">
      <div v-if="form" class="modal-overlay" @click.self="form = null">
        <form class="modal-card" role="dialog" aria-modal="true" aria-labelledby="er-title" @submit.prevent="save">
          <div class="modal-header"><h3 id="er-title">{{ form.id ? 'Edit emergency route' : 'New emergency route' }}</h3></div>
          <div class="modal-body">
            <FormField label="For" for="er-kind">
              <select id="er-kind" v-model="form.kind" class="input-field">
                <option value="all">Everyone</option>
                <option value="country">A country's tenants</option>
                <option value="tenant">One tenant</option>
                <option value="location">One location</option>
              </select>
            </FormField>
            <FormField v-if="form.kind === 'country'" label="Country" for="er-country" required>
              <select id="er-country" v-model="form.country" class="input-field">
                <option value="" disabled>Pick a country…</option>
                <option v-for="c in countries" :key="c.code" :value="c.code">{{ c.name }}</option>
              </select>
            </FormField>
            <FormField v-if="form.kind === 'tenant' || form.kind === 'location'" label="Tenant" for="er-tenant" required>
              <select id="er-tenant" v-model.number="form.tenant_id" class="input-field" @change="form.location_id = 0">
                <option :value="0" disabled>Pick a tenant…</option>
                <option v-for="t in tenantList" :key="t.id" :value="t.id">{{ t.name }}</option>
              </select>
            </FormField>
            <FormField v-if="form.kind === 'location'" label="Location" for="er-location" required
              :hint="form.tenant_id && !theirLocations.length ? 'This tenant has no locations. They are added under its Settings → Locations.' : 'Extensions with no location of their own count as being at the default one.'">
              <select id="er-location" v-model.number="form.location_id" class="input-field" :disabled="!theirLocations.length">
                <option :value="0" disabled>Pick a location…</option>
                <option v-for="l in theirLocations" :key="l.id" :value="l.id">{{ l.name }}</option>
              </select>
            </FormField>
            <FormField v-for="(_, i) in form.gateway_ids" :key="i" :label="i ? 'If it fails, try' : 'Trunk'" :for="'er-gw' + i" :required="!i" :optional="!!i">
              <select :id="'er-gw' + i" v-model.number="form.gateway_ids[i]" class="input-field" @change="tidy">
                <option :value="0">{{ i ? 'No more' : 'Pick a trunk…' }}</option>
                <option v-for="g in usable" :key="g.id" :value="g.id" :disabled="form.gateway_ids.some((x, j) => j !== i && x === g.id)">{{ g.name }}{{ g.enabled ? '' : ' (off)' }}</option>
              </select>
            </FormField>
            <p class="sub">The number is sent as dialled. The carrier needs the address of each callback number on file.</p>
            <p v-if="formError" class="er-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="form = null">Cancel</button>
            <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save route' }}</button>
          </div>
        </form>
      </div>
    </Teleport>
  </section>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, watch, onMounted, onBeforeUnmount, inject } from 'vue'
import { systemAPI } from '@/services/api'
import FormField from '@/components/forms/FormField.vue'

const MAX_TRUNKS = 5
const toast = inject('toast', null)
const routes = ref([])
const trunks = ref([])
const tenantList = ref([])
const locations = ref([])
const countries = ref([])
const tenants = ref([]) // the check
const loaded = ref(false)
const loadError = ref('')
const checkError = ref('')
const form = ref(null)
const formError = ref('')
const saving = ref(false)

const trunk = (id) => trunks.value.find((g) => g.id === id)
const trunkName = (id) => {
  const g = trunk(id)
  return g ? g.name + (g.enabled ? '' : ' (off)') : 'deleted trunk'
}
const nameIn = (list, id) => list.find((x) => x.id === id)?.name || 'deleted'
const kindOf = (r) => (r.location_id ? 'location' : r.tenant_id ? 'tenant' : r.country ? 'country' : 'all')
const scopeName = (r) => ({
  all: () => 'Everyone',
  country: () => countries.value.find((c) => c.code === r.country)?.name || r.country,
  tenant: () => nameIn(tenantList.value, r.tenant_id),
  location: () => nameIn(locations.value, r.location_id),
}[kindOf(r)]())
const scopeKind = (r) => ({
  all: '', country: 'country', tenant: 'tenant', location: `location of ${nameIn(tenantList.value, r.tenant_id)}`,
}[kindOf(r)])
const gapCount = computed(() => tenants.value.filter((t) => t.gaps.length).length)

const theirLocations = computed(() => locations.value.filter((l) => l.tenant_id === form.value?.tenant_id))
// One tenant's trunk carries only its own calls.
const usable = computed(() => {
  const f = form.value
  const tenant = f && (f.kind === 'tenant' || f.kind === 'location') ? f.tenant_id : 0
  return trunks.value.filter((g) => !g.tenant_id || g.tenant_id === tenant)
})

async function load() {
  loadError.value = ''
  try {
    const r = await systemAPI.listEmergencyRoutes()
    const meta = r._meta || r
    routes.value = r.data || []
    trunks.value = meta.trunks || []
    tenantList.value = meta.tenants || []
    locations.value = meta.locations || []
    countries.value = meta.countries || []
    loaded.value = true
  } catch (e) {
    loadError.value = e.message || "The emergency routes couldn't be loaded."
    return
  }
  try {
    tenants.value = (await systemAPI.checkEmergencyRoutes()).data || []
    checkError.value = ''
  } catch (e) {
    checkError.value = e.message || "Where calls go couldn't be checked."
  }
}
const onKey = (e) => { if (e.key === 'Escape' && !saving.value) form.value = null }
onMounted(() => { load(); window.addEventListener('keydown', onKey) })
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

function open(r) {
  formError.value = ''
  form.value = r
    ? { id: r.id, kind: kindOf(r), country: r.country, tenant_id: r.tenant_id || 0, location_id: r.location_id || 0, gateway_ids: [...r.gateway_ids] }
    : { kind: 'all', country: '', tenant_id: 0, location_id: 0, gateway_ids: [] }
  tidy()
}
// Keeps one empty choice after the last trunk picked.
function tidy() {
  const picked = form.value.gateway_ids.filter(Boolean)
  form.value.gateway_ids = picked.length < MAX_TRUNKS ? [...picked, 0] : picked
}
// Trunks of the tenant picked before can't stay.
watch(() => [form.value?.kind, form.value?.tenant_id], () => {
  if (!form.value) return
  formError.value = ''
  const ok = new Set(usable.value.map((g) => g.id))
  form.value.gateway_ids = form.value.gateway_ids.filter((id) => !id || ok.has(id) || !trunk(id))
  tidy()
})

async function save() {
  const f = form.value
  if (f.kind === 'country' && !f.country) { formError.value = 'Pick a country'; return }
  if ((f.kind === 'tenant' || f.kind === 'location') && !f.tenant_id) { formError.value = 'Pick a tenant'; return }
  if (f.kind === 'location' && !f.location_id) { formError.value = 'Pick a location'; return }
  const data = { country: f.kind === 'country' ? f.country : '', tenant_id: ['tenant', 'location'].includes(f.kind) ? f.tenant_id : 0,
    location_id: f.kind === 'location' ? f.location_id : 0, gateway_ids: f.gateway_ids.filter(Boolean) }
  formError.value = ''
  saving.value = true
  try {
    await (f.id ? systemAPI.updateEmergencyRoute(f.id, data) : systemAPI.createEmergencyRoute(data))
    form.value = null
    toast?.success('Emergency route saved')
    await load()
  } catch (e) {
    formError.value = e.message || "The route couldn't be saved."
  } finally {
    saving.value = false
  }
}
async function remove(r) {
  if (!(await askFirst(`Delete the emergency route for ${scopeName(r)}? Its calls take the next wider route, or the carrier routes.`, 'Delete'))) return
  try {
    await systemAPI.deleteEmergencyRoute(r.id)
    toast?.success('Emergency route deleted')
  } catch (e) {
    toast?.error(e.message || "The route couldn't be deleted.")
  }
  await load()
}
</script>

<style scoped>
.er-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 12px; }
.er-head h3 { margin: 0 0 4px; }
.er-head p { margin: 0; max-width: 70ch; font-size: 13px; line-height: 1.5; color: var(--text-muted); }
h4 { margin: 24px 0 10px; font-size: 14px; }
.er-table { width: 100%; border-collapse: collapse; background: var(--bg-card, #fff); border: 1px solid var(--border-color); border-radius: 8px; overflow: hidden; }
.er-table th { text-align: left; font-size: 11px; text-transform: uppercase; letter-spacing: .04em; color: var(--text-muted); padding: 8px 10px; border-bottom: 1px solid var(--border-color); }
.er-table td { padding: 10px; border-bottom: 1px solid var(--border-color); vertical-align: top; font-size: 13px; line-height: 1.6; }
.er-table tr:last-child td { border-bottom: none; }
.er-table .actions { white-space: nowrap; text-align: right; }
.sub { font-size: 12px; color: var(--text-muted); }
p.sub { margin: 8px 0 0; }
.num { margin-right: 8px; }
.warn { color: #b45309; }
.bad { color: #b91c1c; font-weight: 600; }
.er-empty, .er-error { margin: 0 0 12px; padding: 12px 14px; border-radius: 8px; font-size: 13px; }
.er-empty { background: #fffbeb; color: #92400e; }
.er-error { background: #fef2f2; color: #b91c1c; }
.input-field { width: 100%; box-sizing: border-box; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 14px; background: #fff; }
.input-field:focus { outline: none; border-color: var(--primary-color); box-shadow: 0 0 0 3px rgba(79, 70, 229, .12); }
.btn-primary, .btn-secondary { padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; white-space: nowrap; }
.btn-primary { background: var(--primary-color); color: #fff; border: none; }
.btn-primary:disabled { opacity: .5; cursor: not-allowed; }
.btn-secondary { background: #fff; color: var(--text-main); border: 1px solid var(--border-color); }
.btn-link { background: none; border: none; color: var(--primary-color); cursor: pointer; font-size: 13px; padding: 2px 6px; }
.btn-link.danger { color: #dc2626; }
.modal-overlay { position: fixed; inset: 0; background: rgba(0,0,0,.5); display: flex; align-items: center; justify-content: center; z-index: 2000; padding: 16px; }
.modal-card { background: #fff; border-radius: 8px; width: 520px; max-height: 90vh; overflow-y: auto; box-shadow: 0 20px 60px rgba(0,0,0,.15); }
.modal-header { padding: 18px 22px 12px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; }
.modal-body { padding: 16px 22px; display: flex; flex-direction: column; gap: 10px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; padding: 14px 22px; border-top: 1px solid var(--border-color); }
</style>
