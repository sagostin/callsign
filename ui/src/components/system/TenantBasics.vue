<template>
  <SectionForm :loading="loading" :load-error="loadError" :saving="saving" :saved="saved" :dirty="dirty"
    :error="error" :error-count="errorCount" @save="submit" @undo="undo" @retry="refresh">
    <FormSection title="General">
      <FormField label="Name" for="tb-name" name="name" required :error="errors.name">
        <input id="tb-name" v-model="form.name" class="input-field" />
      </FormField>
      <FormField label="SIP domain" for="tb-domain" name="domain" required :error="errors.domain" :hint="domainHint">
        <input id="tb-domain" v-model="form.domain" class="input-field mono" autocapitalize="off" spellcheck="false" />
      </FormField>
      <FormField label="Plan" for="tb-plan" name="profile_id" :error="errors.profile_id" hint="Sets its limits, features and defaults.">
        <select id="tb-plan" v-model="form.profile_id" class="input-field">
          <option :value="null">None: no limits, system defaults</option>
          <option v-for="p in plans" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
      </FormField>
      <FormField label="Notes" for="tb-notes" name="description" optional hint="Not shown to the tenant's users.">
        <input id="tb-notes" v-model="form.description" class="input-field" />
      </FormField>
      <label class="form-check">
        <input v-model="form.enabled" type="checkbox" />
        <span class="form-check-text">
          <span class="form-check-title">Active</span>
          <span class="form-check-desc">Off, nobody can sign in to its pages, calls to its numbers are refused, and its phones can only call each other and emergency numbers. Calls already in progress go on.</span>
        </span>
      </label>
      <p v-if="servers.length" class="tb-note">It lives on <strong>{{ home }}</strong>: its phones, calls and files are there, and its SIP domain has to point at that server.</p>
      <p class="tb-note">Its time zone, country, fallback caller ID and email server are in
        <router-link :to="`/t/${tenantId}/admin/settings`">Tenant Settings</router-link>.</p>
    </FormSection>
  </SectionForm>
</template>

<script setup>
import { ref, computed } from 'vue'
import SectionForm from '@/components/settings/SectionForm.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useSectionForm } from '@/composables/useSectionForm'
import { useServers } from '@/composables/useServers'
import { systemAPI } from '@/services/api'

const props = defineProps({ tenantId: { type: [String, Number], required: true } })
const emit = defineEmits(['loaded'])
const plans = ref([])
const savedDomain = ref('')
const home = ref('') // its server, when several share the load
const { servers, loadServers } = useServers()
loadServers()

function show(t) {
  emit('loaded', t)
  savedDomain.value = t.domain
  home.value = t.server
  return { name: t.name, domain: t.domain, description: t.description || '', profile_id: t.profile_id || null, enabled: !!t.enabled }
}
const { form, loading, loadError, saving, saved, error, dirty, errors, errorCount, refresh, submit, undo } = useSectionForm({
  empty: { name: '', domain: '', description: '', profile_id: null, enabled: true },
  load: async () => {
    const [t, p] = await Promise.all([systemAPI.getTenant(props.tenantId), systemAPI.listProfiles()])
    plans.value = p.data || []
    return show(t.data)
  },
  save: async (f) => {
    await systemAPI.updateTenant(props.tenantId, f)
    return show((await systemAPI.getTenant(props.tenantId)).data)
  },
  rules: (f) => ({ name: f.name.trim() ? '' : 'Enter a name', domain: f.domain.trim() ? '' : 'Enter a domain' }),
})
const domainHint = computed(() => (form.value.domain.trim() === savedDomain.value
  ? 'Phones and apps sign in with it.'
  : 'Every phone and app must sign in again with the new domain.'))
</script>

<style scoped>
.tb-note { margin: 0; font-size: var(--text-sm); color: var(--text-muted); }
</style>
