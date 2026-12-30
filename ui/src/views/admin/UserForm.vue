<template>
  <FormPage
    :title="isNew ? 'New User' : 'Edit User'"
    back-to="/admin/users" back-label="Admin Users"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Create User' : 'Save Changes'" @save="save"
  >
    <FormSection title="Details">
      <FormField label="First name" for="u-first" optional>
        <input id="u-first" v-model="form.first_name" class="input-field" autocomplete="off">
      </FormField>
      <FormField label="Last name" for="u-last" optional>
        <input id="u-last" v-model="form.last_name" class="input-field" autocomplete="off">
      </FormField>
      <FormField label="Email" for="u-email" name="email" required :error="errors.email" hint="Password resets go here.">
        <input id="u-email" v-model.trim="form.email" type="email" class="input-field" autocomplete="off">
      </FormField>
      <FormField label="Username" for="u-username" name="username" required :error="errors.username" hint="They can sign in with it or their email.">
        <input id="u-username" v-model.trim="form.username" class="input-field" autocomplete="off" spellcheck="false">
      </FormField>
      <FormField :label="isNew ? 'Password' : 'New password'" for="u-password" name="password" :required="isNew" :optional="!isNew" :error="errors.password"
        :hint="isNew ? 'At least 8 characters.' : 'At least 8 characters. Leave it empty to keep the one they have. Setting one signs them out.'">
        <input id="u-password" v-model="form.password" type="password" class="input-field" autocomplete="new-password">
      </FormField>
      <FormField label="Extension" for="u-extension" optional hint="Shows them its voicemail and messages. The phone app signs in with the extension itself.">
        <select id="u-extension" v-model="form.extension" class="input-field">
          <option value="">None</option>
          <option v-if="form.extension && !extensions.some((x) => x.extension === form.extension)" :value="form.extension">{{ form.extension }}</option>
          <option v-for="x in extensions" :key="x.id" :value="x.extension">{{ x.extension }}{{ extensionName(x) ? ` · ${extensionName(x)}` : '' }}</option>
        </select>
      </FormField>
    </FormSection>

    <FormSection title="Access" columns="1">
      <p v-if="isMe" class="ff-hint">This is your own account. Only another admin can change what it may do.</p>
      <fieldset class="access" :disabled="isMe">
        <legend class="sr-only">Access</legend>
        <label class="form-check">
          <input v-model="form.access" type="radio" value="full">
          <span class="form-check-text">
            <span class="form-check-title">Full access</span>
            <span class="form-check-desc">Everything in this tenant, including its users, sign-in settings and API keys.</span>
          </span>
        </label>
        <label class="form-check">
          <input v-model="form.access" type="radio" value="group" :disabled="!groups.length">
          <span class="form-check-text">
            <span class="form-check-title">A permission group</span>
            <span class="form-check-desc">
              Only what the group opens.
              <template v-if="!groups.length">There are none yet: <router-link to="/admin/permission-groups/new">make the first one</router-link>.</template>
            </span>
          </span>
        </label>
        <div v-if="form.access === 'group' && groups.length" class="access-group">
          <FormField label="Group" for="u-group" name="group" required :error="errors.group" :hint="groupText">
            <select id="u-group" v-model.number="form.group" class="input-field">
              <option :value="0" disabled>Choose a group</option>
              <option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option>
            </select>
          </FormField>
        </div>
        <label v-if="wasPortal" class="form-check">
          <input v-model="form.access" type="radio" value="portal">
          <span class="form-check-text">
            <span class="form-check-title">Phone portal only</span>
            <span class="form-check-desc">No admin pages. The extension's own sign-in does the same without an account.</span>
          </span>
        </label>
        <label class="form-check">
          <input v-model="form.enabled" type="checkbox">
          <span class="form-check-text">
            <span class="form-check-title">Can sign in</span>
            <span class="form-check-desc">Turned off, they are signed out and the account is kept.</span>
          </span>
        </label>
      </fieldset>
    </FormSection>

    <FormSection v-if="!isNew && !isMe" title="Sign-in help" columns="1">
      <div class="help-row">
        <div>
          <strong>Sign out everywhere</strong>
          <p class="ff-hint">Ends their sign-ins in every browser. They can sign in again.</p>
        </div>
        <button type="button" class="btn btn-secondary" @click="signOut">Sign out</button>
      </div>
      <div class="help-row">
        <div>
          <strong>Turn off two-step sign-in</strong>
          <p class="ff-hint">For someone who lost their phone and their recovery codes.</p>
        </div>
        <button type="button" class="btn btn-secondary" @click="resetTwoStep">Turn off</button>
      </div>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { extensionsAPI, permissionGroupsAPI, usersAPI } from '@/services/api'
import { useAuth } from '@/services/auth'
import { askFirst } from '@/composables/useAsk'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useFormErrors, useUnsavedChanges } from '@/composables/useForm'
import { accessSummary } from './permissionGroupText'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)
const isMe = computed(() => !isNew.value && String(useAuth().state.user?.id) === String(route.params.id))

const loading = ref(true)
const saving = ref(false)
const saveError = ref('')
const extensions = ref([])
const groups = ref([])
const areas = ref([])
const wasPortal = ref(false)
const form = ref({ first_name: '', last_name: '', email: '', username: '', password: '', extension: '', access: 'full', group: 0, enabled: true })

const extensionName = (x) => x.effective_caller_id_name || x.name || ''
const { dirty, markClean } = useUnsavedChanges(form)
const chosen = computed(() => groups.value.find((g) => g.id === form.value.group))
const groupText = computed(() => (chosen.value ? accessSummary(chosen.value, areas.value) : ''))
const name = computed(() => `${form.value.first_name} ${form.value.last_name}`.trim() || form.value.username)

const { errors, count: errorCount, validate } = useFormErrors(() => ({
  email: /^\S+@\S+\.\S+$/.test(form.value.email) ? '' : 'Enter an email address.',
  username: form.value.username ? '' : 'Enter a username.',
  password: (isNew.value || form.value.password) && form.value.password.length < 8 ? 'Use at least 8 characters.' : '',
  group: form.value.access === 'group' && !form.value.group ? 'Choose a group.' : '',
}))

async function save() {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  const f = form.value
  const data = {
    first_name: f.first_name.trim(), last_name: f.last_name.trim(), email: f.email, username: f.username,
    extension: f.extension, extension_id: extensions.value.find((x) => x.extension === f.extension)?.id,
  }
  if (!f.extension) data.extension_id = 0
  if (f.password) data.password = f.password
  if (!isMe.value) {
    data.role = f.access === 'portal' ? 'user' : 'tenant_admin'
    data.permission_group_id = f.access === 'group' ? f.group : 0
    data.enabled = f.enabled
  }
  try {
    if (isNew.value) await usersAPI.create(data)
    else await usersAPI.update(route.params.id, data)
    toast?.success(`${name.value} ${isNew.value ? 'created' : 'saved'}`)
    markClean()
    router.push('/admin/users')
  } catch (e) {
    saveError.value = e.message || "Couldn't save the user"
  } finally {
    saving.value = false
  }
}

async function signOut() {
  try {
    const r = await usersAPI.endSessions(route.params.id)
    const n = r._meta?.ended ?? r.data?.ended ?? 0
    toast?.success(n ? `Signed out of ${n} ${n === 1 ? 'browser' : 'browsers'}` : "They weren't signed in anywhere")
  } catch (e) {
    toast?.error(e.message || "Couldn't sign them out")
  }
}

async function resetTwoStep() {
  if (!(await askFirst(`Turn off two-step sign-in for ${name.value}? They'll be signed out, then sign in with their password alone until they set it up again.`, 'Turn off'))) return
  try {
    await usersAPI.resetTwoStep(route.params.id)
    toast?.success('Two-step sign-in is off')
  } catch (e) {
    toast?.error(e.message || "Couldn't turn it off")
  }
}

onMounted(async () => {
  extensionsAPI.list().then((r) => { extensions.value = Array.isArray(r.data) ? r.data : [] }).catch(() => {})
  try {
    const [list, user] = await Promise.all([permissionGroupsAPI.list(), isNew.value ? null : usersAPI.get(route.params.id)])
    groups.value = list.data || []
    areas.value = list._meta?.areas || []
    if (user) {
      const u = user.data
      wasPortal.value = u.role !== 'tenant_admin'
      form.value = {
        first_name: u.first_name || '', last_name: u.last_name || '', email: u.email, username: u.username, password: '', extension: u.extension || '',
        access: wasPortal.value ? 'portal' : u.permission_group_id ? 'group' : 'full', group: u.permission_group_id || 0, enabled: u.enabled,
      }
    }
    markClean()
  } catch (e) {
    toast?.error(e.message || "Couldn't load the user")
    router.replace('/admin/users')
  } finally {
    loading.value = false
  }
})
</script>

<style scoped>
.access { display: flex; flex-direction: column; gap: 14px; margin: 0; padding: 0; border: none; min-width: 0; }
.access-group { padding-left: 26px; max-width: 420px; }
.help-row { display: flex; justify-content: space-between; align-items: center; gap: 16px; font-size: var(--text-sm); }
.help-row .btn { flex-shrink: 0; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
</style>
