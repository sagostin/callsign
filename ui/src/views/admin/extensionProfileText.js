// Shared by the list of extension profiles and a profile's own page.
export const PROFILE_COLOURS = {
  '#6366f1': 'Indigo', '#22c55e': 'Green', '#f59e0b': 'Amber', '#ef4444': 'Red',
  '#8b5cf6': 'Violet', '#06b6d4': 'Cyan', '#ec4899': 'Pink', '#64748b': 'Grey',
}

const plural = (n, one) => `${n} ${one}${n === 1 ? '' : 's'}`

// What a profile decides, section by section: [label, text] pairs.
export function profileSummary(p) {
  const perms = p.permissions || {}
  const ch = p.call_handling || {}
  const locked = (ch.locked || []).length
  const features = [perms.portal && 'portal', perms.monitor && 'monitoring', perms.disabled_feature_codes?.length && `${plural(perms.disabled_feature_codes.length, 'star code')} off`].filter(Boolean)
  return [
    ['Call handling', [p.rule_count ? plural(p.rule_count, 'rule') : 'no rules', locked && `${locked === 5 ? 'all' : `${locked} of 5`} parts locked`, ch.users_edit === false && "users can't change it"].filter(Boolean).join(', ')],
    ['Ringing', ch.ring_timeout ? `${ch.ring_timeout} s${ch.lock_ring_time ? ', locked' : ''}` : ch.lock_ring_time ? "the tenant's time, locked" : 'not set'],
    ['Recording', perms.recording === true ? 'always' : perms.recording === false ? 'never' : 'not set'],
    ['Calling out', [p.class_of_service_name || 'not set', p.tags?.length && `tagged ${p.tags.join(', ')}`, perms.forward_outside === false && 'no forwarding outside'].filter(Boolean).join(', ')],
    ['Caller ID', [p.outbound_caller_id_name, p.outbound_caller_id_number].filter(Boolean).join(', ') || 'not set'],
    ['Emergency calls', [p.location_name || (p.location_id && 'a location is set'), p.emergency_caller_id_number && `call back on ${p.emergency_caller_id_number}`].filter(Boolean).join(', ') || 'not set'],
    ...(p.account_code ? [['Account code', p.account_code]] : []),
    ['Features', features.join(', ') || 'no portal'],
  ].map(([label, text]) => [label, text[0].toUpperCase() + text.slice(1)])
}
