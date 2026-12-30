// Installing the portal as an app, and its notifications.
import { reactive } from 'vue'

const standalone = () => window.matchMedia('(display-mode: standalone)').matches || navigator.standalone === true
const canNotify = 'Notification' in window && 'serviceWorker' in navigator

export const app = reactive({
  installed: standalone(),
  // The browser can show its install dialog.
  canInstall: false,
  // Off the browser's own menu instead: 'ios' or 'mac'. It has no dialog.
  byHand: '',
  // granted | denied | default | unsupported
  notifications: canNotify ? Notification.permission : 'unsupported',
  // Both need the site on HTTPS (or this computer).
  secure: window.isSecureContext,
})

const ua = navigator.userAgent
if (/iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1)) app.byHand = 'ios'
else if (/Macintosh/.test(ua) && /Safari/.test(ua) && !/Chrome|Chromium|Edg|Firefox/.test(ua)) app.byHand = 'mac'

let dialog = null
window.addEventListener('beforeinstallprompt', (e) => {
  e.preventDefault() // offered where it's explained, in Settings
  dialog = e
  app.canInstall = true
})
window.addEventListener('appinstalled', () => {
  dialog = null
  app.canInstall = false
  app.installed = true
})

export async function install() {
  if (!dialog) return
  const asked = dialog
  dialog = null // it works once
  app.canInstall = false
  asked.prompt()
  await asked.userChoice
}

export async function allowNotifications() {
  if (!canNotify) return
  app.notifications = await Notification.requestPermission()
}

// The service worker shows the notifications and hears their buttons.
export function startWorker() {
  if ('serviceWorker' in navigator && app.secure) {
    navigator.serviceWorker.register('/sw.js').catch((e) => console.warn('[App] No service worker:', e.message))
  }
  if (canNotify) app.notifications = Notification.permission // may have changed in the browser's settings
}

const registration = () => (canNotify && Notification.permission === 'granted'
  ? navigator.serviceWorker.getRegistration() : Promise.resolve(null))

export async function notify(title, options) {
  try {
    await (await registration())?.showNotification(title, { icon: '/icons/icon-192.png', ...options })
  } catch (e) { console.warn('[App] Notification:', e.message) }
}

export async function closeNotifications(tag) {
  try {
    for (const n of (await (await registration())?.getNotifications({ tag })) || []) n.close()
  } catch { /* none to close */ }
}
