// The note of the softphone's own call. phone.js starts it, so what's written
// carries on across pages, and after the call until the next one.
import { reactive, watch, onScopeDispose } from 'vue'
import { getSipService, CallState } from './sipService'
import { extensionPortalAPI } from './api'
import { noteDraft } from '@/utils/callNote'

const sip = getSipService()

// draft: null when there is no call to write about. live: it's still going on.
export const callNote = reactive({ draft: null, live: false, with: '', results: [] })

let call = null
let timer = null

async function open(of, tries = 5) {
  clearTimeout(timer)
  if (of !== call) return
  try {
    const [{ data: note, _meta }, { data: results }] = await Promise.all([
      extensionPortalAPI.getCallNote(sip.sipCallId()), extensionPortalAPI.getCallResults()])
    if (of !== call) return
    const send = (n) => extensionPortalAPI.saveCallNote(note.call_id, { ...n, pass: _meta.pass }).then((r) => r.data)
    Object.assign(callNote, { draft: reactive(noteDraft(note, send)), results, live: true,
      with: sip.currentCall.remoteName || sip.currentCall.remoteNumber || '' })
  } catch {
    // The PBX may not list the call yet.
    if (of === call && tries > 1) timer = setTimeout(() => open(of, tries - 1), 2000)
  }
}

export function closeCallNote() {
  callNote.draft = null
}

// What's written is saved when the call ends, so it goes out with its record.
// Never over someone else's: that's for the person to say.
function keep() {
  const d = callNote.draft
  if (d?.changed() && !d.clash) d.save()
}

export function followCallNote() {
  const talking = () => [CallState.ESTABLISHED, CallState.HOLDING].includes(sip.state.callState)
  watch(() => (talking() ? sip.currentCall.id : null), (id) => {
    keep()
    call = id
    callNote.live = false
    clearTimeout(timer)
    if (!id) return
    closeCallNote()
    timer = setTimeout(() => open(id), 500)
  }, { immediate: true })
  onScopeDispose(() => {
    keep()
    call = null
    clearTimeout(timer)
    closeCallNote()
  })
}
