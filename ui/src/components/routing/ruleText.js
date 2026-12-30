// A tenant's routing rules in words, and what their form can pick from.
export const NO_CHOICES = { trunks: [], globals: [], classes: [], tags: [], schedules: [], numbers: [], lists: [] }

export function choicesFrom(res) {
  const m = res._meta || {}
  return {
    trunks: m.trunks || [], globals: m.global_routes || [], classes: m.classes || [], tags: m.tags || [],
    schedules: m.schedules || [], numbers: m.numbers || [], lists: (m.lists || []).map((l) => ({ ...l, owned: !!l.owned })),
  }
}

export const nameOf = (list, id) => list.find((x) => x.id === id)?.name

export const matchText = (r) => {
  if (r.dial_string) return r.dial_string
  const len = r.digit_min === r.digit_max ? `${r.digit_min}` : `${r.digit_min}–${r.digit_max}`
  return r.digit_prefix ? `${r.digit_prefix}… (${len} digits)` : `any ${len} digits`
}

export const thenText = (r, { trunks, globals }) => {
  if (r.action === 'refuse') return 'Refuse the call'
  if (r.action === 'inside') return `Send to ${r.destination}`
  if (r.action === 'global') return `Provider's route ${nameOf(globals, r.global_route_id) || '(unavailable)'}`
  const spare = r.gateway_2_id ? `, then ${nameOf(trunks, r.gateway_2_id) || '(unavailable)'}` : ''
  if (r.list_trunks) return `The list's trunks, or ${nameOf(trunks, r.gateway_id) || '(unavailable)'}${spare}`
  return `Trunk ${nameOf(trunks, r.gateway_id) || '(unavailable)'}${spare}`
}

export const changeText = (r) => [r.strip_digits ? `remove ${r.strip_digits}` : '', r.prepend_digits ? `add ${r.prepend_digits}` : ''].filter(Boolean).join(', ')
export const problemText = (p) => p.replace('to this tenant', 'to you any more')
