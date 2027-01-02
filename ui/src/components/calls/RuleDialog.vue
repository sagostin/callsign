<template>
  <CallDialog :title="rule?.id ? 'Change this rule' : 'New rule'" :error="error" :saving="saving" @close="emit('close')" @save="save">
    <section>
      <h4>When</h4>
      <div class="whens">
        <label v-for="e in EVENTS" :key="e.key" class="ch-check"><input v-model="form.events[e.key]" type="checkbox" :disabled="locked.includes(e.key) && !form.events[e.key]"> {{ e.title }}{{ locked.includes(e.key) ? ' (locked)' : '' }}</label>
      </div>
    </section>

    <section>
      <h4>Only if <span class="opt">leave empty for every call; all of them must be true</span></h4>
      <ConditionRow v-for="(c, i) in form.conditions" :key="c.key" v-model="form.conditions[i]" :choices="choices" :profile="profile" :mine="mine" @remove="form.conditions.splice(i, 1)" />
      <button type="button" class="ch-link" @click="form.conditions.push({ key: ++keys, type: 'caller_id', op: 'equals', value: '' })">+ Add a condition</button>
    </section>

    <section>
      <h4>Do <span class="opt">the next step follows when nobody takes the call</span></h4>
      <ol class="steps">
        <li v-for="(s, i) in form.steps" :key="s.key">
          <div class="step-head">
            <span class="n">{{ i + 1 }}</span>
            <select class="input-field ch-input" :value="s.do" :aria-label="`Step ${i + 1}`" @change="setDo(s, $event.target.value)">
              <option v-for="d in doChoices(s)" :key="d.value" :value="d.value">{{ d.label }}</option>
            </select>
            <button type="button" class="ch-icon" :disabled="i === 0" :aria-label="`Move step ${i + 1} up`" @click="move(i, -1)"><ArrowUp /></button>
            <button type="button" class="ch-icon" :disabled="i === form.steps.length - 1" :aria-label="`Move step ${i + 1} down`" @click="move(i, 1)"><ArrowDown /></button>
            <button type="button" class="ch-icon" :disabled="form.steps.length === 1" :aria-label="`Remove step ${i + 1}`" @click="form.steps.splice(i, 1)"><Trash2 /></button>
          </div>
          <div class="step-body">
            <template v-if="s.do === 'ring'">
              <div class="line">
                <label v-for="(label, key) in DEVICES" :key="key" class="ch-check"><input v-model="s.devices" type="checkbox" :value="key"> {{ label }}</label>
              </div>
              <button v-if="!s.devices.length && !s.numbers.length" type="button" class="ch-link start" @click="s.numbers.push(blankNumber())">+ Ring other numbers as well</button>
              <p class="ch-hint">Tick none to ring every phone and app. The extension's own sign-in counts as a desk phone.</p>
            </template>
            <template v-if="s.do === 'numbers' || (s.do === 'ring' && s.numbers.length)">
              <NumberRows v-model="s.numbers" :in-turn="s.in_turn" />
              <label v-if="s.do === 'numbers' && s.numbers.length > 1" class="ch-check"><input v-model="s.in_turn" type="checkbox"> Ring them one after another</label>
            </template>
            <SendTo v-if="s.do === 'send'" v-model="s.to" :label="`Where step ${i + 1} sends the call`" />
            <select v-if="s.do === 'voicemail'" v-model="s.to" class="input-field ch-input" :aria-label="`Mailbox for step ${i + 1}`">
              <option value="">{{ profile ? "The extension's own mailbox" : mine ? 'Your mailbox' : "This extension's mailbox" }}</option>
              <option v-if="s.to && !boxes.some((b) => String(b.value) === s.to)" :value="s.to">{{ s.to }}</option>
              <option v-for="b in boxes" :key="b.value" :value="String(b.value)">{{ b.label }}</option>
            </select>
            <label v-if="s.do === 'voicemail'" class="line">Callers hear
              <select v-model="s.greeting" class="input-field ch-input greeting">
                <option value="">the mailbox's usual greeting</option>
                <option value="standard">the standard greeting</option>
                <option v-if="s.greeting && s.greeting !== 'standard' && !choices.greetings.some((g) => g.value === s.greeting)" :value="s.greeting">{{ loaded ? '(no longer available)' : '…' }}</option>
                <optgroup v-for="g in greetingGroups" :key="g.label" :label="g.label">
                  <option v-for="x in g.items" :key="x.value" :value="x.value">{{ x.name }}</option>
                </optgroup>
              </select>
            </label>
            <label v-if="s.do === 'refuse'" class="line">The caller hears
              <select v-model="s.reason" class="input-field ch-input narrow">
                <option value="busy">busy</option><option value="declined">declined</option><option value="unavailable">unavailable</option>
              </select>
            </label>
            <label v-if="['ring', 'send'].includes(s.do)" class="line">Ring for
              <input v-model.number="s.timeout" type="number" min="5" max="300" class="input-field ch-input secs" :placeholder="s.do === 'ring' ? 'usual' : '30'"> seconds
            </label>
          </div>
        </li>
      </ol>
      <button v-if="form.steps.length < 10" type="button" class="ch-link" @click="form.steps.push(newStep(form.steps.length ? 'voicemail' : 'send'))">+ Then…</button>
    </section>

    <section>
      <label class="name">Name <span class="opt">shown in call records</span>
        <input v-model="form.name" class="input-field ch-input" maxlength="80" :placeholder="ready ? suggested : ''">
      </label>
    </section>
  </CallDialog>
</template>

<script setup>
// Makes or changes a rule of an extension or a profile. The rule is saved
// with steps, whatever kind it was.
import { computed, onMounted, reactive, ref } from 'vue'
import { ArrowDown, ArrowUp, Trash2 } from 'lucide-vue-next'
import CallDialog from './CallDialog.vue'
import ConditionRow from './ConditionRow.vue'
import NumberRows from './NumberRows.vue'
import SendTo from './SendTo.vue'
import { DEVICES, EVENTS, hasEvent, numberRows, numbersToSend, useCallHandlingText } from '@/services/callHandling'
import { useDestinations } from '@/services/destinations'
import { moduleOptionVisible } from '@/services/modules'

const props = defineProps({
  rule: { type: Object, default: null }, // null or without an id: a new one
  when: { type: String, default: 'any_call' },
  profile: { type: Boolean, default: false },
  mine: { type: Boolean, default: false },
  locked: { type: Array, default: () => [] }, // the points its profile decides
  choicesFrom: { type: Function, required: true }, // () => Promise of what conditions can name
  saver: { type: Function, required: true }, // (rule) => Promise
})
const emit = defineEmits(['close'])
const { findType } = useDestinations()
const { summary } = useCallHandlingText()
const boxes = computed(() => findType('voicemail')?.options || [])

let keys = 0
const blankNumber = () => ({ number: '', delay: 0, timeout: 30, confirm: false })
const newStep = (kind, from = {}) => ({
  key: ++keys, do: kind, to: from.to || '', greeting: from.greeting || '', timeout: from.timeout || '', in_turn: !!from.in_turn, reason: from.reason || 'busy',
  devices: (from.devices || []).filter((d) => DEVICES[d]), numbers: numberRows(from.numbers),
})
const r = props.rule
const form = reactive({
  name: r?.name || '',
  events: Object.fromEntries(EVENTS.map((e) => [e.key, r ? hasEvent(r.events, e.key) : e.key === props.when])),
  conditions: JSON.parse(JSON.stringify(r?.conditions || [])).map((c) => ({ ...c, op: c.op || 'equals', key: ++keys })),
  steps: r?.steps?.length ? r.steps.map((s) => newStep(s.do, s)) : [newStep(props.when === 'any_call' ? 'ring' : 'send')],
})

const DO = [
  { value: 'ring', label: 'Ring the phones and apps' },
  { value: 'numbers', label: 'Ring other numbers' },
  { value: 'send', label: 'Send the call to…' },
  { value: 'voicemail', label: 'Voicemail' },
  { value: 'refuse', label: 'Refuse the call' },
  { value: 'end', label: 'End the call' },
]
const onlyComesIn = computed(() => EVENTS.every((e) => form.events[e.key] === (e.key === 'any_call')))
const doChoices = (s) => DO.filter((d) => d.value === s.do ||
  (d.value === 'ring' ? onlyComesIn.value : d.value !== 'voicemail' || moduleOptionVisible('voicemail', s.do)))
function setDo(s, kind) {
  Object.assign(s, newStep(kind), { key: s.key })
  if (kind === 'numbers') s.numbers = [blankNumber()]
}
const move = (i, by) => form.steps.splice(i + by, 0, form.steps.splice(i, 1)[0])

const sending = computed(() => form.steps.map((s) => {
  const out = { do: s.do }
  if (['send', 'voicemail'].includes(s.do) && s.to) out.to = s.to.trim()
  if (s.do === 'voicemail' && s.greeting) out.greeting = s.greeting
  if (['ring', 'send'].includes(s.do) && s.timeout) out.timeout = s.timeout
  if (s.do === 'ring' && s.devices.length) out.devices = s.devices
  if (['ring', 'numbers'].includes(s.do) && s.numbers.length) out.numbers = numbersToSend(s.numbers)
  if (s.do === 'numbers' && s.in_turn) out.in_turn = true
  if (s.do === 'refuse') out.reason = s.reason
  return out
}))
const ready = computed(() => sending.value.every((s) => s.do !== 'send' || s.to))
const suggested = computed(() => summary(sending.value.map((s) => ({
  ...s, greeting_name: s.greeting === 'standard' ? 'the standard greeting' : choices.greetings.find((g) => g.value === s.greeting)?.name,
}))))

const error = ref('')
const saving = ref(false)
async function save() {
  error.value = ''
  if (!EVENTS.some((e) => form.events[e.key])) { error.value = 'Choose when the rule applies'; return }
  saving.value = true
  try {
    await props.saver({
      name: form.name.trim() || suggested.value,
      enabled: r?.enabled ?? true,
      events: { ...form.events },
      conditions: form.conditions.map(({ type, op, value }) => ({ type, op, value })),
      action_type: 'steps',
      steps: sending.value,
    })
    emit('close')
  } catch (e) {
    error.value = e.data?.error || e.message || "Couldn't save the rule"
  } finally {
    saving.value = false
  }
}

// What conditions can name. If it doesn't load, the pickers are empty.
const choices = reactive({ time_conditions: [], number_lists: [], holiday_lists: [], numbers: [], greetings: [] })
const loaded = ref(false)
onMounted(() => props.choicesFrom().then((res) => { Object.assign(choices, res.data); loaded.value = true }).catch(() => {}))
const greetingGroups = computed(() => [
  { label: props.mine ? 'Your greetings' : "This user's greetings", items: choices.greetings.filter((g) => g.own) },
  { label: 'Recordings', items: choices.greetings.filter((g) => !g.own) },
].filter((g) => g.items.length))
</script>

<style scoped>
h4 { margin: 0 0 10px; font-size: 14px; }
.opt { margin-left: 6px; font-size: 12px; font-weight: 400; color: var(--text-muted); }
.whens { display: grid; grid-template-columns: repeat(auto-fill, minmax(190px, 1fr)); gap: 8px; }
.steps { margin: 0 0 6px; padding: 0; list-style: none; }
.steps li { padding: 10px 0; border-top: 1px solid var(--border-color); }
.steps li:first-child { padding-top: 0; border-top: none; }
.step-head { display: flex; align-items: center; gap: 4px; }
.step-head .ch-input { width: 240px; margin-right: auto; }
.step-head .n { flex: 0 0 24px; font-size: 13px; font-weight: 600; color: var(--text-muted); }
.step-body { display: flex; flex-direction: column; gap: 8px; margin: 8px 0 0 28px; }
.step-body:empty { display: none; }
.start { align-self: flex-start; }
.line { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; font-size: 14px; }
label.line { gap: 8px; }
.line .narrow { width: 140px; }
.line .greeting { flex: 0 1 300px; }
.line .secs { width: 84px; }
.name { display: block; font-size: 14px; font-weight: 600; }
.name .ch-input { margin-top: 6px; }
</style>
