<template>
  <div class="login-container">
    <div class="login-card">
      <div class="brand-header">
        <div class="logo-box admin">A</div>
        <h1 class="brand-title">Admin Portal</h1>
        <p class="text-muted">System & Tenant Administration</p>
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
            placeholder="admin" 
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
            placeholder="••••••"
            :disabled="isLoading"
          >
        </div>

        <button 
          type="submit"
          class="btn-primary full-width" 
          :disabled="isLoading || !username || !password"
        >
          <span v-if="isLoading" class="spinner"></span>
          <span v-else>Login</span>
        </button>

        <template v-if="providers.length">
          <div class="sso-divider"><span>or</span></div>
          <a
            v-for="p in providers"
            :key="p.id"
            class="btn-secondary full-width sso-button"
            :href="`/api/auth/sso/${p.id}/start`"
          >
            Sign in with {{ p.name }}<span v-if="p.system" class="sso-note"> (system admins)</span>
          </a>
        </template>
      </form>
      
      <div class="footer-links">
        <router-link v-if="!challenge" to="/forgot-password">Forgot password?</router-link>
        <router-link to="/login">Switch to User Portal</router-link>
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

<style scoped>
.sso-divider {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 18px 0 12px;
  color: #94a3b8;
  font-size: 12px;
}
.sso-divider::before, .sso-divider::after {
  content: '';
  flex: 1;
  height: 1px;
  background: rgba(255, 255, 255, 0.1);
}
.sso-button {
  display: block;
  text-align: center;
  text-decoration: none;
  margin-top: 8px;
}
.sso-note {
  opacity: 0.7;
  font-size: 12px;
}
.notice-banner {
  background: rgba(34, 197, 94, 0.1);
  border: 1px solid rgba(34, 197, 94, 0.3);
  color: #15803d;
  padding: 10px 12px;
  border-radius: 6px;
  font-size: 13px;
  margin-bottom: 16px;
}
.login-container {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  background: linear-gradient(135deg, #0f172a 0%, #1e1e2e 100%);
}

.login-card {
  background: #1e293b;
  padding: 40px;
  border-radius: 12px;
  box-shadow: 0 25px 50px -12px rgba(0, 0, 0, 0.5);
  width: 100%;
  max-width: 380px;
  border: 1px solid rgba(255, 255, 255, 0.1);
}

.brand-header {
  text-align: center;
  margin-bottom: 32px;
}

.logo-box {
  width: 56px;
  height: 56px;
  background: linear-gradient(135deg, #475569, #64748b);
  color: white;
  font-size: 28px;
  font-weight: bold;
  border-radius: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
  margin: 0 auto 16px;
}

.brand-title {
  color: #f8fafc;
  font-size: 1.75rem;
  font-weight: 700;
  margin-bottom: 4px;
}

.error-banner {
  background: rgba(239, 68, 68, 0.15);
  border: 1px solid #ef4444;
  color: #fca5a5;
  padding: 12px;
  border-radius: 8px;
  margin-bottom: 16px;
  font-size: 14px;
  text-align: center;
}

.form-group {
  margin-bottom: 20px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

label {
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.5px;
  color: #94a3b8;
}

.input-field {
  padding: 14px 16px;
  border: 1px solid #334155;
  border-radius: 8px;
  font-size: 15px;
  outline: none;
  background: #0f172a;
  color: #f8fafc;
  transition: border-color 0.2s, box-shadow 0.2s;
}

.input-field:focus { 
  border-color: #64748b;
  box-shadow: 0 0 0 3px rgba(100, 116, 139, 0.2);
}

.input-field:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.btn-primary {
  background: linear-gradient(135deg, #475569, #64748b);
  color: white;
  border: none;
  padding: 14px;
  border-radius: 8px;
  font-weight: 600;
  cursor: pointer;
  margin-top: 8px;
  font-size: 15px;
  transition: transform 0.2s, box-shadow 0.2s;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.btn-primary:hover:not(:disabled) {
  transform: translateY(-1px);
  box-shadow: 0 10px 20px -5px rgba(0, 0, 0, 0.3);
}

.btn-primary:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.full-width { width: 100%; }

.spinner {
  width: 18px;
  height: 18px;
  border: 2px solid rgba(255, 255, 255, 0.3);
  border-top-color: white;
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}

@keyframes spin {
  to { transform: rotate(360deg); }
}

.footer-links {
  margin-top: 24px;
  text-align: center;
  font-size: 13px;
}

.footer-links a + a::before { content: '·'; margin: 0 8px; }

.footer-links a { 
  color: #94a3b8; 
  text-decoration: none;
  transition: color 0.2s;
}

.footer-links a:hover { color: #cbd5e1; }

.text-muted { color: #94a3b8; font-size: 14px; }
</style>
