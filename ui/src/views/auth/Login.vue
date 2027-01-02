<template>
  <div class="login-container">
    <div class="login-card">
      <div class="brand-header">
        <div class="logo-box">{{ tenantName.charAt(0) }}</div>
        <h1 class="brand-title">{{ tenantName }}</h1>
        <p v-if="!isCustomDomain" class="text-muted">User portal</p>
      </div>

      <TwoStepCode
        v-if="challenge"
        :verify="(code) => auth.verifyMfa(challenge.challenge, code, challenge.kind)"
        @done="signedIn"
        @cancel="startAgain()"
        @expired="startAgain"
      />

      <form v-else @submit.prevent="handleLogin">
        <div v-if="notice && !errorMessage" class="notice-banner" role="status">{{ notice }}</div>
        <div v-if="errorMessage" class="error-banner">
          {{ errorMessage }}
        </div>

        <div class="form-group">
          <label for="login-ext">Extension</label>
          <input 
            id="login-ext"
            v-model="username"
            type="text"
            autocomplete="username"
            autocapitalize="off"
            spellcheck="false" 
            class="input-field" 
            placeholder="1001" 
            autofocus
            :disabled="isLoading"
          >
        </div>

        <div class="form-group">
          <label for="login-pw">Password</label>
          <input 
            id="login-pw"
            v-model="password"
            type="password"
            autocomplete="current-password" 
            class="input-field" 
            
            :disabled="isLoading"
          >
        </div>

        <button 
          type="submit"
          class="btn-primary full-width" 
          :disabled="isLoading || !username || !password"
        >
          <span v-if="isLoading" class="spinner"></span>
          <span v-else>Sign in</span>
        </button>
      </form>

      <div class="footer-links">
        <span class="text-muted">Forgot your password? Your administrator can set a new one.</span>
      </div>
      
      <div v-if="domainInfo" class="domain">
         Tenant: {{ domainInfo }}
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useAuth } from '@/services/auth'
import TwoStepCode from '@/components/account/TwoStepCode.vue'

const router = useRouter()
const route = useRoute()
const auth = useAuth()

const username = ref('')
const password = ref('')
const isLoading = ref(false)
const errorMessage = ref('')
// After setting up two-step sign-in, people sign in again with a code.
const notice = route.query.two_step === 'on'
  ? 'Two-step sign-in is on. Sign in again with your password and a code from your app.'
  : ''
// Set when the password was right and a code from the app comes next.
const challenge = ref(null)

function startAgain(message = '') {
  challenge.value = null
  password.value = ''
  errorMessage.value = message
}
const tenantName = ref('CallSign')
const isCustomDomain = ref(false)
const domainInfo = ref('')

onMounted(() => {
  // Check if already logged in
  if (auth.state.isAuthenticated) {
    router.push('/dialer')
    return
  }
  
  // Domain Detection for white-label
  const host = window.location.hostname
  const urlParams = new URLSearchParams(window.location.search)
  const domainParam = urlParams.get('domain')

  if (domainParam || (host !== 'localhost' && !host.includes('127.0.0.1'))) {
    isCustomDomain.value = true
    tenantName.value = domainParam ? domainParam.split('.')[0] : host.split('.')[0]
    tenantName.value = tenantName.value.charAt(0).toUpperCase() + tenantName.value.slice(1)
    domainInfo.value = domainParam || host
  }
})

const handleLogin = async () => {
  if (!username.value || !password.value) return
  
  isLoading.value = true
  errorMessage.value = ''
  
  try {
    // A ?domain= in the link names the tenant when the portal's address doesn't.
    const result = await auth.login(username.value, password.value, route.query.domain)
    
    if (result.mfaRequired) {
      challenge.value = result
    } else if (result.success) {
      signedIn()
    } else {
      errorMessage.value = result.error || 'Invalid credentials'
    }
  } catch (error) {
    errorMessage.value = error.message || 'Login failed. Please try again.'
  } finally {
    isLoading.value = false
  }
}

function signedIn() {
  challenge.value = null
  if (auth.state.user?.two_step_setup_required) {
    router.push('/setup-two-step')
    return
  }
  // Redirect based on role
  if (auth.hasRole(['system_admin', 'tenant_admin'])) {
    router.push('/admin')
  } else {
    router.push('/dialer')
  }
}
</script>
