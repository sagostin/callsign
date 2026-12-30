// Call handling in words and as form data, shared by the list, the rule
// dialog and "Try a call". The server's side is api/models/call_list.go.
import { useDestinations } from './destinations'

// The points of a call, in the order the list shows them.
export const EVENTS = [
  { key: 'any_call', title: 'A call comes in', short: 'a call comes in' },
  { key: 'on_phone', title: 'On another call', short: 'on another call' },
  { key: 'no_answer', title: 'Nobody answers', short: 'nobody answers' },
  { key: 'offline', title: 'Nothing is signed in', short: 'nothing is signed in' },
  { key: 'dnd', title: 'Do not disturb is on', short: 'do not disturb is on' },
]

// Older rules have one choice for the last two.
export const hasEvent = (events, key) =>
  !!events?.[key] || ((key === 'offline' || key === 'dnd') && !!events?.unavailable)

export const DEVICES = { desk_phone: 'desk phones', softphone: 'softphones', mobile: 'mobile apps' }

// Destinations a call can be sent to by dialling their number.
export const SEND_TYPES = ['extension', 'ring_group', 'queue', 'ivr', 'time_condition', 'call_flow', 'conference', 'bridge', 'external']

const and = (list) => list.length < 2 ? list.join('') : `${list.slice(0, -1).join(', ')} and ${list.at(-1)}`

export function useCallHandlingText() {
  const { destinationState: ds } = useDestinations()

  // What a number is: { type, label } of the tenant's item with it, or null.
  function itemOf(number) {
    for (const type of SEND_TYPES) {
      const t = ds.types.find((x) => x.type === type && x.target === 'entity')
      const o = t?.options.find((x) => String(x.value) === String(number))
      if (o) return { type, label: t.label, name: o.label }
    }
    return null
  }
  function who(number) {
    const it = itemOf(number)
    if (!it) return String(number)
    return it.type === 'extension' ? it.name : `${it.label.toLowerCase().replace('ivr', 'IVR')} ${it.name}`
  }
  const numbers = (list) => and((list || []).map((t) => who(t.number)))

  function stepText(s) {
    const time = s.timeout ? ` for ${s.timeout} s` : ''
    switch (s.do) {
      case 'ring': {
        const kinds = (s.devices || []).map((d) => DEVICES[d]).filter(Boolean)
        const what = s.devices?.length ? (kinds.length ? `Ring only the ${and(kinds)}` : 'Ring none of the devices') : 'Ring the phones and apps'
        return what + (s.numbers?.length ? ` and ${numbers(s.numbers)}` : '') + time
      }
      case 'numbers': return s.numbers?.length ? `Ring ${numbers(s.numbers)}${s.numbers.length > 1 ? (s.in_turn ? ', one after another' : ', together') : ''}${time}` : 'Ring no numbers'
      case 'send': return s.to ? `Send to ${who(s.to)}${time}` : 'Send nowhere'
      case 'voicemail': return (s.to ? `Voicemail of ${who(s.to)}` : 'Voicemail') + (s.greeting_name ? ` with ${s.greeting_name}` : '')
      case 'refuse': return `Refuse: the caller hears ${s.reason || 'unavailable'}`
      case 'end': return 'End the call'
    }
    return s.do
  }
  // A last "end" after other steps goes without saying.
  const stepsText = (steps) => (steps || []).filter((s, i) => s.do !== 'end' || i === 0).map(stepText)

  // The steps as one sentence, which is also a rule's name if it's given none.
  const summary = (steps) => stepsText(steps).map((t, i) => (i ? t[0].toLowerCase() + t.slice(1) : t)).join(', then ').slice(0, 80)

  return { itemOf, who, stepText, stepsText, summary }
}

const DAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun']
export const DAY_CHOICES = DAYS.map((d) => ({ value: d, label: d[0].toUpperCase() + d.slice(1) }))

// "mon-fri,sun" as days, or null if it can't be read.
export function daysOf(text) {
  const out = new Set()
  for (const part of String(text || '').toLowerCase().split(',').map((x) => x.trim()).filter(Boolean)) {
    const [a, b] = part.split('-').map((x) => DAYS.indexOf(x.trim().slice(0, 3)))
    if (a < 0 || b < 0) return null
    for (let i = a; ; i = (i + 1) % 7) {
      out.add(DAYS[i])
      if (b === undefined || i === b) break
    }
  }
  return DAYS.filter((d) => out.has(d))
}

const YES_NO = (yes, no) => [{ value: 'in', label: yes }, { value: 'not_in', label: no }]
const TEXT = [
  { value: 'equals', label: 'is' }, { value: 'not_equals', label: "isn't" },
  { value: 'in', label: 'is one of' }, { value: 'not_in', label: 'is none of' },
  { value: 'starts_with', label: 'starts with' }, { value: 'ends_with', label: 'ends with' },
  { value: 'contains', label: 'contains' }, { value: 'regex', label: 'matches pattern' },
]
// What a rule can check, and how.
export const CONDITIONS = [
  { type: 'caller_id', label: "Caller's number", ops: TEXT },
  { type: 'caller_name', label: "Caller's name", ops: TEXT },
  { type: 'number_list', label: 'Number list', ops: YES_NO('caller is on', "caller isn't on") },
  { type: 'contact', label: 'Contacts', ops: YES_NO('caller is in', "caller isn't in") },
  { type: 'availability', label: 'Availability', ops: [
    { value: 'free', label: 'is free' }, { value: 'not_free', label: "isn't free" }, { value: 'on_call', label: 'is on a call' },
    { value: 'offline', label: "isn't signed in" }, { value: 'dnd', label: 'is on do not disturb' },
    { value: 'away', label: 'is marked as away' }, { value: 'busy', label: 'is marked as busy' },
  ] },
  { type: 'called_number', label: 'Number they called', ops: YES_NO('is', "isn't") },
  { type: 'time_condition', label: 'Time condition', ops: YES_NO('during', 'outside') },
  { type: 'holiday_list', label: 'Holiday', ops: YES_NO('is one in', "isn't one in") },
  { type: 'time_of_day', label: 'Time of day', ops: [{ value: 'between', label: 'between' }, { value: 'not_between', label: 'not between' }] },
  { type: 'day_of_week', label: 'Day', ops: YES_NO('is', "isn't") },
  { type: 'date_range', label: 'Date', ops: [{ value: 'between', label: 'from' }, { value: 'not_between', label: 'not from' }] },
]
export const conditionType = (type) => CONDITIONS.find((c) => c.type === type)

// Outside numbers ask whoever answers to press 1 unless told not to.
export const isOutside = (n) => /^\+?\d{7,}$/.test(String(n || '').trim())
export const numberRows = (list) => (list || []).map((t) => ({
  number: t.number, delay: t.delay || 0, timeout: t.timeout || 30, confirm: t.confirm ?? isOutside(t.number),
}))
export const numbersToSend = (list) => (list || []).filter((t) => String(t.number || '').trim())
  .map((t) => ({ number: String(t.number).trim(), delay: t.delay || 0, timeout: t.timeout || 30, confirm: !!t.confirm }))
