<template>
  <div class="view-header">
    <div class="header-content">
      <h2>Tenant Settings</h2>
      <p class="text-muted text-sm">Configure tenant environment, features, and integrations.</p>
    </div>
    <button class="btn-primary" @click="saveSettings">Save All Changes</button>
  </div>

  <div class="settings-layout">
    <div class="settings-nav">
      <div class="nav-group">
        <span class="nav-group-title">General</span>
        <div class="nav-item" :class="{ active: activeSection === 'general' }" @click="activeSection = 'general'">
          <SettingsIcon class="nav-icon" />
          <span>General</span>
        </div>

        <div class="nav-item" :class="{ active: activeSection === 'locations' }" @click="activeSection = 'locations'">
          <MapPinIcon class="nav-icon" />
          <span>Locations (E911)</span>
        </div>

        <div class="nav-item" :class="{ active: activeSection === 'modules' }" @click="activeSection = 'modules'">
          <BlocksIcon class="nav-icon" />
          <span>Modules</span>
        </div>

        <div class="nav-item" :class="{ active: activeSection === 'defaults' }" @click="activeSection = 'defaults'">
          <SlidersIcon class="nav-icon" />
          <span>Call &amp; voicemail defaults</span>
        </div>
      </div>

      <div class="nav-group">
        <span class="nav-group-title">Integrations</span>
        <div class="nav-item" :class="{ active: activeSection === 'messaging' }" @click="activeSection = 'messaging'">
          <MessageSquareIcon class="nav-icon" />
          <span>Texting</span>
        </div>
        <div class="nav-item" :class="{ active: activeSection === 'smtp' }" @click="activeSection = 'smtp'">
          <MailIcon class="nav-icon" />
          <span>SMTP / Email</span>
        </div>
        <div class="nav-item" :class="{ active: activeSection === 'email-templates' }" @click="activeSection = 'email-templates'">
          <FileTextIcon class="nav-icon" />
          <span>Email templates</span>
        </div>
        <div v-if="isModuleEnabled('transcription')" class="nav-item" :class="{ active: activeSection === 'ai-providers' }"
          @click="activeSection = 'ai-providers'">
          <BotIcon class="nav-icon" />
          <span>AI providers</span>
        </div>
        <div v-if="isModuleEnabled('transcription')" class="nav-item" :class="{ active: activeSection === 'ai-summaries' }"
          @click="activeSection = 'ai-summaries'">
          <SparklesIcon class="nav-icon" />
          <span>AI summaries</span>
        </div>

        <div class="nav-item" :class="{ active: activeSection === 'api-keys' }" @click="activeSection = 'api-keys'">
          <KeyRoundIcon class="nav-icon" />
          <span>API keys</span>
        </div>
        <div class="nav-item" :class="{ active: activeSection === 'integrations' }" @click="activeSection = 'integrations'">
          <WebhookIcon class="nav-icon" />
          <span>Integrations</span>
        </div>

        <div class="nav-item" :class="{ active: activeSection === 'hospitality' }" @click="activeSection = 'hospitality'">
          <HotelIcon class="nav-icon" />
          <span>Hospitality</span>
        </div>
      </div>

      <div class="nav-group">
        <span class="nav-group-title">Appearance</span>
        <div class="nav-item" :class="{ active: activeSection === 'whitelabel' }" @click="activeSection = 'whitelabel'">
          <PaletteIcon class="nav-icon" />
          <span>White Label</span>
        </div>
      </div>

      <div class="nav-group">
        <span class="nav-group-title">Security</span>
        <div class="nav-item" :class="{ active: activeSection === 'security' }" @click="activeSection = 'security'">
          <ShieldIcon class="nav-icon" />
          <span>SSL & Security</span>
        </div>
        <div class="nav-item" :class="{ active: activeSection === 'limits' }" @click="activeSection = 'limits'">
          <GaugeIcon class="nav-icon" />
          <span>Usage & Limits</span>
        </div>
      </div>
    </div>

    <div class="settings-content">
      
      <!-- GENERAL -->
      <div v-if="activeSection === 'general'" class="settings-panel">
        <div class="panel-header">
          <h3>General Configuration</h3>
        </div>
        
        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Tenant Name</h4>
              <p>Display name of the tenant.</p>
            </div>
            <input type="text" class="input-field" v-model="settings.name" placeholder="Tenant Name">
          </div>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>SIP Domain</h4>
              <p>Main SIP domain for device registration.</p>
            </div>
            <input type="text" class="input-field" v-model="settings.sipDomain" placeholder="sip.tenant.com">
          </div>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Portal Domain</h4>
              <p>Custom domain for user portal access.</p>
            </div>
            <input type="text" class="input-field" v-model="settings.portalDomain" placeholder="portal.tenant.com">
          </div>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Timezone</h4>
              <p>Used for schedules and call logs.</p>
            </div>
            <select class="input-field" v-model="settings.timezone">
              <option value="America/Los_Angeles">America/Los_Angeles (PST)</option>
              <option value="America/New_York">America/New_York (EST)</option>
              <option value="America/Chicago">America/Chicago (CST)</option>
              <option value="UTC">UTC</option>
            </select>
          </div>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4><label for="tenant-country">Country</label></h4>
              <p>How people here dial outside numbers. {{ countryExample }}</p>
            </div>
            <select id="tenant-country" class="input-field" v-model="settings.country">
              <option v-for="c in countries" :key="c.code" :value="c.code">{{ c.name }} (+{{ c.calling_code }})</option>
            </select>
          </div>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Operator Extension</h4>
              <p>Extension for operator/receptionist.</p>
            </div>
            <input type="text" class="input-field code" v-model="settings.operatorExt" style="width: 80px">
          </div>
        </div>

        <div class="divider"></div>

        <div class="panel-header">
          <h3>Emergency & E911</h3>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Fallback Caller ID</h4>
              <p>Used when E911 location cannot be determined.</p>
            </div>
            <input type="text" class="input-field" v-model="settings.fallbackCallerId" placeholder="+14155559111">
          </div>
        </div>

        <div class="setting-card toggle-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Enable Panic Button (999)</h4>
              <p>Allow 999 to trigger emergency alert system.</p>
            </div>
            <label class="switch">
              <input type="checkbox" v-model="settings.panicEnabled">
              <span class="slider round"></span>
            </label>
          </div>
        </div>
      </div>



      <!-- LOCATIONS -->
      <div v-if="activeSection === 'locations'" class="settings-panel">
        <LocationManager />
      </div>

      <!-- MESSAGING -->
      <div v-if="activeSection === 'messaging'" class="settings-panel">
        <div class="panel-header">
          <h3>Texting</h3>
        </div>
        <p class="panel-desc">Opt-outs, automatic replies and how many texts you've sent. Your provider sets up the carrier. Everything here saves on its own, not with "Save All Changes".</p>
        <Texting />
      </div>

      <!-- SMTP -->
      <div v-if="activeSection === 'smtp'" class="settings-panel">
        <div class="panel-header">
          <h3>SMTP / Email Settings</h3>
        </div>
        <p class="panel-desc">Configure tenant-specific email settings. Leave disabled to use system defaults.</p>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Override System SMTP</h4>
              <p>Use custom SMTP settings instead of system defaults.</p>
            </div>
            <label class="switch">
              <input type="checkbox" v-model="smtpSettings.override">
              <span class="slider round"></span>
            </label>
          </div>
        </div>

        <div v-if="smtpSettings.override">
          <div class="setting-card">
            <div class="setting-row">
              <div class="setting-info">
                <h4>SMTP Host</h4>
                <p>Your outgoing mail server.</p>
              </div>
              <input type="text" class="input-field" v-model="smtpSettings.host" placeholder="smtp.example.com">
            </div>
          </div>

          <div class="setting-card">
            <div class="setting-row">
              <div class="setting-info">
                <h4>Port</h4>
                <p>Usually 587 for TLS or 465 for SSL.</p>
              </div>
              <input type="text" class="input-field small" v-model="smtpSettings.port" placeholder="587">
            </div>
          </div>

          <div class="setting-card">
            <div class="setting-row">
              <div class="setting-info">
                <h4>Username</h4>
                <p>SMTP authentication username.</p>
              </div>
              <input type="text" class="input-field" v-model="smtpSettings.username">
            </div>
          </div>

          <div class="setting-card">
            <div class="setting-row">
              <div class="setting-info">
                <h4>Password</h4>
                <p>SMTP authentication password.</p>
              </div>
              <input type="password" class="input-field" v-model="smtpSettings.password">
            </div>
          </div>

          <div class="setting-card">
            <div class="setting-row">
              <div class="setting-info">
                <h4>From Email</h4>
                <p>Sender email address for this tenant.</p>
              </div>
              <input type="email" class="input-field" v-model="smtpSettings.fromEmail" placeholder="voicemail@yourdomain.com">
            </div>
          </div>

          <div class="setting-card">
            <div class="setting-row">
              <div class="setting-info">
                <h4>Encryption</h4>
                <p>Connection security method.</p>
              </div>
              <select class="input-field" v-model="smtpSettings.encryption">
                <option value="tls">TLS (Recommended)</option>
                <option value="ssl">SSL</option>
                <option value="none">None</option>
              </select>
            </div>
          </div>

          <button class="btn-secondary" @click="testSmtp">Send Test Email</button>
        </div>

        <div v-else class="info-card">
          <div class="info-label">Using System Defaults</div>
          <p class="info-desc">This tenant is using the global SMTP server configured in System Settings. Enable override above to use custom settings.</p>
        </div>
      </div>



      <!-- EMAIL TEMPLATES -->
      <div v-if="activeSection === 'email-templates'" class="settings-panel">
        <div class="panel-header">
          <h3>Email templates</h3>
        </div>
        <p class="panel-desc">The wording of the emails this tenant sends. Each one uses the system wording until you override it here. Each saves on its own, not with "Save All Changes".</p>
        <EmailTemplates />
      </div>

      <!-- AI PROVIDERS (bring your own key) -->
      <div v-if="activeSection === 'ai-providers'" class="settings-panel">
        <div class="panel-header">
          <h3>AI providers</h3>
        </div>
        <p class="panel-desc">
          Where this tenant's voicemail and call audio is transcribed, and its transcripts summarized. It uses the
          system's providers unless you add your own here. Each saves on its own, not with "Save All Changes".
        </p>
        <section class="byok-section" aria-labelledby="byok-speech">
          <div class="byok-head">
            <h4 id="byok-speech">Transcription</h4>
            <button class="btn-secondary" :disabled="ownSpeech?.byok && !ownSpeech.byok.allowed" @click="ownSpeech?.openForm()">
              Add speech provider
            </button>
          </div>
          <SpeechProviders ref="ownSpeech" scope="tenant" />
        </section>
        <section class="byok-section" aria-labelledby="byok-models">
          <div class="byok-head">
            <h4 id="byok-models">Language models</h4>
            <button class="btn-secondary" :disabled="ownModels?.byok && !ownModels.byok.allowed" @click="ownModels?.openForm()">
              Add language model
            </button>
          </div>
          <LanguageModels ref="ownModels" scope="tenant" />
        </section>
      </div>

      <!-- AI SUMMARY TEMPLATES -->
      <div v-if="activeSection === 'ai-summaries'" class="settings-panel">
        <div class="panel-header">
          <h3>AI summaries</h3>
        </div>
        <p class="panel-desc">
          What summaries of this tenant's voicemail and calls include. Add your own instructions and fields, and try
          them on a sample before saving. When summaries run is under Call &amp; voicemail defaults. Each template
          saves on its own, not with "Save All Changes".
        </p>
        <SummaryTemplates scope="tenant" />
      </div>

      <!-- API KEYS -->
      <div v-if="activeSection === 'api-keys'" class="settings-panel">
        <div class="panel-header">
          <h3>API keys</h3>
        </div>
        <p class="panel-desc">Keys save on their own, not with "Save All Changes".</p>
        <ApiKeys />
      </div>

      <!-- INTEGRATIONS -->
      <div v-if="activeSection === 'integrations'" class="settings-panel">
        <div class="panel-header">
          <h3>Integrations</h3>
        </div>
        <p class="panel-desc">Send events, such as texts arriving, to your own systems. Everything here saves on its own, not with "Save All Changes".</p>
        <Integrations />
      </div>

      <!-- MODULES -->
      <div v-if="activeSection === 'modules'" class="settings-panel">
        <div class="panel-header">
          <h3>Modules</h3>
        </div>
        <p class="panel-desc">
          Turn whole features on or off for this tenant. Changes apply straight away, on phones and in the portal.
          "Plan default" follows the tenant's plan, or the system default when the plan doesn't set it.
        </p>

        <div v-if="!moduleState.loaded" class="info-card"><p>Loading modules…</p></div>


        <div v-for="mod in moduleState.modules" :key="mod.key" class="setting-card module-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>
                {{ mod.label }}
                <span class="module-state" :class="mod.enabled ? 'on' : 'off'">{{ mod.enabled ? 'On' : 'Off' }}</span>
              </h4>
              <p>{{ mod.description }}</p>
              <p class="module-source">{{ moduleSourceText(mod) }}</p>
            </div>
            <select
              class="input-field module-select"
              :value="mod.override === null || mod.override === undefined ? 'inherit' : (mod.override ? 'on' : 'off')"
              :disabled="savingModule === mod.key"
              :aria-label="`${mod.label} setting`"
              @change="changeModule(mod, $event.target.value)"
            >
              <option value="inherit">Plan default ({{ inheritedValue(mod) ? 'on' : 'off' }})</option>
              <option value="on" :disabled="!mod.allowed_by_plan">On{{ mod.allowed_by_plan ? '' : ' (not in plan)' }}</option>
              <option value="off">Off</option>
            </select>
          </div>
          <div v-if="!mod.enabled && mod.effects?.length" class="module-effects">
            <span class="effects-title">While it's off:</span>
            <ul>
              <li v-for="e in mod.effects" :key="e">{{ e }}</li>
            </ul>
          </div>
        </div>
      </div>

      <!-- CALL & VOICEMAIL DEFAULTS (inherited settings) -->
      <div v-if="activeSection === 'defaults'" class="settings-panel">
        <div class="panel-header">
          <h3>Call &amp; voicemail defaults</h3>
        </div>
        <p class="panel-desc">
          Defaults for every extension and mailbox in this tenant. Each one follows the tenant's plan or the
          system unless you set it here; an extension or mailbox can still set its own where shown.
          Values locked by the plan or system can't be changed here.
        </p>
        <div v-if="inherited.loading.value && !inherited.settings.value.length" class="info-card"><p>Loading…</p></div>
        <InheritedSettings
          v-else
          scope="tenant"
          :settings="inherited.settings.value"
          :busy="inherited.busy.value"
          @set="inherited.set"
        />
      </div>

      <!-- HOSPITALITY -->
      <div v-if="activeSection === 'hospitality'" class="settings-panel">
        <div class="panel-header">
          <h3>Hospitality Module</h3>
        </div>

        <div class="setting-card toggle-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Enable Hospitality Features</h4>
              <p>Activate hotel/property management features.</p>
            </div>
            <label class="switch">
              <input type="checkbox" v-model="hospitality.enabled">
              <span class="slider round"></span>
            </label>
          </div>
        </div>

        <div class="info-card" v-if="hospitality.enabled">
          <p>PMS integration, room codes, and housekeeping status are managed in the dedicated Hospitality dashboard.</p>
          <button class="btn-secondary" @click="$router.push('/admin/hospitality')">
            <ExternalLinkIcon class="btn-icon-left" />
            Open Hospitality Dashboard
          </button>
        </div>
      </div>

      <!-- WHITE LABEL -->
      <div v-if="activeSection === 'whitelabel'" class="settings-panel">
        <div class="panel-header">
          <h3>Brand Customization</h3>
        </div>
        <p class="panel-desc">Customize the look and feel of the user portal.</p>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Brand Name</h4>
              <p>Displayed in portal header and emails.</p>
            </div>
            <input type="text" class="input-field" v-model="branding.name" placeholder="Company Name">
          </div>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Logo URL</h4>
              <p>Company logo for portal and emails.</p>
            </div>
            <div class="input-group">
              <input type="text" class="input-field" v-model="branding.logoUrl" placeholder="https://...">
              <button class="btn-secondary small" @click="triggerLogoUpload">Upload</button>
            </div>
            <input ref="logoInput" type="file" accept="image/*" @change="handleLogoUpload" style="display: none;">
          </div>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Primary Color</h4>
              <p>Accent color for buttons and links.</p>
            </div>
            <div class="color-picker">
              <input type="color" v-model="branding.primaryColor">
              <input type="text" class="input-field code" v-model="branding.primaryColor" style="width: 90px">
            </div>
          </div>
        </div>

        <div class="brand-preview">
          <span class="preview-label">Preview</span>
          <div class="preview-box" :style="{ '--preview-color': branding.primaryColor }">
            <div class="preview-header">
              <img v-if="branding.logoUrl" :src="branding.logoUrl" class="preview-logo">
              <span v-else class="preview-brand">{{ branding.name }}</span>
            </div>
            <button class="preview-btn" @click="previewBrand">Sample Button</button>
          </div>
        </div>
      </div>

      <!-- SECURITY -->
      <div v-if="activeSection === 'security'" class="settings-panel">
        <div class="panel-header">
          <h3>SSL & Security</h3>
        </div>

        <div class="setting-card toggle-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Enable SSL / HTTPS</h4>
              <p>Secure web access with TLS encryption.</p>
            </div>
            <label class="switch">
              <input type="checkbox" v-model="security.sslEnabled">
              <span class="slider round"></span>
            </label>
          </div>
        </div>

        <div v-if="security.sslEnabled" class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>SSL Domain</h4>
              <p>Custom domain for SSL certificate.</p>
            </div>
            <input type="text" class="input-field" v-model="security.sslDomain" placeholder="secure.tenant.com">
          </div>
        </div>

        <div class="setting-card toggle-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Force HTTPS Redirect</h4>
              <p>Redirect all HTTP traffic to HTTPS.</p>
            </div>
            <label class="switch">
              <input type="checkbox" v-model="security.forceHttps">
              <span class="slider round"></span>
            </label>
          </div>
        </div>

        <div class="divider"></div>

        <div class="panel-header">
          <h3>Certificate</h3>
        </div>

        <div class="cert-card valid">
          <div class="cert-icon">🔒</div>
          <div class="cert-info">
            <span class="cert-issuer">Let's Encrypt Authority X3</span>
            <span class="cert-domain">*.callsign.io (Wildcard)</span>
            <span class="cert-expiry">Expires: Dec 12, 2025</span>
          </div>
          <div class="cert-actions">
            <button class="btn-secondary small" @click="renewCertificate">Renew</button>
            <button class="btn-secondary small" @click="replaceCertificate">Replace</button>
          </div>
        </div>
      </div>

      <!-- LIMITS -->
      <div v-if="activeSection === 'limits'" class="settings-panel">
        <div class="panel-header">
          <h3>Usage & Quotas</h3>
        </div>
        <p class="panel-desc">What this tenant uses against its plan. Creating more than the plan allows is refused; the plan is set by the system administrator.</p>

        <div v-if="!usage.length" class="info-card"><p>Loading usage…</p></div>
        <div v-else class="usage-grid">
          <div v-for="u in usage" :key="u.resource" class="usage-card">
            <div class="usage-header">
              <span class="usage-label">{{ capitalize(u.label) }}</span>
              <span class="usage-value">{{ u.used }} / {{ u.limit < 0 ? 'Unlimited' : u.limit }}</span>
            </div>
            <div class="usage-bar">
              <div class="usage-fill" :style="usageFill(u)"></div>
            </div>
          </div>
        </div>

        <div class="divider"></div>

        <div class="panel-header">
          <h3>Default User Limits</h3>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Voicemail message limit</h4>
              <p>Messages per mailbox, message length and the other voicemail defaults are in
                <button type="button" class="btn-link" @click="activeSection = 'defaults'">Call &amp; voicemail defaults</button>.</p>
            </div>
          </div>
        </div>

        <div class="setting-card">
          <div class="setting-row">
            <div class="setting-info">
              <h4>Fax Retention</h4>
              <p>How long to keep fax documents.</p>
            </div>
            <select class="input-field" v-model="limits.faxRetention">
              <option value="30">30 Days</option>
              <option value="60">60 Days</option>
              <option value="90">90 Days</option>
              <option value="0">Forever</option>
            </select>
          </div>
        </div>
      </div>

    </div>
  </div>
</template>

<script setup>
import { ref, computed, onMounted, inject, watch } from 'vue'
import { useRoute } from 'vue-router'
import { 
  Settings as SettingsIcon, MapPin as MapPinIcon,
  MessageSquare as MessageSquareIcon, Building as HotelIcon,
  Palette as PaletteIcon, Shield as ShieldIcon, Gauge as GaugeIcon,
  ExternalLink as ExternalLinkIcon, Mail as MailIcon, Blocks as BlocksIcon,
  SlidersHorizontal as SlidersIcon, FileText as FileTextIcon, KeyRound as KeyRoundIcon, Webhook as WebhookIcon,
  Sparkles as SparklesIcon, Bot as BotIcon
} from 'lucide-vue-next'
import LocationManager from './LocationManager.vue'
import InheritedSettings from '@/components/settings/InheritedSettings.vue'
import EmailTemplates from '@/components/settings/EmailTemplates.vue'
import SummaryTemplates from '@/components/settings/SummaryTemplates.vue'
import SpeechProviders from '@/views/system/SpeechProviders.vue'
import LanguageModels from '@/views/system/LanguageModels.vue'
import ApiKeys from '@/components/settings/ApiKeys.vue'
import Integrations from '@/components/settings/Integrations.vue'
import Texting from '@/components/settings/Texting.vue'
import { useInheritedSettings } from '@/composables/useInheritedSettings'
import { tenantSettingsAPI } from '@/services/api'
import { useModules } from '@/services/modules'

const toast = inject('toast')
const isLoading = ref(false)
// ?section=smtp opens that section (the setup checklist links here).
const route = useRoute()
const activeSection = ref(route.query.section || 'general')
watch(() => route.query.section, (s) => { if (s) activeSection.value = s })

const settings = ref({
  name: '',
  sipDomain: '',
  domain: '',
  portalDomain: '',
  timezone: 'America/Los_Angeles',
  country: 'US',
  operatorExt: '0',
  fallbackCallerId: '',
  panicEnabled: false
})

// Countries come from the API (models.Countries), with how each dials.
const countries = ref([{ code: 'US', name: 'United States', calling_code: '1', exit_code: '011' }])
const countryExample = computed(() => {
  const c = countries.value.find((x) => x.code === settings.value.country)
  if (!c) return ''
  return c.calling_code === '1'
    ? `Numbers become +1…; ${c.exit_code} dials abroad.`
    : `National numbers become +${c.calling_code}…; ${c.exit_code} dials abroad.`
})

const smtpSettings = ref({
  override: false,
  host: '',
  port: '587',
  username: '',
  password: '',
  fromEmail: '',
  encryption: 'tls'
})


const hospitality = ref({ enabled: false })

const branding = ref({
  whitelabelEnabled: false,
  name: '',
  logoUrl: '',
  primaryColor: '#6366f1'
})

const security = ref({
  sslEnabled: false,
  sslDomain: '',
  forceHttps: true
})

const limits = ref({
  vmLimit: 100,
  faxRetention: '30'
})

// Capability modules (voicemail, ...). Each change saves on its own.
const { moduleState, loadModules, setModules, isModuleEnabled } = useModules()
// The tenant's own provider panels, for their Add buttons.
const ownSpeech = ref(null)
const ownModels = ref(null)
const savingModule = ref(null)

// What the module would be without the tenant's own override.
function inheritedValue(mod) {
  if (mod.plan_value !== null && mod.plan_value !== undefined) return mod.plan_value
  return mod.default
}

function moduleSourceText(mod) {
  if (!mod.allowed_by_plan) return "Not included in this tenant's plan. A system admin can change the plan."
  if (mod.source === 'tenant') return `Set for this tenant (the plan default is ${inheritedValue(mod) ? 'on' : 'off'}).`
  if (mod.source === 'profile') return "Following the tenant's plan."
  return 'Following the system default.'
}

async function changeModule(mod, value) {
  const enabled = value === 'inherit' ? null : value === 'on'
  const turningOff = enabled === false || (enabled === null && !inheritedValue(mod))
  if (mod.enabled && turningOff && !window.confirm(
    `Turn off ${mod.label} for this tenant?\n\n${(mod.effects || []).map(e => '• ' + e).join('\n')}\n\nExisting data (mailboxes, messages) is kept.`
  )) {
    // Put the select back.
    setModules([...moduleState.modules])
    return
  }
  savingModule.value = mod.key
  try {
    const res = await tenantSettingsAPI.setModule(mod.key, enabled)
    setModules(Array.isArray(res.data) ? res.data : [])
    const now = moduleState.modules.find(m => m.key === mod.key)
    toast.success(`${mod.label} is now ${now?.enabled ? 'on' : 'off'}`)
  } catch (error) {
    toast.error(error.message || `Failed to update ${mod.label}`)
    await loadModules(true)
  } finally {
    savingModule.value = null
  }
}

// Inherited call and voicemail settings (tenant scope).
const inherited = useInheritedSettings(
  () => tenantSettingsAPI.listSettingValues(),
  (module, key, value, locked) => tenantSettingsAPI.setSettingValue(module, key, value, locked),
  toast,
)

const usage = ref([])
const capitalize = (t) => (t ? t.charAt(0).toUpperCase() + t.slice(1) : t)
// Unlimited shows an empty bar; amber from 80%, red at the limit.
const usageFill = (u) => {
  if (u.limit < 0) return { width: '0%' }
  const pct = u.limit === 0 ? 100 : Math.min(100, Math.round((u.used / u.limit) * 100))
  const color = pct >= 100 ? '#ef4444' : pct >= 80 ? '#f59e0b' : '#22c55e'
  return { width: pct + '%', background: color }
}
const loadUsage = async () => {
  try {
    const res = await tenantSettingsAPI.usage()
    usage.value = Array.isArray(res.data) ? res.data : []
  } catch {
    usage.value = []
  }
}

onMounted(async () => {
  loadModules(true)
  loadUsage()
  inherited.refresh()
  await loadSettings()
})

async function loadSettings() {
  isLoading.value = true
  try {
    // Load all settings in parallel
    const [settingsRes, brandingRes, smtpRes, hospitalityRes] = await Promise.allSettled([
      tenantSettingsAPI.get(),
      tenantSettingsAPI.getBranding(),
      tenantSettingsAPI.getSmtp(),
      tenantSettingsAPI.getHospitality()
    ])

    if (settingsRes.status === 'fulfilled' && settingsRes.value.data) {
      const s = settingsRes.value.data.settings || {}
      if (Array.isArray(settingsRes.value.data.countries)) countries.value = settingsRes.value.data.countries
      settings.value = {
        name: settingsRes.value.data.name || '',
        sipDomain: s.sip_domain || settingsRes.value.data.domain || '',
        domain: settingsRes.value.data.domain || '', // Store main domain
        portalDomain: s.portal_domain || '',
        timezone: s.timezone || 'America/Los_Angeles',
        country: s.country || 'US',
        operatorExt: s.operator_ext || '0',
        fallbackCallerId: s.fallback_caller_id || '',
        panicEnabled: s.panic_enabled || false
      }
      security.value.sslEnabled = settingsRes.value.data.ssl_enabled || false
      security.value.sslDomain = settingsRes.value.data.ssl_domain || ''
    }

    if (brandingRes.status === 'fulfilled' && brandingRes.value.data) {
      const b = brandingRes.value.data
      branding.value = {
        whitelabelEnabled: b.whitelabel_enabled || false,
        name: b.name || '',
        logoUrl: b.logo_url || '',
        primaryColor: b.primary_color || '#6366f1'
      }
    }

    if (smtpRes.status === 'fulfilled' && smtpRes.value.data) {
      const sm = smtpRes.value.data
      smtpSettings.value = {
        override: sm.override || false,
        host: sm.host || '',
        port: sm.port || '587',
        username: sm.username || '',
        password: '', // Never expose password
        fromEmail: sm.from_email || '',
        encryption: sm.encryption || 'tls'
      }
    }

    if (hospitalityRes.status === 'fulfilled' && hospitalityRes.value.data) {
      hospitality.value.enabled = hospitalityRes.value.data.enabled || false
    }
  } catch (error) {
    console.error('Failed to load tenant settings:', error)
  } finally {
    isLoading.value = false
  }
}

const saveSettings = async () => {
  try {
    // Save all settings sections
    await Promise.all([
      tenantSettingsAPI.update({
        name: settings.value.name,
        domain: settings.value.sipDomain, // Use sipDomain input as main domain
        ssl_domain: security.value.sslDomain,
        ssl_enabled: security.value.sslEnabled,
        sip_domain: settings.value.sipDomain, // Keep jsonb sync
        portal_domain: settings.value.portalDomain,
        timezone: settings.value.timezone,
        country: settings.value.country,
        operator_ext: settings.value.operatorExt,
        fallback_caller_id: settings.value.fallbackCallerId,
        panic_enabled: settings.value.panicEnabled,
        force_https: security.value.forceHttps,
        vm_limit: limits.value.vmLimit,
        fax_retention: limits.value.faxRetention
      }),
      tenantSettingsAPI.updateBranding({
        whitelabel_enabled: branding.value.whitelabelEnabled,
        name: branding.value.name,
        logo_url: branding.value.logoUrl,
        primary_color: branding.value.primaryColor
      }),
      tenantSettingsAPI.updateSmtp({
        override: smtpSettings.value.override,
        host: smtpSettings.value.host,
        port: smtpSettings.value.port,
        username: smtpSettings.value.username,
        password: smtpSettings.value.password,
        from_email: smtpSettings.value.fromEmail,
        encryption: smtpSettings.value.encryption
      }),
      tenantSettingsAPI.updateHospitality({
        enabled: hospitality.value.enabled
      })
    ])
    toast?.success('All settings saved successfully')
  } catch (error) {
    toast?.error(error.message, 'Failed to save settings')
  }
}

const testSmtp = async () => {
  try {
    await tenantSettingsAPI.testSmtp()
    toast?.success('Test email sent successfully')
  } catch (error) {
    toast?.error(error.message, 'Failed to send test email')
  }
}


const regenerateSecret = () => {
  // This would need an API endpoint
  toast?.info('Secret regeneration requires system admin')
}

const logoInput = ref(null)

const triggerLogoUpload = () => {
  logoInput.value?.click()
}

const handleLogoUpload = async (event) => {
  const file = event.target.files?.[0]
  if (!file) return

  const validTypes = ['image/jpeg', 'image/png', 'image/gif', 'image/svg+xml', 'image/webp']
  if (!validTypes.includes(file.type)) {
    toast?.error('Invalid file type. Please upload an image (JPEG, PNG, GIF, SVG, or WebP).')
    return
  }

  if (file.size > 2 * 1024 * 1024) {
    toast?.error('File too large. Maximum size is 2MB.')
    return
  }

  try {
    const reader = new FileReader()
    reader.onload = (e) => {
      branding.value.logoUrl = e.target?.result
      toast?.success('Logo uploaded successfully')
    }
    reader.readAsDataURL(file)
  } catch (error) {
    toast?.error('Failed to read logo file')
  }
}

const previewBrand = () => {
  toast?.info(`Preview: ${branding.value.name || 'Brand'} with color ${branding.value.primaryColor}`)
}

const renewCertificate = () => {
  toast?.info('Certificate renewal initiated. You will receive an email when complete.')
}

const replaceCertificate = () => {
  toast?.info('Certificate replacement requires a new CSR. Contact support to proceed.')
}
</script>

<style scoped>
.module-card .setting-row { align-items: flex-start; }
.module-select { min-width: 190px; }
.module-state { margin-left: 8px; padding: 1px 8px; border-radius: 10px; font-size: 11px; font-weight: 600; vertical-align: middle; }
.module-state.on { background: #dcfce7; color: #166534; }
.module-state.off { background: #f1f5f9; color: #475569; }
.module-source { margin-top: 6px; font-size: 12px; color: var(--text-muted); }
.module-effects { margin-top: 12px; padding: 10px 12px; border-radius: 6px; background: #f8fafc; font-size: 12px; color: var(--text-secondary, #475569); }
.module-effects .effects-title { font-weight: 600; }
.module-effects ul { margin: 6px 0 0 18px; padding: 0; }
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: var(--spacing-lg); }

.settings-layout { display: flex; gap: 24px; align-items: flex-start; }

/* Navigation */
.settings-nav { width: 200px; background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 12px; position: sticky; top: 20px; }
.nav-group { margin-bottom: 16px; }
.nav-group:last-child { margin-bottom: 0; }
.nav-group-title { font-size: 10px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); padding: 8px 12px 4px; display: block; }

.nav-item { display: flex; align-items: center; gap: 10px; padding: 10px 12px; border-radius: var(--radius-sm); cursor: pointer; font-size: 13px; font-weight: 500; color: var(--text-main); }
.nav-item:hover { background: var(--bg-app); }
.nav-item.active { background: var(--primary-light); color: var(--primary-color); }
.nav-icon { width: 16px; height: 16px; opacity: 0.7; }
.nav-item.active .nav-icon { opacity: 1; }

/* Content */
.settings-content { flex: 1; min-width: 0; max-width: 700px; }
.settings-panel { background: white; border: 1px solid var(--border-color); border-radius: var(--radius-md); padding: 24px; }

.panel-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; }
.panel-header h3 { font-size: 16px; font-weight: 600; margin: 0; }
.panel-desc { font-size: 13px; color: var(--text-muted); margin-bottom: 20px; }

/* Setting Cards */
.setting-card { padding: 16px; background: var(--bg-app); border-radius: var(--radius-sm); margin-bottom: 12px; }
.setting-card.toggle-card { background: white; border: 1px solid var(--border-color); }

.setting-row { display: flex; justify-content: space-between; align-items: center; gap: 16px; }
.setting-info { flex: 1; }
.setting-info h4 { font-size: 14px; font-weight: 600; margin: 0 0 2px; }
.setting-info p { font-size: 12px; color: var(--text-muted); margin: 0; }

/* Codes Grid */
.codes-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.code-card { display: flex; justify-content: space-between; align-items: center; padding: 12px; background: var(--bg-app); border-radius: var(--radius-sm); }
.code-info { display: flex; flex-direction: column; }
.code-name { font-size: 13px; font-weight: 600; }
.code-desc { font-size: 11px; color: var(--text-muted); }

/* Info Cards */
.info-card { padding: 16px; background: #eff6ff; border: 1px solid #bfdbfe; border-radius: var(--radius-sm); margin-top: 16px; }
.info-label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: #1e40af; margin-bottom: 6px; }
.info-value { display: flex; align-items: center; gap: 8px; }
.info-value code { font-size: 12px; background: white; padding: 6px 10px; border-radius: 4px; flex: 1; }
.info-desc { font-size: 11px; color: #1e40af; margin-top: 8px; }

/* Usage Grid */
.usage-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; }
.usage-card { padding: 16px; background: var(--bg-app); border-radius: var(--radius-sm); }
.usage-header { display: flex; justify-content: space-between; margin-bottom: 8px; }
.usage-label { font-size: 12px; color: var(--text-muted); }
.usage-value { font-size: 14px; font-weight: 600; }
.usage-bar { height: 6px; background: #e5e7eb; border-radius: 3px; overflow: hidden; }
.usage-fill { height: 100%; border-radius: 3px; }

/* Cert Card */
.cert-card { display: flex; align-items: center; gap: 16px; padding: 16px; background: #f0fdf4; border: 1px solid #bbf7d0; border-radius: var(--radius-sm); }
.cert-icon { font-size: 24px; }
.cert-info { flex: 1; display: flex; flex-direction: column; }
.cert-issuer { font-size: 14px; font-weight: 600; color: #15803d; }
.cert-domain { font-size: 12px; color: #166534; }
.cert-expiry { font-size: 11px; color: var(--text-muted); }
.cert-actions { display: flex; gap: 8px; }

/* Brand Preview */
.brand-preview { margin-top: 20px; }
.preview-label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); display: block; margin-bottom: 8px; }
.preview-box { padding: 16px; background: #f8fafc; border: 1px dashed var(--border-color); border-radius: var(--radius-sm); }
.preview-header { margin-bottom: 12px; }
.preview-logo { height: 32px; }
.preview-brand { font-size: 18px; font-weight: 700; color: var(--preview-color, var(--primary-color)); }
.preview-btn { padding: 8px 16px; background: var(--preview-color, var(--primary-color)); color: white; border: none; border-radius: 4px; font-weight: 500; }

/* Color Picker */
.color-picker { display: flex; align-items: center; gap: 8px; }
.color-picker input[type="color"] { width: 40px; height: 40px; border: none; padding: 0; cursor: pointer; }

/* Form Elements */
.input-field { padding: 10px 12px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; min-width: 200px; }
.input-field.code { font-family: monospace; background: white; }
.input-field:focus { outline: none; border-color: var(--primary-color); }
.input-group { display: flex; gap: 8px; }
.divider { height: 1px; background: var(--border-color); margin: 24px 0; }

/* Buttons */
.btn-primary { background-color: var(--primary-color); color: white; border: none; padding: 10px 20px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; }
.btn-secondary { background: white; border: 1px solid var(--border-color); padding: 8px 16px; border-radius: var(--radius-sm); font-size: var(--text-sm); font-weight: 500; color: var(--text-main); cursor: pointer; display: flex; align-items: center; gap: 6px; }
.btn-secondary.small { padding: 6px 10px; font-size: 12px; }
.btn-small { padding: 4px 8px; font-size: 11px; border: 1px solid var(--border-color); background: white; border-radius: 4px; cursor: pointer; }
.btn-link { background: none; border: none; color: var(--primary-color); cursor: pointer; font-size: 12px; font-weight: 500; }
.btn-icon-left { width: 14px; height: 14px; }
.mt-sm { margin-top: 8px; }

/* Switch */
.switch { position: relative; display: inline-block; width: 44px; height: 24px; flex-shrink: 0; }
.switch input { opacity: 0; width: 0; height: 0; }
.slider { position: absolute; cursor: pointer; top: 0; left: 0; right: 0; bottom: 0; background-color: #d1d5db; transition: .3s; }
.slider:before { position: absolute; content: ""; height: 18px; width: 18px; left: 3px; bottom: 3px; background-color: white; transition: .3s; }
input:checked + .slider { background-color: var(--primary-color); }
input:checked + .slider:before { transform: translateX(20px); }
.slider.round { border-radius: 24px; }
.slider.round:before { border-radius: 50%; }

/* ============================================
   RESPONSIVE STYLES - Tenant Settings
   ============================================ */

/* Tablet (max-width: 1024px) */
@media (max-width: 1024px) {
  .settings-layout {
    gap: 16px;
  }
  
  .settings-nav {
    width: 180px;
  }
  
  .settings-content {
    max-width: none;
  }
}

/* Mobile (max-width: 768px) */
@media (max-width: 768px) {
  .view-header {
    flex-direction: column;
    align-items: flex-start;
    gap: 12px;
  }
  
  .view-header .btn-primary {
    width: 100%;
    justify-content: center;
  }
  
  .settings-layout {
    flex-direction: column;
  }
  
  .settings-nav {
    width: 100%;
    position: static;
    padding: 8px;
  }
  
  .nav-group {
    margin-bottom: 8px;
  }
  
  .nav-group-title {
    padding: 6px 8px 4px;
  }
  
  .nav-item {
    padding: 8px 10px;
    font-size: 12px;
  }
  
  .settings-content {
    padding: 16px;
  }
  
  .settings-panel {
    padding: 16px;
  }
  
  .setting-row {
    flex-direction: column;
    align-items: flex-start;
    gap: 12px;
  }
  
  .setting-info {
    width: 100%;
  }
  
  .setting-info h4 {
    font-size: 13px;
  }
  
  .setting-info p {
    font-size: 11px;
  }
  
  .input-field {
    width: 100%;
    min-width: auto;
  }
  
  .input-group {
    width: 100%;
  }
  
  .input-group .input-field {
    flex: 1;
  }
  
  .usage-grid {
    grid-template-columns: 1fr;
    gap: 12px;
  }
  
  .cert-card {
    flex-direction: column;
    align-items: flex-start;
    gap: 12px;
  }
  
  .cert-actions {
    width: 100%;
    justify-content: flex-end;
  }
  
  .color-picker {
    width: 100%;
    justify-content: flex-start;
  }
  
  .brand-preview {
    margin-top: 16px;
  }
  
  .preview-box {
    padding: 12px;
  }
  
  .panel-header {
    flex-direction: column;
    align-items: flex-start;
    gap: 8px;
  }
  
  .panel-header h3 {
    font-size: 15px;
  }
  
  .panel-desc {
    font-size: 12px;
  }
}

/* Small Mobile (max-width: 480px) */
@media (max-width: 480px) {
  .settings-nav {
    display: flex;
    flex-direction: row;
    flex-wrap: wrap;
    gap: 4px;
  }
  
  .nav-group {
    display: contents;
  }
  
  .nav-group-title {
    display: none;
  }
  
  .nav-item {
    padding: 6px 10px;
    border-radius: var(--radius-md);
    background: var(--bg-app);
    border: 1px solid transparent;
  }
  
  .nav-item.active {
    border-color: var(--primary-color);
  }
  
  .nav-item span {
    display: none;
  }
  
  .nav-icon {
    width: 18px;
    height: 18px;
  }
  
  .settings-content {
    padding: 12px;
  }
  
  .settings-panel {
    padding: 12px;
  }
  
  .setting-card {
    padding: 12px;
  }
  
  .info-card {
    padding: 12px;
  }
  
  .info-value {
    flex-direction: column;
    align-items: flex-start;
    gap: 8px;
  }
  
  .info-value code {
    width: 100%;
    word-break: break-all;
  }
  
  .btn-small {
    align-self: flex-end;
  }
  
  .usage-card {
    padding: 12px;
  }
  
  .divider {
    margin: 16px 0;
  }
}
.byok-section { display: flex; flex-direction: column; gap: 12px; margin-top: 20px; }
.byok-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.byok-head h4 { margin: 0; font-size: 14px; font-weight: 600; color: var(--text-primary); }
</style>
