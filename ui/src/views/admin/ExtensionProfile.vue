<template>
  <div class="profile-page">
    <router-link to="/admin/extension-profiles" class="back"><ArrowLeft /> Extension profiles</router-link>
    <p v-if="loadError" class="ch-error" role="alert">{{ loadError }}</p>

    <template v-if="profile">
      <div class="title">
        <span class="mark" :style="{ background: profile.color }" aria-hidden="true">{{ profile.name.charAt(0) }}</span>
        <h2>{{ profile.name }}</h2>
      </div>
      <p class="lead">Each part below is set here for every extension with this profile, or left to the extension and the tenant. Changes save straight away.</p>

      <section class="card">
        <header><h3>Name and colour</h3></header>
        <div class="pair">
          <label class="field">Name
            <input v-model="name" class="ch-input" maxlength="80" @change="saveName">
          </label>
          <fieldset class="field">
            <legend>Colour</legend>
            <div class="swatches">
              <button v-for="(label, c) in PROFILE_COLOURS" :key="c" type="button" :aria-label="label" :title="label" :aria-pressed="profile.color === c" :style="{ background: c }" @click="save({ color: c })">
                <Check v-if="profile.color === c" />
              </button>
            </div>
          </fieldset>
        </div>
      </section>

      <section class="card">
        <header><h3>Call handling</h3><span class="who">{{ handlingWho }}</span></header>
        <label class="ch-check"><input type="checkbox" :checked="ch.users_edit !== false" @change="save({ call_handling: { users_edit: $event.target.checked } }, $event)"> Users may change their own call handling</label>
        <p class="ch-hint under">In the portal and with star codes: forwarding, follow me, ring time and rules. Do not disturb is always theirs.</p>
        <p class="intro">An extension's own rules and settings come first, then these. Lock a part and its extensions follow this profile there: what they have set themselves is kept, but not used.</p>
        <CallHandling profile :api="extensionProfilesAPI" :owner-id="profile.id" :locked="ch.locked || []" @lock="setLock" />
      </section>

      <section class="card">
        <header><h3>Ringing</h3><span class="who">{{ ringWho }}</span></header>
        <label class="field narrow">Ring for
          <span class="unit"><input v-model="ring" type="number" min="5" max="300" class="ch-input" placeholder="Not set" @change="saveRing"> seconds</span>
        </label>
        <p class="ch-hint">Then the call goes on to “Nobody answers”. Leave empty to use the tenant's time.</p>
        <label class="ch-check"><input type="checkbox" :checked="!!ch.lock_ring_time" @change="save({ call_handling: { lock_ring_time: $event.target.checked } }, $event)"> Lock: extensions can't have a time of their own</label>
      </section>

      <section class="card">
        <header><h3>Audio</h3></header>
        <InheritedSettings hide-groups scope="extension_profile" :settings="pick('call_handling.hold_music', 'call_handling.language')" :busy="settings.busy.value" @set="settings.set" />
        <label class="field narrow">Ring tone name
          <input v-model="own.ring_tone" class="ch-input" maxlength="40" spellcheck="false" placeholder="Not set" :aria-invalid="!!toneError" @change="saveTone">
        </label>
        <p v-if="toneError" class="ch-error" role="alert">{{ toneError }}</p>
        <p class="ch-hint">Phones that have a ring set up for this name play it for calls to the extension itself. A ring tone from the number or ring group comes first. {{ who(profile.ring_tone) }}.</p>
      </section>

      <section class="card">
        <header><h3>Recording</h3><span class="who">{{ typeof perms.recording === 'boolean' ? 'Set here' : 'Left to the extension' }}</span></header>
        <label class="field">Record these extensions' calls
          <select class="ch-input" :value="String(perms.recording ?? null)" @change="save({ permissions: { recording: JSON.parse($event.target.value) } })">
            <option value="null">Up to each extension, or the tenant's default</option>
            <option value="true">Always, every call</option>
            <option value="false">Never</option>
          </select>
        </label>
        <template v-if="recordCodes.length">
          <label class="ch-check"><input type="checkbox" :checked="recordCodes.some((f) => !codesOff.includes(f.id))" @change="setRecordCodes($event.target.checked)"> <span>Record a call themselves by dialling <code>{{ recordCodes.map((f) => f.code).join(', ') }}</code> during it</span></label>
          <p class="ch-hint under">The same switch as this code under Features.</p>
        </template>
        <InheritedSettings v-if="transcripts.length" hide-groups scope="extension_profile" :settings="transcripts" :busy="settings.busy.value" @set="settings.set" />
      </section>

      <section class="card">
        <header><h3>Voicemail</h3><span class="who">{{ typeof perms.voicemail === 'boolean' ? 'Set here' : 'Left to the extension' }}</span></header>
        <label class="field">Voicemail
          <select class="ch-input" :value="String(perms.voicemail ?? null)" @change="save({ permissions: { voicemail: JSON.parse($event.target.value) } })">
            <option value="null">Up to each extension</option>
            <option value="true">Always on</option>
            <option value="false">Always off</option>
          </select>
        </label>
        <p v-if="perms.voicemail === false" class="ch-hint">Calls nobody answers aren't sent to these extensions' own mailboxes. Messages already there are kept.</p>
        <InheritedSettings hide-groups scope="extension_profile" :settings="mailbox" :busy="settings.busy.value" @set="settings.set" />
      </section>

      <section class="card">
        <header><h3>Calling out</h3><span class="who">{{ profile.class_of_service_id ? 'Set here, unless the extension has its own' : 'Left to the extension' }}</span></header>
        <label class="field">Class of service
          <select class="ch-input" :value="profile.class_of_service_id || 0" @change="save({ class_of_service_id: Number($event.target.value) || null }, $event)">
            <option :value="0">Left to the extension</option>
            <option v-for="c in classes" :key="c.id" :value="c.id">{{ classChoice(c) }}</option>
          </select>
        </label>
        <p class="ch-hint">The outside calls these extensions may make. Emergency numbers always work. <router-link to="/admin/classes-of-service">Manage classes of service</router-link></p>
        <label class="field">Tags
          <input v-model="tags" class="ch-input" placeholder="sales, floor-2" spellcheck="false" @change="save({ tags: tagList(tags) })">
        </label>
        <p class="ch-hint">Separated by commas. These extensions count as having them in <router-link to="/admin/routing-rules">routing rules</router-link>. API keys go by an extension's own tags only.</p>
        <label class="ch-check"><input type="checkbox" :checked="perms.forward_outside !== false" @change="allow('forward_outside', $event)"> Forward calls outside the PBX</label>
        <p class="ch-hint under">With forwarding, follow me and rules, to numbers the extension may call.</p>
      </section>

      <section class="card">
        <header><h3>Routing rules</h3><span class="who">{{ rules.length ? 'By tag' : 'None for this profile' }}</span></header>
        <p class="ch-hint">Where these extensions' outside calls go. Rules for everyone count too, and the first match in the <router-link to="/admin/routing-rules">whole table</router-link> decides.</p>
        <p v-if="rulesError" class="ch-error" role="alert">{{ rulesError }}</p>
        <ul v-if="rules.length" class="rules">
          <li v-for="r in rules" :key="r.id">
            <span class="rule">
              <strong>{{ r.name }}</strong>
              <span>{{ capital(matchText(r)) }}: {{ thenText(r, choices).replace(/^./, (c) => c.toLowerCase()) }}</span>
              <span class="sub">Number {{ r.place }} in the table, for {{ r.tags.join(' or ') }}{{ r.enabled ? '' : '. Off' }}</span>
              <span v-if="r.enabled && r.problem" class="sub warn">Calls skip this rule: {{ problemText(r.problem) }}.</span>
            </span>
            <button type="button" class="ch-link" :aria-label="`Edit ${r.name}`" @click="editing = r">Edit</button>
          </li>
        </ul>
        <button v-if="!rulesError" type="button" class="ch-btn add" @click="newRule">Add a rule</button>
      </section>

      <section class="card">
        <header><h3>Caller ID</h3><span class="who">{{ who(profile.outbound_caller_id_name || profile.outbound_caller_id_number) }}</span></header>
        <p class="ch-hint">What people outside see when these extensions call them.</p>
        <div class="pair">
          <label class="field">Name
            <input v-model="own.outbound_caller_id_name" class="ch-input" maxlength="40" placeholder="Not set" @change="saveOwn('outbound_caller_id_name')">
          </label>
          <label class="field">Number
            <input v-model="own.outbound_caller_id_number" class="ch-input" inputmode="tel" list="profile-numbers" placeholder="Not set" @change="saveOwn('outbound_caller_id_number', phone)">
          </label>
        </div>
        <datalist id="profile-numbers"><option v-for="n in numbers" :key="n.id" :value="n.destination_number">{{ n.description || '' }}</option></datalist>
      </section>

      <section class="card">
        <header><h3>Emergency calls</h3><span class="who">{{ who(profile.location_id || profile.emergency_caller_id_number) }}</span></header>
        <p class="ch-hint">Set these only if every phone with this profile is in the same place. Responders and the people alerted are told where that is.</p>
        <label class="field">Location
          <select v-model="own.location_id" class="ch-input" @change="save({ location_id: own.location_id || null })">
            <option :value="0">Left to the extension, or the default location</option>
            <option v-for="l in locations" :key="l.id" :value="l.id">{{ placeText(l) }}</option>
          </select>
        </label>
        <label class="field">Callback number
          <input v-model="own.emergency_caller_id_number" class="ch-input" inputmode="tel" list="profile-numbers" placeholder="The location's own number" @change="saveOwn('emergency_caller_id_number', phone)">
        </label>
        <p class="ch-hint">Shown on emergency calls so responders can call back. An extension with a location of its own is somewhere else, so it uses neither of these.</p>
      </section>

      <section class="card">
        <header><h3>Billing</h3><span class="who">{{ who(profile.account_code) }}</span></header>
        <label class="field">Account code
          <input v-model="own.account_code" class="ch-input" maxlength="40" spellcheck="false" placeholder="Not set" @change="saveOwn('account_code')">
        </label>
        <p class="ch-hint">Put on these extensions' call records, so a billing system can charge the right account.</p>
      </section>

      <section class="card">
        <header><h3>Features</h3><span class="who">Set here</span></header>
        <label class="ch-check"><input type="checkbox" :checked="!!perms.portal" @change="allow('portal', $event)"> Sign in to the user portal</label>
        <label class="ch-check"><input type="checkbox" :checked="!!perms.monitor" @change="allow('monitor', $event)"> Listen to, whisper on and barge into other extensions' calls</label>
        <h4>Call pickup</h4>
        <div class="pair">
          <label class="field">Pickup groups they are in
            <input v-model="own.call_group" class="ch-input" spellcheck="false" placeholder="Not set" @change="saveOwn('call_group')">
          </label>
          <label class="field">Groups they pick up from
            <input v-model="own.pickup_group" class="ch-input" spellcheck="false" :placeholder="own.call_group ? 'The same groups' : 'Not set'" @change="saveOwn('pickup_group')">
          </label>
        </div>
        <p class="ch-hint">Separated by commas. Members can answer each other's ringing calls. An extension with groups of its own uses those instead.</p>
        <div class="codes-head">
          <h4>Star codes they may dial</h4>
          <span v-if="featureCodes.length">
            <button type="button" class="ch-link" @click="setCodes([])">Allow all</button>
            <button type="button" class="ch-link" @click="setCodes(featureCodes.map((f) => f.id))">Allow none</button>
          </span>
        </div>
        <p class="ch-hint">{{ featureCodes.length ? `A code that's off plays "not authorized". ${featureCodes.filter((f) => codesOff.includes(f.id)).length} of ${featureCodes.length} off.` : 'This tenant has no star codes.' }}</p>
        <div class="codes">
          <label v-for="f in featureCodes" :key="f.id" class="ch-check"><input type="checkbox" :checked="!codesOff.includes(f.id)" @change="setCodes($event.target.checked ? codesOff.filter((x) => x !== f.id) : [...codesOff, f.id])"> <code>{{ f.code }}</code> {{ f.name }}</label>
        </div>
      </section>

      <RuleForm v-if="editing" :rule="editing" :choices="choices" :note="editing.id ? '' : newRuleNote" :prepare="giveTag" @close="editing = null" @saved="ruleSaved" />
    </template>
  </div>
</template>

<script setup>
// One extension profile, in sections. Every control saves its own part; the
// server keeps what isn't sent.
import { computed, inject, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { ArrowLeft, Check } from 'lucide-vue-next'
import CallHandling from '@/components/calls/CallHandling.vue'
import InheritedSettings from '@/components/settings/InheritedSettings.vue'
import RuleForm from '@/components/routing/RuleForm.vue'
import { NO_CHOICES, choicesFrom, matchText, problemText, thenText } from '@/components/routing/ruleText'
import { useInheritedSettings } from '@/composables/useInheritedSettings'
import { ringToneError } from '@/utils/ringTone'
import { EVENTS } from '@/services/callHandling'
import { classesOfServiceAPI, extensionProfilesAPI, featureCodesAPI, locationAPI, numbersAPI, routingRulesAPI } from '@/services/api'
import { classChoice, tagList } from './classText'
import { PROFILE_COLOURS } from './extensionProfileText'
import '@/components/calls/calls.css'

const toast = inject('toast', null)
const id = useRoute().params.id
const profile = ref(null)
const loadError = ref('')
const name = ref('')
const ring = ref('')
const tags = ref('')
const classes = ref([])
const featureCodes = ref([])
const numbers = ref([])
const locations = ref([])
const own = ref({}) // the text and choices being typed, until they're saved
const perms = computed(() => profile.value.permissions || {})
const ch = computed(() => profile.value.call_handling || {})
const codesOff = computed(() => perms.value.disabled_feature_codes || [])

const handlingWho = computed(() => {
  const n = (ch.value.locked || []).length
  return n === EVENTS.length ? 'Locked' : n ? 'Partly locked' : 'The extension comes first'
})
const ringWho = computed(() => (ch.value.lock_ring_time ? 'Locked' : ch.value.ring_timeout ? 'Set here, unless the extension has its own' : 'Left to the extension'))

function show(p) {
  profile.value = p
  name.value = p.name
  ring.value = p.call_handling?.ring_timeout ?? ''
  tags.value = (p.tags || []).join(', ')
  own.value = {
    outbound_caller_id_name: p.outbound_caller_id_name, outbound_caller_id_number: p.outbound_caller_id_number,
    emergency_caller_id_number: p.emergency_caller_id_number, location_id: p.location_id || 0, account_code: p.account_code,
    ring_tone: p.ring_tone, call_group: p.call_group, pickup_group: p.pickup_group,
  }
  toneError.value = ''
}
const who = (set) => (set ? 'Set here, unless the extension has its own' : 'Left to the extension')
const placeText = (l) => [l.name, [l.address1, l.city].filter(Boolean).join(', ')].filter(Boolean).join(' – ')
const capital = (s) => s[0].toUpperCase() + s.slice(1)
onMounted(async () => {
  try {
    const [p, c] = await Promise.all([extensionProfilesAPI.get(id), classesOfServiceAPI.list()])
    classes.value = c.data || []
    show(p.data)
  } catch (e) {
    loadError.value = e.data?.error || e.message || "Couldn't load the profile"
    return
  }
  loadRules()
  settings.refresh()
  const [nums, locs] = await Promise.allSettled([numbersAPI.list(), locationAPI.list()])
  if (nums.status === 'fulfilled') numbers.value = (nums.value.data?.data || nums.value.data || []).filter((n) => n.destination_number)
  if (locs.status === 'fulfilled') locations.value = locs.value.data || []
  else toast?.error?.("Couldn't load the locations")
  try {
    const res = await featureCodesAPI.list()
    const list = Array.isArray(res) ? res : res?.data || []
    featureCodes.value = list.filter((f) => f.enabled !== false).sort((a, b) => a.code.localeCompare(b.code))
  } catch (e) {
    toast?.error?.(e.data?.error || "Couldn't load the star codes")
  }
})

// One save at a time, in order, so a later answer never shows an older state.
let queue = Promise.resolve()
function save(change, ev) {
  const box = ev?.target
  queue = queue.then(async () => {
    try {
      show((await extensionProfilesAPI.update(id, change)).data)
      toast?.success?.('Saved')
    } catch (e) {
      toast?.error?.(e.data?.error || e.message || "Couldn't save")
      if (box?.type === 'checkbox') box.checked = !box.checked
      else if (box) box.value = profile.value.class_of_service_id || 0
      show(profile.value)
    }
  })
  return queue
}
const phone = (s) => s.replace(/[\s().-]/g, '')
const saveOwn = (key, clean = (s) => s) => save({ [key]: clean(own.value[key].trim()) })
// Settings the tenant or plan can set too: each saves by itself.
const settings = useInheritedSettings(() => extensionProfilesAPI.settings(id), async (module, key, value) => {
  await queue
  show((await extensionProfilesAPI.update(id, { settings: { [`${module}.${key}`]: value } })).data)
  return extensionProfilesAPI.settings(id)
}, toast)
const pick = (...ids) => ids.map((x) => settings.settings.value.find((s) => `${s.module}.${s.key}` === x)).filter(Boolean)
const transcripts = computed(() => pick('transcription.recording_auto', 'transcription.live_auto'))
const mailbox = computed(() => pick('voicemail.email_notify', 'voicemail.email_attach_audio', 'voicemail.email_delete_after', 'transcription.voicemail_mode'))
const toneError = ref('')
function saveTone() {
  toneError.value = ringToneError(own.value.ring_tone.trim()) || ''
  if (!toneError.value) saveOwn('ring_tone')
}
const recordCodes = computed(() => featureCodes.value.filter((f) => f.function === 'recording.call'))
function setRecordCodes(on) {
  const ids = recordCodes.value.map((f) => f.id)
  const others = codesOff.value.filter((x) => !ids.includes(x))
  setCodes(on ? others : [...others, ...ids])
}
const allow = (key, ev) => save({ permissions: { [key]: ev.target.checked } }, ev)
const setCodes = (off) => save({ permissions: { disabled_feature_codes: off } })
function saveName() {
  if (!name.value.trim()) { name.value = profile.value.name; return }
  save({ name: name.value })
}
const saveRing = () => save({ call_handling: { ring_timeout: ring.value === '' ? null : Number(ring.value) } })
function setLock(when, on, ev) {
  const others = (ch.value.locked || []).filter((x) => x !== when)
  save({ call_handling: { locked: on ? [...others, when] : others } }, ev)
}

// Routing rules are for a profile by a tag: one it has, or that the class of
// service it sets has. A new one gets a tag no other profile has.
const allRules = ref([])
const choices = ref(NO_CHOICES)
const rulesError = ref('')
const editing = ref(null)
const ownTag = ref('')
const rules = computed(() => {
  const have = new Set([...(profile.value.tags || []), ...(classes.value.find((c) => c.id === profile.value.class_of_service_id)?.tags || [])])
  return allRules.value.map((r, i) => ({ ...r, place: i + 1 })).filter((r) => r.tags?.some((t) => have.has(t)))
})
const newRuleNote = computed(() => `This rule is for extensions tagged ${ownTag.value}, which this profile gives its own. It goes last in the table: if a rule above it takes the same numbers, move it up on Routing Rules.`)
async function loadRules() {
  try {
    const res = await routingRulesAPI.list()
    allRules.value = res.data || []
    choices.value = choicesFrom(res)
    rulesError.value = ''
  } catch (e) {
    rulesError.value = e.data?.error || "Couldn't load the routing rules"
  }
}
async function newRule() {
  try {
    const others = ((await extensionProfilesAPI.list()).data || []).filter((p) => p.id !== profile.value.id).flatMap((p) => p.tags || [])
    const mine = profile.value.tags || []
    const taken = new Set([...others, ...choices.value.tags.filter((t) => !mine.includes(t)), ...allRules.value.flatMap((r) => r.tags || []).filter((t) => !mine.includes(t))])
    const base = profile.value.name.toLowerCase().replace(/[^a-z0-9]+/g, '-').slice(0, 24).replace(/^-+|-+$/g, '') || `profile-${profile.value.id}`
    let tag = base
    for (let n = 2; taken.has(tag); n++) tag = `${base}-${n}`
    ownTag.value = tag
    editing.value = { tagsText: tag }
  } catch (e) {
    toast?.error?.(e.data?.error || "Couldn't start a rule")
  }
}
// The profile gets the tag before the rule is there, so the rule is never on
// without anyone it's for.
async function giveTag(rule) {
  const mine = profile.value.tags || []
  if (editing.value.id || !rule.tags.includes(ownTag.value) || mine.includes(ownTag.value)) return
  show((await extensionProfilesAPI.update(id, { tags: [...mine, ownTag.value] })).data)
}
async function ruleSaved() {
  editing.value = null
  toast?.success?.('Rule saved')
  await loadRules()
}
</script>

<style scoped>
.profile-page { max-width: 860px; }
.back { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; color: var(--text-muted); text-decoration: none; }
.back:hover { color: var(--text-primary); }
.back svg { width: 14px; height: 14px; }
.title { display: flex; align-items: center; gap: 12px; margin: 12px 0 4px; }
.title h2 { margin: 0; overflow-wrap: anywhere; }
.mark { display: grid; place-items: center; flex: 0 0 auto; width: 36px; height: 36px; border-radius: 8px; color: #fff; font-weight: 700; }
.lead { margin: 0 0 18px; font-size: 14px; color: var(--text-muted); }
.card { display: flex; flex-direction: column; gap: 10px; margin-bottom: 16px; padding: 18px 20px; border: 1px solid var(--border-color); border-radius: var(--radius-md, 8px); background: #fff; }
.card header { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: baseline; gap: 4px 16px; }
.card h3 { margin: 0; font-size: 16px; }
.card h4 { margin: 0; font-size: 14px; }
.who { font-size: 13px; color: var(--text-muted); }
.pair { display: flex; flex-wrap: wrap; gap: 16px 32px; }
.pair > * { flex: 1 1 240px; }
.field { display: flex; flex-direction: column; gap: 6px; min-width: 0; margin: 0; padding: 0; border: none; font-size: 13px; font-weight: 500; }
.field legend { margin-bottom: 6px; padding: 0; }
.field.narrow { max-width: 220px; }
.unit { display: flex; align-items: center; gap: 8px; font-weight: 400; }
.swatches { display: flex; flex-wrap: wrap; gap: 8px; }
.swatches button { display: grid; place-items: center; width: 32px; height: 32px; padding: 0; border: none; border-radius: 6px; color: #fff; cursor: pointer; }
.swatches button[aria-pressed=true] { box-shadow: 0 0 0 2px #fff, 0 0 0 4px var(--text-primary); }
.swatches svg { width: 16px; height: 16px; }
.under { padding-left: 21px; }
.intro { margin: 6px 0 0; font-size: 13px; line-height: 1.5; color: var(--text-muted); }
.rules { margin: 0; padding: 0; list-style: none; border: 1px solid var(--border-color); border-radius: 6px; }
.rules li { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; padding: 10px 12px; font-size: 13px; }
.rules li + li { border-top: 1px solid var(--border-color); }
.rule { display: flex; flex-direction: column; gap: 2px; min-width: 0; overflow-wrap: anywhere; }
.sub { font-size: 12px; color: var(--text-muted); }
.sub.warn { color: #b45309; }
.add { align-self: flex-start; }
.codes-head { display: flex; justify-content: space-between; align-items: center; margin-top: 8px; }
.codes-head span { display: flex; gap: 12px; }
.codes { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 230px), 1fr)); gap: 8px 16px; }
.codes code { min-width: 36px; font-size: 13px; }
</style>
