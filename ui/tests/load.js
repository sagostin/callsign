// Loads modules of src/ through Vite, as the app gets them ("@/…" paths,
// .vue files), with the few browser things they touch at load time.
import { createServer } from 'vite'
import { after } from 'node:test'
import { fileURLToPath } from 'node:url'

const store = () => {
  const m = new Map()
  return { getItem: (k) => m.get(k) ?? null, setItem: (k, v) => m.set(k, String(v)), removeItem: (k) => m.delete(k), clear: () => m.clear() }
}
const set = (name, value) => Object.defineProperty(globalThis, name, { value, configurable: true, writable: true })
set('localStorage', store())
set('sessionStorage', store())
const location = new URL('http://pbx.test/')
set('location', location)
const events = { addEventListener() {}, removeEventListener() {}, dispatchEvent: () => true }
set('history', { state: null, replaceState() {}, pushState() {} })
set('window', { location, history, localStorage, sessionStorage, innerWidth: 1280, ...events })
set('document', { hidden: false, createElement: () => ({}), querySelector: () => null, ...events })

const vite = await createServer({
  root: fileURLToPath(new URL('..', import.meta.url)),
  server: { middlewareMode: true, hmr: false, ws: false, watch: null },
  optimizeDeps: { noDiscovery: true },
  appType: 'custom', logLevel: 'error',
})
after(() => vite.close())

export const load = (path) => vite.ssrLoadModule(`/src/${path}`)
