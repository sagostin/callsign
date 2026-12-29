<template>
  <div class="view-header">
    <div class="header-left">
      <button class="back-link" @click="$router.push('/admin/trunks')">← Back to Trunks</button>
      <h2>{{ route.params.id && route.params.id !== 'new' ? 'Edit Trunk' : 'New Trunk' }}</h2>
    </div>
  </div>

  <div class="form-container">
    <div class="form-section">
      <h3>1. Connection</h3>
      <div class="form-group">
        <label>Trunk Name</label>
        <input type="text" v-model="form.name" class="input-field" placeholder="My SIP Trunk">
      </div>
      
      <div class="form-group">
        <label>Proxy Address / Domain</label>
        <input type="text" v-model="form.proxy" class="input-field" placeholder="sip.provider.com">
      </div>

       <div class="form-grid">
        <div class="form-group">
          <label>Protocol</label>
          <select v-model="form.protocol" class="input-field">
            <option value="udp">UDP</option>
            <option value="tcp">TCP</option>
            <option value="tls">TLS</option>
          </select>
        </div>
        <div class="form-group">
           <label>Register</label>
           <select v-model="form.register" class="input-field">
             <option :value="true">Yes, sign in to the carrier</option>
             <option :value="false">No, the carrier knows this address</option>
           </select>
        </div>
      </div>
    </div>

    <div class="form-section">
       <h3>2. Authentication</h3>
       <div class="form-group">
        <label>Username</label>
        <input type="text" v-model="form.username" class="input-field">
      </div>
      <div class="form-group">
        <label>Password</label>
        <input type="password" v-model="form.password" class="input-field">
      </div>
       <div class="form-group">
        <label>Realm (Optional)</label>
        <input type="text" v-model="form.realm" class="input-field">
      </div>
    </div>

    <div class="form-section">
      <h3>3. Caller ID</h3>
      <label class="check-item">
        <input type="checkbox" :checked="callerIdInFrom" aria-describedby="cid-from-help" @change="form.callerIdInFrom = $event.target.checked">
        Send the caller's number in the From header
      </label>
      <p id="cid-from-help" class="field-help">Some carriers only read the caller's number from the From header. Turn this off if your carrier needs your account name there, or refuses calls with it on.</p>
    </div>

    <div class="form-actions">
      <button class="btn-primary large" :disabled="!isValid" @click="saveGateway">
        Save Trunk
      </button>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { systemAPI } from '../../services/api'

const toast = inject('toast')

const router = useRouter()
const route = useRoute()

const isEditing = computed(() => !!route.params.id)
const saving = ref(false)

const form = ref({
  name: '',
  proxy: '',
  protocol: 'udp',
  register: false,
  username: '',
  password: '',
  realm: '',
  callerIdInFrom: null, // not chosen yet
})
// A new trunk sends the caller's number in From, unless it signs in to the
// carrier: those often want the account name there.
const callerIdInFrom = computed(() => form.value.callerIdInFrom ?? !form.value.register)

const isValid = computed(() => {
  return form.value.name && form.value.proxy
})

// Load existing gateway when editing
onMounted(async () => {
  if (route.params.id && route.params.id !== 'new') {
    try {
      const response = await systemAPI.listGateways()
      const gateways = response.data || []
      const gw = gateways.find(g => g.id == route.params.id)
      if (gw) {
        form.value = {
          name: gw.gateway_name || gw.name || '',
          proxy: gw.proxy || gw.hostname || '',
          protocol: gw.transport || gw.protocol || 'udp',
          register: gw.register || false,
          username: gw.username || '',
          password: '',
          realm: gw.realm || '',
          callerIdInFrom: !!gw.caller_id_in_from,
        }
      }
    } catch (e) {
      console.error('Failed to load gateway:', e)
    }
  }
})

const saveGateway = async () => {
  saving.value = true
  try {
    const data = {
      gateway_name: form.value.name,
      proxy: form.value.proxy,
      transport: form.value.protocol,
      register: form.value.register,
      username: form.value.username,
      password: form.value.password,
      realm: form.value.realm,
      caller_id_in_from: callerIdInFrom.value,
      enabled: true
    }
    if (isEditing.value) {
      await systemAPI.updateGateway(route.params.id, data)
    } else {
      await systemAPI.createGateway(data)
    }
    router.push('/admin/trunks')
  } catch (e) {
    toast.error('Failed to save trunk: ' + (e.message || 'Unknown error'))
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
/* Reusing Form Styles */
.header-left {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: var(--spacing-xl);
}

.back-link {
  background: none;
  border: none;
  color: var(--text-muted);
  cursor: pointer;
  padding: 0;
  font-size: var(--text-xs);
  text-align: left;
}
.back-link:hover { text-decoration: underline; color: var(--primary-color); }

.form-container {
  max-width: 600px;
  display: flex;
  flex-direction: column;
  gap: var(--spacing-xl);
}

.form-section h3 {
  font-size: var(--text-md);
  color: var(--text-primary);
  font-weight: 600;
  margin-bottom: var(--spacing-md);
  border-bottom: 1px solid var(--border-color);
  padding-bottom: 8px;
}

.form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--spacing-md);
}

.form-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-bottom: var(--spacing-md);
}

label {
  font-size: 11px;
  font-weight: 700;
  text-transform: uppercase;
  color: var(--text-muted);
  letter-spacing: 0.05em;
}

.check-item { display: flex; align-items: center; gap: 8px; text-transform: none; letter-spacing: normal; font-size: var(--text-sm); font-weight: 500; color: var(--text-primary); cursor: pointer; }
.field-help { margin: 6px 0 0; font-size: 12px; line-height: 1.45; color: var(--text-muted); max-width: 65ch; }

.input-field {
  padding: 10px 12px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  color: var(--text-primary);
  outline: none;
  background: white;
  transition: border-color var(--transition-fast);
}
.input-field:focus { border-color: var(--primary-color); }

.btn-primary {
  background-color: var(--primary-color);
  color: white;
  border: none;
  padding: 12px 24px;
  border-radius: var(--radius-sm);
  font-weight: 600;
  cursor: pointer;
  width: 100%;
}
.btn-primary:disabled { opacity: 0.5; cursor: not-allowed; }
</style>
