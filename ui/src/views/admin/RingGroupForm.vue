<template>
  <FormPage
    :title="isNew ? 'New Ring Group' : 'Edit Ring Group'"
    back-to="/admin/ring-groups"
    back-label="Back to Ring Groups"
    :loading="loading"
    :saving="saving"
    :dirty="dirty"
    :error="saveError"
    :error-count="errorCount"
    :save-label="isNew ? 'Create Ring Group' : 'Save Changes'"
    @save="save"
  >
    <FormSection title="Details">
      <FormField label="Group name" for="rg-name" name="name" required :error="errors.name">
        <input id="rg-name" v-model="form.name" class="input-field" placeholder="Sales Team">
      </FormField>
      <FormField label="Extension" for="rg-ext" name="extension" required :error="errors.extension"
        hint="Dial this number, or route calls to it, to ring the group.">
        <input id="rg-ext" v-model="form.extension" class="input-field mono" inputmode="numeric" placeholder="500">
      </FormField>
      <label class="form-check">
        <input type="checkbox" v-model="form.enabled" />
        <span class="form-check-text">
          <span class="form-check-title">Enabled</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="Ringing">
      <FormField label="Ring strategy" for="rg-strategy" :hint="strategies.find(s => s.value === form.strategy)?.hint">
        <select id="rg-strategy" v-model="form.strategy" class="input-field">
          <option v-for="s in strategies" :key="s.value" :value="s.value">{{ s.label }}</option>
        </select>
      </FormField>
      <FormField label="Ring timeout (seconds)" for="rg-timeout" name="ring_timeout" :error="errors.ring_timeout"
        hint="How long each member rings before moving on.">
        <input id="rg-timeout" type="number" v-model.number="form.ring_timeout" class="input-field" min="5" max="600" />
      </FormField>
      <FormField label="Ringback tone" for="rg-ringback" hint="What the caller hears while the group rings.">
        <select id="rg-ringback" v-model="form.ringback_tone" class="input-field">
          <option v-for="r in ringbackOptions" :key="r.value" :value="r.value">{{ r.label }}</option>
        </select>
      </FormField>
      <FormField label="Caller name prefix" for="rg-prefix" optional
        hint="Added in front of the caller's name on members' phones. Replaces the number's own prefix.">
        <input id="rg-prefix" v-model="form.caller_id_name_prefix" class="input-field" maxlength="30" placeholder="Sales - ">
      </FormField>
      <FormField label="Ring tone name" for="rg-tone" name="alert_info" optional :error="errors.alert_info"
        hint="Members' phones that have a ring set up for this name use it. Others ring as usual.">
        <input id="rg-tone" v-model="form.alert_info" class="input-field mono" maxlength="40" placeholder="sales">
      </FormField>
      <label class="form-check">
        <input type="checkbox" v-model="form.skip_busy_members" />
        <span class="form-check-text">
          <span class="form-check-title">Skip busy members</span>
          <span class="form-check-desc">Members on Do Not Disturb aren't rung.</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="Members" columns="1" description="Rung according to the strategy, in this order.">
      <div class="form-repeat">
        <div v-for="(mem, idx) in form.destinations" :key="idx" class="member-row">
          <span class="member-pos">{{ idx + 1 }}</span>
          <select v-model="mem.destination_type" class="input-field member-type" :aria-label="`Member ${idx + 1} type`">
            <option value="extension">Extension</option>
            <option value="external">External number</option>
          </select>
          <select v-if="mem.destination_type === 'extension'" v-model="mem.destination" class="input-field member-target" :aria-label="`Member ${idx + 1} extension`">
            <option value="" disabled>Select extension...</option>
            <option v-if="mem.destination && !extensions.some(e => e.extension === mem.destination)" :value="mem.destination">{{ mem.destination }}</option>
            <option v-for="e in extensions" :key="e.id" :value="e.extension">{{ e.extension }}{{ e.name ? ' - ' + e.name : '' }}</option>
          </select>
          <input v-else v-model="mem.destination" class="input-field member-target" type="tel" :placeholder="locale.example" :aria-label="`Member ${idx + 1} number`">
          <button type="button" class="row-btn" :disabled="idx === 0" title="Move up" :aria-label="`Move member ${idx + 1} up`" @click="moveMember(idx, -1)">↑</button>
          <button type="button" class="row-btn" :disabled="idx === form.destinations.length - 1" title="Move down" :aria-label="`Move member ${idx + 1} down`" @click="moveMember(idx, 1)">↓</button>
          <button type="button" class="row-btn row-btn--danger" title="Remove" :aria-label="`Remove member ${idx + 1}`" @click="removeMember(idx)">×</button>
        </div>
        <div v-if="form.destinations.length === 0" class="form-repeat-empty">No members yet. Calls to the group go straight to "On no answer".</div>
        <button type="button" class="form-add-btn" @click="addMember">+ Add member</button>
      </div>
    </FormSection>

    <FormSection title="On no answer" columns="1">
      <FormField label="Send unanswered calls to" full hint="Used when no member answers before the group times out.">
        <DestinationPicker
          v-model:type="timeoutType"
          v-model:target="form.timeout_destination"
          label="On no answer"
          :exclude="{ type: 'ring_group', value: savedExtension, id: isNew ? '' : route.params.id }"
        />
      </FormField>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ringGroupsAPI, extensionsAPI } from '../../services/api'
import DestinationPicker from '../../components/common/DestinationPicker.vue'
import FormPage from '../../components/forms/FormPage.vue'
import FormSection from '../../components/forms/FormSection.vue'
import FormField from '../../components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '../../composables/useForm'
import { ringToneError } from '../../utils/ringTone'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id || route.params.id === 'new')
const saving = ref(false)
const loading = ref(false)
const saveError = ref('')
const extensions = ref([])
// The group's own number as loaded, so it can't time out to itself.
const savedExtension = ref('')

// Values are the strategies callcontrol's ring group handler implements.
const strategies = [
   { value: 'simultaneous', label: 'Ring All', hint: 'Every member rings at once; the first to answer gets the call.' },
   { value: 'sequence', label: 'Sequential', hint: 'Members ring one at a time, in the order below.' },
   { value: 'enterprise', label: 'Enterprise', hint: 'Every member rings at once, each with its own timeout.' },
   { value: 'rollover', label: 'Rollover', hint: 'Members are tried in order, moving on when one fails or times out.' },
   { value: 'round-robin', label: 'Round Robin', hint: 'Members ring one at a time, starting with a different member each call.' },
   { value: 'random', label: 'Random', hint: 'Members ring one at a time in a random order.' },
]

// Values are FreeSWITCH ringback settings; empty is the ring of the
// tenant's country.
const ringbackOptions = ref([
   { value: '', label: "Your country's ring" },
   { value: '${us-ring}', label: 'North American ring' },
   { value: '${uk-ring}', label: 'UK ring' },
   { value: 'local_stream://default', label: 'Music on hold' },
   { value: 'silence_stream://-1', label: 'Silence' },
])
// Values older versions of this form stored.
const legacyRingback = { default: '', music: 'local_stream://default', silent: 'silence_stream://-1' }

const form = ref({
   name: '',
   extension: '',
   strategy: 'simultaneous',
   ring_timeout: 30,
   ringback_tone: '',
   caller_id_name_prefix: '',
   alert_info: '',
   skip_busy_members: true,
   enabled: true,
   timeout_destination_type: '',
   timeout_destination: '',
   destinations: []
})

const { dirty, markClean } = useUnsavedChanges(form)
const DIALABLE = /^[0-9*#+]+$/
const { errors, count: errorCount, validate } = useFormErrors(() => ({
   name: form.value.name?.trim() ? '' : 'Enter a name.',
   extension: !form.value.extension?.trim() ? 'Enter an extension number.'
      : DIALABLE.test(form.value.extension.trim()) ? '' : 'Use digits, * or # only.',
   ring_timeout: (Number(form.value.ring_timeout) >= 5 && Number(form.value.ring_timeout) <= 600) ? '' : 'Between 5 and 600 seconds.',
   alert_info: ringToneError(form.value.alert_info),
}))

// The API stores "hang up" as an empty type.
const timeoutType = computed({
   get: () => form.value.timeout_destination_type || 'hangup',
   set: (v) => { form.value.timeout_destination_type = v === 'hangup' ? '' : v },
})

onMounted(async () => {
  extensionsAPI.list().then(res => {
    extensions.value = Array.isArray(res.data) ? res.data : (res.data?.data || [])
  }).catch(() => {})
  if (!isNew.value) {
    loading.value = true
    try {
      const res = await ringGroupsAPI.get(route.params.id)
      const d = res.data
      const ringback = d.ringback_tone || ''
      savedExtension.value = d.extension || ''
      form.value = {
        name: d.name || '',
        extension: d.extension || '',
        strategy: d.strategy || 'simultaneous',
        ring_timeout: d.ring_timeout || 30,
        ringback_tone: ringback in legacyRingback ? legacyRingback[ringback] : ringback,
        caller_id_name_prefix: d.caller_id_name_prefix || '',
        alert_info: d.alert_info || '',
        skip_busy_members: d.skip_busy_members ?? true,
        enabled: d.enabled ?? true,
        timeout_destination_type: d.timeout_destination_type === 'hangup' ? '' : (d.timeout_destination_type || ''),
        timeout_destination: d.timeout_destination || '',
        destinations: (d.destinations || []).map(m => ({
          destination_type: m.destination_type === 'external' ? 'external' : 'extension',
          destination: m.destination || '',
          delay: m.delay || 0,
          timeout: m.timeout || 0,
          prompt_confirm: !!m.prompt_confirm,
        }))
      }
      if (!ringbackOptions.value.some(o => o.value === form.value.ringback_tone)) {
        ringbackOptions.value.push({ value: form.value.ringback_tone, label: form.value.ringback_tone })
      }
      markClean()
    } catch (err) {
      toast?.error(err.message, 'Failed to load ring group')
    } finally {
      loading.value = false
    }
  }
})

const addMember = () => form.value.destinations.push({ destination_type: 'extension', destination: '', delay: 0, timeout: 0, prompt_confirm: false })
const removeMember = (idx) => form.value.destinations.splice(idx, 1)
const moveMember = (idx, dir) => {
  const list = form.value.destinations
  const j = idx + dir
  if (j < 0 || j >= list.length) return
  ;[list[idx], list[j]] = [list[j], list[idx]]
}

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  try {
    const f = form.value
    const payload = {
      name: f.name,
      extension: f.extension,
      strategy: f.strategy,
      ring_timeout: Number(f.ring_timeout) || 30,
      ringback_tone: f.ringback_tone,
      caller_id_name_prefix: f.caller_id_name_prefix,
      alert_info: f.alert_info.trim(),
      skip_busy_members: f.skip_busy_members,
      enabled: f.enabled,
      timeout_destination_type: f.timeout_destination_type,
      timeout_destination: f.timeout_destination_type ? f.timeout_destination : '',
      destinations: f.destinations.filter(m => m.destination),
    }
    if (isNew.value) {
      await ringGroupsAPI.create(payload)
      toast?.success('Ring group created')
    } else {
      await ringGroupsAPI.update(route.params.id, payload)
      toast?.success('Ring group updated')
    }
    markClean()
    router.push('/admin/ring-groups')
  } catch (err) {
    saveError.value = err.message || 'Failed to save ring group' 
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.member-row { display: flex; gap: 8px; align-items: center; }
.member-pos { width: 20px; text-align: right; font-size: var(--text-xs); font-weight: 600; color: var(--text-muted); flex-shrink: 0; }
.member-type { width: 160px; flex-shrink: 0; }
.member-target { flex: 1; min-width: 0; }
.row-btn {
  width: 30px; height: 34px; flex-shrink: 0;
  border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  background: var(--bg-card); color: var(--text-secondary); cursor: pointer;
}
.row-btn:hover:not(:disabled) { border-color: var(--primary-color); color: var(--primary-color); }
.row-btn:disabled { opacity: 0.35; cursor: default; }
.row-btn--danger:hover:not(:disabled) { border-color: var(--status-bad); color: var(--status-bad); }
@media (max-width: 640px) {
  .member-row { flex-wrap: wrap; }
  .member-type { width: auto; flex: 1; }
  .member-target { flex-basis: 100%; order: 3; }
}
</style>
