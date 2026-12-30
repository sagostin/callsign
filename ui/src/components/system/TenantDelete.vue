<template>
  <FormSection title="Delete this tenant" columns="1"
    description="Erases the tenant and everything in it: extensions, people, devices, recordings, voicemail, call records and settings. This can't be undone.">
    <p v-if="error" class="td-error" role="alert">{{ error }}</p>
    <div v-if="!preview">
      <button type="button" class="btn btn-danger" :disabled="loading" @click="look">{{ loading ? 'Counting…' : 'Delete tenant…' }}</button>
    </div>

    <form v-else class="cs-form td-confirm" @submit.prevent="erase">
      <p>Deleting <strong>{{ tenant.name }}</strong> erases:</p>
      <dl class="td-list">
        <div v-for="item in resourceList" :key="item.key"><dt>{{ item.label }}</dt><dd>{{ item.count.toLocaleString() }}</dd></div>
        <div v-if="preview.files"><dt>Files on disk ({{ deletionSize }})</dt><dd>{{ preview.files.toLocaleString() }}</dd></div>
      </dl>
      <p v-if="preview.numbers">{{ preview.numbers === 1 ? 'Its phone number goes' : `Its ${preview.numbers} phone numbers go` }} back to your available numbers.</p>
      <p>Calls in progress are ended. If you need a copy, make an export and download it first: this tenant's exports are deleted too. System backups you already have still contain it.</p>
      <FormField label="Type its name to confirm" for="td-name" :hint="`Exactly as written: ${tenant.name}`">
        <input id="td-name" ref="box" v-model="typed" class="input-field" autocomplete="off" :disabled="deleting" />
      </FormField>
      <div class="td-buttons">
        <button type="button" class="btn btn-secondary" :disabled="deleting" @click="preview = null">Cancel</button>
        <button type="submit" class="btn btn-danger" :disabled="typed !== tenant.name || deleting">{{ deleting ? 'Deleting…' : 'Delete for good' }}</button>
      </div>
    </form>
  </FormSection>
</template>

<script setup>
import { ref, computed, inject, nextTick } from 'vue'
import { useRouter } from 'vue-router'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { systemAPI } from '@/services/api'

const props = defineProps({ tenant: { type: Object, required: true } })
const router = useRouter()
const toast = inject('toast', null)
const preview = ref(null)
const loading = ref(false)
const deleting = ref(false)
const typed = ref('')
const error = ref('')
const box = ref(null)

// Tables worth naming; the rest are counted together as other records.
const resourceLabels = {
  extensions: 'Extensions',
  users: 'Users',
  devices: 'Devices',
  voicemail_messages: 'Voicemails',
  call_recordings: 'Call recordings',
  call_records: 'Call records',
  recordings: 'Audio recordings',
  media_files: 'Media files',
  destinations: 'Number routing',
  ivr_menus: 'IVR menus',
  queues: 'Call queues',
  ring_groups: 'Ring groups',
  conferences: 'Conferences',
  call_flows: 'Call flows',
  time_conditions: 'Time conditions',
  dialplans: 'Dial plans',
  default_outbound_routes: 'Routing rules',
  number_lists: 'Number lists',
  gateways: 'Own trunks',
  contacts: 'Contacts',
  messages: 'Text messages',
  chat_messages: 'Chat messages',
  broadcast_campaigns: 'Broadcasts',
  fax_boxes: 'Fax boxes',
  fax_jobs: 'Faxes',
  transcriptions: 'Transcripts',
  emergency_calls: 'Emergency call records',
  api_keys: 'API keys',
  identity_providers: 'Single sign-on providers',
  connectors: 'Connectors',
  audit_logs: 'Audit log entries',
  tenant_exports: 'Exports of this tenant'
}

const resourceList = computed(() => {
  const tables = Object.entries(preview.value?.tables || {})
  const named = tables.filter(([key]) => resourceLabels[key])
    .map(([key, count]) => ({ key, label: resourceLabels[key], count }))
    .sort((a, b) => b.count - a.count)
  const other = tables.filter(([key]) => !resourceLabels[key]).reduce((sum, [, n]) => sum + n, 0)
  if (other) named.push({ key: 'other', label: 'Other settings and records', count: other })
  return named
})

const deletionSize = computed(() => {
  let n = preview.value?.file_bytes || 0
  for (const unit of ['bytes', 'KB', 'MB', 'GB']) {
    if (n < 1024 || unit === 'GB') return `${unit === 'bytes' ? n : n.toFixed(1)} ${unit}`
    n /= 1024
  }
})

const look = async () => {
  loading.value = true
  error.value = ''
  typed.value = ''
  try {
    preview.value = (await systemAPI.previewTenantDeletion(props.tenant.id)).data
    nextTick(() => box.value?.focus())
  } catch (e) {
    error.value = `What it holds couldn't be counted: ${e.message}`
  } finally {
    loading.value = false
  }
}

const erase = async () => {
  if (typed.value !== props.tenant.name) return
  deleting.value = true
  error.value = ''
  try {
    const leftover = (await systemAPI.deleteTenant(props.tenant.id)).data?.leftover || []
    if (leftover.length) toast?.error(leftover.join('; '), `"${props.tenant.name}" is deleted, but some data couldn't be erased`)
    else toast?.success(`"${props.tenant.name}" is deleted`)
    router.push('/system/tenants')
  } catch (e) {
    error.value = `It couldn't be deleted: ${e.message}`
  } finally {
    deleting.value = false
  }
}
</script>

<style scoped>
.td-confirm { display: flex; flex-direction: column; gap: var(--spacing-4); font-size: var(--text-sm); }
.td-confirm p { margin: 0; }
.td-list { margin: 0; max-height: 260px; overflow-y: auto; border: 1px solid var(--border-color); border-radius: var(--radius-sm); padding: 4px 14px; }
.td-list > div { display: flex; justify-content: space-between; gap: var(--spacing-4); padding: 6px 0; }
.td-list dd { margin: 0; font-weight: var(--font-semibold); }
.td-buttons { display: flex; justify-content: flex-end; gap: var(--spacing-3); }
.td-error { margin: 0; color: var(--status-bad); font-size: var(--text-sm); }
</style>
