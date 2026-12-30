<template>
  <div class="sp cs-form">
    <div class="sp-bar">
      <p class="sp-intro">
        <template v-if="system">System admins can sign in through your own identity provider with OpenID Connect.</template>
        <template v-else>Your admins can sign in through your own identity provider with OpenID Connect: Microsoft Entra ID, Google Workspace, Okta or another.</template>
        Passwords keep working alongside it.
      </p>
      <button v-if="!form" class="btn btn-primary" type="button" @click="startCreate">
        <PlusIcon class="sp-btn-icon" aria-hidden="true" /> Add provider
      </button>
    </div>

    <div class="sp-callback">
      <span class="ff-label">Redirect URI to register with the provider</span>
      <div class="sp-callback-row">
        <code>{{ callbackUrl }}</code>
        <button class="btn btn-secondary" type="button" @click="copy(callbackUrl)">{{ copied ? 'Copied' : 'Copy' }}</button>
      </div>
      <p class="ff-help">Register it as a web app's redirect URI. People sign in on this address; another address needs its own.</p>
    </div>

    <section v-if="form" class="fs" :aria-label="form.id ? 'Edit provider' : 'New provider'">
      <div class="fs-head">
        <div>
          <h4 class="fs-title">{{ form.id ? `Edit ${form.originalName}` : 'New provider' }}</h4>
          <p class="fs-desc">Saving checks that the provider answers at its issuer URL.</p>
        </div>
      </div>
      <div class="fs-body fs-cols-2">
        <label class="ff">
          <span class="ff-label">Provider</span>
          <select v-model="form.type" class="input-field" @change="typeChanged">
            <option v-for="t in types" :key="t.id" :value="t.id">{{ t.label }}</option>
          </select>
        </label>
        <label class="ff">
          <span class="ff-label">Button name</span>
          <input v-model="form.name" class="input-field" maxlength="60" placeholder="Acme sign-in" />
          <span class="ff-help">Shown as "Sign in with …".</span>
        </label>
        <label class="ff ff--full">
          <span class="ff-label">Issuer URL</span>
          <input v-model="form.issuer" class="input-field code" :placeholder="typeInfo.issuer" spellcheck="false" />
          <span class="ff-help">{{ typeInfo.issuerHelp }}</span>
        </label>
        <label class="ff">
          <span class="ff-label">Client ID</span>
          <input v-model="form.client_id" class="input-field code" spellcheck="false" />
        </label>
        <label class="ff">
          <span class="ff-label">Client secret</span>
          <input v-model="form.client_secret" type="password" class="input-field" autocomplete="new-password"
            :placeholder="form.has_secret ? 'Leave empty to keep the current secret' : ''" />
        </label>
        <label class="ff ff--full">
          <span class="ff-label">Allowed email domains</span>
          <input v-model="form.allowed_domains" class="input-field" placeholder="example.com, example.org" />
          <span class="ff-help">
            Only emails in these domains can sign in. Empty allows any the provider vouches for.
            <template v-if="form.type === 'google'"> For Google, only Workspace accounts in these domains.</template>
          </span>
        </label>

        <template v-if="!system">
          <label class="ff">
            <span class="ff-label">Groups claim</span>
            <input v-model="form.groups_claim" class="input-field code" placeholder="groups" spellcheck="false" />
          </label>
          <label class="ff">
            <span class="ff-label">Admin groups</span>
            <input v-model="form.admin_groups" class="input-field" :placeholder="form.type === 'entra' ? 'Group object IDs' : 'pbx-admins'" />
            <span class="ff-help">
              Optional. When set, members of these groups are tenant admins and everyone else is a user, updated at each sign-in.
              <template v-if="form.type === 'entra'"> Entra sends groups by object ID.</template>
            </span>
          </label>
          <fieldset class="ff ff--full sp-fieldset">
            <legend class="ff-label">People without an account</legend>
            <label class="form-check">
              <input type="radio" value="match_only" v-model="form.new_users" />
              <span class="form-check-text">
                <span class="form-check-title">Sign in existing admins only</span>
                <span class="form-check-desc">Matched by email the first time, then by the provider's ID for the person.</span>
              </span>
            </label>
            <label class="form-check">
              <input type="radio" value="create" v-model="form.new_users" :disabled="!form.admin_groups.trim()" />
              <span class="form-check-text">
                <span class="form-check-title">Create accounts for members of the admin groups</span>
                <span class="form-check-desc">Needs the admin groups above.</span>
              </span>
            </label>
          </fieldset>
          <label v-if="form.new_users === 'create' && form.admin_groups.trim() && groups.length" class="ff">
            <span class="ff-label">Access of accounts it creates</span>
            <select v-model.number="form.permission_group_id" class="input-field">
              <option :value="0">Full access</option>
              <option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option>
            </select>
            <span class="ff-help">Change it for each person under Admin Users.</span>
          </label>
        </template>
        <p v-else class="ff ff--full ff-help">It signs in existing system admins, matched by email the first time.</p>

        <label class="form-check ff--full">
          <input type="checkbox" v-model="form.enabled" />
          <span class="form-check-text"><span class="form-check-title">On</span></span>
        </label>
      </div>
      <p v-if="error" class="sp-error" role="alert">{{ error }}</p>
      <div class="sp-actions">
        <button class="btn btn-secondary" type="button" @click="form = null">Cancel</button>
        <button class="btn btn-primary" type="button" :disabled="saving" @click="save">{{ saving ? 'Checking…' : 'Save' }}</button>
      </div>
    </section>

    <p v-if="!loading && !providers.length && !form" class="sp-empty">No providers yet.</p>
    <ul v-else class="sp-list">
      <li v-for="p in providers" :key="p.id" class="sp-item">
        <div>
          <strong>{{ p.name }}</strong>
          <span class="sp-tag" :class="{ off: !p.enabled }">{{ p.enabled ? 'On' : 'Off' }}</span>
          <div class="sp-meta">{{ typeLabel(p.type) }} · {{ p.issuer }}</div>
          <div v-if="p.admin_groups" class="sp-meta">Roles from groups: {{ p.admin_groups }}</div>
        </div>
        <div class="sp-item-actions">
          <button class="btn btn-secondary" type="button" @click="edit(p)">Edit</button>
          <button class="btn btn-secondary" type="button" @click="remove(p)">Remove</button>
        </div>
      </li>
    </ul>

    <!-- SSO only, with emergency access admins (tenants) -->
    <section v-if="!system && policy" class="fs" aria-label="Password sign-in">
      <div class="fs-head">
        <div>
          <h4 class="fs-title">Password sign-in</h4>
          <p class="fs-desc">
            With single sign-on only, admins sign in through your provider, and can't reset their password here.
            Emergency access admins keep their passwords for when the provider is down. The phone portal isn't affected.
          </p>
        </div>
      </div>
      <div class="fs-body">
        <label class="form-check">
          <input type="radio" value="allowed" v-model="policy.password_sign_in" />
          <span class="form-check-text"><span class="form-check-title">Passwords and single sign-on</span></span>
        </label>
        <label class="form-check">
          <input type="radio" value="sso_only" v-model="policy.password_sign_in" :disabled="!policy.has_provider" />
          <span class="form-check-text">
            <span class="form-check-title">Single sign-on only</span>
            <span v-if="!policy.has_provider" class="form-check-desc">Add a provider and turn it on first.</span>
          </span>
        </label>
        <p v-if="savedMode === 'sso_only' && !policy.in_effect" class="sp-warn" role="status">
          No provider is on, so passwords work for now.
        </p>

        <fieldset class="sp-fieldset sp-admins">
          <legend class="ff-label">Emergency access admins</legend>
          <p v-if="!policy.admins.length" class="ff-help">This tenant has no admins.</p>
          <label v-for="a in policy.admins" :key="a.id" class="form-check">
            <input type="checkbox" :value="a.id" v-model="breakGlass" />
            <span class="form-check-text">
              <span class="form-check-title">{{ a.name || a.username }} <span class="sp-meta-inline">{{ a.email }}</span></span>
              <span class="form-check-desc">
                <template v-if="!a.enabled">Turned off. </template>
                <template v-if="!a.full_access">Limited by a permission group, so choose someone with full access too. </template>
                {{ a.linked_sso ? 'Has signed in with single sign-on.' : "Hasn't signed in with single sign-on yet." }}
              </span>
            </span>
          </label>
          <p class="ff-help">Choose one or two, with two-step sign-in on, and keep their passwords somewhere safe.</p>
        </fieldset>
      </div>
      <p v-if="policyError" class="sp-error" role="alert">{{ policyError }}</p>
      <div class="sp-actions">
        <button class="btn btn-primary" type="button" :disabled="policySaving" @click="savePolicy">
          {{ policySaving ? 'Saving…' : 'Save password sign-in' }}
        </button>
      </div>
    </section>
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, onMounted, inject } from 'vue'
import { Plus as PlusIcon } from 'lucide-vue-next'
import { tenantSettingsAPI, systemAPI, permissionGroupsAPI } from '@/services/api'

const props = defineProps({ scope: { type: String, default: 'tenant' } })
const system = computed(() => props.scope === 'system')
const toast = inject('toast', null)

const apiFor = () => system.value
  ? { list: systemAPI.listSSOProviders, create: systemAPI.createSSOProvider, update: systemAPI.updateSSOProvider, remove: systemAPI.deleteSSOProvider }
  : { list: tenantSettingsAPI.listSSOProviders, create: tenantSettingsAPI.createSSOProvider, update: tenantSettingsAPI.updateSSOProvider, remove: tenantSettingsAPI.deleteSSOProvider }

const types = [
  { id: 'entra', label: 'Microsoft Entra ID', issuer: 'https://login.microsoftonline.com/<directory id>/v2.0',
    issuerHelp: "Your directory's own issuer, with its directory (tenant) ID. The shared \"common\" one isn't accepted. Add the optional email claim, or people sign in by their user name." },
  { id: 'google', label: 'Google Workspace', issuer: 'https://accounts.google.com',
    issuerHelp: 'Always https://accounts.google.com. Set the allowed domains to your Workspace domains.' },
  { id: 'okta', label: 'Okta', issuer: 'https://<your org>.okta.com',
    issuerHelp: 'Your Okta org, or an authorization server such as https://<your org>.okta.com/oauth2/default.' },
  { id: 'oidc', label: 'Other OpenID Connect', issuer: 'https://id.example.com',
    issuerHelp: 'The address its /.well-known/openid-configuration is under.' },
]
const typeInfo = computed(() => types.find(t => t.id === form.value?.type) || types[3])
const typeLabel = (id) => types.find(t => t.id === id)?.label || id

const providers = ref([])
const groups = ref([]) // permission groups
const callbackUrl = ref(`${window.location.origin}/api/auth/sso/callback`)
const loading = ref(true)
const form = ref(null)
const error = ref('')
const saving = ref(false)
const copied = ref(false)

// Password sign-in policy (tenants)
const policy = ref(null)
const savedMode = ref('allowed')
const breakGlass = ref([])
const policyError = ref('')
const policySaving = ref(false)

async function loadPolicy() {
  if (system.value) return
  try {
    const res = await tenantSettingsAPI.getSignInPolicy()
    policy.value = res.data
    savedMode.value = res.data.password_sign_in
    breakGlass.value = res.data.admins.filter(a => a.break_glass).map(a => a.id)
  } catch (e) {
    policy.value = null
  }
}

async function savePolicy() {
  policyError.value = ''
  const mode = policy.value.password_sign_in
  if (mode === 'sso_only' && savedMode.value !== 'sso_only' &&
      !(await askFirst('Turn password sign-in off? Admins who signed in with a password, other than the emergency access admins, are signed out now. Your own sign-in stays until it ends.', 'Turn off'))) return
  policySaving.value = true
  try {
    const res = await tenantSettingsAPI.updateSignInPolicy({ password_sign_in: mode, break_glass_user_ids: breakGlass.value })
    const ended = res._meta?.sessions_ended ?? res.data?.sessions_ended ?? 0
    toast?.success(ended ? `Saved. ${ended} password sign-in${ended === 1 ? '' : 's'} ended.` : 'Saved')
    await loadPolicy()
  } catch (e) {
    policyError.value = e.message
  } finally {
    policySaving.value = false
  }
}

async function load() {
  loadPolicy()
  if (!system.value) permissionGroupsAPI.list().then((r) => { groups.value = r.data || [] }).catch(() => {})
  loading.value = true
  try {
    const res = await apiFor().list()
    providers.value = res.data || []
    if (res._meta?.callback_url) callbackUrl.value = res._meta.callback_url
  } catch (e) {
    toast?.error(e.message, "Couldn't load the providers")
  } finally {
    loading.value = false
  }
}
onMounted(load)

function blank() {
  return { id: null, originalName: '', type: 'entra', name: '', issuer: '', client_id: '', client_secret: '', has_secret: false,
    allowed_domains: '', groups_claim: '', admin_groups: '', new_users: 'match_only', permission_group_id: 0, enabled: true }
}
function startCreate() {
  form.value = blank()
  error.value = ''
}
function edit(p) {
  form.value = { ...blank(), ...p, originalName: p.name, permission_group_id: p.permission_group_id || 0, client_secret: '', admin_groups: p.admin_groups || '', groups_claim: p.groups_claim || '' }
  error.value = ''
}
function typeChanged() {
  if (form.value.type === 'google' && !form.value.issuer) form.value.issuer = 'https://accounts.google.com'
  if (!form.value.name) form.value.name = typeLabel(form.value.type).replace('Other OpenID Connect', '')
}

async function save() {
  error.value = ''
  saving.value = true
  const f = form.value
  const body = { name: f.name, type: f.type, issuer: f.issuer, client_id: f.client_id, client_secret: f.client_secret,
    allowed_domains: f.allowed_domains, groups_claim: f.groups_claim, admin_groups: f.admin_groups,
    new_users: f.admin_groups.trim() ? f.new_users : 'match_only', permission_group_id: f.permission_group_id, enabled: f.enabled }
  try {
    if (f.id) await apiFor().update(f.id, body)
    else await apiFor().create(body)
    toast?.success(`${f.name} saved`)
    form.value = null
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function remove(p) {
  if (!(await askFirst(`Remove ${p.name}? People can no longer sign in with it; anyone signed in through it stays signed in until their session ends.`, 'Remove'))) return
  try {
    await apiFor().remove(p.id)
    toast?.success(`${p.name} removed`)
    await load()
  } catch (e) {
    toast?.error(e.message, "Couldn't remove it")
  }
}

async function copy(text) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  } catch {
    // The address is on screen to copy by hand
  }
}
</script>

<style scoped>
.sp { display: flex; flex-direction: column; gap: 16px; }
.sp-bar { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; }
.sp-intro { margin: 0; color: var(--text-muted, #64748b); font-size: 13px; max-width: 60ch; }
.sp-btn-icon { width: 14px; height: 14px; }
.sp-callback { display: flex; flex-direction: column; gap: 6px; }
.sp-callback-row { display: flex; gap: 8px; align-items: center; }
.sp-callback-row code { flex: 1; padding: 8px 10px; border-radius: 6px; background: var(--bg-subtle, rgba(0,0,0,0.04)); font-size: 12px; overflow-wrap: anywhere; }
.sp-fieldset { border: none; padding: 0; margin: 0; display: flex; flex-direction: column; gap: 6px; }
.sp-warn { color: #b45309; font-size: 13px; margin: 4px 0 0; }
.sp-admins { margin-top: 12px; }
.sp-meta-inline { font-weight: normal; font-size: 12px; color: var(--text-muted, #64748b); margin-left: 6px; }
.sp-error { color: var(--status-bad, #dc2626); font-size: 13px; margin: 8px 0 0; }
.sp-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 12px; }
.sp-empty { color: var(--text-muted, #64748b); font-size: 13px; margin: 0; }
.sp-list { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 8px; }
.sp-item { display: flex; justify-content: space-between; align-items: center; gap: 12px; padding: 12px 14px; border: 1px solid var(--border-color, #e2e8f0); border-radius: 8px; }
.sp-meta { font-size: 12px; color: var(--text-muted, #64748b); margin-top: 2px; overflow-wrap: anywhere; }
.sp-tag { margin-left: 8px; font-size: 11px; padding: 1px 6px; border-radius: 4px; background: rgba(34, 197, 94, 0.12); color: #15803d; }
.sp-tag.off { background: rgba(148, 163, 184, 0.2); color: #64748b; }
.sp-item-actions { display: flex; gap: 6px; flex-shrink: 0; }
</style>
