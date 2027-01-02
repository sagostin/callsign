<template>
  <FormPage
    :title="number ? formatPhoneNumber(number.destination_number) : 'Edit number'"
    :subtitle="number && !number.own_trunk_id && !mayAdd ? 'Your provider manages this number. You choose where it rings; ask them to change or remove it.' : ''"
    back-to="/admin/routing" back-label="Numbers"
    :loading="loading" :saving="saving" :disabled="!number" :error="error || ''" @save="saveChanges"
  >
    <template v-if="number" #header-actions>
      <router-link class="btn-secondary" :to="{ path: '/admin/call-flows', query: { from: `number:${number.id}` } }">See its call flow</router-link>
      <button v-if="number.own_trunk_id || mayAdd" type="button" class="btn-danger-outline" @click="removeNumber">Remove number</button>
    </template>

    <template v-if="number">
      <FormSection title="Calls to this number">
        <FormField v-if="number.own_trunk_id && ownTrunks.length > 1" label="Arrives on" for="num-trunk" full>
          <select id="num-trunk" v-model="form.ownTrunkId" class="input-field">
            <option v-for="t in ownTrunks" :key="t.id" :value="t.id">{{ t.name }}</option>
          </select>
        </FormField>
        <FormField label="Send calls to" full>
          <DestinationPicker v-model:type="form.destinationType" v-model:target="form.destinationTarget" label="Routing destination" />
        </FormField>
        <FormField label="Description" for="num-desc" optional full>
          <input id="num-desc" v-model="form.description" type="text" class="input-field" placeholder="Main line">
        </FormField>
        <FormField label="Caller name prefix" for="num-cid" optional hint="Added in front of the caller's name, so whoever answers knows which number was called.">
          <input id="num-cid" v-model="form.callerIdNamePrefix" type="text" class="input-field" placeholder="Sales: ">
        </FormField>
        <FormField label="Ring tone name" for="num-tone" optional hint="Phones that have a ring set up for this name use it. A ring group's own ring tone comes first.">
          <input id="num-tone" v-model="form.alertInfo" type="text" class="input-field" maxlength="40" placeholder="sales">
        </FormField>
        <QueueWants v-if="form.destinationType !== 'fax_box'" id="num-queue" v-model:priority="form.queuePriority" v-model:skill="form.queueSkillId" :skills="skills"
          hint="In any queue the call reaches, more urgent callers are answered first." />
        <label class="check"><input v-model="form.recordEnabled" type="checkbox"> Record calls to this number</label>
        <label class="check"><input v-model="form.enabled" type="checkbox"> Enabled</label>
      </FormSection>

      <FormSection title="Caller rules" columns="1">
        <CallerRules v-model="form.callerRules" :skills="skills" />
      </FormSection>

      <FormSection v-if="form.destinationType !== 'fax_box'" title="Returning callers">
        <ReturningCallers
          id="num-return" v-model:hours="form.returnHours" v-model:ring="form.returnRingSec" :saved="number.return_hours || 0"
          label="First ring whoever called or spoke to them"
          hint="If that person isn't free or doesn't answer, the call goes on as usual. Callers with a rule above follow the rule."
        />
        <FormField v-if="form.returnHours && timeConditions.length" label="Only during" for="num-return-tc" full>
          <select id="num-return-tc" v-model="form.returnTimeConditionId" class="input-field">
            <option :value="null">Any time</option>
            <option v-for="t in timeConditions" :key="t.id" :value="t.id">{{ t.name }}</option>
          </select>
        </FormField>
      </FormSection>

      <FormSection v-if="form.destinationType !== 'fax_box' && (textingNumbers.length || form.missedText.on)" title="Missed calls">
        <MissedCallText v-model="form.missedText" :number-id="number.id" :texting="textingNumbers" :time-conditions="timeConditions" :defaults="missedDefaults" />
      </FormSection>

      <FormSection v-if="faxAvailable && form.destinationType !== 'fax_box'" title="Fax detection" columns="1">
        <FormField label="When a fax calls" for="num-fax"
          :hint="`The number answers every call and listens for fax tones for ${detectSeconds} seconds. Faxes go to the fax box; everyone else is then put through as usual, after a short silence.`">
          <select id="num-fax" v-model="form.faxDetectBoxId" class="input-field">
            <option :value="null">Don't listen for faxes</option>
            <option v-for="b in faxBoxes" :key="b.id" :value="b.id">Send it to {{ b.name }}</option>
          </select>
        </FormField>
      </FormSection>
    </template>
  </FormPage>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { can } from '../../services/access'
import { numbersAPI, faxAPI, timeConditionsAPI, messagingNumbersAPI } from '../../services/api.js'
import FormPage from '../../components/forms/FormPage.vue'
import FormSection from '../../components/forms/FormSection.vue'
import FormField from '../../components/forms/FormField.vue'
import DestinationPicker from '../../components/common/DestinationPicker.vue'
import CallerRules from '../../components/routing/CallerRules.vue'
import QueueWants from '../../components/routing/QueueWants.vue'
import ReturningCallers from '../../components/routing/ReturningCallers.vue'
import MissedCallText from '../../components/routing/MissedCallText.vue'
import { rulesFromServer, rulesToServer, rulesError } from '../../services/callerRules'
import { useDestinations } from '../../services/destinations'
import { formatPhoneNumber } from '../../utils/formatters'
import { ringToneError } from '../../utils/ringTone'
import { ringTimeError } from '../../utils/returningCallers'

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
const skills = ref([])
const faxBoxes = ref([])
const faxAvailable = ref(false)
const timeConditions = ref([])
const textingNumbers = ref([])
const missedDefaults = ref(['', ''])

const form = ref({
  destinationType: 'extension',
  destinationTarget: '',
  description: '',
  callerIdNamePrefix: '',
  alertInfo: '',
  recordEnabled: false,
  queuePriority: '',
  queueSkillId: null,
  enabled: true,
  faxDetectBoxId: null,
  callerRules: [],
  returnHours: 0,
  returnRingSec: 15,
  returnTimeConditionId: null,
  missedText: { on: false, open: '', closed: '', hoursId: null, fromId: null },
  ownTrunkId: null,
})

const errText = (err) => err.response?.data?.error || err.message || 'Unknown error'

const load = async () => {
  try {
    const { data: n, _meta } = await numbersAPI.get(route.params.id)
    number.value = n
    mayAdd.value = !!_meta?.may_add
    ownTrunks.value = _meta?.own_trunks || []
    skills.value = _meta?.queue_skills || []
    missedDefaults.value = _meta?.missed_text_defaults || ['', '']
    form.value = {
      destinationType: n.destination_type || 'extension',
      destinationTarget: String(n.destination_target || ''),
      description: n.description || '',
      callerIdNamePrefix: n.caller_id_name_prefix || '',
      alertInfo: n.alert_info || '',
      recordEnabled: !!n.record_enabled,
      queuePriority: n.queue_priority || '',
      queueSkillId: n.queue_skill_id || null,
      enabled: n.enabled !== false,
      faxDetectBoxId: n.fax_detect_box_id || null,
      callerRules: rulesFromServer(n.caller_rules),
      returnHours: n.return_hours || 0,
      returnRingSec: n.return_ring_sec || 15,
      returnTimeConditionId: n.return_time_condition_id || null,
      missedText: {
        on: !!n.missed_text_on, open: n.missed_text_open || '', closed: n.missed_text_closed || '',
        hoursId: n.missed_text_hours_id || null, fromId: n.missed_text_from_id || null,
      },
      ownTrunkId: n.own_trunk_id,
    }
  } catch (err) {
    error.value = `Couldn't load the number: ${errText(err)}`
  } finally {
    loading.value = false
  }
  try {
    const { data } = await timeConditionsAPI.list()
    timeConditions.value = (data?.data || data || []).filter(t => t.enabled !== false || t.id === form.value.returnTimeConditionId || t.id === form.value.missedText.hoursId)
  } catch {
    timeConditions.value = []
  }
  try {
    const { data } = await messagingNumbersAPI.list()
    textingNumbers.value = data || []
  } catch { /* texting is off */ }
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

const missedTextError = () => {
  const { on, fromId } = form.value.missedText
  return on && !fromId && !textingNumbers.value.some((n) => n.id === number.value.id) ? 'Choose a number to send the missed-call text from' : ''
}

const saveChanges = async () => {
  if (!form.value.destinationTarget && findType(form.value.destinationType)?.target !== 'none') {
    toast?.error('Choose where calls go')
    return
  }
  const problem = ringToneError(form.value.alertInfo) || ringTimeError(form.value.returnHours, form.value.returnRingSec) || rulesError(form.value.callerRules, (t) => findType(t)?.target !== 'none') || missedTextError()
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
      queue_priority: f.queuePriority,
      queue_skill_id: f.queueSkillId,
      enabled: f.enabled,
      fax_detect_box_id: f.destinationType === 'fax_box' ? null : f.faxDetectBoxId,
      caller_rules: rulesToServer(f.callerRules),
      return_hours: f.returnHours,
      return_ring_sec: f.returnHours ? f.returnRingSec : 0,
      return_time_condition_id: f.returnHours ? f.returnTimeConditionId : null,
      missed_text_on: f.missedText.on,
      missed_text_open: f.missedText.open,
      missed_text_closed: f.missedText.closed,
      missed_text_hours_id: f.missedText.hoursId,
      missed_text_from_id: f.missedText.fromId,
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
.check { display: flex; align-items: center; gap: 8px; color: var(--text-primary); font-size: var(--text-sm); cursor: pointer; }
</style>
