<template>
  <div class="ivr-editor">
    <!-- Header -->
    <div class="editor-header">
      <div class="header-left">
        <button class="back-link" @click="goBack">← IVR Menus</button>
        <div class="menu-info">
          <input v-model="form.name" class="menu-name-input" placeholder="Menu name" aria-label="Menu name">
          <div class="menu-meta">
            <label class="meta-label" for="ivr-ext">Extension</label>
            <input id="ivr-ext" v-model.trim="form.extension" class="ext-input" placeholder="8000" inputmode="numeric">
            <label class="enabled-toggle">
              <input v-model="form.enabled" type="checkbox">
              <span>Enabled</span>
            </label>
            <span v-if="dirty" class="dirty-dot" title="Unsaved changes">● Unsaved</span>
          </div>
        </div>
      </div>
      <div class="header-actions">
        <button v-if="!isNew" class="btn-secondary danger" @click="openDelete">
          <TrashIcon class="btn-icon-left" /> Delete
        </button>
        <button v-if="!isNew" class="btn-secondary" @click="showTest = true">
          <PlayIcon class="btn-icon-left" /> Test call
        </button>
        <button class="btn-primary" :disabled="saving" @click="saveMenu">{{ saving ? 'Saving…' : 'Save' }}</button>
      </div>
    </div>

    <div class="visual-layout">
      <NodePalette />

      <div class="canvas-area">
        <div class="canvas-toolbar">
          <div class="zoom-controls">
            <button class="tool-btn" title="Zoom out" @click="zoomOut">−</button>
            <span class="zoom-level">{{ Math.round(zoom * 100) }}%</span>
            <button class="tool-btn" title="Zoom in" @click="zoomIn">+</button>
            <button class="tool-btn" title="Reset zoom" @click="zoom = 1">⟲</button>
          </div>
          <span class="toolbar-hint">Double-click a step to edit it. Drag from an output to the next step.</span>
          <div class="toolbar-spacer"></div>
          <button class="tool-btn wide" title="Remove every step except Start" @click="clearCanvas">Clear</button>
        </div>
        <div class="canvas-scroll">
          <div v-if="loading" class="canvas-loading">Loading…</div>
          <FlowCanvas v-else v-model="flowData" :zoom="zoom" />
        </div>
      </div>

      <aside class="properties-panel">
        <h4>Menu settings</h4>
        <p class="panel-note">The greeting, keys and timeouts are set on the <b>Menu</b> step.</p>

        <div class="prop-section">
          <label for="ivr-ringback">Ringback while transferring</label>
          <select id="ivr-ringback" v-model="form.ringback" class="prop-select">
            <option v-for="r in RINGBACKS" :key="r.value" :value="r.value">{{ r.label }}</option>
          </select>
        </div>

        <div class="prop-section">
          <label for="ivr-cid">Caller ID name prefix</label>
          <input id="ivr-cid" v-model="form.cidPrefix" class="prop-input" maxlength="32" placeholder="e.g. Sales:">
          <span class="help-text">Added in front of the caller's name when the menu transfers the call, so whoever answers knows where it came from.</span>
        </div>

        <div class="prop-divider"></div>
        <h4>Check</h4>
        <ul v-if="problemList.length" class="problems">
          <li v-for="p in problemList" :key="p.key" :class="p.level">
            <b>{{ p.where }}</b> {{ p.text }}
          </li>
        </ul>
        <p v-else class="all-good">Every step is set up.</p>
      </aside>
    </div>

    <!-- Delete -->
    <div v-if="showDelete" class="modal-overlay" @click.self="showDelete = false">
      <div class="modal-card" role="dialog" aria-label="Delete menu">
        <h3>Delete “{{ form.name || 'this menu' }}”?</h3>
        <p v-if="deleteUsage === null">Checking what uses it…</p>
        <p v-else-if="deleteUsage" class="usage">{{ deleteUsage }}. Those will stop working.</p>
        <p v-else>Nothing routes calls to this menu.</p>
        <div class="modal-actions">
          <button class="btn-secondary" @click="showDelete = false">Cancel</button>
          <button class="btn-danger" :disabled="deleteUsage === null" @click="confirmDelete">Delete</button>
        </div>
      </div>
    </div>

    <!-- Test call -->
    <div v-if="showTest" class="modal-overlay" @click.self="showTest = false">
      <div class="modal-card" role="dialog" aria-label="Test call">
        <h3>Test call</h3>
        <p>We'll ring an extension; answer it to hear this menu as a caller would.</p>
        <p v-if="dirty" class="usage">You have unsaved changes — the test uses the saved menu.</p>
        <DestinationPicker
          type="extension"
          :target="testExtension"
          :allowed-types="['extension']"
          label="Extension to ring"
          @update:target="(v) => { testExtension = v }"
        />
        <div class="modal-actions">
          <button class="btn-secondary" @click="showTest = false">Cancel</button>
          <button class="btn-primary" :disabled="!testExtension || testing" @click="runTest">{{ testing ? 'Calling…' : 'Ring it' }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, inject, onMounted, provide, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { Play as PlayIcon, Trash2 as TrashIcon } from 'lucide-vue-next'
import {
  ivrAPI, audioLibraryAPI, recordingsAPI, tenantMediaAPI, timeConditionsAPI, messagingNumbersAPI, greetingsAPI,
} from '../../services/api.js'
import { useDestinations } from '@/services/destinations'
import NodePalette from '../../components/flow/NodePalette.vue'
import FlowCanvas from '../../components/flow/FlowCanvas.vue'
import DestinationPicker from '../../components/common/DestinationPicker.vue'
import { NODE_TYPES, normalizeFlow, nodeProblems, newNodeConfig, OPTION_PORT } from '../../components/flow/ivrNodes'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const { usedByText, refresh: refreshDestinations, findOption, findType } = useDestinations()

const SOUNDS_ROOT = '/usr/share/freeswitch/sounds'

// Ringback tones the engine plays while it transfers (models.IVRRingbacks).
const RINGBACKS = [
  { value: '', label: 'System default' },
  { value: 'us-ring', label: 'US ring' },
  { value: 'uk-ring', label: 'UK ring' },
  { value: 'fr-ring', label: 'French ring' },
  { value: 'it-ring', label: 'Italian ring' },
  { value: 'music', label: 'Music on hold' },
]

const isNew = computed(() => !route.params.id || route.params.id === 'new')
const loading = ref(false)
const saving = ref(false)
const zoom = ref(1)

const form = ref({ name: '', extension: '', enabled: true, ringback: '', cidPrefix: '' })
// Fields the editor doesn't show (greetings and limits of menus saved
// without a flow) are sent back as they were loaded.
let loadedMenu = {}

function starterFlow() {
  return {
    nodes: [
      { id: 'start', type: 'ivr_start', label: 'Start', x: 260, y: 40, config: {} },
      { id: 'menu', type: 'gather', label: 'Main menu', x: 240, y: 160, config: newNodeConfig('gather') },
    ],
    connections: [{ id: 'conn_start', sourceId: 'start', targetId: 'menu', sourceOutput: 'next', label: 'Next' }],
  }
}
const flowData = ref(starterFlow())

// ----- Live lists the steps pick from -----
const audio = reactive({ library: [], recordings: [], customSounds: [], systemSounds: [], loading: true })
const timeConditions = ref([])
const smsNumbers = ref([])
const voices = ref([])
const selfMenu = computed(() => (isNew.value ? null : { id: route.params.id, extension: form.value.extension }))

provide('flowAudio', audio)
provide('flowTimeConditions', timeConditions)
provide('flowSmsNumbers', smsNumbers)
provide('flowVoices', voices)
provide('flowSelfMenu', selfMenu)

const asList = (v) => (Array.isArray(v) ? v : [])

// The absolute path FreeSWITCH plays for an Audio Library file. The API's
// playback_path when it sends one, else media_files.path (relative to the
// sound directory: tenants/<id>/media/<type>/<file>).
const libraryPath = (f) => f.playback_path || (String(f.path || '').startsWith('/') ? f.path : `${SOUNDS_ROOT}/${f.path}`)

// Sound tree → stock sounds as the channel's sound prefix sees them
// ("en/us/callie/ivr/8000/ivr-welcome.wav" → "ivr/ivr-welcome.wav"), and
// the tenant's own uploads outside the Audio Library (custom:<path>).
function collectSounds(tree) {
  const system = new Set()
  const custom = new Set()
  const walk = (nodes) => {
    for (const n of asList(nodes)) {
      if (n.type === 'directory') { walk(n.children); continue }
      if (!/\.(wav|mp3|ogg)$/i.test(n.name || '')) continue
      if (n.source === 'tenant') {
        if (!String(n.path).startsWith('media/')) custom.add(n.path) // media/ is the Audio Library
        continue
      }
      const parts = String(n.path || '').split('/')
      if (parts.length >= 5 && /^[a-z]{2}$/.test(parts[0])) {
        system.add(parts.slice(3).filter((p) => !/^\d+$/.test(p)).join('/'))
      } else {
        system.add(`${SOUNDS_ROOT}/${n.path}`)
      }
    }
  }
  walk(tree)
  return { system: [...system].sort(), custom: [...custom].sort() }
}

async function loadLists() {
  const [lib, rec, sounds, tcs, sms, vox] = await Promise.allSettled([
    audioLibraryAPI.list(),
    recordingsAPI.list(),
    tenantMediaAPI.listSounds(),
    timeConditionsAPI.list(),
    messagingNumbersAPI.list(),
    greetingsAPI.listVoices(),
  ])
  if (lib.status === 'fulfilled') {
    audio.library = asList(lib.value.data)
      .filter((f) => f.path || f.playback_path)
      .filter((f) => f.type !== 'music')
      .map((f) => ({ id: f.id, name: f.name || f.filename, path: libraryPath(f) }))
      .sort((a, b) => a.name.localeCompare(b.name))
  }
  if (rec.status === 'fulfilled') {
    audio.recordings = asList(rec.value.data).filter((r) => r.enabled !== false).map((r) => ({ id: r.id, name: r.name || r.file_name }))
  }
  if (sounds.status === 'fulfilled') {
    const { system, custom } = collectSounds(sounds.value.data)
    audio.systemSounds = system
    audio.customSounds = custom
  }
  audio.loading = false
  if (tcs.status === 'fulfilled') timeConditions.value = asList(tcs.value.data)
  if (sms.status === 'fulfilled') smsNumbers.value = asList(sms.value.data).map((d) => d.destination_number).filter(Boolean)
  if (vox.status === 'fulfilled') {
    voices.value = asList(vox.value.data)
      .filter((v) => v.provider === 'flite' && v.voice_id !== 'default')
      .map((v) => ({ value: v.voice_id, label: `${String(v.name).replace(/ \(Flite\)$/, '')} (${v.gender})` }))
  }
}

// ----- Load / save -----
const dirty = ref(false)
let tracking = false
watch([form, flowData], () => { if (tracking) dirty.value = true }, { deep: true })

async function loadMenu() {
  if (isNew.value) {
    tracking = true
    return
  }
  loading.value = true
  try {
    const { data: menu } = await ivrAPI.getMenu(route.params.id)
    loadedMenu = menu || {}
    form.value = {
      name: menu.name || '',
      extension: menu.extension || '',
      enabled: menu.enabled !== false,
      ringback: menu.ringback === 'default' ? '' : (menu.ringback || ''),
      cidPrefix: menu.caller_id_prefix || '',
    }
    const raw = typeof menu.flow_data === 'string' ? JSON.parse(menu.flow_data || '{}') : menu.flow_data
    if (raw?.nodes?.length) {
      const { flow, dropped } = normalizeFlow(raw)
      if (!flow.nodes.some((n) => n.type === 'ivr_start')) {
        flow.nodes.unshift({ id: 'start', type: 'ivr_start', label: 'Start', x: 40, y: 20, config: {} })
      }
      flowData.value = flow
      if (dropped) toast?.warning(`${dropped} connection${dropped === 1 ? '' : 's'} pointed at outputs that no longer exist and were removed. Check the flow and save.`)
    } else if (asList(menu.options).length) {
      flowData.value = flowFromOptions(menu)
      toast?.info('This menu used the older key list; it has been converted to a flow. Save to keep it.')
    } else {
      flowData.value = starterFlow()
    }
  } catch (err) {
    toast?.error(err.message || 'Failed to load IVR menu')
  } finally {
    loading.value = false
    setTimeout(() => { tracking = true; dirty.value = false })
  }
}

// A menu saved with the older key list (IVRMenuOption rows) becomes a Menu
// step with the same keys, greeting and limits.
function flowFromOptions(menu) {
  const flow = starterFlow()
  const g = flow.nodes[1].config
  g.promptType = 'audio'
  g.audioFile = menu.greet_long || ''
  g.retryAudioFile = menu.greet_short || ''
  g.invalidSound = menu.invalid_sound || ''
  g.timeout = menu.timeout || 10
  g.maxRetries = menu.max_failures || 3
  g.maxTimeouts = menu.max_timeouts || 3
  g.maxDigits = Math.max(1, ...asList(menu.options).map((o) => String(o.digits || '').length))
  g.directDial = !!menu.direct_dial
  if (g.directDial) g.maxDigits = Math.max(g.maxDigits, menu.digit_len || 4)
  const typeOf = (a) => (a === 'transfer' ? 'extension' : a)
  g.options = asList(menu.options)
    .filter((o) => o.enabled !== false && o.digits && ['transfer', 'extension', 'ivr', 'queue', 'ring_group', 'voicemail', 'hangup', 'external'].includes(o.action))
    .map((o) => ({ digits: o.digits, label: o.description || '', destType: typeOf(o.action), destTarget: o.action === 'hangup' ? '' : o.action_param }))
  return flow
}

const problemList = computed(() => {
  const nodes = flowData.value.nodes || []
  const conns = flowData.value.connections || []
  const out = []
  for (const n of nodes) {
    for (const text of nodeProblems(n, { findOption, findType })) {
      out.push({ key: `${n.id}:${text}`, where: n.label || NODE_TYPES[n.type]?.label || n.type, text, level: 'error' })
    }
  }
  const start = nodes.find((n) => n.type === 'ivr_start')
  if (start && !conns.some((c) => c.sourceId === start.id)) {
    out.push({ key: 'start', where: 'Start', text: 'isn’t connected: callers will be hung up on', level: 'error' })
  }
  // Steps nothing leads to never run.
  const reached = new Set(start ? [start.id] : [])
  let grew = true
  while (grew) {
    grew = false
    for (const c of conns) if (reached.has(c.sourceId) && !reached.has(c.targetId)) { reached.add(c.targetId); grew = true }
  }
  for (const n of nodes) {
    if (!reached.has(n.id)) out.push({ key: `unreached:${n.id}`, where: n.label || n.type, text: 'is never reached', level: 'warn' })
  }
  // Menu keys that go nowhere fall back to "Other key", or hang up.
  for (const n of nodes.filter((x) => x.type === 'gather')) {
    const linked = new Set(conns.filter((c) => c.sourceId === n.id).map((c) => c.sourceOutput))
    for (const o of asList(n.config?.options)) {
      if (o.digits && !o.destType && !linked.has(OPTION_PORT + o.digits) && !linked.has('match')) {
        out.push({ key: `key:${n.id}:${o.digits}`, where: n.label, text: `key ${o.digits} isn’t connected: it hangs up`, level: 'warn' })
      }
    }
  }
  return out
})

const buildPayload = () => {
  const p = {
    ...loadedMenu,
    name: form.value.name.trim(),
    extension: form.value.extension,
    enabled: form.value.enabled,
    ringback: form.value.ringback,
    caller_id_prefix: form.value.cidPrefix,
    flow_data: { nodes: flowData.value.nodes, connections: flowData.value.connections },
  }
  delete p.options // the flow replaces the older key list
  return p
}

async function saveMenu() {
  if (!form.value.name.trim()) return toast?.warning('Enter a menu name.')
  if (!/^[0-9]{2,10}$/.test(form.value.extension || '')) return toast?.warning('Enter the extension callers dial to reach this menu (digits).')
  const errors = problemList.value.filter((p) => p.level === 'error')
  if (errors.length) return toast?.warning(`${errors[0].where} ${errors[0].text}${errors.length > 1 ? ` (and ${errors.length - 1} more — see Check)` : ''}`)
  saving.value = true
  try {
    const payload = buildPayload()
    if (isNew.value) {
      const res = await ivrAPI.createMenu(payload)
      loadedMenu = res.data || {}
      dirty.value = false
      toast?.success('IVR menu created')
      if (res.data?.id) router.replace({ name: 'IVRMenuForm', params: { ...route.params, id: res.data.id } })
    } else {
      const res = await ivrAPI.updateMenu(route.params.id, payload)
      loadedMenu = res.data || loadedMenu
      dirty.value = false
      toast?.success('IVR menu saved')
    }
    refreshDestinations()
  } catch (err) {
    toast?.error(err.message || 'Failed to save IVR menu')
  } finally {
    saving.value = false
  }
}

// ----- Delete -----
const showDelete = ref(false)
const deleteUsage = ref(null)
async function openDelete() {
  showDelete.value = true
  deleteUsage.value = null
  deleteUsage.value = await usedByText('ivr', loadedMenu.extension || route.params.id)
}
async function confirmDelete() {
  try {
    await ivrAPI.deleteMenu(route.params.id)
    refreshDestinations()
    dirty.value = false
    toast?.success(`IVR "${form.value.name}" deleted`)
    goBack()
  } catch (err) {
    toast?.error(err.message || 'Failed to delete IVR menu')
  } finally {
    showDelete.value = false
  }
}

// ----- Test call -----
const showTest = ref(false)
const testExtension = ref('')
const testing = ref(false)
async function runTest() {
  testing.value = true
  try {
    const res = await ivrAPI.testMenu(route.params.id, testExtension.value)
    toast?.success(res._meta?.message || `Ringing ${testExtension.value}`)
    showTest.value = false
  } catch (err) {
    toast?.error(err.message || 'Test call failed')
  } finally {
    testing.value = false
  }
}

// ----- Canvas -----
const zoomIn = () => { zoom.value = Math.min(2, +(zoom.value + 0.1).toFixed(1)) }
const zoomOut = () => { zoom.value = Math.max(0.5, +(zoom.value - 0.1).toFixed(1)) }
function clearCanvas() {
  if (!confirm('Remove every step except Start?')) return
  const start = flowData.value.nodes.find((n) => n.type === 'ivr_start') || starterFlow().nodes[0]
  flowData.value = { nodes: [start], connections: [] }
}

function goBack() {
  router.push(route.params.tenantId ? { name: 'IVR', params: { tenantId: route.params.tenantId } } : '/admin/ivr')
}

onBeforeRouteLeave((to) => {
  // Replacing new → saved id isn't leaving.
  if (to.name === 'IVRMenuForm' && String(to.params.id) === String(loadedMenu.id)) return true
  if (dirty.value && !confirm('Leave without saving your changes?')) return false
  return true
})

onMounted(() => {
  loadMenu()
  loadLists()
})
</script>

<style scoped>
.ivr-editor {
  display: flex;
  flex-direction: column;
  height: calc(100vh - 60px);
  background: #f8fafc;
}

.editor-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 12px 20px;
  background: white;
  border-bottom: 1px solid var(--border-color);
  gap: 12px;
  flex-wrap: wrap;
}

.header-left { display: flex; align-items: center; gap: 16px; min-width: 0; }
.back-link { background: none; border: none; color: var(--primary-color); font-size: 13px; cursor: pointer; font-weight: 500; white-space: nowrap; }

.menu-info { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.menu-name-input { font-size: 16px; font-weight: 600; border: 1px solid transparent; padding: 4px 8px; border-radius: 4px; background: transparent; width: 260px; max-width: 100%; }
.menu-name-input:hover { background: #f1f5f9; }
.menu-name-input:focus { background: white; outline: none; border-color: var(--primary-color); }

.menu-meta { display: flex; align-items: center; gap: 8px; font-size: 12px; padding-left: 8px; }
.meta-label { color: var(--text-muted); }
.ext-input { width: 72px; border: 1px solid var(--border-color); padding: 3px 6px; border-radius: 4px; font-family: monospace; background: #f8fafc; }
.ext-input:focus { border-color: var(--primary-color); outline: none; background: white; }
.enabled-toggle { display: flex; align-items: center; gap: 4px; font-size: 12px; color: var(--text-muted); cursor: pointer; }
.enabled-toggle input { margin: 0; }
.dirty-dot { color: #b45309; font-size: 11px; font-weight: 600; }

.header-actions { display: flex; gap: 8px; }

.visual-layout { display: flex; flex: 1; overflow: hidden; min-height: 0; }

.canvas-area { flex: 1; display: flex; flex-direction: column; background: #f1f5f9; overflow: hidden; min-width: 0; }
.canvas-toolbar {
  display: flex; align-items: center; padding: 8px 12px; background: white;
  border-bottom: 1px solid var(--border-color); gap: 10px;
}
.canvas-scroll { flex: 1; overflow: auto; position: relative; }
.canvas-loading { padding: 40px; color: var(--text-muted); font-size: 13px; }
.zoom-controls { display: flex; align-items: center; gap: 4px; }
.zoom-level { font-size: 11px; font-weight: 600; color: var(--text-muted); min-width: 40px; text-align: center; }
.toolbar-hint { font-size: 11px; color: var(--text-muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.toolbar-spacer { flex: 1; }
.tool-btn {
  min-width: 28px; height: 28px; display: flex; align-items: center; justify-content: center;
  background: white; border: 1px solid var(--border-color); border-radius: 4px; cursor: pointer; font-size: 14px;
}
.tool-btn.wide { padding: 0 10px; font-size: 12px; }
.tool-btn:hover { background: #f1f5f9; }

.properties-panel { width: 260px; flex: 0 0 auto; background: white; border-left: 1px solid var(--border-color); padding: 14px; overflow-y: auto; }
.properties-panel h4 { font-size: 12px; font-weight: 700; margin: 0 0 8px; color: var(--text-primary); }
.panel-note { font-size: 11px; color: var(--text-muted); margin: 0 0 12px; line-height: 1.4; }
.prop-section { margin-bottom: 12px; }
.prop-section label { display: block; font-size: 10px; font-weight: 600; text-transform: uppercase; color: var(--text-muted); margin-bottom: 4px; }
.prop-input, .prop-select {
  width: 100%; padding: 6px 8px; border: 1px solid var(--border-color); border-radius: 4px; font-size: 12px; box-sizing: border-box;
}
.prop-input:focus, .prop-select:focus { border-color: var(--primary-color); outline: none; }
.prop-divider { border-top: 1px solid var(--border-color); margin: 14px 0; }
.help-text { font-size: 10px; color: var(--text-muted); margin-top: 4px; display: block; line-height: 1.4; }

.problems { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 6px; }
.problems li { font-size: 11px; line-height: 1.4; padding: 6px 8px; border-radius: 4px; }
.problems li.error { background: #fef2f2; color: #b91c1c; }
.problems li.warn { background: #fffbeb; color: #92400e; }
.all-good { font-size: 11px; color: #15803d; margin: 0; }

.btn-primary { background: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: 6px; font-weight: 500; font-size: 13px; cursor: pointer; display: flex; align-items: center; gap: 6px; }
.btn-primary:disabled { opacity: 0.6; cursor: default; }
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 8px 14px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; display: flex; align-items: center; gap: 6px; }
.btn-secondary.danger { color: #dc2626; }
.btn-secondary.danger:hover { border-color: #fca5a5; background: #fef2f2; }
.btn-danger { background: #ef4444; color: white; border: none; padding: 8px 16px; border-radius: 6px; font-weight: 500; cursor: pointer; }
.btn-danger:disabled { opacity: 0.6; cursor: default; }
.btn-icon-left { width: 14px; height: 14px; }

.modal-overlay { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.5); z-index: 100; display: flex; align-items: center; justify-content: center; }
.modal-card { background: white; border-radius: 12px; width: 90%; max-width: 440px; padding: 20px; display: flex; flex-direction: column; gap: 12px; }
.modal-card h3 { margin: 0; font-size: 16px; }
.modal-card p { margin: 0; color: var(--text-muted); font-size: 13px; line-height: 1.5; }
.modal-card p.usage { color: #92400e; background: #fffbeb; padding: 8px 10px; border-radius: 6px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 10px; margin-top: 4px; }
</style>
