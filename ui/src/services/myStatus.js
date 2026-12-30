// The status people set for themselves in the portal, and their colleagues'.

import { reactive, onMounted, onUnmounted } from 'vue'
import { extensionPortalAPI } from './api'

export const STATES = [
  { value: 'available', label: 'Available' },
  { value: 'busy', label: 'Busy' },
  { value: 'away', label: 'Away' },
  { value: 'dnd', label: 'Do not disturb', hint: "Your phones don't ring" },
]
export const stateLabel = (state) => STATES.find((s) => s.value === state)?.label || 'Available'

// ready is false until it has been read, and stays so for a login without
// an extension.
export const myStatus = reactive({ ready: false, state: 'available', note: '', until: null, saved: [] })
// By extension number: { presence, note }. Someone with nothing to tell
// isn't in it.
export const colleagues = reactive({ byExt: {} })

const EVERY = 20000
let latest = 0

function take(data) {
  Object.assign(myStatus, { ready: true, state: data.state, note: data.note || '', until: data.until || null, saved: data.saved || [] })
}

export async function refreshMyStatus() {
  const mine = ++latest
  try {
    const { data } = await extensionPortalAPI.getStatus()
    if (mine === latest) take(data)
  } catch { /* keep the last one */ }
}

// after: '30m', '1h', 'today', '' (until it's changed) or 'keep'.
export async function setMyStatus(state, note = '', after = '') {
  ++latest // an answer on its way is out of date
  const { data } = await extensionPortalAPI.setStatus({ state, note, after })
  ++latest
  take(data)
}

export async function saveMyStatuses(saved) {
  const { data } = await extensionPortalAPI.saveStatuses(saved)
  myStatus.saved = data.saved || []
}

async function refreshColleagues() {
  try {
    colleagues.byExt = (await extensionPortalAPI.getDirectoryStatus()).data || {}
  } catch { /* the next check may work */ }
}

// Runs check now, every so often, and on coming back to the browser tab,
// while the component is shown.
function keepFresh(check, stop) {
  let timer = null
  const run = () => { if (!document.hidden) check() }
  onMounted(() => {
    check()
    timer = setInterval(run, EVERY)
    document.addEventListener('visibilitychange', run)
  })
  onUnmounted(() => {
    clearInterval(timer)
    document.removeEventListener('visibilitychange', run)
    stop()
  })
}

export const watchMyStatus = () => keepFresh(refreshMyStatus, () => {
  ++latest
  Object.assign(myStatus, { ready: false, state: 'available', note: '', until: null, saved: [] })
})
export const watchColleagues = () => keepFresh(refreshColleagues, () => { colleagues.byExt = {} })
