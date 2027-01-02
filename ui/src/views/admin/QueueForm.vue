<template>
  <FormPage
    :title="isNew ? 'New Queue' : 'Edit Queue'"
    back-to="/admin/queues"
    back-label="Queues"
    :loading="loading"
    :saving="saving"
    :dirty="dirty"
    :error="saveError"
    :error-count="errorCount"
    :save-label="isNew ? 'Create Queue' : 'Save Changes'"
    @save="saveQueue"
  >
    <FormSection title="Details">
      <FormField label="Queue name" for="q-name" name="name" required :error="errors.name">
        <input id="q-name" type="text" v-model="form.name" class="input-field" placeholder="Sales Main">
      </FormField>
      <FormField label="Extension" for="q-ext" name="extension" required :error="errors.extension"
        hint="Dial this number, or route calls to it, to join the queue.">
        <input id="q-ext" type="text" v-model="form.extension" class="input-field mono" inputmode="numeric" placeholder="8000">
      </FormField>
      <FormField label="Strategy" for="q-strategy" full :hint="strategies.find(s => s.value === form.strategy)?.hint">
        <select id="q-strategy" v-model="form.strategy" class="input-field">
          <option v-for="s in strategies" :key="s.value" :value="s.value">{{ s.label }}</option>
        </select>
      </FormField>
      <label class="form-check">
        <input type="checkbox" v-model="form.enabled" />
        <span class="form-check-text"><span class="form-check-title">Enabled</span></span>
      </label>
    </FormSection>

    <FormSection title="Agents" columns="1" description="Agents in tier 1 are offered calls first. Order within a tier is the list order.">
      <FormField label="Add agent" for="q-add-agent" full>
        <div class="add-row">
          <select id="q-add-agent" v-model="selectedAgent" class="input-field">
            <option value="" disabled>Select extension...</option>
            <option v-for="ext in unassignedExtensions" :key="ext.id" :value="ext.id">
              {{ extLabel(ext) }}
            </option>
          </select>
          <button type="button" class="btn btn-secondary" :disabled="!selectedAgent" @click="addAgent">Add</button>
        </div>
      </FormField>

      <div class="agent-list" v-if="form.agents.length > 0 || otherAgents.length > 0">
        <div class="list-header">
          <span class="col-agent">Agent</span>
          <span class="col-tier">Tier</span>
          <span class="col-actions">Order</span>
        </div>
        <div v-for="(agent, index) in form.agents" :key="agent.extension_id" class="agent-row">
          <span class="agent-name">{{ agentLabel(agent) }}</span>
          <select v-model.number="agent.tier_level" class="input-field tier-select" :aria-label="`Tier for ${agentLabel(agent)}`" title="Tier level (1 rings first)">
            <option v-for="n in 5" :key="n" :value="n">{{ n }}</option>
          </select>
          <div class="row-actions">
            <button type="button" class="row-btn" @click="moveAgent(index, -1)" :disabled="index === 0" aria-label="Move up">↑</button>
            <button type="button" class="row-btn" @click="moveAgent(index, 1)" :disabled="index === form.agents.length - 1" aria-label="Move down">↓</button>
            <button type="button" class="row-btn row-btn--danger" @click="removeAgent(index)" aria-label="Remove agent">×</button>
          </div>
        </div>
        <div v-for="agent in otherAgents" :key="'a' + agent.id" class="agent-row">
          <span class="agent-name">{{ agent.agent_name }} <span class="ff-hint">(not linked to an extension)</span></span>
          <span class="col-tier">{{ agent.tier_level }}</span>
          <div class="row-actions">
            <button type="button" class="row-btn row-btn--danger" @click="removeOtherAgent(agent)" aria-label="Remove agent">×</button>
          </div>
        </div>
      </div>
      <div v-else class="form-repeat-empty">No agents yet. Callers wait until "Max wait with no agents", then go to the failover destination.</div>
    </FormSection>

    <FormSection title="Between calls" description="How long agents get before their next call. An agent in several queues gets the longest of each time, and the lowest missed call limit.">
      <FormField label="Wrap-up after a call (seconds)" for="q-wrap" name="wrap_up_time" :error="errors.wrap_up_time" hint="0 lets them be rung again at once.">
        <input id="q-wrap" type="number" v-model.number="form.wrap_up_time" class="input-field" min="0" max="3600">
      </FormField>
      <FormField label="After not answering (seconds)" for="q-noanswer" name="no_answer_delay_time" :error="errors.no_answer_delay_time">
        <input id="q-noanswer" type="number" v-model.number="form.no_answer_delay_time" class="input-field" min="0" max="3600">
      </FormField>
      <FormField label="After declining (seconds)" for="q-reject" name="reject_delay_time" :error="errors.reject_delay_time">
        <input id="q-reject" type="number" v-model.number="form.reject_delay_time" class="input-field" min="0" max="3600">
      </FormField>
      <FormField label="When their phone is busy (seconds)" for="q-busy" name="busy_delay_time" :error="errors.busy_delay_time">
        <input id="q-busy" type="number" v-model.number="form.busy_delay_time" class="input-field" min="0" max="3600">
      </FormField>
      <FormField label="Missed calls before going on break" for="q-missed" name="max_no_answer" :error="errors.max_no_answer"
        hint="In a row. You can resume them on the wallboard. 0 never puts them on break.">
        <input id="q-missed" type="number" v-model.number="form.max_no_answer" class="input-field" min="0" max="100">
      </FormField>
    </FormSection>

    <FormSection title="Waiting">
      <FormField label="Max wait time (seconds)" for="q-maxwait" name="max_wait_time" :error="errors.max_wait_time" hint="0 waits indefinitely.">
        <input id="q-maxwait" type="number" v-model.number="form.max_wait_time" class="input-field" min="0" placeholder="0">
      </FormField>
      <FormField label="Max wait with no agents (seconds)" for="q-maxwait-na" name="max_wait_time_no_agent" :error="errors.max_wait_time_no_agent" hint="How long to hold callers when no agent is logged in. 0 waits indefinitely.">
        <input id="q-maxwait-na" type="number" v-model.number="form.max_wait_time_no_agent" class="input-field" min="0" placeholder="0">
      </FormField>
      <FormField label="Music on hold" for="q-moh">
        <select id="q-moh" v-model="form.moh_sound" class="input-field">
          <option value="">Default ({{ mohDefault }})</option>
          <option v-for="m in mohOptions" :key="m.value" :value="m.value">{{ m.label }}</option>
          <option v-if="form.moh_sound && !mohOptions.some(m => m.value === form.moh_sound)" :value="form.moh_sound">{{ form.moh_sound }}</option>
        </select>
      </FormField>
      <FormField v-if="skills.length" label="Wait for an agent with the skill (seconds)" for="q-skill" name="skill_wait" full :error="errors.skill_wait"
        hint="For callers who need a skill. After that, the queue's other agents are rung too. 0 never rings anyone without it.">
        <input id="q-skill" v-model.number="form.skill_wait" type="number" class="input-field" min="0" max="3600">
      </FormField>
    </FormSection>

    <FormSection title="Returning callers">
      <ReturningCallers
        id="q-return" v-model:hours="form.return_hours" v-model:ring="form.return_ring_sec" :saved="savedReturn" :error="errors.return_ring_sec"
        label="First ring the agent who called or spoke to them"
        hint="Only for outside callers, and only when that agent is ready for a call. If they don't answer, the caller waits for anyone and keeps their place."
      />
    </FormSection>

    <FormSection title="Target and alerts" description="Alerts show in the bell and go to your admins by email, with one more email when it's back to normal.">
      <FormField label="Answer within (seconds)" for="q-within" name="answer_within" full :error="errors.answer_within" hint="The wallboard shows the share of today's calls that were.">
        <input id="q-within" type="number" v-model.number="form.answer_within" class="input-field" min="1" max="3600">
      </FormField>
      <FormField label="Alert below (% answered in time)" for="q-share" name="alert_share" optional :error="errors.alert_share" hint="Counts today's calls, from the fifth on. Told at most once a day.">
        <input id="q-share" type="number" v-model.number="form.alert_share" class="input-field" min="0" max="100" placeholder="No alert">
      </FormField>
      <FormField label="Alert when a caller waits (seconds)" for="q-alertwait" name="alert_wait" optional :error="errors.alert_wait">
        <input id="q-alertwait" type="number" v-model.number="form.alert_wait" class="input-field" min="0" max="86400" placeholder="No alert">
      </FormField>
      <FormField v-if="form.alert_share || form.alert_wait" label="Also email" for="q-alertmail" name="alert_emails" optional full :error="errors.alert_emails" hint="People who aren't admins, such as the team's supervisor. Separate addresses with commas.">
        <input id="q-alertmail" type="text" v-model="form.alert_emails" class="input-field" placeholder="name@company.com">
      </FormField>
    </FormSection>

    <FormSection title="Announcements">
      <FormField label="Message when a caller joins" full hint="Played once, before the hold music. A phrase can say the caller's place in line and the estimated wait (make one under Audio → Phrases). Then turn off the announcements below, or callers hear them twice.">
        <AudioPicker v-model="form.join_sound" label="Message when a caller joins" />
      </FormField>
      <label class="form-check">
        <input type="checkbox" v-model="form.announce_position" />
        <span class="form-check-text"><span class="form-check-title">Announce caller's position in queue</span></span>
      </label>
      <label class="form-check">
        <input type="checkbox" v-model="form.announce_wait_time" />
        <span class="form-check-text"><span class="form-check-title">Announce estimated wait time</span></span>
      </label>
      <FormField v-if="form.announce_position" label="Repeat position every (seconds)" for="q-annfreq" name="announce_frequency" :error="errors.announce_frequency">
        <input id="q-annfreq" type="number" v-model.number="form.announce_frequency" class="input-field" min="0" max="600" />
      </FormField>
    </FormSection>

    <FormSection title="Callbacks" description="Callers can hang up and be called back when an agent is free.">
      <label class="form-check">
        <input type="checkbox" v-model="form.callback_enabled" />
        <span class="form-check-text">
          <span class="form-check-title">Offer callers a callback</span>
          <span class="form-check-desc">They press 1 to accept. Turning this off stops new offers; callers who already accepted are still called.</span>
        </span>
      </label>
      <template v-if="form.callback_enabled">
        <FormField label="Offer when this many callers are waiting" for="q-cb-threshold" name="callback_threshold" :error="errors.callback_threshold"
          hint="0 offers it to every caller.">
          <input id="q-cb-threshold" type="number" v-model.number="form.callback_threshold" class="input-field" min="0" max="100">
        </FormField>
        <FormField label="Calls come from" for="q-cb-cid" hint="Outside callers see this number.">
          <select id="q-cb-cid" v-model="form.callback_caller_id" class="input-field">
            <option value="">The number they called</option>
            <option v-for="n in callerIDs" :key="n" :value="n">{{ n }}</option>
          </select>
        </FormField>
        <FormField label="Number of tries" for="q-cb-tries" name="callback_max_attempts" :error="errors.callback_max_attempts"
          hint="When they're busy or don't answer.">
          <input id="q-cb-tries" type="number" v-model.number="form.callback_max_attempts" class="input-field" min="1" max="10">
        </FormField>
        <FormField label="Wait between tries (minutes)" for="q-cb-delay" name="callback_retry_minutes" :error="errors.callback_retry_minutes">
          <input id="q-cb-delay" type="number" v-model.number="form.callback_retry_minutes" class="input-field" min="1" max="1440">
        </FormField>
        <FormField label="Give up after (hours)" for="q-cb-expire" name="callback_expire_hours" :error="errors.callback_expire_hours"
          hint="If no agent is free in that time, they aren't called.">
          <input id="q-cb-expire" type="number" v-model.number="form.callback_expire_hours" class="input-field" min="1" max="72">
        </FormField>
        <label class="form-check">
          <input type="checkbox" v-model="form.callback_international" />
          <span class="form-check-text">
            <span class="form-check-title">Call back numbers in other countries</span>
            <span class="form-check-desc">Caller ID can be faked, so this can run up call charges. When off, those callers aren't offered a callback.</span>
          </span>
        </label>
      </template>
    </FormSection>

    <FormSection title="Survey" columns="1">
      <QueueSurvey v-model="form.survey" :error="errors.survey_days" />
    </FormSection>

    <FormSection title="Escalation & failover">
      <label class="form-check">
        <input type="checkbox" v-model="form.tier_rules_apply" />
        <span class="form-check-text">
          <span class="form-check-title">Escalate through agent tiers</span>
          <span class="form-check-desc">Offer the call to the next tier when nobody in the current tier answers in time.</span>
        </span>
      </label>
      <FormField v-if="form.tier_rules_apply" label="Wait per tier level (seconds)" for="q-tierwait" name="tier_rule_wait_sec" :error="errors.tier_rule_wait_sec"
        hint="Lower tiers join once the caller has waited this many seconds per tier level.">
        <input id="q-tierwait" type="number" class="input-field" v-model.number="form.tier_rule_wait_sec" min="0" placeholder="30">
      </FormField>
      <FormField label="Failover destination" full hint="Where calls go when the max wait time is reached or no agents are available.">
        <DestinationPicker
          v-model:type="form.exit_action"
          v-model:target="form.exit_destination"
          label="Failover destination"
          :exclude="{ type: 'queue', value: savedExtension, id: isNew ? '' : route.params.id }"
        />
      </FormField>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { defaultDestType } from '@/services/modules'
import { ref, computed, onMounted, inject } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { queuesAPI, extensionsAPI, numbersAPI, tenantMediaAPI } from '../../services/api'
import DestinationPicker from '../../components/common/DestinationPicker.vue'
import AudioPicker from '../../components/flow/AudioPicker.vue'
import { usePlayableAudio } from '../../composables/usePlayableAudio'
import FormPage from '../../components/forms/FormPage.vue'
import FormSection from '../../components/forms/FormSection.vue'
import FormField from '../../components/forms/FormField.vue'
import QueueSurvey from '../../components/routing/QueueSurvey.vue'
import { surveyFromServer, surveyToServer, surveyError } from '../../services/queueSurvey'
import ReturningCallers from '../../components/routing/ReturningCallers.vue'
import { useUnsavedChanges, useFormErrors, useRefusals } from '../../composables/useForm'

const toast = inject('toast')
const router = useRouter()
const route = useRoute()
const isNew = computed(() => route.params.id === 'new' || !route.params.id)
const saving = ref(false)
const loading = ref(false)
const saveError = ref('')

// mod_callcenter strategies.
const strategies = [
  { value: 'ring-all', label: 'Ring All', hint: 'Ring every available agent at once.' },
  { value: 'longest-idle-agent', label: 'Longest Idle Agent', hint: 'Ring the agent who has been idle longest.' },
  { value: 'round-robin', label: 'Round Robin', hint: 'Ring agents in turn, continuing after the last one that answered.' },
  { value: 'top-down', label: 'Top Down', hint: 'Always start from the first agent in the list.' },
  { value: 'agent-with-least-talk-time', label: 'Least Talk Time', hint: 'Ring the agent with the least talk time.' },
  { value: 'agent-with-fewest-calls', label: 'Fewest Calls', hint: 'Ring the agent who has taken the fewest calls.' },
  { value: 'sequentially-by-agent-order', label: 'Sequential by Agent Order', hint: 'Ring agents one at a time in tier and list order.' },
  { value: 'ring-progressively', label: 'Ring Progressively', hint: 'Ring agents in order, adding one more at each step while the previous keep ringing.' },
  { value: 'random', label: 'Random', hint: 'Ring agents in random order.' },
]
// Values older versions of this form stored.
const legacyStrategy = { simultaneous: 'ring-all', 'longest-idle': 'longest-idle-agent' }

const form = ref({
  name: '',
  extension: '',
  strategy: 'longest-idle-agent',
  enabled: true,
  agents: [], // { extension_id, tier_level }
  wrap_up_time: 10,
  no_answer_delay_time: 60,
  reject_delay_time: 60,
  busy_delay_time: 60,
  max_no_answer: 3,
  max_wait_time: 0,
  max_wait_time_no_agent: 90,
  skill_wait: 60,
  survey: surveyFromServer(),
  return_hours: 0,
  return_ring_sec: 15,
  answer_within: 20,
  alert_share: '', // empty is no alert
  alert_wait: '',
  alert_emails: '',
  moh_sound: '',
  join_sound: '',
  announce_position: true,
  announce_wait_time: false,
  announce_frequency: 30,
  callback_enabled: false,
  callback_threshold: 5,
  callback_caller_id: '',
  callback_international: false,
  callback_max_attempts: 3,
  callback_retry_minutes: 5,
  callback_expire_hours: 8,
  tier_rules_apply: false,
  tier_rule_wait_sec: 30,
  exit_action: defaultDestType('voicemail', 'hangup'),
  exit_destination: '',
})

// Agents added through the agent API with a custom contact, not tied to an
// extension; the queue API leaves them alone.
const otherAgents = ref([])

const selectedAgent = ref('')
const availableAgents = ref([])
// The queue's own number as loaded, so it can't fail over to itself.
const savedExtension = ref('')
const savedReturn = ref(0)

const unassignedExtensions = computed(() =>
  availableAgents.value.filter(e => !form.value.agents.some(a => a.extension_id === e.id))
)

const { dirty, markClean } = useUnsavedChanges(form)
const DIALABLE = /^[0-9*#+]+$/
const nonNegative = (v) => (v === '' || v === null || v === undefined || Number(v) >= 0 ? '' : 'Must be 0 or more.')
const range = (v, min, max) => (v !== '' && v != null && Number.isInteger(Number(v)) && v >= min && v <= max
  ? '' : `Must be a whole number from ${min} to ${max}.`)
// Callback numbers are only checked while their fields are showing.
const callbackRange = (v, min, max) => (form.value.callback_enabled ? range(v, min, max) : '')
const { refuse, refusal } = useRefusals(form)
const { errors, count: errorCount, validate } = useFormErrors(() => ({
  name: form.value.name?.trim() ? '' : 'Enter a name.',
  extension: !form.value.extension?.trim() ? 'Enter an extension number.'
    : DIALABLE.test(form.value.extension.trim()) ? '' : 'Use digits, * or # only.',
  wrap_up_time: range(form.value.wrap_up_time, 0, 3600),
  no_answer_delay_time: range(form.value.no_answer_delay_time, 0, 3600),
  reject_delay_time: range(form.value.reject_delay_time, 0, 3600),
  busy_delay_time: range(form.value.busy_delay_time, 0, 3600),
  max_no_answer: range(form.value.max_no_answer, 0, 100),
  max_wait_time: nonNegative(form.value.max_wait_time),
  max_wait_time_no_agent: nonNegative(form.value.max_wait_time_no_agent),
  skill_wait: range(form.value.skill_wait, 0, 3600),
  survey_days: form.value.survey.on ? range(form.value.survey.days, 1, 365) : '',
  return_ring_sec: form.value.return_hours ? range(form.value.return_ring_sec, 5, 60) : '',
  answer_within: range(form.value.answer_within, 1, 3600),
  alert_share: range(form.value.alert_share || 0, 0, 100),
  alert_wait: range(form.value.alert_wait || 0, 0, 86400),
  alert_emails: refusal('alert_emails'),
  announce_frequency: nonNegative(form.value.announce_frequency),
  callback_threshold: callbackRange(form.value.callback_threshold, 0, 100),
  callback_max_attempts: callbackRange(form.value.callback_max_attempts, 1, 10),
  callback_retry_minutes: callbackRange(form.value.callback_retry_minutes, 1, 1440),
  callback_expire_hours: callbackRange(form.value.callback_expire_hours, 1, 72),
  tier_rule_wait_sec: nonNegative(form.value.tier_rule_wait_sec),
}))

const extLabel = (ext) => {
  const name = ext.effective_caller_id_name || [ext.first_name, ext.last_name].filter(Boolean).join(' ')
  return name ? `${ext.extension} - ${name}` : ext.extension
}

const agentLabel = (agent) => {
  const ext = availableAgents.value.find(e => e.id === agent.extension_id)
  if (ext) return extLabel(ext)
  return agent.agent_name || `Extension #${agent.extension_id}`
}

const addAgent = () => {
  if (selectedAgent.value && !form.value.agents.some(a => a.extension_id === selectedAgent.value)) {
    form.value.agents.push({ extension_id: selectedAgent.value, tier_level: 1 })
  }
  selectedAgent.value = ''
}

const moveAgent = (index, direction) => {
  const list = form.value.agents
  const newIndex = index + direction
  if (newIndex >= 0 && newIndex < list.length) {
    ;[list[index], list[newIndex]] = [list[newIndex], list[index]]
  }
}

const removeAgent = (index) => {
  form.value.agents.splice(index, 1)
}

const removeOtherAgent = async (agent) => {
  try {
    await queuesAPI.removeAgent(route.params.id, agent.id)
    otherAgents.value = otherAgents.value.filter(a => a.id !== agent.id)
  } catch (err) {
    toast?.error(err.message, 'Failed to remove agent')
  }
}

const loadAgents = async () => {
  try {
    const response = await extensionsAPI.list()
    availableAgents.value = Array.isArray(response.data) ? response.data : (response.data?.data || [])
  } catch (err) {
    console.error('Failed to load agents:', err)
  }
}

const saveQueue = async () => {
  saveError.value = ''
  if (!validate()) return
  saveError.value = surveyError(form.value.survey)
  if (saveError.value) return
  saving.value = true
  try {
    const f = form.value
    const payload = {
      name: f.name,
      extension: f.extension,
      strategy: f.strategy,
      enabled: f.enabled,
      // Order within the list is the tier position.
      agents: f.agents.map((a, i) => ({ extension_id: a.extension_id, tier_level: a.tier_level || 1, tier_position: i + 1 })),
      wrap_up_time: Number(f.wrap_up_time),
      no_answer_delay_time: Number(f.no_answer_delay_time),
      reject_delay_time: Number(f.reject_delay_time),
      busy_delay_time: Number(f.busy_delay_time),
      max_no_answer: Number(f.max_no_answer),
      max_wait_time: Number(f.max_wait_time) || 0,
      max_wait_time_no_agent: Number(f.max_wait_time_no_agent) || 0,
      skill_wait: Number(f.skill_wait),
      ...surveyToServer(f.survey),
      return_hours: f.return_hours,
      return_ring_sec: f.return_hours ? Number(f.return_ring_sec) : 15,
      answer_within: Number(f.answer_within),
      alert_share: Number(f.alert_share) || 0,
      alert_wait: Number(f.alert_wait) || 0,
      alert_emails: f.alert_emails,
      moh_sound: f.moh_sound,
      tier_rules_apply: f.tier_rules_apply,
      tier_rule_wait_sec: Number(f.tier_rule_wait_sec) || 0,
      exit_action: f.exit_action,
      exit_destination: f.exit_action === 'hangup' ? '' : f.exit_destination,
      join_sound: f.join_sound,
      announce_position: f.announce_position,
      announce_wait_time: f.announce_wait_time,
      announce_frequency: Number(f.announce_frequency) || 0,
      callback_enabled: f.callback_enabled,
    }
    if (f.callback_enabled) {
      Object.assign(payload, {
        callback_threshold: Number(f.callback_threshold),
        callback_caller_id: f.callback_caller_id,
        callback_international: f.callback_international,
        callback_max_attempts: Number(f.callback_max_attempts),
        callback_retry_delay: Number(f.callback_retry_minutes) * 60,
        callback_expire_hours: Number(f.callback_expire_hours),
      })
    }
    if (isNew.value) {
      await queuesAPI.create(payload)
      toast?.success(`Queue "${f.name}" created`)
    } else {
      await queuesAPI.update(route.params.id, payload)
      toast?.success(`Queue "${f.name}" updated`)
    }
    markClean()
    router.push('/admin/queues')
  } catch (err) {
    if (/email address/.test(err.message)) {
      refuse('alert_emails', err.message)
      validate()
    } else {
      saveError.value = err.message || 'Failed to save queue'
    }
  } finally {
    saving.value = false
  }
}

// Music on hold: the silence stream and the tenant's hold-music recordings.
const mohOptions = ref([{ value: 'silence_stream://-1', label: 'Silence' }])
const mohDefault = ref('server music')
const loadMOH = async () => {
  try {
    const res = await tenantMediaAPI.holdMusicChoices()
    mohOptions.value = res.data || mohOptions.value
    if (res._meta?.default_label) mohDefault.value = res._meta.default_label.toLowerCase()
  } catch { /* the default stays available */ }
}

const skills = ref([])
const loadSkills = async () => {
  try {
    skills.value = (await queuesAPI.skills()).data || []
  } catch { /* the wait keeps what it was */ }
}

// The tenant's numbers, for the caller ID of callbacks.
const numbers = ref([])
const callerIDs = computed(() => {
  const saved = form.value.callback_caller_id
  return saved && !numbers.value.includes(saved) ? [saved, ...numbers.value] : numbers.value
})
const loadNumbers = async () => {
  try {
    const res = await numbersAPI.list()
    numbers.value = (res.data || []).filter((n) => n.enabled !== false).map((n) => n.destination_number).filter(Boolean)
  } catch { /* "The number they called" stays available */ }
}

const { loadAudio } = usePlayableAudio()

onMounted(async () => {
  loadAgents()
  loadNumbers()
  loadMOH()
  loadSkills()
  loadAudio()
  if (!isNew.value && route.params.id) {
    loading.value = true
    try {
      const res = await queuesAPI.get(route.params.id)
      const d = res.data
      const agents = d.agents || []
      savedExtension.value = d.extension || ''
      savedReturn.value = d.return_hours || 0
      form.value = {
        name: d.name || '',
        extension: d.extension || '',
        strategy: legacyStrategy[d.strategy] || d.strategy || 'longest-idle-agent',
        enabled: d.enabled ?? true,
        agents: agents.filter(a => a.extension_id).map(a => ({
          extension_id: a.extension_id,
          tier_level: a.tier_level || 1,
          agent_name: a.agent_name,
        })),
        wrap_up_time: d.wrap_up_time ?? 10,
        no_answer_delay_time: d.no_answer_delay_time ?? 60,
        reject_delay_time: d.reject_delay_time ?? 60,
        busy_delay_time: d.busy_delay_time ?? 60,
        max_no_answer: d.max_no_answer ?? 3,
        max_wait_time: d.max_wait_time ?? 0,
        max_wait_time_no_agent: d.max_wait_time_no_agent ?? 90,
        skill_wait: d.skill_wait ?? 60,
        survey: surveyFromServer(d),
        return_hours: d.return_hours || 0,
        return_ring_sec: d.return_ring_sec || 15,
        answer_within: d.answer_within || 20,
        alert_share: d.alert_share || '',
        alert_wait: d.alert_wait || '',
        alert_emails: d.alert_emails || '',
        moh_sound: d.moh_sound === 'default' ? '' : (d.moh_sound || ''),
        join_sound: d.join_sound || '',
        announce_position: d.announce_position ?? true,
        announce_wait_time: d.announce_wait_time ?? false,
        announce_frequency: d.announce_frequency ?? 30,
        callback_enabled: d.callback_enabled ?? false,
        callback_threshold: d.callback_threshold ?? 5,
        callback_caller_id: d.callback_caller_id || '',
        callback_international: d.callback_international ?? false,
        callback_max_attempts: d.callback_max_attempts || 3,
        callback_retry_minutes: Math.max(1, Math.round((d.callback_retry_delay || 300) / 60)),
        callback_expire_hours: d.callback_expire_hours || 8,
        tier_rules_apply: d.tier_rules_apply ?? false,
        tier_rule_wait_sec: d.tier_rule_wait_sec ?? 30,
        exit_action: d.exit_action || 'hangup',
        exit_destination: d.exit_destination || '',
      }
      otherAgents.value = agents.filter(a => !a.extension_id)
      markClean()
    } catch (err) {
      toast?.error(err.message, 'Failed to load queue')
    } finally {
      loading.value = false
    }
  }
})
</script>

<style scoped>
.add-row { display: flex; gap: 8px; }
.add-row .input-field { flex: 1; min-width: 0; }

.agent-list { border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow: hidden; }
.list-header {
  display: flex; align-items: center;
  background: var(--bg-hover); padding: 8px 12px; border-bottom: 1px solid var(--border-color);
  font-size: 12px; font-weight: 500; color: var(--text-muted);
}
.col-agent { flex: 1; }
.col-tier { width: 64px; text-align: center; margin: 0 8px; }
.col-actions { width: 100px; text-align: right; }
.agent-row {
  display: flex; align-items: center; padding: 8px 12px;
  border-bottom: 1px solid var(--border-color); background: var(--bg-card); font-size: var(--text-sm);
}
.agent-row:last-child { border-bottom: none; }
.agent-name { flex: 1; min-width: 0; }
.cs-form .tier-select { width: 64px; padding: 4px 6px; margin: 0 8px; }
.row-actions { width: 100px; display: flex; gap: 4px; justify-content: flex-end; }
.row-btn {
  width: 28px; height: 28px; flex-shrink: 0;
  border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  background: var(--bg-card); color: var(--text-secondary); cursor: pointer;
}
.row-btn:hover:not(:disabled) { border-color: var(--primary-color); color: var(--primary-color); }
.row-btn:disabled { opacity: 0.35; cursor: default; }
.row-btn--danger:hover:not(:disabled) { border-color: var(--status-bad); color: var(--status-bad); }
</style>
