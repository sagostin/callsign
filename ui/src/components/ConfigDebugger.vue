<template>
  <div class="debugger-container">
    <div class="debug-form">
      <p class="text-muted text-sm lead">Asks CallSign for its settings the way FreeSWITCH does, and shows the answer.</p>

      <div class="form-grid">
        <div class="form-group full-width">
          <label for="config-debugger-tenant">Tenant</label>
          <select id="config-debugger-tenant" v-model="selectedTenantId" class="input-field" @change="onTenantChange">
            <option :value="null">None (the whole system)</option>
            <option v-for="t in tenants" :key="t.id" :value="t.id">{{ t.name }} ({{ t.domain }})</option>
          </select>
        </div>

        <div class="form-group full-width">
          <label for="config-debugger-section">Section</label>
          <select id="config-debugger-section" v-model="form.section" class="input-field">
            <option value="dialplan">Dialplan (Routing)</option>
            <option value="directory">Directory (Users/Auth)</option>
            <option value="configuration">Configuration (Modules)</option>
          </select>
        </div>

        <!-- Common Fields -->
        <div class="form-group">
          <label for="config-debugger-domain">Domain</label>
          <input id="config-debugger-domain" v-model="form.domain" class="input-field" placeholder="customer.domain.com" />
        </div>

        <!-- Dialplan Specific -->
        <template v-if="form.section === 'dialplan'">
          <div class="form-group">
            <label for="config-debugger-context">Context</label>
            <select id="config-debugger-context" v-model="form.context" class="input-field">
              <option value="public">Public (Inbound)</option>
              <option value="default">Default (Internal/Outbound)</option>
              <option v-if="form.domain" :value="form.domain">Domain Specific ({{ form.domain }})</option>
            </select>
          </div>
          <div class="form-group">
            <label for="config-debugger-number">Number dialled</label>
            <div class="input-group">
              <input id="config-debugger-number" v-model="form.destination_number" class="input-field" placeholder="e.g. 1001" @keyup.enter="runDebug" />
            </div>
          </div>
        </template>

        <!-- Directory Specific -->
        <template v-if="form.section === 'directory'">
           <div class="form-group">
             <label for="config-debugger-user">User (Extension)</label>
             <input id="config-debugger-user" v-model="form.user" class="input-field" placeholder="e.g. 1001" @keyup.enter="runDebug" />
           </div>
           <div class="form-group">
             <label for="config-debugger-action">Action</label>
             <select id="config-debugger-action" v-model="form.action" class="input-field">
               <option value="sip_auth">SIP Auth</option>
               <option value="message-count">Message Count</option>
               <option value="user_call">User Call</option>
             </select>
           </div>
        </template>

        <!-- Configuration Specific -->
        <template v-if="form.section === 'configuration'">
           <div class="form-group full-width">
             <label for="config-debugger-config-name">Config Name</label>
             <select id="config-debugger-config-name" v-model="form.config_name" class="input-field">
               <optgroup label="Core">
                 <option value="sofia.conf">Sofia (SIP Profiles)</option>
                 <option value="acl.conf">ACL (Access Control)</option>
                 <option value="post_load_modules.conf">Modules</option>
                 <option value="event_socket.conf">Event Socket</option>
               </optgroup>
               <optgroup label="Features">
                 <option value="callcenter.conf">Call Center (Queues)</option>
                 <option value="conference.conf">Conference</option>
                 <option value="ivr.conf">IVR</option>
                 <option value="voicemail.conf">Voicemail</option>
               </optgroup>
               <optgroup label="Other">
                 <option value="cdr_pg_csv.conf">CDR Postgres</option>
                 <option value="local_stream.conf">Local Stream (MOH)</option>
                 <option value="xml_cdr.conf">XML CDR</option>
               </optgroup>
             </select>
           </div>
        </template>

        <div class="form-group full-width">
          <button class="btn-primary ask" @click="runDebug" :disabled="loading">
             {{ loading ? 'Asking…' : 'Show the answer' }}
          </button>
        </div>
      </div>
    </div>

    <div class="results-panel" v-if="result">
       <div class="panel-header">
         <h4>Generated XML</h4>
         <button class="btn-icon" @click="copyXML" title="Copy XML">
           <CopyIcon class="icon-sm" />
         </button>
       </div>
       <div class="xml-viewer">
         <pre><code>{{ result }}</code></pre>
       </div>
    </div>
  </div>
</template>

<script setup>
import { ref, inject, onMounted } from 'vue'
import { Copy as CopyIcon } from 'lucide-vue-next'
import api from '@/services/api' 
import { systemAPI } from '@/services/api'

const props = defineProps({ server: { type: String, default: '' } }) // which one's, with several
const toast = inject('toast')
const loading = ref(false)
const result = ref('')

const tenants = ref([])
const selectedTenantId = ref(null)

const form = ref({
  section: 'dialplan',
  domain: '',
  context: 'public', 
  destination_number: '',
  user: '',
  action: 'sip_auth',
  config_name: 'sofia.conf'
})

async function loadTenants() {
  try {
    const response = await systemAPI.listTenants()
    tenants.value = response.data || []
  } catch (e) {
    console.error('Failed to load tenants for config inspector', e)
  }
}

function onTenantChange() {
  const tenant = tenants.value.find(t => t.id === selectedTenantId.value)
  if (tenant) {
    form.value.domain = tenant.domain
  } else {
    form.value.domain = ''
  }
}

onMounted(() => {
  loadTenants()
})

async function runDebug() {
  loading.value = true
  result.value = ''
  
  try {
    const res = await api.get('/system/xml/debug', { params: { ...form.value, server: props.server || undefined } })
    const xml = res.data?.xml || res.data || ''
    if (!xml || xml === '<no-result/>' || xml.includes('<no-result')) {
      result.value = '<!-- No configuration data found for the given parameters.\n\n     This typically means:\n     - FreeSWITCH is not running or ESL is not connected\n     - No matching data exists in the database for these inputs\n     - The tenant/domain does not have the requested configuration\n\n     Try selecting a different tenant, context, or module. -->'
    } else {
      result.value = formatXml(xml)
    }
    
  } catch (e) {
    toast.error(e.response?.data?.error || 'Failed to debug config')
  } finally {
    loading.value = false
  }
}

function formatXml(xml) {
  return xml.replace(/>\s*</g, '>\n<')
}

function copyXML() {
  navigator.clipboard.writeText(result.value)
  toast.success('XML Copied to clipboard')
}
</script>

<style scoped>
.debugger-container { display: flex; flex-direction: column; gap: 24px; }
.debug-form { background: white; padding: 24px; border-radius: var(--radius-md); border: 1px solid var(--border-color); }
.form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 16px; align-items: flex-end; }
.ask { align-self: flex-start; justify-self: start; }
.form-group.full-width { grid-column: 1 / -1; } /* Span all columns */
.results-panel { background: #1e1e1e; color: #d4d4d4; border-radius: var(--radius-md); overflow: hidden; border: 1px solid var(--border-color); }
.panel-header { display: flex; justify-content: space-between; align-items: center; padding: 12px 16px; background: #252526; border-bottom: 1px solid #333; }
.panel-header h4 { margin: 0; font-size: 13px; font-weight: 500; color: #fff; }
.xml-viewer { padding: 16px; overflow-x: auto; font-family: 'Fira Code', 'Roboto Mono', monospace; font-size: 13px; line-height: 1.5; }
pre { margin: 0; }
.input-field { width: 100%; }
.text-muted { color: var(--text-muted); }
.text-sm { font-size: 13px; }
.mb-4 { margin-bottom: 16px; }
.icon-sm { width: 16px; height: 16px; }
.debug-form > .text-muted { margin: 0 0 16px; }
</style>
