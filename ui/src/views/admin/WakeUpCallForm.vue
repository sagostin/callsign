<template>
  <FormPage
    :title="isNew ? 'Schedule a call' : 'Edit scheduled call'"
    :subtitle="form.status === 'ringing' ? 'This call is ringing now. Changes apply from its next try.' : ''"
    back-to="/admin/wake-up-calls" back-label="Scheduled calls"
    :saving="isSaving" :save-label="isNew ? 'Schedule call' : 'Save Changes'" @save="save"
  >
    <FormSection title="Call">
      <FormField label="Extension" for="wc-ext" required>
        <input id="wc-ext" v-model="form.extension" type="text" class="input-field" placeholder="101" inputmode="numeric">
      </FormField>
      <FormField label="Kind" for="wc-purpose">
        <select id="wc-purpose" v-model="form.purpose" class="input-field">
          <option value="wakeup">Wake-up call</option>
          <option value="reminder">Reminder</option>
          <option value="check_in">Check-in call</option>
        </select>
      </FormField>
      <FormField label="Time" for="wc-time">
        <input id="wc-time" v-model="form.time" type="time" class="input-field">
      </FormField>
      <FormField label="Date" for="wc-date" optional hint="Leave empty for the next time it comes round.">
        <input id="wc-date" v-model="form.date" type="date" class="input-field">
      </FormField>
      <FormField label="Repeats" for="wc-rec">
        <select id="wc-rec" v-model="form.recurrence" class="input-field">
          <option value="once">Once</option>
          <option value="daily">Every day</option>
          <option value="weekdays">Weekdays (Mon–Fri)</option>
        </select>
      </FormField>
      <FormField v-if="!isNew" label="Status" for="wc-status" :hint="lastResult ? `Last result: ${lastResult}` : ''">
        <select id="wc-status" v-model="form.status" class="input-field" :disabled="form.status === 'ringing'">
          <option value="pending">Scheduled</option>
          <option v-if="form.status === 'ringing'" value="ringing">Ringing</option>
          <option value="cancelled">Cancelled</option>
          <option v-if="['completed', 'failed'].includes(form.status)" :value="form.status">{{ form.status === 'completed' ? 'Done' : 'Failed' }}</option>
        </select>
      </FormField>
      <FormField label="Message" full>
        <AudioPicker v-model="form.prompt" :empty-label="defaultMessage" label="Message" />
      </FormField>
      <FormField label="Reference" for="wc-ref" optional full hint="Sent with this call's webhook events.">
        <input id="wc-ref" v-model="form.external_ref" type="text" class="input-field" maxlength="100" placeholder="A booking number">
      </FormField>
    </FormSection>

    <FormSection title="When it's answered" :description="form.confirm ? 'Not pressing 1 counts as unanswered.' : 'The message plays, and the call counts as answered.'" columns="1">
      <label class="check">
        <input v-model="form.confirm" type="checkbox">
        <span>Ask to press 1 to confirm<span v-if="form.snooze_min > 0">, or 2 to snooze</span></span>
      </label>
      <FormField v-if="form.confirm" label="Snooze for (minutes)" for="wc-snooze" :hint="`0 turns snoozing off. Up to ${MAX_SNOOZES} snoozes.`">
        <input id="wc-snooze" v-model.number="form.snooze_min" type="number" min="0" max="60" class="input-field short">
      </FormField>
    </FormSection>

    <FormSection title="When nobody answers">
      <FormField label="Try again" for="wc-retries">
        <select id="wc-retries" v-model.number="form.retries" class="input-field">
          <option :value="0">No</option>
          <option v-for="n in 5" :key="n" :value="n">{{ n === 1 ? 'Once more' : `${n} more times` }}</option>
        </select>
      </FormField>
      <FormField v-if="form.retries > 0" label="Minutes between tries" for="wc-retry-min">
        <input id="wc-retry-min" v-model.number="form.retry_min" type="number" min="1" max="60" class="input-field">
      </FormField>
      <label class="check full">
        <input v-model="form.respect_dnd" type="checkbox">
        <span>Don't ring while the extension is on do not disturb</span>
      </label>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { wakeupCallsAPI, tenantSettingsAPI } from '../../services/api'
import FormPage from '../../components/forms/FormPage.vue'
import FormSection from '../../components/forms/FormSection.vue'
import FormField from '../../components/forms/FormField.vue'
import AudioPicker from '../../components/flow/AudioPicker.vue'
import { usePlayableAudio } from '../../composables/usePlayableAudio'

const MAX_SNOOZES = 3
const route = useRoute()
const router = useRouter()
const toast = inject('toast')
const isNew = computed(() => !route.params.id)

const form = ref({
  extension: '', purpose: 'wakeup', time: '07:00', date: '', recurrence: 'once', status: 'pending',
  prompt: '', confirm: true, snooze_min: 9, retries: 2, retry_min: 5, respect_dnd: false, external_ref: '',
})
const lastResult = ref('')
const isSaving = ref(false)

const defaultMessage = computed(() => ({
  wakeup: '"This is your wake-up call"',
  reminder: '"This is your reminder call"',
  check_in: '"This is your check-in call"',
})[form.value.purpose])

const { loadAudio } = usePlayableAudio()

onMounted(async () => {
  loadAudio()
  if (isNew.value) {
    try {
      // The tenant's defaults for new calls; the built-in ones stay if this fails.
      const res = await tenantSettingsAPI.listSettingValues()
      for (const s of res.data || []) {
        if (s.module === 'scheduled_calls' && s.key in form.value) form.value[s.key] = s.value
      }
    } catch { /* keep the built-in ones */ }
    return
  }
  try {
    const res = await wakeupCallsAPI.get(route.params.id)
    const c = res.data || {}
    form.value = {
      extension: c.extension || '', purpose: c.purpose || 'wakeup', time: c.time || '07:00', date: c.date || '',
      recurrence: c.recurrence || 'once', status: c.status === 'active' ? 'pending' : (c.status || 'pending'),
      prompt: c.prompt || '', confirm: !!c.confirm, snooze_min: c.snooze_min ?? 0, retries: c.retries ?? 0,
      retry_min: c.retry_min || 5, respect_dnd: !!c.respect_dnd, external_ref: c.external_ref || '',
    }
    lastResult.value = c.last_result || ''
  } catch (err) {
    toast?.error(err.message || 'Failed to load the scheduled call')
  }
})

const save = async () => {
  if (!form.value.extension?.trim()) {
    toast?.error('Extension is required')
    return
  }
  isSaving.value = true
  try {
    const f = form.value
    const payload = {
      ...f,
      extension: f.extension.trim(),
      date: f.date || null,
      snooze_min: f.confirm ? f.snooze_min : 0,
      // A ringing call keeps ringing; saving a finished one schedules it again.
      status: f.status === 'ringing' ? '' : f.status === 'cancelled' ? 'cancelled' : 'pending',
    }
    if (isNew.value) {
      await wakeupCallsAPI.create(payload)
      toast?.success('Call scheduled')
    } else {
      await wakeupCallsAPI.update(route.params.id, payload)
      toast?.success('Scheduled call updated')
    }
    router.push('/admin/wake-up-calls')
  } catch (err) {
    toast?.error(err.message || 'Failed to save the scheduled call')
  } finally {
    isSaving.value = false
  }
}
</script>

<style scoped>
.check { display: flex; align-items: center; gap: 8px; color: var(--text-primary); font-size: var(--text-sm); cursor: pointer; }
.check.full { grid-column: 1 / -1; }
.cs-form .short { max-width: 140px; }
</style>
