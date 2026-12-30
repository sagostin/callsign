// What a class of service (its toll_allow) allows, in words.
export const NATIONAL = ['local', 'domestic']
const LABELS = { international: 'International numbers', toll_free: 'Toll-free numbers', premium: 'Premium-rate numbers' }

export const classLabel = (c) => LABELS[c] || `${c.replace(/_/g, ' ')} calls`
export const splitClasses = (t) => (t || '').split(',').map(s => s.trim()).filter(Boolean)

export function describeCalls(t) {
  if (!t) return 'Every call'
  if (t === 'none') return 'Internal and emergency only'
  const extra = splitClasses(t).filter(c => !NATIONAL.includes(c) && c !== 'emergency').map(c => classLabel(c).toLowerCase())
  return extra.length ? `National, ${extra.join(', ')}` : 'National calls'
}

// A class in a list of choices: its name, and what it allows if the name
// doesn't already say so.
export function classChoice(c) {
  const calls = describeCalls(c.toll_allow)
  return calls.toLowerCase() === c.name.trim().toLowerCase() ? c.name : `${c.name} (${calls.toLowerCase()})`
}

// "Room, Floor 2" as the tags the server keeps.
export const tagList = (text) => (text || '').split(',').map(t => t.trim().toLowerCase().replace(/\s+/g, '-')).filter(Boolean)
