<template>
  <p v-if="info.mail_server" class="hint server" :class="{ warn: info.mail_server === 'none' }">{{ serverText }}</p>
  <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button type="button" class="btn-link" @click="$emit('reload')">Try again</button></p>
  <template v-else-if="emails">
    <label v-if="emails.length" class="check"><input v-model="failedOnly" type="checkbox"> Only failed</label>
    <p v-if="!shown.length" class="hint">{{ emails.length ? 'No failed emails.' : 'No voicemail emails in the last 30 days. One is sent for each new message when its mailbox has an email address and email notices are on.' }}</p>
    <ul v-else class="emails">
      <li v-for="m in shown" :key="m.id">
        <div class="top">
          <strong>{{ m.to }}</strong>
          <span class="state" :class="m.status">{{ m.status === 'sent' ? 'Sent' : 'Failed' }}</span>
        </div>
        <div class="hint">{{ m.mailbox_name }} · from {{ caller(m) }} · {{ new Date(m.tried_at).toLocaleString() }}{{ m.tries > 1 ? ` · ${m.tries} tries` : '' }}</div>
        <div v-if="m.error" class="error">{{ m.error }}</div>
        <button v-if="m.can_retry" type="button" class="btn-link" :disabled="busy === m.id" @click="retry(m)">{{ busy === m.id ? 'Sending…' : 'Send again' }}</button>
      </li>
    </ul>
  </template>
</template>

<script setup>
import { ref, computed, inject } from 'vue'
import { voicemailAPI } from '../../services/api'

const props = defineProps({
  emails: { type: Array, default: null }, // null while loading
  info: { type: Object, default: () => ({}) },
  loadError: { type: String, default: '' },
})
const emit = defineEmits(['reload'])
const toast = inject('toast')
const failedOnly = ref(false)
const busy = ref(0)

const shown = computed(() => props.emails.filter((m) => !failedOnly.value || m.status === 'failed'))
const serverText = computed(() => ({
  system: "Emails go out through the system's mail server.",
  own: 'Emails go out through your own mail server, set in Tenant Settings.',
  none: 'No mail server is set up, so voicemail emails are not going out. Add one in Tenant Settings.',
})[props.info.mail_server])
const caller = (m) => (m.from_name && m.from_name !== m.from ? `${m.from_name} (${m.from})` : m.from || 'an unknown caller')

const retry = async (m) => {
  busy.value = m.id
  try {
    await voicemailAPI.retryEmail(m.id)
    toast?.success(`Email sent to ${m.to}`)
  } catch (e) {
    toast?.error(e.message, "The email couldn't be sent")
  }
  busy.value = 0
  emit('reload')
}
</script>

<style scoped>
.emails { list-style: none; margin: 0; padding: 0; }
.emails > li { padding: 14px 0; border-top: 1px solid var(--border-color); font-size: 13px; }
.emails > li:first-child { border-top: none; }
.top { display: flex; justify-content: space-between; flex-wrap: wrap; gap: 4px 16px; }
.top strong { overflow-wrap: anywhere; }
.state { font-weight: 600; color: #15803d; }
.state.failed, .error, .form-error { color: #b91c1c; }
.error { margin-top: 4px; font-size: 12px; overflow-wrap: anywhere; }
.form-error { font-size: 13px; }
.hint { margin: 2px 0 0; font-size: 12px; line-height: 1.5; color: var(--text-muted); }
.server { margin: 0 0 16px; font-size: 13px; }
.server.warn { color: #b45309; font-weight: 500; }
.check { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; cursor: pointer; }
.btn-link { margin-top: 6px; padding: 0; background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 600; cursor: pointer; }
.btn-link:disabled { opacity: 0.5; cursor: default; }
</style>
