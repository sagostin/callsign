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
            <input id="rr-try" v-model="trial.number" class="input-field code" inputmode="tel" autocomplete="off" placeholder="4155550100">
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

    <Teleport to="body">
      <div v-if="form" class="modal-overlay" @click.self="close">
        <form class="modal-card" role="dialog" aria-modal="true" :aria-label="form.id ? 'Edit routing rule' : 'New routing rule'" @submit.prevent="save">
          <div class="modal-header">
            <h3>{{ form.id ? 'Edit routing rule' : 'New routing rule' }}</h3>
            <button type="button" class="btn-close" aria-label="Close" @click="close">✕</button>
          </div>
          <div class="modal-body">
            <FormField label="Name" for="rr-name" required>
              <input id="rr-name" ref="nameInput" v-model="form.name" class="input-field" placeholder="e.g. Branch office">
            </FormField>
            <FormField label="Description" for="rr-desc" optional>
              <input id="rr-desc" v-model="form.description" class="input-field">
            </FormField>

            <FormField label="Match" for="rr-on" :hint="form.match_on === 'dialled'
              ? 'The digits as typed: 9 for an outside line, or a branch\'s short numbers.'
              : 'What people dial becomes + and the country code first, so 4155550100 is matched as +14155550100.'">
              <select id="rr-on" v-model="form.match_on" class="input-field">
                <option value="e164">The number in international format</option>
                <option value="dialled">Exactly what was dialled</option>
              </select>
            </FormField>
            <div class="mode" role="radiogroup" aria-label="How to match">
              <label><input v-model="mode" type="radio" value="digits"> Prefix and length</label>
              <label><input v-model="mode" type="radio" value="pattern"> Pattern</label>
            </div>
            <div v-if="mode === 'digits'" class="row3">
              <FormField label="Starts with" for="rr-prefix" hint="Empty: any.">
                <input id="rr-prefix" v-model="form.digit_prefix" class="input-field code" inputmode="tel" :placeholder="form.match_on === 'dialled' ? '7' : '+44'">
              </FormField>
              <FormField label="Shortest" for="rr-min" hint="Digits, without the +.">
                <input id="rr-min" v-model.number="form.digit_min" type="number" min="1" max="20" class="input-field">
              </FormField>
              <FormField label="Longest" for="rr-max">
                <input id="rr-max" v-model.number="form.digit_max" type="number" min="1" max="20" class="input-field">
              </FormField>
            </div>
            <FormField v-else label="Pattern" for="rr-pattern" hint="A regular expression. The first (group) is what gets sent.">
              <input id="rr-pattern" v-model="form.dial_string" class="input-field code" placeholder="^7(\d{3})$">
            </FormField>

            <ListMatch v-model:list="form.number_list_id" v-model:not="form.not_on_list" v-model:trunks="form.list_trunks" :lists="lists" :can-pick-trunks="form.action === 'trunk'" />

            <FormField label="Only for extensions tagged" for="rr-tags" optional :hint="tagHint">
              <input id="rr-tags" v-model="form.tagsText" class="input-field" list="rr-tag-list" autocomplete="off" spellcheck="false" placeholder="sales, reception">
              <datalist id="rr-tag-list"><option v-for="t in tags" :key="t" :value="t" /></datalist>
            </FormField>
            <FormField v-if="tagList(form.tagsText).length && form.action !== 'refuse'" label="Everyone else" for="rr-others"
              >
              <select id="rr-others" v-model="others" class="input-field">
                <option value="next">Tries the next rule</option>
                <option value="refused">Is refused</option>
                <option value="code" :disabled="!asksCode">Enters a code</option>
              </select>
            </FormField>
            <FormField v-else-if="asksCode" label="Account code" for="rr-code"
              :hint="others === 'code' ? 'Faxes, broadcasts, callbacks and forwards can\'t enter one, so this rule refuses them.' : ''">
              <select id="rr-code" v-model="others" class="input-field">
                <option value="next">Not needed</option>
                <option value="code">Everyone enters one first</option>
              </select>
            </FormField>
            <CodeKind v-if="others === 'code' && asksCode && form.action !== 'refuse'" v-model:any="form.any_code" v-model:min="form.code_min" v-model:max="form.code_max"
              :right="tagList(form.tagsText).length ? 'One of your account codes with one of these tags' : 'One of your account codes'" />
            <div class="row2">
              <FormField label="When" for="rr-when" :hint="schedules.length ? '' : 'Add a time condition to limit a rule to certain hours.'">
                <select id="rr-when" v-model="when" class="input-field">
                  <option value="always">Always</option>
                  <option value="during" :disabled="!schedules.length">During a time condition</option>
                  <option value="outside" :disabled="!schedules.length">Outside it, holidays included</option>
                </select>
              </FormField>
              <FormField v-if="when !== 'always'" label="Time condition" for="rr-tc" required>
                <select id="rr-tc" v-model.number="form.time_condition_id" class="input-field">
                  <option :value="0" disabled>Pick one…</option>
                  <option v-for="s in schedules" :key="s.id" :value="s.id">{{ s.name }}{{ s.enabled ? '' : ' (off)' }}</option>
                </select>
              </FormField>
            </div>

            <FormField label="Then" for="rr-action" :hint="actionHint">
              <select id="rr-action" v-model="form.action" class="input-field">
                <option value="trunk" :disabled="!trunks.length">Send it to a trunk</option>
                <option value="global" :disabled="!globals.length">Use one of the provider's routes</option>
                <option value="inside">Send it to something of yours</option>
                <option value="refuse">Refuse the call</option>
              </select>
            </FormField>
            <div v-if="form.action === 'trunk'" class="row2">
              <FormField label="Trunk" for="rr-gw" required>
                <select id="rr-gw" v-model.number="form.gateway_id" class="input-field">
                  <option :value="0" disabled>Pick a trunk…</option>
                  <option v-for="t in trunks" :key="t.id" :value="t.id">{{ t.name }}{{ t.enabled ? '' : ' (off)' }}</option>
                </select>
              </FormField>
              <FormField label="If it fails, try" for="rr-gw2" optional>
                <select id="rr-gw2" v-model.number="form.gateway_2_id" class="input-field">
                  <option :value="0">No spare</option>
                  <option v-for="t in trunks" :key="t.id" :value="t.id" :disabled="t.id === form.gateway_id">{{ t.name }}{{ t.enabled ? '' : ' (off)' }}</option>
                </select>
              </FormField>
            </div>
            <FormField v-if="form.action === 'global'" label="Provider's route" for="rr-global" required>
              <select id="rr-global" v-model.number="form.global_route_id" class="input-field">
                <option :value="0" disabled>Pick a route…</option>
                <option v-for="g in globals" :key="g.id" :value="g.id">{{ g.name }}{{ g.enabled ? '' : ' (off)' }}{{ g.needs_code ? ' (asks for a code)' : '' }}</option>
              </select>
            </FormField>
            <div v-if="form.action === 'inside'" class="dest">
              <span class="dest-label">Goes to</span>
              <DestinationPicker v-model:type="form.dest_type" v-model:target="form.dest_target" :allowed-types="INSIDE" label="Where the call goes" />
            </div>
            <template v-if="form.action === 'trunk' || form.action === 'global'">
              <div class="row2">
                <FormField label="Remove first digits" for="rr-strip" hint="The + counts as one.">
                  <input id="rr-strip" v-model.number="form.strip_digits" type="number" min="0" class="input-field">
                </FormField>
                <FormField label="Add in front" for="rr-prepend">
                  <input id="rr-prepend" v-model="form.prepend_digits" class="input-field code" inputmode="tel">
                </FormField>
              </div>
              <div class="row2">
                <FormField label="Caller ID to show" for="rr-cid" hint="A number picked with a feature code for one call still wins.">
                  <select id="rr-cid" v-model="form.caller_id_number" class="input-field">
                    <option value="">The caller's usual one</option>
                    <option v-if="form.caller_id_number && !numbers.includes(form.caller_id_number)" :value="form.caller_id_number" disabled>{{ form.caller_id_number }} (no longer yours)</option>
                    <option v-for="n in numbers" :key="n" :value="n">{{ n }}</option>
                  </select>
                </FormField>
                <FormField v-if="form.caller_id_number" label="Name to show" for="rr-cname" optional>
                  <input id="rr-cname" v-model="form.caller_id_name" class="input-field" maxlength="64" autocomplete="off">
                </FormField>
              </div>
              <FormField label="Call class" for="rr-class" hint="Premium limits the rule to extensions allowed premium calls. The others are worked out from the number.">
                <select id="rr-class" v-model="form.toll_allow" class="input-field">
                  <option value="">Work it out from the number</option>
                  <option v-for="c in classes" :key="c" :value="c">{{ c }}</option>
                </select>
              </FormField>
            </template>
            <label class="checkbox-row"><input v-model="form.enabled" type="checkbox"> <span>Rule is on</span></label>
            <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
          </div>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="close">Cancel</button>
            <button type="submit" class="btn-primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save rule' }}</button>
          </div>
        </form>
      </div>
    </Teleport>
  </div>
</template>

<script setup>
import { ref, computed, inject, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { Plus as PlusIcon, ChevronUp, ChevronDown } from 'lucide-vue-next'
import FormField from '@/components/forms/FormField.vue'
import CodeKind from '@/components/forms/CodeKind.vue'
import ListMatch from '@/components/forms/ListMatch.vue'
import DestinationPicker from '@/components/common/DestinationPicker.vue'
import { routingRulesAPI } from '@/services/api'

const toast = inject('toast', null)
const rules = ref([])
const trunks = ref([])
const globals = ref([])
const classes = ref([])
const tags = ref([])
const schedules = ref([])
const numbers = ref([])
const lists = ref([])
const INSIDE = ['extension', 'ring_group', 'queue', 'ivr', 'time_condition', 'call_flow', 'conference', 'bridge', 'voicemail', 'fax_box']
const tagList = (text) => (text || '').split(',').map((t) => t.trim()).filter(Boolean)
const loading = ref(true)
const loadError = ref('')
const busyId = ref(null)
const moving = ref(false)

const load = async () => {
  try {
    const res = await routingRulesAPI.list()
    rules.value = res.data || []
    trunks.value = res._meta?.trunks || []
    globals.value = res._meta?.global_routes || []
    classes.value = res._meta?.classes || []
    tags.value = res._meta?.tags || []
    schedules.value = res._meta?.schedules || []
    numbers.value = res._meta?.numbers || []
    lists.value = (res._meta?.lists || []).map((l) => ({ ...l, owned: !!l.owned }))
    loadError.value = ''
  } catch (e) {
    loadError.value = e.message || "The routing rules couldn't be loaded."
  } finally {
    loading.value = false
  }
}

const nameOf = (list, id) => list.find((x) => x.id === id)?.name
const matchText = (r) => {
  if (r.dial_string) return r.dial_string
  const len = r.digit_min === r.digit_max ? `${r.digit_min}` : `${r.digit_min}–${r.digit_max}`
  return r.digit_prefix ? `${r.digit_prefix}… (${len} digits)` : `any ${len} digits`
}
const thenText = (r) => {
  if (r.action === 'refuse') return 'Refuse the call'
  if (r.action === 'inside') return `Send to ${r.destination}`
  if (r.action === 'global') return `Provider's route ${nameOf(globals.value, r.global_route_id) || '(unavailable)'}`
  const spare = r.gateway_2_id ? `, then ${nameOf(trunks.value, r.gateway_2_id) || '(unavailable)'}` : ''
  if (r.list_trunks) return `The list's trunks, or ${nameOf(trunks.value, r.gateway_id) || '(unavailable)'}${spare}`
  return `Trunk ${nameOf(trunks.value, r.gateway_id) || '(unavailable)'}${spare}`
}
const changeText = (r) => [r.strip_digits ? `remove ${r.strip_digits}` : '', r.prepend_digits ? `add ${r.prepend_digits}` : ''].filter(Boolean).join(', ')
const problemText = (p) => p.replace('to this tenant', 'to you any more')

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
  if (!confirm(`Delete the rule "${r.name}"? Calls it matched go to the next rule that matches them.`)) return
  try {
    await routingRulesAPI.delete(r.id)
    toast?.success('Rule deleted')
    await load()
  } catch (e) {
    toast?.error(e.message, "The rule couldn't be deleted")
  }
}

// The form
const form = ref(null)
const mode = ref('digits')
const saving = ref(false)
const formError = ref('')
const when = ref('always')
const nameInput = ref(null)
const others = ref('next') // what callers without the tags do
const asksCode = computed(() => form.value?.action === 'trunk' || form.value?.action === 'global')

const actionHint = computed(() => ({
  trunk: 'Any number this rule matches can go out on the trunk.',
  global: "The call follows that route's own numbers, changes and restrictions. If the route doesn't take the number, the next rule is tried.",
  inside: "The call stays with you instead of going out. Faxes, broadcasts, callbacks and forwards skip this rule.",
  refuse: 'The caller hears that the call isn\'t allowed.',
}[form.value?.action]))

const tagHint = computed(() => (tags.value.length ? `Commas between tags; any one will do. In use: ${tags.value.join(', ')}.` : 'Commas between tags; any one will do. Give tags to an extension, an extension profile or a class of service.'))

const open = async (f) => {
  formError.value = ''
  when.value = !f.time_condition_id ? 'always' : f.outside_hours ? 'outside' : 'during'
  others.value = f.needs_code ? 'code' : f.others_refused ? 'refused' : 'next'
  mode.value = f.dial_string ? 'pattern' : 'digits'
  form.value = f
  await nextTick()
  nameInput.value?.focus()
}
const openNew = () => open({
  name: '', description: '', match_on: 'e164', digit_prefix: '', digit_min: 7, digit_max: 15, dial_string: '',
  action: trunks.value.length ? 'trunk' : globals.value.length ? 'global' : 'refuse',
  gateway_id: trunks.value.length === 1 ? trunks.value[0].id : 0, gateway_2_id: 0, global_route_id: 0,
  strip_digits: 0, prepend_digits: '', toll_allow: '', enabled: true,
  tagsText: '', others_refused: false, time_condition_id: 0, caller_id_number: '', caller_id_name: '', dest_type: '', dest_target: '', number_list_id: 0, not_on_list: false, list_trunks: false,
})
const openEdit = (r) => open({
  ...r, match_on: r.match_on || 'e164', action: r.action || 'trunk', gateway_2_id: r.gateway_2_id || 0, global_route_id: r.global_route_id || 0,
  tagsText: (r.tags || []).join(', '), time_condition_id: r.time_condition_id || 0, number_list_id: r.number_list_id === 0 ? -1 : r.number_list_id || 0, // 0: the list is gone
})
const close = () => { if (!saving.value) form.value = null }
const onKey = (e) => { if (e.key === 'Escape' && form.value) close() }
onMounted(() => { load(); window.addEventListener('keydown', onKey) })
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

const save = async () => {
  const f = form.value
  const digits = mode.value === 'digits'
  saving.value = true
  formError.value = ''
  try {
    const data = {
      name: f.name, description: f.description, match_on: f.match_on, action: f.action, enabled: !!f.enabled, toll_allow: f.toll_allow,
      digit_prefix: digits ? f.digit_prefix : '', digit_min: Number(f.digit_min) || 0, digit_max: Number(f.digit_max) || 0,
      dial_string: digits ? '' : f.dial_string, strip_digits: Number(f.strip_digits) || 0, prepend_digits: f.prepend_digits,
      gateway_id: Number(f.gateway_id) || 0, gateway_2_id: Number(f.gateway_2_id) || null, global_route_id: Number(f.global_route_id) || null,
      tags: tagList(f.tagsText), others_refused: others.value === 'refused', needs_code: others.value === 'code' && asksCode.value,
      any_code: !!f.any_code, code_min: Number(f.code_min) || 0, code_max: Number(f.code_max) || 0,
      time_condition_id: when.value === 'always' ? null : Number(f.time_condition_id) || null, outside_hours: when.value === 'outside',
      number_list_id: f.number_list_id || null, not_on_list: !!f.not_on_list, list_trunks: !!f.list_trunks,
      caller_id_number: f.caller_id_number, caller_id_name: f.caller_id_name, dest_type: f.dest_type, dest_target: String(f.dest_target || ''),
    }
    if (f.number_list_id < 0) throw new Error('Pick a number list')
    if (when.value !== 'always' && !data.time_condition_id) throw new Error('Pick a time condition')
    if (!digits && !f.dial_string.trim()) throw new Error('Enter a pattern')
    if (f.id) await routingRulesAPI.update(f.id, data)
    else await routingRulesAPI.create(data)
    form.value = null
    toast?.success('Rule saved')
    await load()
  } catch (e) {
    formError.value = e.data?.error || e.message || "The rule couldn't be saved"
  } finally {
    saving.value = false
  }
}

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
.actions .btn-link + .btn-link { margin-left: 6px; }
.btn-close { background: none; border: none; font-size: 14px; cursor: pointer; color: var(--text-muted); }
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
.dest { display: flex; flex-direction: column; gap: 6px; }
.dest-label { font-size: 13px; font-weight: 500; }
.mode { display: flex; gap: 16px; font-size: 13px; }
.row2 { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.row3 { display: grid; grid-template-columns: 2fr 1fr 1fr; gap: 12px; }
.checkbox-row { display: flex; gap: 8px; align-items: center; font-size: 13px; }
.modal-overlay { position: fixed; inset: 0; background: rgba(0, 0, 0, .5); display: flex; align-items: center; justify-content: center; z-index: 2000; padding: 16px; }
.modal-card { background: #fff; border-radius: 8px; width: 620px; max-width: 100%; max-height: 90vh; overflow-y: auto; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 18px 22px 12px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; }
.modal-body { padding: 16px 22px; display: flex; flex-direction: column; gap: 12px; }
.modal-actions { display: flex; justify-content: flex-end; gap: 8px; padding: 14px 22px; border-top: 1px solid var(--border-color); }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
@media (max-width: 640px) { .try-form, .row2, .row3 { grid-template-columns: 1fr; } .view-header { flex-direction: column; } }
</style>
