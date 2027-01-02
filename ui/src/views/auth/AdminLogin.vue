<template>
  <div class="login-container">
    <div class="login-card">
      <div class="brand-header">
        <div class="logo-box">C</div>
        <h1 class="brand-title">CallSign</h1>
        <p class="text-muted">Admin portal</p>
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
          <label for="admin-login-username">Username</label>
          <input id="admin-login-username"
            v-model="username"
            type="text" 
            class="input-field" 
            autofocus
            :disabled="isLoading"
          >
        </div>

        <div class="form-group">
          <label for="admin-login-password">Password</label>
          <input id="admin-login-password"
            v-model="password"
            type="password" 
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

        <template v-if="providers.length">
          <div class="sso-divider"><span>or</span></div>
          <a
            v-for="p in providers"
            :key="p.id"
            class="btn-secondary full-width sso-button"
            :href="`/api/auth/sso/${p.id}/start`"
          >
            Sign in with {{ p.name }}<span v-if="p.system" class="text-muted"> (system admins)</span>
          </a>
        </template>
      </form>
      
      <div class="footer-links">
        <router-link v-if="!challenge" to="/forgot-password">Forgot password?</router-link>
        <router-link to="/login">User portal</router-link>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useAuth } from '@/services/auth'
import { authAPI } from '@/services/api'
import TwoStepCode from '@/components/account/TwoStepCode.vue'

const router = useRouter()
const auth = useAuth()

const username = ref('')
const password = ref('')
const isLoading = ref(false)
const errorMessage = ref('')
// After setting up two-step sign-in, people sign in again with a code.
const notice = useRoute().query.two_step === 'on'
  ? 'Two-step sign-in is on. Sign in again with your password and a code from your app.'
  : ''
// Set when the password was right and a code from the app comes next.
const challenge = ref(null)

function startAgain(message = '') {
  challenge.value = null
  password.value = ''
  errorMessage.value = message
}

// Single sign-on providers for this address
const providers = ref([])

onMounted(async () => {
  // Back from a provider: a one-time code (or a message) in the fragment,
  // which never reaches a server.
  const hash = new URLSearchParams(window.location.hash.slice(1))
  if (hash.has('sso') || hash.has('sso_error')) {
    history.replaceState(null, '', window.location.pathname + window.location.search)
    if (hash.get('sso_error')) {
      errorMessage.value = hash.get('sso_error')
    } else {
      await finishSSO(hash.get('sso'))
      return
    }
  }
  // Check if already logged in as admin
  if (auth.state.isAuthenticated && auth.hasRole(['system_admin', 'tenant_admin'])) {
    router.push('/admin')
    return
  }
  try {
    const res = await authAPI.ssoOptions(window.location.hostname)
    providers.value = res.data || []
  } catch {
    providers.value = []
  }
})

async function finishSSO(code) {
  isLoading.value = true
  try {
    const result = await auth.ssoSignIn(code)
    if (result.mfaRequired) {
      challenge.value = result
    } else if (result.success) {
      signedIn()
    } else {
      errorMessage.value = result.error || 'The sign-in didn\'t finish. Try again.'
    }
  } finally {
    isLoading.value = false
  }
}

const handleLogin = async () => {
  if (!username.value || !password.value) return
  
  isLoading.value = true
  errorMessage.value = ''
  
  try {
    const result = await auth.adminLogin(username.value, password.value)
    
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
  if (auth.hasRole('system_admin')) {
    router.push('/system')
  } else if (auth.hasRole('tenant_admin')) {
    router.push('/admin')
  } else {
    // Regular user trying admin login
    errorMessage.value = 'Access denied. Admin privileges required.'
    auth.logout()
  }
}
</script>
