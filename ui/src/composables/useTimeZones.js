// Every time zone the browser knows, for zone lists. Keep a saved value that
// isn't among them as its own option, so opening a form can't lose it.
export const timeZones = (() => {
  let list = []
  try { list = Intl.supportedValuesOf('timeZone') } catch { /* older browsers */ }
  if (!list.length) list = ['Africa/Johannesburg', 'America/Chicago', 'America/New_York', 'America/Sao_Paulo', 'Asia/Kolkata', 'Asia/Tokyo', 'Australia/Sydney', 'Europe/Berlin', 'Europe/London']
  return list.includes('UTC') ? list : ['UTC', ...list]
})()
