<template>
  <SettingsLayout title="Global Settings" :groups="groups" v-slot="{ section }">
    <EmailServer v-if="section === 'smtp'" scope="system" />

    <FormSection v-else-if="section === 'email-templates'" title="Email templates"
      description="The wording every tenant's emails use. A tenant can change any of them in its own settings.">
      <EmailTemplates scope="system" />
    </FormSection>

    <DefaultsForm v-else-if="section === 'defaults'" scope="system" :load="systemAPI.getSettingValues" :save="systemAPI.setSettingValue"
      title="Call, voicemail and sign-in defaults"
      description="Defaults for every tenant. Plans, then tenants, then extensions can set their own, unless you lock one." />

    <Countries v-else-if="section === 'countries'" />

    <FormSection v-else-if="section === 'sso'" title="Single sign-on"><SignInProviders scope="system" /></FormSection>
  </SettingsLayout>
</template>

<script setup>
import { Mail, SlidersHorizontal, FileText, LogIn, Globe } from 'lucide-vue-next'
import SettingsLayout from '@/components/settings/SettingsLayout.vue'
import FormSection from '@/components/forms/FormSection.vue'
import EmailServer from '@/components/settings/EmailServer.vue'
import DefaultsForm from '@/components/settings/DefaultsForm.vue'
import EmailTemplates from '@/components/settings/EmailTemplates.vue'
import SignInProviders from '@/components/settings/SignInProviders.vue'
import Countries from '@/components/system/Countries.vue'
import { systemAPI } from '@/services/api'

const groups = [
  { title: 'Email', items: [
    { id: 'smtp', label: 'Email server', icon: Mail },
    { id: 'email-templates', label: 'Email templates', icon: FileText },
  ] },
  { title: 'Tenants', items: [
    { id: 'defaults', label: 'Call and sign-in defaults', icon: SlidersHorizontal },
    { id: 'countries', label: 'Countries', icon: Globe },
    { id: 'sso', label: 'Single sign-on', icon: LogIn },
  ] },
]
</script>
