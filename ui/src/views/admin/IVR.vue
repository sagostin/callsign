<template>
  <div class="view-header">
    <div class="header-content">
      <h2>IVR Menus</h2>
      <p class="text-muted text-sm">Auto attendants: what callers hear and where each key sends them.</p>
    </div>
    <div class="header-actions">
      <router-link to="/admin/audio-library" class="btn-secondary">
        <MicIcon class="btn-icon-left" />
        Audio Library
      </router-link>
      <router-link to="/admin/ivr/menus/new" class="btn-primary">+ New IVR Menu</router-link>
    </div>
  </div>

  <div class="stats-row">
    <div class="stat-card">
      <div class="stat-icon menus"><MenuIcon class="icon" /></div>
      <div class="stat-info">
        <span class="stat-value">{{ menus.length }}</span>
        <span class="stat-label">IVR menus</span>
      </div>
    </div>
    <div class="stat-card">
      <div class="stat-icon active"><CheckCircleIcon class="icon" /></div>
      <div class="stat-info">
        <span class="stat-value">{{ menus.filter(m => m.enabled).length }}</span>
        <span class="stat-label">Enabled</span>
      </div>
    </div>
  </div>

  <p v-if="!isLoading && menus.length === 0" class="empty-note">
    No menus yet. <router-link to="/admin/ivr/menus/new">Create one</router-link> to answer calls with a greeting and a choice of keys.
  </p>

  <div class="ivr-grid">
    <div class="ivr-card" v-for="menu in menus" :key="menu.id">
      <div class="ivr-header">
        <div class="ivr-icon"><MenuIcon class="icon-md" /></div>
        <div class="ivr-info">
          <h4>{{ menu.name }}</h4>
          <span class="ivr-ext">Ext {{ menu.extension || '—' }}</span>
        </div>
        <StatusBadge :status="menu.enabled ? 'Active' : 'Off'" />
      </div>

      <div class="ivr-greeting">
        <div class="greeting-label">
          <VolumeIcon class="icon-xs" />
          <span>Greeting</span>
        </div>
        <span class="greeting-file">{{ menu.summary.greeting }}</span>
      </div>

      <div class="ivr-options">
        <div class="option-row" v-for="k in menu.summary.keys" :key="k.digits">
          <span class="option-key">{{ k.digits }}</span>
          <span class="option-action">{{ k.text }}</span>
        </div>
        <p v-if="!menu.summary.keys.length" class="no-keys">{{ menu.summary.empty }}</p>
      </div>

      <div class="ivr-footer">
        <div class="ivr-meta">{{ menu.summary.steps }} step{{ menu.summary.steps === 1 ? '' : 's' }}</div>
        <div class="ivr-actions">
          <router-link :to="`/admin/ivr/menus/${menu.id}`" class="btn-link">Edit</router-link>
          <button class="btn-link text-bad" @click="deleteMenu(menu)">Delete</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, inject } from 'vue'
import {
  Menu as MenuIcon,
  CheckCircle as CheckCircleIcon,
  Volume2 as VolumeIcon,
  Mic as MicIcon,
} from 'lucide-vue-next'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { ivrAPI, recordingsAPI } from '@/services/api'
import { useDestinations } from '@/services/destinations'
import { NODE_TYPES, OPTION_PORT } from '../../components/flow/ivrNodes'

const { describeDestination, usedByText, refresh: refreshDestinations } = useDestinations()
const toast = inject('toast')
const isLoading = ref(false)
const menus = ref([])
const recordingNames = ref({})

const asList = (v) => (Array.isArray(v) ? v : [])

// "recording:3" → the recording's name; sounds show as their file.
const soundName = (ref) => {
  if (!ref) return ''
  const m = /^recording:(\d+)$/.exec(ref)
  if (m) return recordingNames.value[m[1]] || `Recording #${m[1]}`
  return ref.split('/').pop()
}

// A card's summary of a menu's flow: the first Menu step's greeting and
// keys, read from the same graph a call runs.
function summarize(flow) {
  const nodes = asList(flow?.nodes)
  const conns = asList(flow?.connections)
  const byId = Object.fromEntries(nodes.map((n) => [n.id, n]))
  const next = (id, port) => byId[conns.find((c) => c.sourceId === id && c.sourceOutput === port)?.targetId]
  const steps = nodes.filter((n) => n.type !== 'ivr_start').length

  // Follow the flow from Start to the first Menu step.
  let n = nodes.find((x) => x.type === 'ivr_start')
  const seen = new Set()
  while (n && n.type !== 'gather' && !seen.has(n.id)) {
    seen.add(n.id)
    n = next(n.id, 'next') || next(n.id, 'match') || next(n.id, 'success')
  }
  if (!n || n.type !== 'gather') {
    return { greeting: '—', keys: [], steps, empty: steps ? 'No key menu: the call follows its steps.' : 'Nothing set up yet: callers are hung up on.' }
  }
  const c = n.config || {}
  const greeting = c.promptType === 'audio' ? (soundName(c.audioFile) || 'Silence') : (c.ttsText ? `“${c.ttsText}”` : 'Spoken prompt')
  const keys = asList(c.options).filter((o) => o.digits).map((o) => {
    if (o.destType) return { digits: o.digits, text: describeDestination(o.destType, o.destTarget) }
    const target = next(n.id, OPTION_PORT + o.digits) || next(n.id, 'match')
    const label = target ? (target.label || NODE_TYPES[target.type]?.label || target.type) : ''
    return { digits: o.digits, text: target ? `→ ${label}` : 'Hangs up' }
  })
  return { greeting, keys, steps, empty: c.directDial ? 'Callers dial an extension directly.' : 'No keys set.' }
}

async function fetchMenus() {
  isLoading.value = true
  try {
    const response = await ivrAPI.listMenus()
    menus.value = asList(response.data).map((m) => {
      const flow = typeof m.flow_data === 'string' ? JSON.parse(m.flow_data || '{}') : m.flow_data
      return { id: m.id, name: m.name, extension: m.extension, enabled: m.enabled !== false, summary: summarize(flow) }
    })
  } catch (error) {
    toast?.error(error.message, 'Failed to load IVR menus')
    menus.value = []
  } finally {
    isLoading.value = false
  }
}

async function fetchRecordings() {
  try {
    const response = await recordingsAPI.list()
    recordingNames.value = Object.fromEntries(asList(response.data).map((r) => [String(r.id), r.name || r.file_name]))
  } catch { /* names fall back to ids */ }
}

const deleteMenu = async (menu) => {
  const usage = await usedByText('ivr', menu.extension || menu.id)
  if (await askFirst(`Delete IVR "${menu.name}"?${usage ? `\n\n${usage}` : ''}`, 'Delete')) {
    try {
      await ivrAPI.deleteMenu(menu.id)
      refreshDestinations()
      toast?.success(`IVR "${menu.name}" deleted`)
      await fetchMenus()
    } catch (error) {
      toast?.error(error.message, 'Failed to delete IVR')
    }
  }
}

onMounted(async () => {
  await fetchRecordings()
  await fetchMenus()
})
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); gap: 12px; flex-wrap: wrap; }
.header-actions { display: flex; gap: 8px; }

.stats-row { display: grid; grid-template-columns: repeat(auto-fill, minmax(180px, 1fr)); gap: 16px; margin-bottom: var(--spacing-lg); }
.stat-card { background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 16px; display: flex; align-items: center; gap: 12px; }
.stat-icon { width: 40px; height: 40px; border-radius: 8px; display: flex; align-items: center; justify-content: center; }
.stat-icon .icon { width: 20px; height: 20px; }
.stat-icon.menus { background: #dbeafe; color: #2563eb; }
.stat-icon.active { background: #dcfce7; color: #16a34a; }
.stat-info { display: flex; flex-direction: column; }
.stat-value { font-size: 20px; font-weight: 700; color: var(--text-primary); }
.stat-label { font-size: 12px; color: var(--text-muted); }

.empty-note { color: var(--text-muted); font-size: 14px; }

.ivr-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); gap: 16px; }
.ivr-card { background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow: hidden; display: flex; flex-direction: column; }

.ivr-header { display: flex; align-items: center; gap: 12px; padding: 16px; background: var(--bg-app); border-bottom: 1px solid var(--border-color); }
.ivr-icon { width: 40px; height: 40px; background: var(--primary-light); border-radius: 8px; display: flex; align-items: center; justify-content: center; color: var(--primary-color); }
.ivr-info { flex: 1; min-width: 0; }
.ivr-info h4 { font-size: 14px; font-weight: 600; margin: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ivr-ext { font-size: 11px; color: var(--text-muted); font-family: monospace; }

.ivr-greeting { display: flex; align-items: center; gap: 8px; padding: 12px 16px; border-bottom: 1px solid var(--border-color); font-size: 12px; min-width: 0; }
.greeting-label { display: flex; align-items: center; gap: 4px; color: var(--text-muted); flex: none; }
.greeting-file { font-family: monospace; color: var(--text-main); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.ivr-options { padding: 12px 16px; min-height: 80px; flex: 1; }
.option-row { display: flex; gap: 8px; align-items: center; padding: 4px 0; font-size: 13px; }
.option-key { flex: none; min-width: 20px; height: 20px; padding: 0 4px; background: var(--text-primary); color: white; border-radius: 4px; display: flex; align-items: center; justify-content: center; font-size: 11px; font-weight: 700; }
.option-action { color: var(--text-main); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.no-keys { margin: 0; font-size: 12px; color: var(--text-muted); }

.ivr-footer { display: flex; justify-content: space-between; align-items: center; padding: 12px 16px; border-top: 1px solid var(--border-color); background: var(--bg-app); }
.ivr-meta { font-size: 11px; color: var(--text-muted); }
.ivr-actions { display: flex; gap: 8px; }

.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; font-size: var(--text-sm); cursor: pointer; text-decoration: none; }
.btn-secondary { background: var(--bg-card); border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm); font-size: var(--text-sm); font-weight: 500; color: var(--text-main); cursor: pointer; display: inline-flex; align-items: center; gap: 6px; text-decoration: none; }
.btn-icon-left { width: 14px; height: 14px; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; text-decoration: none; padding: 0; }
.text-bad { color: var(--status-bad); }
.icon-md { width: 20px; height: 20px; }
.icon-xs { width: 12px; height: 12px; }
</style>
