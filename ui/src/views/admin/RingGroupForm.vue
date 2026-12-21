<template>
  <div class="view-header">
     <div class="header-content">
        <button class="back-link" @click="$router.push('/admin/ring-groups')">← Back to Ring Groups</button>
       <h2>{{ isNew ? 'New Ring Group' : 'Edit Ring Group' }}</h2>
     </div>
  </div>

  <div class="form-card">
     <div class="form-group">
        <label>Group Name</label>
        <input v-model="form.name" class="input-field" placeholder="Sales Team">
     </div>

      <div class="form-row">
         <div class="form-group">
            <label>Extension</label>
            <input v-model="form.extension" class="input-field" placeholder="500">
         </div>
         <div class="form-group">
            <label>Ring Strategy</label>
            <select v-model="form.strategy" class="input-field">
               <option v-for="s in strategies" :key="s.value" :value="s.value">{{ s.label }}</option>
            </select>
         </div>
      </div>

      <div class="form-row">
         <div class="form-group">
            <label>Ring Timeout (seconds per member)</label>
            <input type="number" v-model.number="form.ring_timeout" class="input-field" min="5" max="600" />
            <p class="hint">How long to ring each member before trying next</p>
         </div>
         <div class="form-group">
            <label>Ringback Tone</label>
            <select v-model="form.ringback_tone" class="input-field">
               <option v-for="r in ringbackOptions" :key="r.value" :value="r.value">{{ r.label }}</option>
            </select>
         </div>
      </div>

      <div class="form-group">
         <label class="checkbox-label">
            <input type="checkbox" v-model="form.skip_busy_members" />
            Skip members who are busy
         </label>
         <p class="hint">When enabled, members on Do Not Disturb are skipped</p>
      </div>

      <div class="form-group">
         <label class="checkbox-label">
            <input type="checkbox" v-model="form.enabled" />
            Enabled
         </label>
      </div>

      <div class="divider"></div>

      <div class="form-group">
         <label>On No Answer - Destination Type</label>
         <select v-model="form.timeout_destination_type" class="input-field">
            <option value="">Hang up</option>
            <option v-if="moduleOptionVisible('voicemail', form.timeout_destination_type)" value="voicemail">{{ moduleOptionLabel('voicemail', 'Voicemail') }}</option>
            <option value="extension">Extension</option>
            <option v-if="moduleOptionVisible('queue', form.timeout_destination_type)" value="queue">{{ moduleOptionLabel('queue', 'Queue') }}</option>
            <option value="ring_group">Ring Group</option>
            <option value="ivr">IVR Menu</option>
         </select>
      </div>

      <div class="form-group" v-if="form.timeout_destination_type && form.timeout_destination_type !== 'hangup'">
         <label>Destination</label>
         <input type="text" v-model="form.timeout_destination" class="input-field" :placeholder="form.timeout_destination_type === 'voicemail' ? 'Mailbox (extension number)' : 'Extension or number'" />
      </div>

     <div class="divider"></div>

     <div class="form-group">
        <div class="flex justify-between items-center mb-2">
           <label>Group Members (Destinations)</label>
           <button class="btn-secondary small" @click="addMember">+ Add Member</button>
        </div>

        <div class="members-list">
           <div v-for="(mem, idx) in form.destinations" :key="idx" class="member-row">
              <select v-model="mem.destination_type" class="input-field small" style="width: 110px">
                 <option value="extension">Extension</option>
                 <option value="external">External</option>
              </select>
              <select v-if="mem.destination_type === 'extension'" v-model="mem.destination" class="input-field small flex-1">
                 <option value="" disabled>Select extension...</option>
                 <option v-if="mem.destination && !extensions.some(e => e.extension === mem.destination)" :value="mem.destination">{{ mem.destination }}</option>
                 <option v-for="e in extensions" :key="e.id" :value="e.extension">{{ e.extension }}{{ e.name ? ' - ' + e.name : '' }}</option>
              </select>
              <input v-else v-model="mem.destination" class="input-field small flex-1" placeholder="Phone number">
              <button class="btn-secondary small" :disabled="idx === 0" @click="moveMember(idx, -1)" title="Move up">↑</button>
              <button class="text-red-500 hover:text-red-700 px-2" @click="removeMember(idx)">×</button>
           </div>
           <div v-if="form.destinations.length === 0" class="text-xs text-slate-400 italic p-2 text-center bg-slate-50 rounded">
              No members added.
           </div>
        </div>
     </div>

     <div class="form-actions border-t border-slate-200 pt-4 mt-6">
        <button class="btn-secondary" @click="$router.push('/admin/ring-groups')">Cancel</button>
        <button class="btn-primary" :disabled="saving || !form.name" @click="save">Save Group</button>
     </div>
  </div>
</template>

<script setup>
import { moduleOptionVisible, moduleOptionLabel } from '@/services/modules'
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ringGroupsAPI, extensionsAPI } from '../../services/api'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id || route.params.id === 'new')
const saving = ref(false)
const extensions = ref([])

// Values are the strategies callcontrol's ring group handler implements.
const strategies = [
   { value: 'simultaneous', label: 'Ring All' },
   { value: 'sequence', label: 'Sequential' },
   { value: 'enterprise', label: 'Enterprise' },
   { value: 'rollover', label: 'Rollover' },
   { value: 'round-robin', label: 'Round Robin' },
   { value: 'random', label: 'Random' },
]

// Values are FreeSWITCH ringback settings; empty uses the US ring tone.
const ringbackOptions = ref([
   { value: '', label: 'Default (US ring)' },
   { value: '${uk-ring}', label: 'UK ring' },
   { value: 'local_stream://default', label: 'Music on hold' },
   { value: 'silence_stream://-1', label: 'Silence' },
])
// Values older versions of this form stored.
const legacyRingback = { default: '', music: 'local_stream://default', silent: 'silence_stream://-1' }

const form = ref({
   name: '',
   extension: '',
   strategy: 'simultaneous',
   ring_timeout: 30,
   ringback_tone: '',
   skip_busy_members: true,
   enabled: true,
   timeout_destination_type: '',
   timeout_destination: '',
   destinations: []
})

onMounted(async () => {
  extensionsAPI.list().then(res => {
    extensions.value = Array.isArray(res.data) ? res.data : (res.data?.data || [])
  }).catch(() => {})
  if (!isNew.value) {
    try {
      const res = await ringGroupsAPI.get(route.params.id)
      const d = res.data
      const ringback = d.ringback_tone || ''
      form.value = {
        name: d.name || '',
        extension: d.extension || '',
        strategy: d.strategy || 'simultaneous',
        ring_timeout: d.ring_timeout || 30,
        ringback_tone: ringback in legacyRingback ? legacyRingback[ringback] : ringback,
        skip_busy_members: d.skip_busy_members ?? true,
        enabled: d.enabled ?? true,
        timeout_destination_type: d.timeout_destination_type === 'hangup' ? '' : (d.timeout_destination_type || ''),
        timeout_destination: d.timeout_destination || '',
        destinations: (d.destinations || []).map(m => ({
          destination_type: m.destination_type === 'external' ? 'external' : 'extension',
          destination: m.destination || '',
          delay: m.delay || 0,
          timeout: m.timeout || 0,
          prompt_confirm: !!m.prompt_confirm,
        }))
      }
      if (!ringbackOptions.value.some(o => o.value === form.value.ringback_tone)) {
        ringbackOptions.value.push({ value: form.value.ringback_tone, label: form.value.ringback_tone })
      }
    } catch (err) {
      toast?.error(err.message, 'Failed to load ring group')
    }
  }
})

const addMember = () => form.value.destinations.push({ destination_type: 'extension', destination: '', delay: 0, timeout: 0, prompt_confirm: false })
const removeMember = (idx) => form.value.destinations.splice(idx, 1)
const moveMember = (idx, dir) => {
  const list = form.value.destinations
  const j = idx + dir
  if (j < 0 || j >= list.length) return
  ;[list[idx], list[j]] = [list[j], list[idx]]
}

const save = async () => {
  saving.value = true
  try {
    const f = form.value
    const payload = {
      name: f.name,
      extension: f.extension,
      strategy: f.strategy,
      ring_timeout: Number(f.ring_timeout) || 30,
      ringback_tone: f.ringback_tone,
      skip_busy_members: f.skip_busy_members,
      enabled: f.enabled,
      timeout_destination_type: f.timeout_destination_type,
      timeout_destination: f.timeout_destination_type ? f.timeout_destination : '',
      destinations: f.destinations.filter(m => m.destination),
    }
    if (isNew.value) {
      await ringGroupsAPI.create(payload)
      toast?.success('Ring group created')
    } else {
      await ringGroupsAPI.update(route.params.id, payload)
      toast?.success('Ring group updated')
    }
    router.push('/admin/ring-groups')
  } catch (err) {
    toast?.error(err.message, 'Failed to save ring group')
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.view-header { margin-bottom: 24px; }
.back-link { background: none; border: none; color: var(--text-muted); padding: 0; font-size: 11px; cursor: pointer; }
.back-link:hover { color: var(--primary-color); text-decoration: underline; }

.form-card { background: white; padding: 24px; border-radius: var(--radius-md); border: 1px solid var(--border-color); max-width: 600px; }
.form-group { margin-bottom: 16px; display: flex; flex-direction: column; gap: 6px; }
.form-row { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; }

label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.input-field { padding: 8px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; }
.input-field.small { padding: 6px; font-size: 13px; }

.btn-primary { background: var(--primary-color); color: white; border: none; padding: 10px 24px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; }
.btn-secondary { background: white; border: 1px solid var(--border-color); color: var(--text-main); padding: 10px 24px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.btn-secondary.small { padding: 4px 10px; font-size: 11px; }
.btn-primary:disabled, .btn-secondary:disabled { opacity: 0.5; cursor: not-allowed; }

.form-actions { display: flex; justify-content: flex-end; gap: 12px; }
.divider { height: 1px; background: var(--border-color); margin: 12px 0; }

.members-list { display: flex; flex-direction: column; gap: 8px; }
.member-row { display: flex; gap: 8px; align-items: center; }
.flex-1 { flex: 1; }
.hint { font-size: 11px; color: var(--text-muted); margin: 0; }
.checkbox-label { display: flex; align-items: center; gap: 8px; cursor: pointer; }
.checkbox-label input { width: 16px; height: 16px; }
</style>
