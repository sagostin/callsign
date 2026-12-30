<template>
  <div class="ak cs-form">
    <!-- The new key's token: shown once -->
    <div v-if="created" class="ak-token" role="status">
      <div class="ak-token-head">
        <KeyRoundIcon class="ak-token-icon" aria-hidden="true" />
        <div>
          <strong>Copy the key for {{ created.name }} now</strong>
          <p>It won't be shown again. If it's lost, revoke it and make a new one.</p>
        </div>
      </div>
      <div class="ak-token-row">
        <code class="ak-token-value">{{ created.token }}</code>
        <button class="btn btn-secondary" type="button" @click="copyToken">{{ copied ? 'Copied' : 'Copy' }}</button>
      </div>
      <button class="ak-link" type="button" @click="created = null">I've saved it</button>
    </div>

    <div class="ak-bar">
      <p class="ak-intro">
        Keys let other systems use the public API: billing, a records system, scripts.
        Send one as <code>Authorization: Bearer csk_…</code> to <code>/api/v1</code>.
        <a href="/api/v1/openapi.json" target="_blank" rel="noopener">API reference (OpenAPI)</a>
      </p>
      <button v-if="!form" class="btn btn-primary" type="button" @click="startCreate">
        <PlusIcon class="ak-btn-icon" aria-hidden="true" /> New key
      </button>
    </div>

    <!-- Create / edit -->
    <section v-if="form" class="fs ak-form" :aria-label="form.id ? 'Edit key' : 'New key'">
      <div class="fs-head">
        <div>
          <h4 class="fs-title">{{ form.id ? `Edit ${form.originalName}` : 'New key' }}</h4>
          <p class="fs-desc">Give each system its own key, with only what it needs, so one can be revoked without touching the others.</p>
        </div>
      </div>
      <div class="fs-body fs-cols-2">
        <label class="ff ff--full">
          <span class="ff-label">Name</span>
          <input v-model="form.name" class="input-field" maxlength="100" placeholder="Billing export" />
        </label>

        <fieldset class="ff ff--full ak-fieldset">
          <legend class="ff-label">What it may do</legend>
          <label v-for="s in scopes" :key="s.key" class="form-check">
            <input type="checkbox" :value="s.key" v-model="form.scopes" />
            <span class="form-check-text">
              <span class="form-check-title">{{ s.label }} <code class="ak-scope">{{ s.key }}</code></span>
              <span class="form-check-desc">{{ s.help }}</span>
            </span>
          </label>
        </fieldset>

        <fieldset v-if="usesFax && boxes.length" class="ff ff--full ak-fieldset">
          <legend class="ff-label">Fax boxes</legend>
          <label class="form-check">
            <input type="radio" :value="false" v-model="form.limitBoxes" />
            <span class="form-check-text"><span class="form-check-title">All fax boxes</span></span>
          </label>
          <label class="form-check">
            <input type="radio" :value="true" v-model="form.limitBoxes" />
            <span class="form-check-text"><span class="form-check-title">Only these</span></span>
          </label>
          <div v-if="form.limitBoxes" class="ak-boxes">
            <label v-for="b in boxes" :key="b.id" class="form-check">
              <input type="checkbox" :value="b.id" v-model="form.faxBoxes" />
              <span class="form-check-text"><span class="form-check-title">{{ b.name }}</span><span class="form-check-desc">{{ b.did || 'No number' }}</span></span>
            </label>
          </div>
        </fieldset>

        <fieldset v-if="usesExtensions" class="ff ff--full ak-fieldset">
          <legend class="ff-label">Extensions</legend>
          <label class="form-check">
            <input type="radio" :value="false" v-model="form.limitTags" />
            <span class="form-check-text"><span class="form-check-title">All extensions</span></span>
          </label>
          <label class="form-check">
            <input type="radio" :value="true" v-model="form.limitTags" />
            <span class="form-check-text">
              <span class="form-check-title">Only extensions tagged</span>
              <span class="form-check-desc">Anything else gets 403. Tags are set on each extension.</span>
            </span>
          </label>
          <input v-if="form.limitTags" v-model="form.tagsText" class="input-field ak-tags" placeholder="room, lobby"
            spellcheck="false" aria-label="Tags, separated by commas" />
        </fieldset>

        <fieldset v-if="usesCalls" class="ff ff--full ak-fieldset">
          <legend class="ff-label">Calls</legend>
          <label class="form-check">
            <input type="checkbox" v-model="form.allowExternal" />
            <span class="form-check-text">
              <span class="form-check-title">May call outside numbers</span>
              <span class="form-check-desc">Otherwise only the tenant's extensions. The ringing extension's call permissions still apply.</span>
            </span>
          </label>
          <label class="ak-inline">
            <span>At most</span>
            <input v-model.number="form.maxCalls" type="number" min="1" max="50" class="input-field ak-num" aria-label="Calls under way at once" />
            <span>calls under way at once</span>
          </label>
        </fieldset>

        <label class="ff">
          <span class="ff-label">Allowed addresses <span class="ff-opt">optional</span></span>
          <textarea v-model="form.ips" class="input-field mono" rows="2" placeholder="Any address"></textarea>
          <span class="ff-hint">IP addresses or ranges (such as 10.20.0.0/16), one per line.</span>
        </label>
        <label class="ff">
          <span class="ff-label">Expires <span class="ff-opt">optional</span></span>
          <input v-model="form.expires" type="date" class="input-field" :min="tomorrow" />
          <span class="ff-hint">The key stops working at the start of this day.</span>
        </label>
      </div>
      <p v-if="formError" class="ff-error ak-form-error" role="alert">{{ formError }}</p>
      <div class="ak-form-actions">
        <button class="btn btn-secondary" type="button" @click="form = null">Cancel</button>
        <button class="btn btn-primary" type="button" @click="save" :disabled="saving">
          {{ saving ? 'Saving…' : form.id ? 'Save' : 'Create key' }}
        </button>
      </div>
    </section>

    <div v-if="loadError" class="ff-error" role="alert">{{ loadError }}</div>
    <p v-else-if="loaded && !keys.length && !form" class="ak-empty">No keys yet.</p>

    <ul v-if="keys.length" class="ak-list">
      <li v-for="k in keys" :key="k.id" class="ak-item" :class="{ revoked: k.revoked_at }">
        <div class="ak-main">
          <div class="ak-name">
            {{ k.name }}
            <span v-if="k.revoked_at" class="ak-badge bad">Revoked</span>
            <span v-else-if="expired(k)" class="ak-badge bad">Expired</span>
          </div>
          <div class="ak-meta">
            <code>{{ k.prefix }}…</code>
            <span>{{ k.scopes.join(', ') }}</span>
            <span v-if="boxLimit(k)">{{ boxLimit(k) }}</span>
            <span v-if="k.allowed_ips?.length">From {{ k.allowed_ips.join(', ') }}</span>
          </div>
          <div class="ak-meta">
            <span>Made {{ day(k.created_at) }}</span>
            <span>{{ k.last_used_at ? `Last used ${when(k.last_used_at)}${k.last_used_ip ? ' from ' + k.last_used_ip : ''}` : 'Never used' }}</span>
            <span v-if="k.revoked_at">Revoked {{ day(k.revoked_at) }}</span>
            <span v-else-if="k.expires_at">{{ expired(k) ? 'Expired' : 'Expires' }} {{ day(k.expires_at) }}</span>
          </div>
        </div>
        <div v-if="!k.revoked_at" class="ak-actions">
          <button class="ak-link" type="button" @click="startEdit(k)">Edit</button>
          <button class="ak-link danger" type="button" @click="revoke(k)">Revoke</button>
        </div>
      </li>
    </ul>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted } from 'vue'
import { KeyRound as KeyRoundIcon, Plus as PlusIcon } from 'lucide-vue-next'
import { tenantSettingsAPI, faxAPI } from '@/services/api'
import { isModuleEnabled } from '@/services/modules'

const keys = ref([])
const scopes = ref([])
const boxes = ref([])
const loaded = ref(false)
const loadError = ref('')
const form = ref(null)
const formError = ref('')
const saving = ref(false)
const created = ref(null)
const copied = ref(false)

const errText = (e) => e.response?.data?.error || e.message || 'Unknown error'
const day = (t) => new Date(t).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' })
const when = (t) => new Date(t).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
const expired = (k) => k.expires_at && new Date(k.expires_at) <= new Date()
const tomorrow = computed(() => {
  const d = new Date(Date.now() + 86400000)
  return d.toISOString().slice(0, 10)
})
const usesFax = computed(() => form.value?.scopes.some(s => s.startsWith('faxes:')))
const usesCalls = computed(() => form.value?.scopes.includes('calls:originate'))
const EXTENSION_SCOPES = /^(extensions:|voicemail:manage|schedules:|calls:)/
const usesExtensions = computed(() => form.value?.scopes.some(s => EXTENSION_SCOPES.test(s)))
const tagList = (text) => (text || '').split(',').map(t => t.trim().toLowerCase().replace(/\s+/g, '-')).filter(Boolean)

const boxLimit = (k) => {
  const ids = k.constraints?.fax_boxes
  if (!ids?.length) return ''
  const names = ids.map(id => boxes.value.find(b => b.id === id)?.name || `box ${id}`)
  return `Fax boxes: ${names.join(', ')}`
}

const load = async () => {
  try {
    const { data } = await tenantSettingsAPI.listApiKeys()
    keys.value = data.keys || []
    scopes.value = data.scopes || []
  } catch (e) {
    loadError.value = `Couldn't load the keys: ${errText(e)}`
  } finally {
    loaded.value = true
  }
}

onMounted(async () => {
  await load()
  if (isModuleEnabled('fax')) {
    try {
      const { data } = await faxAPI.listBoxes()
      boxes.value = Array.isArray(data) ? data : (data.boxes || [])
    } catch { /* no fax boxes to limit to */ }
  }
})

const startCreate = () => {
  created.value = null
  formError.value = ''
  form.value = { id: null, name: '', scopes: [], limitBoxes: false, faxBoxes: [], ips: '', expires: '', allowExternal: false, maxCalls: 4, limitTags: false, tagsText: '' }
}

const startEdit = (k) => {
  formError.value = ''
  const ids = k.constraints?.fax_boxes || []
  form.value = {
    id: k.id, originalName: k.name, name: k.name, scopes: [...k.scopes],
    limitBoxes: ids.length > 0, faxBoxes: [...ids], ips: (k.allowed_ips || []).join('\n'),
    expires: k.expires_at ? k.expires_at.slice(0, 10) : '',
    allowExternal: !!k.constraints?.originate?.allow_external,
    maxCalls: k.constraints?.originate?.max_concurrent || 4,
    limitTags: !!k.constraints?.extensions?.tags?.length,
    tagsText: (k.constraints?.extensions?.tags || []).join(', '),
  }
}

const payload = () => {
  const f = form.value
  return {
    name: f.name,
    scopes: f.scopes,
    constraints: {
      ...(usesFax.value && f.limitBoxes ? { fax_boxes: f.faxBoxes } : {}),
      ...(usesExtensions.value && f.limitTags ? { extensions: { tags: tagList(f.tagsText) } } : {}),
      ...(usesCalls.value ? { originate: { allow_external: f.allowExternal, max_concurrent: f.maxCalls || 4 } } : {}),
    },
    allowed_ips: f.ips.split(/[\n,\s]+/).map(s => s.trim()).filter(Boolean),
    expires_at: f.expires ? new Date(`${f.expires}T00:00:00`).toISOString() : null,
  }
}

const save = async () => {
  const f = form.value
  if (usesFax.value && f.limitBoxes && !f.faxBoxes.length) {
    formError.value = 'Choose at least one fax box, or allow all of them'
    return
  }
  if (usesExtensions.value && f.limitTags && !tagList(f.tagsText).length) {
    formError.value = 'Give at least one tag, or allow all extensions'
    return
  }
  saving.value = true
  formError.value = ''
  try {
    if (f.id) {
      await tenantSettingsAPI.updateApiKey(f.id, payload())
    } else {
      const { data } = await tenantSettingsAPI.createApiKey(payload())
      created.value = { name: data.key.name, token: data.token }
      copied.value = false
    }
    form.value = null
    await load()
  } catch (e) {
    formError.value = errText(e)
  } finally {
    saving.value = false
  }
}

const copyToken = async () => {
  try {
    await navigator.clipboard.writeText(created.value.token)
    copied.value = true
  } catch {
    copied.value = false
  }
}

const revoke = async (k) => {
  if (!(await askFirst(`Revoke ${k.name}? Systems using it stop working at once. This can't be undone.`, 'Revoke'))) return
  try {
    await tenantSettingsAPI.revokeApiKey(k.id)
    await load()
  } catch (e) {
    loadError.value = `Couldn't revoke the key: ${errText(e)}`
  }
}
</script>

<style scoped>
.ak { display: flex; flex-direction: column; gap: 16px; }
.ak code { font-family: var(--font-mono); font-size: 12px; }
.ak-bar { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; }
.ak-intro { margin: 0; font-size: 13px; color: var(--text-muted); line-height: 1.55; max-width: 70ch; }
.ak-intro code { background: var(--bg-hover); padding: 1px 4px; border-radius: 3px; }
.ak-intro a { color: var(--primary-color); white-space: nowrap; }
.ak-btn-icon { width: 15px; height: 15px; }

.ak-token { border: 1px solid var(--status-good-subtle); background: var(--status-good-bg); border-radius: var(--radius-md); padding: 14px 16px; display: flex; flex-direction: column; gap: 10px; }
.ak-token-head { display: flex; gap: 10px; align-items: flex-start; }
.ak-token-head p { margin: 2px 0 0; font-size: 13px; color: var(--text-muted); }
.ak-token-icon { width: 18px; height: 18px; color: var(--status-good); flex: none; margin-top: 1px; }
.ak-token-row { display: flex; gap: 8px; align-items: center; }
.ak-token-value { flex: 1; min-width: 0; overflow-wrap: anywhere; background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-sm); padding: 8px 10px; }

.ak-form { display: flex; flex-direction: column; gap: 14px; }
.ak-fieldset { border: none; padding: 0; margin: 0; gap: 8px; }
.ak-inline { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-main); }
.ak-num { width: 72px; }
.ak-tags { margin-left: 28px; max-width: 320px; }
.ak-scope { color: var(--text-muted); font-weight: 400; margin-left: 4px; }
.ak-boxes { display: flex; flex-direction: column; gap: 6px; padding-left: 26px; }
.ak-form-error { margin: 0; }
.ak-form-actions { display: flex; justify-content: flex-end; gap: 8px; }

.ak-empty { margin: 0; text-align: center; color: var(--text-muted); font-size: 13px; padding: 20px; border: 1px dashed var(--border-color); border-radius: var(--radius-md); }
.ak-list { list-style: none; margin: 0; padding: 0; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: var(--bg-card); }
.ak-item { display: flex; gap: 16px; align-items: flex-start; padding: 12px 16px; }
.ak-item + .ak-item { border-top: 1px solid var(--border-color); }
.ak-item.revoked .ak-name, .ak-item.revoked .ak-meta { color: var(--text-muted); }
.ak-main { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 3px; }
.ak-name { font-weight: 600; font-size: 14px; display: flex; align-items: center; gap: 8px; }
.ak-meta { display: flex; flex-wrap: wrap; gap: 4px 14px; font-size: 12px; color: var(--text-muted); }
.ak-badge { font-size: 11px; font-weight: 600; border-radius: 4px; padding: 1px 6px; }
.ak-badge.bad { background: var(--status-bad-bg); color: var(--status-bad); }
.ak-actions { display: flex; gap: 12px; flex: none; }
.ak-link { background: none; border: none; padding: 0; font-size: 13px; color: var(--primary-color); cursor: pointer; }
.ak-link:hover { text-decoration: underline; }
.ak-link.danger { color: var(--status-bad); }
.ak-token > .ak-link { align-self: flex-start; }
@media (max-width: 640px) {
  .ak-bar, .ak-item { flex-direction: column; }
  .ak-token-row { flex-direction: column; align-items: stretch; }
}
</style>
