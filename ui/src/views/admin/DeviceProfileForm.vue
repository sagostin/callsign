<template>
  <FormPage
    :title="isNew ? 'New Device Profile' : 'Edit Device Profile'"
    subtitle="Settings shared by a group of phones."
    back-to="/admin/device-profiles" back-label="Device Profiles"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Create Profile' : 'Save Changes'" @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="dp-name" name="name" required :error="errors.name">
        <input id="dp-name" v-model="form.name" type="text" class="input-field" placeholder="Sales floor phones">
      </FormField>
      <div class="ff" role="radiogroup" aria-label="Color">
        <span class="ff-label">Color</span>
        <div class="colors">
          <label v-for="c in COLORS" :key="c.value" class="color" :style="{ background: c.value }" :title="c.name">
            <input v-model="form.color" type="radio" name="dp-color" :value="c.value" :aria-label="c.name">
          </label>
        </div>
      </div>
      <FormField label="Template" for="dp-template" full
        hint="The settings file phones in this profile are given, unless a phone has a template of its own.">
        <select id="dp-template" v-model="form.template_id" class="input-field">
          <option :value="null">The usual one for each phone's model</option>
          <option v-for="t in templates" :key="t.id" :value="t.id">{{ t.name }}</option>
        </select>
      </FormField>
    </FormSection>

    <p class="about">
      Phones pick these up the next time they fetch their settings, usually at a restart. A setting the template doesn't take
      says so; the phone keeps its own.
    </p>

    <FormSection title="Keys"
      description="Busy lamps and speed dials for every phone in this profile. They come after the phone's own lines and keys, in this order. A phone with fewer keys leaves out the last ones.">
      <div class="form-repeat">
        <div v-if="!form.keys.length" class="form-repeat-empty">No shared keys.</div>
        <div v-for="(key, i) in form.keys" :key="i" class="form-repeat-item" role="group" :aria-label="`Shared key ${i + 1}`">
          <div class="key-head">
            <strong>Shared key {{ i + 1 }}</strong>
            <span class="key-tools">
              <button type="button" :disabled="i === 0" :aria-label="`Move shared key ${i + 1} up`" title="Move up" @click="move(i, -1)"><ArrowUp class="icon-sm" /></button>
              <button type="button" :disabled="i === form.keys.length - 1" :aria-label="`Move shared key ${i + 1} down`" title="Move down" @click="move(i, 1)"><ArrowDown class="icon-sm" /></button>
              <button type="button" class="key-remove" :aria-label="`Remove shared key ${i + 1}`" title="Remove" @click="form.keys.splice(i, 1)"><Trash2 class="icon-sm" /></button>
            </span>
          </div>
          <div class="key-fields">
            <FormField label="What it does" :for="`key-${i}-type`">
              <select :id="`key-${i}-type`" v-model="key.line_type" class="input-field">
                <option value="blf">Busy lamp</option>
                <option value="speed_dial">Speed dial</option>
              </select>
            </FormField>
            <PhoneKeyFields :id="`key-${i}`" :line="key" :name="`key-${i}`" :error="errors[`key-${i}`]" shared />
            <FormField label="Label" :for="`key-${i}-label`" optional hint="Shown on the phone.">
              <input :id="`key-${i}-label`" v-model="key.label" type="text" class="input-field">
            </FormField>
          </div>
        </div>
        <button type="button" class="form-add-btn" @click="form.keys.push({ line_type: 'blf', blf_extension: '', speed_dial: '', label: '' })">+ Add a shared key</button>
      </div>
    </FormSection>

    <FormSection title="Time and language">
      <FormField label="Time zone" for="dp-tz" :hint="notTaken('timezone')">
        <select id="dp-tz" v-model="form.timezone" class="input-field">
          <option value="">The phone's own</option>
          <option v-if="form.timezone && !timezones.includes(form.timezone)" :value="form.timezone">{{ form.timezone }}</option>
          <option v-for="tz in timezones" :key="tz" :value="tz">{{ tz }}</option>
        </select>
      </FormField>
      <FormField label="Language" for="dp-lang" :hint="notTaken('language')">
        <select id="dp-lang" v-model="form.language" class="input-field">
          <option value="">The phone's own</option>
          <option v-if="form.language && !LANGUAGES[form.language]" :value="form.language">{{ form.language }}</option>
          <option v-for="(name, code) in LANGUAGES" :key="code" :value="code">{{ name }}</option>
        </select>
      </FormField>
      <FormField label="Date" for="dp-date" :hint="notTaken('date_format')">
        <select id="dp-date" v-model="form.date_format" class="input-field">
          <option value="YYYY-MM-DD">2026-12-31</option>
          <option value="DD/MM/YYYY">31/12/2026</option>
          <option value="MM/DD/YYYY">12/31/2026</option>
        </select>
      </FormField>
      <FormField label="Time" for="dp-time" :hint="notTaken('time_format')">
        <select id="dp-time" v-model="form.time_format" class="input-field">
          <option value="24h">17:30</option>
          <option value="12h">5:30 PM</option>
        </select>
      </FormField>
    </FormSection>

    <FormSection title="Features">
      <label v-for="f in FEATURES" :key="f.key" class="form-check">
        <input v-model="form[f.key]" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">{{ f.title }}</span>
          <span class="form-check-desc">{{ f.desc }} {{ notTaken(f.key) }}</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="Audio">
      <FormField label="Ringer volume" for="dp-volume" full :hint="notTaken('default_volume')">
        <div class="volume">
          <input id="dp-volume" v-model.number="form.default_volume" type="range" min="0" max="10" :aria-valuetext="form.default_volume ? undefined : 'The phone\'s own'">
          <output for="dp-volume">{{ form.default_volume || "The phone's own" }}</output>
        </div>
      </FormField>
      <div class="codec-field">
        <CodecChoice v-model="form.codecs" />
        <p class="not-taken">{{ notTaken('supported_codecs') || "A phone skips the ones it doesn't have." }}</p>
      </div>
      <label v-for="f in AUDIO" :key="f.key" class="form-check">
        <input v-model="form[f.key]" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">{{ f.title }}</span>
          <span class="form-check-desc">{{ f.desc }} {{ notTaken(f.key) }}</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="Extra settings"
      description="Settings of your own, on top of the template. A device, and the extension on a port or line, can add to them or change them.">
      <AdditionsField id="dp-add" v-model="form.config_additions" label="For the whole device" />
      <AdditionsField id="dp-each" v-model="form.port_additions" each label="For each port or line" :rows="6"
        hint="Repeated for every port of a gateway, the empty ones too, or every line of a phone." />
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { deviceProfilesAPI, deviceTemplatesAPI } from '@/services/api'
import FormPage from '@/components/forms/FormPage.vue'
import AdditionsField from '@/components/devices/AdditionsField.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import CodecChoice from '@/components/forms/CodecChoice.vue'
import PhoneKeyFields from '@/components/devices/PhoneKeyFields.vue'
import { keyProblem } from '@/services/phoneKeys'
import { ArrowUp, ArrowDown, Trash2 } from 'lucide-vue-next'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'
import { loadLocale } from '@/services/locale'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)

const COLORS = [
  { value: '#6366f1', name: 'Indigo' }, { value: '#22c55e', name: 'Green' }, { value: '#f59e0b', name: 'Amber' }, { value: '#ef4444', name: 'Red' },
  { value: '#8b5cf6', name: 'Violet' }, { value: '#06b6d4', name: 'Cyan' }, { value: '#ec4899', name: 'Pink' }, { value: '#64748b', name: 'Gray' },
]
const LANGUAGES = { en: 'English', es: 'Spanish', fr: 'French', de: 'German' }
const FEATURES = [
  { key: 'call_waiting_enabled', title: 'Call waiting', desc: 'A second call rings while someone is talking.' },
]
const AUDIO = [
  { key: 'vad_enabled', title: 'Voice activity detection', desc: 'Sends nothing while nobody speaks.' },
  { key: 'echo_cancellation', title: 'Echo cancellation', desc: 'Keeps callers from hearing themselves.' },
  { key: 'encryption_enabled', title: 'Encrypted audio (SRTP)', desc: 'Offered, not required: a call with something that can\'t encrypt still works.' },
  { key: 't38_enabled', title: 'T.38 fax', desc: 'For adapters with a fax machine on them.' },
]
const timezones = (() => {
  try { return Intl.supportedValuesOf('timeZone') } catch { return ['UTC'] }
})()

const loading = ref(!!route.params.id)
const saving = ref(false)
const saveError = ref('')
const templates = ref([])
const form = ref({
  name: '',
  color: '#6366f1',
  template_id: null,
  keys: [],
  timezone: '',
  language: '',
  date_format: 'YYYY-MM-DD',
  time_format: '24h',
  call_waiting_enabled: true,
  default_volume: 0,
  codecs: ['PCMU', 'PCMA'],
  vad_enabled: false,
  echo_cancellation: true,
  encryption_enabled: false,
  t38_enabled: false,
  config_additions: '',
  port_additions: '',
})

// Which phones aren't given a setting: the chosen template's, or, with none
// chosen, every maker whose templates leave it out.
const notTaken = (key) => {
  const takes = (t) => (t.profile_settings || []).includes(key)
  const zone = form.value.timezone
  const noZone = (t) => key === 'timezone' && zone && t.profile_zones && !t.profile_zones.includes(zone)
  if (form.value.template_id) {
    const t = templates.value.find((x) => x.id === form.value.template_id)
    if (!t) return ''
    if (!takes(t)) return 'This template doesn\'t take it.'
    return noZone(t) ? `${t.manufacturer} phones can't be set to this one; they keep their own.` : ''
  }
  const makers = {}
  for (const t of templates.value) {
    if (!t.profile_settings?.length) continue // blank, or all its own
    const name = t.manufacturer || t.name
    makers[name] ??= []
    makers[name].push(takes(t) && !noZone(t))
  }
  const names = Object.keys(makers).sort()
  const none = names.filter((m) => !makers[m].some(Boolean))
  const some = names.filter((m) => makers[m].some(Boolean) && !makers[m].every(Boolean)).map((m) => `some ${m}`)
  const left = [...none, ...some]
  if (!left.length) return ''
  const last = left.pop()
  return `Not sent to ${left.length ? `${left.join(', ')} or ` : ''}${last} phones.`
}

const { dirty, markClean } = useUnsavedChanges(form)
const { errors, count: errorCount, validate } = useFormErrors(() => ({
  name: form.value.name.trim() ? '' : 'Give the profile a name',
  ...Object.fromEntries(form.value.keys.map((k, i) => [`key-${i}`, keyProblem(k, true)])),
}))

const move = (i, by) => {
  const keys = form.value.keys
  keys.splice(i + by, 0, ...keys.splice(i, 1))
}

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  const { codecs, ...data } = form.value
  data.name = data.name.trim()
  data.supported_codecs = codecs.join(',')
  try {
    if (isNew.value) await deviceProfilesAPI.create(data)
    else await deviceProfilesAPI.update(route.params.id, data)
    toast?.success(`Profile "${data.name}" ${isNew.value ? 'created' : 'saved'}`)
    markClean()
    router.push('/admin/device-profiles')
  } catch (e) {
    saveError.value = e.message || "Couldn't save the profile"
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  deviceTemplatesAPI.list().then((r) => { templates.value = r.data || [] }).catch(() => {})
  if (isNew.value) {
    const { date_format, time_format } = await loadLocale()
    if (!dirty.value) { Object.assign(form.value, { date_format, time_format }); markClean() }
    return
  }
  try {
    const { data: p } = await deviceProfilesAPI.get(route.params.id)
    const next = { ...form.value }
    for (const k of Object.keys(next)) if (p[k] !== undefined && p[k] !== null) next[k] = p[k]
    next.time_format = String(p.time_format).startsWith('24') ? '24h' : '12h'
    next.codecs = p.supported_codecs ? p.supported_codecs.split(',').map((c) => c.trim()).filter(Boolean) : []
    form.value = next
    markClean()
    loading.value = false
  } catch (e) {
    toast?.error(e.message || "Couldn't load the profile")
    router.replace('/admin/device-profiles')
  }
})
</script>

<style scoped>
.icon-sm { width: 16px; height: 16px; }
.key-head { display: flex; align-items: center; margin-bottom: 12px; font-size: var(--text-sm); }
.key-tools { margin-left: auto; display: flex; gap: 4px; }
.key-tools button { padding: 4px; border: none; background: none; color: var(--text-muted); cursor: pointer; line-height: 0; }
.key-tools button:hover:not(:disabled) { color: var(--text-primary); }
.key-tools button:disabled { opacity: 0.35; cursor: default; }
.key-tools .key-remove:hover { color: var(--status-bad); }
.key-fields { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--spacing-4) var(--spacing-5); }
@media (max-width: 640px) { .key-fields { grid-template-columns: minmax(0, 1fr); } }
.colors { display: flex; flex-wrap: wrap; gap: 8px; padding: 4px 0; }
.color { position: relative; width: 28px; height: 28px; border-radius: var(--radius-sm); cursor: pointer; }
.color input { position: absolute; inset: 0; margin: 0; opacity: 0; cursor: pointer; }
.color:has(input:checked) { box-shadow: 0 0 0 2px var(--bg-card), 0 0 0 4px var(--text-primary); }
.color:has(input:focus-visible) { outline: 2px solid var(--primary-color); outline-offset: 5px; }
.about, .not-taken { margin: 0; font-size: var(--text-sm); color: var(--text-secondary); line-height: 1.45; }
.not-taken { margin-top: 6px; font-size: var(--text-xs); }
.codec-field { grid-column: 1 / -1; }
.volume { display: flex; align-items: center; gap: 12px; }
.volume input { flex: 1; max-width: 320px; accent-color: var(--primary-color); }
.volume output { font-size: var(--text-sm); color: var(--text-secondary); min-width: 2ch; }
</style>
