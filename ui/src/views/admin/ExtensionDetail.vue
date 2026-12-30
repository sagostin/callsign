<template>
  <div class="view-header">
    <div class="header-left">
      <button class="back-link" @click="$router.push('/admin/extensions')">← Back to Extensions</button>
      <h2>{{ isNew ? 'New Extension' : `${extension.firstName} ${extension.lastName}` }}</h2>
      <span v-if="!isNew" class="ext-badge">Ext {{ extension.ext }}</span>
    </div>
    <div class="header-actions" v-if="!isNew">
      <button class="btn-danger" @click="showDeleteModal = true">Delete Extension</button>
    </div>
  </div>

  <div class="tabs">
    <button class="tab" :class="{ active: activeTab === 'general' }" @click="activeTab = 'general'">General</button>
    <button class="tab" :class="{ active: activeTab === 'call-handling' }" @click="activeTab = 'call-handling'" v-if="!isNew">Call Handling</button>
    <button class="tab" :class="{ active: activeTab === 'voicemail' }" @click="activeTab = 'voicemail'" v-if="!isNew && moduleOptionVisible('voicemail')">Voicemail</button>
    <button class="tab" :class="{ active: activeTab === 'devices' }" @click="activeTab = 'devices'" v-if="!isNew">Devices &amp; apps</button>
    <button class="tab" :class="{ active: activeTab === 'dids' }" @click="activeTab = 'dids'; loadDIDs()" v-if="!isNew">Phone Numbers</button>
  </div>

  <div class="tab-content">
    
    <!-- GENERAL TAB -->
    <div v-if="activeTab === 'general'" class="form-layout">
      <div class="form-main">
        <div class="card">
          <h3>Basic Information</h3>
          <div class="form-grid">
            <div class="form-group">
              <label>Extension Number</label>
              <input type="text" v-model="extension.ext" :disabled="!isNew" class="input-field" placeholder="1000">
            </div>
            
            <div class="form-group">
              <label>Email Address</label>
              <input type="email" v-model="extension.email" class="input-field" placeholder="user@company.com">
            </div>
            
            <div class="form-group">
              <label>First Name</label>
              <input type="text" v-model="extension.firstName" class="input-field" placeholder="Jane">
            </div>
            
            <div class="form-group">
              <label>Last Name</label>
              <input type="text" v-model="extension.lastName" class="input-field" placeholder="Doe">
            </div>

            <div class="form-group full-span">
              <label class="perm-toggle">
                <input type="checkbox" v-model="extension.directoryVisible">
                <span>Listed in the dial-by-name directory</span>
              </label>
              <label class="perm-toggle">
                <input type="checkbox" v-model="extension.directoryExtenVisible" :disabled="!extension.directoryVisible">
                <span>Directory says the extension number</span>
              </label>
              <span class="help-text">Callers dial *411 and spell part of the first or last name.</span>
            </div>
          </div>
        </div>

        <div class="card">
          <h3>Security & Authentication</h3>
          <div class="form-grid">
            <div class="form-group">
              <label>Web Portal Password</label>
              <div class="input-group">
                <input type="password" v-model="extension.webPassword" class="input-field" placeholder="••••••••">
                <button class="btn-secondary small" @click="resetWebPassword">Reset</button>
              </div>
            </div>

            <div v-if="!isNew" class="form-group">
              <label>Two-step sign-in</label>
              <div class="input-group two-step-row">
                <span class="text-sm" :class="twoStep ? '' : 'text-muted'">
                  {{ twoStep ? 'On: signing in needs a code from their app' : 'Off' }}
                </span>
                <button v-if="twoStep" class="btn-secondary small" :disabled="resettingTwoStep" @click="resetTwoStep">Reset</button>
              </div>
            </div>
            
            <div class="form-group">
              <label>Voicemail PIN</label>
              <input type="text" v-model="extension.vmPin" class="input-field code" maxlength="12" inputmode="numeric" :placeholder="isNew ? '1234' : 'Leave empty to keep the current PIN'">
            </div>
            
            <div class="form-group full-span">
              <label>SIP Password</label>
              <div class="input-group">
                <input type="text" v-model="extension.sipPassword" readonly class="input-field code">
                <button class="btn-secondary small" @click="regenerateSipPassword">Regenerate</button>
              </div>
              <span class="help-text">Used for IP phone and softphone registration.</span>
            </div>
          </div>
        </div>

        <div class="card">
          <h3>Caller ID</h3>
          <p class="help-text">What people outside see when this extension calls them.</p>
          <div class="form-grid">
            <div class="form-group">
              <label for="cid-name">Outbound name</label>
              <input id="cid-name" type="text" v-model="extension.outboundName" class="input-field" :placeholder="fromProfile.name ? `From its profile: ${fromProfile.name}` : 'Company or person'" maxlength="40">
            </div>
            <div class="form-group">
              <label for="cid-number">Outbound number</label>
              <input id="cid-number" type="text" list="cid-numbers" v-model="extension.outboundNumber" class="input-field code" inputmode="tel"
                :placeholder="fromProfile.number ? `From its profile: ${fromProfile.number}` : fallbackCallerId ? `Tenant fallback: ${fallbackCallerId}` : 'e.g. +14155550100'">
            </div>
            <div v-if="locations.length" class="form-group full-span">
              <label for="ext-location">Location</label>
              <select id="ext-location" v-model="extension.locationId" class="input-field">
                <option :value="0">{{ fromProfile.location ? `From its profile: ${fromProfile.location}` : `Default${defaultLocation ? ` (${defaultLocation})` : ''}` }}</option>
                <option v-for="l in locations" :key="l.id" :value="l.id">{{ l.name }}</option>
              </select>
              <span class="help-text">Where this phone is. People alerted to an emergency call are told this address.</span>
            </div>
            <div class="form-group full-span">
              <label for="cid-emergency">Emergency callback number</label>
              <input id="cid-emergency" type="text" list="cid-numbers" v-model="extension.emergencyNumber" class="input-field code" inputmode="tel"
                :placeholder="fromProfile.emergency ? `From its profile: ${fromProfile.emergency}` : `Leave empty to use the location's E911 number, then the outbound number`">
              <span class="help-text">Sent on emergency calls so responders can call back.</span>
            </div>
            <p v-if="!extension.outboundNumber.trim() && !fromProfile.number && !fallbackCallerId" class="help-text cid-warning full-span">
              No outbound number here and no tenant fallback caller ID: outside calls show the extension number, and carriers may reject them.
            </p>
          </div>
          <datalist id="cid-numbers">
            <option v-for="n in cidNumbers" :key="n.id" :value="n.destination_number">{{ n.description || '' }}</option>
          </datalist>
        </div>

        <div class="card">
          <h3>Calling out</h3>
          <div class="form-grid">
            <div class="form-group">
              <label for="ext-cos">Class of service</label>
              <select id="ext-cos" v-model="extension.classOfServiceId" class="input-field" aria-describedby="ext-cos-hint">
                <option :value="null">{{ withoutClass }}</option>
                <option v-for="c in classesOfService" :key="c.id" :value="c.id">{{ classChoice(c) }}</option>
              </select>
              <span id="ext-cos-hint" class="help-text">
                The outside calls this extension may make. One chosen here comes before its profile's. Emergency numbers always work.
                <router-link to="/admin/classes-of-service">Manage classes of service</router-link>
              </span>
            </div>
            <div class="form-group">
              <label for="ext-tags">Tags</label>
              <input id="ext-tags" type="text" v-model="extension.tagsText" class="input-field" placeholder="room, floor-2"
                spellcheck="false" aria-describedby="ext-tags-hint">
              <span id="ext-tags-hint" class="help-text">Labels you choose, separated by commas. Routing rules can be for extensions with a tag, API keys can be limited to extensions with a tag, and the extension list filters by them.<template v-if="currentProfile?.tags.length"> For routing rules, its profile adds: {{ currentProfile.tags.join(', ') }}.</template></span>
            </div>
          </div>
        </div>

        <div class="card">
          <h3>Billing</h3>
          <div class="form-grid">
            <div class="form-group">
              <label for="ext-account">Account code</label>
              <input id="ext-account" type="text" v-model.trim="extension.accountCode" class="input-field code" maxlength="40"
                :placeholder="fromProfile.account ? `From its profile: ${fromProfile.account}` : ''" spellcheck="false" aria-describedby="ext-account-hint">
              <span id="ext-account-hint" class="help-text">Put on this extension's call records and in call record events, so a billing system can charge the right account (a room or department, say).</span>
            </div>
          </div>
        </div>
      </div>

      <div class="form-sidebar">
        <div class="card profile-card">
          <h3>Extension Profile</h3>
          <select v-model="extension.profileId" class="input-field">
            <option :value="null">No Profile (Manual)</option>
            <option v-for="p in profiles" :key="p.id" :value="p.id">{{ p.name }}</option>
          </select>
          
          <div class="profile-preview" v-if="currentProfile">
            <div class="profile-icon" :style="{ background: currentProfile.color }">
              {{ currentProfile.name.charAt(0) }}
            </div>
            <dl class="profile-sums">
              <div v-for="[label, text] in profileSummary(currentProfile)" :key="label"><dt>{{ label }}</dt><dd>{{ text }}</dd></div>
            </dl>
          </div>
          <router-link v-if="currentProfile" class="profile-link" :to="`/admin/extension-profiles/${currentProfile.id}`">Open this profile</router-link>

          <div class="manual-perms" v-if="!currentProfile">
            <p class="help-text">Configure permissions manually:</p>
            <label class="perm-toggle">
              <input type="checkbox" v-model="extension.permissions.portal">
              <span>Portal Access</span>
            </label>
            <label class="perm-toggle">
              <input type="checkbox" v-model="extension.permissions.monitor">
              <span>Monitor Calls</span>
            </label>
            <p class="help-text">Monitor calls lets this extension listen to, whisper on and barge into other extensions' calls (*33, *34, *35); each use shows in call history.</p>
          </div>
        </div>

        <div class="card status-card" v-if="!isNew">
          <h3>Status</h3>
          <div class="status-row">
            <span>Presence</span>
            <StatusBadge v-if="presence" :status="presence.label" :type="presence.type" />
            <span v-else class="value muted">{{ statusLive ? 'Nothing signed in' : 'Not known right now' }}</span>
          </div>
          <div class="status-row" v-for="(d, i) in reach" :key="i">
            <span>{{ d.name }}</span>
            <span class="value" :class="{ muted: !d.online }">{{ d.online ? 'Signed in' : 'Not signed in' }}</span>
          </div>
          <div class="status-row">
            <span>Last call</span>
            <span class="value">{{ formatLastCall(liveStatus?.last_call_at) }}</span>
          </div>
        </div>
      </div>

      <div class="form-actions">
        <button class="btn-secondary" @click="$router.push('/admin/extensions')">Cancel</button>
        <button class="btn-primary" @click="saveExtension">{{ isNew ? 'Create Extension' : 'Save Changes' }}</button>
      </div>
    </div>

    <!-- CALL HANDLING TAB -->
    <div v-else-if="activeTab === 'call-handling'" class="form-single">
      <div class="card">
        <h3>What happens to a call</h3>
        <p class="help-text ch-intro">Read each part from the top: the first row that's for the call takes it. If it runs out of steps, the part for how the call went is next.</p>
        <CallHandling
          v-if="extension.id"
          ref="handling"
          :api="extensionsAPI"
          :owner-id="extension.id"
          @changed="extSettings.refresh()"
        />
      </div>

      <div class="card" v-if="extension.id">
        <TryCall :api="extensionsAPI" :owner-id="extension.id" :list="handling?.list" :row-title="(row) => handling?.rowTitle(row) || ''" />
      </div>

      <div class="card" v-if="musicSettings.length">
        <h3>Hold music</h3>
        <p class="help-text" style="margin-bottom: 16px;">What people hear when this extension puts them on hold. Upload music on the Music on Hold page. Changes save straight away.</p>
        <InheritedSettings
          hide-groups
          scope="extension"
          :settings="musicSettings"
          :busy="extSettings.busy.value"
          @set="extSettings.set"
        />
      </div>

      <div class="card" v-if="languageSettings.length">
        <h3>Language</h3>
        <p class="help-text" style="margin-bottom: 16px;">The voice this extension hears for voicemail, phone codes and other built-in prompts. Callers who reach its voicemail hear it too. Changes save straight away.</p>
        <InheritedSettings
          hide-groups
          scope="extension"
          :settings="languageSettings"
          :busy="extSettings.busy.value"
          @set="extSettings.set"
        />
      </div>

      <div class="card" v-if="recordSettings.length">
        <h3>Call recording</h3>
        <p class="help-text" style="margin-bottom: 16px;">Which of this extension's calls are recorded. Changes save straight away.</p>
        <InheritedSettings
          hide-groups
          scope="extension"
          :settings="recordSettings"
          :busy="extSettings.busy.value"
          @set="extSettings.set"
        />
      </div>

      <div class="card" v-if="transcriptSettings.length">
        <h3>Recording transcripts</h3>
        <p class="help-text" style="margin-bottom: 16px;">Whether this extension's recorded calls are transcribed when the tenant transcribes every recording. Leave empty to follow the tenant.</p>
        <InheritedSettings
          hide-groups
          scope="extension"
          :settings="transcriptSettings"
          :busy="extSettings.busy.value"
          @set="extSettings.set"
        />
      </div>

      <div class="card">
        <h3>Ring tone</h3>
        <div class="form-group">
          <label for="ext-tone">Ring tone name</label>
          <input id="ext-tone" v-model="ringTone" class="input-field" maxlength="40" spellcheck="false" :placeholder="fromProfile.ringTone ? `From its profile: ${fromProfile.ringTone}` : 'e.g. front-desk'">
          <span v-if="ringToneError(ringTone.trim())" class="help-text text-bad" role="alert">{{ ringToneError(ringTone.trim()) }}</span>
          <span class="help-text">Its phones that have a ring set up for this name play it for calls to this extension. A ring tone from the number or ring group comes first.</span>
        </div>
        <button class="btn-primary" :disabled="!!ringToneError(ringTone.trim())" @click="saveRingTone">Save ring tone</button>
      </div>

      <div class="card">
        <h3>Call Pickup</h3>
        <p class="help-text" style="margin-bottom: 16px;">
          Colleagues in the same group can answer this extension's ringing calls by dialling <strong>*8</strong>.
          Anyone can answer a call ringing here by dialling <strong>**{{ extension.ext }}</strong>.
        </p>
        <div class="form-group">
          <label for="pickup-in">Pickup groups this extension is in</label>
          <input id="pickup-in" v-model="pickup.callGroup" class="input-field" :placeholder="fromProfile.callGroup ? `From its profile: ${fromProfile.callGroup}` : 'e.g. sales, support'">
          <span class="help-text">Separate groups with commas. Leave empty to keep its calls out of group pickup.</span>
        </div>
        <div class="form-group">
          <label for="pickup-from">Groups it picks up from</label>
          <input id="pickup-from" v-model="pickup.pickupGroup" class="input-field" :placeholder="fromProfile.pickupGroup ? `From its profile: ${fromProfile.pickupGroup}` : pickup.callGroup || fromProfile.callGroup ? 'Same as its own groups' : 'e.g. sales'">
          <span class="help-text">Only needed when it should answer for groups it isn't in, such as a receptionist.</span>
        </div>
        <button class="btn-primary" @click="savePickup">Save pickup groups</button>
      </div>

      <div class="card">
        <h3>Fax machine</h3>
        <label class="fax-line-toggle">
          <input type="checkbox" :checked="faxLine" :disabled="savingFaxLine" @change="saveFaxLine($event.target.checked)">
          <span>
            <strong>This extension is a fax machine</strong>
            <span class="help-text">For a fax machine on an ATA port. Its calls to outside numbers are passed through to the carrier with T.38, so faxes go through reliably. To have faxes to a number ring it, set a fax box to pass calls through to this extension.</span>
          </span>
        </label>
      </div>

    </div>

    <!-- VOICEMAIL TAB -->
    <div v-else-if="activeTab === 'voicemail'" class="form-single">
      <div class="card">
        <div class="card-header-row">
          <h3>Voicemail Settings</h3>
          <label v-if="fromProfile.voicemail === undefined" class="switch">
            <input type="checkbox" v-model="vm.enabled" aria-label="Voicemail">
            <span class="slider round"></span>
          </label>
        </div>
        <p v-if="fromProfile.voicemail !== undefined" class="help-text" style="margin-bottom: 16px;">Turned {{ fromProfile.voicemail ? 'on' : 'off' }} by the extension profile <router-link :to="`/admin/extension-profiles/${currentProfile.id}`">{{ currentProfile.name }}</router-link>.</p>
        
        <div class="form-grid" v-if="hasVoicemail">
          <div class="form-group">
            <label>Voicemail PIN</label>
            <input type="text" v-model="vm.pin" class="input-field code" maxlength="12" inputmode="numeric" placeholder="Leave empty to keep the current PIN">
          </div>
          
          <div class="form-group">
            <label>Email Notification</label>
            <input type="email" v-model="vm.email" class="input-field" placeholder="user@company.com">
          </div>
          
          <div class="form-group full-span">
            <label>Greetings</label>
            <div class="greeting-box">
              <div class="greeting-row">
                <span>Unavailable Message</span>
                <div class="greeting-actions">
                  <button class="btn-small" @click="playGreeting('unavailable')" :disabled="greetingState.unavailable.loading">
                    {{ greetingState.unavailable.loading ? '...' : 'Play' }}
                  </button>
                  <button class="btn-small" @click="uploadGreeting('unavailable')">Upload</button>
                  <button class="btn-small text-bad" @click="resetGreeting('unavailable')">Reset</button>
                </div>
              </div>
              <div class="greeting-row">
                <span>Busy Message</span>
                <div class="greeting-actions">
                  <button class="btn-small" @click="playGreeting('busy')" :disabled="greetingState.busy.loading">
                    {{ greetingState.busy.loading ? '...' : 'Play' }}
                  </button>
                  <button class="btn-small" @click="uploadGreeting('busy')">Upload</button>
                  <button class="btn-small text-bad" @click="resetGreeting('busy')">Reset</button>
                </div>
              </div>
            </div>
          </div>
        </div>
        
        <div v-if="hasVoicemail && mailboxSettings.length" class="mailbox-settings">
          <h4>Mailbox settings</h4>
          <p class="help-text">Each one follows its profile or the tenant unless set here. Changes save straight away.</p>
          <InheritedSettings
            hide-groups
            scope="extension"
            :settings="mailboxSettings"
            :busy="extSettings.busy.value"
            @set="extSettings.set"
          />
        </div>

        <div class="disabled-notice" v-else-if="!hasVoicemail">
          <p>Voicemail is disabled for this extension.</p>
        </div>
      </div>
      
      <div class="form-actions">
        <button class="btn-primary" @click="saveVoicemail">Save Voicemail Settings</button>
      </div>
    </div>

    <div v-else-if="activeTab === 'devices'" class="form-single">
      <ExtensionEndpoints :extension-id="extension.id" />
    </div>

    <!-- DIDS TAB -->
    <div v-else-if="activeTab === 'dids'" class="form-single">
      <div class="did-section">
        <h3>Numbers that ring this extension</h3>
        <p class="help-text">Calls to these numbers come straight to {{ extension.ext }}.</p>

        <div v-for="did in assignedDIDs" :key="did.id" class="assigned-did-card">
          <div class="did-info">
            <span class="did-number">{{ did.destination_number }}</span>
            <span class="did-name">{{ did.description || 'Phone number' }}</span>
          </div>
          <router-link class="btn-secondary btn-sm" :to="`/admin/numbers/${did.id}`">Route elsewhere</router-link>
        </div>

        <div v-if="!assignedDIDs.length" class="no-did">
          <p>No phone number rings this extension directly.</p>
        </div>

        <div class="form-group" style="margin-top: 1rem;">
          <label for="did-assign">Send a number here</label>
          <select id="did-assign" v-model="selectedDIDId" class="input-field">
            <option value="">Select a number...</option>
            <option v-for="did in availableDIDs" :key="did.id" :value="did.id">
              {{ did.destination_number }}{{ did.description ? ` (${did.description})` : '' }} — now: {{ routeLabel(did) }}
            </option>
          </select>
          <span class="help-text cid-warning" v-if="selectedDID && selectedDID.destination_type">
            Calls to {{ selectedDID.destination_number }} stop going to {{ routeLabel(selectedDID) }}.
          </span>
          <button
            class="btn-primary"
            :disabled="!selectedDIDId"
            @click="assignDID"
            style="margin-top: 0.5rem;"
          >
            Send to {{ extension.ext }}
          </button>
        </div>
      </div>
    </div>

    <!-- DELETE MODAL -->
    <div class="modal-overlay" v-if="showDeleteModal">
      <div class="modal">
        <h3>Delete Extension?</h3>
        <p>Are you sure you want to delete <strong>{{ extension.firstName }} {{ extension.lastName }}</strong> (Ext {{ extension.ext }})? Their mailbox and voicemails are deleted too. This cannot be undone.</p>
        <div class="modal-actions">
          <button class="btn-secondary" @click="showDeleteModal = false">Cancel</button>
          <button class="btn-danger" @click="confirmDelete">Delete Forever</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { moduleOptionVisible } from '@/services/modules'
import { loadDestinations, describeDestination } from '@/services/destinations'
import { ref, computed, onMounted, inject, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import StatusBadge from '../../components/common/StatusBadge.vue'
import { loadExtensionStatus, presenceOf } from '@/composables/extensionStatus'
import InheritedSettings from '@/components/settings/InheritedSettings.vue'
import { useInheritedSettings } from '@/composables/useInheritedSettings'
import ExtensionEndpoints from '../../components/features/ExtensionEndpoints.vue'
import { classChoice, describeCalls, tagList } from './classText'
import { profileSummary } from './extensionProfileText'
import { ringToneError } from '@/utils/ringTone'
import CallHandling from '@/components/calls/CallHandling.vue'
import TryCall from '@/components/calls/TryCall.vue'
import { extensionsAPI, extensionProfilesAPI, classesOfServiceAPI, usersAPI, numbersAPI, locationAPI, voicemailAPI, tenantSettingsAPI } from '@/services/api'

const route = useRoute()
const router = useRouter()
const toast = inject('toast')

// The extension's own values of inherited settings: ring time lives on the
// extension, the voicemail ones on its mailbox. null returns to inheriting.
const EXTENSION_FIELDS = {
  'call_handling.hold_music': 'hold_music',
  'call_handling.language': 'language',
  'recording.automatic': 'auto_record',
  'transcription.recording_auto': 'transcribe_recordings',
  'transcription.live_auto': 'transcribe_live',
}
const MAILBOX_FIELDS = {
  'voicemail.max_messages': 'max_messages',
  'voicemail.max_message_secs': 'max_message_secs',
  'voicemail.skip_instructions': 'skip_instructions',
  'voicemail.email_notify': 'email_notify',
  'voicemail.email_attach_audio': 'attach_file',
  'voicemail.email_delete_after': 'delete_after_email',
  'transcription.voicemail_mode': 'transcribe_mode',
  'voicemail.pin_from_own_endpoint': 'pin_from_own_endpoint',
}
const extSettings = useInheritedSettings(
  () => tenantSettingsAPI.extensionSettings(extension.value.ext),
  async (module, key, value) => {
    const field = `${module}.${key}`
    if (EXTENSION_FIELDS[field]) await extensionsAPI.update(extension.value.id, { [EXTENSION_FIELDS[field]]: value })
    else if (MAILBOX_FIELDS[field]) await voicemailAPI.updateBox(extension.value.ext, { [MAILBOX_FIELDS[field]]: value })
    return tenantSettingsAPI.extensionSettings(extension.value.ext)
  },
  toast,
)
const handling = ref(null)
const musicSettings = computed(() => extSettings.settings.value.filter(s => s.key === 'hold_music'))
const languageSettings = computed(() => extSettings.settings.value.filter(s => s.module === 'call_handling' && s.key === 'language'))
const recordSettings = computed(() => extSettings.settings.value.filter(s => s.module === 'recording'))
const transcriptSettings = computed(() => extSettings.settings.value.filter(s => s.module === 'transcription' && (s.key === 'recording_auto' || s.key === 'live_auto')))
const mailboxSettings = computed(() => extSettings.settings.value.filter(s => MAILBOX_FIELDS[`${s.module}.${s.key}`]))
const isLoading = ref(false)
const faxLine = ref(false)
const savingFaxLine = ref(false)
async function saveFaxLine(on) {
  savingFaxLine.value = true
  try {
    await extensionsAPI.update(extension.value.id, { fax_line: on })
    faxLine.value = on
    toast?.success?.(on ? 'Marked as a fax machine' : 'No longer a fax machine')
  } catch (err) {
    toast?.error?.(err.response?.data?.error || 'Could not save')
  } finally {
    savingFaxLine.value = false
  }
}
// /admin/extensions/new has its own route (no :id param), so check the route name too
const isNew = computed(() => route.name === 'ExtensionDetailNew' || route.params.id === 'new')
const activeTab = ref('general')
const showDeleteModal = ref(false)

// Profiles from API
const profiles = ref([])

// Extension form data
const extension = ref({
  ext: '',
  firstName: '',
  lastName: '',
  directoryVisible: true,
  directoryExtenVisible: true,
  email: '',
  webPassword: '',
  vmPin: '',
  sipPassword: '',
  profileId: null,
  permissions: { portal: true, monitor: false },
  tollAllow: 'local,domestic,emergency', // a new extension's, until a class of service decides
  outboundName: '',
  outboundNumber: '',
  emergencyNumber: '',
  locationId: 0,
  accountCode: '',
  tagsText: '',
  classOfServiceId: null,
  enabled: true,
})

const classesOfService = ref([])
// What it may call with no class of service of its own: its profile's, or
// its own older setting.
const withoutClass = computed(() => {
  const cls = classesOfService.value.find(c => c.id === currentProfile.value?.class_of_service_id)
  return cls ? `From its profile: ${classChoice(cls)}` : `None: ${describeCalls(extension.value.tollAllow).toLowerCase()}`
})
async function fetchClassesOfService() {
  try {
    const res = await classesOfServiceAPI.list()
    classesOfService.value = res.data || []
  } catch (error) {
    console.error('Failed to load classes of service', error)
  }
}

const currentProfile = computed(() => {
  return profiles.value.find(p => p.id === extension.value.profileId)
})

// What its profile gives it where its own is empty. With a location of its
// own it's somewhere else, so the profile's emergency number isn't for it.
const fromProfile = computed(() => {
  const p = currentProfile.value
  if (!p) return {}
  const elsewhere = !!extension.value.locationId
  return {
    name: p.outbound_caller_id_name, number: p.outbound_caller_id_number, account: p.account_code,
    location: locations.value.find((l) => l.id === p.location_id)?.name,
    emergency: elsewhere ? '' : p.emergency_caller_id_number,
    ringTone: p.ring_tone, callGroup: p.call_group, pickupGroup: p.pickup_group,
    voicemail: p.permissions.voicemail ?? undefined,
  }
})

// What it may do besides calling out, when it has no profile.
const permissionsFrom = (ext) => ({ portal: !ext.portal_disabled, monitor: !!ext.monitor_calls })
function permissionPayload() {
  const p = extension.value.permissions
  return {
    ...(leftRecording.value ? { auto_record: leftRecording.value } : {}),
    portal_disabled: !p.portal,
    monitor_calls: !!p.monitor
  }
}
// Leaving a profile for manual permissions starts from what the profile
// allowed, so nothing changes until a box is changed.
// leftRecording: the recording choice of the profile being left, unless the
// plan or system decides anyway.
const leftRecording = ref(null)
// leftSettings: what the profile gave it for audio, voicemail and pickup
// where it has none of its own.
const leftSettings = ref(null)
function settingsLeft(prev) {
  const ext = {}
  const box = {}
  for (const [id, value] of Object.entries(prev.settings)) {
    const s = extSettings.settings.value.find((x) => `${x.module}.${x.key}` === id)
    if (!s || s.locked_by || (s.own !== null && s.own !== undefined)) continue
    if (EXTENSION_FIELDS[id]) ext[EXTENSION_FIELDS[id]] = value
    else if (MAILBOX_FIELDS[id]) box[MAILBOX_FIELDS[id]] = value
  }
  if (!ringTone.value) ext.ring_tone = prev.ring_tone
  if (!pickup.value.callGroup) ext.call_group = prev.call_group
  if (!pickup.value.pickupGroup) ext.pickup_group = prev.pickup_group
  if (typeof prev.permissions.voicemail === 'boolean') ext.voicemail_enabled = prev.permissions.voicemail
  return { ext, box }
}
let leftCalls = null // the class and tags taken over, until a profile is chosen again
let leftOwn = {} // and the caller ID, location and account code
function takeOver(prev) {
  const e = extension.value
  const own = { outboundName: prev.outbound_caller_id_name, outboundNumber: prev.outbound_caller_id_number, accountCode: prev.account_code }
  if (!e.locationId) Object.assign(own, { emergencyNumber: prev.emergency_caller_id_number, locationId: prev.location_id })
  leftOwn = Object.fromEntries(Object.entries(own).filter(([k, v]) => v && !e[k]))
  Object.assign(e, leftOwn)
}
watch(() => extension.value.profileId, (now, before) => {
  leftRecording.value = null
  if (now && leftCalls) {
    if (extension.value.classOfServiceId === leftCalls.classId) extension.value.classOfServiceId = leftCalls.hadClass
    if (extension.value.tagsText === leftCalls.tags) extension.value.tagsText = leftCalls.hadTags
  }
  leftCalls = null
  if (now) {
    for (const [k, v] of Object.entries(leftOwn)) if (extension.value[k] === v) extension.value[k] = k === 'locationId' ? 0 : ''
  }
  leftOwn = {}
  leftSettings.value = null
  if (now || !before) return
  const prev = profiles.value.find(p => p.id === before)
  if (prev) leftSettings.value = settingsLeft(prev)
  const locked = recordSettings.value[0]?.locked_by
  if (typeof prev?.permissions?.recording === 'boolean' && (!locked || locked === 'extension_profile')) {
    leftRecording.value = prev.permissions.recording ? 'all' : 'off'
  }
  if (prev?.permissions) {
    takeOver(prev)
    extension.value.permissions = {
      portal: !!prev.permissions.portal,
      monitor: !!prev.permissions.monitor
    }
    const e = extension.value
    leftCalls = { hadClass: e.classOfServiceId, hadTags: e.tagsText }
    e.classOfServiceId = e.classOfServiceId || prev.class_of_service_id || null
    if (prev.tags.length) e.tagsText = [...new Set([...tagList(e.tagsText), ...prev.tags])].join(', ')
    leftCalls = { ...leftCalls, classId: e.classOfServiceId, tags: e.tagsText }
  }
})

const hasVoicemail = computed(() => fromProfile.value.voicemail ?? vm.value.enabled)
const extensionId = computed(() => extension.value.id)

const vm = ref({
  enabled: true,
  pin: '1234',
  email: ''
})


// Greetings state
const greetingState = ref({
  unavailable: { hasRecording: false, loading: false },
  busy: { hasRecording: false, loading: false }
})
const deviceToUnassign = ref(null)

// DID (Phone Number) Assignment
// Phone numbers: one rings this extension when its destination is
// type "extension" with this extension's number as target.
const availableDIDs = ref([])
const assignedDIDs = ref([])
const selectedDIDId = ref('')
const selectedDID = computed(() => availableDIDs.value.find(d => d.id === selectedDIDId.value))
const routeLabel = (d) => describeDestination(d.destination_type, d.destination_target) || 'not routed'
const ringsHere = (d) => d.destination_type === 'extension' && String(d.destination_target) === String(extension.value.ext)

// Who may pick up its calls, and whose it may
const pickup = ref({ callGroup: '', pickupGroup: '' })
const ringTone = ref('')

// Fetch data on mount
onMounted(async () => {
  loadCallerIDChoices()
  fetchClassesOfService()
  await fetchProfiles()
  if (!isNew.value) {
    loadStatus(route.params.id)
    await fetchExtension()
    await loadDIDs()
  } else {
    // Generate random SIP password for new extension
    extension.value.sipPassword = generatePassword(16)
  }
})

async function fetchProfiles() {
  try {
    const response = await extensionProfilesAPI.list()
    profiles.value = (response.data || []).map(p => ({
      id: p.id,
      name: p.name,
      color: p.color || '#6366f1',
      permissions: p.permissions || {},
      call_handling: p.call_handling || {},
      rule_count: p.rule_count,
      class_of_service_id: p.class_of_service_id,
      class_of_service_name: p.class_of_service_name,
      tags: p.tags || [],
      outbound_caller_id_name: p.outbound_caller_id_name || '',
      outbound_caller_id_number: p.outbound_caller_id_number || '',
      emergency_caller_id_number: p.emergency_caller_id_number || '',
      location_id: p.location_id || 0,
      location_name: p.location_name,
      account_code: p.account_code || '',
      ring_tone: p.ring_tone || '',
      call_group: p.call_group || '',
      pickup_group: p.pickup_group || '',
      settings: p.settings || {}
    }))
  } catch (error) {
    console.error('Failed to load profiles', error)
  }
}

// Caller ID: the tenant's numbers to pick from, and its fallback.
const cidNumbers = ref([])
const fallbackCallerId = ref('')
const locations = ref([])
const defaultLocation = computed(() => locations.value.find((l) => l.is_default)?.name || '')
const loadCallerIDChoices = async () => {
  const [nums, settings, locs] = await Promise.allSettled([numbersAPI.list(), tenantSettingsAPI.get(), locationAPI.list()])
  if (locs.status === 'fulfilled') locations.value = Array.isArray(locs.value.data) ? locs.value.data : []
  if (nums.status === 'fulfilled') {
    const all = nums.value.data?.data || nums.value.data || []
    cidNumbers.value = all.filter(n => n.destination_number)
  }
  if (settings.status === 'fulfilled') {
    fallbackCallerId.value = settings.value.data?.settings?.fallback_caller_id || ''
  }
}

const loadDIDs = async () => {
  try {
    const [response] = await Promise.all([numbersAPI.list(), loadDestinations().catch(() => {})])
    const allDIDs = response.data?.data || response.data || []
    
    assignedDIDs.value = allDIDs.filter(ringsHere)
    availableDIDs.value = allDIDs.filter(d => !ringsHere(d))
  } catch (err) {
    console.error('Failed to load DIDs:', err)
  }
}

async function fetchExtension() {
  isLoading.value = true
  try {
    const response = await extensionsAPI.get(route.params.id)
    const ext = response.data
    twoStep.value = !!response._meta?.two_step_sign_in
    extension.value = {
      id: ext.id,
      ext: ext.extension,
      firstName: ext.directory_first_name || ext.effective_caller_id_name?.split(' ')[0] || '',
      lastName: ext.directory_last_name || ext.effective_caller_id_name?.split(' ').slice(1).join(' ') || '',
      directoryVisible: ext.directory_visible !== false,
      directoryExtenVisible: ext.directory_exten_visible !== false,
      email: ext.voicemail_mail_to || '',
      webPassword: '',
      vmPin: '',
      sipPassword: '', // Never sent from backend (security)
      profileId: ext.profile_id,
      permissions: permissionsFrom(ext),
      tollAllow: ext.toll_allow || '',
      outboundName: ext.outbound_caller_id_name || '',
      outboundNumber: ext.outbound_caller_id_number || '',
      emergencyNumber: ext.emergency_caller_id_number || '',
      locationId: ext.location_id || 0,
      accountCode: ext.account_code || '',
      tagsText: (ext.tags || []).join(', '),
      classOfServiceId: ext.class_of_service_id || null,

      enabled: ext.enabled !== false,
    }
    faxLine.value = !!ext.fax_line
    vm.value.email = ext.voicemail_mail_to || ''
    vm.value.pin = ''
    vm.value.enabled = ext.voicemail_enabled !== false
    extSettings.refresh()
    
    ringTone.value = ext.ring_tone || ''
    pickup.value = { callGroup: ext.call_group || '', pickupGroup: ext.pickup_group || '' }
  } catch (error) {
    toast?.error('Failed to load extension', error.message)
    router.push('/admin/extensions')
  } finally {
    isLoading.value = false
  }
}

// What the extension is doing now, and on which phones and apps
const liveStatus = ref(null)
const statusLive = ref(true)
const presence = computed(() => presenceOf(liveStatus.value))
const reach = computed(() => [...(liveStatus.value?.apps || []), ...(liveStatus.value?.phones || [])])
async function loadStatus(id) {
  try {
    const { byId, live } = await loadExtensionStatus({ lastCall: true })
    liveStatus.value = byId[id] || null
    statusLive.value = live
  } catch (e) {
    statusLive.value = false
    console.error('Failed to load status', e)
  }
}

function formatLastCall(dateStr) {
  if (!dateStr) return '—'
  const date = new Date(dateStr)
  const now = new Date()
  const diffMs = now - date
  const diffMins = Math.floor(diffMs / 60000)
  const diffHours = Math.floor(diffMs / 3600000)
  const diffDays = Math.floor(diffMs / 86400000)
  
  if (diffMins < 1) return 'Now'
  if (diffMins < 60) return `${diffMins}m ago`
  if (diffHours < 24) return `${diffHours}h ago`
  return `${diffDays}d ago`
}

function generatePassword(length = 16) {
  const chars = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789'
  return Array.from({ length }, () => chars.charAt(Math.floor(Math.random() * chars.length))).join('')
}

async function saveExtension() {
  isLoading.value = true
  try {
    // Construct clean payload with explicit fields
    const payload = {
      extension: extension.value.ext,
      effective_caller_id_name: `${extension.value.firstName} ${extension.value.lastName}`.trim(),
      directory_first_name: extension.value.firstName,
      directory_last_name: extension.value.lastName,
      directory_visible: extension.value.directoryVisible,
      directory_exten_visible: extension.value.directoryExtenVisible,
      voicemail_mail_to: extension.value.email,
      // Ensure profile_id is null if not set
      profile_id: extension.value.profileId || null,
      enabled: extension.value.enabled,
      voicemail_enabled: vm.value.enabled,
      voicemail_pin: extension.value.vmPin || undefined,
      outbound_caller_id_name: extension.value.outboundName.trim(),
      outbound_caller_id_number: extension.value.outboundNumber.replace(/[\s().-]/g, ''),
      emergency_caller_id_number: extension.value.emergencyNumber.replace(/[\s().-]/g, ''),
      location_id: extension.value.locationId,
      account_code: extension.value.accountCode,
      tags: tagList(extension.value.tagsText),
      class_of_service_id: extension.value.classOfServiceId || null,
      // A profile decides permissions; the extension's own apply without one.
      ...(extension.value.profileId ? {} : permissionPayload()),
      ...(leftSettings.value?.ext || {}),
      ...(isNew.value ? { toll_allow: extension.value.tollAllow } : {})
    }
    
    // Only include SIP password if it's set (for new extensions or regeneration)
    if (extension.value.sipPassword) {
      payload.password = extension.value.sipPassword
    }

    // Include web password if the user entered one
    if (extension.value.webPassword) {
      payload.web_password = extension.value.webPassword
    }
    
    if (isNew.value) {
      await extensionsAPI.create(payload)
      toast?.success('Extension created successfully')
    } else {
      await extensionsAPI.update(extension.value.id, payload)
      const box = leftSettings.value?.box || {}
      if (Object.keys(box).length && (payload.voicemail_enabled ?? vm.value.enabled)) await voicemailAPI.updateBox(extension.value.ext, box)
      toast?.success('Extension updated successfully')
    }
    router.push('/admin/extensions')
  } catch (error) {
    console.error(error)
    toast?.error(error.response?.data?.error || error.message, 'Failed to save extension')
  } finally {
    isLoading.value = false
  }
}

const saveVoicemail = async () => {
  try {
    // The PIN field starts empty: send it only when one was typed, so
    // saving doesn't remove the mailbox's PIN.
    const payload = {
      voicemail_enabled: vm.value.enabled,
      voicemail_mail_to: vm.value.email,
    }
    if (vm.value.pin) payload.voicemail_pin = vm.value.pin
    await extensionsAPI.update(extension.value.id, payload)
    vm.value.pin = ''
    toast?.success('Voicemail settings saved')
    extSettings.refresh()
  } catch (error) {
    toast?.error(error.response?.data?.error || error.message || 'Failed to save voicemail settings')
  }
}

const saveRingTone = async () => {
  try {
    ringTone.value = ringTone.value.trim()
    await extensionsAPI.update(extension.value.id, { ring_tone: ringTone.value })
    toast?.success('Ring tone saved')
  } catch (error) {
    toast?.error(error.data?.error || error.message || "Couldn't save the ring tone")
  }
}

const savePickup = async () => {
  try {
    const res = await extensionsAPI.update(extension.value.id, { call_group: pickup.value.callGroup, pickup_group: pickup.value.pickupGroup })
    const saved = res?.data || {}
    if (saved.call_group !== undefined) pickup.value.callGroup = saved.call_group
    if (saved.pickup_group !== undefined) pickup.value.pickupGroup = saved.pickup_group
    toast?.success('Pickup groups saved')
  } catch (error) {
    toast?.error(error.data?.error || error.message || "Couldn't save the pickup groups")
  }
}

const assignDID = async () => {
  const did = selectedDID.value
  if (!did) return
  try {
    await numbersAPI.update(did.id, { destination_type: 'extension', destination_target: String(extension.value.ext) })
    toast?.success(`${did.destination_number} now rings ${extension.value.ext}`)
    selectedDIDId.value = ''
    await loadDIDs()
  } catch (err) {
    toast?.error(err.message || 'Failed to send the number here')
  }
}

// Two-step sign-in: an admin can only remove it (for a lost phone and lost
// recovery codes); the person sets it up again in their portal settings.
const twoStep = ref(false)
const resettingTwoStep = ref(false)
async function resetTwoStep() {
  if (!confirm(`Turn off two-step sign-in for extension ${extension.value.ext}? They'll be signed out, then sign in with the password alone until they set it up again.`)) return
  resettingTwoStep.value = true
  try {
    await extensionsAPI.resetTwoStep(extension.value.id)
    twoStep.value = false
    toast?.success('Two-step sign-in is off for this extension')
  } catch (err) {
    toast?.error(err.message || "Couldn't reset two-step sign-in")
  } finally {
    resettingTwoStep.value = false
  }
}

const resetWebPassword = () => {
  extension.value.webPassword = generatePassword(12)
  toast?.success('Web password generated — remember to save changes')
}
const regenerateSipPassword = () => {
  extension.value.sipPassword = generatePassword(16)
  toast?.success('SIP password regenerated - remember to save changes')
}

const confirmDelete = async () => {
  try {
    await extensionsAPI.delete(extension.value.id)
    toast?.success('Extension deleted')
    showDeleteModal.value = false
    router.push('/admin/extensions')
  } catch (error) {
    toast?.error(error.message, 'Failed to delete extension')
  }
}

// Greeting handlers
const playGreeting = async (type) => {
  if (!extension.value.ext) return
  greetingState.value[type].loading = true
  try {
    const streamUrl = `/api/voicemail/boxes/${extension.value.ext}/greetings/${type}/stream`
    window.open(streamUrl, '_blank')
  } catch (err) {
    toast?.error('Failed to play greeting')
  } finally {
    greetingState.value[type].loading = false
  }
}

const uploadGreeting = async (type) => {
  if (!extension.value.ext) return
  const input = document.createElement('input')
  input.type = 'file'
  input.accept = 'audio/*'
  input.onchange = async (e) => {
    const file = e.target.files?.[0]
    if (!file) return
    try {
      const formData = new FormData()
      formData.append('audio', file)
      formData.append('type', type)
      await voicemailAPI.uploadGreeting(extension.value.ext, formData)
      toast?.success('Greeting uploaded successfully')
      greetingState.value[type].hasRecording = true
    } catch (err) {
      toast?.error('Failed to upload greeting')
    }
  }
  input.click()
}

const resetGreeting = async (type) => {
  if (!extension.value.ext) return
  try {
    await voicemailAPI.resetGreeting(extension.value.ext, type)
    toast?.success('Greeting reset to default')
    greetingState.value[type].hasRecording = false
  } catch (err) {
    toast?.error('Failed to reset greeting')
  }
}

</script>

<style scoped>
.header-left {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.back-link {
  background: none;
  border: none;
  color: var(--text-muted);
  cursor: pointer;
  padding: 0;
  font-size: var(--text-xs);
  text-align: left;
}
.back-link:hover { text-decoration: underline; color: var(--primary-color); }

.ext-badge {
  display: inline-block;
  background: var(--bg-app);
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 600;
  color: var(--text-muted);
  font-family: monospace;
}

.tabs {
  display: flex;
  gap: 2px;
  margin-top: var(--spacing-lg);
  border-bottom: 1px solid var(--border-color);
}

.tab {
  padding: 8px 16px;
  background: transparent;
  border: 1px solid transparent;
  border-bottom: none;
  cursor: pointer;
  font-size: var(--text-sm);
  font-weight: 500;
  color: var(--text-muted);
  border-radius: var(--radius-sm) var(--radius-sm) 0 0;
}

.tab.active {
  background: white;
  border-color: var(--border-color);
  color: var(--primary-color);
  margin-bottom: -1px;
}

.tab-content {
  background: white;
  border: 1px solid var(--border-color);
  border-top: none;
  padding: var(--spacing-xl);
  border-radius: 0 0 var(--radius-md) var(--radius-md);
}

/* Form Layouts */
.form-layout {
  display: grid;
  grid-template-columns: 1fr 300px;
  gap: var(--spacing-lg);
  grid-template-rows: auto 1fr auto;
}

.form-main {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-lg);
}

.form-sidebar {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-lg);
}

.form-single {
  max-width: 700px;
  display: flex;
  flex-direction: column;
  gap: var(--spacing-lg);
}

.form-actions {
  grid-column: 1 / -1;
  display: flex;
  justify-content: flex-end;
  gap: 12px;
  padding-top: var(--spacing-lg);
  border-top: 1px solid var(--border-color);
  margin-top: var(--spacing-lg);
}

.card {
  background: white;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  padding: var(--spacing-lg);
}

.card h3 {
  font-size: 14px;
  font-weight: 600;
  margin-bottom: var(--spacing-md);
  color: var(--text-primary);
}

.card-header-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: var(--spacing-md);
}

.form-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--spacing-md);
}

.form-group {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.form-group.full-span {
  grid-column: span 2;
}

.form-group > label:not(.switch) {
  font-size: 11px;
  font-weight: 700;
  text-transform: uppercase;
  color: var(--text-muted);
}

.input-field {
  padding: 10px 12px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
}
.input-field.code { font-family: monospace; background: var(--bg-app); }
.input-field.small { width: 100px; }
.input-field:focus { outline: none; border-color: var(--primary-color); }

.input-group {
  display: flex;
  gap: 8px;
}
.input-group .input-field { flex: 1; }
.two-step-row { align-items: center; min-height: 36px; justify-content: space-between; }

.help-text {
  font-size: 11px;
  color: var(--text-muted);
}

/* Profile Card */
.profile-card select {
  margin-bottom: var(--spacing-md);
}

.profile-preview {
  display: flex;
  gap: 12px;
  padding: 12px;
  background: var(--bg-app);
  border-radius: var(--radius-sm);
}

.profile-icon {
  flex: 0 0 auto;
  width: 36px;
  height: 36px;
  border-radius: 6px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: white;
  font-weight: 700;
  font-size: 16px;
}

.profile-sums { flex: 1; min-width: 0; margin: 0; font-size: 13px; }
.profile-sums div + div { margin-top: 6px; }
.profile-sums dt { font-size: 12px; color: var(--text-muted); }
.profile-sums dd { margin: 0; }
.profile-link { display: inline-block; margin-top: 10px; font-size: 13px; }

.manual-perms {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.perm-toggle {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  cursor: pointer;
  text-transform: none;
  font-weight: 400;
  color: var(--text-main);
}


/* Status Card */
.status-card {
  background: var(--bg-app);
}

.status-row {
  display: flex;
  justify-content: space-between;
  padding: 8px 0;
  font-size: 13px;
  border-bottom: 1px solid var(--border-color);
}
.status-row:last-child { border-bottom: none; }
.status-row .value { font-weight: 500; }
.status-row .value.muted { font-weight: 400; color: var(--text-muted); }

/* Forwarding */
/* Greetings */
.greeting-box {
  border: 1px solid var(--border-color);
  border-radius: var(--radius-sm);
}
.greeting-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 12px;
  border-bottom: 1px solid var(--border-color);
  font-size: 13px;
}
.greeting-row:last-child { border-bottom: none; }
.greeting-actions { display: flex; gap: 6px; }

.disabled-notice {
  padding: 24px;
  text-align: center;
  color: var(--text-muted);
}

/* Panel Header */
/* Buttons */
.btn-primary {
  background-color: var(--primary-color);
  color: white;
  border: none;
  padding: 10px 24px;
  border-radius: var(--radius-sm);
  font-weight: 600;
  cursor: pointer;
}

.btn-secondary {
  background: white;
  border: 1px solid var(--border-color);
  padding: 8px 16px;
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  font-weight: 500;
  color: var(--text-main);
  cursor: pointer;
}
.btn-secondary.small { padding: 6px 12px; font-size: 12px; }

.btn-danger {
  background: #fef2f2;
  color: #dc2626;
  border: 1px solid #fecaca;
  padding: 8px 16px;
  border-radius: var(--radius-sm);
  font-size: var(--text-sm);
  cursor: pointer;
}

.btn-small {
  font-size: 11px;
  padding: 4px 8px;
  border: 1px solid var(--border-color);
  background: white;
  border-radius: 4px;
  cursor: pointer;
}

.text-bad { color: var(--status-bad); }
.icon-xs { width: 12px; height: 12px; }

/* Switch */
.switch { position: relative; display: inline-block; width: 40px; height: 22px; }
.switch input { opacity: 0; width: 0; height: 0; }
.slider {
  position: absolute; cursor: pointer; top: 0; left: 0; right: 0; bottom: 0;
  background-color: var(--border-color); transition: .3s;
}
.slider:before {
  position: absolute; content: ""; height: 16px; width: 16px; left: 3px; bottom: 3px;
  background-color: white; transition: .3s;
}
input:checked + .slider { background-color: var(--primary-color); }
input:checked + .slider:before { transform: translateX(18px); }
.slider.round { border-radius: 22px; }
.slider.round:before { border-radius: 50%; }

/* Modal */
.modal-overlay {
  position: fixed;
  inset: 0;
  background: rgba(0,0,0,0.5);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 100;
}
.modal {
  background: white;
  padding: 24px;
  border-radius: var(--radius-md);
  width: 400px;
  box-shadow: var(--shadow-lg);
}
.modal h3 { font-size: 16px; font-weight: 700; margin-bottom: 8px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 20px; }

/* Call Handling Tab */
/* DID Section */
.did-section {
  padding: 1rem;
}
.assigned-did-card {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 1rem;
  background: var(--bg-secondary);
  border-radius: var(--radius-md);
  margin-bottom: 1rem;
}
.did-number {
  font-weight: 600;
  font-size: 1.1rem;
}
.did-name {
  color: var(--text-muted);
  font-size: 0.9rem;
}
.no-did {
  padding: 1rem;
  text-align: center;
  color: var(--text-muted);
  background: var(--bg-app);
  border-radius: var(--radius-md);
}
.mailbox-settings { margin-top: 24px; }
.mailbox-settings h4 { font-size: 14px; font-weight: 600; margin: 0 0 4px; }
.mailbox-settings .help-text { margin-bottom: 12px; }
.did-info { display: flex; gap: 10px; align-items: baseline; }
.cid-warning { color: var(--warning, #b45309); margin: 0; }
/* Follow me */
.fax-line-toggle { display: flex; align-items: flex-start; gap: 10px; cursor: pointer; }
.fax-line-toggle input { margin-top: 3px; }
.fax-line-toggle strong { display: block; font-size: 14px; }
.fax-line-toggle .help-text { display: block; margin-top: 2px; }
.ch-intro { margin: 4px 0 14px; }
</style>
