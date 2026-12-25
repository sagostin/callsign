<template>
  <div class="view-header">
    <div class="header-content">
      <h2>My account</h2>
      <p class="text-muted text-sm">{{ who }}</p>
    </div>
  </div>

  <div class="account-cards">
    <form class="card account-card" @submit.prevent="savePassword">
      <h3 class="card-title">Password</h3>
      <p class="text-muted text-sm">Changing it signs you out everywhere else.</p>
      <label class="field">
        <span class="form-label">Current password</span>
        <input v-model="pw.current" type="password" class="input" autocomplete="current-password" required />
      </label>
      <label class="field">
        <span class="form-label">New password</span>
        <input v-model="pw.next" type="password" class="input" autocomplete="new-password" minlength="8" required />
      </label>
      <label class="field">
        <span class="form-label">New password again</span>
        <input v-model="pw.again" type="password" class="input" autocomplete="new-password" minlength="8" required />
      </label>
      <p v-if="pwError" class="text-bad text-sm" role="alert">{{ pwError }}</p>
      <p v-if="pwDone" class="text-good text-sm" role="status">Password changed. Other browsers have been signed out.</p>
      <div>
        <button class="btn-primary" type="submit" :disabled="saving">{{ saving ? 'Saving…' : 'Change password' }}</button>
      </div>
    </form>

    <div class="card account-card">
      <TwoStepSetup @changed="sessionsKey++" />
    </div>

    <div class="card account-card">
      <SignedInSessions :key="sessionsKey" />
    </div>
  </div>
</template>

<script setup>
import { ref, computed } from 'vue'
import { useAuth } from '@/services/auth'
import { authAPI } from '@/services/api'
import SignedInSessions from '@/components/account/SignedInSessions.vue'
import TwoStepSetup from '@/components/account/TwoStepSetup.vue'

const auth = useAuth()
const who = computed(() => {
  const u = auth.state.user || {}
  return [u.username, u.email].filter(Boolean).join(' · ')
})

const pw = ref({ current: '', next: '', again: '' })
const saving = ref(false)
const pwError = ref('')
const pwDone = ref(false)
const sessionsKey = ref(0)

async function savePassword() {
  pwError.value = ''
  pwDone.value = false
  if (pw.value.next.length < 8) {
    pwError.value = 'The new password needs at least 8 characters.'
    return
  }
  if (pw.value.next !== pw.value.again) {
    pwError.value = "The new passwords don't match."
    return
  }
  saving.value = true
  try {
    await authAPI.changePassword(pw.value.current, pw.value.next)
    pw.value = { current: '', next: '', again: '' }
    pwDone.value = true
    sessionsKey.value++ // the others are gone now
  } catch (e) {
    pwError.value = e.message || "Couldn't change the password"
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.account-cards {
  display: grid;
  gap: var(--spacing-4);
  max-width: 760px;
}
.account-card {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-3);
  padding: var(--spacing-5);
}
.card-title {
  margin: 0;
  font-size: var(--text-base);
}
.field {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-1);
  max-width: 360px;
}
</style>
