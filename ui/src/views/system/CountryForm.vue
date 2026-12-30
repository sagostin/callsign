<template>
  <FormPage
    :title="isNew ? 'Add Country' : country?.name || 'Country'"
    :subtitle="builtIn ? 'How people dial here is built in. You can add emergency numbers.' : ''"
    back-to="/system/settings?section=countries" back-label="Countries"
    :loading="loading" :saving="saving" :disabled="!!loadError" :dirty="dirty" :error="loadError || saveError" :error-count="errorCount"
    :save-label="isNew ? 'Add Country' : 'Save Changes'" @save="save"
  >
    <template v-if="!builtIn">
      <FormSection title="Country">
        <FormField label="Name" for="co-name" name="name" required :error="errors.name">
          <input id="co-name" v-model="form.name" type="text" class="input-field" maxlength="80">
        </FormField>
        <FormField v-if="isNew" label="Code" for="co-code" name="code" required :error="errors.code" hint="Its two-letter country code.">
          <input id="co-code" v-model="form.code" type="text" class="input-field" maxlength="2" autocapitalize="characters">
        </FormField>
        <FormField label="Time zone" for="co-zone" name="time_zone" required :error="errors.time_zone" hint="New tenants there start with it.">
          <select id="co-zone" v-model="form.time_zone" class="input-field">
            <option value="" disabled>Pick a time zone…</option>
            <option v-if="form.time_zone && !timeZones.includes(form.time_zone)" :value="form.time_zone">{{ form.time_zone }}</option>
            <option v-for="z in timeZones" :key="z" :value="z">{{ z }}</option>
          </select>
        </FormField>
        <FormField label="Ringing sounds like" for="co-ring" hint="What callers hear while a phone rings.">
          <select id="co-ring" v-model="form.ring_like" class="input-field">
            <option value="">One second on, four off</option>
            <option v-for="c in builtIns" :key="c.code" :value="c.code">{{ c.name }}</option>
          </select>
        </FormField>
      </FormSection>

      <FormSection title="Dialling" description="How people there dial an outside number. It is changed to the international format before any routing rule sees it.">
        <FormField label="Calling code" for="co-cc" name="calling_code" required :error="errors.calling_code" hint="What comes after the + in its numbers.">
          <input id="co-cc" v-model="form.calling_code" type="text" inputmode="tel" class="input-field" maxlength="4">
        </FormField>
        <FormField label="To call abroad, dial" for="co-exit" name="exit_code" required :error="errors.exit_code" hint="00 in most places, 011 in North America.">
          <input id="co-exit" v-model="form.exit_code" type="text" inputmode="numeric" class="input-field" maxlength="5">
        </FormField>
        <template v-if="!nanp">
          <FormField label="Before national numbers, dial" for="co-trunk" name="trunk_prefix" optional :error="errors.trunk_prefix" hint="Often 0. Leave it empty if numbers are dialled as they are.">
            <input id="co-trunk" v-model="form.trunk_prefix" type="text" inputmode="numeric" class="input-field" maxlength="3">
          </FormField>
          <FormField label="Digits in a national number" for="co-min" name="digits" required :error="errors.digits"
            :hint="`Shortest and longest${prefix ? `, without the ${prefix}` : ''}.`">
            <div class="range">
              <input id="co-min" v-model.number="form.min_digits" type="number" min="5" max="14" class="input-field" aria-label="Shortest">
              <span>to</span>
              <input v-model.number="form.max_digits" type="number" min="5" max="14" class="input-field" aria-label="Longest">
            </div>
          </FormField>
        </template>
        <FormField label="Example number" for="co-example" name="example" required full :error="errors.example">
          <input id="co-example" v-model="form.example" type="tel" class="input-field" :placeholder="code ? `+${code}…` : '+…'">
          <template #hint>
            <span v-if="dialled" role="status">Someone there dials <strong>{{ dialled }}</strong>, and it becomes <strong>{{ plain(form.example) }}</strong>. If that isn't right, change the settings above.</span>
            <span v-else>A real number there, with + first. It checks the settings above and is shown as an example in forms.</span>
          </template>
        </FormField>
      </FormSection>
    </template>

    <FormSection title="Emergency numbers" description="Calls to these are never blocked, take the emergency routes and alert the people you set.">
      <FormField :label="builtIn ? `As well as ${country.standard_emergency_numbers.join(' and ')}` : 'Numbers'" for="co-sos" name="emergency_numbers" full
        :required="!builtIn" :optional="builtIn" :error="errors.emergency_numbers"
        hint="With commas between them. They count only for tenants in this country, so another tenant can use the same digits for an extension.">
        <input id="co-sos" v-model="form.emergency_numbers" type="text" inputmode="tel" class="input-field">
      </FormField>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'
import { timeZones } from '@/composables/useTimeZones'
import { systemAPI } from '@/services/api'

const route = useRoute()
const router = useRouter()
const toast = inject('toast', null)
const isNew = computed(() => !route.params.code)
const country = ref(null)
const builtIns = ref([])
const builtIn = computed(() => !!country.value?.built_in)
const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
const saveError = ref('')
const form = ref({
  code: '', name: '', calling_code: '', exit_code: '00', trunk_prefix: '0', min_digits: 9, max_digits: 9,
  example: '', time_zone: '', ring_like: '', emergency_numbers: '112',
})

const plain = (n) => n.replace(/[\s().-]/g, '')
const code = computed(() => form.value.calling_code.trim().replace(/^\+/, ''))
const nanp = computed(() => code.value === '1')
const prefix = computed(() => (nanp.value ? '' : form.value.trunk_prefix.trim()))
const numbers = computed(() => form.value.emergency_numbers.split(/[\s,;]+/).filter(Boolean))
// The example as people there dial it, once it fits.
const dialled = computed(() => {
  const n = plain(form.value.example)
  if (!/^\d+$/.test(code.value) || !n.startsWith('+' + code.value)) return ''
  const national = n.slice(code.value.length + 1)
  const [min, max] = nanp.value ? [10, 10] : [form.value.min_digits, form.value.max_digits]
  return /^\d+$/.test(national) && national.length >= min && national.length <= max ? prefix.value + national : ''
})

const { dirty, markClean } = useUnsavedChanges(form)
const { errors, count: errorCount, validate } = useFormErrors(() => {
  const f = form.value
  const out = {
    emergency_numbers: numbers.value.some((n) => !/^\d{2,6}$/.test(n)) ? 'Each one has 2 to 6 digits.'
      : !builtIn.value && !numbers.value.length ? 'Enter at least one.' : '',
  }
  if (builtIn.value) return out
  const least = prefix.value ? 5 : 7
  return { ...out,
    name: f.name.trim() ? '' : 'Enter its name.',
    code: /^[a-z]{2}$/i.test(f.code.trim()) ? '' : 'Enter two letters.',
    time_zone: f.time_zone ? '' : 'Pick a time zone.',
    calling_code: /^[1-9]\d{0,2}$/.test(code.value) ? '' : 'Enter 1 to 3 digits.',
    exit_code: /^\d{2,5}$/.test(f.exit_code.trim()) ? '' : 'Enter 2 to 5 digits.',
    trunk_prefix: nanp.value || /^\d{0,3}$/.test(f.trunk_prefix.trim()) ? '' : 'Use up to 3 digits.',
    digits: nanp.value ? '' : !(f.min_digits >= least) ? `Use at least ${least}, so that extensions aren't taken for national numbers.`
      : !(f.max_digits >= f.min_digits) ? "The longest can't be shorter than the shortest." : '',
    example: dialled.value ? '' : `Enter a number that starts with +${code.value || '…'} and fits the settings above.`,
  }
})

onMounted(async () => {
  try {
    const all = (await systemAPI.listCountries()).data || []
    builtIns.value = all.filter((c) => c.built_in)
    if (!isNew.value) {
      country.value = all.find((c) => c.code === String(route.params.code).toUpperCase())
      if (!country.value) throw new Error("That country isn't in the list.")
      const c = country.value
      for (const k of Object.keys(form.value)) form.value[k] = c[k] ?? form.value[k]
      form.value.emergency_numbers = c.emergency_numbers.join(', ')
    }
    markClean()
  } catch (e) {
    loadError.value = e.message || "The country couldn't be loaded."
  } finally {
    loading.value = false
  }
})

async function save() {
  if (saving.value) return
  saveError.value = ''
  if (!validate()) return
  const body = builtIn.value ? { emergency_numbers: numbers.value } : { ...form.value, emergency_numbers: numbers.value }
  saving.value = true
  try {
    if (isNew.value) await systemAPI.createCountry(body)
    else await systemAPI.updateCountry(country.value.code, body)
    markClean()
    toast?.success(isNew.value ? 'Country added' : 'Country saved')
    router.push('/system/settings?section=countries')
  } catch (e) {
    saveError.value = e.message || "The country couldn't be saved."
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.range { display: flex; align-items: center; gap: 8px; }
.range input { flex: 1 1 0; min-width: 0; }
</style>
