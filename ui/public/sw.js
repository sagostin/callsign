// Shows call notifications and passes their buttons to the open portal.
// It keeps no pages: the portal always comes fresh from the server.
self.addEventListener('install', () => self.skipWaiting())
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()))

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
  notification.close()
  e.waitUntil((async () => {
    const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
    const told = await Promise.all(windows.map((w) => tell(w, { type: 'notification', action, ...notification.data })))
    if (action === 'decline') return
    const phone = told.find(Boolean)
    if (phone) await phone.focus()
    else await self.clients.openWindow(notification.data?.path || '/dialer')
  })())
})
