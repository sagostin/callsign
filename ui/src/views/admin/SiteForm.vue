<template>
  <FormPage
    :title="isNew ? 'New site' : form.name || 'Site'" back-to="/admin/sites" back-label="Sites"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Create site' : 'Save changes'" @save="save"
  >
    <FormSection title="Details">
      <FormField label="Name" for="site-name" name="name" required :error="errors.name">
        <input id="site-name" v-model="form.name" class="input-field" maxlength="80" placeholder="Denver">
      </FormField>
      <FormField label="Time zone" for="site-tz" hint="For its people's own call rules, wake-up calls and messages.">
        <select id="site-tz" v-model="form.timezone" class="input-field">
          <option value="">The tenant's{{ tenantZone ? ` (${tenantZone})` : '' }}</option>
          <option v-if="form.timezone && !timeZones.includes(form.timezone)" :value="form.timezone">{{ form.timezone }}</option>
          <option v-for="z in timeZones" :key="z" :value="z">{{ z }}</option>
        </select>
      </FormField>
    </FormSection>

    <FormSection title="Calling out" description="An extension or its profile can have its own caller ID, which is used first.">
      <FormField label="Main number" for="site-number" hint="Shown to the people they call.">
        <input id="site-number" v-model="form.caller_id_number" class="input-field" inputmode="tel" list="site-numbers" :placeholder="fallback ? `Tenant fallback: ${fallback}` : `e.g. ${locale.example}`">
        <datalist id="site-numbers"><option v-for="n in numbers" :key="n.id" :value="n.destination_number">{{ n.description || '' }}</option></datalist>
      </FormField>
      <FormField label="Name shown" for="site-cid-name" optional>
        <input id="site-cid-name" v-model="form.caller_id_name" class="input-field" maxlength="64">
      </FormField>
    </FormSection>

    <FormSection title="Emergency calls" columns="1">
      <FormField label="Address" for="site-location" hint="Where its people are, unless they have a location of their own.">
        <select id="site-location" v-model="form.location_id" class="input-field">
          <option :value="0">Default location{{ defaultPlace ? ` (${placeText(defaultPlace)})` : '' }}</option>
          <option v-for="l in locations" :key="l.id" :value="l.id">{{ placeText(l) }}</option>
        </select>
      </FormField>
      <p v-if="noAddress" class="form-error" role="alert">This location has no street address. <router-link to="/admin/locations">Add one under Locations</router-link></p>
      <p v-else-if="!locations.length" class="ff-hint">You have no locations. <router-link to="/admin/locations">Add the office's address</router-link></p>
    </FormSection>

    <FormSection title="Audio" columns="1">
      <InheritedSettings hide-groups scope="site" :settings="settings.settings.value" :busy="saving" @set="settings.set" />
    </FormSection>

    <FormSection v-if="managePeople" title="People" columns="1">
      <div class="people-head">
        <input v-model="search" type="search" class="input-field" placeholder="Name or number" aria-label="Find people">
        <button type="button" class="btn-link" :disabled="!found.length" @click="toggleAll">{{ allChosen ? 'Clear' : 'Choose' }} {{ search.trim() ? 'these' : 'all' }} {{ found.length }}</button>
      </div>
      <ul class="people" aria-label="People">
        <li v-for="p in found" :key="p.id">
          <label><input v-model="form.extension_ids" type="checkbox" :value="p.id"><span class="num">{{ p.extension }}</span><span class="who">{{ p.name }}</span><span v-if="otherSite(p)" class="other">{{ form.extension_ids.includes(p.id) ? 'Moves from' : 'In' }} {{ otherSite(p) }}</span></label>
        </li>
        <li v-if="!found.length" class="none">{{ people.length ? 'Nobody matches' : 'No extensions yet' }}</li>
      </ul>
      <p class="ff-hint">{{ form.extension_ids.length === 1 ? '1 person' : `${form.extension_ids.length} people` }} at this site</p>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { extensionsAPI, locationAPI, numbersAPI, sitesAPI, tenantSettingsAPI } from '@/services/api'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import InheritedSettings from '@/components/settings/InheritedSettings.vue'
import { useFormErrors, useUnsavedChanges } from '@/composables/useForm'
import { useInheritedSettings } from '@/composables/useInheritedSettings'
import { timeZones } from '@/composables/useTimeZones'
import { loadLocale, useLocale } from '@/services/locale'
import { can } from '@/services/access'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const locale = useLocale()
const isNew = computed(() => !route.params.id)
const managePeople = can('extensions', 'manage')
const loading = ref(true)
const saving = ref(false)
const saveError = ref('')
const tenantZone = ref('')
const fallback = ref('')
const numbers = ref([])
const locations = ref([])
const people = ref([])
const sites = ref([])
const search = ref('')
const form = ref({ name: '', timezone: '', caller_id_number: '', caller_id_name: '', location_id: 0, extension_ids: [] })

let loaded = null // the site as it came
const settings = useInheritedSettings(async () => loaded._meta.settings, null, toast)
const { dirty, markClean } = useUnsavedChanges(() => ({ ...form.value, extension_ids: [...form.value.extension_ids].sort(), settings: settings.dirty.value ? settings.changes() : {} }))
const { errors, count: errorCount, validate } = useFormErrors(() => ({ name: form.value.name.trim() ? '' : 'Enter a name.' }))

const addressOf = (l) => [l.address1, l.city].filter((x) => x?.trim()).join(', ')
const placeText = (l) => (addressOf(l) ? `${l.name}, ${addressOf(l)}` : l.name)
const defaultPlace = computed(() => locations.value.find((l) => l.is_default))
const noAddress = computed(() => {
  const l = locations.value.find((x) => x.id === form.value.location_id)
  return !!l && !l.address1?.trim()
})

const found = computed(() => {
  const q = search.value.trim().toLowerCase()
  return people.value.filter((p) => !q || p.extension.includes(q) || p.name.toLowerCase().includes(q))
})
const allChosen = computed(() => found.value.length > 0 && found.value.every((p) => form.value.extension_ids.includes(p.id)))
function toggleAll() {
  const ids = found.value.map((p) => p.id)
  const rest = form.value.extension_ids.filter((id) => !ids.includes(id))
  form.value.extension_ids = allChosen.value ? rest : [...rest, ...ids]
}
const otherSite = (p) => (p.site && p.site !== Number(route.params.id) ? sites.value.find((s) => s.id === p.site)?.name : '')

async function save() {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  try {
    const { extension_ids, ...data } = form.value
    for (const [id, value] of Object.entries(settings.changes())) data[id.split('.')[1]] = value
    if (managePeople) data.extension_ids = extension_ids
    if (isNew.value) await sitesAPI.create(data)
    else await sitesAPI.update(route.params.id, data)
    toast?.success(`${data.name.trim()} ${isNew.value ? 'created' : 'saved'}`)
    settings.undo()
    markClean()
    router.push('/admin/sites')
  } catch (e) {
    saveError.value = e.message || "Couldn't save the site"
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try {
    const list = (r) => (r.status === 'fulfilled' ? r.value.data?.data || r.value.data || [] : [])
    const [site, places, nums, tenant, exts, all, zone] = await Promise.allSettled([
      sitesAPI.get(route.params.id || 0), locationAPI.list(), numbersAPI.list(), tenantSettingsAPI.get(), extensionsAPI.list(), sitesAPI.list(), loadLocale(),
    ])
    if (site.status === 'rejected') throw site.reason
    loaded = site.value
    locations.value = list(places)
    numbers.value = list(nums).filter((n) => n.destination_number)
    sites.value = list(all)
    fallback.value = tenant.value?.data?.settings?.fallback_caller_id || ''
    tenantZone.value = zone.value?.timezone || ''
    people.value = list(exts).map((e) => ({ id: e.id, extension: e.extension, name: e.effective_caller_id_name || '', site: e.site_id || null }))
      .sort((a, b) => a.extension.localeCompare(b.extension, undefined, { numeric: true }))
    await settings.refresh()
    const s = loaded.data
    form.value = { name: s.name, timezone: s.timezone, caller_id_number: s.caller_id_number, caller_id_name: s.caller_id_name, location_id: s.location_id || 0, extension_ids: loaded._meta.extension_ids }
    markClean()
  } catch (e) {
    toast?.error(e.message || "Couldn't load the site")
    router.replace('/admin/sites')
  } finally {
    loading.value = false
  }
})
</script>

<style scoped>
.people-head { display: flex; align-items: center; gap: 16px; }
.people-head .input-field { flex: 1; min-width: 0; max-width: 320px; }
.people { max-height: 320px; margin: 0; padding: 0; overflow-y: auto; list-style: none; border: 1px solid var(--border-color); border-radius: var(--radius-sm); }
.people li + li { border-top: 1px solid var(--border-color); }
.people label { display: flex; align-items: center; gap: 12px; padding: 8px 12px; font-size: var(--text-sm); cursor: pointer; }
.people label:hover { background: var(--bg-app); }
.num { min-width: 48px; font-variant-numeric: tabular-nums; }
.who { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.other { color: var(--text-muted); font-size: var(--text-xs); }
.none { padding: 12px; color: var(--text-muted); font-size: var(--text-sm); }
</style>
