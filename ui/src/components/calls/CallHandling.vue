<template>
  <div class="ch">
    <p v-if="loadError" class="ch-error" role="alert">{{ loadError }}</p>

    <p v-if="readOnly" class="told">Your administrator decides your call handling. Do not disturb is still yours.</p>

    <div v-if="ext" class="switches">
      <label class="ch-check"><input type="checkbox" :checked="ext.do_not_disturb" :disabled="busy" @change="quick({ do_not_disturb: $event.target.checked })"> <strong>Do not disturb</strong></label>
      <div v-if="!readOnly && !isLocked('any_call')" class="forward-all">
        <label class="ch-check"><input v-model="fwd.on" type="checkbox" :disabled="busy"> <strong>Forward everything{{ fwd.on ? ' to' : '' }}</strong></label>
        <template v-if="fwd.on">
          <SendTo v-model="fwd.to" label="Forward everything to" />
        </template>
        <button v-if="(fwd.on ? fwd.to : '') !== savedForward || (fwd.on && !savedForward)" type="button" class="ch-btn primary" :disabled="busy || (fwd.on && !fwd.to)" @click="saveForward">Save</button>
      </div>
    </div>

    <section v-for="e in EVENTS" :key="e.key" class="when">
      <header>
        <h4>{{ e.title }}</h4>
        <div class="head-tools">
          <label v-if="profile" class="ch-check lock"><input type="checkbox" :checked="isLocked(e.key)" :aria-label="`Lock: ${e.title}`" @change="emit('lock', e.key, $event.target.checked, $event)"> Lock</label>
          <span v-else-if="isLocked(e.key)" class="lock"><Lock /> {{ mine ? 'Decided by your administrator' : `Locked by the profile “${locks.profile}”` }}</span>
          <button v-if="canAdd(e.key)" type="button" class="ch-link" @click="editing = { when: e.key }">+ Add a rule</button>
        </div>
      </header>
      <ul>
        <li v-for="row in shown(e.key)" :key="row.key" :class="{ inherited: row.from !== owner, off: row.off || row.unused, fallback: row.fallback }">
          <div class="text">
            <p v-if="row.onlyIf.length" class="only">Only if {{ row.onlyIf.join(', and ') }}</p>
            <p class="steps">
              <template v-for="(s, i) in stepsText(row.steps)" :key="i"><span v-if="i" class="arrow" aria-label="then"> → </span>{{ s }}</template>
              <template v-if="ringsPlainly(row)"> for {{ ringTime }} s</template>
            </p>
            <p v-if="noteOf(row)" class="from">{{ noteOf(row) }}</p>
          </div>
          <div class="tools">
            <template v-if="readOnly" />
            <template v-else-if="row.rule && isLocked(e.key) && !profile">
              <button type="button" class="ch-link" @click="editing = { rule: row.rule }">Change</button>
              <button type="button" class="ch-icon" :disabled="busy" :aria-label="`Delete ${row.rule.name}`" @click="remove(row.rule)"><Trash2 /></button>
            </template>
            <template v-else-if="row.rule">
              <button type="button" class="ch-icon" :disabled="busy || !neighbour(e.key, row, -1)" aria-label="Move up" @click="swap(e.key, row, -1)"><ArrowUp /></button>
              <button type="button" class="ch-icon" :disabled="busy || !neighbour(e.key, row, 1)" aria-label="Move down" @click="swap(e.key, row, 1)"><ArrowDown /></button>
              <input type="checkbox" :checked="row.rule.enabled" :disabled="busy" :aria-label="`${row.rule.name}: on`" title="On or off" @change="toggle(row.rule, $event)">
              <button type="button" class="ch-link" @click="editing = { rule: row.rule }">Change</button>
              <button type="button" class="ch-icon" :disabled="busy" :aria-label="`Delete ${row.rule.name}`" @click="remove(row.rule)"><Trash2 /></button>
            </template>
            <button v-else-if="row.change" type="button" class="ch-link" @click="row.change()">Change</button>
            <router-link v-else-if="row.from === 'profile' && !mine" class="ch-link" :to="`/admin/extension-profiles/${locks.profile_id}`">Profile</router-link>
          </div>
        </li>
        <li v-if="!shown(e.key).length" class="none">{{ !profile ? 'Loading…' : isLocked(e.key) ? 'No rule: the tenant decides.' : 'No rule: the extension or the tenant decides.' }}</li>
      </ul>
      <button v-if="hidden(e.key)" type="button" class="ch-link more" @click="open[e.key] = true">{{ hidden(e.key) }} more, only if the rows above can't take the call</button>
    </section>

    <RuleDialog v-if="editing" :rule="editing.rule" :when="editing.when" :profile="profile" :mine="mine" :locked="profile ? [] : lockedKeys" :choices-from="() => api.getCallChoices(ownerId)" :saver="saveRule" @close="editing = null" />
    <RingingDialog v-if="ringing" :ext="ext" :time-locked="locks.ring_time" :numbers-locked="isLocked('any_call')" :saver="saveFields" @close="ringing = false" />
    <OtherwiseDialog v-if="otherwise" :event="otherwise" :ext="ext" :saver="saveFields" @close="otherwise = null" />
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
// The call handling of an extension, or the part a profile adds: at each
// point of a call, the rows that are tried, top to bottom.
import { computed, inject, reactive, ref, watch } from 'vue'
import { ArrowDown, ArrowUp, Lock, Trash2 } from 'lucide-vue-next'
import RuleDialog from './RuleDialog.vue'
import RingingDialog from './RingingDialog.vue'
import OtherwiseDialog from './OtherwiseDialog.vue'
import SendTo from './SendTo.vue'
import { EVENTS, hasEvent, useCallHandlingText } from '@/services/callHandling'
import './calls.css'

const props = defineProps({
  api: { type: Object, required: true }, // extensionsAPI or extensionProfilesAPI
  ownerId: { type: [Number, String], required: true },
  profile: { type: Boolean, default: false },
  mine: { type: Boolean, default: false }, // the user's own, in the portal
  locked: { type: Array, default: () => [] }, // a profile's locked points
})
const emit = defineEmits(['changed', 'lock'])
const toast = inject('toast', null)
const { stepsText, summary } = useCallHandlingText()

const owner = computed(() => (props.profile ? 'profile' : 'extension'))
const list = ref(null) // GET call-handling, for an extension
const ext = ref(null) // its settings that make rows
const rules = ref([])
const loadError = ref('')
const busy = ref(false)
const open = reactive({})
const editing = ref(null)
const ringing = ref(false)
const otherwise = ref(null)
const fwd = reactive({ on: false, to: '' })
const savedForward = computed(() => (ext.value?.forward_all_enabled ? ext.value.forward_all_destination : ''))
const ringTime = computed(() => list.value?.ring_timeout)
// What the extension's profile keeps from it, and in the portal from its user.
const locks = computed(() => list.value?.locks || { events: {} })
const lockedKeys = computed(() => (props.profile ? props.locked : Object.keys(locks.value.events || {})))
const isLocked = (when) => lockedKeys.value.includes(when)
const readOnly = computed(() => props.mine && locks.value.users_edit === false)
const canAdd = (when) => props.profile || (!!ext.value && !readOnly.value && !isLocked(when))

let latest = 0
async function load() {
  const mine = ++latest
  try {
    if (props.profile) {
      const res = await props.api.listCallRules(props.ownerId)
      if (mine === latest) rules.value = res.data || []
    } else {
      const { data } = await props.api.getCallHandling(props.ownerId)
      if (mine !== latest) return
      list.value = data
      rules.value = data.rules || []
      ext.value = data.settings
      Object.assign(fwd, { on: !!ext.value.forward_all_enabled, to: ext.value.forward_all_destination || '' })
    }
    loadError.value = ''
  } catch (e) {
    if (mine === latest) loadError.value = e.data?.error || e.message || "Couldn't load the call handling"
  }
}
watch(() => props.ownerId, load, { immediate: true })

// The rows of one point of a call: the owner's rules, those that are off
// included, then what the server adds for an extension.
function rowsOf(when) {
  const own = rules.value.filter((r) => hasEvent(r.events, when) && !(r.action_type === 'ring_devices' && when !== 'any_call'))
    .map((r) => ({ key: `r${r.id}`, rule: r, from: owner.value, source: 'rule', name: r.name, onlyIf: r.only_if || [], steps: r.steps, off: !r.enabled, unused: isLocked(when) && !props.profile }))
  const added = (list.value?.rows?.[when] || []).filter((r) => !(r.from === 'extension' && r.source === 'rule'))
    .map((r, i) => ({ key: `s${i}`, ...r, onlyIf: r.only_if || [] }))
  const rows = [...own, ...added]
  // The last setting is where the extension's own choice goes.
  const last = added.at(-1)
  if (last && when === 'any_call') {
    if (ext.value.call_timeout && !locks.value.ring_time && last.source === 'default') Object.assign(last, { from: owner.value, source: 'ring_time' })
    if (!(isLocked(when) && locks.value.ring_time)) for (const r of rows) if (r.source === 'follow_me' || r === last) r.change = () => { ringing.value = true }
  } else if (last && when !== 'dnd' && !isLocked(when)) {
    const mine = rows.find((r) => r.source === 'forward' || r.source === 'no_answer_action')
    ;(mine || last).change = () => { otherwise.value = EVENTS.find((x) => x.key === when) }
  }
  let taken = false
  for (const r of rows) {
    r.fallback = taken
    if (!r.off && !r.unused && !r.onlyIf.length) taken = true
  }
  return rows
}
const table = computed(() => Object.fromEntries(EVENTS.map((e) => [e.key, rowsOf(e.key)])))
// Rows that only matter when those above fail are folded away, except the
// owner's own.
const folded = (r) => r.fallback && !r.rule && !r.change
const shown = (when) => table.value[when].filter((r) => open[when] || !folded(r))
const hidden = (when) => (open[when] ? 0 : table.value[when].filter(folded).length)

const ringsPlainly = (row) => !props.profile && ringTime.value && row.steps?.length === 1 && row.steps[0].do === 'ring' && !row.steps[0].timeout
const own = props.mine ? 'Your setting' : "This extension's setting"
const SOURCES = { forward_all: 'Forward everything', follow_me: 'Follow me', forward: own, no_answer_action: own, ring_time: own }
function rowTitle(row) {
  if (row.source === 'rule') return row.from === 'profile' && !props.profile ? `${row.name} · from ${props.mine ? 'your administrator' : 'its profile'}` : row.name
  if (SOURCES[row.source]) return SOURCES[row.source]
  return row.from === 'tenant' ? (props.mine ? 'The company default' : "The tenant's default") : (props.mine ? 'Standard' : 'Built in')
}

// The line under a row. A name that only repeats the steps is left out.
function noteOf(row) {
  const plain = row.source === 'rule' && row.name === summary(row.steps)
  const title = !plain ? rowTitle(row) : row.from === 'profile' && !props.profile ? `From ${props.mine ? 'your administrator' : 'its profile'}` : ''
  const time = locks.value.ring_time && ringsPlainly(row) && row.source === 'default' && `time set by ${props.mine ? 'your administrator' : 'its profile'}`
  return [title, time, row.unused ? `not used, ${props.mine ? 'your administrator' : 'the profile'} decides` : row.off && 'off', row.fallback && "only if the rows above can't take the call"].filter(Boolean).join(' · ')
}

async function change(what, done) {
  busy.value = true
  try {
    await what()
    if (done) toast?.success?.(done)
    emit('changed')
  } catch (e) {
    toast?.error?.(e.data?.error || e.message || "Couldn't save")
  } finally {
    await load()
    busy.value = false
  }
}
const quick = (fields) => change(() => props.api.update(props.ownerId, fields), 'Saved')
const saveForward = () => quick(fwd.on ? { forward_all_enabled: true, forward_all_destination: fwd.to } : { forward_all_enabled: false })
// The dialogs show their own errors.
async function saveFields(fields) {
  await props.api.update(props.ownerId, fields)
  await load()
  toast?.success?.('Saved')
  emit('changed')
}
async function saveRule(data) {
  const r = editing.value?.rule
  await (r?.id ? props.api.updateCallRule(props.ownerId, r.id, data) : props.api.createCallRule(props.ownerId, data))
  await load()
  toast?.success?.('Rule saved')
  emit('changed')
}
const toggle = (rule, ev) => change(() => props.api.updateCallRule(props.ownerId, rule.id, { enabled: ev.target.checked }))
async function remove(rule) {
  if (await askFirst(`Delete the rule "${rule.name}"?`, 'Delete')) change(() => props.api.deleteCallRule(props.ownerId, rule.id), 'Rule deleted')
}
function neighbour(when, row, by) {
  const own = table.value[when].filter((r) => r.rule)
  return own[own.findIndex((r) => r.key === row.key) + by]?.rule
}
function swap(when, row, by) {
  const other = neighbour(when, row, by)
  const ids = rules.value.map((r) => r.id)
  const from = ids.indexOf(row.rule.id)
  ids.splice(from, 1)
  ids.splice(ids.indexOf(other.id) + (by > 0 ? 1 : 0), 0, row.rule.id)
  change(() => props.api.reorderCallRules(props.ownerId, ids))
}
defineExpose({ load, list, rowTitle })
</script>

<style scoped>
.switches { display: flex; flex-wrap: wrap; align-items: center; gap: 12px 32px; min-height: 38px; padding-bottom: 14px; }
.forward-all { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
.when { padding: 14px 0; border-top: 1px solid var(--border-color); }
.when header { display: flex; justify-content: space-between; align-items: center; }
.told { margin: 0 0 12px; font-size: 14px; color: var(--text-muted); }
.head-tools { display: flex; flex-wrap: wrap; justify-content: flex-end; align-items: center; gap: 4px 16px; min-height: 28px; }
.lock { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; color: var(--text-muted); }
.lock svg { width: 13px; height: 13px; }
.when h4 { margin: 0; font-size: 14px; }
ul { margin: 4px 0 0; padding: 0; list-style: none; }
li { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; padding: 8px 0; }
.text { min-width: 0; }
.text p { margin: 0; }
.only { font-size: 13px; color: #3730a3; }
.steps { font-size: 14px; line-height: 1.5; overflow-wrap: anywhere; }
.arrow { color: var(--text-muted); }
.from { font-size: 12px; color: var(--text-muted); }
.inherited .steps, .inherited .only, .fallback .steps, .off .steps, .off .only, .none { color: var(--text-muted); }
.off .steps { text-decoration: line-through; }
.none { font-size: 13px; }
.tools { display: flex; flex: 0 0 auto; align-items: center; gap: 4px; }
.more { font-weight: 400; text-align: left; white-space: normal; color: var(--text-muted); }
a.ch-link { text-decoration: none; }
@media (max-width: 640px) { li { flex-direction: column; gap: 4px; } }
</style>
