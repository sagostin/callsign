// The live state of a tenant's extensions, from GET /extensions/status.
// Nothing signed in means there's no status to show, not "offline".
import { extensionsAPI } from '@/services/api'

const LABELS = { available: 'Available', idle: 'Available', busy: 'On a call', ringing: 'Ringing', onhold: 'On hold', dnd: 'Do not disturb', away: 'Away', engaged: 'Busy', parked: 'Parked' }
const TYPES = { available: 'success', idle: 'success' }

// presenceOf returns { label, type } for a StatusBadge, or null when nothing
// is signed in or it isn't known.
export function presenceOf(status) {
  const label = LABELS[status?.presence]
  return label ? { label, type: TYPES[status.presence] || 'warning' } : null
}

export async function loadExtensionStatus({ lastCall = false } = {}) {
  const res = await extensionsAPI.statuses(lastCall ? { last_call: 1 } : undefined)
  return { byId: res.data || {}, live: res._meta?.live !== false }
}
