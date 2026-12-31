// Shows call notifications and passes their buttons to the open portal.
// Calls that come while it's closed arrive here as pushes from the server
// (api/services/push). It keeps no pages: the portal always comes fresh from
// the server.
self.addEventListener('install', () => self.skipWaiting())
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()))

const windowsOpen = () => self.clients.matchAll({ type: 'window', includeUncontrolled: true })
const show = (title, options) => self.registration.showNotification(title, { icon: '/icons/icon-192.png', ...options })
const clear = async (tag) => (await self.registration.getNotifications({ tag })).forEach((n) => n.close())
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

// ---- Pushes ----

const over = new Set() // rings that ended: their last push can come late

async function pushed({ type, id, name, number }) {
  const who = name || number || 'Unknown caller'
  if (type === 'call') {
    if (over.has(id)) return
    // An open portal that lost its connection gets it back.
    for (const w of await windowsOpen()) w.postMessage({ type: 'wake', wake: id })
    await show(who, {
      tag: 'call',
      renotify: true, // sound again each time the server repeats it
      requireInteraction: true,
      vibrate: [400, 200, 400, 1000, 400, 200, 400],
      body: name && number ? `Incoming call from ${number}` : 'Incoming call',
      actions: [{ action: 'answer', title: 'Answer' }, { action: 'decline', title: 'Decline' }],
      data: { wake: id, number, path: '/dialer' },
    })
    if (over.has(id)) await clear('call')
  } else if (type === 'missed') {
    over.add(id)
    await clear('call')
    await show('Missed call', { tag: 'missed', body: name && number ? `${name} (${number})` : who, data: { missed: true, path: '/history' } })
  } else if (type === 'elsewhere') {
    over.add(id)
    // Browsers want every push shown, so say it, then take it away.
    await show(who, { tag: 'call', silent: true, body: 'Answered on another phone', data: { path: '/history' } })
    await pause(4000)
    await clear('call')
  } else if (type === 'signin') {
    await show('Sign in to keep getting calls', { tag: 'signin', body: "Your sign-in ran out, so calls won't ring here while the app is closed.", data: { path: '/dialer' } })
  }
}

self.addEventListener('push', (e) => {
  let note = {}
  try { note = e.data.json() } catch { /* not ours */ }
  e.waitUntil(pushed(note))
})

// ---- Clicks ----

// tell passes the click to a window; the one with the phone says yes.
function tell(client, message) {
  return new Promise((resolve) => {
    const { port1, port2 } = new MessageChannel()
    port1.onmessage = () => resolve(client)
    setTimeout(() => resolve(null), 500)
    client.postMessage(message, [port2])
  })
}

self.addEventListener('notificationclick', (e) => {
  const { action, notification } = e
  const { wake, path = '/dialer' } = notification.data || {}
  notification.close()
  e.waitUntil((async () => {
    const told = await Promise.all((await windowsOpen()).map((w) => tell(w, { type: 'notification', action, ...notification.data })))
    const phone = told.find(Boolean)
    if (action === 'decline') {
      if (!phone && wake) await fetch(`/api/push/decline/${wake}`, { method: 'POST' }).catch(() => {})
    } else if (phone) await phone.focus()
    else await self.clients.openWindow(wake ? `${path}?wake=${wake}${action === 'answer' ? '&answer=1' : ''}` : path)
  })())
})
