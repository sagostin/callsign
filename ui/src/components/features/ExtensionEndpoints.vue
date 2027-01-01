<template>
  <div class="endpoints">
    <p class="intro">
      Calls to {{ data?.extension || 'this extension' }} ring everything below at the same time.
      A device can carry lines for several extensions, so one phone can serve several people.
    </p>

    <div v-if="loading" class="muted">Loading…</div>
    <template v-else-if="data">
      <p v-if="!data.live" class="warn">FreeSWITCH isn't connected, so registration status isn't shown.</p>

      <!-- Desk phones and devices -->
      <section>
        <div class="section-head">
          <h3><PhoneIcon class="icon" /> Desk phones</h3>
          <button class="btn-secondary small" @click="openAdd">+ Add to a device</button>
        </div>

        <ul class="rows">
          <li v-for="d in data.devices" :key="'l' + d.device_line_id" class="row">
            <span class="dot" :class="{ on: d.registered }" :title="d.registered ? 'Registered' : 'Not registered'"></span>
            <div class="main">
              <router-link :to="{ name: 'DeviceForm', params: { id: d.device_id } }" class="name">{{ d.device_name || d.mac }}</router-link>
              <span class="sub">
                {{ d.ports ? 'Port' : 'Line' }} {{ d.line_number }}<template v-if="d.label"> · “{{ d.label }}”</template>
                <template v-if="d.model"> · {{ d.model }}</template>
                <template v-if="d.other_lines"> · shared with {{ d.other_lines }} other line{{ d.other_lines === 1 ? '' : 's' }}</template>
              </span>
            </div>
            <span class="state">{{ d.registered ? d.network_ip : 'Offline' }}</span>
            <span class="row-tools">
              <button v-if="manage" type="button" class="btn-link" :aria-expanded="!!edits[d.device_line_id]" @click="toggleEdit(d)">Settings</button>
              <button class="btn-link text-bad" @click="removeLine(d)">Remove</button>
            </span>
            <div v-if="edits[d.device_line_id]" class="edit cs-form">
              <FormField v-if="d.ports" label="Port" :for="`ee-port-${d.device_line_id}`" :hint="`1 to ${d.ports}`">
                <input :id="`ee-port-${d.device_line_id}`" v-model.number="edits[d.device_line_id].port" type="number" min="1" :max="d.ports" class="input-field port">
              </FormField>
              <AdditionsField :id="`ee-add-${d.device_line_id}`" v-model="edits[d.device_line_id].config_additions" each
                :label="`Extra settings on ${d.device_name || d.mac}`" :hint="`For this ${d.ports ? 'port' : 'line'} alone. They win over all the others.`" />
              <div><button type="button" class="btn-primary" :disabled="saving" @click="saveEdit(d)">Save</button></div>
            </div>
          </li>
          <li v-for="(r, i) in data.direct" :key="'r' + i" class="row">
            <span class="dot on" title="Registered"></span>
            <div class="main">
              <span class="name">Phone signed in as {{ data.extension }}</span>
              <span class="sub">{{ r.agent || 'SIP device' }} · set up by hand with the extension's own SIP login</span>
            </div>
            <span class="state">{{ r.network_ip }}</span>
            <span></span>
          </li>
          <li v-if="!data.devices.length && !data.direct.length" class="empty">
            No desk phones. Add this extension to a device, or sign a phone in with the extension's SIP login.
          </li>
        </ul>
      </section>

      <!-- Settings it adds to devices by type -->
      <section v-if="manage">
        <div class="section-head">
          <h3><SlidersIcon class="icon" /> Extra settings by device type</h3>
          <button type="button" class="btn-secondary small" @click="configs.push({ type: '', additions: '' })">+ Add a type</button>
        </div>
        <p class="muted">These follow {{ data.extension }} to any device of the type it's put on, and apply to its port or line there. An exact model wins over its maker.</p>
        <div v-for="(c, i) in configs" :key="i" class="config cs-form">
          <FormField label="Device type" :for="`ee-type-${i}`">
            <select :id="`ee-type-${i}`" v-model="c.type" class="input-field">
              <option value="">Any device</option>
              <option v-for="t in typeChoices(c.type)" :key="t.value" :value="t.value">{{ t.label }}</option>
            </select>
          </FormField>
          <AdditionsField :id="`ee-config-${i}`" v-model="c.additions" each label="Extra settings" />
          <div><button type="button" class="btn-link text-bad" @click="configs.splice(i, 1)">Remove this type</button></div>
        </div>
        <div v-if="configsChanged"><button type="button" class="btn-primary" :disabled="saving" @click="saveConfigs">Save</button></div>
      </section>

      <!-- Softphones and apps -->
      <section>
        <div class="section-head">
          <h3><MonitorIcon class="icon" /> Softphones and apps</h3>
          <div class="allow">
            <label class="switch" :class="{ disabled: !data.softphone.module_enabled }">
              <input type="checkbox" v-model="allowed" :disabled="!data.softphone.module_enabled || saving" />
              <span>Allowed</span>
            </label>
            <button v-if="allowed !== data.softphone.extension_enabled" type="button" class="btn-primary" :disabled="saving" @click="saveSoftphone">Save</button>
          </div>
        </div>

        <p v-if="!data.softphone.module_enabled" class="muted">
          Softphones and apps are turned off for this tenant (Tenant Settings → Modules).
        </p>
        <p v-else-if="!data.softphone.extension_enabled" class="muted">
          This extension can't sign in to the softphone or apps. Its desk phones still ring.
        </p>
        <ul v-else class="rows">
          <li v-for="a in data.apps" :key="a.client_registration_id" class="row">
            <span class="dot" :class="{ on: a.registered }"></span>
            <div class="main">
              <span class="name">
                <SmartphoneIcon v-if="a.kind === 'mobile'" class="icon-sm" /><MonitorIcon v-else class="icon-sm" />
                {{ a.label }}
              </span>
              <span class="sub">{{ a.kind === 'mobile' ? 'Mobile app' : 'Softphone' }}</span>
            </div>
            <span class="state">{{ a.registered ? a.network_ip : 'Signed out' }}</span>
            <span></span>
          </li>
          <li v-if="!data.apps.length" class="empty">
            Not signed in anywhere yet. Signing in to the softphone or an app as this extension adds it here.
          </li>
        </ul>
      </section>
    </template>

    <!-- Add to device -->
    <div class="modal-overlay" v-if="showAdd" @click.self="showAdd = false">
      <div class="modal cs-form">
        <h3>Add {{ data?.extension }} to a device</h3>
        <p class="help-text">The extension becomes a new line on the device. Lines already on the device stay.</p>
        <div class="form-group">
          <label for="extension-endpoints-device">Device</label>
          <select id="extension-endpoints-device" v-model="pick.device_id" class="input-field">
            <option :value="null">Choose a device…</option>
            <option v-for="d in candidates" :key="d.id" :value="d.id" :disabled="d.has">
              {{ d.name || d.mac }} — {{ d.summary }}{{ d.has ? ' (already has this extension)' : '' }}
            </option>
          </select>
        </div>
        <div v-if="picked?.ports" class="form-group">
          <label for="extension-endpoints-port">Port</label>
          <select id="extension-endpoints-port" v-model="pick.port" class="input-field">
            <option :value="0">The first free one</option>
            <option v-for="n in picked.free" :key="n" :value="n">{{ n }}</option>
          </select>
        </div>
        <div class="form-group">
          <label for="extension-endpoints-line-label">Line label (optional)</label>
          <input id="extension-endpoints-line-label" v-model="pick.label" class="input-field" placeholder="Shown on the phone's line key" />
        </div>
        <div v-if="!picked?.ports" class="form-group">
          <label for="extension-endpoints-line-type">Line type</label>
          <select id="extension-endpoints-line-type" v-model="pick.line_type" class="input-field">
            <option value="line">Line: this extension rings here</option>
            <option value="shared">Shared line: same, shown as a shared appearance</option>
          </select>
        </div>
        <div class="modal-actions">
          <button class="btn-secondary" @click="showAdd = false">Cancel</button>
          <button class="btn-primary" :disabled="!pick.device_id || saving" @click="addLine">Add line</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, inject, watch } from 'vue'
import FormField from '@/components/forms/FormField.vue'
import AdditionsField from '@/components/devices/AdditionsField.vue'
import { can } from '@/services/access'
import { SlidersHorizontal as SlidersIcon, Phone as PhoneIcon, Monitor as MonitorIcon, Smartphone as SmartphoneIcon } from 'lucide-vue-next'
import { extensionsAPI, devicesAPI, deviceTemplatesAPI } from '@/services/api'

const props = defineProps({ extensionId: { type: [Number, String], required: true } })
const toast = inject('toast', null)

const data = ref(null)
const loading = ref(false)
const saving = ref(false)
const allowed = ref(false) // softphones, until saved
const showAdd = ref(false)
const devices = ref([])
const pick = ref({ device_id: null, port: 0, label: '', line_type: 'line' })

const manage = can('extensions', 'manage')

// The port and settings of its lines being changed, by line.
const edits = ref({})
const startEdit = (d) => ({ port: d.line_number, config_additions: d.config_additions || '' })
const toggleEdit = (d) => {
  const { [d.device_line_id]: open, ...rest } = edits.value
  edits.value = open ? rest : { ...rest, [d.device_line_id]: startEdit(d) }
}
const saveEdit = async (d) => {
  const { port, config_additions } = edits.value[d.device_line_id]
  saving.value = true
  try {
    await extensionsAPI.updateDeviceLine(props.extensionId, d.device_line_id, d.ports ? { port, config_additions } : { config_additions })
    toast?.success('Saved. The device gets it the next time it fetches its settings')
    await load()
  } catch (e) {
    toast?.error(e.message || "Couldn't save")
  } finally {
    saving.value = false
  }
}

// What it adds to devices by type. A type is "maker|model".
const configs = ref([])
const savedConfigs = ref('[]')
const configsChanged = computed(() => JSON.stringify(configs.value) !== savedConfigs.value)
const showConfigs = (list) => {
  configs.value = (list || []).map((c) => ({ type: c.manufacturer ? `${c.manufacturer}|${c.model || ''}` : '', additions: c.additions }))
  savedConfigs.value = JSON.stringify(configs.value)
}
const types = ref([])
if (manage) {
  deviceTemplatesAPI.list().then((r) => {
    const all = new Set()
    for (const t of r.data || []) {
      if (!t.manufacturer) continue
      all.add(`${t.manufacturer}|`)
      if (t.model) all.add(`${t.manufacturer}|${t.model}`)
    }
    types.value = [...all].sort()
  }).catch(() => {})
}
const typeChoices = (own) => [...new Set([...types.value, own].filter(Boolean))].map((value) => {
  const [maker, model] = value.split('|')
  return { value, label: model ? `${maker} ${model}` : `Any ${maker}` }
})
const saveConfigs = async () => {
  saving.value = true
  try {
    const r = await extensionsAPI.updateDeviceConfigs(props.extensionId, configs.value.map((c) => {
      const [manufacturer, model] = c.type.split('|')
      return { manufacturer, model: model || '', additions: c.additions }
    }))
    showConfigs(r.data)
    toast?.success('Saved. Devices get it the next time they fetch their settings')
  } catch (e) {
    toast?.error(e.message || "Couldn't save")
  } finally {
    saving.value = false
  }
}

const load = async () => {
  if (!props.extensionId) return
  loading.value = !data.value
  try {
    const res = await extensionsAPI.endpoints(props.extensionId)
    data.value = res.data
    allowed.value = !!res.data.softphone.extension_enabled
    if (!configsChanged.value) showConfigs(res.data.device_configs)
    // With one device its settings are open at once.
    const only = res.data.devices.length === 1 && res.data.devices[0]
    edits.value = manage && only ? { [only.device_line_id]: startEdit(only) } : {}
  } catch (e) {
    toast?.error(e.message || 'Failed to load devices')
  } finally {
    loading.value = false
  }
}
watch(() => props.extensionId, load, { immediate: true })

const candidates = computed(() => devices.value.map(d => {
  const lines = (d.lines || []).filter(l => l.extension_id && (l.line_type === 'line' || l.line_type === 'shared' || !l.line_type))
  const exts = lines.map(l => l.extension?.extension).filter(Boolean)
  return {
    id: d.id, name: d.name, mac: d.mac, ports: d.ports,
    free: d.ports ? Array.from({ length: d.ports }, (_, i) => i + 1).filter(n => !(d.lines || []).some(l => l.line_number === n)) : [],
    has: lines.some(l => l.extension_id === Number(props.extensionId)),
    summary: d.ports ? `gateway, ${exts.length} of ${d.ports} ports in use` : exts.length ? `lines: ${exts.join(', ')}` : 'unassigned',
  }
}))
const picked = computed(() => candidates.value.find(d => d.id === pick.value.device_id))
watch(() => pick.value.device_id, () => { pick.value.port = 0 })

const openAdd = async () => {
  pick.value = { device_id: null, port: 0, label: '', line_type: 'line' }
  try {
    const res = await devicesAPI.list()
    devices.value = res.data || []
    showAdd.value = true
  } catch (e) {
    toast?.error('Failed to load devices')
  }
}

const addLine = async () => {
  saving.value = true
  try {
    await extensionsAPI.addToDevice(props.extensionId, pick.value)
    toast?.success('Added to device')
    showAdd.value = false
    await load()
  } catch (e) {
    toast?.error(e.message || 'Failed to add line')
  } finally {
    saving.value = false
  }
}

const removeLine = async (d) => {
  const name = d.device_name || d.mac
  if (!(await askFirst(`Remove ${data.value.extension} from ${name}? The device keeps its other lines.`, 'Remove'))) return
  try {
    await extensionsAPI.removeFromDevice(props.extensionId, d.device_line_id)
    toast?.success('Removed from device')
    await load()
  } catch (e) {
    toast?.error(e.message || 'Failed to remove line')
  }
}

const saveSoftphone = async () => {
  const on = allowed.value
  if (!on && data.value.apps.length &&
      !(await askFirst('Sign this extension out of its softphones and apps? Its desk phones keep ringing.', 'Sign out'))) return
  saving.value = true
  try {
    await extensionsAPI.update(props.extensionId, { softphone_enabled: on })
    toast?.success(on ? 'Softphones and apps allowed' : 'Softphones and apps turned off')
    await load()
  } catch (e) {
    toast?.error(e.message || 'Failed to save')
  } finally {
    saving.value = false
  }
}

defineExpose({ reload: load })
</script>

<style scoped>
.row-tools { display: flex; gap: 12px; }
.edit, .config { display: flex; flex-direction: column; gap: 12px; }
.edit { grid-column: 1 / -1; padding: 4px 0 6px; }
.config { padding: 14px; border: 1px solid var(--border-color); border-radius: 8px; }
.edit .port { max-width: 120px; }
.btn-link { background: none; border: none; padding: 0; color: var(--primary-color); cursor: pointer; font-size: var(--text-sm); }
.btn-link.text-bad { color: var(--status-bad); }
.allow { display: flex; align-items: center; gap: 12px; }
.endpoints { display: flex; flex-direction: column; gap: 24px; }
.intro { color: var(--text-muted); font-size: var(--text-sm); margin: 0; }
.warn { color: var(--status-warning, #b45309); font-size: var(--text-sm); margin: 0; }
.muted { color: var(--text-muted); font-size: var(--text-sm); }
section { display: flex; flex-direction: column; gap: 10px; }
.section-head { display: flex; align-items: center; justify-content: space-between; }
.section-head h3 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: var(--text-base, 15px); }
.icon { width: 16px; height: 16px; }
.icon-sm { width: 14px; height: 14px; vertical-align: -2px; margin-right: 4px; }
.rows { list-style: none; margin: 0; padding: 0; border: 1px solid var(--border-color); border-radius: 8px; }
.row { display: grid; grid-template-columns: 12px 1fr auto auto; align-items: center; gap: 12px; padding: 10px 14px; }
.row + .row, .row + .empty, .empty + .row { border-top: 1px solid var(--border-color); }
.empty { padding: 12px 14px; color: var(--text-muted); font-size: var(--text-sm); }
.dot { width: 8px; height: 8px; border-radius: 50%; background: var(--text-muted); opacity: .4; }
.dot.on { background: var(--status-good, #16a34a); opacity: 1; }
.main { display: flex; flex-direction: column; min-width: 0; }
.name { font-weight: 600; color: var(--text-primary); text-decoration: none; }
a.name:hover { text-decoration: underline; }
.sub { font-size: var(--text-xs); color: var(--text-muted); }
.state { font-size: var(--text-xs); color: var(--text-muted); font-family: monospace; }
.switch { display: inline-flex; align-items: center; gap: 6px; font-size: var(--text-sm); text-transform: none; letter-spacing: 0; font-weight: 500; cursor: pointer; }
.switch input { width: auto; }
.switch.disabled { opacity: .5; cursor: not-allowed; }
.help-text { color: var(--text-muted); font-size: var(--text-sm); margin-bottom: 16px; }
.btn-secondary.small { padding: 6px 12px; font-size: 12px; }
.modal-overlay { position: fixed; inset: 0; background: rgba(0,0,0,0.5); display: flex; align-items: center; justify-content: center; z-index: 100; }
.modal { background: var(--bg-card, white); padding: 24px; border-radius: var(--radius-md); width: 440px; box-shadow: var(--shadow-lg); }
.modal h3 { font-size: 16px; font-weight: 700; margin: 0 0 8px; }
.modal .form-group { display: flex; flex-direction: column; gap: 6px; margin-bottom: 14px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 20px; }
</style>
