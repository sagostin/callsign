// Shared contacts: what the admin pages say about them and their file.

export const EXAMPLE = `First name,Last name,Company,Title,Phone,Mobile,Email,Notes
Ana,Lopez,Acme Supplies,Buyer,+1 604 555 0101,+1 604 555 0102,ana@example.com,
,,City Courier,,604-555-0103,,,Ask for dispatch
`

const people = (n) => `${n.toLocaleString()} ${n === 1 ? 'contact' : 'contacts'}`

// What a contact is called: its name, or its company.
export const labelOf = (c) => c.display_name || [c.first_name, c.last_name].filter(Boolean).join(' ') || c.company || ''

// What an import does, in words: "3 contacts added and 1 changed", or "".
export const doesText = (p) => {
  if (p.add && p.change) return `${people(p.add)} added and ${p.change.toLocaleString()} changed`
  if (p.add) return `${people(p.add)} added`
  return p.change ? `${people(p.change)} changed` : ''
}

// And what it leaves, or "".
export const leavesText = (p) => [
  p.same && `${p.same.toLocaleString()} ${p.same === 1 ? 'is' : 'are'} the same already`,
  p.skip && `${p.skip.toLocaleString()} ${p.skip === 1 ? 'line is' : 'lines are'} left out`,
].filter(Boolean).join(', and ')

export const ACTIONS = { add: 'Add', change: 'Change', same: 'The same already', skip: 'Left out' }

// What is left out comes first, then lines with a note.
const rank = (r) => (r.action === 'skip' ? 0 : r.notes.length ? 1 : 2)
export const sortedRows = (p) => [...p.rows].sort((a, b) => rank(a) - rank(b) || a.line - b.line)
