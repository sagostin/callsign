<template>
  <div>
    <section>
      <div class="section-head">
        <div>
          <h3>Locations</h3>
          <p class="hint">Where your phones are. Emergency services are sent to the address your carrier has on file for the callback number, so keep the two the same.</p>
        </div>
        <button class="btn-secondary" @click="open()">Add location</button>
      </div>

      <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
      <p v-else-if="loaded && !locations.length" class="empty">No locations yet. Add the address people would need in an emergency.</p>
      <ul v-else class="list">
        <li v-for="loc in locations" :key="loc.id">
          <div class="main">
            <span class="name">{{ loc.name }} <span v-if="loc.is_default" class="tag">Default</span></span>
            <span v-if="addressOf(loc)">{{ addressOf(loc) }}</span>
            <span v-else class="warn">No address. Edit this location to add one.</span>
            <span class="sub">{{ callbackOf(loc) ? `Callback ${callbackOf(loc)}` : "No callback number: the extension's outbound number is sent" }}</span>
            <span v-if="sos(loc.id)" class="sub" :class="{ warn: !sos(loc.id).ok }">{{ sos(loc.id).text }}</span>
          </div>
          <div class="row-actions">
            <button class="btn-link" @click="open(loc)">Edit</button>
            <button class="btn-link danger" @click="remove(loc)">Delete</button>
          </div>
        </li>
      </ul>
    </section>

    <EmergencyAlerts />

    <div v-if="form" class="modal-overlay" @click.self="form = null" @keydown.esc="form = null">
      <form class="modal-card" @submit.prevent="save">
        <div class="modal-header">
          <h3>{{ form.id ? 'Edit location' : 'Add location' }}</h3>
          <button type="button" class="close-btn" aria-label="Close" @click="form = null">×</button>
        </div>
        <div class="modal-body">
          <div class="form-group">
            <label for="loc-name">Name</label>
            <input id="loc-name" v-model="form.name" class="input-field" placeholder="Front office">
          </div>
          <div class="form-group">
            <label for="loc-address1">Street address</label>
            <input id="loc-address1" v-model="form.address1" class="input-field">
          </div>
          <div class="form-group">
            <label for="loc-address2">Floor, suite or room</label>
            <input id="loc-address2" v-model="form.address2" class="input-field" placeholder="2nd floor, east side">
          </div>
          <div class="form-row">
            <div class="form-group grow">
              <label for="loc-city">City</label>
              <input id="loc-city" v-model="form.city" class="input-field">
            </div>
            <div class="form-group">
              <label for="loc-state">State or region</label>
              <input id="loc-state" v-model="form.state" class="input-field">
            </div>
            <div class="form-group">
              <label for="loc-zip">Postal code</label>
              <input id="loc-zip" v-model="form.zip_code" class="input-field">
            </div>
          </div>
          <div class="form-group">
            <label for="loc-callback">Callback number</label>
            <input id="loc-callback" v-model="form.caller_id" list="loc-numbers" class="input-field" inputmode="tel" :placeholder="locale.example">
            <datalist id="loc-numbers">
              <option v-for="n in numbers" :key="n.id" :value="n.destination_number">{{ n.description || '' }}</option>
            </datalist>
            <span class="hint">Sent on emergency calls from here. It has to be registered to this address with your carrier.</span>
          </div>
          <label class="check"><input v-model="form.is_default" type="checkbox"> Use for extensions with no location of their own</label>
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
import { locationAPI, numbersAPI, emergencyAPI } from '../../services/api'
import EmergencyAlerts from '../../components/settings/EmergencyAlerts.vue'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const toast = inject('toast')
const locations = ref([])
const numbers = ref([])
const loaded = ref(false)
const loadError = ref('')
const form = ref(null)
const formError = ref('')
const saving = ref(false)

const addressOf = (l) => [l.address1, l.address2, l.city, `${l.state || ''} ${l.zip_code || ''}`].map((s) => (s || '').trim()).filter(Boolean).join(', ')
const callbackOf = (l) => l.system_number?.phone_number || l.caller_id || ''

// Whether emergency numbers can be called from each location.
const places = ref([])
const sos = (id) => {
  const p = places.value.find((x) => x.location_id === id)
  if (!p) return null
  const bad = p.numbers.filter((n) => !n.works).map((n) => n.number)
  return bad.length ? { ok: false, text: `Calls to ${bad.join(' and ')} from here don't go anywhere. Ask your provider.` }
    : { ok: true, text: `${p.numbers.map((n) => n.number).join(' and ')} can be called` }
}

const load = async () => {
  emergencyAPI.routing().then((r) => { places.value = r.data || [] }).catch(() => { places.value = [] })
  try {
    const data = (await locationAPI.list()).data
    locations.value = Array.isArray(data) ? data : []
    loadError.value = ''
    loaded.value = true
  } catch (e) {
    loadError.value = e.message || "The locations couldn't be loaded."
  }
}
onMounted(() => {
  load()
  numbersAPI.list().then((r) => { numbers.value = (r.data?.data || r.data || []).filter((n) => n.destination_number) }).catch(() => {})
})

const open = (l) => {
  form.value = {
    id: l?.id, name: l?.name || '', address1: l?.address1 || '', address2: l?.address2 || '', city: l?.city || '',
    state: l?.state || '', zip_code: l?.zip_code || '', caller_id: l ? callbackOf(l) : '', is_default: l ? !!l.is_default : !locations.value.length
  }
  formError.value = ''
}

const save = async () => {
  const { id, ...data } = form.value
  data.caller_id = data.caller_id.replace(/[\s().-]/g, '')
  data.system_number_id = 0 // the number typed here is the one that's used
  saving.value = true
  formError.value = ''
  try {
    await (id ? locationAPI.update(id, data) : locationAPI.create(data))
    form.value = null
    toast?.success('Location saved')
    await load()
  } catch (e) {
    formError.value = e.message || "The location couldn't be saved."
  } finally {
    saving.value = false
  }
}

const remove = async (l) => {
  if (!(await askFirst(`Delete "${l.name}"? Extensions there go back to the default location.`, 'Delete'))) return
  try {
    await locationAPI.delete(l.id)
    toast?.success('Location deleted')
    await load()
  } catch (e) {
    toast?.error(e.message || "The location couldn't be deleted.")
  }
}
</script>

<style scoped>
.section-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 16px; }
.section-head h3 { margin: 0 0 4px; font-size: 16px; font-weight: 600; }
.hint { display: block; margin: 4px 0 0; font-size: 12px; line-height: 1.5; color: var(--text-muted); max-width: 65ch; }
.empty { font-size: 13px; color: var(--text-muted); }
.list { list-style: none; margin: 0; padding: 0; border: 1px solid var(--border-color); border-radius: 8px; background: white; }
.list li { display: flex; justify-content: space-between; gap: 16px; padding: 14px 16px; border-top: 1px solid var(--border-color); }
.list li:first-child { border-top: none; }
.main { display: flex; flex-direction: column; gap: 2px; font-size: 13px; min-width: 0; }
.name { font-weight: 600; }
.sub { font-size: 12px; color: var(--text-muted); }
.warn { color: #b45309; }
.tag { margin-left: 6px; padding: 1px 6px; border-radius: 4px; background: #f1f5f9; color: #475569; font-size: 11px; font-weight: 600; }
.row-actions { display: flex; align-items: flex-start; gap: 12px; white-space: nowrap; }
.btn-primary, .btn-secondary { padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; white-space: nowrap; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.btn-link.danger { color: #dc2626; }
.form-error { color: #b91c1c; font-size: 13px; }

.modal-overlay { position: fixed; inset: 0; background: rgba(0,0,0,0.5); z-index: 100; display: flex; align-items: center; justify-content: center; }
.modal-card { background: white; border-radius: 12px; width: 90%; max-width: 520px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; font-size: 16px; }
.close-btn { width: 28px; height: 28px; border: none; background: #f1f5f9; border-radius: 6px; font-size: 18px; cursor: pointer; }
.modal-body { padding: 20px; max-height: 65vh; overflow-y: auto; }
.modal-footer { display: flex; justify-content: flex-end; gap: 10px; padding: 16px 20px; border-top: 1px solid var(--border-color); }
.form-group { margin-bottom: 16px; }
.form-group label { display: block; font-size: 12px; font-weight: 600; margin-bottom: 6px; }
.form-row { display: flex; gap: 12px; }
.form-row .form-group { flex: 1; min-width: 0; }
.form-row .form-group.grow { flex: 2; }
.input-field { width: 100%; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 13px; box-sizing: border-box; }
.input-field:focus { border-color: var(--primary-color); outline: none; }
.check { display: flex; align-items: center; gap: 8px; font-size: 13px; }
</style>
