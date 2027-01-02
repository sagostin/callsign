// What a call was to the extension looking at it: outbound, inbound or
// missed. Calls between extensions are stored as "local", calls out show the
// company's number as the caller, and a menu or voicemail counts as an answer,
// so neither the direction nor the numbers say it alone.
export const callFor = (me, call) => {
  const made = call.direction !== 'inbound' &&
    (me && call.extension ? call.extension === me : call.direction === 'outbound' || (!!me && call.caller_id_number === me))
  if (made) return { type: 'outbound', number: call.destination_number || '', name: call.contact_name || null, answeredBy: null }
  const other = call.answered_by && call.answered_by !== me ? call.answered_by : null
  const named = call.caller_id_name && call.caller_id_name !== call.caller_id_number
  return {
    type: call.answered_by || call.bridge_time ? 'inbound' : 'missed',
    number: call.caller_id_number || '',
    name: call.contact_name || (named ? call.caller_id_name : null),
    answeredBy: other, // a colleague took it
  }
}
