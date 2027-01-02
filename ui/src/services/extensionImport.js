// The file the extension import page reads.

export const EXAMPLE = `Extension,First name,Last name,Email,Voicemail PIN,Profile,Location,Tags,MAC address,Phone model
1010,Ana,Lopez,ana@example.com,482913,,,front,00:15:65:12:34:56,Yealink T54W
1011,Sam,Chen,sam@example.com,,,,,,
`

// Spreadsheets save CSV as UTF-8, UTF-16 or the older Windows letters.
export function readText(bytes) {
  const b = new Uint8Array(bytes)
  if (b[0] === 0xff && b[1] === 0xfe) return new TextDecoder('utf-16le').decode(b)
  if (b[0] === 0xfe && b[1] === 0xff) return new TextDecoder('utf-16be').decode(b)
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(b)
  } catch {
    return new TextDecoder('windows-1252').decode(b)
  }
}

// Saved as a spreadsheet, not as CSV: a zip, or the old binary format.
export const isWorkbook = (bytes) => {
  const b = new Uint8Array(bytes)
  return (b[0] === 0x50 && b[1] === 0x4b) || (b[0] === 0xd0 && b[1] === 0xcf)
}

const count = (n, one, many) => `${n.toLocaleString()} ${n === 1 ? one : many}`

// What a plan adds, in words: "2 extensions and 1 phone", or "".
export const addsText = (p) => [
  p.extensions && count(p.extensions, 'extension', 'extensions'),
  p.phones && count(p.phones, 'phone', 'phones'),
].filter(Boolean).join(' and ')

// Why the plan can't go in, or "".
export const stopText = (p) => {
  if (p.problems.length || p.bad) return p.bad ? `${count(p.bad, 'line needs', 'lines need')} fixing` : 'The file needs fixing'
  return addsText(p) ? '' : 'Everything in the file is here already'
}

// The lines to fix come first.
export const sortedRows = (p) => [...p.rows].sort((a, b) => (b.problems.length > 0) - (a.problems.length > 0) || a.line - b.line)

export const doesText = (r) => {
  if (r.action === 'same') return 'Here already'
  if (r.action === 'phone') return 'Add phone'
  return r.mac ? 'Add, with phone' : 'Add'
}
