<template>
  <FormPage
    :title="profile.profile_name ? `SIP Profile: ${profile.profile_name}` : 'SIP Profile'"
    subtitle="Where phones and trunks reach the phone system."
    back-to="/system/sip-profiles" back-label="SIP Profiles"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount" @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="sp-name" name="profile_name" required :error="errors.profile_name"
        :hint="builtIn ? 'A built-in profile keeps its name.' : ''">
        <input id="sp-name" v-model="profile.profile_name" class="input-field mono" :disabled="builtIn">
      </FormField>
      <FormField label="Display name" for="sp-alias" optional>
        <input id="sp-alias" v-model="profile.alias" class="input-field">
      </FormField>
      <FormField label="Used for" for="sp-usage" hint="Phones sign in with a password; trunks are let in by their access list.">
        <select id="sp-usage" v-model="profile.usage_type" class="input-field">
          <option value="mixed">Phones and trunks</option>
          <option value="internal">Phones</option>
          <option value="trunks">Trunks</option>
        </select>
      </FormField>
      <FormField label="Description" for="sp-description" optional>
        <input id="sp-description" v-model="profile.description" class="input-field">
      </FormField>
      <label class="form-check">
        <input v-model="profile.enabled" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">Enabled</span>
          <span class="form-check-desc">Turning it off stops it at once: its calls drop, and its phones and trunks go offline.</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="Addresses and codecs" description="The settings changed most. Clear one to turn it off and use the switch's default.">
      <FormField v-for="q in QUICK" :key="q.name" :label="q.label" :for="`sp-${q.name}`" :name="q.name" :full="q.full" :error="errors[q.name]" :hint="q.hint">
        <input :id="`sp-${q.name}`" :value="quick(q.name)" class="input-field mono" spellcheck="false" placeholder="Off" @input="setQuick(q.name, $event.target.value)">
      </FormField>
    </FormSection>

    <FormSection title="All settings" columns="1" :description="`${settings.filter((s) => s.enabled).length} of ${settings.length} are on. Only those are sent to the switch.`">
      <div class="settings-bar">
        <input v-model="search" type="search" class="input-field" placeholder="Find a setting" aria-label="Find a setting">
        <button type="button" class="form-add-btn" @click="addSetting">+ Add setting</button>
      </div>
      <div class="rows">
        <div v-for="s in shownSettings" :key="s.key" class="row" :class="{ off: !s.enabled }" :data-field="`setting-${s.key}`">
          <input v-model="s.enabled" type="checkbox" :aria-label="`${s.name || 'New setting'} is on`">
          <input v-model="s.name" class="input-field mono" spellcheck="false" placeholder="name" aria-label="Setting name">
          <input v-model="s.value" class="input-field mono row-value" spellcheck="false" placeholder="value" :aria-label="`Value of ${s.name || 'new setting'}`">
          <button type="button" class="row-remove" title="Remove" :aria-label="`Remove ${s.name || 'new setting'}`" @click="removeSetting(s)">×</button>
          <p v-if="errors[`setting-${s.key}`]" class="ff-error" role="alert">{{ errors[`setting-${s.key}`] }}</p>
        </div>
        <p v-if="!shownSettings.length" class="ff-hint">{{ search ? 'No setting matches.' : 'No settings.' }}</p>
      </div>
    </FormSection>

    <FormSection title="Domains" columns="1" description="&quot;all&quot; stands for every tenant's domain.">
      <div class="form-repeat">
        <div v-for="(d, i) in domains" :key="i" class="domain">
          <input v-model="d.domain_name" class="input-field mono" placeholder="all" :aria-label="`Domain ${i + 1}`">
          <label><input v-model="d.alias" type="checkbox"> Alias</label>
          <label><input v-model="d.parse" type="checkbox"> Parse</label>
          <button type="button" class="row-remove" title="Remove" :aria-label="`Remove domain ${i + 1}`" @click="domains.splice(i, 1)">×</button>
        </div>
        <div v-if="!domains.length" class="form-repeat-empty">No domains.</div>
        <button type="button" class="form-add-btn" @click="domains.push({ domain_name: '', alias: true, parse: true })">+ Add domain</button>
      </div>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { systemAPI } from '@/services/api'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()

const QUICK = [
  { name: 'sip-ip', label: 'SIP address' },
  { name: 'sip-port', label: 'SIP port' },
  { name: 'rtp-ip', label: 'Audio address' },
  { name: 'context', label: 'Context', hint: 'Where calls from this profile start.' },
  { name: 'ext-sip-ip', label: 'Public SIP address', hint: 'What phones and trunks outside the network are told.' },
  { name: 'ext-rtp-ip', label: 'Public audio address' },
  { name: 'inbound-codec-prefs', label: 'Codecs for calls in', full: true },
  { name: 'outbound-codec-prefs', label: 'Codecs for calls out', full: true },
]

const loading = ref(true)
const saving = ref(false)
const saveError = ref('')
const search = ref('')
const builtIn = ref(false)
const profile = ref({ profile_name: '', alias: '', description: '', usage_type: 'mixed', enabled: true })
// One list for both sections. A name can be there more than once: the
// switch reads every apply-candidate-acl, for example.
const settings = ref([]) // { key, name, value, enabled }
const domains = ref([])
let nextKey = 1

const quickRow = (name) => settings.value.find((s) => s.name === name && s.enabled) || settings.value.find((s) => s.name === name)
const quick = (name) => {
  const row = quickRow(name)
  return row?.enabled ? row.value : ''
}
const setQuick = (name, value) => {
  const row = quickRow(name)
  if (!value.trim()) {
    if (row) row.enabled = false
  } else if (row) Object.assign(row, { value, enabled: true })
  else settings.value.push({ key: nextKey++, name, value, enabled: true })
}

// A new row has no name yet, so it stays in view while searching.
const shownSettings = computed(() => {
  const q = search.value.trim().toLowerCase()
  return q ? settings.value.filter((s) => !s.name || s.name.toLowerCase().includes(q) || s.value.toLowerCase().includes(q)) : settings.value
})
const addSetting = () => settings.value.unshift({ key: nextKey++, name: '', value: '', enabled: true })
const removeSetting = (s) => { settings.value = settings.value.filter((x) => x.key !== s.key) }

const { dirty, markClean } = useUnsavedChanges(() => [profile.value, settings.value, domains.value])

const portError = (v) => (!v || v.startsWith('$') || (/^\d+$/.test(v) && Number(v) >= 1 && Number(v) <= 65535) ? '' : 'A port is a number from 1 to 65535.')
const { errors, count: errorCount, validate } = useFormErrors(() => ({
  profile_name: /^[A-Za-z0-9_.-]{1,64}$/.test(profile.value.profile_name) ? '' : 'Use letters, digits, _, - or . (at most 64).',
  'sip-port': portError(quick('sip-port').trim()),
  ...Object.fromEntries(settings.value.map((s) => [`setting-${s.key}`, !s.name.trim() && s.value.trim() ? 'Give the setting a name.' : ''])),
}))

const save = async () => {
  saveError.value = ''
  if (!validate()) {
    // An error on a row the search hides can't be seen.
    if (settings.value.some((s) => errors.value[`setting-${s.key}`])) search.value = ''
    return
  }
  saving.value = true
  try {
    const res = await systemAPI.updateSIPProfile(route.params.id, {
      ...profile.value,
      settings: settings.value.filter((s) => s.name.trim()).map((s) => ({ setting_name: s.name.trim(), setting_value: s.value, enabled: s.enabled })),
      domains: domains.value.filter((d) => d.domain_name.trim()).map((d) => ({ domain_name: d.domain_name.trim(), alias: d.alias, parse: d.parse })),
    })
    if (res._meta?.restart_required ?? res.data?.restart_required) {
      toast?.warning('Restart the profile to use the new settings. That drops its calls and registrations.', 'Saved')
    } else toast?.success('Saved and applied')
    markClean()
    router.push('/system/sip-profiles')
  } catch (e) {
    saveError.value = e.message || "Couldn't save the profile"
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    const { data: p } = await systemAPI.getSIPProfile(route.params.id)
    for (const k of Object.keys(profile.value)) if (p[k] !== undefined && p[k] !== null) profile.value[k] = p[k]
    builtIn.value = ['internal', 'external'].includes(p.profile_name)
    settings.value = (p.settings || []).map((s) => ({ key: nextKey++, name: s.setting_name, value: s.setting_value || '', enabled: s.enabled }))
      .sort((a, b) => a.name.localeCompare(b.name))
    domains.value = (p.domains || []).map((d) => ({ domain_name: d.domain_name, alias: d.alias, parse: d.parse }))
    markClean()
    loading.value = false
  } catch (e) {
    toast?.error(e.message || "Couldn't load the profile")
    router.replace('/system/sip-profiles')
  }
})
</script>

<style scoped>
.settings-bar { display: flex; gap: 8px; align-items: center; }
.settings-bar .input-field { flex: 1; min-width: 0; }
.settings-bar .form-add-btn { flex-shrink: 0; width: auto; }
.rows { display: flex; flex-direction: column; gap: 6px; }
.row { display: grid; grid-template-columns: 20px minmax(0, 1fr) minmax(0, 1fr) 34px; gap: 8px; align-items: center; }
.row.off .input-field { color: var(--text-muted); }
.row > input[type=checkbox] { margin: 0; accent-color: var(--primary-color); }
.row .ff-error { grid-column: 2 / -1; margin: 0; }
.ff-hint { margin: 0; }
.row-remove {
  width: 34px; height: 36px; border: 1px solid var(--border-color); border-radius: var(--radius-sm);
  background: var(--bg-card); color: var(--text-secondary); cursor: pointer;
}
.row-remove:hover { border-color: var(--status-bad); color: var(--status-bad); }
.domain { display: grid; grid-template-columns: minmax(0, 1fr) auto auto 34px; gap: 12px; align-items: center; }
.domain label { display: flex; align-items: center; gap: 6px; font-size: var(--text-sm); color: var(--text-primary); }
@media (max-width: 640px) {
  .row { grid-template-columns: 20px minmax(0, 1fr) 34px; padding-bottom: 8px; border-bottom: 1px solid var(--border-color); }
  .row-value { grid-column: 2; grid-row: 2; }
  .domain { grid-template-columns: auto auto 1fr 34px; }
  .domain > .input-field { grid-column: 1 / -1; }
  .domain .row-remove { grid-column: 4; }
}
</style>
