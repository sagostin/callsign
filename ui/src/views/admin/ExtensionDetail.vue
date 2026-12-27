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
    <button class="tab" :class="{ active: activeTab === 'forwarding' }" @click="activeTab = 'forwarding'" v-if="!isNew">Forwarding</button>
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
              <input id="cid-name" type="text" v-model="extension.outboundName" class="input-field" maxlength="40" placeholder="Company or person">
            </div>
            <div class="form-group">
              <label for="cid-number">Outbound number</label>
              <input id="cid-number" type="text" list="cid-numbers" v-model="extension.outboundNumber" class="input-field code" inputmode="tel"
                :placeholder="fallbackCallerId ? `Tenant fallback: ${fallbackCallerId}` : 'e.g. +14155550100'">
            </div>
            <div v-if="locations.length" class="form-group full-span">
              <label for="ext-location">Location</label>
              <select id="ext-location" v-model="extension.locationId" class="input-field">
                <option :value="0">Default{{ defaultLocation ? ` (${defaultLocation})` : '' }}</option>
                <option v-for="l in locations" :key="l.id" :value="l.id">{{ l.name }}</option>
              </select>
              <span class="help-text">Where this phone is. People alerted to an emergency call are told this address.</span>
            </div>
            <div class="form-group full-span">
              <label for="cid-emergency">Emergency callback number</label>
              <input id="cid-emergency" type="text" list="cid-numbers" v-model="extension.emergencyNumber" class="input-field code" inputmode="tel"
                placeholder="Leave empty to use the location's E911 number, then the outbound number">
              <span class="help-text">Sent on emergency calls so responders can call back.</span>
            </div>
            <p v-if="!extension.outboundNumber.trim() && !fallbackCallerId" class="help-text cid-warning full-span">
              No outbound number here and no tenant fallback caller ID: outside calls show the extension number, and carriers may reject them.
            </p>
          </div>
          <datalist id="cid-numbers">
            <option v-for="n in cidNumbers" :key="n.id" :value="n.destination_number">{{ n.description || '' }}</option>
          </datalist>
        </div>

        <div class="card">
          <h3>Tags and class of service</h3>
          <div class="form-grid">
            <div class="form-group">
              <label for="ext-tags">Tags</label>
              <input id="ext-tags" type="text" v-model="extension.tagsText" class="input-field" placeholder="room, floor-2"
                spellcheck="false" aria-describedby="ext-tags-hint">
              <span id="ext-tags-hint" class="help-text">Labels you choose, separated by commas. API keys can be limited to extensions with a tag, and the extension list filters by them.</span>
            </div>
            <div class="form-group">
              <label for="ext-cos">Class of service</label>
              <select id="ext-cos" v-model="extension.classOfServiceId" class="input-field" aria-describedby="ext-cos-hint">
                <option :value="null">None: use the call permissions</option>
                <option v-for="c in classesOfService" :key="c.id" :value="c.id">{{ c.name }}</option>
              </select>
              <span id="ext-cos-hint" class="help-text">
                Decides the outside calls this extension may make, over its profile and its own call permissions.
                <router-link to="/admin/classes-of-service">Manage classes of service</router-link>
              </span>
            </div>
          </div>
        </div>

        <div class="card">
          <h3>Billing</h3>
          <div class="form-grid">
            <div class="form-group">
              <label for="ext-account">Account code</label>
              <input id="ext-account" type="text" v-model.trim="extension.accountCode" class="input-field code" maxlength="40"
                spellcheck="false" aria-describedby="ext-account-hint">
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
          
          <p v-if="currentClass" class="help-text cos-note">
            Outside calls follow the class of service <strong>{{ currentClass.name }}</strong>, not the settings below.
          </p>
          <div class="profile-preview" v-if="currentProfile">
            <div class="profile-icon" :style="{ background: currentProfile.color }">
              {{ currentProfile.name.charAt(0) }}
            </div>
            <div class="profile-perms">
              <div class="perm-item" :class="{ enabled: currentProfile.permissions.outbound }">
                <CheckIcon v-if="currentProfile.permissions.outbound" class="icon-xs" />
                <XIcon v-else class="icon-xs" />
                Outbound Calls
              </div>
              <div class="perm-item highlight" :class="{ enabled: currentProfile.permissions.international }">
                <CheckIcon v-if="currentProfile.permissions.international" class="icon-xs" />
                <XIcon v-else class="icon-xs" />
                International
              </div>
              <div v-if="typeof currentProfile.permissions.recording === 'boolean'" class="perm-item" :class="{ enabled: currentProfile.permissions.recording }">
                <CheckIcon v-if="currentProfile.permissions.recording" class="icon-xs" />
                <XIcon v-else class="icon-xs" />
                Records All Calls
              </div>
              <div class="perm-item" :class="{ enabled: currentProfile.permissions.portal }">
                <CheckIcon v-if="currentProfile.permissions.portal" class="icon-xs" />
                <XIcon v-else class="icon-xs" />
                Portal Access
              </div>
              <div class="perm-item" :class="{ enabled: currentProfile.permissions.forward_outside !== false }">
                <CheckIcon v-if="currentProfile.permissions.forward_outside !== false" class="icon-xs" />
                <XIcon v-else class="icon-xs" />
                Forward Outside
              </div>
              <div class="perm-item" :class="{ enabled: currentProfile.permissions.monitor }">
                <CheckIcon v-if="currentProfile.permissions.monitor" class="icon-xs" />
                <XIcon v-else class="icon-xs" />
                Monitor Calls
              </div>
            </div>
          </div>
          
          <div class="manual-perms" v-else>
            <p class="help-text">Configure permissions manually:</p>
            <label class="perm-toggle">
              <input type="checkbox" v-model="extension.permissions.outbound">
              <span>Outbound Calls</span>
            </label>
            <label class="perm-toggle highlight-intl">
              <input type="checkbox" v-model="extension.permissions.international" :disabled="!extension.permissions.outbound">
              <span>International Calls</span>
            </label>
            <label class="perm-toggle">
              <input type="checkbox" v-model="extension.permissions.portal">
              <span>Portal Access</span>
            </label>
            <label class="perm-toggle">
              <input type="checkbox" v-model="extension.permissions.monitor">
              <span>Monitor Calls</span>
            </label>
            <p class="help-text">Without outbound calls, only internal and emergency numbers can be dialled. International means 011, 00 and + numbers other than +1. Monitor calls lets this extension listen to, whisper on and barge into other extensions' calls (*33, *34, *35); each use shows in call history.</p>
          </div>
        </div>

        <div class="card status-card" v-if="!isNew">
          <h3>Status</h3>
          <div class="status-row">
            <span>Registration</span>
            <StatusBadge :status="extension.status" />
          </div>
          <div class="status-row">
            <span>Last Activity</span>
            <span class="value">{{ extension.lastCall }}</span>
          </div>
          <div class="status-row">
            <span>Device</span>
            <span class="value font-mono">{{ extension.device || 'None' }}</span>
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
        <h3>Fax machine</h3>
        <label class="fax-line-toggle">
          <input type="checkbox" :checked="faxLine" :disabled="savingFaxLine" @change="saveFaxLine($event.target.checked)">
          <span>
            <strong>This extension is a fax machine</strong>
            <span class="help-text">For a fax machine on an ATA port. Its calls to outside numbers are passed through to the carrier with T.38, so faxes go through reliably. To have faxes to a number ring it, set a fax box to pass calls through to this extension.</span>
          </span>
        </label>
      </div>

      <div class="card">
        <h3>Ring Strategy</h3>
        <p class="help-text" style="margin-bottom: 16px;">Choose how incoming calls ring your devices.</p>
        
        <div class="ring-strategies">
          <label class="strategy-option" :class="{ active: callHandling.strategy === 'simultaneous' }">
            <input type="radio" v-model="callHandling.strategy" value="simultaneous">
            <div class="strategy-icon">
              <PhoneCallIcon class="icon" />
            </div>
            <div class="strategy-info">
              <strong>Ring All Simultaneously</strong>
              <span>All enabled devices ring at the same time</span>
            </div>
          </label>
          
          <label class="strategy-option" :class="{ active: callHandling.strategy === 'sequential' }">
            <input type="radio" v-model="callHandling.strategy" value="sequential">
            <div class="strategy-icon">
              <ListOrderedIcon class="icon" />
            </div>
            <div class="strategy-info">
              <strong>Ring in Order</strong>
              <span>Ring devices one at a time in the order below</span>
            </div>
          </label>
        </div>
      </div>

      <div class="card">
        <h3>Device Ring Order</h3>
        <p class="help-text" style="margin-bottom: 16px;">Drag to reorder. Toggle to enable/disable ringing for each device.</p>
        
        <div class="device-ring-list">
          <div 
            class="ring-device-item" 
            v-for="(device, index) in callHandling.devices" 
            :key="device.id"
            draggable="true"
            @dragstart="dragStart(index)"
            @dragover.prevent
            @drop="drop(index)"
            :class="{ disabled: !device.enabled, dragging: dragIndex === index }"
          >
            <div class="drag-handle">
              <GripVerticalIcon class="icon-sm" />
            </div>
            <div class="device-order">{{ index + 1 }}</div>
            <div class="device-icon-box" :class="device.type">
              <MonitorIcon v-if="device.type === 'softphone'" class="icon-sm" />
              <PhoneIcon v-else-if="device.type === 'desk'" class="icon-sm" />
              <SmartphoneIcon v-else-if="device.type === 'mobile'" class="icon-sm" />
              <HeadphonesIcon v-else class="icon-sm" />
            </div>
            <div class="device-info">
              <span class="device-name">{{ device.name }}</span>
              <span class="device-details">{{ device.details }}</span>
            </div>
            <div class="ring-duration" v-if="callHandling.strategy === 'sequential'">
              <select v-model="device.ringTime" class="input-field small">
                <option value="10">10 sec</option>
                <option value="15">15 sec</option>
                <option value="20">20 sec</option>
                <option value="30">30 sec</option>
              </select>
            </div>
            <label class="switch">
              <input type="checkbox" v-model="device.enabled">
              <span class="slider round"></span>
            </label>
          </div>
        </div>
      </div>

      <div class="card">
        <h3>Ringing</h3>
        <p class="help-text" style="margin-bottom: 16px;">Leave empty to use the tenant's default.</p>
        <InheritedSettings
          hide-groups
          scope="extension"
          :settings="ringSettings"
          :busy="extSettings.busy.value"
          @set="extSettings.set"
        />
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
        <h3>No Answer Action</h3>
        <p class="help-text" style="margin-bottom: 16px;">What happens when nobody answers, if no rule and no "forward on no answer" (Forwarding tab) takes the call first.</p>
        
        <div class="form-group">
          <select v-model="callHandling.noAnswerAction" class="input-field">
            <option v-if="moduleOptionVisible('voicemail', callHandling.noAnswerAction)" value="voicemail">{{ moduleOptionLabel('voicemail', 'Send to Voicemail') }}</option>
            <option value="forward">Forward to Number</option>
            <option value="hangup">Hang Up</option>
            <option v-if="moduleOptionVisible('queue', callHandling.noAnswerAction)" value="queue">{{ moduleOptionLabel('queue', 'Send to Queue') }}</option>
          </select>
        </div>
        
        <div class="form-group" v-if="callHandling.noAnswerAction === 'forward' || callHandling.noAnswerAction === 'queue'">
          <label>{{ callHandling.noAnswerAction === 'queue' ? 'Queue extension' : 'Forward To' }}</label>
          <input v-model="callHandling.forwardNumber" class="input-field" placeholder="(555) 555-1234">
        </div>
      </div>

      <div class="card">
        <h3>Call Pickup</h3>
        <p class="help-text" style="margin-bottom: 16px;">
          Colleagues in the same group can answer this extension's ringing calls by dialling <strong>*8</strong>.
          Anyone can answer a call ringing here by dialling <strong>**{{ extension.ext }}</strong>.
        </p>
        <div class="form-group">
          <label>Pickup groups this extension is in</label>
          <input v-model="callHandling.callGroup" class="input-field" placeholder="e.g. sales, support">
          <span class="help-text">Separate groups with commas. Leave empty to keep its calls out of group pickup.</span>
        </div>
        <div class="form-group">
          <label>Groups it picks up from</label>
          <input v-model="callHandling.pickupGroup" class="input-field" :placeholder="callHandling.callGroup ? 'Same as its own groups' : 'e.g. sales'">
          <span class="help-text">Only needed when it should answer for groups it isn't in, such as a receptionist.</span>
        </div>
      </div>

      <!-- Advanced Call Handling Rules -->
      <p class="help-text rules-order">
        How a call is handled, first match wins: this extension's rules below, then its own forwarding and follow me,
        <template v-if="currentProfile">then the rules of its profile <strong>{{ currentProfile.name }}</strong>,</template>
        then the no-answer action or voicemail.
      </p>
      <CallHandlingRules 
        v-if="extension.id"
        :extensionId="extension.id" 
        :api="extensionsAPI" 
      />
      
      <div class="form-actions">
        <button class="btn-primary" @click="saveCallHandling">Save Call Handling</button>
      </div>
    </div>


    <!-- VOICEMAIL TAB -->
    <div v-else-if="activeTab === 'voicemail'" class="form-single">
      <div class="card">
        <div class="card-header-row">
          <h3>Voicemail Settings</h3>
          <label class="switch">
            <input type="checkbox" v-model="vm.enabled">
            <span class="slider round"></span>
          </label>
        </div>
        
        <div class="form-grid" v-if="vm.enabled">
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
        
        <div v-if="vm.enabled && mailboxSettings.length" class="mailbox-settings">
          <h4>Mailbox settings</h4>
          <p class="help-text">Each one follows the tenant's default unless set here. Changes save straight away.</p>
          <InheritedSettings
            hide-groups
            scope="extension"
            :settings="mailboxSettings"
            :busy="extSettings.busy.value"
            @set="extSettings.set"
          />
        </div>

        <div class="disabled-notice" v-else-if="!vm.enabled">
          <p>Voicemail is disabled for this extension.</p>
        </div>
      </div>
      
      <div class="form-actions">
        <button class="btn-primary" @click="saveVoicemail">Save Voicemail Settings</button>
      </div>
    </div>

    <!-- FORWARDING TAB -->
    <div v-else-if="activeTab === 'forwarding'" class="form-single">
      <div class="card">
        <h3>Call Forwarding</h3>
        
        <div class="forward-option">
          <div class="forward-header">
            <label class="switch">
              <input type="checkbox" v-model="forwarding.always">
              <span class="slider round"></span>
            </label>
            <div class="forward-info">
              <strong>Always Forward</strong>
              <span class="help-text">Immediately forward all calls</span>
            </div>
          </div>
          <input v-if="forwarding.always" type="text" v-model="forwarding.alwaysNumber" 
            class="input-field" placeholder="Enter destination number">
        </div>

        <div class="forward-option">
          <div class="forward-header">
            <label class="switch">
              <input type="checkbox" v-model="forwarding.busy">
              <span class="slider round"></span>
            </label>
            <div class="forward-info">
              <strong>Forward on Busy</strong>
              <span class="help-text">When extension is on a call</span>
            </div>
          </div>
          <input v-if="forwarding.busy" type="text" v-model="forwarding.busyNumber" 
            class="input-field" placeholder="Enter destination number">
        </div>

        <div class="forward-option">
          <div class="forward-header">
            <label class="switch">
              <input type="checkbox" v-model="forwarding.noAnswer">
              <span class="slider round"></span>
            </label>
            <div class="forward-info">
              <strong>Forward on No Answer</strong>
              <span class="help-text">After ringing for specified time</span>
            </div>
          </div>
          <div v-if="forwarding.noAnswer" class="forward-fields">
            <input type="text" v-model="forwarding.noAnswerNumber" class="input-field" placeholder="Destination">
          </div>
        </div>

        <div class="forward-option">
          <div class="forward-header">
            <label class="switch">
              <input type="checkbox" v-model="forwarding.notRegistered">
              <span class="slider round"></span>
            </label>
            <div class="forward-info">
              <strong>Forward When No Phone Is Signed In</strong>
              <span class="help-text">When none of this extension's phones or apps is online</span>
            </div>
          </div>
          <input v-if="forwarding.notRegistered" type="text" v-model="forwarding.notRegisteredNumber"
            class="input-field" placeholder="Enter destination number">
        </div>
      </div>

      <div class="card">
        <div class="forward-header">
          <label class="switch">
            <input type="checkbox" v-model="followMe.enabled">
            <span class="slider round"></span>
          </label>
          <div class="forward-info">
            <strong>Follow Me</strong>
            <span class="help-text">
              Ring other numbers as well as this extension's phones, such as a mobile.
              Give numbers the same delay to ring them together, or rising delays to ring them one after another.
              Dial <strong>*21</strong> to turn it on or off.
            </span>
          </div>
        </div>
        <div class="fm-list">
          <div class="fm-row fm-head" v-if="followMe.list.length">
            <span>Number</span><span>Start after</span><span>Ring for</span><span title="Whoever answers presses 1 to take the call, so a mobile's voicemail can't answer it">Press 1</span><span></span>
          </div>
          <div class="fm-row fm-own">
            <span>This extension's phones</span><span>0 s</span><span>{{ extension.call_timeout ? extension.call_timeout + ' s' : 'its ring time' }}</span><span></span><span></span>
          </div>
          <div class="fm-row" v-for="(t, i) in followMe.list" :key="i">
            <input v-model="t.number" class="input-field" placeholder="Extension or +447700900123">
            <div class="fm-num"><input type="number" min="0" max="300" v-model.number="t.delay" class="input-field"><span>s</span></div>
            <div class="fm-num"><input type="number" min="5" max="300" v-model.number="t.timeout" class="input-field"><span>s</span></div>
            <input type="checkbox" v-model="t.confirm" :title="'Press 1 to take the call'">
            <button class="btn-icon" @click="followMe.list.splice(i, 1)" title="Remove"><XIcon class="icon-sm" /></button>
          </div>
          <button class="btn-secondary small" v-if="followMe.list.length < 10" @click="addFollowMe">+ Add number</button>
          <p class="help-text">Numbers outside the PBX ring only if this extension's permissions allow calling them.</p>
        </div>
      </div>

      <div class="form-actions">
        <button class="btn-primary" @click="saveForwarding">Save Forwarding &amp; Follow Me</button>
      </div>
    </div>

    <!-- DEVICES & APPS TAB -->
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
        <p>Are you sure you want to delete <strong>{{ extension.firstName }} {{ extension.lastName }}</strong> (Ext {{ extension.ext }})? This cannot be undone.</p>
        <div class="modal-actions">
          <button class="btn-secondary" @click="showDeleteModal = false">Cancel</button>
          <button class="btn-danger" @click="confirmDelete">Delete Forever</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { moduleOptionVisible, moduleOptionLabel, defaultDestType } from '@/services/modules'
import { loadDestinations, describeDestination } from '@/services/destinations'
import { ref, computed, onMounted, inject, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Check as CheckIcon, X as XIcon, Phone as PhoneIcon, PhoneCall as PhoneCallIcon, ListOrdered as ListOrderedIcon, GripVertical as GripVerticalIcon, Monitor as MonitorIcon, Smartphone as SmartphoneIcon, Headphones as HeadphonesIcon } from 'lucide-vue-next'
import StatusBadge from '../../components/common/StatusBadge.vue'
import InheritedSettings from '@/components/settings/InheritedSettings.vue'
import { useInheritedSettings } from '@/composables/useInheritedSettings'
import ExtensionEndpoints from '../../components/features/ExtensionEndpoints.vue'
import CallHandlingRules from '../../components/common/CallHandlingRules.vue'
import { extensionsAPI, extensionProfilesAPI, classesOfServiceAPI, usersAPI, numbersAPI, locationAPI, voicemailAPI, tenantSettingsAPI } from '@/services/api'

const route = useRoute()
const router = useRouter()
const toast = inject('toast')

// The extension's own values of inherited settings: ring time lives on the
// extension, the voicemail ones on its mailbox. null returns to inheriting.
const MAILBOX_FIELDS = {
  max_messages: 'max_messages',
  max_message_secs: 'max_message_secs',
  skip_instructions: 'skip_instructions',
  email_attach_audio: 'attach_file',
  pin_from_own_endpoint: 'pin_from_own_endpoint',
}
const extSettings = useInheritedSettings(
  () => tenantSettingsAPI.extensionSettings(extension.value.ext),
  async (module, key, value) => {
    if (module === 'call_handling' && key === 'ring_timeout') {
      await extensionsAPI.update(extension.value.id, { call_timeout: value })
    } else if (module === 'call_handling' && key === 'hold_music') {
      await extensionsAPI.update(extension.value.id, { hold_music: value })
    } else if (module === 'call_handling' && key === 'language') {
      await extensionsAPI.update(extension.value.id, { language: value })
    } else if (module === 'recording' && key === 'automatic') {
      await extensionsAPI.update(extension.value.id, { auto_record: value })
    } else if (module === 'transcription' && key === 'recording_auto') {
      await extensionsAPI.update(extension.value.id, { transcribe_recordings: value })
    } else if (module === 'transcription' && key === 'live_auto') {
      await extensionsAPI.update(extension.value.id, { transcribe_live: value })
    } else if (module === 'voicemail' && MAILBOX_FIELDS[key]) {
      await voicemailAPI.updateBox(extension.value.ext, { [MAILBOX_FIELDS[key]]: value })
    }
    return tenantSettingsAPI.extensionSettings(extension.value.ext)
  },
  toast,
)
const ringSettings = computed(() => extSettings.settings.value.filter(s => s.module === 'call_handling' && s.key === 'ring_timeout'))
const musicSettings = computed(() => extSettings.settings.value.filter(s => s.key === 'hold_music'))
const languageSettings = computed(() => extSettings.settings.value.filter(s => s.module === 'call_handling' && s.key === 'language'))
const recordSettings = computed(() => extSettings.settings.value.filter(s => s.module === 'recording'))
const transcriptSettings = computed(() => extSettings.settings.value.filter(s => s.module === 'transcription' && (s.key === 'recording_auto' || s.key === 'live_auto')))
const mailboxSettings = computed(() => extSettings.settings.value.filter(s => s.module === 'voicemail' && MAILBOX_FIELDS[s.key]))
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
  permissions: { outbound: true, international: false, portal: true, monitor: false },
  tollAllow: '',
  outboundName: '',
  outboundNumber: '',
  emergencyNumber: '',
  locationId: 0,
  accountCode: '',
  tagsText: '',
  classOfServiceId: null,
  status: 'Offline',
  enabled: true,
  device: null,
  lastCall: '—'
})

const classesOfService = ref([])
const currentClass = computed(() => classesOfService.value.find(c => c.id === extension.value.classOfServiceId))
async function fetchClassesOfService() {
  try {
    const res = await classesOfServiceAPI.list()
    classesOfService.value = res.data || []
  } catch (error) {
    console.error('Failed to load classes of service', error)
  }
}
const tagList = (text) => (text || '').split(',').map(t => t.trim().toLowerCase().replace(/\s+/g, '-')).filter(Boolean)

const currentProfile = computed(() => {
  return profiles.value.find(p => p.id === extension.value.profileId)
})

// Call permissions: toll_allow lists the call classes the extension may
// dial ("" = any, "none" = emergency only).
function permissionsFrom(ext) {
  const t = (ext.toll_allow || '').toLowerCase()
  return {
    outbound: t !== 'none',
    international: t === '' || /\b(international|all)\b/.test(t),
    portal: !ext.portal_disabled,
    monitor: !!ext.monitor_calls
  }
}
function tollAllowFrom(p, original) {
  if (!p.outbound) return 'none'
  if (p.international) return ''
  // Keep a hand-made list that already leaves international out.
  if (original && original !== 'none' && !/\b(international|all)\b/.test(original)) return original
  return 'local,domestic,emergency'
}
function permissionPayload() {
  const p = extension.value.permissions
  return {
    toll_allow: tollAllowFrom(p, extension.value.tollAllow),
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
watch(() => extension.value.profileId, (now, before) => {
  leftRecording.value = null
  if (now || !before) return
  const prev = profiles.value.find(p => p.id === before)
  const locked = recordSettings.value[0]?.locked_by
  if (typeof prev?.permissions?.recording === 'boolean' && (!locked || locked === 'extension_profile')) {
    leftRecording.value = prev.permissions.recording ? 'all' : 'off'
  }
  if (prev?.permissions) {
    extension.value.permissions = {
      outbound: !!prev.permissions.outbound,
      international: !!prev.permissions.international,
      portal: !!prev.permissions.portal,
      monitor: !!prev.permissions.monitor
    }
  }
})

const extensionId = computed(() => extension.value.id)

const vm = ref({
  enabled: true,
  pin: '1234',
  email: ''
})

const forwarding = ref({
  always: false,
  alwaysNumber: '',
  busy: false,
  busyNumber: '',
  noAnswer: true,
  noAnswerNumber: '',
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

// Call Handling
const dragIndex = ref(null)
const callHandling = ref({
  strategy: 'simultaneous',
  noAnswerAction: defaultDestType('voicemail', 'hangup'),
  forwardNumber: '',
  devices: [],
  callGroup: '',
  pickupGroup: ''
})

const dragStart = (index) => { dragIndex.value = index }
const drop = (index) => {
  const items = callHandling.value.devices
  const item = items.splice(dragIndex.value, 1)[0]
  items.splice(index, 0, item)
  dragIndex.value = null
}


// Fetch data on mount
onMounted(async () => {
  loadCallerIDChoices()
  fetchClassesOfService()
  await fetchProfiles()
  if (!isNew.value) {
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
      permissions: p.permissions || {}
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

      status: ext.registered ? 'Online' : 'Offline',
      enabled: ext.enabled !== false,
      device: ext.user_agent || null,
      lastCall: formatLastCall(ext.last_call_at)
    }
    faxLine.value = !!ext.fax_line
    vm.value.email = ext.voicemail_mail_to || ''
    vm.value.pin = ''
    vm.value.enabled = ext.voicemail_enabled !== false
    extSettings.refresh()
    
    // Load call handling settings
    callHandling.value.strategy = ext.ring_strategy || 'simultaneous'
    callHandling.value.noAnswerAction = ext.no_answer_action || 'voicemail'
    callHandling.value.forwardNumber = ext.no_answer_forward_to || ''
    callHandling.value.callGroup = ext.call_group || ''
    callHandling.value.pickupGroup = ext.pickup_group || ''
    
    // Load forwarding settings
    forwarding.value = {
      always: ext.forward_all_enabled || false,
      alwaysNumber: ext.forward_all_destination || '',
      busy: ext.forward_busy_enabled || false,
      busyNumber: ext.forward_busy_destination || '',
      noAnswer: ext.forward_no_answer_enabled || false,
      noAnswerNumber: ext.forward_no_answer_destination || '',
      notRegistered: ext.forward_user_not_registered_enabled || false,
      notRegisteredNumber: ext.forward_user_not_registered_destination || '',
    }
    followMe.value = followMeFrom(ext)
    
    // Parse device order if available
    if (ext.ring_device_order) {
      try {
        callHandling.value.devices = JSON.parse(ext.ring_device_order)
      } catch (e) {
        callHandling.value.devices = getDefaultDevices()
      }
    } else {
      callHandling.value.devices = getDefaultDevices()
    }
  } catch (error) {
    toast?.error('Failed to load extension', error.message)
    router.push('/admin/extensions')
  } finally {
    isLoading.value = false
  }
}

function getDefaultDevices() {
  return [
    { id: 'softphone', name: 'Softphone', type: 'softphone', details: 'Web/Desktop App', enabled: true, ringTime: 20 },
    { id: 'desk_phone', name: 'Desk Phone', type: 'desk', details: 'Assigned Device', enabled: true, ringTime: 20 },
    { id: 'mobile', name: 'Mobile App', type: 'mobile', details: 'iOS/Android App', enabled: true, ringTime: 20 }
  ]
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
      ...(extension.value.profileId ? {} : permissionPayload())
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

// Follow me: the extension's own phones ring first; each number joins after
// its delay. Outside numbers default to "press 1" (models/follow_me.go).
const followMe = ref({ enabled: false, list: [] })
const isOutside = (n) => /^\+?\d{7,}$/.test(String(n || '').trim())
function followMeFrom(ext) {
  let list = Array.isArray(ext.follow_me_destinations) ? ext.follow_me_destinations : []
  if (!list.length && ext.follow_me_destination) list = [{ number: ext.follow_me_destination, delay: 0, timeout: 30 }]
  return {
    enabled: !!ext.follow_me_enabled,
    list: list.map(t => ({ number: t.number, delay: t.delay || 0, timeout: t.timeout || 30, confirm: t.confirm ?? isOutside(t.number) }))
  }
}
function addFollowMe() {
  const last = followMe.value.list[followMe.value.list.length - 1]
  followMe.value.list.push({ number: '', delay: last ? last.delay : 0, timeout: 30, confirm: true })
}

const saveForwarding = async () => {
  try {
    const formData = {
      forward_all_enabled: forwarding.value.always,
      forward_all_destination: forwarding.value.alwaysNumber,
      forward_busy_enabled: forwarding.value.busy,
      forward_busy_destination: forwarding.value.busyNumber,
      forward_no_answer_enabled: forwarding.value.noAnswer,
      forward_no_answer_destination: forwarding.value.noAnswerNumber,
      forward_user_not_registered_enabled: forwarding.value.notRegistered,
      forward_user_not_registered_destination: forwarding.value.notRegisteredNumber,
      follow_me_enabled: followMe.value.enabled,
      follow_me_destinations: followMe.value.list
        .filter(t => String(t.number || '').trim())
        .map(t => ({ number: String(t.number).trim(), delay: t.delay || 0, timeout: t.timeout || 30, confirm: !!t.confirm })),
    }

    const res = await extensionsAPI.update(extension.value.id, formData)
    const saved = res?.data?.data || res?.data
    if (saved && saved.follow_me_destinations) followMe.value = followMeFrom(saved)
    toast?.success('Forwarding and follow me saved')
  } catch (err) {
    console.error('Failed to save forwarding:', err)
    toast?.error(err.response?.data?.error || 'Failed to save forwarding rules')
  }
}

const saveCallHandling = async () => {
  try {
    const payload = {
      ring_strategy: callHandling.value.strategy,
      ring_device_order: JSON.stringify(callHandling.value.devices),
      no_answer_action: callHandling.value.noAnswerAction,
      no_answer_forward_to: callHandling.value.noAnswerAction === 'forward' ? callHandling.value.forwardNumber : '',
      call_group: callHandling.value.callGroup,
      pickup_group: callHandling.value.pickupGroup
    }
    const res = await extensionsAPI.update(extension.value.id, payload)
    const saved = res?.data || {}
    if (saved.call_group !== undefined) callHandling.value.callGroup = saved.call_group
    if (saved.pickup_group !== undefined) callHandling.value.pickupGroup = saved.pickup_group
    toast?.success('Call handling settings saved')
  } catch (error) {
    toast?.error(error.data?.error || error.message || 'Failed to save call handling settings')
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

label {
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
.cos-note { margin: 8px 0 0; }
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

.profile-perms {
  display: flex;
  flex-direction: column;
  gap: 4px;
  flex: 1;
}

.perm-item {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-muted);
}
.perm-item.enabled { color: #16a34a; }
.perm-item.highlight { font-weight: 600; }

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

.perm-toggle.highlight-intl {
  background: #fef3c7;
  padding: 6px 8px;
  margin: 0 -8px;
  border-radius: 4px;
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

/* Forwarding */
.forward-option {
  padding: 16px 0;
  border-bottom: 1px solid var(--border-color);
}
.forward-option:last-child { border-bottom: none; }

.forward-header {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 8px;
}

.forward-info {
  display: flex;
  flex-direction: column;
}
.forward-info strong { font-size: 14px; }

.forward-fields {
  display: flex;
  gap: 12px;
}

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
.panel-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: var(--spacing-md);
}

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

.btn-link {
  background: none;
  border: none;
  color: var(--primary-color);
  font-size: var(--text-xs);
  cursor: pointer;
  font-weight: 600;
}

.text-bad { color: var(--status-bad); }
.font-mono { font-family: monospace; }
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
.ring-strategies { display: flex; gap: 16px; }
.strategy-option {
  flex: 1;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 16px;
  border: 2px solid var(--border-color);
  border-radius: var(--radius-md);
  cursor: pointer;
  transition: all 0.15s;
}
.strategy-option:hover { border-color: var(--primary-color); }
.strategy-option.active { border-color: var(--primary-color); background: var(--primary-light); }
.strategy-option input { display: none; }
.strategy-icon { width: 40px; height: 40px; border-radius: 10px; background: var(--bg-app); display: flex; align-items: center; justify-content: center; }
.strategy-option.active .strategy-icon { background: var(--primary-color); color: white; }
.strategy-info { display: flex; flex-direction: column; gap: 2px; }
.strategy-info strong { font-size: 14px; }
.strategy-info span { font-size: 12px; color: var(--text-muted); }

.device-ring-list { display: flex; flex-direction: column; gap: 8px; }
.ring-device-item {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 16px;
  background: white;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-md);
  transition: all 0.15s;
}
.ring-device-item:hover { background: var(--bg-app); }
.ring-device-item.disabled { opacity: 0.5; }
.ring-device-item.dragging { opacity: 0.5; background: var(--primary-light); }

.drag-handle { cursor: grab; color: var(--text-muted); }
.drag-handle:active { cursor: grabbing; }
.device-order { width: 24px; height: 24px; background: var(--bg-app); border-radius: 50%; display: flex; align-items: center; justify-content: center; font-size: 12px; font-weight: 700; }
.device-icon-box { width: 36px; height: 36px; border-radius: 8px; display: flex; align-items: center; justify-content: center; }
.device-icon-box.softphone { background: #dbeafe; color: #2563eb; }
.device-icon-box.desk { background: #dcfce7; color: #16a34a; }
.device-icon-box.mobile { background: #f3e8ff; color: #7c3aed; }
.device-info { flex: 1; display: flex; flex-direction: column; }
.device-name { font-weight: 600; font-size: 14px; }
.device-details { font-size: 12px; color: var(--text-muted); }
.ring-duration select { width: 90px; }

.icon { width: 20px; height: 20px; }
.icon-sm { width: 16px; height: 16px; }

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
.rules-order { margin: 8px 0 4px; }
/* Follow me */
.forward-header .switch { flex-shrink: 0; }
.fm-list { display: flex; flex-direction: column; gap: 8px; margin-top: 12px; }
.fm-row { display: grid; grid-template-columns: minmax(0, 1fr) 96px 96px 56px 32px; gap: 8px; align-items: center; }
.fm-head { font-size: 11px; font-weight: 600; color: var(--text-muted); text-transform: uppercase; letter-spacing: 0.03em; }
.fm-own { font-size: 13px; color: var(--text-muted); padding: 4px 0; }
.fm-num { display: flex; align-items: center; gap: 4px; }
.fm-num .input-field { width: 100%; min-width: 0; }
.fm-num span { font-size: 12px; color: var(--text-muted); }
.fm-row input[type=checkbox] { justify-self: center; }
.fax-line-toggle { display: flex; align-items: flex-start; gap: 10px; cursor: pointer; }
.fax-line-toggle input { margin-top: 3px; }
.fax-line-toggle strong { display: block; font-size: 14px; }
.fax-line-toggle .help-text { display: block; margin-top: 2px; }
</style>
