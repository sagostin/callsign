// The people on a call in the operator panel (the API's panelParty).

export const partyName = (p) => {
  if (!p) return 'The caller'
  return p.name && p.name !== p.number ? `${p.name} (${p.number})` : p.number || 'The caller'
}

// Who is moved or parked unless someone chooses: the person outside, else
// the one the call began with.
export const transferParty = (call) => {
  const all = call?.parties || []
  return all.find((p) => !p.extension && p.up) || all.find((p) => p.up) || all[0] || null
}

// Whose leg a recording is made for: a colleague's.
export const recordParty = (call) => {
  const up = (call?.parties || []).filter((p) => p.up)
  return up.find((p) => p.extension) || up[0] || null
}
