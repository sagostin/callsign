// A number's caller rules (models.CallerRule) as the screen edits them:
// the callers as lines of text, and hidden callers as a tick box.
import { ringToneError } from '../utils/ringTone'

const HIDDEN = 'anonymous' // models.CallerHidden
let key = 0

export const newRule = () => ({
  key: ++key, name: '', callers: '', hidden: false, destinationType: 'extension', destinationTarget: '', alertInfo: '', priority: '', skill: null,
})

export const rulesFromServer = (rules) => (rules || []).map((r) => ({
  key: ++key,
  name: r.name,
  callers: (r.callers || []).filter((c) => c !== HIDDEN).join('\n'),
  hidden: (r.callers || []).includes(HIDDEN),
  destinationType: r.destination_type,
  destinationTarget: String(r.destination_target || ''),
  alertInfo: r.alert_info || '',
  priority: r.queue_priority || '',
  skill: r.queue_skill_id || null,
}))

const callersOf = (r) => [
  ...r.callers.split(/[\n,;]/).map((c) => c.trim()).filter(Boolean),
  ...(r.hidden ? [HIDDEN] : []),
]

export const rulesToServer = (rules) => rules.map((r) => ({
  name: r.name.trim(),
  callers: callersOf(r),
  destination_type: r.destinationType,
  destination_target: r.destinationTarget,
  alert_info: r.alertInfo.trim(),
  queue_priority: r.priority,
  queue_skill_id: r.skill,
}))

// What is missing from the rules, or ''. The server checks the numbers.
export function rulesError(rules, needsTarget) {
  for (const [i, r] of rules.entries()) {
    const name = r.name.trim()
    if (!name) return `Give caller rule ${i + 1} a name`
    if (!callersOf(r).length) return `Add the callers "${name}" is for`
    if (needsTarget(r.destinationType) && !r.destinationTarget) return `Choose where "${name}" sends its callers`
    const tone = ringToneError(r.alertInfo)
    if (tone) return tone
  }
  return ''
}
