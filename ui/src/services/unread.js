// How many texts and voicemails the signed-in person hasn't read, for the
// badges in the menu. A page that reads or deletes one calls refreshUnread().

import { reactive, onMounted, onUnmounted } from 'vue'
import { extensionPortalAPI } from './api'

export const unread = reactive({ messages: 0, voicemail: 0 })

const EVERY = 30000
let active = false
let latest = 0

export async function refreshUnread() {
  if (!active) return
  const mine = ++latest
  try {
    const { data } = await extensionPortalAPI.getUnread()
    if (mine !== latest || !active) return // a newer answer is on its way
    unread.messages = data?.messages || 0
    unread.voicemail = data?.voicemail || 0
  } catch { /* keep the last numbers; the next check may work */ }
}

// Keeps the counts fresh while the component is shown: every 30 seconds,
// and on coming back to the browser tab.
export function watchUnread() {
  let timer = null
  const check = () => { if (!document.hidden) refreshUnread() }
  onMounted(() => {
    active = true
    refreshUnread()
    timer = setInterval(check, EVERY)
    document.addEventListener('visibilitychange', check)
  })
  onUnmounted(() => {
    active = false
    clearInterval(timer)
    unread.messages = unread.voicemail = 0
    document.removeEventListener('visibilitychange', check)
  })
}

export const badgeText = (n) => (n > 99 ? '99+' : String(n))
