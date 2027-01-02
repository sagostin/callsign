// The lines of a call's live transcript, as the notification socket sends them.
const MAX_LINES = 200

// withLine adds a line. A streamed one comes several times as it's spoken,
// with the same id: each time it replaces itself, in place.
export function withLine(lines, d, more = {}) {
  const line = { id: d.id || '', track: d.track, speaker: String(d.speaker || ''), text: d.text, final: d.final !== false, ...more }
  const at = line.id ? lines.findIndex((l) => l.id === line.id) : -1
  return (at >= 0 ? lines.map((l, i) => (i === at ? line : l)) : [...lines, line]).slice(-MAX_LINES)
}

// sideOf is which side of the call a phone is, 0 or 1, by its SIP Call-ID;
// -1 when the message is about another call.
export const sideOf = (d, callId) => (callId && Array.isArray(d?.sip_calls) ? d.sip_calls.indexOf(callId) : -1)
