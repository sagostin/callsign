<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Call Limits</h2>
        <p class="text-muted text-sm intro">
          <template v-if="provider">Catches a stolen password before it costs thousands. When a tenant reaches a limit, system admins and the tenant's admins get an email.</template>
          <template v-else>Catches a stolen password before it costs thousands. When a limit is reached, your admins get an email.</template>
          Emergency and toll-free calls are never counted or refused.
        </p>
      </div>
      <button class="btn-primary" @click="openNew"><PlusIcon class="btn-icon" /> New limit</button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <template v-else>
      <DataTable :columns="columns" :data="rows" actions :empty="provider ? 'No limits. Tenants can set their own.' : 'No limits yet.'">
        <template #kind="{ row }">{{ kindName(row.kind) }}</template>
        <template #who="{ row }">{{ row.who === 'extension' ? 'Each extension' : 'Whole company' }}</template>
        <template #scope="{ row }">{{ scopeName(row) }}</template>
        <template #calls="{ row }">{{ limitText(row) }}</template>
        <template #action="{ row }">
          <template v-if="!row.calls && !row.minutes">—</template>
          <template v-else>{{ row.action === 'stop' ? 'Refuse more calls and email' : 'Email only' }}</template>
        </template>
        <template #enabled="{ row }">
          <span v-if="row.fixed" class="text-muted">Set by your provider</span>
          <label v-else class="switch">
            <input type="checkbox" :checked="row.enabled" :disabled="busy === row.id" :aria-label="`${kindName(row.kind)}, ${limitText(row)}`" @change="toggle(row)">
            <span class="slider round"></span>
          </label>
        </template>
        <template #actions="{ row }">
          <template v-if="!row.fixed">
            <button class="btn-link" @click="openEdit(row)">Edit</button>
            <button class="btn-link danger" @click="remove(row)">Delete</button>
          </template>
        </template>
      </DataTable>

      <section v-if="!provider" class="part">
        <div class="part-head">
          <h3>Calls abroad</h3>
          <button class="btn-secondary for-managers" @click="openPlaces">Change</button>
        </div>
        <p v-if="!places.length">Allowed to every country.</p>
        <p v-else>Only to {{ places.map((p) => p.name).join(', ') }}. Calls to other countries are refused.</p>
      </section>

      <section class="part">
        <h3>Reached in the last 30 days</h3>
        <p v-if="!hits.length" class="text-muted">None.</p>
        <DataTable v-else :columns="hitColumns" :data="hits" actions>
          <template #at="{ row }">{{ when(row.at) }}</template>
          <template #text="{ row }">{{ row.text }}<span class="sub">Last number called: {{ row.last_number }}</span></template>
          <template #stopping="{ row }">
            <strong v-if="row.stopping" class="bad">Calls refused now</strong>
            <template v-else-if="row.cleared_at">Allowed again {{ when(row.cleared_at) }}</template>
            <template v-else>{{ row.action === 'stop' ? 'Calls were refused' : 'Email only' }}</template>
          </template>
          <template #actions="{ row }">
            <button v-if="row.stopping && (provider || !row.provider)" class="btn-link" :disabled="busy === `h${row.id}`" @click="allow(row)">Allow again</button>
            <span v-else-if="row.stopping" class="text-muted text-sm">Ask your provider</span>
          </template>
        </DataTable>
      </section>
    </template>

    <Teleport to="body">
      <div v-if="form" class="modal-overlay" @click.self="close">
        <form class="modal-card" role="dialog" aria-modal="true" :aria-label="form.id ? 'Edit limit' : 'New limit'" @submit.prevent="save">
          <div class="modal-header">
            <h3>{{ form.id ? 'Edit limit' : 'New limit' }}</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <FormField v-if="provider" label="Applies to" for="cl-scope" hint="A limit for one tenant replaces its plan's, and a plan's replaces the one for all tenants.">
              <select id="cl-scope" v-model="form.scope" class="input-field">
                <option value="">All tenants</option>
                <optgroup v-if="plans.length" label="A plan">
                  <option v-for="p in plans" :key="p.id" :value="`plan:${p.id}`">{{ p.name }}</option>
                </optgroup>
                <optgroup v-if="tenants.length" label="One tenant">
                  <option v-for="t in tenants" :key="t.id" :value="`tenant:${t.id}`">{{ t.name }}</option>
                </optgroup>
              </select>
            </FormField>
            <div class="pair">
              <FormField label="Counts" for="cl-kind">
                <select id="cl-kind" v-model="form.kind" class="input-field">
                  <option v-for="k in kinds" :key="k" :value="k">{{ kindName(k) }}</option>
                </select>
              </FormField>
              <FormField label="For" for="cl-who">
                <select id="cl-who" v-model="form.who" class="input-field">
                  <option value="extension">Each extension</option>
                  <option value="tenant">Whole company</option>
                </select>
              </FormField>
            </div>
            <div class="three">
              <FormField label="Calls" for="cl-calls">
                <input id="cl-calls" v-model="form.calls" class="input-field" type="number" min="0" max="1000000" step="1" placeholder="No limit">
              </FormField>
              <FormField label="Minutes" for="cl-minutes">
                <input id="cl-minutes" v-model="form.minutes" class="input-field" type="number" min="0" max="1000000" step="1" placeholder="No limit">
              </FormField>
              <FormField label="In" for="cl-period">
                <select id="cl-period" v-model="form.period" class="input-field">
                  <option value="hour">An hour</option>
                  <option value="day">A day</option>
                </select>
              </FormField>
            </div>
            <p v-if="form.kind === 'international'" class="ff-hint">In the United States and Canada this includes the Caribbean and other countries dialled with +1, and 900 numbers.</p>
            <fieldset class="then">
              <legend class="ff-label">At the limit</legend>
              <label class="check-row"><input v-model="form.action" type="radio" value="warn"> <span>Email the admins. Calls still go out.</span></label>
              <label class="check-row"><input v-model="form.action" type="radio" value="stop"> <span>Email the admins and refuse more of these calls until the {{ form.period }} has passed. Calls already going on aren't cut off.</span></label>
            </fieldset>
            <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="close">Cancel</button>
            <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save limit' }}</button>
          </div>
        </form>
      </div>

      <div v-if="placeForm" class="modal-overlay" @click.self="close">
        <form class="modal-card" role="dialog" aria-modal="true" aria-label="Calls abroad" @submit.prevent="savePlaces">
          <div class="modal-header">
            <h3>Calls abroad</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <label class="check-row"><input v-model="placeForm.some" type="radio" :value="false"> <span>To every country</span></label>
            <label class="check-row"><input v-model="placeForm.some" type="radio" :value="true"> <span>Only to these countries</span></label>
            <template v-if="placeForm.some">
              <ul v-if="placeForm.places.length" class="chips">
                <li v-for="p in placeForm.places" :key="p.name">{{ p.name }}
                  <button type="button" class="chip-x" :aria-label="`Remove ${p.name}`" @click="placeForm.places = placeForm.places.filter((x) => x !== p)">✕</button>
                </li>
              </ul>
              <FormField label="Add a country" for="cl-place">
                <select id="cl-place" class="input-field" @change="addPlace">
                  <option value="">Choose…</option>
                  <option v-for="p in otherPlaces" :key="p.name" :value="p.name">{{ p.name }} ({{ p.codes.join(', ') }})</option>
                </select>
              </FormField>
            </template>
            <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="close">Cancel</button>
            <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
          </div>
        </form>
      </div>
    </Teleport>
  </div>
</template>

<script setup>
// A tenant's call limits, and with `provider` the ones system admins set for
// their tenants.
import { ref, computed, inject, onMounted, onBeforeUnmount } from 'vue'
import { Plus as PlusIcon } from 'lucide-vue-next'
import { askFirst } from '@/composables/useAsk'
import DataTable from '@/components/common/DataTable.vue'
import FormField from '@/components/forms/FormField.vue'
import { callLimitsAPI, providerLimitsAPI, systemAPI } from '@/services/api'
import { kindName, kindChoices, limitText } from '@/utils/callLimits'
import { callCountries, placesOf } from '@/utils/callingCodes'

const props = defineProps({ provider: { type: Boolean, default: false } })
const api = props.provider ? providerLimitsAPI : callLimitsAPI
const toast = inject('toast', null)

const columns = [
  { key: 'kind', label: 'Counts' },
  { key: 'who', label: 'For' },
  ...(props.provider ? [{ key: 'scope', label: 'Applies to' }] : []),
  { key: 'calls', label: 'Limit' },
  { key: 'action', label: 'At the limit' },
  { key: 'enabled', label: 'On' },
]
const hitColumns = [
  { key: 'at', label: 'When' },
  ...(props.provider ? [{ key: 'tenant', label: 'Tenant' }] : []),
  { key: 'text', label: 'What happened' },
  { key: 'limit', label: 'Limit' },
  { key: 'stopping', label: 'Result' },
]

const rows = ref([])
const hits = ref([])
const places = ref([])
const kinds = ref([])
const tenants = ref([])
const plans = ref([])
const loading = ref(true)
const loadError = ref('')
const busy = ref(null)
const world = callCountries()

const load = async () => {
  try {
    const [res, ts, ps] = await Promise.all([api.list(), ...(props.provider ? [systemAPI.listTenants(), systemAPI.listProfiles()] : [])])
    const meta = res._meta || {}
    // The provider's come first: a tenant can't change them.
    rows.value = [...(meta.provider || []).map((l, i) => ({ ...l, id: `p${i}`, fixed: true })), ...(res.data || [])]
    hits.value = meta.hits || []
    kinds.value = kindChoices(meta.call_classes)
    places.value = placesOf(meta.countries || [], world)
    tenants.value = ts?.data || []
    plans.value = ps?.data || []
    loadError.value = ''
  } catch (e) {
    loadError.value = e.data?.error || e.message || "The call limits couldn't be loaded."
  } finally {
    loading.value = false
  }
}

const when = (t) => new Date(t).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })
const nameIn = (list, id, what) => list.find((x) => x.id === id)?.name || `A deleted ${what}`
const scopeName = (l) => (l.only_tenant ? nameIn(tenants.value, l.only_tenant, 'tenant') : l.only_plan ? `${nameIn(plans.value, l.only_plan, 'plan')} plan` : 'All tenants')

const toggle = async (l) => {
  busy.value = l.id
  try {
    await api.update(l.id, { enabled: !l.enabled })
  } catch (e) {
    toast?.error(e.data?.error || e.message, "The limit couldn't be changed")
  }
  await load()
  busy.value = null
}
const remove = async (l) => {
  if (!(await askFirst(`Delete the limit of ${limitText(l)} on ${kindName(l.kind).toLowerCase()}?`, 'Delete'))) return
  try {
    await api.delete(l.id)
    toast?.success('Limit deleted')
  } catch (e) {
    toast?.error(e.data?.error || e.message, "The limit couldn't be deleted")
  }
  await load()
}
const allow = async (h) => {
  if (!(await askFirst('Allow these calls again? The count starts over from now. First make sure that someone there made the calls.', 'Allow again'))) return
  busy.value = `h${h.id}`
  try {
    await api.allow(h.id)
    toast?.success('Calls are allowed again')
  } catch (e) {
    toast?.error(e.data?.error || e.message, "That didn't work")
  }
  await load()
  busy.value = null
}

const form = ref(null)
const placeForm = ref(null)
const formError = ref('')
const saving = ref(false)
const openNew = () => {
  formError.value = ''
  form.value = { scope: '', kind: 'international', who: 'extension', calls: '', minutes: '', period: 'hour', action: 'warn' }
}
const openEdit = (l) => {
  formError.value = ''
  form.value = { ...l, calls: l.calls || '', minutes: l.minutes || '', scope: l.only_tenant ? `tenant:${l.only_tenant}` : l.only_plan ? `plan:${l.only_plan}` : '' }
}
const openPlaces = () => {
  formError.value = ''
  placeForm.value = { some: places.value.length > 0, places: [...places.value] }
}
const close = () => { if (!saving.value) form.value = placeForm.value = null }
const onKey = (e) => { if (e.key === 'Escape') close() }
onMounted(() => { load(); window.addEventListener('keydown', onKey) })
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

const send = async (call) => {
  saving.value = true
  formError.value = ''
  try {
    await call()
    form.value = placeForm.value = null
    toast?.success('Saved')
    await load()
  } catch (e) {
    formError.value = e.data?.error || e.message || "It couldn't be saved"
  } finally {
    saving.value = false
  }
}
const save = () => {
  const f = form.value
  const data = { kind: f.kind, who: f.who, period: f.period, action: f.action, calls: Number(f.calls) || 0, minutes: Number(f.minutes) || 0 }
  if (props.provider) {
    const [what, id] = f.scope.split(':')
    data.only_tenant = what === 'tenant' ? Number(id) : 0
    data.only_plan = what === 'plan' ? Number(id) : 0
  }
  return send(() => (f.id ? api.update(f.id, data) : api.create(data)))
}

const otherPlaces = computed(() => world.filter((p) => !placeForm.value?.places.some((x) => x.name === p.name)))
const addPlace = (e) => {
  const p = world.find((x) => x.name === e.target.value)
  if (p) placeForm.value.places.push(p)
  e.target.value = ''
}
const savePlaces = () => {
  const f = placeForm.value
  if (f.some && !f.places.length) {
    formError.value = 'Add a country, or allow every country.'
    return
  }
  send(() => api.setCountries(f.some ? f.places.flatMap((p) => p.codes) : []))
}
</script>

<style scoped>
.intro { max-width: 72ch; }
.part { margin-top: 28px; font-size: var(--text-sm); }
.part h3 { margin: 0 0 8px; font-size: 14px; }
.part p { margin: 0; max-width: 72ch; }
.part-head { display: flex; align-items: center; gap: 12px; margin-bottom: 8px; }
.part-head h3 { margin: 0; }
.sub { display: block; font-size: var(--text-xs); color: var(--text-muted); }
.bad, .danger { color: var(--status-bad); }
.form-error { color: var(--status-bad); font-size: 13px; }
.input-field { width: 100%; }
.modal-card { width: 560px; max-width: 100%; }
.modal-body { display: flex; flex-direction: column; gap: 14px; }
.pair { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.three { display: grid; grid-template-columns: 1fr 1fr 1fr; gap: 12px; }
.then { border: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 8px; }
.then legend { margin-bottom: 6px; }
.check-row { display: flex; gap: 8px; align-items: flex-start; font-size: 13px; }
.check-row input { margin-top: 2px; flex: none; }
.chips { list-style: none; margin: 0; padding: 0; display: flex; flex-wrap: wrap; gap: 6px; }
.chips li { display: flex; align-items: center; gap: 4px; padding: 4px 4px 4px 10px; font-size: 13px; border: 1px solid var(--border-color); border-radius: 6px; }
.chip-x { border: none; background: none; cursor: pointer; padding: 4px 6px; color: var(--text-muted); }
</style>
