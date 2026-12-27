// Why a ring tone name can't be used, or '' when it can. The server checks
// the same (models.CheckRingTone).
export function ringToneError(value) {
  const name = (value || '').trim()
  if (!name) return ''
  if (!/^[A-Za-z0-9_.-]{1,40}$/.test(name)) return 'For the ring tone name, use letters, digits, dots, dashes and underscores.'
  const word = name.toLowerCase().match(/answer|paging|intercom/)
  return word ? `A ring tone name can't contain "${word[0]}": phones may answer by themselves.` : ''
}
