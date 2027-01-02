<template>
  <FormPage
    :title="isNew ? 'New Trunk' : 'Edit Trunk'"
    subtitle="A connection to a carrier or another phone system."
    back-to="/system/trunks" back-label="Trunks"
    :loading="loading" :saving="saving" :dirty="dirty" :error="saveError" :error-count="errorCount"
    :save-label="isNew ? 'Add Trunk' : 'Save Changes'" @save="save"
  >
    <FormSection title="Connection">
      <FormField label="Name" for="tr-name" name="name" required full :error="errors.name"
        hint="Letters, digits, dots, dashes and underscores.">
        <input id="tr-name" v-model="form.name" type="text" class="input-field" placeholder="carrier-main" spellcheck="false">
      </FormField>
      <FormField label="Address" for="tr-host" name="hostname" required full :error="errors.hostname"
        hint="The host name or IP address the carrier gave you.">
        <input id="tr-host" v-model="form.hostname" type="text" class="input-field" placeholder="sip.example.com" spellcheck="false">
      </FormField>
      <FormField label="Protocol" for="tr-proto">
        <select id="tr-proto" v-model="form.protocol" class="input-field">
          <option value="udp">UDP</option>
          <option value="tcp">TCP</option>
          <option value="tls">TLS</option>
        </select>
      </FormField>
      <FormField label="Port" for="tr-port" name="port" optional :error="errors.port" hint="Leave empty for the usual one.">
        <input id="tr-port" v-model="form.port" type="text" inputmode="numeric" class="input-field">
      </FormField>
      <FormField label="SIP profile" for="tr-profile" full hint="The network interface this trunk uses. Trunks usually go on external.">
        <select id="tr-profile" v-model="form.profile_name" class="input-field">
          <option v-if="!sipProfiles.some((p) => p.profile_name === form.profile_name)" :value="form.profile_name">{{ form.profile_name }}</option>
          <option v-for="p in sipProfiles" :key="p.profile_name" :value="p.profile_name">
            {{ p.profile_name }}{{ p.description ? ` (${p.description})` : '' }}
          </option>
        </select>
      </FormField>
      <label class="form-check">
        <input v-model="form.ping" type="checkbox" :true-value="every" false-value="">
        <span class="form-check-text">
          <span class="form-check-title">Check every {{ every }} seconds that the carrier answers</span>
          <span class="form-check-desc">You're told within a few minutes when it stops, and calls go to the next trunk at once. Turn it off if the carrier ignores such checks: the trunk would count as down.</span>
        </span>
      </label>
      <label class="form-check">
        <input v-model="form.enabled" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">This trunk is on</span>
          <span class="form-check-desc">When off, no calls go out on it or come in from it.</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="Signing in">
      <label class="form-check">
        <input v-model="form.register" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">Register with the carrier</span>
          <span class="form-check-desc">For carriers that send calls to wherever you last signed in. Leave off if they send calls to your address.</span>
        </span>
      </label>
      <template v-if="form.register || form.has_login">
        <FormField label="Username" for="tr-user">
          <input id="tr-user" v-model="form.username" type="text" class="input-field" autocomplete="off" spellcheck="false">
        </FormField>
        <FormField label="Password" for="tr-pass" :hint="isNew ? '' : 'Leave empty to keep the one saved.'">
          <input id="tr-pass" v-model="form.password" type="password" class="input-field" autocomplete="new-password">
        </FormField>
        <FormField label="Realm" for="tr-realm" optional hint="Only if the carrier gave you one.">
          <input id="tr-realm" v-model="form.realm" type="text" class="input-field" spellcheck="false">
        </FormField>
        <FormField v-if="servers.length && form.register" label="Signs in from" for="tr-server" full
          hint="Tenants on every server can use the trunk; their calls go through this one. While it's down, the trunk doesn't work for any of them.">
          <select id="tr-server" v-model="form.server" class="input-field">
            <option v-for="s in servers" :key="s.name" :value="s.name">{{ s.name }}{{ s.state === 'working' ? '' : ' (not running)' }}</option>
          </select>
        </FormField>
      </template>
      <button v-else type="button" class="add-login" @click="form.has_login = true">Use a username and password for calls out</button>
    </FormSection>

    <FormSection title="SIP headers" description="Sent with every call out on this trunk, for a carrier that asks for a token or an account number in one. Values are hidden once saved.">
      <SipHeaders id="tr-sh" v-model="form.sip_headers" :error="errors.sip_headers" />
    </FormSection>

    <FormSection title="Caller ID">
      <label class="form-check">
        <input type="checkbox" :checked="callerIdInFrom" @change="form.caller_id_in_from = $event.target.checked">
        <span class="form-check-text">
          <span class="form-check-title">Send the caller's number in the From header</span>
          <span class="form-check-desc">Some carriers only read the caller's number from the From header. Turn this off if your carrier needs your account name there, or refuses calls with it on.</span>
        </span>
      </label>
    </FormSection>

    <FormSection title="Calls in">
      <label class="form-check">
        <input v-model="form.calls_in" type="checkbox">
        <span class="form-check-text">
          <span class="form-check-title">Let calls in from this trunk's address</span>
          <span class="form-check-desc">
            <template v-if="!form.calls_in">Calls out still work. Calls in are refused unless the providers list under Access Control allows the address.</template>
            <template v-else-if="live.problem"><span class="not-in">Not let in now: {{ live.problem }}.</span></template>
            <template v-else-if="live.addresses.length">Let in now: {{ live.addresses.join(', ') }}</template>
            <template v-else>The address is looked up again every minute.</template>
          </span>
        </span>
      </label>
      <FormField v-if="form.calls_in" label="Other addresses the carrier calls from" for="tr-from" name="inbound_from" optional full
        :error="errors.inbound_from"
        hint="IP addresses or ranges up to /24. Many carriers call from more addresses than the one you send calls to.">
        <textarea id="tr-from" v-model="form.inbound_from" class="input-field" rows="2" placeholder="203.0.113.10, 203.0.113.64/28" spellcheck="false"></textarea>
      </FormField>
    </FormSection>

    <FormSection title="Tenants">
      <FormField v-if="isNew" label="Used by" for="tr-tenant" full :hint="tenantHint">
        <select id="tr-tenant" v-model="form.tenant_id" class="input-field">
          <option :value="null">Every tenant, through carrier routes</option>
          <option v-for="t in tenants" :key="t.id" :value="t.id">Only {{ t.name }}</option>
        </select>
      </FormField>
      <p v-else class="note">{{ tenantHint }}</p>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { systemAPI } from '@/services/api'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useServers } from '@/composables/useServers'
import { useUnsavedChanges, useFormErrors, useRefusals } from '@/composables/useForm'
import SipHeaders from '@/components/forms/SipHeaders.vue'
import { loadHeaders, sendHeaders } from '@/utils/sipHeaders'
import { splitAddress, joinAddress, portError } from '@/utils/trunkAddress'

const toast = inject('toast')
const route = useRoute()
const router = useRouter()
const isNew = computed(() => !route.params.id)

const loading = ref(!!route.params.id)
const saving = ref(false)
const saveError = ref('')
const sipProfiles = ref([])
const tenants = ref([])
const every = ref('30') // seconds between checks, when on
const live = ref({ addresses: [], problem: '' })
const { servers, loadServers } = useServers()

const form = ref({
  tenant_id: null,
  name: '',
  hostname: '',
  protocol: 'udp',
  port: '',
  profile_name: 'external',
  ping: '30', // seconds, empty for no checks
  register: false,
  has_login: false, // shows the username and password without registering
  sip_headers: [],
  username: '',
  password: '',
  realm: '',
  server: '', // which one signs in, when several share the load
  calls_in: true,
  inbound_from: '',
  caller_id_in_from: null, // not chosen yet, see callerIdInFrom
  enabled: true,
})
// A new trunk sends the caller's number in From, unless it signs in to the
// carrier: those often want the account name there.
const callerIdInFrom = computed(() => form.value.caller_id_in_from ?? !form.value.register)

const tenantName = (id) => tenants.value.find((t) => t.id === id)?.name || `tenant ${id}`
const tenantHint = computed(() => form.value.tenant_id
  ? `This trunk carries only ${tenantName(form.value.tenant_id)}'s calls, sent by its routing rules. It can't be moved to another tenant later.`
  : "Carrier routes on this trunk carry every tenant's calls. To let a tenant's own routing rules use the trunk directly, allow it under Tenants → the tenant → Call Routing.")

const { dirty, markClean } = useUnsavedChanges(form)
const { refuse, refusal } = useRefusals(form)
const { errors, count: errorCount, validate } = useFormErrors(() => {
  const f = form.value
  const name = f.name.trim()
  return {
    name: !name ? 'Give the trunk a name'
      : !/^[A-Za-z0-9_.-]{1,64}$/.test(name) ? 'Use only letters, digits, dots, dashes and underscores, up to 64'
      : refusal('name'),
    hostname: !f.hostname.trim() ? "Enter the carrier's address" : '',
    port: portError(f.hostname, f.port),
    inbound_from: refusal('inbound_from'),
    sip_headers: refusal('sip_headers'),
  }
})

const save = async () => {
  saveError.value = ''
  if (!validate()) return
  saving.value = true
  const f = form.value
  const data = {
    gateway_name: f.name.trim(),
    proxy: joinAddress(f.hostname, f.port),
    transport: f.protocol,
    profile_name: f.profile_name || 'external',
    ping: f.ping,
    register: f.register,
    username: f.username,
    password: f.password,
    realm: f.realm,
    sip_headers: sendHeaders(f.sip_headers),
    ...(f.server && { server: f.server }),
    caller_id_in_from: callerIdInFrom.value,
    outbound_only: !f.calls_in,
    inbound_from: f.inbound_from,
    enabled: f.enabled,
  }
  try {
    if (isNew.value) await systemAPI.createGateway({ ...data, tenant_id: f.tenant_id })
    else await systemAPI.updateGateway(route.params.id, data)
    toast?.success(`Trunk "${data.gateway_name}" ${isNew.value ? 'added' : 'saved'}`)
    markClean()
    router.push('/system/trunks')
  } catch (e) {
    const message = e.message || "Couldn't save the trunk"
    const field = /has that name/.test(message) ? 'name' : /^Other addresses/.test(message) ? 'inbound_from' : /SIP header/.test(message) ? 'sip_headers' : ''
    if (field) {
      refuse(field, message)
      validate()
    } else {
      saveError.value = message
    }
  } finally {
    saving.value = false
  }
}

const loadLists = async () => {
  const [profiles, list] = await Promise.allSettled([systemAPI.listSIPProfiles(), systemAPI.listTenants()])
  sipProfiles.value = profiles.status === 'fulfilled'
    ? (profiles.value.data?.data || profiles.value.data || []).filter((p) => p.enabled !== false)
    : [{ profile_name: 'external' }, { profile_name: 'internal' }]
  if (list.status === 'fulfilled') tenants.value = [...(list.value.data || [])].sort((a, b) => a.name.localeCompare(b.name))
}

const loadTrunk = async () => {
  try {
    const { data: g } = await systemAPI.getGateway(route.params.id)
    if (g.by_tenant) {
      toast?.error('The tenant added this trunk and looks after it')
      router.replace('/system/trunks')
      return
    }
    const a = splitAddress(g.proxy || '')
    every.value = g.ping || '30'
    form.value = {
      tenant_id: g.tenant_id || null,
      name: g.gateway_name || '',
      hostname: a.host + a.rest,
      protocol: g.transport || 'udp',
      port: a.port,
      profile_name: g.profile_name || 'external',
      ping: g.ping || '',
      register: !!g.register,
      has_login: !!g.username,
      sip_headers: loadHeaders(g.sip_headers),
      username: g.username || '',
      password: '',
      realm: g.realm || '',
      server: g.server || '',
      calls_in: !g.outbound_only,
      inbound_from: g.inbound_from || '',
      caller_id_in_from: !!g.caller_id_in_from,
      enabled: g.enabled !== false,
    }
    markClean()
    loading.value = false
    loadLive(g.gateway_name)
  } catch (e) {
    toast?.error(e.message || "Couldn't load the trunk")
    router.replace('/system/trunks')
  }
}

// Which addresses the switch lets in now.
const loadLive = async (name) => {
  try {
    const { data } = await systemAPI.getGatewayStatus()
    const s = data?.[name] || data?.[route.params.id]
    if (s) live.value = { addresses: s.addresses || [], problem: s.problem || '' }
  } catch { /* the form just doesn't say */ }
}

onMounted(async () => {
  loadLists()
  const known = loadServers()
  if (!isNew.value) return loadTrunk()
  await known
  if (servers.value.length && !form.value.server) {
    form.value.server = servers.value.find((s) => s.leads)?.name || servers.value[0].name
    markClean()
  }
})
</script>

<style scoped>
.not-in { color: #b45309; }
.add-login { background: none; border: none; padding: 0; color: var(--primary-color); font-size: 13px; font-weight: 500; cursor: pointer; justify-self: start; }
.note { margin: 0; font-size: var(--text-sm); color: var(--text-muted); line-height: 1.45; }
</style>
