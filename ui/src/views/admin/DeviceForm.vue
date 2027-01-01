<template>
  <FormPage
    :title="isNew ? 'New Device' : 'Edit Device'"
    :subtitle="isNew ? 'A desk phone, or any other SIP device.' : `MAC address ${showMac(form.mac)}`"
    back-to="/admin/devices" back-label="Devices"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Add Device' : 'Save Changes'" @save="save"
  >
    <template v-if="!isNew" #footer-actions>
      <button type="button" class="btn btn-danger-outline" :disabled="saving" @click="remove">Delete device</button>
    </template>

    <FormSection title="Details">
      <FormField label="MAC address" for="dev-mac" name="mac" required :error="errors.mac"
        :hint="isNew ? '12 letters and digits, usually on a sticker under the phone.' : 'To change it, delete this device and add the new one.'">
        <input id="dev-mac" v-model="form.mac" type="text" class="input-field mono" placeholder="00:15:65:12:34:56" spellcheck="false" autocomplete="off" :disabled="!isNew">
      </FormField>
      <FormField label="Name" for="dev-name" optional>
        <input id="dev-name" v-model="form.name" type="text" class="input-field" placeholder="Reception desk">
      </FormField>
      <FormField label="Model" for="dev-model" name="model" required :error="errors.model" :hint="modelHint">
        <select id="dev-model" v-model="form.model" class="input-field">
          <option value="" disabled>Choose a model…</option>
          <option v-if="form.model && form.model !== GENERIC && !models.some((m) => m.key === form.model)" :value="form.model">{{ modelLabel(form.model) }}</option>
          <option v-for="m in models" :key="m.key" :value="m.key">{{ m.label }}</option>
          <option :value="GENERIC">Other SIP device, set up by hand</option>
        </select>
      </FormField>
      <FormField label="Profile" for="dev-profile" optional>
        <select id="dev-profile" v-model="form.profile_id" class="input-field">
          <option :value="null">None</option>
          <option v-for="p in profiles" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
      </FormField>
      <FormField v-if="!generic" label="Template" for="dev-template" optional hint="The settings file the phone is given.">
        <select id="dev-template" v-model="form.template_id" class="input-field">
          <option :value="null">The profile's, or the usual one for the model</option>
          <option v-for="t in templates" :key="t.id" :value="t.id">{{ t.name }}</option>
        </select>
      </FormField>
      <FormField v-if="hasFullAccess()" label="Issued to" for="dev-user" optional hint="For your records only. What rings on this device is set by its lines.">
        <select id="dev-user" v-model="form.user_id" class="input-field">
          <option :value="null">Nobody (shared or spare)</option>
          <option v-for="u in users" :key="u.id" :value="u.id">{{ u.name }}</option>
        </select>
      </FormField>
      <FormField v-if="!generic" label="Ports" for="dev-ports" name="ports" optional :error="errors.ports"
        hint="For a gateway with phones plugged in to it: how many it has. Leave empty for a phone.">
        <input id="dev-ports" v-model.number="form.ports" type="number" min="1" max="500" class="input-field" placeholder="48">
      </FormField>
    </FormSection>

    <FormSection v-if="gateway" title="Ports"
      description="Which extension is on each port. The phone plugged in there rings and calls out as it. A port keeps its number whatever you change on the others.">
      <GatewayPorts v-model:lines="form.lines" :ports="form.ports" :extensions="extensions" :errors="errors" :signed-in="signedIn" @typed="typedPorts = $event" />
    </FormSection>

    <FormSection v-else title="Lines and keys"
      description="Each line puts an extension on this phone, and calls to it ring here. Several phones can have the same extension.">
      <label class="form-check">
        <input v-model="form.hot_desking" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">Allow hot desking</span>
          <span class="form-check-desc">
            Anyone can log in on this phone as their extension by dialling *50 and then their voicemail PIN. It then rings
            for them and calls out as them until they dial *51 or someone else logs in.
          </span>
        </span>
      </label>

      <div class="form-repeat">
        <div v-if="!form.lines.length" class="form-repeat-empty">No lines: this device is spare and nothing rings on it.</div>
        <div v-for="(line, i) in form.lines" :key="i" class="form-repeat-item" role="group" :aria-label="`Key ${i + 1}`">
          <div class="line-head">
            <strong>Key {{ i + 1 }}</strong>
            <span v-if="line.hot_desk" class="hot-desk" title="Logged in with *50; removed when they log out">Hot desk login</span>
            <button type="button" class="line-remove" :aria-label="`Remove key ${i + 1}`" title="Remove" @click="form.lines.splice(i, 1)">
              <TrashIcon class="icon-sm" />
            </button>
          </div>
          <div class="line-fields">
            <FormField label="What it does" :for="`line-${i}-type`">
              <select :id="`line-${i}-type`" v-model="line.line_type" class="input-field">
                <option value="line">Line: an extension rings here</option>
                <option value="shared">Shared line</option>
                <option value="blf">Busy lamp</option>
                <option value="speed_dial">Speed dial</option>
              </select>
            </FormField>
            <FormField v-if="isLine(line)" label="Extension" :for="`line-${i}-ext`" :name="`line-${i}`" :error="errors[`line-${i}`]">
              <select :id="`line-${i}-ext`" v-model="line.extension_id" class="input-field">
                <option :value="null">{{ form.lines.length === 1 ? 'None (spare device)' : 'Choose an extension…' }}</option>
                <option v-for="e in extensions" :key="e.id" :value="e.id">{{ e.extension }}{{ e.name ? ` (${e.name})` : '' }}</option>
              </select>
            </FormField>
            <PhoneKeyFields v-else :id="`line-${i}`" :line="line" :name="`line-${i}`" :error="errors[`line-${i}`]" />
            <FormField label="Label" :for="`line-${i}-label`" optional :hint="isLine(line) ? 'Shown on the phone. Leave empty for the extension\'s own name.' : 'Shown on the phone.'">
              <input :id="`line-${i}-label`" v-model="line.label" type="text" class="input-field">
            </FormField>
            <details v-if="isLine(line) && !generic" class="line-more" :open="!!line.config_additions">
              <summary>Extra settings for this line</summary>
              <AdditionsField :id="`line-${i}-add`" v-model="line.config_additions" each label="Extra settings" hint="For this line alone. They win over all the others." />
            </details>
          </div>
        </div>
        <button type="button" class="form-add-btn" @click="addLine">+ Add a line or key</button>
      </div>

      <div v-if="profileKeys.length" class="shared-keys">
        <h4>From the profile</h4>
        <ul>
          <li v-for="k in profileKeys" :key="k.number">
            <span class="shared-number">Key {{ k.number }}</span>
            <span>{{ describeKey(k) }}<template v-if="k.label"> ({{ k.label }})</template></span>
          </li>
        </ul>
        <p class="note">These come after the phone's own. <router-link :to="`/admin/device-profiles/${form.profile_id}`">Change them on the profile</router-link>.</p>
      </div>
    </FormSection>

    <FormSection title="Connection">
      <FormField label="Transport" for="dev-transport">
        <select id="dev-transport" v-model="form.sip_transport" class="input-field">
          <option value="udp">UDP</option>
          <option value="tcp">TCP</option>
          <option value="tls">TLS</option>
        </select>
      </FormField>
      <template v-if="generic">
        <p class="note">
          Set this device up by hand with the SIP username and password of the extension on its first line. The password is
          set on the extension's page. The choices below are for your records; nothing sends them to the device.
        </p>
        <CodecChoice v-model="form.codecs" />
        <label class="form-check">
          <input v-model="form.early_media" type="checkbox">
          <span class="form-check-text"><span class="form-check-title">Early media (183)</span></span>
        </label>
        <label class="form-check">
          <input v-model="form.encryption_enabled" type="checkbox">
          <span class="form-check-text"><span class="form-check-title">Encrypted audio (SRTP)</span></span>
        </label>
        <label class="form-check">
          <input v-model="form.t38_enabled" type="checkbox">
          <span class="form-check-text"><span class="form-check-title">T.38 fax</span></span>
        </label>
      </template>
      <template v-else>
        <div class="ff ff--full">
          <span class="ff-label">Provisioning address</span>
          <div class="copy-row">
            <code class="address">{{ provisionUrl }}</code>
            <button type="button" class="btn btn-secondary" @click="copy(provisionUrl)">Copy</button>
          </div>
          <p class="ff-hint">
            Enter it as the phone's provisioning server, or hand it out by DHCP option 66. It holds the tenant's provisioning
            secret, which is changed on the Provisioning page.
          </p>
        </div>
      </template>
    </FormSection>

    <FormSection v-if="!generic" title="Extra settings"
      description="Settings of your own, on top of the template and the profile's. An extension can add some too, on its Devices &amp; apps tab.">
      <AdditionsField id="dev-add" v-model="form.config_additions" label="For the whole device" />
      <AdditionsField id="dev-each" v-model="form.port_additions" each :label="gateway ? 'For each port' : 'For each line'"
        :hint="gateway ? 'Repeated for every port, the empty ones too.' : 'Repeated for every line.'" />
      <div>
        <button type="button" class="btn btn-secondary" :disabled="previewing" @click="showPreview">{{ previewing ? 'Making it…' : 'Preview the settings file' }}</button>
      </div>
    </FormSection>
    <ConfigPreview v-if="preview" :preview="preview" :gateway="gateway" @close="preview = null" />
  </FormPage>
</template>

<script setup>
import { hasFullAccess } from '@/services/access'
import { askFirst } from '@/composables/useAsk'
import { ref, computed, watch, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Trash2 as TrashIcon } from 'lucide-vue-next'
import { devicesAPI, deviceProfilesAPI, deviceTemplatesAPI, usersAPI, extensionsAPI, tenantSettingsAPI } from '@/services/api'
import FormPage from '@/components/forms/FormPage.vue'
import GatewayPorts from '@/components/devices/GatewayPorts.vue'
import AdditionsField from '@/components/devices/AdditionsField.vue'
import ConfigPreview from '@/components/devices/ConfigPreview.vue'
import { gatewayLines } from '@/services/gatewayPorts'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import CodecChoice from '@/components/forms/CodecChoice.vue'
import PhoneKeyFields from '@/components/devices/PhoneKeyFields.vue'
import { isLine, keyProblem, describeKey, keysFromProfile } from '@/services/phoneKeys'
import { useUnsavedChanges, useFormErrors, useRefusals } from '@/composables/useForm'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => route.params.id === 'new')

// A model is picked as "maker|model"; a device without a template is this.
const GENERIC = '|Generic SIP'

const loading = ref(true)
const saving = ref(false)
const saveError = ref('')
const profiles = ref([])
const templates = ref([])
const users = ref([])
const extensions = ref([])

const newLine = () => ({ line_type: 'line', label: '', extension_id: null, config_additions: '' })
const form = ref({
  mac: '',
  name: '',
  model: '',
  profile_id: null,
  template_id: null,
  user_id: null,
  hot_desking: false,
  sip_transport: 'udp',
  early_media: false,
  encryption_enabled: false,
  t38_enabled: false,
  codecs: ['PCMU', 'PCMA'],
  lines: [newLine()],
  ports: null,
  config_additions: '',
  port_additions: '',
})
const savedPorts = ref(0)
const typedPorts = ref({}) // on ports, what isn't an extension
const signedIn = ref(null)
const savedModel = ref('')

const generic = computed(() => form.value.model === GENERIC)
const gateway = computed(() => !generic.value && form.value.ports >= 1 && form.value.ports <= 500)
const modelLabel = (key) => key.split('|').filter(Boolean).join(' ')
// The phone models are the ones a template exists for.
const models = computed(() => {
  const seen = new Map()
  for (const t of templates.value) {
    if (!t.manufacturer && !t.model) continue
    const key = `${t.manufacturer || ''}|${t.model || ''}`
    if (!seen.has(key)) seen.set(key, { key, label: modelLabel(key) })
  }
  return [...seen.values()].sort((a, b) => a.label.localeCompare(b.label))
})
const modelHint = computed(() => {
  if (!models.value.length) return 'No phone models yet: they come from the device templates, which a system admin adds.'
  const f = form.value
  const known = generic.value || !f.model || models.value.some((m) => m.key === f.model)
  if (!known && !f.template_id && !f.profile_id) return "No template goes with this model, so the phone can't fetch its settings. Pick a model or a template from the list."
  return ''
})

const cleanMac = (mac) => mac.replace(/[:\-.\s]/g, '').toLowerCase()
const showMac = (mac) => cleanMac(mac || '').toUpperCase().replace(/(..)(?=.)/g, '$1:')

// What the profile adds after this phone's own keys.
const profileKeys = computed(() => {
  const f = form.value
  const p = profiles.value.find((x) => x.id === f.profile_id)
  const lines = f.lines.filter((l) => !isLine(l) || l.extension_id)
  const first = lines.find((l) => isLine(l) && l.enabled !== false)
  const own = extensions.value.find((e) => e.id === first?.extension_id)?.extension
  return p && !generic.value ? keysFromProfile(lines, p.keys, own) : []
})

// A phone's lines have no numbers of their own until they become ports.
watch(gateway, (on) => {
  if (on) form.value.lines = form.value.lines.filter((l) => isLine(l) && l.extension_id).map((l, i) => ({ ...l, line_number: l.line_number || i + 1 }))
  else if (!form.value.lines.length) form.value.lines = [newLine()]
})

const addLine = () => form.value.lines.push(newLine())

const { dirty, markClean } = useUnsavedChanges(form)
const { refuse, refusal } = useRefusals(form)
const { errors, count: errorCount, validate } = useFormErrors(() => {
  const f = form.value
  const out = {
    mac: !isNew.value ? '' : !f.mac.trim() ? 'Enter the MAC address'
      : !/^[0-9a-f]{12}$/.test(cleanMac(f.mac)) ? 'A MAC address is 12 characters, 0 to 9 and A to F'
      : refusal('mac'),
    model: f.model ? '' : 'Choose a model',
    ports: generic.value || !f.ports || gateway.value && Number.isInteger(f.ports) ? '' : 'A gateway has 1 to 500 ports',
  }
  if (gateway.value) {
    for (const [n, text] of Object.entries(typedPorts.value)) if (n <= f.ports) out[`port-${n}`] = `There is no extension ${text.trim()}`
    return out
  }
  f.lines.forEach((l, i) => {
    if (!isLine(l)) out[`line-${i}`] = keyProblem(l)
    // One line with no extension is a spare device.
    else out[`line-${i}`] = l.extension_id || f.lines.length === 1 ? '' : 'Choose an extension, or remove this key'
  })
  return out
})

const linesToSave = () => gateway.value ? gatewayLines(form.value.lines, form.value.ports) : form.value.lines
  .filter((l) => !isLine(l) || l.extension_id)
  .map((l, i) => ({ ...l, line_number: i + 1, enabled: l.enabled !== false }))

const formData = () => {
  const f = form.value
  return {
    name: f.name,
    profile_id: f.profile_id,
    template_id: f.template_id,
    user_id: f.user_id,
    hot_desking: f.hot_desking,
    sip_transport: f.sip_transport,
    early_media: f.early_media,
    encryption_enabled: f.encryption_enabled,
    t38_enabled: f.t38_enabled,
    supported_codecs: f.codecs.join(','),
    ports: gateway.value ? f.ports : 0,
    config_additions: f.config_additions,
    port_additions: f.port_additions,
  }
}

const preview = ref(null)
const previewing = ref(false)
const showPreview = async () => {
  saveError.value = ''
  if (!validate()) return
  previewing.value = true
  const [manufacturer, model] = form.value.model.split('|')
  try {
    preview.value = (await devicesAPI.preview({ ...formData(), manufacturer, model, mac: cleanMac(form.value.mac), lines: linesToSave() })).data
  } catch (e) {
    toast?.error(e.message || "Couldn't make the settings file")
  } finally {
    previewing.value = false
  }
}

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  const f = form.value
  const data = formData()
  if (f.model !== savedModel.value) {
    const [manufacturer, model] = f.model.split('|')
    Object.assign(data, { manufacturer, model, device_type: generic.value ? 'generic_sip' : 'provisioned' })
  }
  try {
    if (isNew.value) {
      await devicesAPI.create({ ...data, mac: cleanMac(f.mac), lines: linesToSave() })
    } else {
      const update = () => devicesAPI.update(route.params.id, data)
      const updateLines = () => devicesAPI.updateLines(route.params.id, linesToSave())
      // Ports that go must be empty first, and new ones exist first.
      const fewer = data.ports > 0 && (!savedPorts.value || data.ports < savedPorts.value)
      for (const step of fewer ? [updateLines, update] : [update, updateLines]) await step()
    }
    toast?.success(isNew.value ? 'Device added' : 'Device saved')
    markClean()
    router.push('/admin/devices')
  } catch (e) {
    if (/MAC address already exists/.test(e.message || '')) {
      refuse('mac', 'Another device has that MAC address')
      validate()
    } else {
      saveError.value = e.message || "Couldn't save the device"
    }
  } finally {
    saving.value = false
  }
}

const remove = async () => {
  if (!(await askFirst(`Delete ${form.value.name || showMac(form.value.mac)}? This can't be undone.`, 'Delete'))) return
  try {
    await devicesAPI.delete(route.params.id)
    toast?.success('Device deleted')
    markClean()
    router.push('/admin/devices')
  } catch (e) {
    saveError.value = e.message || "Couldn't delete the device"
  }
}

// The tenant's provisioning address: its id and secret, shared by every
// phone. TenantProvisioning shows the same one.
const provisioning = ref({ uuid: '', secret: '' })
const provisionUrl = computed(() => {
  const { uuid, secret } = provisioning.value
  return `${window.location.origin}/api/provision/${uuid || '{tenant}'}/${secret || '{secret}'}/${cleanMac(form.value.mac) || '{MAC}'}.cfg`
})
const copy = async (text) => {
  try {
    await navigator.clipboard.writeText(text)
    toast?.success('Copied')
  } catch {
    toast?.error("Couldn't copy it. Select the address and copy it yourself")
  }
}

const loadLists = async () => {
  const rows = (r) => (r.status === 'fulfilled' ? r.value.data?.data || r.value.data || [] : [])
  const [p, t, u, e, s] = await Promise.allSettled([
    deviceProfilesAPI.list(), deviceTemplatesAPI.list(), hasFullAccess() ? usersAPI.list() : { data: [] }, extensionsAPI.list(), tenantSettingsAPI.get(),
  ])
  profiles.value = rows(p)
  templates.value = rows(t)
  users.value = rows(u).map((x) => ({
    id: x.id,
    name: `${[x.first_name, x.last_name].filter(Boolean).join(' ') || x.username || x.email}${x.extension ? ` (${x.extension})` : ''}`,
  }))
  extensions.value = rows(e).map((x) => ({
    id: x.id,
    extension: x.extension,
    name: x.user ? [x.user.first_name, x.user.last_name].filter(Boolean).join(' ') : (x.effective_caller_id_name || x.description || ''),
  }))
  if (s.status === 'fulfilled') {
    const d = s.value.data?.data || s.value.data || {}
    provisioning.value = { uuid: d.uuid || '', secret: d.provisioning_secret || '' }
  }
}

const loadDevice = async () => {
  const res = await devicesAPI.get(route.params.id)
  const d = res.data?.data || res.data
  savedPorts.value = d.ports || 0
  if (d.ports) {
    devicesAPI.status().then((r) => { if (r._meta?.live !== false) signedIn.value = r.data?.[d.id]?.signed_in || [] }).catch(() => {})
  }
  savedModel.value = `${d.manufacturer || ''}|${d.model || ''}`
  form.value = {
    mac: d.mac || '',
    name: d.name || '',
    model: savedModel.value === '|' ? '' : savedModel.value,
    profile_id: d.profile_id || null,
    template_id: d.template_id || null,
    user_id: d.user_id || null,
    hot_desking: !!d.hot_desking,
    sip_transport: d.sip_transport || 'udp',
    early_media: !!d.early_media,
    encryption_enabled: !!d.encryption_enabled,
    t38_enabled: !!d.t38_enabled,
    codecs: d.supported_codecs ? d.supported_codecs.split(',').map((c) => c.trim()).filter(Boolean) : [],
    lines: (d.lines || []).slice().sort((a, b) => a.line_number - b.line_number)
      .map((l) => ({ ...l, line_type: l.line_type || 'line', extension_id: l.extension_id || null, config_additions: l.config_additions || '' })),
    ports: d.ports || null,
    config_additions: d.config_additions || '',
    port_additions: d.port_additions || '',
  }
  markClean()
}

onMounted(async () => {
  try {
    await Promise.all([loadLists(), isNew.value ? null : loadDevice()])
    loading.value = false
  } catch (e) {
    toast?.error(e.message || "Couldn't load the device")
    router.replace('/admin/devices')
  }
})
</script>

<style scoped>
.icon-sm { width: 16px; height: 16px; }
.note { margin: 0; font-size: var(--text-sm); color: var(--text-muted); line-height: 1.45; }
.line-head { display: flex; align-items: center; gap: 8px; margin-bottom: 12px; font-size: var(--text-sm); }
.line-remove { margin-left: auto; padding: 4px; border: none; background: none; color: var(--text-muted); cursor: pointer; line-height: 0; }
.line-remove:hover { color: var(--status-bad); }
.hot-desk { font-size: var(--text-xs); font-weight: 600; padding: 2px 8px; border-radius: 999px; background: var(--primary-light); color: var(--primary-color); }
.shared-keys { grid-column: 1 / -1; font-size: var(--text-sm); }
.shared-keys h4 { margin: 0 0 8px; font-size: var(--text-sm); font-weight: 600; }
.shared-keys ul { list-style: none; margin: 0 0 8px; padding: 0; }
.shared-keys li { display: flex; gap: 12px; padding: 6px 0; border-bottom: 1px solid var(--border-color); overflow-wrap: anywhere; }
.shared-number { flex: 0 0 56px; color: var(--text-muted); }
.line-fields { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: var(--spacing-4) var(--spacing-5); }
.line-more { grid-column: 1 / -1; font-size: var(--text-sm); }
.line-more > summary { cursor: pointer; color: var(--primary-color); width: fit-content; }
.line-more[open] > summary { margin-bottom: 12px; }
.copy-row { display: flex; gap: 8px; align-items: center; }
.address {
  flex: 1; min-width: 0; overflow-x: auto; white-space: nowrap; padding: 9px 11px;
  background: var(--bg-hover); border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: var(--text-xs);
}
@media (max-width: 640px) { .line-fields { grid-template-columns: minmax(0, 1fr); } }
</style>
