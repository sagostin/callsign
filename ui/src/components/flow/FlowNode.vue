<template>
  <div
    class="flow-node"
    :class="[colorClass, { selected: isSelected, 'has-problems': problems.length }]"
    :style="{ transform: `translate(${x}px, ${y}px)` }"
    :data-node-id="data.id"
    @mousedown.stop="$emit('select')"
    @dblclick.stop="openEditor"
  >
    <div class="node-header" :class="headerClass" @mousedown.stop="$emit('drag-start', $event)">
      <component :is="meta.icon" class="node-icon" />
      <span class="node-title">{{ data.label || meta.label }}</span>
      <span v-if="problems.length" class="problem-badge" :title="problems.join('\n')">!</span>
      <button v-if="editable" class="edit-btn" title="Edit" @mousedown.stop @click.stop="openEditor">⚙</button>
      <button v-if="!isStart" class="delete-btn" title="Delete" @mousedown.stop @click.stop="$emit('delete')">&times;</button>
    </div>

    <div class="node-preview" @dblclick.stop="openEditor">
      <span class="preview-text" :title="previewText">{{ previewText }}</span>
      <ul v-if="directKeys.length" class="key-list">
        <li v-for="o in directKeys" :key="o.digits"><b>{{ o.digits }}</b> {{ o.label || describeDestination(o.destType, o.destTarget) }}</li>
      </ul>
    </div>

    <div v-if="outputs.length" class="connectors">
      <div
        v-for="output in outputs"
        :key="output.id"
        class="output-point"
        :class="[output.color, { linked: linkedPorts.includes(output.id) }]"
        :data-port="output.id"
        title="Drag to the next step"
        @mousedown.stop="$emit('connector-drag', { id: data.id, output: output.id }, $event)"
      >{{ output.label }}</div>
    </div>
  </div>

  <!-- Settings -->
  <Teleport to="body">
    <div v-if="showEditor" class="node-editor-overlay" @mousedown.self="closeEditor">
      <div class="node-editor-modal" role="dialog" :aria-label="`${meta.label} settings`">
        <div class="editor-header">
          <component :is="meta.icon" class="editor-icon" />
          <div class="editor-title">
            <input v-model="draftLabel" class="title-input" :placeholder="meta.label" aria-label="Step name">
            <span class="editor-kind">{{ meta.label }}</span>
          </div>
          <button aria-label="Close" class="close-btn" @click="closeEditor">×</button>
        </div>

        <div class="editor-body">
          <p v-if="meta.help" class="help-note top">{{ meta.help }}</p>

          <!-- ===== Menu ===== -->
          <template v-if="data.type === 'gather'">
            <div class="field-divider">Prompt</div>
            <div class="segmented">
              <button type="button" :class="{ on: d.promptType === 'audio' }" @click="d.promptType = 'audio'">Recording</button>
              <button type="button" :class="{ on: d.promptType !== 'audio' }" @click="d.promptType = 'tts'">Spoken text</button>
            </div>
            <div v-if="d.promptType === 'audio'" class="field-group">
              <label>Greeting</label>
              <AudioPicker v-model="d.audioFile" empty-label="Choose a recording…" label="Greeting" />
            </div>
            <template v-else>
              <div class="field-group">
                <label :for="`${uid}-text`">Text</label>
                <textarea class="input-field" :id="`${uid}-text`" v-model="d.ttsText" rows="2" placeholder="For sales press 1, for support press 2."></textarea>
              </div>
              <VoicePicker :id="`voice-${data.id}`" v-model="d.ttsVoice" :text="d.ttsText" />
            </template>
            <div class="field-group">
              <label>Prompt on retry</label>
              <AudioPicker v-model="d.retryAudioFile" empty-label="Same as the first prompt" label="Retry prompt" />
              <label class="checkbox-label">
                <input v-model="d.loopPrompt" type="checkbox"> Play the prompt again after a timeout or invalid key
              </label>
            </div>

            <div class="field-divider">Keys</div>
            <div class="options-table">
              <div v-for="(o, i) in d.options" :key="i" class="option-row">
                <input
                  v-model.trim="o.digits"
                  class="opt-digits"
                  maxlength="20"
                  aria-label="Key"
                  @input="o.digits = o.digits.replace(/[^0-9*#]/g, '')"
                >
                <input v-model="o.label" class="opt-label" placeholder="Label, e.g. Sales" aria-label="Label">
                <DestinationPicker
                  class="opt-dest"
                  size="sm"
                  :type="o.destType || PORT"
                  :target="o.destTarget"
                  :extra-types="[{ type: PORT, label: 'Next step in the flow', target: 'none' }]"
                  :exclude="selfExclude"
                  label="Then"
                  @update:type="(t) => { o.destType = t === PORT ? '' : t }"
                  @update:target="(v) => { o.destTarget = v }"
                />
                <button type="button" class="row-remove" title="Remove key" @click="d.options.splice(i, 1)">×</button>
                <div v-if="o.destType === 'queue' || o.queuePriority || o.queueSkillId" class="opt-queue">
                  <QueueWants :id="`${uid}-key-${i}`" v-model:priority="o.queuePriority" v-model:skill="o.queueSkillId" :skills="queueSkills" unset="No change" />
                </div>
              </div>
              <button type="button" class="btn-link" @click="addOption">+ Add key</button>
              <p class="help-note">
                A key set to <em>Next step in the flow</em> gets its own output on the node; connect it to the next step
                (unconnected keys follow <em>Other key</em>).
              </p>
            </div>
            <label class="checkbox-label">
              <input v-model="d.directDial" type="checkbox"> Callers can dial an extension number directly
            </label>

            <div class="field-divider">Input</div>
            <div class="field-row">
              <div class="field-group">
                <label :for="`${uid}-min-digits`">Min digits</label>
                <input class="input-field" :id="`${uid}-min-digits`" v-model.number="d.minDigits" type="number" min="1" max="20">
              </div>
              <div class="field-group">
                <label :for="`${uid}-max-digits`">Max digits</label>
                <input class="input-field" :id="`${uid}-max-digits`" v-model.number="d.maxDigits" type="number" min="1" max="20">
              </div>
              <div class="field-group">
                <label :for="`${uid}-end-key`">End key</label>
                <select class="input-field" :id="`${uid}-end-key`" v-model="d.terminator">
                  <option value="#"># ends input</option>
                  <option value="*">* ends input</option>
                  <option value="none">None</option>
                </select>
              </div>
            </div>
            <div class="field-row">
              <div class="field-group">
                <label :for="`${uid}-wait-for-first`">Wait for first key (s)</label>
                <input class="input-field" :id="`${uid}-wait-for-first`" v-model.number="d.timeout" type="number" min="1" max="60">
              </div>
              <div class="field-group">
                <label :for="`${uid}-between-keys-ms`">Between keys (ms)</label>
                <input class="input-field" :id="`${uid}-between-keys-ms`" v-model.number="d.interDigitTimeout" type="number" min="500" max="10000" step="250">
              </div>
            </div>
            <p v-if="d.directDial && d.maxDigits < 2" class="help-note warn">
              Direct dial needs max digits at least as long as your extensions.
            </p>

            <div class="field-divider">When nothing or something wrong is pressed</div>
            <div class="field-row">
              <div class="field-group">
                <label :for="`${uid}-tries-on-no`">Tries on no input</label>
                <input class="input-field" :id="`${uid}-tries-on-no`" v-model.number="d.maxTimeouts" type="number" min="1" max="10">
              </div>
              <div class="field-group">
                <label :for="`${uid}-tries-on-invalid`">Tries on invalid key</label>
                <input class="input-field" :id="`${uid}-tries-on-invalid`" v-model.number="d.maxRetries" type="number" min="1" max="10">
              </div>
            </div>
            <div class="field-group">
              <label>No-input sound</label>
              <AudioPicker v-model="d.timeoutSound" empty-label="None" label="No-input sound" />
            </div>
            <div class="field-group">
              <label>Invalid-key sound</label>
              <AudioPicker v-model="d.invalidSound" empty-label="Default (“That was an invalid entry”)" label="Invalid sound" />
            </div>
            <p class="help-note">After the last try the call follows <em>No input</em> or <em>Invalid</em>; if those aren't connected it hangs up.</p>
            <div v-if="!d.options.length" class="field-group">
              <label :for="`${uid}-accept-only-regular`">Accept only (regular expression)</label>
              <input class="input-field" :id="`${uid}-accept-only-regular`" v-model="d.validPattern" type="text" placeholder="^[1-5]$">
            </div>
          </template>

          <!-- ===== Speech ===== -->
          <template v-else-if="data.type === 'speech'">
            <p class="help-note warn">Speech recognition needs an ASR module in FreeSWITCH; without one this step always times out.</p>
            <div class="segmented">
              <button type="button" :class="{ on: d.promptType === 'audio' }" @click="d.promptType = 'audio'">Recording</button>
              <button type="button" :class="{ on: d.promptType !== 'audio' }" @click="d.promptType = 'tts'">Spoken text</button>
            </div>
            <div v-if="d.promptType === 'audio'" class="field-group">
              <label>Prompt</label>
              <AudioPicker v-model="d.audioFile" />
            </div>
            <template v-else>
              <div class="field-group">
                <label :for="`${uid}-prompt-text`">Prompt text</label>
                <textarea class="input-field" :id="`${uid}-prompt-text`" v-model="d.ttsText" rows="2"></textarea>
              </div>
              <VoicePicker :id="`voice-${data.id}`" v-model="d.ttsVoice" :text="d.ttsText" />
            </template>
            <div class="field-row">
              <div class="field-group">
                <label :for="`${uid}-language`">Language</label>
                <input class="input-field" :id="`${uid}-language`" v-model="d.language" type="text" placeholder="en-US">
              </div>
              <div class="field-group">
                <label :for="`${uid}-timeout-s`">Timeout (s)</label>
                <input class="input-field" :id="`${uid}-timeout-s`" v-model.number="d.timeout" type="number" min="1" max="60">
              </div>
            </div>
            <div class="field-row">
              <div class="field-group">
                <label :for="`${uid}-hints`">Hints</label>
                <input class="input-field" :id="`${uid}-hints`" v-model="d.hints" type="text" placeholder="sales, support">
              </div>
              <div class="field-group">
                <label :for="`${uid}-store-text-in`">Store text in</label>
                <input class="input-field" :id="`${uid}-store-text-in`" v-model="d.variable" type="text" placeholder="speech_text">
              </div>
            </div>
          </template>

          <!-- ===== Play sound ===== -->
          <template v-else-if="data.type === 'play_audio'">
            <div class="field-group">
              <label>Sound</label>
              <AudioPicker v-model="d.audioFile" empty-label="Choose a sound…" />
            </div>
            <label class="checkbox-label">
              <input v-model="d.loop" type="checkbox"> Repeat until the caller hangs up
            </label>
            <p v-if="d.loop" class="help-note warn">Nothing after this step runs.</p>
          </template>

          <!-- ===== Speak text ===== -->
          <template v-else-if="data.type === 'play_tts'">
            <div class="field-group">
              <label :for="`${uid}-text-2`">Text</label>
              <textarea class="input-field" :id="`${uid}-text-2`" v-model="d.text" rows="3" placeholder="Thanks for calling. Our office is closed."></textarea>
              <div class="var-chips">
                <span>Insert:</span>
                <button v-for="v in variables" :key="v.name" type="button" :title="v.label" @click="d.text = (d.text || '') + '${' + v.name + '}'">{{ v.name }}</button>
              </div>
            </div>
            <VoicePicker :id="`voice-${data.id}`" v-model="d.voice" :text="d.text" />
          </template>

          <!-- ===== Say value ===== -->
          <template v-else-if="data.type === 'say_digits'">
            <div class="field-group">
              <label :for="`${uid}-value`">Value</label>
              <input class="input-field" :id="`${uid}-value`" v-model="d.value" type="text" :list="`vars-${data.id}`" placeholder="${caller_input}">
              <datalist :id="`vars-${data.id}`">
                <option v-for="v in variables" :key="v.name" :value="'${' + v.name + '}'">{{ v.label }}</option>
              </datalist>
            </div>
            <div class="field-group">
              <label :for="`${uid}-read-it`">Read it</label>
              <select class="input-field" :id="`${uid}-read-it`" v-model="d.format">
                <option value="digits">Digit by digit (1-2-3)</option>
                <option value="number">As a number (one hundred twenty-three)</option>
                <option value="currency">As money</option>
              </select>
            </div>
            <VoicePicker v-if="!d.format || d.format === 'digits'" :id="`voice-${data.id}`" v-model="d.voice" standard="The recorded numbers" text="Seven." />
          </template>

          <!-- ===== Time condition ===== -->
          <template v-else-if="data.type === 'time_condition'">
            <div class="field-group">
              <label :for="`${uid}-time-condition`">Time condition</label>
              <select class="input-field" :id="`${uid}-time-condition`" v-model="d.timeConditionId">
                <option value="">Choose…</option>
                <option v-if="d.timeConditionId && !selectedTimeCondition" :value="d.timeConditionId">#{{ d.timeConditionId }} (not found)</option>
                <option v-for="tc in timeConditions" :key="tc.id" :value="tc.id">{{ tc.name }}{{ tc.extension ? ` (${tc.extension})` : '' }}</option>
              </select>
              <span v-if="!timeConditions.length" class="hint">No time conditions yet — create one on the IVR page's Time Conditions tab.</span>
            </div>
            <p v-if="selectedTimeCondition" class="help-note">{{ scheduleText(selectedTimeCondition) }}</p>
            <p class="help-note">Outputs: <em>Open</em> inside the schedule, <em>Closed</em> outside it, <em>Holiday</em> on its holidays (follows Closed if not connected).</p>
          </template>

          <!-- ===== Condition ===== -->
          <template v-else-if="data.type === 'condition'">
            <div class="field-group">
              <label :for="`${uid}-variable`">Variable</label>
              <input class="input-field" :id="`${uid}-variable`" v-model="d.variable" type="text" :list="`vars-${data.id}`" placeholder="caller_input">
              <datalist :id="`vars-${data.id}`">
                <option v-for="v in variables" :key="v.name" :value="v.name">{{ v.label }}</option>
              </datalist>
            </div>
            <div class="field-row">
              <div class="field-group">
                <label :for="`${uid}-is`">Is</label>
                <select class="input-field" :id="`${uid}-is`" v-model="d.operator">
                  <option v-for="op in OPERATORS" :key="op.value" :value="op.value">{{ op.label }}</option>
                </select>
              </div>
              <div v-if="!['is_empty', 'is_not_empty'].includes(d.operator)" class="field-group">
                <label :for="`${uid}-field`">{{ d.operator === 'regex' ? 'Pattern' : 'Value' }}</label>
                <input class="input-field" :id="`${uid}-field`" v-model="d.value" type="text" :placeholder="d.operator === 'regex' ? '^9\\d+$' : '1'">
              </div>
            </div>
          </template>

          <!-- ===== Set variable ===== -->
          <template v-else-if="data.type === 'set_variable'">
            <div class="field-row">
              <div class="field-group">
                <label :for="`${uid}-name`">Name</label>
                <input class="input-field" :id="`${uid}-name`" v-model.trim="d.name" type="text" placeholder="customer_name">
              </div>
              <div class="field-group">
                <label :for="`${uid}-value-2`">Value</label>
                <input class="input-field" :id="`${uid}-value-2`" v-model="d.value" type="text" placeholder="${api_response}">
              </div>
            </div>
          </template>

          <!-- ===== Web request ===== -->
          <template v-else-if="data.type === 'web_request'">
            <div class="field-row">
              <div class="field-group narrow">
                <label :for="`${uid}-method`">Method</label>
                <select class="input-field" :id="`${uid}-method`" v-model="d.method">
                  <option v-for="m in ['GET', 'POST', 'PUT', 'PATCH', 'DELETE']" :key="m" :value="m">{{ m }}</option>
                </select>
              </div>
              <div class="field-group grow">
                <label :for="`${uid}-url`">URL</label>
                <input class="input-field" :id="`${uid}-url`" v-model.trim="d.url" type="url" placeholder="https://crm.example.com/lookup?phone=${caller_id}">
              </div>
            </div>
            <p class="help-note">Private, local and cloud-metadata addresses are blocked.</p>
            <div class="field-group">
              <label :for="`${uid}-headers-json`">Headers (JSON)</label>
              <textarea class="input-field" :id="`${uid}-headers-json`" v-model="d.headers" rows="2" placeholder='{"Authorization": "Bearer …"}'></textarea>
            </div>
            <div v-if="d.method !== 'GET'" class="field-group">
              <label :for="`${uid}-body-json`">Body (JSON)</label>
              <textarea class="input-field" :id="`${uid}-body-json`" v-model="d.body" rows="3" placeholder='{"phone": "${caller_id}"}'></textarea>
            </div>
            <div class="field-row">
              <div class="field-group">
                <label :for="`${uid}-timeout-s-2`">Timeout (s)</label>
                <input class="input-field" :id="`${uid}-timeout-s-2`" v-model.number="d.timeout" type="number" min="1" max="30">
              </div>
              <div class="field-group">
                <label :for="`${uid}-store-response-in`">Store response in</label>
                <input class="input-field" :id="`${uid}-store-response-in`" v-model.trim="d.responseVar" type="text" placeholder="api_response">
              </div>
            </div>
            <div class="field-row">
              <div class="field-group">
                <label :for="`${uid}-pick-a-json`">Pick a JSON field</label>
                <input class="input-field" :id="`${uid}-pick-a-json`" v-model.trim="d.jsonPath" type="text" placeholder="customer.name">
              </div>
              <div class="field-group">
                <label :for="`${uid}-store-it-in`">Store it in</label>
                <input class="input-field" :id="`${uid}-store-it-in`" v-model.trim="d.extractedVar" type="text" placeholder="customer_name">
              </div>
            </div>
            <p class="help-note">2xx responses follow <em>Success</em>; anything else, including timeouts, follows <em>Error</em>.</p>
          </template>

          <!-- ===== Send SMS ===== -->
          <template v-else-if="data.type === 'send_sms'">
            <div class="field-group">
              <label :for="`${uid}-from`">From</label>
              <select class="input-field" :id="`${uid}-from`" v-model="d.from">
                <option value="">{{ smsNumbers.length ? 'First SMS number' : 'No SMS numbers on this tenant' }}</option>
                <option v-if="d.from && !smsNumbers.includes(d.from)" :value="d.from">{{ d.from }} (not an SMS number)</option>
                <option v-for="n in smsNumbers" :key="n" :value="n">{{ n }}</option>
              </select>
            </div>
            <div class="field-group">
              <label :for="`${uid}-to`">To</label>
              <input class="input-field" :id="`${uid}-to`" v-model.trim="d.to" type="text" placeholder="${caller_id}">
            </div>
            <div class="field-group">
              <p v-if="!isModuleEnabled('texting')" class="help-note warn">Texting is turned off for this tenant: nothing is sent, and the call goes on from Error.</p>
              <label :for="`${uid}-message`">Message</label>
              <textarea class="input-field" :id="`${uid}-message`" v-model="d.body" rows="3" placeholder="Thanks for calling! Book online at …"></textarea>
            </div>
          </template>

          <!-- ===== Go to any destination ===== -->
          <template v-else-if="data.type === 'transfer'">
            <div class="field-group">
              <label>Send the call to</label>
              <DestinationPicker v-model:type="d.destType" v-model:target="d.destTarget" :exclude="selfExclude" />
            </div>
            <div v-if="d.destType !== 'hangup'" class="field-row">
              <QueueWants :id="`${uid}-go`" v-model:priority="d.queuePriority" v-model:skill="d.queueSkillId" :skills="queueSkills" unset="No change" />
            </div>
          </template>

          <!-- ===== Fixed-type destinations ===== -->
          <template v-else-if="meta.destType">
            <div class="field-group">
              <label>{{ meta.label }}</label>
              <template v-if="data.type === 'extension'">
                <label class="checkbox-label">
                  <input type="checkbox" :checked="dialByExtension" @change="d.extension = $event.target.checked ? '${caller_input}' : ''">
                  The extension the caller dialled (after a Menu step)
                </label>
                <DestinationPicker
                  v-if="!dialByExtension"
                  type="extension"
                  :target="d.extension"
                  :allowed-types="['extension']"
                  @update:target="(v) => { d.extension = v }"
                />
                <p v-else class="help-note">Only real extensions are dialled; anything else hears “invalid entry”.</p>
              </template>
              <DestinationPicker
                v-else
                :type="meta.destType"
                :target="d[meta.key]"
                :allowed-types="[meta.destType]"
                :exclude="selfExclude"
                @update:target="(v) => { d[meta.key] = v }"
              />
            </div>
            <div v-if="data.type === 'queue'" class="field-row">
              <QueueWants :id="`${uid}-queue`" v-model:priority="d.queuePriority" v-model:skill="d.queueSkillId" :skills="queueSkills" unset="No change" />
            </div>
            <p v-if="destDisabled" class="help-note warn">{{ destDisabled }}</p>
          </template>

          <template v-else-if="data.type === 'hangup'">
            <p class="help-note">Ends the call.</p>
          </template>

          <ul v-if="draftProblems.length" class="problem-list">
            <li v-for="p in draftProblems" :key="p">{{ p }}</li>
          </ul>
        </div>

        <div class="editor-footer">
          <button class="btn-secondary" @click="closeEditor">Cancel</button>
          <button class="btn-primary" @click="applyEditor">Apply</button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup>
import { computed, inject, reactive, ref, useId } from 'vue'
import { isModuleEnabled } from '@/services/modules'
import { useDestinations } from '@/services/destinations'
import DestinationPicker from '../common/DestinationPicker.vue'
import QueueWants from '../routing/QueueWants.vue'
import AudioPicker from './AudioPicker.vue'
import VoicePicker from '@/components/audio/VoicePicker.vue'
import { NODE_TYPES, nodeOutputs, nodeProblems, flowVariables } from './ivrNodes'

const props = defineProps({
  data: Object,
  x: Number,
  y: Number,
  isSelected: Boolean,
  linkedPorts: { type: Array, default: () => [] },
  allNodes: { type: Array, default: () => [] },
})
const emit = defineEmits(['drag-start', 'select', 'delete', 'connector-drag', 'changed'])

const uid = useId() // the fields' ids: a canvas has many of these
const PORT = '__port__'
const OPERATORS = [
  { value: '==', label: 'equal to' },
  { value: '!=', label: 'not equal to' },
  { value: '>', label: 'greater than' },
  { value: '<', label: 'less than' },
  { value: '>=', label: 'at least' },
  { value: '<=', label: 'at most' },
  { value: 'contains', label: 'containing' },
  { value: 'starts_with', label: 'starting with' },
  { value: 'ends_with', label: 'ending with' },
  { value: 'regex', label: 'matching pattern' },
  { value: 'is_empty', label: 'empty' },
  { value: 'is_not_empty', label: 'not empty' },
]

const { describeDestination, findOption, findType } = useDestinations()
const audio = inject('flowAudio', reactive({ recordings: [], customSounds: [], systemSounds: [] }))
const timeConditionsRef = inject('flowTimeConditions', ref([]))
const smsNumbersRef = inject('flowSmsNumbers', ref([]))
const queueSkills = inject('flowQueueSkills', ref([]))
const selfMenu = inject('flowSelfMenu', ref(null))

const timeConditions = computed(() => timeConditionsRef.value || [])
const smsNumbers = computed(() => smsNumbersRef.value || [])
const selfExclude = computed(() => (selfMenu.value ? { type: 'ivr', value: selfMenu.value.extension, id: selfMenu.value.id } : null))

const meta = computed(() => NODE_TYPES[props.data.type] || { label: props.data.type, color: 'slate' })
const isStart = computed(() => props.data.type === 'ivr_start')
const editable = computed(() => !isStart.value)
const colorClass = computed(() => `node-${meta.value.color || 'slate'}`)
const headerClass = computed(() => `hdr-${meta.value.color || 'slate'}`)
const outputs = computed(() => nodeOutputs(props.data))
const variables = computed(() => flowVariables(props.allNodes))
const problems = computed(() => nodeProblems(props.data, { findOption, findType }))
const directKeys = computed(() => (props.data.type === 'gather' ? (props.data.config?.options || []).filter((o) => o.destType) : []))

// ----- Editor: changes go to a draft until Apply -----
const showEditor = ref(false)
const d = ref({})
const draftLabel = ref('')
const clone = (v) => JSON.parse(JSON.stringify(v ?? {}))

function openEditor() {
  if (!editable.value) return
  d.value = clone(props.data.config)
  if (props.data.type === 'gather' && !Array.isArray(d.value.options)) d.value.options = []
  if (props.data.type === 'gather' && !d.value.terminator) d.value.terminator = 'none'
  draftLabel.value = props.data.label || ''
  showEditor.value = true
}
function closeEditor() { showEditor.value = false }
function applyEditor() {
  const cfg = clone(d.value)
  if (props.data.type === 'gather') {
    cfg.options = (cfg.options || []).filter((o) => o.digits)
    if (cfg.terminator === 'none') cfg.terminator = ''
  }
  props.data.config = cfg
  props.data.label = draftLabel.value.trim() || meta.value.label
  showEditor.value = false
  emit('changed')
}

const draftProblems = computed(() => (showEditor.value ? nodeProblems({ type: props.data.type, config: d.value }, { findOption, findType }) : []))
const dialByExtension = computed(() => /^\$\{/.test(String(d.value.extension || '')))

function addOption() {
  const used = new Set((d.value.options || []).map((o) => o.digits))
  const next = ['1', '2', '3', '4', '5', '6', '7', '8', '9', '0', '*', '#'].find((k) => !used.has(k)) || ''
  d.value.options.push({ digits: next, label: '', destType: '', destTarget: '' })
}

const selectedTimeCondition = computed(() => timeConditions.value.find((t) => String(t.id) === String(d.value.timeConditionId)))

const DAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
function scheduleText(tc) {
  const rules = Array.isArray(tc.rules) && tc.rules.length ? tc.rules
    : (tc.start_time || (tc.weekdays || []).length ? [{ weekdays: tc.weekdays || [], start_time: tc.start_time, end_time: tc.end_time }] : [])
  if (!rules.length) return 'No schedule: always Open.'
  const parts = rules.map((r) => {
    const days = (r.weekdays || []).length && r.weekdays.length < 7 ? r.weekdays.map((n) => DAYS[n]).join(', ') : 'Every day'
    const time = r.start_time && r.end_time ? `${r.start_time}–${r.end_time}` : 'all day'
    return `${days} ${time}`
  })
  return `Open: ${parts.join('; ')}${tc.timezone ? ` (${tc.timezone})` : ''}.`
}

const destDisabled = computed(() => {
  if (props.data.type === 'queue' && !isModuleEnabled('call_center')) return 'Queues are turned off for this tenant: callers hear “cannot be completed”.'
  if (props.data.type === 'voicemail' && !isModuleEnabled('voicemail')) return 'Voicemail is turned off for this tenant: callers hear “not available”.'
  return ''
})

// ----- Card summary -----
function audioName(ref) {
  if (!ref) return ''
  const lib = (audio.library || []).find((f) => f.path === ref)
  if (lib) return lib.name
  if (ref.startsWith('phrase:')) return audio.phrases?.find((p) => `phrase:${p.id}` === ref)?.name || 'Missing phrase'
  if (ref.startsWith('recording:')) {
    const r = audio.recordings.find((x) => `recording:${x.id}` === ref)
    return r ? r.name : 'Missing recording'
  }
  if (ref.startsWith('custom:')) return ref.slice(7).split('/').pop()
  if (ref.startsWith('tone_stream://')) return 'Tone'
  if (ref.startsWith('silence_stream://')) return 'Silence'
  return ref.split('/').pop()
}

const previewText = computed(() => {
  const c = props.data.config || {}
  const t = meta.value
  switch (props.data.type) {
    case 'ivr_start': return 'Call enters the menu'
    case 'gather': {
      const prompt = c.promptType === 'audio' ? audioName(c.audioFile) || 'No greeting' : `“${(c.ttsText || '').slice(0, 40)}”`
      const keys = (c.options || []).length
      return `${prompt} · ${keys} key${keys === 1 ? '' : 's'}${c.directDial ? ' · direct dial' : ''}`
    }
    case 'speech': return 'Listens for speech'
    case 'play_audio': return audioName(c.audioFile) || 'Choose a sound'
    case 'play_tts': return c.text ? `“${c.text.slice(0, 40)}”` : 'Enter text'
    case 'say_digits': return c.value || 'Enter a value'
    case 'time_condition': {
      const tc = timeConditions.value.find((x) => String(x.id) === String(c.timeConditionId))
      return tc ? tc.name : c.timeConditionId ? `#${c.timeConditionId} (not found)` : 'Choose a time condition'
    }
    case 'condition': return c.variable ? `${c.variable} ${OPERATORS.find((o) => o.value === c.operator)?.label || c.operator} ${c.value ?? ''}` : 'Add a condition'
    case 'set_variable': return c.name ? `${c.name} = ${c.value}` : 'Set a variable'
    case 'web_request': return c.url ? `${c.method} ${c.url.replace(/^https?:\/\//, '')}` : 'Enter a URL'
    case 'send_sms': return c.to ? `Text ${c.to}` : 'Configure SMS'
    case 'transfer': return c.destType ? describeDestination(c.destType, c.destTarget) : 'Choose a destination'
    case 'hangup': return 'End the call'
    default:
      if (t.destType) {
        if (destDisabled.value) return destDisabled.value
        const target = c[t.key]
        if (props.data.type === 'extension' && /^\$\{/.test(String(target || ''))) return 'Extension the caller dialled'
        return target ? describeDestination(t.destType, target) : `Choose a ${t.label.toLowerCase()}`
      }
      return 'Configure…'
  }
})
</script>

<style scoped>
.flow-node {
  position: absolute;
  width: 200px;
  background: white;
  border: 2px solid #cbd5e1;
  border-radius: 8px;
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.08);
  display: flex;
  flex-direction: column;
  z-index: 10;
  user-select: none;
}
.flow-node.selected { border-color: #6366f1; box-shadow: 0 0 0 3px rgba(99, 102, 241, 0.2); }
.flow-node.has-problems { box-shadow: 0 0 0 2px rgba(239, 68, 68, 0.35); }

.node-amber { border-color: #f59e0b; }
.node-blue { border-color: #3b82f6; }
.node-indigo { border-color: #6366f1; }
.node-purple { border-color: #8b5cf6; }
.node-pink { border-color: #ec4899; }
.node-green { border-color: #22c55e; }
.node-cyan { border-color: #06b6d4; }
.node-teal { border-color: #14b8a6; }
.node-orange { border-color: #f97316; }
.node-slate { border-color: #64748b; }
.node-red { border-color: #ef4444; }

.node-header {
  padding: 8px 10px;
  border-bottom: 1px solid rgba(0, 0, 0, 0.05);
  display: flex;
  align-items: center;
  gap: 6px;
  cursor: grab;
  border-radius: 6px 6px 0 0;
}
.node-header:active { cursor: grabbing; }
.hdr-purple { background: #f5f3ff; }
.hdr-pink { background: #fdf2f8; }
.hdr-blue { background: #eff6ff; }
.hdr-teal { background: #f0fdfa; }
.hdr-indigo { background: #eef2ff; }
.hdr-amber { background: #fffbeb; }
.hdr-slate { background: #f8fafc; }
.hdr-green { background: #f0fdf4; }
.hdr-cyan { background: #ecfeff; }
.hdr-orange { background: #fff7ed; }
.hdr-red { background: #fef2f2; }

.node-icon { width: 14px; height: 14px; opacity: 0.8; flex: 0 0 auto; }
.node-title { font-size: 11px; font-weight: 600; flex: 1; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.problem-badge {
  width: 14px; height: 14px; border-radius: 50%; background: #ef4444; color: white;
  font-size: 10px; font-weight: 700; display: flex; align-items: center; justify-content: center; cursor: help;
}
.edit-btn, .delete-btn { background: none; border: none; font-size: 12px; line-height: 1; color: #94a3b8; cursor: pointer; padding: 2px; }
.edit-btn:hover { color: #3b82f6; }
.delete-btn:hover { color: #ef4444; }

.node-preview { padding: 8px 10px; min-height: 24px; }
.preview-text { font-size: 10px; color: #64748b; display: block; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.key-list { list-style: none; margin: 6px 0 0; padding: 0; display: flex; flex-direction: column; gap: 2px; }
.key-list li { font-size: 10px; color: #334155; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.key-list b { display: inline-block; min-width: 14px; padding: 0 3px; margin-right: 4px; border-radius: 3px; background: #ede9fe; color: #6d28d9; text-align: center; }

.connectors {
  display: flex;
  justify-content: center;
  padding: 6px;
  gap: 4px;
  flex-wrap: wrap;
  border-top: 1px solid rgba(0, 0, 0, 0.05);
}
.output-point {
  font-size: 9px;
  background: #e2e8f0;
  padding: 2px 6px;
  border-radius: 3px;
  cursor: crosshair;
  border: 1px solid #cbd5e1;
  transition: var(--transition-colors);
  max-width: 180px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.output-point:hover { background: #6366f1; color: white; border-color: #6366f1; }
.output-point.linked { font-weight: 700; }
.output-point.out-green { background: #dcfce7; border-color: #22c55e; color: #16a34a; }
.output-point.out-green:hover { background: #22c55e; color: white; }
.output-point.out-amber { background: #fef3c7; border-color: #f59e0b; color: #b45309; }
.output-point.out-amber:hover { background: #f59e0b; color: white; }
.output-point.out-red { background: #fee2e2; border-color: #ef4444; color: #dc2626; }
.output-point.out-red:hover { background: #ef4444; color: white; }
.output-point.out-key { background: #ede9fe; border-color: #8b5cf6; color: #6d28d9; }
.output-point.out-key:hover { background: #8b5cf6; color: white; }

/* Settings modal */
.node-editor-overlay {
  position: fixed; inset: 0; background: rgba(0, 0, 0, 0.5); z-index: 500;
  display: flex; align-items: center; justify-content: center;
}
.node-editor-modal {
  background: white; border-radius: 12px; width: 92%; max-width: 640px; max-height: 86vh;
  overflow: hidden; display: flex; flex-direction: column; box-shadow: 0 25px 50px -12px rgba(0, 0, 0, 0.25);
}
.editor-header {
  display: flex; align-items: center; gap: 10px; padding: 14px 20px;
  border-bottom: 1px solid var(--border-color); background: #f8fafc;
}
.editor-icon { width: 20px; height: 20px; color: var(--primary-color); flex: 0 0 auto; }
.editor-title { flex: 1; display: flex; flex-direction: column; min-width: 0; }
.title-input { font-size: 15px; font-weight: 600; border: 1px solid transparent; border-radius: 4px; padding: 2px 6px; background: transparent; }
.title-input:hover { background: white; border-color: #e2e8f0; }
.title-input:focus { background: white; outline: none; border-color: #6366f1; }
.editor-kind { font-size: 11px; color: #64748b; padding-left: 7px; }

.editor-body { padding: 16px 20px; overflow-y: auto; flex: 1; }

.field-group { margin-bottom: 12px; display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.field-group > label { font-size: 13px; font-weight: 500; color: var(--text-primary); }
.field-group input:not([type="checkbox"]), .field-group select, .field-group textarea {
  width: 100%; padding: 8px 10px; border: 1px solid #e2e8f0; border-radius: 6px; font-size: 13px; box-sizing: border-box;
}
.field-group textarea { resize: vertical; font-family: inherit; }
.field-row { display: flex; gap: 12px; }
.field-row .field-group { flex: 1; }
.field-group.narrow { flex: 0 0 110px; }
.field-group.grow { flex: 1; }

.checkbox-label { display: flex; align-items: center; gap: 8px; font-size: 12px; cursor: pointer; margin: 4px 0 10px; color: #334155; }
.checkbox-label input { width: auto; margin: 0; }

.segmented { display: inline-flex; border: 1px solid #e2e8f0; border-radius: 6px; overflow: hidden; margin-bottom: 10px; }
.segmented button { border: none; background: white; padding: 6px 12px; font-size: 12px; cursor: pointer; color: #475569; }
.segmented button + button { border-left: 1px solid #e2e8f0; }
.segmented button.on { background: #eef2ff; color: #4338ca; font-weight: 600; }

.options-table { display: flex; flex-direction: column; gap: 6px; margin-bottom: 8px; }
.option-row { display: grid; grid-template-columns: 48px 1fr 2fr 24px; gap: 6px; align-items: center; }
.option-row input { padding: 6px 8px; border: 1px solid #e2e8f0; border-radius: 6px; font-size: 13px; min-width: 0; box-sizing: border-box; }
.opt-digits { text-align: center; font-family: monospace; font-weight: 700; }
.opt-dest { min-width: 0; }
.opt-queue { grid-column: 2 / 4; display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin-bottom: 8px; }
.row-remove { border: none; background: none; color: #94a3b8; font-size: 16px; cursor: pointer; }
.row-remove:hover { color: #ef4444; }
.btn-link { align-self: flex-start; }

.var-chips { display: flex; flex-wrap: wrap; gap: 4px; align-items: center; font-size: 11px; color: #64748b; }
.var-chips button { border: 1px solid #e2e8f0; background: #f8fafc; border-radius: 10px; padding: 1px 8px; font-size: 11px; cursor: pointer; font-family: monospace; }
.var-chips button:hover { border-color: #6366f1; color: #4338ca; }

.help-note { font-size: 11px; color: #64748b; background: #f8fafc; padding: 8px 10px; border-radius: 4px; margin: 4px 0 10px; }
.help-note.top { margin-top: 0; }
.help-note.warn { background: #fffbeb; color: #92400e; }

.problem-list { margin: 8px 0 0; padding: 8px 10px 8px 24px; background: #fef2f2; color: #b91c1c; border-radius: 6px; font-size: 12px; }

.field-divider {
  font-size: 12px; font-weight: 500; color: #94a3b8;
  border-top: 1px solid #e2e8f0; margin: 14px 0 10px; padding-top: 10px;
}

.editor-footer { display: flex; justify-content: flex-end; gap: 10px; padding: 14px 20px; border-top: 1px solid var(--border-color); background: #f8fafc; }
</style>
