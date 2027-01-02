<template>
  <SignInCard :title="done ? 'Password changed' : 'Choose a new password'">
    <template v-if="done">
      <p role="status">Your new password is set for <strong>{{ done.username }}</strong>, and you've been signed out everywhere.</p>
      <p v-if="elsewhere">Sign in at the address you normally use, {{ elsewhere }}.</p>
      <router-link v-else to="/admin/login" class="btn-primary full-width">Sign in</router-link>
    </template>
    <template v-else-if="!token">
      <p>{{ over || 'This page needs the link from the email. Open it again from there, or ask for a new one.' }}</p>
      <router-link to="/forgot-password" class="btn-primary full-width">Ask for a new link</router-link>
    </template>
    <form v-else @submit.prevent="save">
      <p v-if="error" class="error-banner" role="alert">{{ error }}</p>
      <label for="reset-new">New password</label>
      <input class="input-field" id="reset-new" v-model="password" type="password" autocomplete="new-password" autofocus required>
      <label for="reset-again">New password again</label>
      <input class="input-field" id="reset-again" v-model="again" type="password" autocomplete="new-password" required>
      <button class="btn-primary full-width" :disabled="busy || !password || !again">{{ busy ? 'Saving…' : 'Save password' }}</button>
    </form>
  </SignInCard>
</template>

<script setup>
import { ref, computed } from 'vue'
import { authAPI } from '@/services/api'
import SignInCard from '@/components/account/SignInCard.vue'

// The token comes after the #, which browsers don't send to any server.
// Take it out of the address bar and the history too.
const token = ref(new URLSearchParams(window.location.hash.slice(1)).get('token') || '')
if (token.value) window.history.replaceState(window.history.state, '', window.location.pathname)

const password = ref('')
const again = ref('')
const busy = ref(false)
const error = ref('')
const over = ref('')
const done = ref(null)

// A tenant's admins sign in at their tenant's address. On this computer any
// account can.
const elsewhere = computed(() => {
  const here = window.location.hostname
  const local = here === 'localhost' || here.startsWith('127.')
  return done.value?.domain && done.value.domain !== here && !local ? done.value.domain : ''
})

async function save() {
  error.value = ''
  if (password.value.length < 8) {
    error.value = 'Use at least 8 characters.'
    return
  }
  if (password.value !== again.value) {
    error.value = "The two passwords aren't the same."
    return
  }
  busy.value = true
  try {
    done.value = (await authAPI.confirmPasswordReset(token.value, password.value)).data
    token.value = ''
  } catch (e) {
    if (e.data?.code === 'link_over') {
      over.value = e.message
      token.value = ''
    } else {
      error.value = e.message || "That didn't work. Try again."
    }
  } finally {
    busy.value = false
  }
}
</script>
