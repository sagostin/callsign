<template>
  <FormPage
    :title="isNew ? 'New Conference' : 'Edit Conference'"
    back-to="/admin/conferences"
    back-label="Back to Conferences"
    :loading="loading"
    :saving="saving"
    :dirty="dirty"
    :error="saveError"
    :error-count="errorCount"
    :save-label="isNew ? 'Create Conference' : 'Save Changes'"
    @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="c-name" name="name" required :error="errors.name">
        <input id="c-name" v-model="form.name" type="text" class="input-field" maxlength="100" placeholder="Sales Weekly">
      </FormField>
      <FormField label="Extension" for="c-ext" name="extension" required :error="errors.extension"
        hint="Dial this number, or route calls to it, to join.">
        <input id="c-ext" v-model="form.extension" type="text" class="input-field mono" inputmode="numeric" placeholder="3001">
      </FormField>
      <label class="form-check">
        <input type="checkbox" v-model="form.enabled" />
        <span class="form-check-text"><span class="form-check-title">Enabled</span></span>
      </label>
    </FormSection>

    <FormSection title="Who can join">
      <FormField label="PIN" for="c-pin" name="pin" :error="errors.pin" hint="Callers enter it to join. Leave empty to let anyone in.">
        <input id="c-pin" v-model="form.pin" type="text" class="input-field mono" inputmode="numeric" autocomplete="off">
      </FormField>
      <FormField label="Moderator PIN" for="c-modpin" name="moderator_pin" :error="errors.moderator_pin"
        hint="Entered instead of the PIN. Moderators get into a full room and aren't muted with everyone else.">
        <input id="c-modpin" v-model="form.moderator_pin" type="text" class="input-field mono" inputmode="numeric" autocomplete="off">
      </FormField>
      <FormField label="Most participants" for="c-max" name="max_members" :error="errors.max_members" hint="0 has no limit.">
        <input id="c-max" v-model.number="form.max_members" type="number" class="input-field" min="0" max="500">
      </FormField>
      <label class="form-check">
        <input type="checkbox" v-model="form.wait_for_moderator" />
        <span class="form-check-text">
          <span class="form-check-title">Wait for a moderator</span>
          <span class="form-check-desc">Callers hear hold music until someone joins with the moderator PIN.</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="In the room">
      <FormField label="Hold music" for="c-moh" hint="For the first person in, and anyone waiting for a moderator.">
        <select id="c-moh" v-model="form.music_on_hold" class="input-field">
          <option value="">Default ({{ mohDefault }})</option>
          <option v-for="m in mohOptions" :key="m.value" :value="m.value">{{ m.label }}</option>
          <option v-if="form.music_on_hold && !mohOptions.some(m => m.value === form.music_on_hold)" :value="form.music_on_hold">{{ form.music_on_hold }}</option>
        </select>
      </FormField>
      <label class="form-check">
        <input type="checkbox" v-model="form.announce_count" />
        <span class="form-check-text"><span class="form-check-title">Tell callers how many people are in the room</span></span>
      </label>
      <label class="form-check">
        <input type="checkbox" v-model="form.join_tones" />
        <span class="form-check-text"><span class="form-check-title">Play a tone when someone joins or leaves</span></span>
      </label>
      <label class="form-check">
        <input type="checkbox" v-model="form.mute_on_join" />
        <span class="form-check-text">
          <span class="form-check-title">Mute people when they join</span>
          <span class="form-check-desc">They press 0 to unmute. Moderators aren't muted.</span>
        </span>
      </label>
      <label v-if="recordingOn || form.record_conference" class="form-check">
        <input type="checkbox" v-model="form.record_conference" />
        <span class="form-check-text">
          <span class="form-check-title">Record every conference</span>
          <span class="form-check-desc">{{ recordingOn ? 'Recordings are listed under Call Recordings.' : 'Call recording is turned off, so nothing is recorded.' }}</span>
        </span>
      </label>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { conferencesAPI, tenantMediaAPI } from '../../services/api'
import { isModuleEnabled } from '@/services/modules'
import FormPage from '../../components/forms/FormPage.vue'
import FormSection from '../../components/forms/FormSection.vue'
import FormField from '../../components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '../../composables/useForm'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)
const recordingOn = computed(() => isModuleEnabled('recording'))

const loading = ref(false)
const saving = ref(false)
const saveError = ref('')

const form = ref({
  name: '',
  extension: '',
  enabled: true,
  pin: '',
  moderator_pin: '',
  max_members: 0,
  wait_for_moderator: false,
  music_on_hold: '',
  announce_count: true,
  join_tones: true,
  mute_on_join: false,
  record_conference: false,
})
let savedExtension = ''

const { dirty, markClean } = useUnsavedChanges(form)
const PIN = /^\d{0,12}$/
const { errors, count: errorCount, validate } = useFormErrors(() => {
  const f = form.value
  const ext = f.extension.trim()
  const max = f.max_members === '' || f.max_members == null ? 0 : Number(f.max_members)
  return {
    name: f.name.trim() ? '' : 'Enter a name.',
    extension: !ext ? 'Enter an extension number.'
      : /^\d{2,10}$/.test(ext) || ext === savedExtension ? '' : 'Use 2 to 10 digits.',
    pin: PIN.test(f.pin.trim()) ? '' : 'Use up to 12 digits.',
    moderator_pin: !PIN.test(f.moderator_pin.trim()) ? 'Use up to 12 digits.'
      : f.wait_for_moderator && !f.moderator_pin.trim() ? 'Needed to wait for a moderator.'
        : f.moderator_pin.trim() && f.moderator_pin.trim() === f.pin.trim() ? 'Must differ from the PIN.' : '',
    max_members: Number.isInteger(max) && max >= 0 && max <= 500 ? '' : 'Must be a whole number from 0 to 500.',
  }
})

const mohOptions = ref([{ value: 'silence_stream://-1', label: 'Silence' }])
const mohDefault = ref('server music')
const loadMOH = async () => {
  try {
    const res = await tenantMediaAPI.holdMusicChoices()
    mohOptions.value = res.data || mohOptions.value
    if (res._meta?.default_label) mohDefault.value = res._meta.default_label.toLowerCase()
  } catch { /* the default stays available */ }
}

onMounted(async () => {
  loadMOH()
  if (isNew.value) return
  loading.value = true
  try {
    const { data } = await conferencesAPI.get(route.params.id)
    // An empty PIN is left out of the reply.
    for (const key of Object.keys(form.value)) form.value[key] = data[key] ?? form.value[key]
    savedExtension = data.extension || ''
    markClean()
  } catch (err) {
    toast?.error(err.message, "Couldn't load the conference")
    router.push('/admin/conferences')
  } finally {
    loading.value = false
  }
})

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  const f = form.value
  const body = {
    ...f,
    name: f.name.trim(),
    extension: f.extension.trim(),
    pin: f.pin.trim(),
    moderator_pin: f.moderator_pin.trim(),
    max_members: Number(f.max_members) || 0,
  }
  try {
    if (isNew.value) await conferencesAPI.create(body)
    else await conferencesAPI.update(route.params.id, body)
    toast?.success(`Conference "${body.name}" ${isNew.value ? 'created' : 'saved'}`)
    markClean()
    router.push('/admin/conferences')
  } catch (err) {
    saveError.value = err.message || "Couldn't save the conference"
  } finally {
    saving.value = false
  }
}
</script>
