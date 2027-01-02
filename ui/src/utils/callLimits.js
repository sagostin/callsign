// Call limits in words.
const KINDS = { '': 'All outside calls', international: 'International calls', premium: 'Premium-rate calls' }

export const kindName = (k) => KINDS[k] || `${k.charAt(0).toUpperCase()}${k.slice(1).replace(/_/g, ' ')} calls`

// What can be counted: every outside call, those abroad, and the classes
// that a provider gave its routes.
export const kindChoices = (classes = []) => ['', 'international', 'premium', ...classes.filter((c) => !['local', 'domestic', 'international', 'premium', 'toll_free', 'emergency'].includes(c))]

export const limitText = (l) => {
  const parts = []
  if (l.calls) parts.push(`${l.calls.toLocaleString()} ${l.calls === 1 ? 'call' : 'calls'}`)
  if (l.minutes) parts.push(`${l.minutes.toLocaleString()} ${l.minutes === 1 ? 'minute' : 'minutes'}`)
  if (!parts.length) return 'No limit'
  return `${parts.join(' or ')} ${l.period === 'hour' ? 'an hour' : 'a day'}`
}
