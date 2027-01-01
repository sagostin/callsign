// The ports of a gateway: each has an extension of its own or none, and
// keeps its number whatever is on the others.

// gatewayLines are the lines to save: the ports with an extension.
export const gatewayLines = (lines, ports) => lines
  .filter((l) => l.extension_id && l.line_number >= 1 && l.line_number <= ports)
  .map((l) => ({ ...l, line_type: 'line', enabled: l.enabled !== false }))

// fillPorts puts the extensions numbered first to last, in order, on the
// free ports from start on. It gives the new lines, how many went on, and
// the extensions left without a port.
export const fillPorts = (lines, ports, extensions, { start, first, last }) => {
  const on = new Set(lines.filter((l) => l.extension_id).map((l) => l.extension_id))
  const used = new Set(lines.filter((l) => l.extension_id).map((l) => l.line_number))
  const range = extensions
    .filter((e) => /^\d+$/.test(e.extension) && Number(e.extension) >= Number(first) && Number(e.extension) <= Number(last) && !on.has(e.id))
    .sort((a, b) => Number(a.extension) - Number(b.extension))
  const out = lines.filter((l) => l.extension_id)
  const left = []
  let port = Number(start)
  for (const e of range) {
    while (used.has(port)) port++
    if (port > ports) { left.push(e.extension); continue }
    out.push({ line_number: port, line_type: 'line', extension_id: e.id, label: '', config_additions: '' })
    used.add(port)
  }
  return { lines: out, added: range.length - left.length, left }
}
