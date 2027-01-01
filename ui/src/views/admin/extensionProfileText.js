// Shared by the list of extension profiles and a profile's own page.
export const PROFILE_COLOURS = {
  '#6366f1': 'Indigo', '#22c55e': 'Green', '#f59e0b': 'Amber', '#ef4444': 'Red',
  '#8b5cf6': 'Violet', '#06b6d4': 'Cyan', '#ec4899': 'Pink', '#64748b': 'Grey',
}

// A limit on calls or phones as typed: empty isn't set, 0 is none.
export const limitValue = (n) => (n === '' || n === null || n === undefined ? null : n)
export const limitOK = (n) => limitValue(n) === null || (Number.isInteger(n) && n >= 0 && n <= 1000)

// Allowed addresses as typed: a list, or "any". The server checks each one.
export const addressList = (s) => (s || '').split(/[\s,;]+/).filter(Boolean)
export const anyAddress = (s) => addressList(s).some((a) => a.toLowerCase() === 'any' || a === '0.0.0.0/0')
export const addressesOK = (s) => addressList(s).every((a) => a.toLowerCase() === 'any' || /^(\d{1,3}(\.\d{1,3}){3}|[\da-f]*:[\da-f:.]*)(\/\d{1,3})?$/i.test(a))

// Whether a list lets in a phone at ip; null for one this can't tell (IPv6 ranges).
export function addressAllowed(list, ip) {
  const all = addressList(list)
  if (!all.length || anyAddress(list)) return true
  const number = (a) => (/^\d+(\.\d+){3}$/.test(a) ? a.split('.').reduce((n, part) => n * 256 + Number(part), 0) : null)
  const at = number(ip)
  if (at === null) return all.includes(ip) || (all.some((a) => a.includes(':') && a.includes('/')) ? null : false)
  return all.some((a) => {
    const [base, bits = '32'] = a.split('/')
    const size = 2 ** (32 - Number(bits))
    return number(base) !== null && Math.floor(number(base) / size) === Math.floor(at / size)
  })
}

const plural = (n, one) => `${n} ${one}${n === 1 ? '' : 's'}`

// What a profile decides, section by section: [label, text] pairs.
export function profileSummary(p) {
  const perms = p.permissions || {}
  const ch = p.call_handling || {}
  const locked = (ch.locked || []).length
  const set = p.settings || {}
  const audio = [set['call_handling.hold_music'] && 'hold music', set['call_handling.language'] && 'language', p.ring_tone && `ring tone ${p.ring_tone}`].filter(Boolean)
  const transcripts = ['recording_auto', 'live_auto'].some((k) => `transcription.${k}` in set)
  const mail = { 'voicemail.email_notify': ['emailed', 'not emailed'], 'voicemail.email_attach_audio': ['recording attached', 'no recording attached'], 'voicemail.email_delete_after': ['deleted after emailing', 'kept after emailing'] }
  const voicemail = [typeof perms.voicemail === 'boolean' && (perms.voicemail ? 'on' : 'off'),
    ...Object.entries(mail).map(([k, [yes, no]]) => k in set && (set[k] ? yes : no)),
    { automatic: 'transcribed', on_demand: 'transcribed when asked', off: 'no transcripts' }[set['transcription.voicemail_mode']]].filter(Boolean)
  const features = [perms.portal && 'portal', perms.monitor && 'monitoring', perms.disabled_feature_codes?.length && `${plural(perms.disabled_feature_codes.length, 'star code')} off`, p.call_group && `in pickup groups ${p.call_group}`, p.pickup_group && `picks up from ${p.pickup_group}`].filter(Boolean)
  const limits = [['max_calls', 'call'], ['max_phones', 'phone']].map(([k, one]) => (p[k] === 0 ? `any number of ${one}s` : p[k] && plural(p[k], one))).filter(Boolean)
  if (p.allowed_addresses) limits.push(anyAddress(p.allowed_addresses) ? 'phones anywhere' : `phones only at ${addressList(p.allowed_addresses).join(', ')}`)
  return [
    ['Call handling', [p.rule_count ? plural(p.rule_count, 'rule') : 'no rules', locked && `${locked === 5 ? 'all' : `${locked} of 5`} parts locked`, ch.users_edit === false && "users can't change it"].filter(Boolean).join(', ')],
    ['Ringing', ch.ring_timeout ? `${ch.ring_timeout} s${ch.lock_ring_time ? ', locked' : ''}` : ch.lock_ring_time ? "the tenant's time, locked" : 'not set'],
    ...(audio.length ? [['Audio', audio.join(', ')]] : []),
    ['Recording', [perms.recording === true ? 'always' : perms.recording === false ? 'never' : 'not set', transcripts && 'transcripts set'].filter(Boolean).join(', ')],
    ['Voicemail', voicemail.join(', ') || 'not set'],
    ['Calling out', [p.class_of_service_name || 'not set', p.tags?.length && `tagged ${p.tags.join(', ')}`, perms.forward_outside === false && 'no forwarding outside'].filter(Boolean).join(', ')],
    ['Caller ID', [p.outbound_caller_id_name, p.outbound_caller_id_number].filter(Boolean).join(', ') || 'not set'],
    ['Emergency calls', [p.location_name || (p.location_id && 'a location is set'), p.emergency_caller_id_number && `call back on ${p.emergency_caller_id_number}`].filter(Boolean).join(', ') || 'not set'],
    ...(limits.length ? [['Limits', limits.join(', ')]] : []),
    ...(p.account_code ? [['Account code', p.account_code]] : []),
    ['Features', features.join(', ') || 'no portal'],
  ].map(([label, text]) => [label, text[0].toUpperCase() + text.slice(1)])
}
