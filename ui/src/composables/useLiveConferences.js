import { ref, onMounted, onUnmounted } from 'vue'
import { formatPhoneNumber } from '@/utils/formatters'

// Runs load every few seconds while the page is showing. now ticks every
// second, for times that count up between loads.
export function usePolling(load, ms = 3000) {
  const now = ref(Date.now())
  const fetchedAt = ref(0)
  const loaded = ref(false)
  const failed = ref('') // why the last load didn't work
  let latest = 0
  let timer = null
  let ticker = null
  let going = true

  const refresh = async () => {
    const mine = ++latest
    try {
      const apply = await load()
      if (mine !== latest || !going) return
      apply()
      fetchedAt.value = now.value = Date.now()
      loaded.value = true
      failed.value = ''
    } catch (err) {
      if (mine === latest) failed.value = err.message || 'No answer'
    }
  }
  const poll = async () => {
    if (!document.hidden) await refresh()
    if (going) timer = setTimeout(poll, ms)
  }
  const onVisible = () => { if (!document.hidden) refresh() }

  onMounted(() => {
    poll()
    ticker = setInterval(() => { now.value = Date.now() }, 1000)
    document.addEventListener('visibilitychange', onVisible)
  })
  onUnmounted(() => {
    going = false
    clearTimeout(timer)
    clearInterval(ticker)
    document.removeEventListener('visibilitychange', onVisible)
  })
  // Seconds since what is showing was read.
  const age = () => Math.max(0, Math.floor((now.value - fetchedAt.value) / 1000))
  return { refresh, loaded, failed, age }
}

// A caller's number as people read it. An extension stays as it is.
export function callerNumber(p) {
  const n = p.caller_id_number
  if (!n) return 'Withheld number'
  return /^\d{1,9}$/.test(n) ? n : formatPhoneNumber(n)
}

export function clock(seconds) {
  const s = Math.max(0, Math.floor(seconds || 0))
  const two = n => String(n).padStart(2, '0')
  const h = Math.floor(s / 3600)
  const m = Math.floor(s / 60) % 60
  return h ? `${h}:${two(m)}:${two(s % 60)}` : `${m}:${two(s % 60)}`
}
