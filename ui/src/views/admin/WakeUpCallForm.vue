<template>
  <div class="form-container">
    <div class="form-header">
      <h2>{{ isNew ? 'Schedule a call' : 'Edit scheduled call' }}</h2>
      <button class="btn-secondary" @click="$router.back()">Cancel</button>
    </div>

    <div v-if="form.status === 'ringing'" class="notice">
      This call is ringing now. Changes apply from its next try.
    </div>

    <div class="form-card">
      <div class="form-row">
        <div class="form-group">
          <label for="wc-ext">Extension</label>
          <input id="wc-ext" v-model="form.extension" type="text" class="input-field" placeholder="e.g. 101" inputmode="numeric">
        </div>
        <div class="form-group">
          <label for="wc-purpose">Call</label>
          <select id="wc-purpose" v-model="form.purpose" class="input-field">
            <option value="wakeup">Wake-up call</option>
            <option value="reminder">Reminder</option>
            <option value="check_in">Check-in call</option>
          </select>
        </div>
      </div>

      <div class="form-row">
        <div class="form-group">
          <label for="wc-time">Time</label>
          <input id="wc-time" v-model="form.time" type="time" class="input-field">
        </div>
        <div class="form-group">
          <label for="wc-date">Date</label>
          <input id="wc-date" v-model="form.date" type="date" class="input-field">
          <span class="help">Leave empty for the next time it comes round.</span>
        </div>
      </div>

      <div class="form-row">
        <div class="form-group">
          <label for="wc-rec">Repeats</label>
          <select id="wc-rec" v-model="form.recurrence" class="input-field">
            <option value="once">Once</option>
            <option value="daily">Every day</option>
            <option value="weekdays">Weekdays (Mon–Fri)</option>
          </select>
        </div>
        <div v-if="!isNew" class="form-group">
          <label for="wc-status">Status</label>
          <select id="wc-status" v-model="form.status" class="input-field" :disabled="form.status === 'ringing'">
            <option value="pending">Scheduled</option>
            <option v-if="form.status === 'ringing'" value="ringing">Ringing</option>
            <option value="cancelled">Cancelled</option>
            <option v-if="['completed', 'failed'].includes(form.status)" :value="form.status">{{ form.status === 'completed' ? 'Done' : 'Failed' }}</option>
          </select>
        </div>
      </div>

      <div class="form-group">
        <label>Message</label>
        <AudioPicker v-model="form.prompt" :empty-label="defaultMessage" label="Message" />
      </div>

      <fieldset class="section">
        <legend>When it's answered</legend>
        <label class="check">
          <input v-model="form.confirm" type="checkbox">
          <span>Ask to press 1 to confirm<span v-if="form.snooze_min > 0">, or 2 to snooze</span></span>
        </label>
        <div v-if="form.confirm" class="form-row">
          <div class="form-group">
            <label for="wc-snooze">Snooze for (minutes)</label>
            <input id="wc-snooze" v-model.number="form.snooze_min" type="number" min="0" max="60" class="input-field">
            <span class="help">0 turns snoozing off. Up to {{ MAX_SNOOZES }} snoozes.</span>
          </div>
        </div>
        <p class="help">{{ form.confirm ? 'Not pressing 1 counts as unanswered.' : 'The message plays, and the call counts as answered.' }}</p>
      </fieldset>

      <fieldset class="section">
        <legend>When nobody answers</legend>
        <div class="form-row">
          <div class="form-group">
            <label for="wc-retries">Try again</label>
            <select id="wc-retries" v-model.number="form.retries" class="input-field">
              <option :value="0">No</option>
              <option v-for="n in 5" :key="n" :value="n">{{ n === 1 ? 'Once more' : `${n} more times` }}</option>
            </select>
          </div>
          <div v-if="form.retries > 0" class="form-group">
            <label for="wc-retry-min">Minutes between tries</label>
            <input id="wc-retry-min" v-model.number="form.retry_min" type="number" min="1" max="60" class="input-field">
          </div>
        </div>
        <label class="check">
          <input v-model="form.respect_dnd" type="checkbox">
          <span>Don't ring while the extension is on do not disturb</span>
        </label>
      </fieldset>

      <div class="form-group">
        <label for="wc-ref">Reference (optional)</label>
        <input id="wc-ref" v-model="form.external_ref" type="text" class="input-field" maxlength="100" placeholder="e.g. a booking number">
        <span class="help">Sent with this call's webhook events.</span>
      </div>

      <div v-if="!isNew && lastResult" class="last-result">
        <span class="lr-label">Last result</span> {{ lastResult }}
      </div>

      <div class="form-actions">
        <button class="btn-primary" :disabled="isSaving" @click="save">{{ isSaving ? 'Saving…' : 'Save' }}</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { wakeupCallsAPI, tenantSettingsAPI } from '../../services/api'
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
.form-container { max-width: 560px; margin: 0 auto; }
.form-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 24px; }
.form-card { background: var(--bg-card, white); padding: 24px; border-radius: var(--radius-md); border: 1px solid var(--border-color); }
.form-group { margin-bottom: 16px; display: flex; flex-direction: column; gap: 6px; }
.form-row { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; }
@media (max-width: 560px) { .form-row { grid-template-columns: 1fr; } }

label { font-size: 12px; font-weight: 600; color: var(--text-secondary, var(--text-muted)); }
.input-field { padding: 10px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; }
.input-field:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 1px; }
.help { font-size: 12px; color: var(--text-muted); margin: 0; }

.section { border: none; border-top: 1px solid var(--border-color); margin: 8px 0 16px; padding: 16px 0 0; }
.section legend { font-size: 13px; font-weight: 600; color: var(--text-main); padding: 0 8px 0 0; }
.check { display: flex; gap: 8px; align-items: flex-start; font-size: 14px; font-weight: 400; color: var(--text-main); margin-bottom: 12px; cursor: pointer; }
.check input { margin-top: 3px; }

.notice { background: var(--status-warn-bg, #fef3c7); color: var(--status-warn-text, #92400e); padding: 10px 14px; border-radius: var(--radius-sm); font-size: 13px; margin-bottom: 16px; }
.last-result { font-size: 13px; color: var(--text-main); padding: 10px 0; border-top: 1px solid var(--border-color); }
.lr-label { font-weight: 600; margin-right: 6px; }

.btn-primary { background: var(--primary-color); color: white; border: none; padding: 10px 24px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; }
.btn-secondary { background: white; border: 1px solid var(--border-color); color: var(--text-main); padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.form-actions { margin-top: 8px; display: flex; justify-content: flex-end; }
</style>
