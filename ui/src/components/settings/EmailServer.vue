<template>
  <SectionForm :loading="loading" :load-error="loadError" :saving="saving" :saved="saved" :dirty="dirty"
    :error="error" :error-count="errorCount" @save="submit" @undo="undo" @retry="refresh">
    <FormSection title="Email server" :description="about">
      <p class="es-now" role="status">{{ now }}</p>

      <label class="form-check">
        <input v-model="form.on" type="checkbox" />
        <span class="form-check-text">
          <span class="form-check-title">{{ system ? 'Use the server below' : 'Use this tenant’s own server' }}</span>
          <span class="form-check-desc">{{ system
            ? 'Off, the server set where CallSign is installed is used, if there is one.'
            : 'It sends this tenant’s email while the system has no email server.' }}</span>
        </span>
      </label>

      <template v-if="form.on">
        <FormField label="Host" for="es-host" name="host" required :error="errors.host">
          <input id="es-host" v-model="form.host" class="input-field mono" placeholder="mail.example.com" autocapitalize="off" spellcheck="false" />
        </FormField>
        <FormField label="Port" for="es-port" name="port" optional :error="errors.port" :hint="`Empty uses ${usualPort}.`">
          <input id="es-port" v-model="form.port" class="input-field mono" inputmode="numeric" />
        </FormField>
        <FormField label="Encryption" for="es-enc" name="encryption" :error="errors.encryption" :hint="encryptionHint">
          <select id="es-enc" v-model="form.encryption" class="input-field">
            <option value="tls">STARTTLS (usual)</option>
            <option value="ssl">TLS from the start</option>
            <option value="none">None</option>
          </select>
        </FormField>
        <FormField label="From address" for="es-from" name="from" required :error="errors.from">
          <input id="es-from" v-model="form.from" type="email" class="input-field" placeholder="voicemail@example.com" />
        </FormField>
        <FormField v-if="system" label="From name" for="es-name" name="from_name" optional :error="errors.from_name" hint="Empty uses CallSign PBX.">
          <input id="es-name" v-model="form.from_name" class="input-field" />
        </FormField>
        <FormField label="Username" for="es-user" name="username" optional :error="errors.username" hint="Empty if the server needs no sign-in.">
          <input id="es-user" v-model="form.username" class="input-field" autocomplete="off" autocapitalize="off" spellcheck="false" />
        </FormField>
        <FormField v-if="form.username.trim()" label="Password" for="es-pass" name="password" :error="errors.password"
          :hint="passwordSet ? 'One is saved. Leave empty to keep it.' : ''">
          <input id="es-pass" v-model="form.password" type="password" class="input-field" autocomplete="new-password" />
        </FormField>
      </template>

      <div class="es-test">
        <button type="button" class="btn btn-secondary" :disabled="testing || dirty || !canTest" @click="test">
          {{ testing ? 'Sending…' : 'Send test email' }}
        </button>
        <span class="es-result" :class="{ bad: result?.bad }" role="status">{{ result?.text || (dirty ? 'Save first; the test uses the saved settings.' : '') }}</span>
      </div>
    </FormSection>
  </SectionForm>
</template>

<script setup>
// The mail server for the whole system (Global Settings) or for one tenant.
import { ref, computed, watch } from 'vue'
import SectionForm from './SectionForm.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useSectionForm } from '@/composables/useSectionForm'
import { systemAPI, tenantSettingsAPI } from '@/services/api'

const props = defineProps({ scope: { type: String, default: 'tenant' } })
const system = props.scope === 'system'

const passwordSet = ref(false)
const systemReady = ref(false) // tenant: the system's server sends its mail
const using = ref({ source: 'none' }) // system: the server in use

const shared = (d) => ({
  host: d.host || '', port: String(d.port || ''), encryption: d.encryption || 'tls', username: d.username || '', password: '',
})
function showSystem(res) {
  const d = res.data
  passwordSet.value = !!res._meta?.password_set
  using.value = res._meta?.using || { source: 'none' }
  return { ...shared(d), on: !!d.enabled, from: d.from_address || '', from_name: d.from_name || '' }
}
async function load() {
  if (system) return showSystem(await systemAPI.getEmail())
  const d = (await tenantSettingsAPI.getSmtp()).data
  passwordSet.value = !!d.password_set
  systemReady.value = !!d.system_ready
  return { ...shared(d), on: !!d.override, from: d.from_email || (d.username?.includes('@') ? d.username : '') }
}

const { form, loading, loadError, saving, saved, error, dirty, errors, errorCount, refresh, submit, undo } = useSectionForm({
  empty: { on: false, host: '', port: '', encryption: 'tls', username: '', password: '', from: '', ...(system ? { from_name: '' } : {}) },
  load,
  save: async (f) => {
    const { on, from, ...rest } = f
    if (system) return showSystem(await systemAPI.updateEmail({ ...rest, enabled: on, from_address: from }))
    await tenantSettingsAPI.updateSmtp({ ...rest, override: on, from_email: from })
    return load()
  },
  rules: (f) => (!f.on ? {} : {
    host: f.host.trim() ? '' : 'Enter the mail server’s name',
    port: !f.port.trim() || (/^\d+$/.test(f.port.trim()) && +f.port >= 1 && +f.port <= 65535) ? '' : 'A port is a number from 1 to 65535',
    encryption: f.encryption !== 'none' || !f.username.trim() || ['localhost', '127.0.0.1'].includes(f.host.trim()) ? '' : 'Signing in needs encryption. Choose one, or empty the username.',
    from: /^\S+@\S+$/.test(f.from.trim()) ? '' : 'Enter the email address mail comes from',
  }),
})

const about = system
  ? 'Sends password resets, sign-in notices, and every tenant’s voicemail, fax and missed-call email.'
  : 'Sends this tenant’s voicemail, fax and missed-call email.'
const now = computed(() => {
  if (system) {
    const u = using.value
    if (u.source === 'saved') return `In use: ${u.host}, from ${u.from}.`
    if (u.source === 'environment') return `In use: ${u.host}, from ${u.from}, set where CallSign is installed.`
    return 'No email server is set up, so only tenants with their own server can send email.'
  }
  if (systemReady.value) return 'The system’s email server sends this tenant’s email.'
  return stored.value ? 'This tenant’s own server sends its email.' : 'No email server is set up, so this tenant sends no email.'
})
// Whether the tenant's own server is saved and on (not just ticked).
const stored = ref(false)
watch([dirty, loading, form], () => { if (!dirty.value) stored.value = form.value.on })

const usualPort = computed(() => (form.value.encryption === 'ssl' ? 465 : 587))
const encryptionHint = computed(() => ({
  tls: 'Sending fails if the server doesn’t offer it.',
  ssl: 'Usually on port 465.',
  none: 'Mail travels unprotected, and the server can’t ask for a sign-in.',
}[form.value.encryption]))

const testing = ref(false)
const result = ref(null)
watch(dirty, (d) => { if (d) result.value = null })
const canTest = computed(() => (system ? using.value.source !== 'none' : !!(form.value.on && form.value.host)))
async function test() {
  testing.value = true
  result.value = null
  try {
    const d = (await (system ? systemAPI.testEmail() : tenantSettingsAPI.testSmtp())).data
    result.value = { text: [`Sent to ${d.recipient}.`, d.note].filter(Boolean).join(' ') }
  } catch (e) {
    result.value = { bad: true, text: e.message || 'Sending failed' }
  } finally {
    testing.value = false
  }
}
</script>

<style scoped>
.es-now { margin: 0; font-size: var(--text-sm); color: var(--text-primary); }
.es-test { display: flex; align-items: center; flex-wrap: wrap; gap: var(--spacing-3); }
.es-result { font-size: var(--text-sm); color: var(--text-muted); min-width: 0; overflow-wrap: anywhere; }
.es-result.bad { color: var(--status-bad); }
</style>
