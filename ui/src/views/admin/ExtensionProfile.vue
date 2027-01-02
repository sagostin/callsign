<template>
  <div class="profile-page">
    <router-link to="/admin/extension-profiles" class="back"><ArrowLeft /> Extension profiles</router-link>
    <p v-if="loadError" class="ch-error" role="alert">{{ loadError }}</p>

    <template v-if="profile">
      <div class="title">
        <span class="mark" :style="{ background: profile.color }" aria-hidden="true">{{ profile.name.charAt(0) }}</span>
        <h2>{{ profile.name }}</h2>
      </div>
      <p class="lead">Each part below is set here for every extension with this profile, or left to the extension and the tenant. Rules, for calls and for routing, save in their own windows; the rest with the button at the bottom.</p>

      <section class="card">
        <header><h3>Name and colour</h3></header>
        <p v-if="problems.name" class="ch-error" role="alert">{{ problems.name }}</p>
        <div class="pair">
          <label class="field">Name
            <input v-model="d.name" class="input-field ch-input" maxlength="80" :aria-invalid="!!problems.name">
          </label>
          <fieldset class="field">
            <legend>Colour</legend>
            <div class="swatches">
              <button v-for="(label, c) in PROFILE_COLOURS" :key="c" type="button" :aria-label="label" :title="label" :aria-pressed="d.color === c" :style="{ background: c }" @click="d.color = c">
                <Check v-if="d.color === c" />
              </button>
            </div>
          </fieldset>
        </div>
      </section>

      <section class="card">
        <header><h3>Call handling</h3><span class="who">{{ handlingWho }}</span></header>
        <label class="ch-check"><input type="checkbox" v-model="d.users_edit"> Users may change their own call handling</label>
        <p class="ch-hint under">In the portal and with star codes: forwarding, follow me, ring time and rules. Do not disturb is always theirs.</p>
        <p class="intro">An extension's own rules and settings come first, then these. Lock a part and its extensions follow this profile there: what they have set themselves is kept, but not used.</p>
        <CallHandling profile :api="extensionProfilesAPI" :owner-id="profile.id" :locked="d.locked" @lock="setLock" />
      </section>

      <section class="card">
        <header><h3>Ringing</h3><span class="who">{{ ringWho }}</span></header>
        <label class="field narrow">Ring for
          <span class="unit"><input v-model="d.ring_timeout" type="number" min="5" max="300" class="input-field ch-input" placeholder="Not set" :aria-invalid="!!problems.ring"> seconds</span>
        </label>
        <p v-if="problems.ring" class="ch-error" role="alert">{{ problems.ring }}</p>
        <p class="ch-hint">Then the call goes on to “Nobody answers”. Leave empty to use the tenant's time.</p>
        <label class="ch-check"><input type="checkbox" v-model="d.lock_ring_time"> Lock: extensions can't have a time of their own</label>
      </section>

      <section class="card">
        <header><h3>Audio</h3></header>
        <InheritedSettings hide-groups scope="extension_profile" :settings="pick('call_handling.hold_music', 'call_handling.language')" :busy="saving" @set="settings.set" />
        <label class="field narrow">Ring tone name
          <input v-model="d.ring_tone" class="input-field ch-input" maxlength="40" spellcheck="false" placeholder="Not set" :aria-invalid="!!problems.tone">
        </label>
        <p v-if="problems.tone" class="ch-error" role="alert">{{ problems.tone }}</p>
        <p class="ch-hint">Phones that have a ring set up for this name play it for calls to the extension itself. A ring tone from the number or ring group comes first. {{ who(d.ring_tone) }}.</p>
      </section>

      <section class="card">
        <header><h3>Recording</h3><span class="who">{{ d.recording !== null ? 'Set here' : 'Left to the extension' }}</span></header>
        <label class="field">Record these extensions' calls
          <select class="input-field ch-input" v-model="d.recording">
            <option :value="null">Up to each extension, or the tenant's default</option>
            <option :value="true">Always, every call</option>
            <option :value="false">Never</option>
          </select>
        </label>
        <template v-if="recordCodes.length">
          <label class="ch-check"><input type="checkbox" :checked="recordCodes.some((f) => !d.codes_off.includes(f.id))" @change="setRecordCodes($event.target.checked)"> <span>Record a call themselves by dialling <code>{{ recordCodes.map((f) => f.code).join(', ') }}</code> during it</span></label>
          <p class="ch-hint under">The same switch as this code under Features.</p>
        </template>
        <InheritedSettings v-if="transcripts.length" hide-groups scope="extension_profile" :settings="transcripts" :busy="saving" @set="settings.set" />
      </section>

      <section class="card">
        <header><h3>Voicemail</h3><span class="who">{{ d.voicemail !== null ? 'Set here' : 'Left to the extension' }}</span></header>
        <label class="field">Voicemail
          <select class="input-field ch-input" v-model="d.voicemail">
            <option :value="null">Up to each extension</option>
            <option :value="true">Always on</option>
            <option :value="false">Always off</option>
          </select>
        </label>
        <p v-if="d.voicemail === false" class="ch-hint">Calls nobody answers aren't sent to these extensions' own mailboxes. Messages already there are kept.</p>
        <InheritedSettings hide-groups scope="extension_profile" :settings="mailbox" :busy="saving" @set="settings.set" />
      </section>

      <section class="card">
        <header><h3>Calling out</h3><span class="who">{{ d.class_of_service_id ? 'Set here, unless the extension has its own' : 'Left to the extension' }}</span></header>
        <label class="field">Class of service
          <select class="input-field ch-input" v-model="d.class_of_service_id">
            <option :value="0">Left to the extension</option>
            <option v-for="c in classes" :key="c.id" :value="c.id">{{ classChoice(c) }}</option>
          </select>
        </label>
        <p class="ch-hint">The outside calls these extensions may make. Emergency numbers always work. <router-link to="/admin/classes-of-service">Manage classes of service</router-link></p>
        <label class="field">Tags
          <input v-model="d.tags" class="input-field ch-input" placeholder="sales, floor-2" spellcheck="false">
        </label>
        <p class="ch-hint">Separated by commas. These extensions count as having them in <router-link to="/admin/routing-rules">routing rules</router-link>. API keys go by an extension's own tags only.</p>
        <label class="ch-check"><input type="checkbox" v-model="d.forward_outside"> Forward calls outside the PBX</label>
        <p class="ch-hint under">With forwarding, follow me and rules, to numbers the extension may call.</p>
      </section>

      <section v-if="can('outbound')" class="card">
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
            <button v-if="can('outbound', 'manage')" type="button" class="ch-link" :aria-label="`Edit ${r.name}`" @click="editing = r">Edit</button>
          </li>
        </ul>
        <button v-if="!rulesError && can('outbound', 'manage')" type="button" class="ch-btn add" @click="newRule">Add a rule</button>
      </section>

      <section class="card">
        <header><h3>Caller ID</h3><span class="who">{{ who(d.outbound_caller_id_name || d.outbound_caller_id_number) }}</span></header>
        <p class="ch-hint">What people outside see when these extensions call them.</p>
        <div class="pair">
          <label class="field">Name
            <input v-model="d.outbound_caller_id_name" class="input-field ch-input" maxlength="40" placeholder="Not set">
          </label>
          <label class="field">Number
            <input v-model="d.outbound_caller_id_number" class="input-field ch-input" inputmode="tel" list="profile-numbers" placeholder="Not set">
          </label>
        </div>
        <datalist id="profile-numbers"><option v-for="n in numbers" :key="n.id" :value="n.destination_number">{{ n.description || '' }}</option></datalist>
      </section>

      <section class="card">
        <header><h3>Emergency calls</h3><span class="who">{{ who(d.location_id || d.emergency_caller_id_number) }}</span></header>
        <p class="ch-hint">Set these only if every phone with this profile is in the same place. Responders and the people alerted are told where that is.</p>
        <label class="field">Location
          <select v-model="d.location_id" class="input-field ch-input">
            <option :value="0">Left to the extension, or the default location</option>
            <option v-for="l in locations" :key="l.id" :value="l.id">{{ placeText(l) }}</option>
          </select>
        </label>
        <label class="field">Callback number
          <input v-model="d.emergency_caller_id_number" class="input-field ch-input" inputmode="tel" list="profile-numbers" placeholder="The location's own number">
        </label>
        <p class="ch-hint">Shown on emergency calls so responders can call back. An extension with its own location, or at a site with an address, is somewhere else, so it uses neither of these.</p>
      </section>

      <section class="card">
        <header><h3>Limits</h3><span class="who">{{ who(limitValue(d.max_calls) !== null || limitValue(d.max_phones) !== null || d.allowed_addresses.trim()) }}</span></header>
        <p class="ch-hint">For each extension by itself. 0 is no limit.</p>
        <div class="pair">
          <label class="field">Calls at once
            <input v-model="d.max_calls" type="number" min="0" max="1000" class="input-field ch-input" placeholder="Not set" :aria-invalid="!!problems.limits">
          </label>
          <label class="field">Phones signed in
            <input v-model="d.max_phones" type="number" min="0" max="1000" class="input-field ch-input" placeholder="Not set" :aria-invalid="!!problems.limits">
          </label>
        </div>
        <p v-if="problems.limits" class="ch-error" role="alert">{{ problems.limits }}</p>
        <p class="ch-hint">At its limit of calls an extension is busy to callers and can't call out. Emergency calls always go through. Allow 2 or more for transfers and call waiting.</p>
        <p class="ch-hint">Phones count when they sign in with the extension's SIP password, and any more are refused. The portal and apps don't count.</p>
        <label class="field">Allowed addresses
          <input v-model="d.allowed_addresses" class="input-field ch-input" spellcheck="false" autocapitalize="off" placeholder="Anywhere" :aria-invalid="!!problems.addresses">
        </label>
        <p v-if="problems.addresses" class="ch-error" role="alert">{{ problems.addresses }}</p>
        <p class="ch-hint">Where phones with the SIP password may sign in and call from, such as 203.0.113.7 or 203.0.113.0/24, separated by commas. Anywhere else a phone can't call at all, not even emergency numbers, and saving signs it out. An extension that may be anywhere says “any”. The portal and apps work from everywhere.</p>
      </section>

      <section class="card">
        <header><h3>Billing</h3><span class="who">{{ who(d.account_code) }}</span></header>
        <label class="field">Account code
          <input v-model="d.account_code" class="input-field ch-input" maxlength="40" spellcheck="false" placeholder="Not set">
        </label>
        <p class="ch-hint">Put on these extensions' call records, so a billing system can charge the right account.</p>
      </section>

      <section class="card">
        <header><h3>Features</h3><span class="who">Set here</span></header>
        <label class="ch-check"><input type="checkbox" v-model="d.portal"> Sign in to the user portal</label>
        <label class="ch-check"><input type="checkbox" v-model="d.monitor"> Listen to, whisper on and barge into other extensions' calls</label>
        <h4>Call pickup</h4>
        <div class="pair">
          <label class="field">Pickup groups they are in
            <input v-model="d.call_group" class="input-field ch-input" spellcheck="false" placeholder="Not set">
          </label>
          <label class="field">Groups they pick up from
            <input v-model="d.pickup_group" class="input-field ch-input" spellcheck="false" :placeholder="d.call_group ? 'The same groups' : 'Not set'">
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
        <p class="ch-hint">{{ featureCodes.length ? `A code that's off plays "not authorized". ${featureCodes.filter((f) => d.codes_off.includes(f.id)).length} of ${featureCodes.length} off.` : 'This tenant has no star codes.' }}</p>
        <div class="codes">
          <label v-for="f in featureCodes" :key="f.id" class="ch-check"><input type="checkbox" :checked="!d.codes_off.includes(f.id)" @change="setCodes($event.target.checked ? d.codes_off.filter((x) => x !== f.id) : [...d.codes_off, f.id])"> <code>{{ f.code }}</code> {{ f.name }}</label>
        </div>
      </section>

      <SaveBar :saving="saving" :saved="saved" :dirty="dirty" :error="error" :error-count="tried ? problemCount : 0" @save="submit" @undo="undo" />

      <RuleForm v-if="editing" :rule="editing" :choices="choices" :note="editing.id ? '' : newRuleNote" :prepare="giveTag" @close="editing = null" @saved="ruleSaved" />
    </template>
  </div>
</template>

<script setup>
// One extension profile, in sections, saved together: only what changed is
// sent. Rules have dialogs of their own.
import { computed, inject, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { ArrowLeft, Check } from 'lucide-vue-next'
import CallHandling from '@/components/calls/CallHandling.vue'
import InheritedSettings from '@/components/settings/InheritedSettings.vue'
import SaveBar from '@/components/forms/SaveBar.vue'
import RuleForm from '@/components/routing/RuleForm.vue'
import { NO_CHOICES, choicesFrom, matchText, problemText, thenText } from '@/components/routing/ruleText'
import { useInheritedSettings } from '@/composables/useInheritedSettings'
import { showProblem, useUnsavedChanges } from '@/composables/useForm'
import { ringToneError } from '@/utils/ringTone'
import { EVENTS } from '@/services/callHandling'
import { can } from '@/services/access'
import { classesOfServiceAPI, extensionProfilesAPI, featureCodesAPI, locationAPI, numbersAPI, routingRulesAPI } from '@/services/api'
import { classChoice, tagList } from './classText'
import { PROFILE_COLOURS, addressesOK, limitOK, limitValue } from './extensionProfileText'
import '@/components/calls/calls.css'

const toast = inject('toast', null)
const id = useRoute().params.id
const profile = ref(null)
const loadError = ref('')
const classes = ref([])
const featureCodes = ref([])
const numbers = ref([])
const locations = ref([])
const d = ref({}) // the profile as edited, until it's saved

const handlingWho = computed(() => {
  const n = d.value.locked.length
  return n === EVENTS.length ? 'Locked' : n ? 'Partly locked' : 'The extension comes first'
})
const ringWho = computed(() => (d.value.lock_ring_time ? 'Locked' : d.value.ring_timeout ? 'Set here, unless the extension has its own' : 'Left to the extension'))

const sorted = (list) => [...(list || [])].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0))
function editable(p) {
  const ch = p.call_handling || {}
  const perms = p.permissions || {}
  return {
    name: p.name, color: p.color,
    users_edit: ch.users_edit !== false, locked: sorted(ch.locked), ring_timeout: ch.ring_timeout ?? '', lock_ring_time: !!ch.lock_ring_time,
    recording: perms.recording ?? null, voicemail: perms.voicemail ?? null, forward_outside: perms.forward_outside !== false,
    portal: !!perms.portal, monitor: !!perms.monitor, codes_off: sorted(perms.disabled_feature_codes),
    class_of_service_id: p.class_of_service_id || 0, location_id: p.location_id || 0, tags: (p.tags || []).join(', '),
    outbound_caller_id_name: p.outbound_caller_id_name || '', outbound_caller_id_number: p.outbound_caller_id_number || '',
    emergency_caller_id_number: p.emergency_caller_id_number || '', account_code: p.account_code || '',
    ring_tone: p.ring_tone || '', call_group: p.call_group || '', pickup_group: p.pickup_group || '',
    max_calls: p.max_calls ?? '', max_phones: p.max_phones ?? '',
    allowed_addresses: p.allowed_addresses || '',
  }
}
function show(p) {
  profile.value = p
  d.value = editable(p)
  markClean()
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

// Settings the tenant or plan can set too: sent with the rest.
const settings = useInheritedSettings(() => extensionProfilesAPI.settings(id), null, toast)
const pick = (...ids) => ids.map((x) => settings.settings.value.find((s) => `${s.module}.${s.key}` === x)).filter(Boolean)
const transcripts = computed(() => pick('transcription.recording_auto', 'transcription.live_auto'))
const mailbox = computed(() => pick('voicemail.email_notify', 'voicemail.email_attach_audio', 'voicemail.email_delete_after', 'transcription.voicemail_mode'))

const { dirty, markClean } = useUnsavedChanges(() => ({ ...d.value, settings: settings.dirty.value ? settings.changes() : {} }))
const saving = ref(false)
const saved = ref(false)
const error = ref('')
const tried = ref(false)
const problems = computed(() => {
  const n = d.value.ring_timeout
  return {
    ...(d.value.name?.trim() ? {} : { name: 'Give the profile a name' }),
    ...(n === '' || (Number.isInteger(n) && n >= 5 && n <= 300) ? {} : { ring: 'Use 5 to 300 seconds, or leave it empty.' }),
    ...(limitOK(d.value.max_calls) && limitOK(d.value.max_phones) ? {} : { limits: 'Use whole numbers up to 1000, or leave them empty.' }),
    ...(addressesOK(d.value.allowed_addresses) ? {} : { addresses: 'Use IP addresses or ranges, such as 203.0.113.7 or 203.0.113.0/24.' }),
    ...(ringToneError((d.value.ring_tone || '').trim()) ? { tone: ringToneError(d.value.ring_tone.trim()) } : {}),
  }
})
const problemCount = computed(() => Object.keys(problems.value).length + settings.problems.value)

const phone = (s) => s.replace(/[\s().-]/g, '')
const IN_HANDLING = ['users_edit', 'locked', 'ring_timeout', 'lock_ring_time']
const IN_PERMISSIONS = ['recording', 'voicemail', 'forward_outside', 'portal', 'monitor', 'codes_off']
function changes() {
  const was = editable(profile.value)
  const out = {}
  const put = (group, key, v) => { out[group] = { ...out[group], [key]: v } }
  for (const [key, v] of Object.entries(d.value)) {
    if (JSON.stringify(v) === JSON.stringify(was[key])) continue
    if (IN_HANDLING.includes(key)) put('call_handling', key, v === '' ? null : v)
    else if (IN_PERMISSIONS.includes(key)) put('permissions', key === 'codes_off' ? 'disabled_feature_codes' : key, v)
    else if (key === 'tags') out.tags = tagList(v)
    else if (key.startsWith('max_')) out[key] = limitValue(v)
    else if (key.endsWith('_id')) out[key] = v || null
    else out[key] = key.endsWith('_number') ? phone(v) : v.trim()
  }
  if (settings.dirty.value) out.settings = settings.changes()
  return out
}
async function submit() {
  if (saving.value) return
  error.value = ''
  saved.value = false
  tried.value = true
  if (problemCount.value) return showProblem()
  saving.value = true
  try {
    const p = (await extensionProfilesAPI.update(id, changes())).data
    settings.undo()
    show(p)
    tried.value = false
    saved.value = true
    await settings.refresh()
  } catch (e) {
    error.value = e.data?.error || e.message || "Couldn't save"
  } finally {
    saving.value = false
  }
}
function undo() {
  settings.undo()
  show(profile.value)
  error.value = ''
  saved.value = false
  tried.value = false
}
const recordCodes = computed(() => featureCodes.value.filter((f) => f.function === 'recording.call'))
function setRecordCodes(on) {
  const ids = recordCodes.value.map((f) => f.id)
  const others = d.value.codes_off.filter((x) => !ids.includes(x))
  setCodes(on ? others : [...others, ...ids])
}
const setCodes = (off) => { d.value.codes_off = sorted(off) }
function setLock(when, on) {
  d.value.locked = sorted([...d.value.locked.filter((x) => x !== when), ...(on ? [when] : [])])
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
  if (!can('outbound')) return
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
  const p = (await extensionProfilesAPI.update(id, { tags: [...mine, ownTag.value] })).data
  const edits = { ...d.value, tags: tagList(d.value.tags).includes(ownTag.value) ? d.value.tags : [d.value.tags, ownTag.value].filter(Boolean).join(', ') }
  const changed = dirty.value
  show(p)
  if (changed) d.value = edits // the rest is still unsaved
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
