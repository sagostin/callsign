// A trunk's address is kept as "host:port"; "sip:" before it and
// ";transport=…" after it stay with the host.
export const splitAddress = (address) => {
  const m = address.trim().match(/^((?:sips?:)?(?:\[[^\]]*\]|[^:;?[\]]+))(?::(\d+))?([;?].*)?$/)
  return m ? { host: m[1], port: m[2] || '', rest: m[3] || '' } : { host: address.trim(), port: '', rest: '' }
}

// What is wrong with the port typed next to an address, or ''.
export const portError = (address, port) => {
  const p = String(port).trim()
  if (!p) return ''
  if (!/^\d{1,5}$/.test(p) || +p < 1 || +p > 65535) return 'The port is a number up to 65535'
  const a = splitAddress(address)
  if (a.port && +a.port !== +p) return `The address says port ${a.port} and this says ${p}. Keep one of them`
  return ''
}

export const joinAddress = (address, port) => {
  const a = splitAddress(address)
  const use = String(port).trim() || a.port
  return a.host + (use ? `:${use}` : '') + a.rest
}
