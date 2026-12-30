<template>
  <div class="fm cs-form">
    <section class="fm-card">
      <header class="fm-head">
        <div>
          <h3>Email to fax</h3>
          <p class="fm-sub">
            People on the allowed list email a document to this mailbox and it's faxed from this box. The fax number goes
            at the start of the subject, for example <code>{{ locale.example }} Contract</code>, or in the address as
            <code>name{{ locale.example }}@…</code> where the mail server supports it. Attachments are faxed: PDF, Word, PNG, JPEG or TIFF.
          </p>
        </div>
        <label class="fm-switch">
          <input type="checkbox" v-model="form.enabled" :disabled="!loaded" />
          {{ form.enabled ? 'On' : 'Off' }}
        </label>
      </header>

      <div v-if="loadError" class="fm-error" role="alert">{{ loadError }}</div>

      <template v-else-if="loaded">
        <div v-if="status.lastChecked || status.lastError" class="fm-status" :class="{ bad: status.lastError }">
          <template v-if="status.lastError">Last check failed: {{ status.lastError }}</template>
          <template v-else>Checked {{ when(status.lastChecked) }}.<template v-if="status.lastFax"> Last fax from email {{ when(status.lastFax) }}.</template></template>
          <span v-if="status.lastNote" class="fm-status-note">{{ status.lastNote }}</span>
        </div>

        <fieldset class="fm-group">
          <legend>Mailbox</legend>
          <div class="fm-row fm-row--server">
            <label class="fm-field">
              <span>Mail server (IMAP)</span>
              <input v-model.trim="form.host" class="input-field" placeholder="imap.example.com" autocomplete="off" />
            </label>
            <label class="fm-field">
              <span>Security</span>
              <select v-model="form.security" class="input-field" @change="defaultPort">
                <option value="tls">TLS</option>
                <option value="starttls">STARTTLS</option>
                <option value="none">None</option>
              </select>
            </label>
            <label class="fm-field">
              <span>Port</span>
              <input v-model.number="form.port" type="number" min="1" max="65535" class="input-field" />
            </label>
          </div>
          <div class="fm-row fm-row--login">
            <label class="fm-field">
              <span>Login</span>
              <input v-model.trim="form.username" class="input-field" placeholder="fax@example.com" autocomplete="off" />
            </label>
            <label class="fm-field">
              <span>Password</span>
              <input v-model="form.password" type="password" class="input-field" autocomplete="new-password"
                :placeholder="passwordSet ? 'Saved' : ''" :aria-describedby="passwordSet ? 'fm-pw-hint' : undefined" />
            </label>
            <label class="fm-field">
              <span>Folder</span>
              <input v-model.trim="form.folder" class="input-field" placeholder="INBOX" />
            </label>
          </div>
          <p v-if="passwordSet" id="fm-pw-hint" class="fm-note fm-pw-hint">The password is saved. Leave it blank to keep it.</p>
          <p v-if="form.security === 'none'" class="fm-warn">Without TLS the password and the faxes cross the network unencrypted.</p>
          <div class="fm-test">
            <button class="btn btn-secondary" type="button" @click="test" :disabled="testing">{{ testing ? 'Connecting…' : 'Test connection' }}</button>
            <span v-if="testResult" :class="testResult.ok ? 'fm-ok' : 'fm-bad'" role="status">{{ testResult.text }}</span>
          </div>
        </fieldset>

        <fieldset class="fm-group">
          <legend>Who may fax by email</legend>
          <label class="fm-field">
            <span>Allowed senders</span>
            <textarea v-model="form.senders" class="input-field" rows="3" placeholder="ann@example.com&#10;@clinic.example"></textarea>
          </label>
          <p class="fm-note">One address or <code>@domain</code> per line. Email from anyone else is ignored. Email the mail server marks as forged is ignored too.</p>
        </fieldset>

        <label class="fm-check">
          <input type="checkbox" v-model="form.coverFromBody" />
          Put the email's text on a cover page
        </label>
        <p class="fm-note">
          New email is checked every {{ everyLabel }} and marked read once handled. If a fax can't be sent (no number,
          no attachment, a file that can't be read), the sender gets a reply saying why. How each fax goes is reported
          to the sender as set under Delivery.
        </p>

        <div v-if="saveError" class="fm-error" role="alert">{{ saveError }}</div>
        <div class="fm-actions">
          <button class="btn btn-primary" @click="save" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</button>
        </div>
      </template>
    </section>
  </div>
</template>

<script setup>
import { ref, computed, onMounted } from 'vue'
import { faxAPI } from '@/services/api'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const props = defineProps({ boxId: { type: Number, required: true } })

const loaded = ref(false)
const loadError = ref('')
const saveError = ref('')
const saving = ref(false)
const testing = ref(false)
const testResult = ref(null)
const passwordSet = ref(false)
const everySeconds = ref(60)
const status = ref({})
const form = ref({
  enabled: false, host: '', port: 993, security: 'tls', username: '', password: '',
  folder: 'INBOX', senders: '', coverFromBody: true,
})

const everyLabel = computed(() => (everySeconds.value === 60 ? 'minute' : `${everySeconds.value} seconds`))
const errText = (e) => e.response?.data?.error || e.message || 'Unknown error'
const when = (t) => new Date(t).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })

const apply = (data) => {
  const mb = data.mailbox || {}
  form.value = {
    enabled: !!mb.enabled, host: mb.host || '', port: mb.port || 993, security: mb.security || 'tls',
    username: mb.username || '', password: '', folder: mb.folder || 'INBOX',
    senders: (mb.allowed_senders || []).join('\n'), coverFromBody: mb.cover_from_body !== false,
  }
  passwordSet.value = !!data.password_set
  everySeconds.value = data.check_every_seconds || 60
  status.value = { lastChecked: mb.last_checked_at, lastError: mb.last_error, lastNote: mb.last_note, lastFax: mb.last_fax_at }
}

onMounted(async () => {
  try {
    const { data } = await faxAPI.getMailbox(props.boxId)
    apply(data)
  } catch (e) {
    loadError.value = `Couldn't load the mailbox: ${errText(e)}`
  } finally {
    loaded.value = true
  }
})

const defaultPort = () => {
  if ([993, 143].includes(form.value.port)) form.value.port = form.value.security === 'tls' ? 993 : 143
}

const payload = () => ({
  enabled: form.value.enabled, host: form.value.host, port: form.value.port, security: form.value.security,
  username: form.value.username, password: form.value.password, folder: form.value.folder,
  allowed_senders: form.value.senders.split(/[\n,;]+/).map(s => s.trim()).filter(Boolean),
  cover_from_body: form.value.coverFromBody,
})

const test = async () => {
  testing.value = true
  testResult.value = null
  try {
    const { data } = await faxAPI.testMailbox(props.boxId, payload())
    testResult.value = data.ok
      ? { ok: true, text: `Connected. ${data.unread} unread ${data.unread === 1 ? 'email' : 'emails'} in the folder.` }
      : { ok: false, text: data.error }
  } catch (e) {
    testResult.value = { ok: false, text: errText(e) }
  } finally {
    testing.value = false
  }
}

const save = async () => {
  saving.value = true
  saveError.value = ''
  try {
    const { data } = await faxAPI.saveMailbox(props.boxId, payload())
    apply(data)
  } catch (e) {
    saveError.value = errText(e)
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.fm { display: flex; flex-direction: column; gap: 16px; }
.fm-card { background: white; border: 1px solid var(--border-color); border-radius: 8px; padding: 16px 20px; min-width: 0; }
.fm-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 12px; }
.fm-head h3 { margin: 0; font-size: 15px; }
.fm-sub { margin: 4px 0 0; font-size: 12px; color: var(--text-muted); max-width: 72ch; line-height: 1.5; }
.fm-sub code, .fm-note code { font-size: 11px; background: #f1f5f9; padding: 1px 4px; border-radius: 3px; }
.fm-switch { display: flex; align-items: center; gap: 6px; font-size: 13px; font-weight: 600; white-space: nowrap; }
.fm-status { font-size: 12px; background: var(--status-good-bg); border: 1px solid var(--status-good-subtle); color: var(--status-good); border-radius: 6px; padding: 8px 10px; margin-bottom: 12px; display: flex; flex-direction: column; gap: 2px; }
.fm-status.bad { background: var(--status-bad-bg); border-color: var(--status-bad-subtle); color: var(--status-bad); }
.fm-status-note { color: var(--text-muted); }
.fm-group { border: none; padding: 0; margin: 0 0 14px; }
.fm-group legend { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); margin-bottom: 8px; }
.fm-row { display: grid; gap: 12px; margin-bottom: 10px; }
.fm-row--server { grid-template-columns: minmax(0, 1fr) 130px 96px; }
.fm-row--login { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) 130px; }
@media (max-width: 720px) { .fm-row--server, .fm-row--login { grid-template-columns: minmax(0, 1fr); } }
.fm-field { display: flex; flex-direction: column; gap: 4px; min-width: 0; font-size: 12px; font-weight: 500; }
.fm-note { font-size: 12px; color: var(--text-muted); margin: 4px 0 0; max-width: 72ch; line-height: 1.5; }
.fm-pw-hint { margin: -4px 0 8px; }
.fm-warn { font-size: 12px; color: var(--status-warn); margin: 0 0 8px; }
.fm-test { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
.fm-ok { font-size: 12px; color: var(--status-good); }
.fm-bad { font-size: 12px; color: var(--status-bad); }
.fm-check { display: flex; align-items: center; gap: 8px; font-size: 13px; margin-top: 4px; }
.fm-error { font-size: 13px; color: var(--status-bad); margin-top: 10px; }
.fm-actions { display: flex; justify-content: flex-end; margin-top: 12px; }
</style>
