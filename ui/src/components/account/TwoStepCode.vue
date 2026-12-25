<template>
  <form class="two-step" @submit.prevent="submit">
    <div v-if="error" class="error-banner">{{ error }}</div>

    <p class="two-step-lead">
      <template v-if="!recovery">Enter the 6-digit code from your authenticator app.</template>
      <template v-else>Enter one of your recovery codes. Each one works once.</template>
    </p>

    <div class="form-group">
      <label for="two-step-code">{{ recovery ? 'Recovery code' : 'Code' }}</label>
      <input
        id="two-step-code"
        ref="input"
        v-model="code"
        class="input-field code-field"
        :inputmode="recovery ? 'text' : 'numeric'"
        :autocomplete="recovery ? 'off' : 'one-time-code'"
        :placeholder="recovery ? 'xxxxx-xxxxx' : '123456'"
        :maxlength="recovery ? 14 : 7"
        :disabled="busy"
        spellcheck="false"
      >
    </div>

    <button type="submit" class="btn-primary full-width" :disabled="busy || !ready">
      <span v-if="busy" class="spinner"></span>
      <span v-else>Verify</span>
    </button>

    <div class="two-step-links">
      <button type="button" class="link-btn" @click="toggle">
        {{ recovery ? 'Use a code from the app' : 'Use a recovery code' }}
      </button>
      <button type="button" class="link-btn" @click="$emit('cancel')">Start again</button>
    </div>
  </form>
</template>

<script setup>
import { ref, computed, onMounted, nextTick } from 'vue'

// The second step of signing in. The parent passes verify(code), which
// returns the auth service's result; on success it emits done.
const props = defineProps({
  verify: { type: Function, required: true },
})
const emit = defineEmits(['done', 'cancel', 'expired'])

const code = ref('')
const recovery = ref(false)
const busy = ref(false)
const error = ref('')
const input = ref(null)

const ready = computed(() => {
  const c = code.value.replace(/[\s-]/g, '')
  return recovery.value ? c.length === 10 : /^\d{6}$/.test(c)
})

onMounted(() => input.value?.focus())

async function toggle() {
  recovery.value = !recovery.value
  code.value = ''
  error.value = ''
  await nextTick()
  input.value?.focus()
}

async function submit() {
  if (!ready.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await props.verify(code.value.trim())
    if (result.success) {
      emit('done', result)
      return
    }
    if (/timed out/i.test(result.error || '')) {
      emit('expired', result.error)
      return
    }
    error.value = result.error || "That code isn't right."
    code.value = ''
    await nextTick()
    input.value?.focus()
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.two-step-lead {
  font-size: 14px;
  color: var(--text-muted, #64748b);
  margin: 0 0 16px;
}
.code-field {
  font-family: var(--font-mono, ui-monospace, monospace);
  font-size: 20px;
  letter-spacing: 0.2em;
  text-align: center;
}
.two-step-links {
  display: flex;
  justify-content: space-between;
  margin-top: 16px;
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
.error-banner {
  background: rgba(239, 68, 68, 0.1);
  border: 1px solid rgba(239, 68, 68, 0.3);
  color: #ef4444;
  padding: 10px 12px;
  border-radius: 6px;
  font-size: 13px;
  margin-bottom: 16px;
}
</style>
