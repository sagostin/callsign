<template>
  <section class="two-step-setup">
    <div class="ts-head">
      <div>
        <h3 class="ts-title">
          Two-step sign-in
          <span v-if="status.enabled" class="badge badge-good">On</span>
        </h3>
        <p class="text-muted text-sm">
          After your password, signing in asks for a code from an authenticator app on your phone, so a stolen password isn't enough.
        </p>
      </div>
    </div>

    <p v-if="error" class="text-bad text-sm" role="alert">{{ error }}</p>
    <p v-if="loading" class="text-muted text-sm">Loading…</p>

    <!-- Recovery codes: shown once, right after they're made -->
    <div v-else-if="codes.length" class="ts-step">
      <p class="ts-strong">Save your recovery codes</p>
      <p class="text-muted text-sm">
        If you lose your phone, each of these signs you in once. This is the only time they're shown: keep them somewhere safe, like a password manager.
      </p>
      <ol class="ts-codes">
        <li v-for="c in codes" :key="c"><code>{{ c }}</code></li>
      </ol>
      <div class="ts-actions">
        <button class="btn-secondary" type="button" @click="copyCodes">{{ copied ? 'Copied' : 'Copy' }}</button>
        <button class="btn-secondary" type="button" @click="downloadCodes">Download</button>
        <button class="btn-primary" type="button" @click="codesSaved">I've saved them</button>
      </div>
    </div>

    <!-- Setting it up: scan or type the key, then enter a code -->
    <form v-else-if="setup" class="ts-step" @submit.prevent="confirm">
      <p class="ts-strong">1. Add CallSign to your authenticator app</p>
      <p class="text-muted text-sm">
        In the app, choose to add an account and enter this key. On the phone you're setting up, you can
        <a :href="setup.uri">open it in the app</a> instead.
      </p>
      <div class="ts-key">
        <code>{{ groupedKey }}</code>
        <button class="btn-link" type="button" @click="copyKey">{{ keyCopied ? 'Copied' : 'Copy key' }}</button>
      </div>
      <p class="ts-strong">2. Enter the code the app shows</p>
      <label class="field ts-code">
        <span class="form-label">Code</span>
        <input
          ref="codeInput"
          v-model="code"
          class="input ts-code-input"
          inputmode="numeric"
          autocomplete="one-time-code"
          maxlength="7"
          placeholder="123456"
          required
        >
      </label>
      <div class="ts-actions">
        <button class="btn-primary" type="submit" :disabled="busy || !/^\d{6}$/.test(code.replace(/\s/g, ''))">
          {{ busy ? 'Checking…' : 'Turn on' }}
        </button>
        <button class="btn-secondary" type="button" :disabled="busy" @click="cancel">Cancel</button>
      </div>
    </form>

    <!-- The password, before any change -->
    <form v-else-if="asking" class="ts-step" @submit.prevent="withPassword">
      <p class="text-sm">{{ asking.lead }}</p>
      <label class="field">
        <span class="form-label">Current password</span>
        <input ref="pwInput" v-model="password" type="password" class="input" autocomplete="current-password" required>
      </label>
      <div class="ts-actions">
        <button :class="asking.danger ? 'btn-danger' : 'btn-primary'" type="submit" :disabled="busy || !password">
          {{ busy ? 'Working…' : asking.button }}
        </button>
        <button class="btn-secondary" type="button" :disabled="busy" @click="cancel">Cancel</button>
      </div>
    </form>

    <!-- On -->
    <div v-else-if="status.enabled" class="ts-step">
      <p class="text-sm">
        {{ status.factor?.name || 'Authenticator app' }}, set up {{ day(status.factor?.confirmed_at) }}<template v-if="status.factor?.last_used_at">, last used {{ day(status.factor.last_used_at) }}</template>.
      </p>
      <p class="text-sm" :class="status.recovery_codes_left < 3 ? 'text-bad' : 'text-muted'">
        {{ status.recovery_codes_left }} of 10 recovery codes left.
      </p>
      <div class="ts-actions">
        <button class="btn-secondary" type="button" @click="ask('codes')">New recovery codes</button>
        <button class="btn-secondary" type="button" @click="ask('start')">Use a different phone</button>
        <button class="btn-link danger" type="button" @click="ask('off')">Turn off</button>
      </div>
    </div>

    <!-- Off -->
    <div v-else-if="!required" class="ts-actions">
      <button class="btn-primary" type="button" @click="ask('start')">Set up two-step sign-in</button>
    </div>
  </section>
</template>

<script setup>
import { ref, computed, onMounted, nextTick } from 'vue'
import { authAPI } from '@/services/api'

const props = defineProps({
  // Two-step sign-in is required and this sign-in can only set it up.
  required: { type: Boolean, default: false },
})
const emit = defineEmits(['changed', 'saved'])

const status = ref({ enabled: false, recovery_codes_left: 0 })
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const asking = ref(null) // { kind, lead, button, danger }
const password = ref('')
const setup = ref(null) // { id, secret, uri }
const code = ref('')
const codes = ref([])
const copied = ref(false)
const keyCopied = ref(false)
const pwInput = ref(null)
const codeInput = ref(null)

const groupedKey = computed(() => (setup.value?.secret || '').replace(/(.{4})/g, '$1 ').trim())

const asks = {
  start: { lead: 'Enter your password to set up an authenticator app.', button: 'Continue' },
  codes: { lead: 'New recovery codes replace the old ones, which stop working. Enter your password.', button: 'Make new codes' },
  off: { lead: 'Signing in will need only your password. Enter it to turn two-step sign-in off.', button: 'Turn off', danger: true },
}

async function load() {
  loading.value = true
  try {
    const r = await authAPI.mfa()
    status.value = r.data || { enabled: false }
  } catch (e) {
    error.value = e.message || "Couldn't load this"
  } finally {
    loading.value = false
  }
}

async function ask(kind) {
  error.value = ''
  password.value = ''
  asking.value = { kind, ...asks[kind] }
  await nextTick()
  pwInput.value?.focus()
}

function cancel() {
  asking.value = null
  setup.value = null
  password.value = ''
  code.value = ''
  error.value = ''
}

async function withPassword() {
  busy.value = true
  error.value = ''
  try {
    const kind = asking.value.kind
    if (kind === 'start') {
      const r = await authAPI.startTotp(password.value)
      setup.value = r.data
      asking.value = null
      await nextTick()
      codeInput.value?.focus()
    } else if (kind === 'codes') {
      const r = await authAPI.newRecoveryCodes(password.value)
      codes.value = r.data.recovery_codes || []
      asking.value = null
    } else if (kind === 'off') {
      await authAPI.turnOffMfa(password.value)
      asking.value = null
      await load()
      emit('changed')
    }
    password.value = ''
  } catch (e) {
    error.value = e.message || 'That didn\'t work'
  } finally {
    busy.value = false
  }
}

async function confirm() {
  busy.value = true
  error.value = ''
  try {
    const r = await authAPI.confirmTotp(setup.value.id, code.value.replace(/\s/g, ''))
    setup.value = null
    code.value = ''
    codes.value = r.data.recovery_codes || []
    await load()
    // Turning it on signs the account out everywhere else.
    emit('changed')
  } catch (e) {
    error.value = e.message || "That code isn't right"
    code.value = ''
  } finally {
    busy.value = false
  }
}

function codesSaved() {
  codes.value = []
  copied.value = false
  emit('saved')
  load()
}

async function copyText(text, flag) {
  try {
    await navigator.clipboard.writeText(text)
    flag.value = true
    setTimeout(() => { flag.value = false }, 2000)
  } catch {
    error.value = "Couldn't copy: select the text and copy it instead"
  }
}

const copyCodes = () => copyText(codes.value.join('\n'), copied)
const copyKey = () => copyText(setup.value.secret, keyCopied)

function downloadCodes() {
  const text = 'CallSign recovery codes\nEach code signs you in once.\n\n' + codes.value.join('\n') + '\n'
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }))
  const a = document.createElement('a')
  a.href = url
  a.download = 'callsign-recovery-codes.txt'
  a.click()
  URL.revokeObjectURL(url)
}

function day(t) {
  return t ? new Date(t).toLocaleDateString() : ''
}

onMounted(async () => {
  await load()
  // Required: go straight to setting it up.
  if (props.required && !status.value.enabled) ask('start')
})
</script>

<style scoped>
.ts-title {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 0 4px;
  font-size: var(--text-base);
}
.ts-head { margin-bottom: var(--spacing-4); }
.ts-step {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-3, 12px);
}
.ts-strong { font-weight: 600; margin: 0; }
.ts-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.ts-key {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 14px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  background: var(--bg-secondary, transparent);
}
.ts-key code {
  font-family: var(--font-mono, ui-monospace, monospace);
  font-size: 15px;
  letter-spacing: 0.05em;
  word-break: break-all;
  flex: 1;
}
.ts-code { max-width: 200px; }
.ts-code-input {
  font-family: var(--font-mono, ui-monospace, monospace);
  font-size: 18px;
  letter-spacing: 0.2em;
}
.ts-codes {
  display: grid;
  grid-template-columns: repeat(2, max-content);
  gap: 6px 32px;
  margin: 0;
  padding: 12px 14px 12px 34px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
}
.ts-codes code {
  font-family: var(--font-mono, ui-monospace, monospace);
  font-size: 14px;
}
.field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-width: 320px;
}
.btn-link {
  background: none;
  border: none;
  color: var(--primary-color);
  cursor: pointer;
  font: inherit;
  padding: 4px 6px;
}
.btn-link.danger { color: var(--danger-color, #ef4444); }
</style>
