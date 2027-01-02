// Ready-made replies. {name} is the organization, {person} the first name of
// whoever is being texted. Without one, "Hi {person}," becomes "Hi,".
// The missed-call text does the same (api/models/missed_text.go).
export const fillText = (body, name, person) =>
  (person ? body : body.replace(/^\{person\}[,:]?\s*|,?\s*\{person\}([.!?]|$)|\s*\{person\}/g, '$1').trim())
    .replace(/\{name\}|\{person\}/g, (m) => (m === '{name}' ? name || '' : person))

/** The replies whose title or text has what was typed. */
export function matchReplies(replies, typed) {
  const q = typed.trim().toLowerCase()
  return q ? replies.filter((r) => `${r.title}\n${r.body}`.toLowerCase().includes(q)) : replies
}
