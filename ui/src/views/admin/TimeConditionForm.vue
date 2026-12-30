<template>
  <FormPage
    wide
    :title="isNew ? 'New Time Condition' : `Edit ${loadedName || 'Time Condition'}`"
    subtitle="Sends calls one way during the scheduled hours and another way outside them."
    back-to="/admin/time-conditions"
    back-label="Back to Time Conditions"
    :loading="loading"
    :saving="saving"
    :dirty="dirty"
    :error="error"
    :error-count="errorCount"
    :save-label="isNew ? 'Create Time Condition' : 'Save Changes'"
    @save="saveCondition"
  >
    <!-- Basic Info -->
    <FormSection title="Details">
      <FormField label="Name" for="tc-name" name="name" required :error="errors.name">
        <input id="tc-name" v-model="form.name" class="input-field" placeholder="e.g. Business Hours">
      </FormField>
      <FormField label="Extension" for="tc-ext" name="extension" required :error="errors.extension"
        hint="Route calls here (from a number, IVR…) to apply the schedule.">
        <input id="tc-ext" v-model="form.extension" class="input-field mono" inputmode="numeric" placeholder="e.g. 7000">
      </FormField>
      <FormField label="Time zone" for="tc-tz" hint="The schedule's times are in this zone.">
        <select id="tc-tz" v-model="form.timezone" class="input-field">
          <option v-if="!timezones.includes(form.timezone)" :value="form.timezone">{{ form.timezone }}</option>
          <option v-for="tz in timezones" :key="tz" :value="tz">{{ tz }}</option>
        </select>
      </FormField>
      <label class="form-check tc-enabled">
        <input type="checkbox" v-model="form.enabled" />
        <span class="form-check-text">
          <span class="form-check-title">Enabled</span>
          <span class="form-check-desc">When off, calls to the extension aren't answered by this condition.</span>
        </span>
      </label>
    </FormSection>

    <!-- Schedule Editor -->
    <FormSection title="Schedule" columns="1" description="When this condition matches. A call matches if any rule covers the current day and time.">
      <template #actions>
        <button type="button" class="btn btn-secondary btn-sm" @click="addRule">+ Add Rule</button>
      </template>

      <div class="quick-templates">
        <span class="template-label">Start from:</span>
        <button type="button" class="template-btn" @click="applyTemplate('business')">9-5 Weekdays</button>
        <button type="button" class="template-btn" @click="applyTemplate('extended')">8-8 Weekdays</button>
        <button type="button" class="template-btn" @click="applyTemplate('24x7')">24/7</button>
        <button type="button" class="template-btn" @click="applyTemplate('weekend')">Weekend Only</button>
      </div>

      <div class="schedule-editor">
        <div class="rule-card" v-for="(rule, i) in form.rules" :key="i" :data-field="`rule${i}`" :class="{ invalid: errors[`rule${i}`] }">
          <div class="rule-header">
            <span class="rule-number">Rule {{ i + 1 }}</span>
            <button type="button" class="rule-remove" :aria-label="`Remove rule ${i + 1}`" @click="removeRule(i)" v-if="form.rules.length > 1">
              <TrashIcon class="icon-sm" />
            </button>
          </div>

          <div class="days-picker" role="group" :aria-label="`Rule ${i + 1} days`">
            <label class="day-btn" v-for="d in allDays" :key="d">
              <input type="checkbox" :value="d" v-model="rule.days">
              <span>{{ d }}</span>
            </label>
          </div>

          <div class="time-range">
            <FormField label="Start time" :for="`tc-start-${i}`">
              <input :id="`tc-start-${i}`" type="time" v-model="rule.startTime" class="input-field">
            </FormField>
            <span class="time-arrow" aria-hidden="true">→</span>
            <FormField label="End time" :for="`tc-end-${i}`">
              <input :id="`tc-end-${i}`" type="time" v-model="rule.endTime" class="input-field">
            </FormField>
          </div>

          <!-- Visual preview -->
          <div class="rule-preview" aria-hidden="true">
            <div class="hour-labels">
              <span v-for="h in [0,6,12,18,24]" :key="h">{{ h }}:00</span>
            </div>
            <div class="hour-bar">
              <div class="hour-fill" :style="getTimeBlockStyle(rule)"></div>
            </div>
          </div>
          <p v-if="errors[`rule${i}`]" class="ff-error rule-error" role="alert">{{ errors[`rule${i}`] }}</p>
        </div>
      </div>
    </FormSection>

    <!-- Destinations -->
    <FormSection title="Routing" columns="1">
      <div class="dest-config match">
        <FormField label="During scheduled hours" name="match" required :error="errors.match">
          <template #default>
            <DestinationPicker
              v-model:type="form.matchType"
              v-model:target="form.matchTarget"
              label="When matched"
              :exclude="selfRef"
            />
          </template>
        </FormField>
      </div>

      <div class="dest-config nomatch">
        <FormField label="Outside scheduled hours" name="nomatch" required :error="errors.nomatch">
          <DestinationPicker
            v-model:type="form.noMatchType"
            v-model:target="form.noMatchTarget"
            label="When not matched"
            :exclude="selfRef"
          />
        </FormField>
      </div>
    </FormSection>

    <!-- Holiday Override -->
    <FormSection title="Holiday override" description="On a date in the holiday list, calls go to the holiday destination instead.">
      <FormField label="Holiday list" for="tc-holiday" optional>
        <select id="tc-holiday" v-model="form.holiday_list_id" class="input-field">
          <option value="">None</option>
          <option v-for="list in holidayLists" :key="list.id" :value="list.id">
            {{ list.name }}{{ list.count ? ` (${list.count} dates)` : '' }}
          </option>
        </select>
      </FormField>
      <FormField v-if="form.holiday_list_id" label="On holidays, send calls to" name="holiday" required full :error="errors.holiday">
        <DestinationPicker
          v-model:type="form.holidayDestType"
          v-model:target="form.holidayDestValue"
          label="Holiday destination"
          :exclude="selfRef"
        />
      </FormField>
    </FormSection>

    <!-- Sidebar Preview -->
    <template #aside>
      <div class="preview-card">
        <h4>Preview</h4>
        <div class="preview-status" :class="{ active: matchesNow }">
          <ClockIcon class="preview-icon" />
          <span>{{ matchesNow ? 'Matching now' : 'Not matching now' }}</span>
        </div>
        <p class="preview-now">{{ nowLabel }}</p>

        <div class="weekly-preview">
          <div class="preview-day" v-for="day in allDays" :key="day">
            <span class="preview-day-label">{{ day.slice(0,1) }}</span>
            <div class="preview-day-bar">
              <div
                v-for="(block, bi) in getDayBlocks(day)"
                :key="bi"
                class="preview-block"
                :style="block"
              ></div>
            </div>
          </div>
        </div>

        <div class="preview-legend">
          <div class="legend-item"><span class="legend-color match"></span> Scheduled hours</div>
        </div>
      </div>

      <div class="help-card">
        <h4>Tips</h4>
        <ul>
          <li>Rules are combined: any matching rule counts.</li>
          <li>A holiday list overrides the schedule on its dates.</li>
          <li>To use it, route a phone number or IVR option to this condition's extension.</li>
        </ul>
      </div>
    </template>
  </FormPage>
</template>

<script setup>
import { defaultDestType } from '@/services/modules'
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Clock as ClockIcon, Trash2 as TrashIcon } from 'lucide-vue-next'
import { timeConditionsAPI, holidaysAPI } from '../../services/api'
import DestinationPicker from '../../components/common/DestinationPicker.vue'
import FormPage from '../../components/forms/FormPage.vue'
import FormSection from '../../components/forms/FormSection.vue'
import FormField from '../../components/forms/FormField.vue'
import { useDestinations } from '../../services/destinations'
import { useUnsavedChanges, useFormErrors } from '../../composables/useForm'
import { loadLocale } from '@/services/locale'

// "Continue" isn't a place to send the call, so the server list doesn't have it.

const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id || route.params.id === 'new')
// This condition as loaded, so none of its destinations can point back at it.
const savedExtension = ref('')
const selfRef = computed(() => (isNew.value ? null : { type: 'time_condition', value: savedExtension.value, id: route.params.id }))
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const loadedName = ref('')
const { findType } = useDestinations()

const timezones = (() => {
  try { return Intl.supportedValuesOf('timeZone') } catch { return ['UTC'] }
})()

const allDays = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
const dayToNumber = { 'Sun': 0, 'Mon': 1, 'Tue': 2, 'Wed': 3, 'Thu': 4, 'Fri': 5, 'Sat': 6 }
const numberToDay = { 0: 'Sun', 1: 'Mon', 2: 'Tue', 3: 'Wed', 4: 'Thu', 5: 'Fri', 6: 'Sat' }

const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const form = ref({
  name: '',
  rules: [
    { days: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri'], startTime: '09:00', endTime: '17:00' }
  ],
  holiday_list_id: '',
  holidayDestType: defaultDestType('voicemail', 'extension'),
  holidayDestValue: '',
  matchType: 'ivr',
  matchTarget: '',
  noMatchType: defaultDestType('voicemail', 'extension'),
  noMatchTarget: '',
  timezone: browserZone,
  extension: '',
  enabled: true
})

const holidayLists = ref([])

const { dirty, markClean } = useUnsavedChanges(form)
const DIALABLE = /^[0-9*#+]+$/
// A destination needs an item unless its type takes none (hang up…).
const destMissing = (type, value) => !type || (findType(type)?.target !== 'none' && !String(value ?? '').trim())
const { errors, count: errorCount, validate } = useFormErrors(() => {
  const f = form.value
  const e = {
    name: f.name?.trim() ? '' : 'Enter a name.',
    extension: !f.extension?.trim() ? 'Enter an extension number.'
      : DIALABLE.test(f.extension.trim()) ? '' : 'Use digits, * or # only.',
  }
  f.rules.forEach((r, i) => {
    if (!r.days.length) e[`rule${i}`] = 'Pick at least one day.'
    else if (!r.startTime || !r.endTime) e[`rule${i}`] = 'Set a start and end time.'
  })
  e.match = destMissing(f.matchType, f.matchTarget) ? 'Choose where calls go during scheduled hours.' : ''
  e.nomatch = destMissing(f.noMatchType, f.noMatchTarget) ? 'Choose where calls go outside scheduled hours.' : ''
  e.holiday = f.holiday_list_id && destMissing(f.holidayDestType, f.holidayDestValue) ? 'Choose where calls go on holidays.' : ''
  return e
})

// Live "matching now" in the condition's own time zone.
const now = ref(new Date())
const clock = setInterval(() => { now.value = new Date() }, 30000)
onBeforeUnmount(() => clearInterval(clock))
const nowInZone = computed(() => {
  try {
    const parts = new Intl.DateTimeFormat('en-US', {
      timeZone: form.value.timezone || undefined, weekday: 'short', hour: '2-digit', minute: '2-digit', hourCycle: 'h23'
    }).formatToParts(now.value)
    const get = (t) => parts.find(p => p.type === t)?.value
    return { day: get('weekday'), time: `${get('hour')}:${get('minute')}` }
  } catch {
    return null
  }
})
const matchesNow = computed(() => {
  const n = nowInZone.value
  if (!n) return false
  return form.value.rules.some(r => r.days.includes(n.day) && n.time >= r.startTime && n.time <= r.endTime)
})
const nowLabel = computed(() => nowInZone.value ? `${nowInZone.value.day} ${nowInZone.value.time} in ${form.value.timezone}` : '')

onMounted(async () => {
  if (isNew.value) {
    const { timezone } = await loadLocale()
    if (timezone && !dirty.value) { form.value.timezone = timezone; markClean() }
  }
  await loadHolidayLists()
  if (!isNew.value && route.params.id) {
    await loadCondition(route.params.id)
  }
})

const loadHolidayLists = async () => {
  try {
    const response = await holidaysAPI.list()
    holidayLists.value = (response.data || []).map(h => ({
      id: h.id,
      name: h.name,
      count: (h.dates || []).length
    }))
  } catch (e) {
    console.error('Failed to load holiday lists', e)
  }
}

const loadCondition = async (id) => {
  loading.value = true
  try {
    const response = await timeConditionsAPI.get(id)
    const tc = response.data?.data || response.data
    savedExtension.value = tc.extension || ''
    
    // Map backend model to form structure
    // Backend: weekdays (int array), start_time, end_time strings
    const weekdays = (tc.weekdays || []).map(d => numberToDay[d])
    
    loadedName.value = tc.name || ''
    form.value = {
      name: tc.name || '',
      rules: (tc.rules && tc.rules.length)
        ? tc.rules.map(r => ({
            days: (r.weekdays || []).map(d => numberToDay[d]),
            startTime: r.start_time || '09:00',
            endTime: r.end_time || '17:00'
          }))
        : [{
            days: weekdays,
            startTime: tc.start_time || '09:00',
            endTime: tc.end_time || '17:00'
          }],
      holiday_list_id: tc.holiday_list_id || '',
      holidayDestType: tc.holiday_dest_type || 'voicemail',
      holidayDestValue: tc.holiday_dest_value || '',
      matchType: tc.match_dest_type || 'ivr',
      matchTarget: tc.match_dest_value || '',
      noMatchType: tc.nomatch_dest_type || 'voicemail',
      noMatchTarget: tc.nomatch_dest_value || '',
      timezone: tc.timezone || 'UTC',
      extension: tc.extension || '',
      enabled: tc.enabled !== false
    }
    markClean()
  } catch (e) {
    error.value = 'Failed to load time condition'
    console.error(e)
  } finally {
    loading.value = false
  }
}

const addRule = () => {
  form.value.rules.push({ days: [], startTime: '09:00', endTime: '17:00' })
}

const removeRule = (i) => {
  form.value.rules.splice(i, 1)
}

const getTimeBlockStyle = (rule) => {
  const start = parseInt(rule.startTime.split(':')[0]) + parseInt(rule.startTime.split(':')[1]) / 60
  const end = parseInt(rule.endTime.split(':')[0]) + parseInt(rule.endTime.split(':')[1]) / 60
  const left = (start / 24) * 100
  const width = ((end - start) / 24) * 100
  return { left: `${left}%`, width: `${Math.max(width, 2)}%` }
}

const getDayBlocks = (day) => {
  return form.value.rules
    .filter(r => r.days.includes(day))
    .map(r => getTimeBlockStyle(r))
}

const applyTemplate = (type) => {
  switch (type) {
    case 'business':
      form.value.rules = [{ days: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri'], startTime: '09:00', endTime: '17:00' }]
      break
    case 'extended':
      form.value.rules = [{ days: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri'], startTime: '08:00', endTime: '20:00' }]
      break
    case '24x7':
      form.value.rules = [{ days: allDays, startTime: '00:00', endTime: '23:59' }]
      break
    case 'weekend':
      form.value.rules = [{ days: ['Sat', 'Sun'], startTime: '09:00', endTime: '17:00' }]
      break
  }
}


const saveCondition = async () => {
  error.value = ''
  if (!validate()) return
  saving.value = true

  try {
    // Collect all weekdays from all rules (flatten)
    const allWeekdays = new Set()
    form.value.rules.forEach(rule => {
      rule.days.forEach(d => allWeekdays.add(dayToNumber[d]))
    })
    
    // Every rule is saved; any matching rule sends the call to the match destination.
    const firstRule = form.value.rules[0] || { startTime: '09:00', endTime: '17:00' }
    const rules = form.value.rules.map(r => ({
      weekdays: r.days.map(d => dayToNumber[d]),
      start_time: r.startTime,
      end_time: r.endTime
    }))
    
    const payload = {
      name: form.value.name,
      extension: form.value.extension,
      timezone: form.value.timezone,
      rules,
      // Older single-window fields, kept in step for older readers
      weekdays: Array.from(allWeekdays),
      start_time: firstRule.startTime,
      end_time: firstRule.endTime,
      holiday_list_id: form.value.holiday_list_id ? parseInt(form.value.holiday_list_id) : null,
      holiday_dest_type: form.value.holiday_list_id ? form.value.holidayDestType : '',
      holiday_dest_value: form.value.holiday_list_id ? form.value.holidayDestValue : '',
      match_dest_type: form.value.matchType,
      match_dest_value: form.value.matchTarget,
      nomatch_dest_type: form.value.noMatchType,
      nomatch_dest_value: form.value.noMatchTarget,
      enabled: form.value.enabled
    }
    
    if (isNew.value) {
      await timeConditionsAPI.create(payload)
    } else {
      await timeConditionsAPI.update(route.params.id, payload)
    }
    
    markClean()
    router.push('/admin/time-conditions')
  } catch (e) {
    error.value = e.message || e.response?.data?.error || 'Failed to save time condition'
    console.error('Save error:', e)
  } finally {
    saving.value = false
  }
}
</script>


<style scoped>
/* Schedule Editor */
.schedule-editor { display: flex; flex-direction: column; gap: 16px; }
.rule-card { background: var(--bg-hover); border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; }
.rule-card.invalid { border-color: var(--status-bad); }
.rule-error { margin-top: 8px; }
.rule-remove { display: inline-flex; padding: 4px; border: none; background: none; color: var(--text-muted); border-radius: 4px; cursor: pointer; }
.rule-remove:hover { color: var(--status-bad); background: var(--status-bad-subtle); }
.rule-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 12px; }
.rule-number { font-size: 12px; font-weight: 600; color: var(--text-muted); }

.days-picker { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 12px; }
.day-btn { display: flex; }
.day-btn { position: relative; }
.day-btn input { position: absolute; opacity: 0; width: 1px; height: 1px; }
.day-btn input:focus-visible + span { outline: 2px solid var(--primary-color); outline-offset: 2px; }
.day-btn span { padding: 8px 12px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 12px; font-weight: 500; cursor: pointer; transition: all 0.2s; }
.day-btn input:checked + span { background: var(--primary-color); color: white; border-color: var(--primary-color); }

.time-range { display: flex; align-items: flex-end; gap: 12px; margin-bottom: 12px; }
.time-range .ff { width: 140px; }
.time-arrow { color: var(--text-muted); font-weight: bold; margin-bottom: 10px; }

.rule-preview { background: #e2e8f0; border-radius: 4px; overflow: hidden; }
.hour-labels { display: flex; justify-content: space-between; padding: 4px 8px; font-size: 9px; color: var(--text-muted); }
.hour-bar { height: 12px; background: #cbd5e1; position: relative; }
.hour-fill { position: absolute; top: 2px; bottom: 2px; background: linear-gradient(90deg, #6366f1, #8b5cf6); border-radius: 2px; }

.quick-templates { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.template-label { font-size: 12px; color: var(--text-muted); font-weight: 500; }
.template-btn { padding: 4px 10px; background: white; border: 1px solid var(--border-color); border-radius: 99px; font-size: 11px; cursor: pointer; transition: all 0.2s; }
.template-btn:hover { border-color: var(--primary-color); color: var(--primary-color); }


/* Destinations */
.dest-config { background: var(--bg-hover); border-radius: var(--radius-sm); padding: 14px 16px; }
.dest-config.match { border-left: 3px solid var(--status-good); }
.dest-config.nomatch { border-left: 3px solid var(--status-neutral); }

/* Preview Card */
.preview-card, .help-card { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; }
.preview-card h4, .help-card h4 { font-size: 12px; font-weight: 600; margin: 0 0 12px 0; text-transform: uppercase; color: var(--text-muted); }

.preview-status { display: flex; align-items: center; gap: 8px; padding: 10px; background: var(--status-neutral-bg); color: var(--text-secondary); border-radius: var(--radius-sm); font-size: 13px; font-weight: 500; margin-bottom: 6px; }
.preview-status.active { background: var(--status-good-bg); color: var(--status-good); }
.preview-now { margin: 0 0 14px; font-size: 11px; color: var(--text-muted); }
.preview-icon { width: 16px; height: 16px; }

.weekly-preview { display: flex; flex-direction: column; gap: 4px; }
.preview-day { display: flex; align-items: center; gap: 8px; }
.preview-day-label { width: 16px; font-size: 10px; font-weight: 600; color: var(--text-muted); text-align: center; }
.preview-day-bar { flex: 1; height: 12px; background: #e2e8f0; border-radius: 2px; position: relative; }
.preview-block { position: absolute; top: 2px; bottom: 2px; background: linear-gradient(90deg, #6366f1, #8b5cf6); border-radius: 2px; }

.preview-legend { margin-top: 12px; padding-top: 12px; border-top: 1px solid var(--border-color); }
.legend-item { display: flex; align-items: center; gap: 6px; font-size: 11px; color: var(--text-muted); }
.legend-color { width: 12px; height: 8px; border-radius: 2px; }
.legend-color.match { background: linear-gradient(90deg, #6366f1, #8b5cf6); }

.help-card ul { margin: 0; padding-left: 16px; font-size: 12px; color: var(--text-muted); }
.help-card li { margin-bottom: 6px; }

.icon-sm { width: 16px; height: 16px; }
</style>
