<template>
  <SectionForm :loading="loading" :load-error="loadError" :saving="saving" :saved="saved" :dirty="dirty"
    :error="error" :error-count="errorCount" @save="submit" @undo="undo" @retry="refresh">
    <FormSection title="Limits" description="Its own limits, in place of its plan's. Empty follows the plan, and -1 is no limit. Its other limits come from the plan.">
      <FormField v-for="l in LIMITS" :key="l.key" :label="l.label" :for="`tl-${l.key}`" :name="l.key" :error="errors[l.key]"
        :hint="`${fromPlan(l)} ${l.hint}`">
        <input :id="`tl-${l.key}`" v-model="form[l.key]" class="input-field" inputmode="decimal" />
      </FormField>
      <p class="tl-note">Mailbox size and how long recordings and faxes are kept come from the plan's defaults, or
        <router-link :to="`/t/${tenantId}/admin/settings?section=defaults`">the tenant's own</router-link>.
        What it uses now is under <router-link :to="`/t/${tenantId}/admin/settings?section=limits`">its usage and limits</router-link>.</p>
    </FormSection>
  </SectionForm>
</template>

<script setup>
import { ref } from 'vue'
import SectionForm from '@/components/settings/SectionForm.vue'
import FormSection from '@/components/forms/FormSection.vue'
import FormField from '@/components/forms/FormField.vue'
import { useSectionForm } from '@/composables/useSectionForm'
import { systemAPI } from '@/services/api'

const LIMITS = [
  { key: 'max_extensions', label: 'Extensions', hint: 'Adding more is refused.' },
  { key: 'max_channels', label: 'Outside calls at once', hint: 'In and out together; over it, callers hear busy and calls out are refused. A call forwarded back out counts twice. Emergency calls always go out.' },
  { key: 'recording_storage_gb', label: 'Recording storage (GB)', part: true, hint: 'When full, new calls aren’t recorded; nothing is deleted.' },
  { key: 'spoken_characters', label: 'Spoken characters a month', inherits: 'Empty follows the plan’s defaults, or else the system’s.', hint: 'New text the system’s speech providers say in calls and recordings. Past it the built-in voice speaks; audio already made still plays. The tenant’s own providers don’t count.' },
]
const props = defineProps({ tenantId: { type: [String, Number], required: true } })
const plan = ref(null)

async function load() {
  const t = (await systemAPI.getTenant(props.tenantId)).data
  plan.value = t.profile || null
  const s = JSON.parse(t.settings || '{}')
  // 0 and empty both mean the plan's.
  return Object.fromEntries(LIMITS.map((l) => [l.key, Number(s[l.key]) ? String(s[l.key]) : '']))
}
const { form, loading, loadError, saving, saved, error, dirty, errors, errorCount, refresh, submit, undo } = useSectionForm({
  empty: Object.fromEntries(LIMITS.map((l) => [l.key, ''])),
  load,
  save: async (f) => {
    const settings = Object.fromEntries(LIMITS.map((l) => [l.key, f[l.key].trim() ? Number(f[l.key]) : null]))
    await systemAPI.updateTenant(props.tenantId, { settings: JSON.stringify(settings) })
    return load()
  },
  rules: (f) => Object.fromEntries(LIMITS.map((l) => {
    const v = f[l.key].trim()
    const n = Number(v)
    const good = !v || n === -1 || (n > 0 && Number.isFinite(n) && (l.part || Number.isInteger(n)))
    return [l.key, good ? '' : `Use a ${l.part ? '' : 'whole '}number above 0, -1 for no limit, or leave it empty`]
  })),
})
const fromPlan = (l) => {
  if (l.inherits) return l.inherits
  if (!plan.value) return 'It has no plan, so empty is no limit.'
  const n = plan.value[l.key]
  return `The plan allows ${n > 0 ? n : 'any number'}.`.replace('any number', l.part ? 'any amount' : 'any number')
}
</script>

<style scoped>
.tl-note { margin: 0; font-size: var(--text-sm); color: var(--text-muted); }
</style>
