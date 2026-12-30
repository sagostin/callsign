<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Routing Rules</h2>
        <p class="text-muted text-sm intro">Where your outside calls go. Rules are tried top to bottom and the first match decides. A number none of them match uses your provider's routes. A rule can ask for an <router-link to="/admin/account-codes">account code</router-link> first. Emergency calls always use your provider's routes, and your own extensions, menus and feature codes come first.</p>
      </div>
      <button class="btn-primary" @click="openNew"><PlusIcon class="btn-icon" /> New Rule</button>
    </div>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }} <button class="btn-link" @click="load">Try again</button></p>
    <p v-else-if="loading" class="text-muted text-sm" role="status">Loading…</p>
    <template v-else>
      <p v-if="!trunks.length && !globals.length" class="note">Your provider hasn't given you a trunk or route to pick yet, so for now a rule can only refuse calls or send them to something of yours.</p>

      <p v-if="!rules.length" class="note plain">No rules yet. All outside calls use your provider's routes.</p>
      <div v-else class="table-wrap">
        <table class="rules">
          <thead><tr><th>Order</th><th>Rule</th><th>When</th><th>Then</th><th>Status</th><th><span class="sr-only">Actions</span></th></tr></thead>
          <tbody>
            <tr v-for="(r, i) in rules" :key="r.id" :class="{ off: !r.enabled }">
              <td class="order">
                <span>{{ i + 1 }}</span>
                <button class="btn-move" :disabled="i === 0 || moving" :aria-label="`Move ${r.name} up`" @click="move(i, -1)"><ChevronUp /></button>
                <button class="btn-move" :disabled="i === rules.length - 1 || moving" :aria-label="`Move ${r.name} down`" @click="move(i, 1)"><ChevronDown /></button>
              </td>
              <td><strong>{{ r.name }}</strong><span v-if="r.description" class="sub">{{ r.description }}</span></td>
              <td><code>{{ matchText(r) }}</code><span class="sub">{{ r.match_on === 'dialled' ? 'as dialled' : 'international format' }}</span>
                <span v-if="r.number_list_id != null" class="sub">{{ r.not_on_list ? 'Not on' : 'On' }} the list {{ nameOf(lists, r.number_list_id) || '(unavailable)' }}</span>
                <span v-if="r.tags?.length" class="sub">From {{ r.tags.join(' or ') }}{{ r.needs_code ? (r.any_code ? '; others enter any code, for the call record' : '; others enter a code with the tag') : r.others_refused ? '; others refused' : '' }}</span>
                <span v-else-if="r.needs_code" class="sub">Everyone enters {{ r.any_code ? 'any code, for the call record' : 'an account code' }}</span>
                <span v-if="r.time_condition_id" class="sub">{{ r.outside_hours ? 'Outside' : 'During' }} {{ nameOf(schedules, r.time_condition_id) || 'a deleted time condition' }}</span>
              </td>
              <td>
                {{ thenText(r) }}
                <span v-if="changeText(r)" class="sub">{{ changeText(r) }}</span>
                <span v-if="r.caller_id_number" class="sub">shows {{ r.caller_id_number }}{{ r.caller_id_name ? ` (${r.caller_id_name})` : '' }}</span>
                <span v-if="r.caller_id_gone" class="sub warn">You no longer have {{ r.caller_id_number }}, so calls show the caller's usual number.</span>
                <span v-if="r.enabled && r.problem" class="sub warn">Calls skip this rule: {{ problemText(r.problem) }}.</span>
              </td>
              <td>
                <button class="status-badge" :class="r.enabled ? 'on' : 'off'" role="switch" :aria-checked="r.enabled" :aria-label="r.name"
                  :disabled="busyId === r.id" @click="toggle(r)">{{ r.enabled ? 'On' : 'Off' }}</button>
              </td>
              <td class="actions">
                <button class="btn-link" @click="openEdit(r)">Edit</button>
                <button class="btn-link danger" @click="remove(r)">Delete</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <section class="try">
        <h3>Try a number</h3>
        <p class="text-muted text-sm">See which rule a call would take. No call is placed.</p>
        <form class="try-form" @submit.prevent="tryNumber">
          <FormField label="Number, as someone would dial it" for="rr-try">
            <input id="rr-try" v-model="trial.number" class="input-field code" inputmode="tel" autocomplete="off" :placeholder="locale.example_dialled">
          </FormField>
          <FormField label="From extension" for="rr-ext" optional>
            <input id="rr-ext" v-model="trial.extension" class="input-field code" inputmode="numeric" autocomplete="off" placeholder="1001">
          </FormField>
          <FormField v-if="schedules.length" label="At" for="rr-at" optional>
            <input id="rr-at" v-model="trial.at" type="datetime-local" class="input-field">
          </FormField>
          <button type="submit" class="btn-secondary" :disabled="trying || !trial.number.trim()">{{ trying ? 'Checking…' : 'Try it' }}</button>
        </form>
        <p v-if="tryError" class="form-error" role="alert">{{ tryError }}</p>
        <div v-if="result" class="result" :class="result.outcome" role="status">
          <strong>{{ resultTitle }}</strong>
          <p v-for="line in resultLines" :key="line">{{ line }}</p>
          <ol v-if="result.steps.length" class="steps">
            <li v-for="(s, i) in result.steps" :key="i" :class="{ hit: s.result === 'match' }">
              {{ s.rule }} <span class="who">{{ s.global ? 'provider' : 'yours' }}</span> {{ stepText(s.result) }}
            </li>
          </ol>
        </div>
      </section>
    </template>

    <RuleForm v-if="form" :rule="form" :choices="choices" @close="form = null" @saved="saved" />
  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, computed, inject, onMounted } from 'vue'
import { Plus as PlusIcon, ChevronUp, ChevronDown } from 'lucide-vue-next'
import FormField from '@/components/forms/FormField.vue'
import RuleForm from '@/components/routing/RuleForm.vue'
import { NO_CHOICES, changeText, choicesFrom, matchText, nameOf, problemText, thenText as describeThen } from '@/components/routing/ruleText'
import { routingRulesAPI } from '@/services/api'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const toast = inject('toast', null)
const rules = ref([])
const choices = ref(NO_CHOICES)
const trunks = computed(() => choices.value.trunks)
const globals = computed(() => choices.value.globals)
const schedules = computed(() => choices.value.schedules)
const lists = computed(() => choices.value.lists)
const loading = ref(true)
const loadError = ref('')
const busyId = ref(null)
const moving = ref(false)

const load = async () => {
  try {
    const res = await routingRulesAPI.list()
    rules.value = res.data || []
    choices.value = choicesFrom(res)
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The routing rules couldn't be loaded."
  } finally {
    loading.value = false
  }
}

const thenText = (r) => describeThen(r, choices.value)

const toggle = async (r) => {
  busyId.value = r.id
  try {
    await routingRulesAPI.setEnabled(r.id, !r.enabled)
    await load()
  } catch (e) {
    toast?.error(e.message, "The rule couldn't be changed")
  } finally {
    busyId.value = null
  }
}

const move = async (i, by) => {
  const next = [...rules.value]
  next.splice(i + by, 0, next.splice(i, 1)[0])
  rules.value = next
  moving.value = true
  try {
    await routingRulesAPI.reorder(next.map((r) => r.id))
  } catch (e) {
    toast?.error(e.message, "The order couldn't be saved")
    await load()
  } finally {
    moving.value = false
  }
}

const remove = async (r) => {
  if (!(await askFirst(`Delete the rule "${r.name}"? Calls it matched go to the next rule that matches them.`, 'Delete'))) return
  try {
    await routingRulesAPI.delete(r.id)
    toast?.success('Rule deleted')
    await load()
  } catch (e) {
    toast?.error(e.message, "The rule couldn't be deleted")
  }
}

// The form: a new rule, or the one being changed
const form = ref(null)
const openNew = () => { form.value = {} }
const openEdit = (r) => { form.value = r }
const saved = async () => {
  form.value = null
  toast?.success('Rule saved')
  await load()
}
onMounted(load)

// Try a number
const trial = ref({ number: '', extension: '', at: '' })
const trying = ref(false)
const tryError = ref('')
const result = ref(null)
const tryNumber = async () => {
  trying.value = true
  tryError.value = ''
  result.value = null
  try {
    result.value = (await routingRulesAPI.test({ ...trial.value, at: trial.value.at ? new Date(trial.value.at).toISOString() : null })).data
  } catch (e) {
    tryError.value = e.data?.error || e.message || "The number couldn't be checked"
  } finally {
    trying.value = false
  }
}
const resultTitle = computed(() => ({
  sent: result.value.emergency ? 'Emergency call: goes out' : 'Goes out',
  code: 'Asks for an account code',
  refused: 'Refused',
  inside: 'Stays inside',
  no_route: 'Goes nowhere',
}[result.value.outcome]))
const resultLines = computed(() => {
  const r = result.value
  const out = []
  if (r.number !== r.dialled) out.push(`${r.dialled} is ${r.number}.`)
  if (r.outcome === 'code') out.push(`${r.reason}.`)
  if (r.outcome === 'sent' || r.outcome === 'code') {
    out.push(`${r.global ? "Your provider's route" : 'Your rule'} ${r.rule} takes it${r.via ? `, through your provider's route ${r.via}` : ''}, and sends ${r.sent}${r.trunks?.length ? ` on ${r.trunks.join(', then ')}` : ''}.`)
    if (r.list) out.push(`It ${r.off_list ? "isn't" : 'is'} on the list ${r.list}.`)
    if (r.caller_id) out.push(`It shows ${r.caller_id}.`)
  } else if (r.outcome === 'inside' && r.rule) {
    out.push(`Your rule ${r.rule} sends it to ${r.reason}.`)
  } else if (r.reason) {
    out.push(`${r.reason}${r.outcome === 'refused' && r.rule ? ` (${r.rule})` : ''}.`)
  }
  return out
})
const stepText = (s) => (s === 'match' ? 'matches' : s === 'no match' ? "doesn't match" : problemText(s))
</script>

<style scoped>
.view-header { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: var(--spacing-lg); }
.intro { max-width: 72ch; }
.btn-primary, .btn-secondary { display: inline-flex; align-items: center; gap: 6px; flex-shrink: 0; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; white-space: nowrap; }
.btn-primary { background: var(--primary-color); color: #fff; border: none; }
.btn-secondary { background: #fff; color: var(--text-main); border: 1px solid var(--border-color); }
.btn-primary:disabled, .btn-secondary:disabled { opacity: .5; cursor: not-allowed; }
.btn-icon { width: 14px; height: 14px; }
.btn-link { background: none; border: none; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; }
.btn-link.danger { color: #dc2626; }
.actions .btn-link { padding: 4px 0; }
.actions .btn-link + .btn-link { margin-left: 12px; }
.note { padding: 12px 14px; border-radius: 8px; font-size: 13px; background: #fffbeb; color: #92400e; margin: 0 0 12px; }
.note.plain { background: #f8fafc; color: var(--text-muted); }
.table-wrap { overflow-x: auto; border: 1px solid var(--border-color); border-radius: 8px; background: #fff; }
.rules { width: 100%; border-collapse: collapse; }
.rules th { text-align: left; font-size: 11px; text-transform: uppercase; letter-spacing: .04em; color: var(--text-muted); padding: 8px 12px; border-bottom: 1px solid var(--border-color); }
.rules td { padding: 10px 12px; border-bottom: 1px solid var(--border-color); vertical-align: top; font-size: 13px; }
.rules tr:last-child td { border-bottom: none; }
.rules tr.off td:not(.actions) { color: var(--text-muted); }
.order { white-space: nowrap; }
.order span { display: inline-block; min-width: 18px; }
.btn-move { background: none; border: none; padding: 2px; cursor: pointer; color: var(--text-muted); vertical-align: middle; }
.btn-move svg { width: 16px; height: 16px; display: block; }
.btn-move:disabled { opacity: .25; cursor: default; }
.actions { white-space: nowrap; text-align: right; }
.sub { display: block; font-size: 12px; color: var(--text-muted); }
.sub.warn { color: #b45309; }
code { overflow-wrap: anywhere; }
.status-badge { border: none; padding: 4px 12px; border-radius: 4px; font-size: 12px; font-weight: 600; cursor: pointer; }
.status-badge.on { background: #dcfce7; color: #15803d; }
.status-badge.off { background: #f1f5f9; color: #64748b; }
.form-error { color: #b91c1c; font-size: 13px; }
.try { margin-top: 28px; }
.try h3 { margin: 0 0 4px; }
.try-form { display: grid; grid-template-columns: minmax(200px, 300px) 180px auto auto; gap: 12px; align-items: end; justify-content: start; margin-top: 12px; }
.result { margin-top: 14px; padding: 14px 16px; border-radius: 8px; border: 1px solid var(--border-color); background: #f8fafc; font-size: 13px; max-width: 720px; }
.result p { margin: 4px 0 0; }
.result.sent { background: #f0fdf4; border-color: #bbf7d0; }
.result.code { background: #fffbeb; border-color: #fde68a; }
.result.refused, .result.no_route { background: #fef2f2; border-color: #fecaca; }
.steps { margin: 10px 0 0; padding-left: 20px; color: var(--text-muted); }
.steps .hit { color: var(--text-main); font-weight: 600; }
.who { font-size: 11px; font-weight: 500; color: var(--text-muted); }
.input-field { width: 100%; box-sizing: border-box; padding: 9px 11px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 14px; background: #fff; }
.input-field.code { font-family: ui-monospace, monospace; }
.input-field:focus { outline: none; border-color: var(--primary-color); box-shadow: 0 0 0 3px rgba(79, 70, 229, .12); }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
@media (max-width: 640px) { .try-form { grid-template-columns: 1fr; } .view-header { flex-direction: column; } }
</style>
