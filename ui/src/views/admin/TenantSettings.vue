<template>
  <SettingsLayout title="Tenant Settings" :groups="groups" v-slot="{ section }">
    <TenantGeneral v-if="section === 'general'" />

    <FormSection v-else-if="section === 'locations'"><LocationManager /></FormSection>

    <FormSection v-else-if="section === 'modules'" title="Modules"
      description="Turn whole features on or off for this tenant. Changes apply straight away, on phones and in the portal. &quot;Plan default&quot; follows the tenant's plan, or the system default when the plan doesn't set it.">
      <p v-if="!moduleState.loaded" role="status">Loading…</p>
      <ModuleSwitches v-else :modules="moduleState.modules" :save="tenantSettingsAPI.setModule" @update="setModules" @failed="loadModules(true)" />
    </FormSection>

    <FormSection v-else-if="section === 'defaults'" title="Call and voicemail defaults"
      description="Defaults for this tenant's extensions, forwarding, mailboxes, hold music, parking, recordings, faxes, scheduled calls and sign-in. Each follows the plan or the system unless you set it here, and some can be set closer still, on an extension, mailbox or fax box. Values locked by the plan or system can't be changed. Changes save as you make them.">
      <p v-if="inherited.loading.value && !inherited.settings.value.length" role="status">Loading…</p>
      <InheritedSettings v-else scope="tenant" :settings="inherited.settings.value" :busy="inherited.busy.value" @set="inherited.set" />
    </FormSection>

    <FormSection v-else-if="section === 'messaging'" title="Texting"
      description="Opt-outs, automatic replies and how many texts you've sent. Your provider sets up the carrier.">
      <Texting />
    </FormSection>

    <EmailServer v-else-if="section === 'smtp'" />

    <FormSection v-else-if="section === 'email-templates'" title="Email templates"
      description="The wording of the emails this tenant sends. Each one uses the system wording until you change it here.">
      <EmailTemplates />
    </FormSection>

    <div v-else-if="section === 'ai-providers'" class="ts-stack">
      <FormSection title="Transcription"
        description="Turns this tenant's voicemail and call audio into text. The system's providers do it unless you add your own.">
        <template #actions>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="ownSpeech?.byok && !ownSpeech.byok.allowed" @click="ownSpeech?.openForm()">Add speech provider</button>
        </template>
        <SpeechProviders ref="ownSpeech" scope="tenant" />
      </FormSection>
      <FormSection title="Language models"
        description="Summarize this tenant's transcripts. The system's models do it unless you add your own.">
        <template #actions>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="ownModels?.byok && !ownModels.byok.allowed" @click="ownModels?.openForm()">Add language model</button>
        </template>
        <LanguageModels ref="ownModels" scope="tenant" />
      </FormSection>
    </div>

    <FormSection v-else-if="section === 'ai-summaries'" title="AI summaries"
      description="What summaries of this tenant's voicemail and calls include. Add your own instructions and fields, and try them on a sample before saving. When summaries run is under Call and voicemail defaults.">
      <SummaryTemplates scope="tenant" />
    </FormSection>

    <FormSection v-else-if="section === 'api-keys'" title="API keys"><ApiKeys /></FormSection>

    <FormSection v-else-if="section === 'integrations'" title="Integrations"
      description="Send events, such as texts arriving, to your own systems.">
      <Integrations />
    </FormSection>

    <FormSection v-else-if="section === 'sso'" title="Single sign-on"><SignInProviders scope="tenant" /></FormSection>

    <UsageLimits v-else-if="section === 'limits'" />
  </SettingsLayout>
</template>

<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import {
  Settings, MapPin, MessageSquare, Gauge, Mail, Blocks, SlidersHorizontal, FileText, KeyRound, LogIn, Webhook, Sparkles, Bot,
} from 'lucide-vue-next'
import SettingsLayout from '@/components/settings/SettingsLayout.vue'
import FormSection from '@/components/forms/FormSection.vue'
import TenantGeneral from '@/components/settings/TenantGeneral.vue'
import EmailServer from '@/components/settings/EmailServer.vue'
import UsageLimits from '@/components/settings/UsageLimits.vue'
import LocationManager from './LocationManager.vue'
import InheritedSettings from '@/components/settings/InheritedSettings.vue'
import EmailTemplates from '@/components/settings/EmailTemplates.vue'
import SummaryTemplates from '@/components/settings/SummaryTemplates.vue'
import SpeechProviders from '@/views/system/SpeechProviders.vue'
import LanguageModels from '@/views/system/LanguageModels.vue'
import ApiKeys from '@/components/settings/ApiKeys.vue'
import SignInProviders from '@/components/settings/SignInProviders.vue'
import Integrations from '@/components/settings/Integrations.vue'
import ModuleSwitches from '@/components/settings/ModuleSwitches.vue'
import Texting from '@/components/settings/Texting.vue'
import { useInheritedSettings } from '@/composables/useInheritedSettings'
import { tenantSettingsAPI } from '@/services/api'
import { useModules } from '@/services/modules'

const { moduleState, loadModules, setModules, isModuleEnabled } = useModules()
// The tenant's own provider lists, for their Add buttons.
const ownSpeech = ref(null)
const ownModels = ref(null)

const inherited = useInheritedSettings(
  () => tenantSettingsAPI.listSettingValues(),
  (module, key, value, locked) => tenantSettingsAPI.setSettingValue(module, key, value, locked),
  inject('toast'),
)

const groups = computed(() => [
  { title: 'General', items: [
    { id: 'general', label: 'General', icon: Settings },
    { id: 'locations', label: 'Locations (E911)', icon: MapPin },
    { id: 'modules', label: 'Modules', icon: Blocks },
    { id: 'defaults', label: 'Call and voicemail defaults', icon: SlidersHorizontal },
    { id: 'limits', label: 'Usage and limits', icon: Gauge },
  ] },
  { title: 'Email and texting', items: [
    { id: 'smtp', label: 'Email server', icon: Mail },
    { id: 'email-templates', label: 'Email templates', icon: FileText },
    { id: 'messaging', label: 'Texting', icon: MessageSquare, module: 'texting' },
  ] },
  { title: 'AI', items: [
    { id: 'ai-providers', label: 'AI providers', icon: Bot, module: 'transcription' },
    { id: 'ai-summaries', label: 'AI summaries', icon: Sparkles, module: 'transcription' },
  ] },
  { title: 'Access and integrations', items: [
    { id: 'sso', label: 'Single sign-on', icon: LogIn },
    { id: 'api-keys', label: 'API keys', icon: KeyRound },
    { id: 'integrations', label: 'Integrations', icon: Webhook },
  ] },
].map((g) => ({ ...g, items: g.items.filter((s) => !s.module || isModuleEnabled(s.module)) })).filter((g) => g.items.length))

onMounted(() => {
  loadModules(true)
  inherited.refresh()
})
</script>

<style scoped>
.ts-stack { display: flex; flex-direction: column; gap: var(--spacing-5); }
</style>
