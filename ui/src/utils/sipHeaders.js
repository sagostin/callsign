// The server sends the names of a trunk's SIP headers; their values stay with it.
export const loadHeaders = (list) => (list || []).map((h) => ({ name: h.name, value: '', saved: true }))

// Rows left entirely empty aren't sent.
export const sendHeaders = (list) => (list || [])
  .map((h) => ({ name: h.name.trim(), value: h.value.trim() }))
  .filter((h) => h.name || h.value)
