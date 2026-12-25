<template>
  <div class="setup-container">
    <div class="setup-card">
      <div class="setup-head">
        <h1 class="setup-title">Set up two-step sign-in</h1>
        <p class="text-muted text-sm">
          {{ who }} must sign in with a code from an authenticator app as well as a password.
          Set it up now to continue. Any authenticator app works.
        </p>
      </div>

      <TwoStepSetup required @saved="done" />

      <div class="setup-foot">
        <span class="text-muted text-sm">Signed in as {{ name }}</span>
        <button class="link-btn" type="button" @click="signOut">Sign out</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import { useAuth } from '@/services/auth'
import TwoStepSetup from '@/components/account/TwoStepSetup.vue'

// The only page a sign-in gets when two-step sign-in is required and not
// set up yet. Once it's set up, the person signs in again with a code.
const router = useRouter()
const auth = useAuth()

const user = computed(() => auth.state.user || {})
const name = computed(() => user.value.email || user.value.username || '')
const isAdmin = computed(() => ['system_admin', 'tenant_admin'].includes(user.value.role))
const who = computed(() => {
  if (user.value.role === 'system_admin') return 'System admins'
  if (user.value.role === 'tenant_admin') return 'Admins in your organization'
  return 'Everyone in your organization'
})

async function leave(query) {
  const path = isAdmin.value ? '/admin/login' : '/login'
  await auth.logout()
  router.push({ path, query })
}

// The recovery codes are saved: sign in again, now with a code.
const done = () => leave({ two_step: 'on' })
const signOut = () => leave()
</script>

<style scoped>
.setup-container {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: var(--bg-app, #f8fafc);
}
.setup-card {
  width: 100%;
  max-width: 560px;
  background: var(--bg-card, #fff);
  border: 1px solid var(--border-color, #e2e8f0);
  border-radius: 12px;
  padding: 32px;
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.06);
}
.setup-head { margin-bottom: 24px; }
.setup-title {
  font-size: 20px;
  margin: 0 0 8px;
}
.setup-foot {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-top: 24px;
  padding-top: 16px;
  border-top: 1px solid var(--border-color, #e2e8f0);
}
.link-btn {
  background: none;
  border: none;
  padding: 4px 0;
  color: var(--primary-color, #6366f1);
  font-size: 13px;
  cursor: pointer;
}
.link-btn:hover { text-decoration: underline; }
</style>
