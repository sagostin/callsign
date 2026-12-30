<template>
  <div>
    <div class="view-header">
      <div>
        <h2>Dial Plan Viewer</h2>
        <p class="text-muted text-sm intro">Every step your calls go through, in the order the phone system checks them. It's built from your settings, so nothing is changed here: use a step's link to edit it. Enter a number to see the way a call would take. No call is placed.</p>
      </div>
    </div>

    <form class="try-form" @submit.prevent="load(true)">
      <fieldset class="direction">
        <legend class="sr-only">Which calls</legend>
        <label><input type="radio" :value="false" :checked="!incoming" name="dv-dir" @change="turn(false)"> From our phones</label>
        <label><input type="radio" :value="true" :checked="incoming" name="dv-dir" @change="turn(true)"> Coming in</label>
      </fieldset>
      <FormField :label="incoming ? 'Your number' : 'Number, as someone would dial it'" for="dv-number">
        <input id="dv-number" v-model="ask.number" class="input-field code" inputmode="tel" autocomplete="off" :placeholder="incoming ? locale.example : locale.example_dialled">
      </FormField>
      <FormField v-if="incoming" label="Caller's number" for="dv-from" optional>
        <input id="dv-from" v-model="ask.from" class="input-field code" inputmode="tel" autocomplete="off" placeholder="hidden">
      </FormField>
      <FormField v-else label="From extension" for="dv-ext" optional>
        <input id="dv-ext" v-model="ask.extension" class="input-field code" inputmode="numeric" autocomplete="off" placeholder="1001">
      </FormField>
      <FormField label="At" for="dv-at" optional>
        <input id="dv-at" v-model="ask.at" type="datetime-local" class="input-field">
      </FormField>
      <button type="submit" class="btn-primary" :disabled="loading || !ask.number.trim()">{{ loading && walk !== undefined ? 'Checking…' : 'Show the way' }}</button>
      <button v-if="walk" type="button" class="btn-secondary" @click="clear">Clear</button>
    </form>
    <p v-if="error" class="form-error" role="alert">{{ error }} <button v-if="!plans.length" class="btn-link" @click="load(false)">Try again</button></p>

    <section v-if="walk" class="result" :class="walk.outcome" role="status">
      <strong>{{ outcomeTitle }}</strong>
      <p>{{ walk.text }}.</p>
      <ol class="path">
        <template v-for="(l, i) in walk.legs" :key="i">
          <li v-for="(p, j) in l.path" :key="i + '-' + j">
            <button v-if="p.key >= 0" type="button" class="btn-link" @click="goTo(i, p.key)">{{ p.name }}</button><strong v-else>{{ p.name }}</strong>
            <span class="sub-inline">{{ p.text }}</span>
          </li>
        </template>
      </ol>
      <p v-if="walk.unsure?.length" class="warn">This may be wrong: {{ walk.unsure.join(', ') }} can't be worked out without a real call.</p>
    </section>

    <p v-if="loading && !plans.length" class="text-muted text-sm" role="status">Loading…</p>
    <template v-if="plan">
      <div class="bar">
        <div v-if="walk?.legs.length > 1" class="legs" role="group" aria-label="Part of the call">
          <button v-for="(l, i) in walk.legs" :key="i" type="button" class="leg" :class="{ active: i === leg }" :aria-pressed="i === leg" @click="leg = i">{{ i + 1 }}. {{ l.number }}</button>
        </div>
        <span class="spacer"></span>
        <button type="button" class="btn-link" @click="copyXML">Copy all XML</button>
      </div>

      <p v-if="incoming && blocksLifted" class="note">Call blocks are left out for now: someone called an emergency number in the last hour, and emergency services may be calling back.</p>
      <p v-if="!plan.steps.length" class="note">{{ plan.context === 'public' ? 'No numbers are turned on, so no calls come in.' : 'There is nothing in this dial plan.' }}</p>
      <section v-for="g in groups" :key="g.at" class="group">
        <h3><button type="button" class="group-head" :aria-expanded="isOpen(g)" @click="flip(g)">
          <ChevronRight class="chev" :class="{ open: isOpen(g) }" /> {{ g.title }} <span class="count">{{ g.steps.length }}</span>
          <span v-if="walk && g.steps.some((s) => mark(s) === 'yes')" class="tag yes">on the way</span>
        </button></h3>
        <ul v-if="isOpen(g)" class="steps">
          <li v-for="s in g.steps" :id="'step-' + s.key" :key="s.key" :class="walk ? 'is-' + mark(s) : ''">
            <div class="what">
              <strong>{{ s.name }}</strong>
              <span v-if="s.provider" class="tag">provider</span>
              <span v-if="walk && markText(s)" class="tag" :class="mark(s)">{{ markText(s) }}</span>
              <span class="sub">{{ s.match }}</span>
              <span v-if="s.problem" class="sub warn">{{ s.problem }}</span>
              <span v-if="walk && result(s)?.why" class="sub">{{ result(s).why }}</span>
            </div>
            <div class="does">{{ s.does }}</div>
            <div class="actions">
              <router-link v-if="linkOf(s)" :to="linkOf(s)" class="btn-link">{{ editable(s) }}</router-link>
              <button v-if="s.xml" type="button" class="btn-link" :aria-expanded="!!shown[s.key]" @click="shown[s.key] = !shown[s.key]">XML</button>
            </div>
            <pre v-if="shown[s.key] && s.xml">{{ tidy(s.xml) }}</pre>
          </li>
        </ul>
      </section>
      <p v-if="plan.more > 0" class="text-muted text-sm">{{ plan.more }} more numbers aren't listed. Enter one above to see it.</p>
    </template>
  </div>
</template>

<script setup>
import { ref, computed, inject, nextTick, onMounted } from 'vue'
import { ChevronRight } from 'lucide-vue-next'
import { routingAPI } from '@/services/api'
import { useAuth } from '@/services/auth'
import FormField from '@/components/forms/FormField.vue'
import { useLocale } from '@/services/locale'

const locale = useLocale()

const toast = inject('toast', null)
const isProvider = useAuth().permissions.isSystemAdmin()

// Where each kind of step is edited. No page: it follows from a setting.
const KINDS = {
  number_format: { title: 'Number format', to: () => '/admin/settings' },
  block: { title: 'Call blocks', to: () => '/admin/call-block' },
  provider_block: { group: 'block', to: () => '/system/call-blocks', provider: true },
  permission: { title: 'Permissions', to: () => '/admin/classes-of-service' },
  caller_id: { title: 'Caller ID', to: () => '/admin/extensions' },
  language: { title: 'Language', to: () => '/admin/settings' },
  global_plan: { title: "Provider's dial plans", to: () => '/system/global-dial-plans', provider: true },
  feature_code: { title: 'Feature codes and speed dials', to: () => '/admin/feature-codes' },
  speed_dial: { group: 'feature_code', to: () => '/admin/speed-dials' },
  voicemail: { title: 'Voicemail' },
  fax: { title: 'Fax' },
  time_condition: { title: 'Time conditions and call flows', to: (s) => `/admin/time-conditions/${s.id}` },
  call_flow: { group: 'time_condition', to: (s) => `/admin/call-flows/${s.id}` },
  ring_group: { title: 'Ring groups', to: (s) => `/admin/ring-groups/${s.id}` },
  page: { title: 'Paging', to: () => '/admin/paging' },
  bridge: { title: 'Bridges', to: () => '/admin/bridges' },
  conference: { title: 'Conferences', to: (s) => `/admin/conferences/${s.id}` },
  queue: { title: 'Queues', to: (s) => `/admin/queues/${s.id}` },
  ivr: { title: 'Menus', to: (s) => `/admin/ivr/menus/${s.id}` },
  emergency: { title: 'Emergency routes', to: () => '/system/routing', provider: true },
  rule: { title: 'Routing rules', to: (s) => (s.provider ? '/system/routing' : '/admin/routing-rules') },
  extension: { title: 'Extensions', to: (s) => `/admin/extensions/${s.id}` },
  dial_plan: { title: 'Dial plans', to: (s) => (s.provider ? '/system/global-dial-plans' : `/admin/dial-plans/${s.id}`) },
  number: { title: 'Incoming numbers', to: (s) => `/admin/numbers/${s.id}` },
  caller_rule: { group: 'number', to: (s) => `/admin/numbers/${s.id}` },
}
const linkOf = (s) => {
  const k = KINDS[s.kind]
  if (!k?.to || ((s.provider || k.provider) && !isProvider)) return ''
  const to = k.to(s)
  return to.endsWith('/undefined') ? '' : to
}
const editable = (s) => (['number_format', 'language', 'permission', 'caller_id'].includes(s.kind) ? 'Settings' : 'Edit')

const ask = ref({ number: '', extension: '', from: '', at: '' })
const incoming = ref(false)
const loading = ref(false)
const error = ref('')
const plans = ref([])
const walk = ref(null)
const leg = ref(0)
const blocksLifted = ref(false)
const shown = ref({})
const opened = ref({})

let latest = 0
const load = async (withNumber) => {
  const mine = ++latest
  loading.value = true
  error.value = ''
  const a = ask.value
  try {
    const { data } = await routingAPI.plan({
      incoming: incoming.value, number: withNumber ? a.number : '', extension: incoming.value ? '' : a.extension,
      from: incoming.value ? a.from : '', at: a.at ? new Date(a.at).toISOString() : null,
    })
    if (mine !== latest) return
    plans.value = data.plans
    walk.value = data.walk || null
    blocksLifted.value = !!data.blocks_lifted
    leg.value = 0
    shown.value = {}
    opened.value = {}
  } catch (e) {
    if (mine !== latest) return
    walk.value = null
    error.value = e.data?.error || e.message || "The dial plan couldn't be loaded"
  } finally {
    if (mine === latest) loading.value = false
  }
}
onMounted(() => load(false))
const turn = (to) => { incoming.value = to; ask.value.number = ''; plans.value = []; clear() }
const clear = () => { walk.value = null; load(false) }

// The plan the chosen part of the call goes through, or the side picked.
const plan = computed(() => (walk.value?.legs.length
  ? plans.value[walk.value.legs[leg.value].plan]
  : plans.value.find((p) => (p.context === 'public') === incoming.value)))
const groups = computed(() => {
  const out = []
  for (const s of plan.value?.steps || []) {
    const kind = plan.value.context === 'public' ? 'number' : KINDS[s.kind]?.group || s.kind
    if (out[out.length - 1]?.kind !== kind) out.push({ kind, at: s.key, title: KINDS[kind]?.title || kind, steps: [] })
    out[out.length - 1].steps.push(s)
  }
  return out
})

const result = (s) => walk.value?.legs[leg.value]?.results[s.key]
const mark = (s) => result(s)?.result || 'skipped'
const markText = (s) => ({ yes: 'on the way', late: 'too late', unknown: "can't tell", skipped: 'not reached' }[mark(s)] || '')
const isOpen = (g) => opened.value[leg.value + ':' + g.at] ?? (walk.value ? g.steps.some((s) => ['yes', 'late', 'unknown'].includes(mark(s))) : g.steps.length <= 8)
const flip = (g) => { opened.value[leg.value + ':' + g.at] = !isOpen(g) }
const goTo = async (i, key) => {
  leg.value = i
  await nextTick()
  const g = groups.value.find((x) => x.steps.some((s) => s.key === key))
  if (g && !isOpen(g)) flip(g)
  await nextTick()
  document.getElementById('step-' + key)?.scrollIntoView({ block: 'center' })
}
const outcomeTitle = computed(() => ({
  answered: 'Stays inside', out: 'Goes out', refused: 'Refused', none: 'Goes nowhere', unknown: "Can't tell",
}[walk.value.outcome]))

const tidy = (xml) => xml.split('\n').map((l) => l.replace(/^ {6}/, '')).join('\n')
const copyXML = async () => {
  try {
    await navigator.clipboard.writeText(plan.value.steps.map((s) => s.xml).filter(Boolean).join('\n'))
    toast?.success('XML copied')
  } catch {
    toast?.error("The XML couldn't be copied")
  }
}
</script>

<style scoped>
.view-header { margin-bottom: var(--spacing-lg); }
.intro { max-width: 76ch; }
.try-form { display: flex; flex-wrap: wrap; gap: 12px; align-items: flex-end; margin-bottom: 14px; }
.direction { display: flex; flex-direction: column; gap: 6px; border: none; padding: 0; margin: 0 8px 4px 0; font-size: 13px; }
.direction label { display: flex; align-items: center; gap: 6px; cursor: pointer; }
.input-field { box-sizing: border-box; width: 100%; padding: 8px 10px; border: 1px solid var(--border-color); border-radius: 6px; font-size: 14px; background: #fff; }
.input-field:focus { outline: none; border-color: var(--primary-color); box-shadow: 0 0 0 3px rgba(79, 70, 229, .12); }
.code, pre { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.btn-primary, .btn-secondary { padding: 9px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; white-space: nowrap; }
.btn-primary { background: var(--primary-color); color: #fff; border: 1px solid var(--primary-color); }
.btn-primary:disabled { opacity: .5; cursor: not-allowed; }
.btn-secondary { background: #fff; color: var(--text-main); border: 1px solid var(--border-color); }
.btn-link { background: none; border: none; padding: 0; color: var(--primary-color); font-size: 12px; font-weight: 500; cursor: pointer; text-decoration: none; }
.btn-link:hover { text-decoration: underline; }
.form-error { padding: 10px 14px; border-radius: 6px; background: #fef2f2; color: #b91c1c; font-size: 13px; }
.note { padding: 12px 14px; border-radius: 6px; background: #f8fafc; color: var(--text-muted); font-size: 13px; }
.result { padding: 14px 16px; margin-bottom: 18px; border: 1px solid var(--border-color); border-radius: 8px; background: #f8fafc; font-size: 13px; }
.result > p { margin: 4px 0 0; }
.result.answered, .result.out { background: #f0fdf4; border-color: #bbf7d0; }
.result.refused, .result.none { background: #fef2f2; border-color: #fecaca; }
.result.unknown { background: #fffbeb; border-color: #fde68a; }
.path { margin: 10px 0 0; padding-left: 20px; line-height: 1.8; }
.path .btn-link { font-size: 13px; }
.sub-inline { margin-left: 8px; color: var(--text-muted); overflow-wrap: anywhere; }
.bar { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-bottom: 8px; }
.spacer { flex: 1; }
.legs { display: flex; flex-wrap: wrap; gap: 6px; }
.leg { padding: 5px 12px; border: 1px solid var(--border-color); border-radius: 6px; background: #fff; font-size: 12px; cursor: pointer; }
.leg.active { border-color: var(--primary-color); color: var(--primary-color); font-weight: 600; }
.group { border: 1px solid var(--border-color); border-radius: 8px; background: #fff; margin-bottom: 8px; overflow: hidden; }
.group h3 { margin: 0; }
.group-head { display: flex; align-items: center; gap: 8px; width: 100%; padding: 10px 14px; border: none; background: none; font-size: 13px; font-weight: 600; color: var(--text-main); text-align: left; cursor: pointer; }
.chev { width: 14px; height: 14px; transition: transform .15s; }
.chev.open { transform: rotate(90deg); }
.count { font-weight: 400; color: var(--text-muted); }
.steps { list-style: none; margin: 0; padding: 0; }
.steps li { display: grid; grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr) auto; gap: 4px 16px; padding: 10px 14px; border-top: 1px solid var(--border-color); font-size: 13px; }
.steps li.is-yes { background: #f0fdf4; box-shadow: inset 3px 0 0 #16a34a; }
.steps li.is-unknown { background: #fffbeb; }
.steps li.is-no, .steps li.is-skipped, .steps li.is-late { color: var(--text-muted); }
.what, .does { overflow-wrap: anywhere; }
.actions { display: flex; gap: 12px; align-items: flex-start; }
.sub { display: block; margin-top: 2px; font-size: 12px; color: var(--text-muted); }
.warn, .sub.warn { color: #b45309; }
.tag { display: inline-block; margin-left: 6px; padding: 1px 7px; border-radius: 10px; background: #f1f5f9; color: #475569; font-size: 11px; font-weight: 500; }
.tag.yes { background: #dcfce7; color: #166534; }
.tag.unknown { background: #fef3c7; color: #92400e; }
pre { grid-column: 1 / -1; margin: 6px 0 0; padding: 12px; border-radius: 6px; background: #1e1e1e; color: #d4d4d4; font-size: 12px; line-height: 1.5; overflow-x: auto; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; }
@media (max-width: 700px) { .steps li { grid-template-columns: minmax(0, 1fr); } }
</style>
