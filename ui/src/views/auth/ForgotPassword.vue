<template>
  <SignInCard title="Forgot your password?">
    <p v-if="sent" role="status">{{ sent }} It works for an hour. Check your spam folder if it doesn't come.</p>
    <p v-else-if="!available">This server can't send password emails. Ask another admin to set a new password for you.</p>
    <form v-else @submit.prevent="ask">
      <p>For admin accounts. Enter your account's email address and we'll send you a link to choose a new password.</p>
      <p v-if="error" class="error-banner" role="alert">{{ error }}</p>
      <label for="forgot-email">Email address</label>
      <input class="input-field" id="forgot-email" v-model="email" type="email" autocomplete="email" autofocus required>
      <button class="btn-primary full-width" :disabled="busy || !email">{{ busy ? 'Sending…' : 'Send link' }}</button>
    </form>
    <p class="users">Signing in to the user portal with an extension? Your administrator sets that password.</p>
  </SignInCard>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { authAPI } from '@/services/api'
import SignInCard from '@/components/account/SignInCard.vue'

const email = ref('')
const available = ref(true)
const busy = ref(false)
const sent = ref('')
const error = ref('')

onMounted(async () => {
  try {
    available.value = (await authAPI.passwordResetOptions()).data.available
  } catch {
    // Asking says what's wrong.
  }
})

async function ask() {
  busy.value = true
  error.value = ''
  try {
    sent.value = (await authAPI.requestPasswordReset(email.value.trim())).data.message
  } catch (e) {
    error.value = e.message || "That didn't work. Try again."
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.users { margin: 20px 0 0; font-size: 12px; color: var(--text-muted); }
</style>
