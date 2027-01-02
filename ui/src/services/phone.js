// The portal's phone: one for every page, so calls ring wherever you are and
// carry on when you change page. UserLayout starts and stops it.
import { effectScope, reactive, watch } from 'vue'
import { getSipService, SipState, CallState } from './sipService'
import { startRing, stopRing, readyRinger } from './ringer'
import { app, notify, closeNotifications, startWorker } from './appInstall'
import { syncClosedCalls } from './push'
import { followCaptions } from './captions'
import { followCallNote } from './callNote'
import { extensionPortalAPI } from './api'

export const sip = getSipService()

export const phone = reactive({
  // Another window has the phone: only one can be signed in at a time.
  elsewhere: false,
  // It's on a call, so it kept the phone.
  busyThere: false,
  // Recording from the dialer, and the SIP Call-ID of the call it's of.
  recording: false,
  recordingCall: '',
})

export const isRinging = () => sip.state.callState === CallState.RINGING && sip.currentCall.direction === 'inbound' && !sip.currentCall.answering
export const caller = () => sip.currentCall.remoteName || sip.currentCall.remoteNumber || 'Unknown caller'

const me = Math.random().toString(36).slice(2)
let scope = null
let router = null

// ---- Which window has the phone ----

let release = null // gives it up
let queue = null // stops waiting for it
let channel = null

function takeTurn() {
  if (!scope || release || queue) return
  if (!navigator.locks) return begin() // without HTTPS: no way to tell
  const waiting = new AbortController()
  queue = waiting
  // Not shown until another window is known to have it.
  const slow = setTimeout(() => { if (queue === waiting) phone.elsewhere = true }, 400)
  navigator.locks.request('callsign-phone', { signal: waiting.signal }, () => {
    clearTimeout(slow)
    if (queue !== waiting) return
    queue = null
    phone.elsewhere = phone.busyThere = false
    const held = new Promise((done) => { release = done })
    begin()
    return held
  }).catch(() => clearTimeout(slow))
}

async function giveUp() {
  end()
  await sip.disconnect()
  release?.()
  release = null
}

// useHere asks the window that has the phone to hand it over.
export function useHere() {
  phone.busyThere = false
  channel?.postMessage({ type: 'take', from: me })
}

async function heard({ data }) {
  if (data.from === me) return
  if (data.type === 'busy' && data.to === me) phone.busyThere = true
  if (data.type !== 'take') return
  if (release && sip.isOnCall.value) return channel.postMessage({ type: 'busy', from: me, to: data.from })
  // Out of the way, then back in the queue behind the window that asked.
  if (release) await giveUp()
  queue?.abort()
  queue = null
  phone.elsewhere = true
  setTimeout(takeTurn, 1000)
}

// ---- Staying connected ----

let wanted = false
let retry = null
let failures = 0

async function begin() {
  wanted = true
  const profile = JSON.parse(localStorage.getItem('user_profile') || '{}')
  // Extension login already provisioned a web client for this extension and
  // returned its SIP credentials; admins have none and provision on connect.
  const creds = JSON.parse(localStorage.getItem('sipCredentials') || 'null')
  await sip.initialize({
    extension: creds?.sip_user,
    password: creds?.sip_password,
    // The extension's own tenant domain, which it registers under.
    domain: creds?.sip_domain,
    authToken: localStorage.getItem('token') || '',
    userId: profile.user_id || profile.id,
    extensionId: profile.extension_id,
    displayName: profile.display_name || profile.name || profile.extension || ''
  })
  connect()
}

function end() {
  wanted = false
  clearTimeout(retry)
  retry = null
}

function connect() {
  clearTimeout(retry)
  retry = null
  if (!wanted) return
  sip.config.authToken = localStorage.getItem('token') || '' // renewed since
  sip.connect()
}

// A dropped connection (sleep, a network change, a restart of the phone
// system) comes back by itself: soon at first, then every minute.
function watchConnection(state) {
  clearTimeout(retry)
  retry = null
  if (state === SipState.REGISTERED) {
    failures = 0
    syncClosedCalls(sip.config.extension)
  }
  if (!wanted || sip.state.refused) return
  if (state === SipState.DISCONNECTED || state === SipState.FAILED) {
    retry = setTimeout(connect, Math.min(60000, 5000 * 2 ** failures++))
  } else if (state === SipState.CONNECTED) {
    // Connected but not signed in, so no call would ring: start over.
    retry = setTimeout(() => {
      if (!sip.isOnCall.value) sip.drop()
      else watchConnection(state)
    }, 40000)
  }
}

// Don't wait for the next try when there's a reason to expect it to work.
function tryNow() {
  const down = [SipState.DISCONNECTED, SipState.FAILED].includes(sip.state.connectionState)
  if (retry && down && navigator.onLine !== false && document.visibilityState === 'visible') connect()
}

// ---- Who it is ----

// The name they have in your contacts or the company's, for a call either
// way. A name the phone system put more into (the line they rang) stays.
async function whoIsIt(id) {
  const number = sip.currentCall.remoteNumber
  if (!id || !/\d{7}/.test(number.replace(/\D/g, ''))) return
  const name = await extensionPortalAPI.lookupContact(number).then((r) => r.data?.name, () => '')
  if (name && sip.currentCall.id === id && !sip.currentCall.remoteName.includes(name)) sip.currentCall.remoteName = name
}

// ---- Incoming calls ----

export async function answer(toast) {
  router?.push('/dialer')
  if (!(await sip.answer())) toast?.error(sip.state.error || "Couldn't answer the call")
}

const unseen = () => document.visibilityState !== 'visible' || !document.hasFocus()

function ringing(on) {
  if (on) {
    if (woken && (woken.wake === sip.currentCall.wake || woken.number === sip.currentCall.remoteNumber)) {
      const { act } = woken
      woken = null
      if (act) return act()
    }
    startRing()
    if (!unseen()) return closeNotifications('call')
    const number = sip.currentCall.remoteNumber
    notify(caller(), {
      tag: 'call',
      body: sip.currentCall.remoteName && number !== caller() ? `Incoming call from ${number}` : 'Incoming call',
      requireInteraction: true,
      actions: [{ action: 'answer', title: 'Answer' }, { action: 'decline', title: 'Decline' }],
      data: { call: sip.currentCall.id, path: '/dialer' }
    }).then(() => { if (!isRinging()) closeNotifications('call') }) // it stopped meanwhile
  } else {
    stopRing()
    closeNotifications('call')
  }
}

// A push says a call is on its way here: { wake, number, act }, act being
// what to do when it comes.
let woken = null

// expect gets ready for a call that a push announced. A connection that looks
// fine may have died while the device slept: if the call doesn't come over
// it, make a new one. The server rings that.
function expect(call) {
  woken = call
  tryNow()
  setTimeout(() => {
    if (sip.isOnCall.value || !wanted || sip.state.connectionState !== SipState.REGISTERED || woken !== call) return
    sip.drop()
    connect()
  }, 2500)
  setTimeout(() => { if (woken === call) woken = null }, 30000)
}

const isThis = (data) => isRinging() && (data.wake
  ? data.wake === sip.currentCall.wake || data.number === sip.currentCall.remoteNumber
  : data.call === sip.currentCall.id)

// A button on a notification, from the service worker. Only a click on
// Answer answers: a click on the notification itself brings the call up.
function pressed(toast) {
  return ({ data, ports }) => {
    if (navigator.locks && !release) return
    if (data?.type === 'wake') {
      if (sip.isOnCall.value) closeNotifications('call') // it has it already
      else if (woken?.wake !== data.wake) expect({ wake: data.wake })
      return
    }
    if (data?.type !== 'notification') return
    if (data.wake && !isThis(data)) {
      if (data.action === 'decline') return // the service worker does it
      ports[0]?.postMessage('mine')
      router?.push('/dialer')
      expect({ wake: data.wake, number: data.number, act: data.action === 'answer' ? () => answer(toast) : null })
      return
    }
    ports[0]?.postMessage('mine')
    if (data.missed) router?.push('/history')
    else if (!isThis(data)) return
    else if (data.action === 'answer') answer(toast)
    else if (data.action === 'decline') sip.reject()
    else router?.push('/dialer')
  }
}

function warnOnCall(e) {
  if (sip.isOnCall.value) e.preventDefault()
}

let stopping = Promise.resolve()

export function startPhone(withRouter, toast) {
  if (scope) return
  router = withRouter
  startWorker()
  readyRinger()
  scope = effectScope(true)
  scope.run(() => {
    watch(() => sip.state.connectionState, watchConnection)
    watch(isRinging, ringing)
    watch(() => sip.currentCall.id, whoIsIt)
    watch(() => app.notifications, () => { if (sip.state.connectionState === SipState.REGISTERED) syncClosedCalls() })
    // A call refused by the far end, or ended because its audio couldn't get
    // through, says why.
    watch(() => sip.state.callError, (why) => {
      if (!why) return
      toast?.error(why)
      sip.state.callError = null
    })
    watch(() => sip.state.missed, (missed) => {
      if (missed && unseen()) {
        notify('Missed call', { tag: 'missed', body: missed.name ? `${missed.name} (${missed.number})` : missed.number, data: { missed: true, path: '/history' } })
      }
    })
    // A recording ends with its call.
    watch(() => ([CallState.ESTABLISHED, CallState.HOLDING].includes(sip.state.callState) ? sip.currentCall.id : null), () => { phone.recording = false })
    followCaptions()
    followCallNote()
  })
  if ('BroadcastChannel' in window) {
    channel = new BroadcastChannel('callsign-phone')
    channel.onmessage = heard
  }
  const onPress = pressed(toast)
  navigator.serviceWorker?.addEventListener('message', onPress)
  window.addEventListener('online', tryNow)
  document.addEventListener('visibilitychange', tryNow)
  window.addEventListener('beforeunload', warnOnCall)
  scope.stopListening = () => {
    navigator.serviceWorker?.removeEventListener('message', onPress)
    window.removeEventListener('online', tryNow)
    document.removeEventListener('visibilitychange', tryNow)
    window.removeEventListener('beforeunload', warnOnCall)
  }
  // Opened from a call's notification.
  const { wake, answer: pick, ...rest } = router.currentRoute.value.query
  if (wake) {
    woken = { wake, act: pick ? () => answer(toast) : null }
    setTimeout(() => { woken = null }, 30000)
    router.replace({ query: rest })
  }
  stopping.then(takeTurn)
}

export function stopPhone() {
  if (!scope) return
  scope.stopListening()
  scope.stop()
  scope = null
  channel?.close()
  channel = null
  queue?.abort()
  queue = null
  phone.elsewhere = phone.busyThere = phone.recording = false
  ringing(false)
  stopping = giveUp().then(sip.forget)
}
