<template>
  <SectionForm :loading="loading" :load-error="loadError" :saving="saving" :saved="saved" :dirty="dirty"
    :error="error" :error-count="errorCount" @save="submit" @undo="undo" @retry="refresh">
    <FormSection title="General">
      <FormField label="Name" for="tg-name" name="name" required :error="errors.name">
        <input id="tg-name" v-model="form.name" class="input-field" />
      </FormField>
      <FormField label="SIP domain" for="tg-domain" name="domain" :required="canMove" :error="errors.domain"
        :hint="domainHint">
        <input id="tg-domain" v-model="form.domain" class="input-field mono" :readonly="!canMove" autocapitalize="off" spellcheck="false" />
      </FormField>
      <FormField label="Time zone" for="tg-tz" name="timezone" :error="errors.timezone"
        hint="Opening hours follow it, unless a time condition has its own.">
        <select id="tg-tz" v-model="form.timezone" class="input-field">
          <option value="">Not set (UTC)</option>
          <option v-if="form.timezone && !timeZones.includes(form.timezone)" :value="form.timezone">{{ form.timezone }}</option>
          <option v-for="z in timeZones" :key="z" :value="z">{{ z.replace(/_/g, ' ') }}</option>
        </select>
      </FormField>
      <FormField label="Country" for="tg-country" name="country" :error="errors.country" :hint="countryHint">
        <select id="tg-country" v-model="form.country" class="input-field">
          <option v-for="c in countries" :key="c.code" :value="c.code">{{ c.name }} (+{{ c.calling_code }})</option>
        </select>
      </FormField>
      <FormField label="Fallback caller ID" for="tg-cid" name="fallback_caller_id" optional :error="errors.fallback_caller_id"
        hint="Shown on outside and emergency calls when nothing closer sets one, such as the extension or its profile.">
        <input id="tg-cid" v-model="form.fallback_caller_id" class="input-field mono" inputmode="tel" />
      </FormField>
    </FormSection>
  </SectionForm>
</template>

<script setup>
import { ref, computed } from 'vue'
import SectionForm from './SectionForm.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useSectionForm } from '@/composables/useSectionForm'
import { timeZones } from '@/composables/useTimeZones'
import { tenantSettingsAPI } from '@/services/api'
import { forgetLocale } from '@/services/locale'
import { useAuth } from '@/services/auth'

const canMove = useAuth().permissions.isSystemAdmin()
const countries = ref([])
const savedDomain = ref('')

async function load() {
  const d = (await tenantSettingsAPI.get()).data
  countries.value = d.countries || []
  savedDomain.value = d.domain || ''
  const s = d.settings || {}
  return {
    name: d.name || '', domain: d.domain || '', timezone: s.timezone || '',
    country: s.country || '', fallback_caller_id: s.fallback_caller_id || '',
  }
}

const { form, loading, loadError, saving, saved, error, dirty, errors, errorCount, refresh, submit, undo } = useSectionForm({
  empty: { name: '', domain: '', timezone: '', country: '', fallback_caller_id: '' },
  load,
  save: async (f) => {
    const { domain, ...rest } = f
    await tenantSettingsAPI.update(canMove ? f : rest)
    forgetLocale()
    return load()
  },
  rules: (f) => ({
    name: f.name.trim() ? '' : 'Enter a name',
    domain: !canMove || f.domain.trim() ? '' : 'Enter a domain',
    fallback_caller_id: /^\+?\d*$/.test(f.fallback_caller_id.trim()) ? '' : 'Use digits, with + first if you like',
  }),
})

const domainHint = computed(() => {
  if (!canMove) return 'Phones sign in with it. Only your provider can change it.'
  if (form.value.domain.trim() !== savedDomain.value) return 'Every phone and app must sign in again with the new domain.'
  return 'Phones and apps sign in with it.'
})
const countryHint = computed(() => {
  const c = countries.value.find((x) => x.code === form.value.country)
  if (!c) return 'How people here dial outside numbers.'
  const numbers = c.calling_code === '1' ? 'Numbers' : 'National numbers'
  return `${numbers} dialed here become +${c.calling_code}…, and ${c.exit_code} dials abroad.`
})
</script>
