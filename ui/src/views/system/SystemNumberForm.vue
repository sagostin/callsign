<template>
  <FormPage
    :title="isNew ? 'Add Number' : formatPhoneNumber(number?.phone_number) || 'Number'"
    :subtitle="isNew ? 'A phone number one of your carriers sends to this server.' : ''"
    back-to="/system/numbers" back-label="Numbers"
    :loading="loading" :saving="saving" :disabled="!!loadError" :dirty="dirty" :error="loadError || saveError" :error-count="errorCount"
    :save-label="isNew ? 'Add Number' : 'Save Changes'" @save="save"
  >
    <FormSection title="Number">
      <FormField v-if="isNew" label="Phone number" for="sn-number" name="phone_number" required full :error="errors.phone_number"
        hint="With + and the country code, such as +442079460958.">
        <input id="sn-number" v-model="form.phone_number" type="tel" class="input-field" placeholder="+442079460958">
      </FormField>
      <FormField label="Description" for="sn-desc" optional full hint="For your own use. A tenant you give the number to starts with it.">
        <input id="sn-desc" v-model="form.description" type="text" class="input-field" placeholder="Main line">
      </FormField>
      <p v-if="number?.by_tenant" class="sn-note">The tenant added this number. It arrives on the tenant's own trunk{{ number.trunk ? ` ${number.trunk}` : '' }}.</p>
      <FormField v-else label="Arrives on" for="sn-trunk" optional full hint="A note of which carrier it's with. Calls to it are taken from any of your trunks.">
        <select id="sn-trunk" v-model="form.gateway_id" class="input-field">
          <option :value="null">Not noted</option>
          <option v-for="t in trunks" :key="t.id" :value="t.id">{{ t.name }}</option>
        </select>
      </FormField>
    </FormSection>

    <FormSection title="Who has it">
      <FormField label="Tenant" for="sn-tenant" full hint="Its admins choose where the number rings.">
        <select id="sn-tenant" v-model="form.tenant_id" class="input-field">
          <option :value="null">None: keep it spare</option>
          <option v-for="t in tenants" :key="t.id" :value="t.id">{{ t.name }}</option>
        </select>
      </FormField>
      <FormField label="Status" for="sn-status" full>
        <select id="sn-status" v-model="form.status" class="input-field">
          <option value="">{{ form.tenant_id ? 'In use' : 'Spare' }}</option>
          <option value="porting">Porting: on its way from another carrier</option>
          <option v-if="!form.tenant_id || form.status === 'reserved'" value="reserved">Reserved: spare, but don't give it out</option>
        </select>
      </FormField>
    </FormSection>
  </FormPage>
</template>

<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import FormPage from '@/components/forms/FormPage.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useUnsavedChanges, useFormErrors } from '@/composables/useForm'
import { askFirst } from '@/composables/useAsk'
import { systemAPI } from '@/services/api'
import { formatPhoneNumber } from '@/utils/formatters'

const route = useRoute()
const router = useRouter()
const toast = inject('toast', null)
const isNew = computed(() => !route.params.id)
const number = ref(null)
const tenants = ref([])
const trunks = ref([])
const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
const saveError = ref('')
// status: '' follows from whether a tenant has it
const form = ref({ phone_number: '', description: '', gateway_id: null, tenant_id: null, status: '' })

const { dirty, markClean } = useUnsavedChanges(form)
const { errors, count: errorCount, validate } = useFormErrors(() => ({
  phone_number: isNew.value && !/^\+[0-9\s().-]{7,}$/.test(form.value.phone_number.trim()) ? 'Enter the number with + and the country code.' : '',
}))

onMounted(async () => {
  try {
    const [t, g, n] = await Promise.all([
      systemAPI.listTenants(), systemAPI.listGateways(), isNew.value ? null : systemAPI.getSystemNumber(route.params.id),
    ])
    tenants.value = [...(t.data || [])].sort((a, b) => a.name.localeCompare(b.name))
    trunks.value = (g.data || []).filter((x) => !x.by_tenant)
    if (n) {
      number.value = n.data
      const { description, gateway_id, tenant_id, status } = n.data
      form.value = { phone_number: '', description, gateway_id, tenant_id, status: ['porting', 'reserved'].includes(status) ? status : '' }
    }
    markClean()
  } catch (e) {
    loadError.value = e.message || "The number couldn't be loaded."
  } finally {
    loading.value = false
  }
})

const save = async () => {
  if (saving.value) return
  saveError.value = ''
  if (!validate()) return
  const f = form.value
  const from = number.value?.tenant
  if (from && f.tenant_id !== from.id) {
    const to = tenants.value.find((t) => t.id === f.tenant_id)
    const what = to ? `Move this number from ${from.name} to ${to.name}?` : `Take this number back from ${from.name}?`
    if (!(await askFirst(`${what} ${from.name} loses it at once, and where it rang is forgotten.`, to ? 'Move' : 'Take back'))) return
  }
  const body = { description: f.description.trim(), gateway_id: f.gateway_id, tenant_id: f.tenant_id, status: f.status || (f.tenant_id ? 'assigned' : 'available') }
  saving.value = true
  try {
    if (isNew.value) await systemAPI.createSystemNumber({ ...body, phone_number: f.phone_number.trim() })
    else await systemAPI.updateSystemNumber(route.params.id, body)
    markClean()
    toast?.success(isNew.value ? 'Number added' : 'Number saved')
    router.push('/system/numbers')
  } catch (e) {
    saveError.value = e.message || "The number couldn't be saved."
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.sn-note { grid-column: 1 / -1; margin: 0; font-size: 14px; color: var(--text-muted); }
</style>
