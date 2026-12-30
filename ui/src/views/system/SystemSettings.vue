<template>
  <SettingsLayout title="Global Settings" :groups="groups" v-slot="{ section }">
    <EmailServer v-if="section === 'smtp'" scope="system" />

    <FormSection v-else-if="section === 'email-templates'" title="Email templates"
      description="The wording every tenant's emails use. A tenant can change any of them in its own settings.">
      <EmailTemplates scope="system" />
    </FormSection>

    <FormSection v-else-if="section === 'defaults'" title="Call, voicemail and sign-in defaults"
      description="Defaults for every tenant. Plans, then tenants, then extensions can set their own, unless you lock one. Changes save as you make them.">
      <p v-if="inherited.loading.value && !inherited.settings.value.length" role="status">Loading…</p>
      <InheritedSettings v-else scope="system" :settings="inherited.settings.value" :busy="inherited.busy.value" @set="inherited.set" />
    </FormSection>

    <FormSection v-else-if="section === 'sso'" title="Single sign-on"><SignInProviders scope="system" /></FormSection>
  </SettingsLayout>
</template>

<script setup>
import { inject, onMounted } from 'vue'
import { Mail, SlidersHorizontal, FileText, LogIn } from 'lucide-vue-next'
import SettingsLayout from '@/components/settings/SettingsLayout.vue'
import FormSection from '@/components/forms/FormSection.vue'
import EmailServer from '@/components/settings/EmailServer.vue'
import InheritedSettings from '@/components/settings/InheritedSettings.vue'
import EmailTemplates from '@/components/settings/EmailTemplates.vue'
import SignInProviders from '@/components/settings/SignInProviders.vue'
import { useInheritedSettings } from '@/composables/useInheritedSettings'
import { systemAPI } from '@/services/api'

const inherited = useInheritedSettings(
  () => systemAPI.getSettingValues(),
  (module, key, value, locked) => systemAPI.setSettingValue(module, key, value, locked),
  inject('toast', null),
)

const groups = [
  { title: 'Email', items: [
    { id: 'smtp', label: 'Email server', icon: Mail },
    { id: 'email-templates', label: 'Email templates', icon: FileText },
  ] },
  { title: 'Tenants', items: [
    { id: 'defaults', label: 'Call and sign-in defaults', icon: SlidersHorizontal },
    { id: 'sso', label: 'Single sign-on', icon: LogIn },
  ] },
]

onMounted(() => inherited.refresh())
</script>
