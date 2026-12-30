<template>
  <div class="view-header">
    <div class="header-left">
      <button class="back-link" @click="$router.push('/admin/routing')">← Numbers</button>
      <h2>{{ number ? formatPhoneNumber(number.destination_number) : 'Edit number' }}</h2>
    </div>
    <div class="header-actions" v-if="number">
      <router-link class="flow-link" :to="{ path: '/admin/call-flows', query: { from: `number:${number.id}` } }">See its call flow</router-link>
      <button v-if="number.own_trunk_id || mayAdd" class="btn-danger" @click="removeNumber">Remove number</button>
    </div>
  </div>

  <div class="form-container">
    <div v-if="loading" class="loading-state">Loading number…</div>
    <div v-else-if="error" class="error-state">{{ error }}</div>

    <template v-else>
      <p v-if="!number.own_trunk_id && !mayAdd" class="field-help">Your provider manages this number. You choose where it rings; ask them to change or remove it.</p>
      <div class="form-section">
        <h3>Calls to this number</h3>
        <div v-if="number.own_trunk_id && ownTrunks.length > 1" class="form-group">
          <label for="num-trunk">Arrives on</label>
          <select id="num-trunk" v-model="form.ownTrunkId" class="input-field">
            <option v-for="t in ownTrunks" :key="t.id" :value="t.id">{{ t.name }}</option>
          </select>
        </div>
        <div class="form-group">
          <label>Send calls to</label>
          <DestinationPicker
            v-model:type="form.destinationType"
            v-model:target="form.destinationTarget"
            label="Routing destination"
          />
        </div>

        <div class="form-group">
          <label for="num-desc">Description</label>
          <input id="num-desc" v-model="form.description" type="text" class="input-field" placeholder="e.g. Main line">
        </div>

        <div class="form-group">
          <label for="num-cid">Caller name prefix</label>
          <input id="num-cid" v-model="form.callerIdNamePrefix" type="text" class="input-field" placeholder="e.g. Sales - ">
          <span class="field-help">Added in front of the caller's name, so whoever answers knows which number was called.</span>
        </div>

        <div class="form-group">
          <label for="num-tone">Ring tone name</label>
          <input id="num-tone" v-model="form.alertInfo" type="text" class="input-field" maxlength="40" placeholder="e.g. sales">
          <span class="field-help">Phones that have a ring set up for this name use it. Others ring as usual. A ring group's own ring tone comes first.</span>
        </div>

        <div class="form-group checkbox-row">
          <label class="inline check-item">
            <input v-model="form.recordEnabled" type="checkbox"> Record calls to this number
          </label>
          <label class="inline check-item">
            <input v-model="form.enabled" type="checkbox"> Enabled
          </label>
        </div>
      </div>

      <div class="form-section">
        <h3>Caller rules</h3>
        <CallerRules v-model="form.callerRules" />
      </div>

      <div class="form-section" v-if="faxAvailable && form.destinationType !== 'fax_box'">
        <h3>Fax detection</h3>
        <div class="form-group">
          <label for="num-fax">When a fax calls</label>
          <select id="num-fax" v-model="form.faxDetectBoxId" class="input-field">
            <option :value="null">Don't listen for faxes</option>
            <option v-for="b in faxBoxes" :key="b.id" :value="b.id">Send it to {{ b.name }}</option>
          </select>
          <span class="field-help">
            The number answers every call and listens for fax tones for {{ detectSeconds }} seconds.
            Faxes go to the fax box; everyone else is then put through as usual, after a short silence.
          </span>
        </div>
      </div>

      <div class="form-actions">
        <button class="btn-primary" :disabled="saving" @click="saveChanges">
          {{ saving ? 'Saving…' : 'Save changes' }}
        </button>
      </div>
    </template>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { can } from '../../services/access'
import { numbersAPI, faxAPI } from '../../services/api.js'
import DestinationPicker from '../../components/common/DestinationPicker.vue'
import CallerRules from '../../components/routing/CallerRules.vue'
import { rulesFromServer, rulesToServer, rulesError } from '../../services/callerRules'
import { useDestinations } from '../../services/destinations'
import { formatPhoneNumber } from '../../utils/formatters'
import { ringToneError } from '../../utils/ringTone'

const router = useRouter()
const route = useRoute()
const toast = inject('toast')
const { findType } = useDestinations()

// Matches the server's listening window (route.FaxDetectSeconds).
const detectSeconds = 5

const loading = ref(true)
const saving = ref(false)
const error = ref(null)
const number = ref(null)
const mayAdd = ref(false)
const ownTrunks = ref([])
const faxBoxes = ref([])
const faxAvailable = ref(false)

const form = ref({
  destinationType: 'extension',
  destinationTarget: '',
  description: '',
  callerIdNamePrefix: '',
  alertInfo: '',
  recordEnabled: false,
  enabled: true,
  faxDetectBoxId: null,
  callerRules: [],
  ownTrunkId: null,
})

const errText = (err) => err.response?.data?.error || err.message || 'Unknown error'

const load = async () => {
  try {
    const { data: n, _meta } = await numbersAPI.get(route.params.id)
    number.value = n
    mayAdd.value = !!_meta?.may_add
    ownTrunks.value = _meta?.own_trunks || []
    form.value = {
      destinationType: n.destination_type || 'extension',
      destinationTarget: String(n.destination_target || ''),
      description: n.description || '',
      callerIdNamePrefix: n.caller_id_name_prefix || '',
      alertInfo: n.alert_info || '',
      recordEnabled: !!n.record_enabled,
      enabled: n.enabled !== false,
      faxDetectBoxId: n.fax_detect_box_id || null,
      callerRules: rulesFromServer(n.caller_rules),
      ownTrunkId: n.own_trunk_id,
    }
  } catch (err) {
    error.value = `Couldn't load the number: ${errText(err)}`
  } finally {
    loading.value = false
  }
  // Fax boxes for fax detection; none (or fax turned off) hides it.
  if (!can('fax')) return
  try {
    const { data } = await faxAPI.listBoxes()
    faxBoxes.value = (data || []).filter(b => b.enabled !== false)
    faxAvailable.value = faxBoxes.value.length > 0 || !!form.value.faxDetectBoxId
  } catch {
    faxAvailable.value = false
  }
}

const removeNumber = async () => {
  if (!(await askFirst(`Remove ${formatPhoneNumber(number.value.destination_number)}? Calls to it will no longer reach you.`, 'Remove'))) return
  try {
    await numbersAPI.delete(route.params.id)
    router.push('/admin/routing')
  } catch (err) {
    toast?.error(`Couldn't remove the number: ${errText(err)}`)
  }
}

const saveChanges = async () => {
  if (!form.value.destinationTarget && findType(form.value.destinationType)?.target !== 'none') {
    toast?.error('Choose where calls go')
    return
  }
  const problem = ringToneError(form.value.alertInfo) || rulesError(form.value.callerRules, (t) => findType(t)?.target !== 'none')
  if (problem) {
    toast?.error(problem)
    return
  }
  saving.value = true
  try {
    const f = form.value
    await numbersAPI.update(route.params.id, {
      destination_type: f.destinationType,
      destination_target: f.destinationTarget,
      description: f.description.trim(),
      caller_id_name_prefix: f.callerIdNamePrefix,
      alert_info: f.alertInfo.trim(),
      record_enabled: f.recordEnabled,
      enabled: f.enabled,
      fax_detect_box_id: f.destinationType === 'fax_box' ? null : f.faxDetectBoxId,
      caller_rules: rulesToServer(f.callerRules),
      own_trunk_id: f.ownTrunkId,
    })
    toast?.success('Number saved')
    router.push('/admin/routing')
  } catch (err) {
    toast?.error(`Couldn't save: ${errText(err)}`)
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.header-left { display: flex; flex-direction: column; gap: 8px; margin-bottom: var(--spacing-xl); }
.view-header { display: flex; justify-content: space-between; }
.back-link { background: none; border: none; color: var(--text-muted); cursor: pointer; padding: 0; font-size: var(--text-xs); text-align: left; }
.header-actions { display: flex; align-items: flex-start; gap: 16px; }
.flow-link { font-size: var(--text-sm); color: var(--primary-color); padding: 8px 0; }
.back-link:hover { text-decoration: underline; color: var(--primary-color); }
.form-container { max-width: 600px; display: flex; flex-direction: column; gap: var(--spacing-xl); }
.form-section h3 { font-size: var(--text-md); color: var(--text-primary); font-weight: 600; margin-bottom: var(--spacing-md); border-bottom: 1px solid var(--border-color); padding-bottom: 8px; }
.form-group { display: flex; flex-direction: column; gap: 6px; margin-bottom: var(--spacing-md); }
label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.field-help { font-size: 12px; color: var(--text-muted); line-height: 1.45; max-width: 65ch; }
.input-field { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-sm); color: var(--text-primary); outline: none; background: white; transition: border-color var(--transition-fast); }
.input-field:focus { border-color: var(--primary-color); }
.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 12px 24px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; width: 100%; }
.btn-primary:disabled { opacity: 0.6; cursor: not-allowed; }
.btn-danger { background: white; color: var(--status-bad); border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm); font-size: var(--text-sm); cursor: pointer; }
.checkbox-row { flex-direction: row; gap: 24px; margin-top: 8px; }
.check-item { display: flex; align-items: center; gap: 8px; }
label.inline { text-transform: none; font-size: var(--text-sm); font-weight: 500; cursor: pointer; color: var(--text-primary); }
.loading-state, .error-state { padding: var(--spacing-lg); text-align: center; color: var(--text-muted); }
.error-state { color: var(--status-bad); }
</style>
