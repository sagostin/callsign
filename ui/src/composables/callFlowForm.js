// Shared by the Toggles modal and the Call Flow page (same /call-flows record).
import { defaultDestType } from '@/services/modules'

export const defaultCallFlowStates = () => [
  { label: 'Day Mode', dest_type: 'ivr', dest_value: '', sound: '' },
  { label: 'Night Mode', dest_type: defaultDestType('voicemail', 'extension'), dest_value: '', sound: '' },
]

const DIALABLE = /^[0-9*#+]+$/

// Validation messages keyed by field (state destinations as state0, state1…).
// findType comes from useDestinations(): a type whose target is 'none'
// (hang up…) needs no item.
export function callFlowErrors(f, findType) {
  const e = {}
  if (!f.name?.trim()) e.name = 'Enter a name.'
  const ext = (f.extension || '').trim()
  if (!ext) e.extension = 'Enter the number calls to this toggle are sent to.'
  else if (!DIALABLE.test(ext)) e.extension = 'Use digits, * or # only.'
  const fc = (f.feature_code || '').trim()
  if (fc && !DIALABLE.test(fc)) e.feature_code = 'Use digits, * or # only.'
  else if (fc && fc === ext) e.feature_code = 'Must be different from the extension.'
  ;(f.destinations || []).forEach((d, i) => {
    if (!d.dest_type) e[`state${i}`] = 'Choose where calls go in this state.'
    else if (findType(d.dest_type)?.target !== 'none' && !String(d.dest_value ?? '').trim()) {
      e[`state${i}`] = 'Choose where calls go in this state.'
    }
  })
  return e
}
