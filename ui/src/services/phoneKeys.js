// The keys on a desk phone: busy lamps and speed dials, set on one phone or
// on a device profile for all its phones.

// A lamp watches an extension (its calls) or a PBX feature, stored as
// "<kind>+<target>".
export const LAMPS = [
  { value: 'ext', label: 'An extension (busy or ringing)', target: 'Extension', placeholder: '102', hint: 'Lit while the extension is on a call or ringing. Press to call it.' },
  { value: 'park', label: 'A parking slot', target: 'Slot number', placeholder: '1', hint: 'Lit while a call is parked there; press to pick it up.' },
  { value: 'dnd', label: 'Do not disturb', target: 'Extension', placeholder: '102', hint: "Lit while the extension's do not disturb is on. On its own phone, press to switch it.", own: true },
  { value: 'forward', label: 'Forward all calls', target: 'Extension', placeholder: '102', hint: 'Lit while the extension forwards all its calls. On its own phone, press to switch it.', own: true },
  { value: 'flow', label: 'A call flow (day or night)', target: 'Call flow code or number', placeholder: '*30', hint: 'Lit while the call flow is in any mode but its first. Press to switch it.' },
]

export const lampKind = (key) => {
  const v = key.blf_extension || ''
  const i = v.indexOf('+')
  return i > 0 ? v.slice(0, i) : 'ext'
}
export const lampInfo = (key) => LAMPS.find((k) => k.value === lampKind(key)) || LAMPS[0]
export const lampTarget = (key) => {
  const v = key.blf_extension || ''
  const kind = lampKind(key)
  if (kind === 'ext') return v
  const t = v.slice(kind.length + 1)
  if (kind === 'park') return t.startsWith('*57') && t.length > 3 ? String(Number(t.slice(3))) : ''
  return t
}
export const setLamp = (key, kind, target) => {
  target = (target || '').trim()
  if (kind === 'ext') { key.blf_extension = target; return }
  if (kind === 'park') {
    const n = target.replace(/\D/g, '')
    key.blf_extension = 'park+' + (n ? '*57' + n.padStart(2, '0') : '')
    return
  }
  key.blf_extension = kind + '+' + target
}

export const isLine = (l) => l.line_type !== 'blf' && l.line_type !== 'speed_dial'

// What is missing from a lamp or speed dial, or ''. On a profile
// (shared), do not disturb and forwarding may leave the extension out.
export const keyProblem = (key, shared = false) => {
  if (key.line_type === 'speed_dial') return key.speed_dial ? '' : 'Enter a number, or remove this key'
  if (lampTarget(key) || (shared && lampInfo(key).own)) return ''
  return 'Say what the lamp watches, or remove this key'
}

export const describeKey = (key) => {
  if (key.line_type === 'speed_dial') return `Speed dial ${key.speed_dial}`
  const t = lampTarget(key)
  switch (lampKind(key)) {
    case 'park': return `Parking slot ${t}`
    case 'dnd': return `Do not disturb, ${t || "the phone's own extension"}`
    case 'forward': return `Forward all calls, ${t || "the phone's own extension"}`
    case 'flow': return `Call flow ${t}`
    default: return `Busy lamp for ${t}`
  }
}

// The keys a phone with these lines gets from its profile, numbered after
// its own, as the server does (models/device_keys.go).
export const keysFromProfile = (lines, keys, own) => {
  const id = (k) => `${k.line_type} ${(k.line_type === 'blf' ? k.blf_extension : k.speed_dial) || ''}`
  const has = new Set(lines.filter((l) => !isLine(l)).map(id))
  let n = lines.length
  const out = []
  for (const k of keys || []) {
    const key = { ...k }
    if (key.line_type === 'blf' && lampInfo(key).own && !lampTarget(key)) {
      if (!own) continue
      key.blf_extension += own
    }
    if (has.has(id(key))) continue
    has.add(id(key))
    out.push({ ...key, number: ++n })
  }
  return out
}
