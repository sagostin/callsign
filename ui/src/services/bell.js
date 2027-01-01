// The bell at the top of the admin pages.

// arrivals are the alerts to pop up: new ones that weren't listed before.
// The first list of a page is what was there already.
export function arrivals(shown, list) {
  return shown === null ? [] : list.filter((a) => a.new && !shown.includes(a.id))
}

// ago says how long ago something was, in a few words.
export function ago(at, now = Date.now()) {
  const date = new Date(at)
  const minutes = Math.floor((now - date) / 60000)
  if (minutes < 1) return 'Just now'
  if (minutes < 60) return `${minutes} min ago`
  if (minutes < 24 * 60) return `${Math.floor(minutes / 60)} h ago`
  return date.toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric' })
}
