// Live captions of the softphone's own call: what's being said, as the speech
// provider hears it. phone.js starts it, so they carry on across pages.
import { computed, reactive, watch, onScopeDispose } from 'vue'
import { getSipService, CallState } from './sipService'
import { liveAPI } from './api'
import { useModules } from './modules'
import { activeTenantId } from './tenantContext'
import { socketUrl } from '@/utils/socketUrl'
import { withLine, sideOf } from '@/utils/captions'

const sip = getSipService()
const empty = () => ({ mode: 'off', state: '', error: '', lines: [], busy: false })

// mode: when the company's calls are transcribed (off, on_demand, automatic).
// state: '' (this one isn't), starting, streaming or failed, with its error.
export const captions = reactive(empty())

// Nothing to show on a call that has none and can't have any.
export const captionsShown = computed(() => captions.lines.length > 0 || captions.mode === 'on_demand' ||
  (captions.mode === 'automatic' && captions.state !== ''))

let socket = null
let call = null // the call they're of
let timer = null
let retry = null

const live = (of) => of && of === call

// check asks how it's going, and again while it's getting started.
async function check(of, tries = 5) {
  clearTimeout(timer)
  if (!live(of)) return
  try {
    const { data } = await liveAPI.getCaptions(sip.sipCallId())
    if (!live(of)) return
    Object.assign(captions, { mode: data.mode || 'off', state: data.state || '', error: data.error || '' })
  } catch { /* the lines still come */ }
  const settled = ['streaming', 'failed'].includes(captions.state) || (captions.mode !== 'automatic' && captions.state !== 'starting')
  if (live(of) && !settled && tries > 1) timer = setTimeout(() => check(of, tries - 1), 2000)
}

function heard(msg) {
  const side = sideOf(msg.data, sip.sipCallId())
  if (side < 0) return
  if (msg.type === 'transcript' && typeof msg.data.text === 'string') {
    captions.lines = withLine(captions.lines, msg.data, { mine: msg.data.track === side })
    if (captions.state !== 'streaming') Object.assign(captions, { state: 'streaming', error: '' })
  } else if (msg.type === 'transcript_end') {
    check(call, 1)
  }
}

function listen(of) {
  const token = localStorage.getItem('token')
  if (!live(of) || !token) return
  const ws = new WebSocket(socketUrl('/ws/notifications', { tenant: activeTenantId() || '' }))
  socket = ws
  ws.onopen = () => ws.send(JSON.stringify({ type: 'auth', token }))
  ws.onmessage = (e) => {
    try { heard(JSON.parse(e.data)) } catch { /* not ours */ }
  }
  ws.onclose = () => {
    if (socket === ws) retry = setTimeout(() => listen(of), 3000)
  }
}

function end() {
  call = null
  clearTimeout(timer)
  clearTimeout(retry)
  const ws = socket
  socket = null
  ws?.close()
  Object.assign(captions, empty())
}

export function followCaptions() {
  const { isModuleEnabled } = useModules()
  const talking = () => [CallState.ESTABLISHED, CallState.HOLDING].includes(sip.state.callState)
  watch(() => (talking() && isModuleEnabled('transcription') ? sip.currentCall.id : null), (id) => {
    end()
    if (!id) return
    call = id
    listen(id)
    timer = setTimeout(() => check(id), 1000) // once both sides are connected
  }, { immediate: true })
  onScopeDispose(end)
}

// turnCaptions starts or stops them on this call, and throws what went wrong.
export async function turnCaptions(on) {
  const of = call
  captions.busy = true
  try {
    await (on ? liveAPI.startCaptions(sip.sipCallId()) : liveAPI.stopCaptions(sip.sipCallId()))
  } finally {
    await check(of)
    captions.busy = false
  }
}
