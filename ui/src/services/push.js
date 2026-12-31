// Ringing while the app is closed: the browser gives this device an address
// that the server sends calls to (Web Push), which sw.js shows.
import { reactive } from 'vue'
import { extensionPortalAPI } from './api'

const OFF = 'callsign_closed_calls_off'
const able = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window && window.isSecureContext

export const closedCalls = reactive({
  able,
  wanted: localStorage.getItem(OFF) !== '1',
  on: false,
  busy: false,
  error: '',
})

let phoneUser = '' // the softphone sign-in that's connected

const bytes = (key) => Uint8Array.from(atob(key.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0))
const same = (a, b) => a && a.byteLength === b.byteLength && new Uint8Array(a).every((x, i) => x === b[i])

async function subscribe() {
  const { data } = await extensionPortalAPI.getPushKey()
  const key = bytes(data.key)
  const { pushManager } = await navigator.serviceWorker.ready
  let sub = await pushManager.getSubscription()
  // Made for another server's key: messages would be refused.
  if (sub && !same(sub.options.applicationServerKey, key)) {
    await sub.unsubscribe()
    sub = null
  }
  sub ||= await pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key })
  await extensionPortalAPI.subscribePush(phoneUser, sub.toJSON())
}

// syncClosedCalls sets this device up once its phone is connected, and again
// at each start: the browser may have changed its address.
export async function syncClosedCalls(user = phoneUser) {
  phoneUser = user
  if (!able || !phoneUser || closedCalls.busy || !closedCalls.wanted || Notification.permission !== 'granted') return
  closedCalls.busy = true
  closedCalls.error = ''
  try {
    await subscribe()
    closedCalls.on = true
  } catch (e) {
    console.warn('[App] No calls while closed:', e.message)
    closedCalls.on = false
    closedCalls.error = e.status ? e.message : "This browser's notification service can't be reached."
  } finally {
    closedCalls.busy = false
  }
}

export async function setClosedCalls(on) {
  closedCalls.wanted = on
  if (on) {
    localStorage.removeItem(OFF)
    return syncClosedCalls()
  }
  localStorage.setItem(OFF, '1')
  closedCalls.error = ''
  try {
    if (phoneUser) await extensionPortalAPI.unsubscribePush(phoneUser)
    await forgetClosedCalls()
  } catch (e) { closedCalls.error = e.message }
}

// forgetClosedCalls takes the address back. The server also stops using it
// when the sign-in ends.
export async function forgetClosedCalls() {
  closedCalls.on = false
  if (!able) return
  try {
    const worker = await navigator.serviceWorker.getRegistration()
    await (await worker?.pushManager.getSubscription())?.unsubscribe()
  } catch { /* none */ }
}
