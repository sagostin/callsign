// What a permission group opens, in a sentence: "Changes hours. Sees live calls."
export function accessSummary(group, areas) {
  const labels = (level) => areas.filter((a) => group.areas?.[a.key] === level).map((a) => a.label.toLowerCase().replace(/\bpins\b/, 'PINs'))
  const [manage, view] = [labels('manage'), labels('view')]
  if (manage.length === areas.length && areas.length) return 'Changes everything a group can open.'
  return [manage.length && `Changes ${manage.join(', ')}.`, view.length && `Sees ${view.join(', ')}.`].filter(Boolean).join(' ')
}

// Starting points for a new group. They are only filled in, never linked.
export const STARTS = [
  { name: 'Front desk', description: 'Hours, greetings and the operator panel',
    areas: { live: 'manage', history: 'view', extensions: 'view', hours: 'manage', messages: 'manage', fax: 'manage', conferences: 'manage', broadcasts: 'manage', audio: 'manage' } },
  { name: 'Call center supervisor', description: 'Queues, live calls, recordings and reports',
    areas: { live: 'manage', history: 'view', recordings: 'manage', extensions: 'view', inbound: 'manage', audio: 'manage' } },
  { name: 'Phone installer', description: 'Extensions, voicemail and desk phones',
    areas: { live: 'view', extensions: 'manage', voicemail: 'manage', devices: 'manage', numbers: 'view' } },
  { name: 'Look only', description: 'Sees the setup and changes nothing',
    areas: { live: 'view', history: 'view', extensions: 'view', devices: 'view', numbers: 'view', hours: 'view', inbound: 'view', outbound: 'view', conferences: 'view', audio: 'view', settings: 'view' } },
]
