// The ring for an incoming call. One looped sound rather than timed beeps:
// browsers slow timers down in a window left in the background.
let ctx = null
let ring = null

function context() {
  const Ctx = window.AudioContext || window.webkitAudioContext
  if (!ctx && Ctx) ctx = new Ctx()
  return ctx
}

// Two soft notes twice, then quiet: 3 s.
function sound(c) {
  const rate = c.sampleRate
  const buffer = c.createBuffer(1, rate * 3, rate)
  const out = buffer.getChannelData(0)
  for (const [at, hz] of [[0, 659], [0.2, 784], [0.5, 659], [0.7, 784]]) {
    for (let i = 0; i < rate * 0.45; i++) {
      const t = i / rate
      out[Math.floor(at * rate) + i] += 0.22 * Math.min(1, t * 80) * Math.exp(-t * 8) *
        (Math.sin(2 * Math.PI * hz * t) + 0.3 * Math.sin(4 * Math.PI * hz * t))
    }
  }
  return buffer
}

// A browser stays silent until the page has been clicked or typed in once.
export function readyRinger() {
  const wake = () => {
    const c = context()
    if (!c || c.state === 'running') return done()
    c.resume().then(done, () => {})
  }
  const done = () => ['pointerdown', 'keydown'].forEach((e) => window.removeEventListener(e, wake))
  ;['pointerdown', 'keydown'].forEach((e) => window.addEventListener(e, wake))
}

export function startRing() {
  stopRing()
  const c = context()
  if (!c) return
  if (c.state !== 'running') c.resume().catch(() => {})
  ring = c.createBufferSource()
  ring.buffer = sound(c)
  ring.loop = true
  ring.connect(c.destination)
  ring.start()
  navigator.vibrate?.([400, 200, 400, 1000, 400, 200, 400])
}

export function stopRing() {
  if (!ring) return
  ring.stop()
  ring.disconnect()
  ring = null
  navigator.vibrate?.(0)
}
