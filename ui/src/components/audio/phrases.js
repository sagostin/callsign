// What a phrase is made of (api/models/phrase.go).

export const PIECES = [
  { type: 'text', label: 'Text', make: () => ({ text: '', voice: '' }) },
  { type: 'sound', label: 'Recording', make: () => ({ sound: '' }) },
  { type: 'value', label: 'Value', make: () => ({ value: '${caller_input}', format: 'digits' }) },
  { type: 'pause', label: 'Pause', make: () => ({ ms: 500 }) },
]

// Values a call fills in, and how each is usually read. Where one isn't
// known, the piece is left out.
export const VALUES = [
  { value: '${caller_input}', label: 'What the caller entered', where: 'menus', format: 'digits' },
  { value: '${caller_id}', label: "The caller's number", format: 'digits' },
  { value: '${queue_position}', label: 'Place in line', where: 'queues', format: 'number' },
  { value: '${queue_wait}', label: 'Estimated wait, in minutes', where: 'queues', format: 'number' },
  { value: '${now}', label: 'The date and time now', format: 'time' },
]

export const FORMATS = [
  { value: 'digits', label: 'Digit by digit (1-2-3)' },
  { value: 'number', label: 'As a number (one hundred twenty-three)' },
  { value: 'spelled', label: 'Letters and digits (A-B-1-2)' },
  { value: 'currency', label: 'As money (12.50)' },
  { value: 'date', label: 'As a date' },
  { value: 'time', label: 'As a time of day' },
  { value: 'datetime', label: 'As a date and time' },
]

// A phrase in a line: “You are caller” · place in line · “in line”
export function describePieces(pieces, soundName) {
  return (pieces || []).map((p) => {
    if (p.type === 'text') return `“${p.text}”`
    if (p.type === 'sound') return soundName(p.sound)
    if (p.type === 'pause') return `${p.ms / 1000} s pause`
    const v = VALUES.find((x) => x.value === p.value)
    return v ? v.label.toLowerCase() : p.value
  }).join(' · ')
}
