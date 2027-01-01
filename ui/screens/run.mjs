// Pictures of every admin page, tab and form, grouped as the menu is, with
// a list of common faults. See README.md. Needs only Node 22+ and a Chrome.
import { spawn } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { homedir, tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { PAGES } from './pages.mjs'
import { audit } from './audit.mjs'

const env = process.env
const BASE = (env.SCREENS_URL || 'http://127.0.0.1:5173').replace(/\/$/, '')
const OUT = resolve(env.SCREENS_OUT || join(tmpdir(), 'callsign-screens'))
const TENANT = env.SCREENS_TENANT || '1'
const WIDTH = Number(env.SCREENS_WIDTH || 1440)
const HEIGHT = WIDTH < 768 ? 812 : 900
const PORTAL = env.SCREENS_PORTAL // an extension's sign-in, as 201@example.test: the user portal instead
const ONLY = new RegExp(process.argv[2] || '.', 'i')
const local = /^(localhost|127\.0\.0\.1|\[::1\]|.*\.(localhost|test))$/
if (!local.test(new URL(BASE).hostname)) fail('SCREENS_URL must be on this machine: the run opens forms on every page')
const [USER, PASS] = PORTAL ? [PORTAL, env.SCREENS_PORTAL_PASS] : [env.SCREENS_USER, env.SCREENS_PASS]
if (!USER || !PASS) fail('Set SCREENS_USER and SCREENS_PASS to a system admin of a test server, or SCREENS_PORTAL and SCREENS_PORTAL_PASS to an extension')

function fail(text) { console.error(text); process.exit(1) }

function chrome() {
  if (env.CHROME) return env.CHROME
  const found = ['/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser']
  for (const cache of [join(homedir(), 'Library/Caches/ms-playwright'), join(homedir(), '.cache/ms-playwright')]) {
    if (!existsSync(cache)) continue
    for (const d of readdirSync(cache).filter((x) => x.startsWith('chromium_headless_shell')).sort().reverse()) {
      for (const sub of readdirSync(join(cache, d))) found.unshift(join(cache, d, sub, 'chrome-headless-shell'), join(cache, d, sub, 'headless_shell'))
    }
  }
  return found.find(existsSync) || fail('No Chrome found: set CHROME to its path')
}

const wait = (ms) => new Promise((r) => setTimeout(r, ms))
const profile = mkdtempSync(join(tmpdir(), 'screens-'))
const proc = spawn(chrome(), ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`, '--hide-scrollbars', '--mute-audio', 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] })
const endpoint = await new Promise((ok, no) => {
  let text = ''
  proc.stderr.on('data', (d) => { text += d; const m = /ws:\/\/\S+/.exec(text); if (m) ok(m[0]) })
  proc.on('exit', () => no(new Error('Chrome stopped: ' + text.slice(-300))))
  setTimeout(() => no(new Error('Chrome did not start')), 15000)
})

// One socket to the browser; each tab is a session on it.
const ws = new WebSocket(endpoint)
await new Promise((ok, no) => { ws.onopen = ok; ws.onerror = no })
let next = 0
const waiting = new Map(), tabs = new Map()
ws.onmessage = ({ data }) => {
  const m = JSON.parse(data)
  if (m.id) { const w = waiting.get(m.id); waiting.delete(m.id); m.error ? w.no(new Error(m.error.message)) : w.ok(m.result) }
  else tabs.get(m.sessionId)?.event(m.method, m.params)
}
const send = (method, params = {}, sessionId) => new Promise((ok, no) => {
  waiting.set(++next, { ok, no })
  ws.send(JSON.stringify({ id: next, method, params, sessionId }))
})

class Tab {
  static async open() {
    const t = new Tab()
    const { targetId } = await send('Target.createTarget', { url: 'about:blank' })
    t.id = (await send('Target.attachToTarget', { targetId, flatten: true })).sessionId
    tabs.set(t.id, t)
    t.reset()
    for (const d of ['Page', 'Runtime', 'Network']) await t.cmd(`${d}.enable`)
    await t.size(HEIGHT)
    return t
  }
  cmd(method, params) { return send(method, params, this.id) }
  reset() { this.errors = []; this.busy = new Set(); this.last = Date.now() }
  size(height) { return this.cmd('Emulation.setDeviceMetricsOverride', { width: WIDTH, height, deviceScaleFactor: 1, mobile: WIDTH < 768 }) }
  event(method, p) {
    if (method === 'Network.requestWillBeSent' && p.type !== 'EventSource') { this.busy.add(p.requestId); this.last = Date.now() }
    if (method === 'Network.loadingFinished' || method === 'Network.loadingFailed') { this.busy.delete(p.requestId); this.last = Date.now() }
    if (method === 'Network.responseReceived' && p.response.status >= 400) this.errors.push(`${p.response.status} ${new URL(p.response.url).pathname}`)
    if (method === 'Runtime.exceptionThrown') this.errors.push('script: ' + (p.exceptionDetails.exception?.description || p.exceptionDetails.text).split('\n')[0])
    if (method === 'Runtime.consoleAPICalled' && ['error', 'warning'].includes(p.type)) {
      const text = p.args.map((a) => a.value ?? a.description ?? '').join(' ').split('\n')[0]
      if (/Vue warn|TypeError|ReferenceError/.test(text)) this.errors.push('console: ' + text.slice(0, 200))
    }
    if (method === 'Page.javascriptDialogOpening') { this.errors.push('browser dialog: ' + p.message); this.cmd('Page.handleJavaScriptDialog', { accept: false }).catch(() => {}) }
  }
  async settle(max = 6000) {
    const end = Date.now() + max
    await wait(150)
    while (Date.now() < end && (this.busy.size || Date.now() - this.last < 250)) await wait(50)
    await wait(200) // let transitions finish
  }
  async run(fn, ...args) {
    const r = await this.cmd('Runtime.evaluate', { expression: `(${fn})(...${JSON.stringify(args)})`, awaitPromise: true, returnByValue: true })
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text)
    return r.result.value
  }
  async until(fn, max = 15000) {
    for (const end = Date.now() + max; Date.now() < end; await wait(100)) if (await this.run(fn).catch(() => false)) return true
    return false
  }
  async go(path) {
    this.reset()
    await this.size(HEIGHT)
    await this.cmd('Page.navigate', { url: BASE + path })
    await this.until(() => !!document.querySelector('main')?.innerText.trim() || location.pathname.includes('login'))
    await this.settle()
  }
  async picture(file) {
    // Grow the window to the page's length, so one picture shows all of it.
    // With a dialog open only the dialog counts: it's centred in the window.
    const tall = await this.run(() => Math.max(...[...document.querySelectorAll([...document.querySelectorAll('.modal-overlay')].some((e) => e.offsetWidth)
      ? '.modal-overlay, .modal-overlay *:not(textarea)' : 'html, body, main, main *, [class*=content]')]
      .filter((e) => e.scrollHeight > e.clientHeight + 4 && /auto|scroll/.test(getComputedStyle(e).overflowY)).map((e) => e.scrollHeight - e.clientHeight), 0))
    if (tall) { await this.size(Math.min(HEIGHT + tall, 3200)); await wait(150) }
    const { data } = await this.cmd('Page.captureScreenshot', { format: 'jpeg', quality: 80 })
    writeFileSync(join(OUT, file), Buffer.from(data, 'base64'))
    if (tall) await this.size(HEIGHT)
  }
}

// What a page offers to open: its tabs, its "New" button and the first "Edit".
const offers = () => {
  const seen = (e) => e.offsetParent && !e.disabled
  const root = document.querySelector('[class*=modal-overlay]') || document.querySelector('main') || document.body
  const text = (e) => (e.innerText || e.getAttribute('aria-label') || e.title || '').trim().replace(/\s+/g, ' ')
  const isTab = (e) => e.matches('[role=tab], .tab, .tab-btn, [class~=tab-button], .tabs > button, .modal-tab')
  const out = { tabs: [], add: [], edit: [] }
  const buttons = [...root.querySelectorAll('button, a[href], [role=tab]')].filter(seen).filter((e) => !e.closest('aside, nav.sidebar'))
  buttons.forEach((e) => {
    const t = text(e)
    if (isTab(e)) out.tabs.push(t)
    else if (/^\+?\s*(add|new|create|upload|invite|import)\b/i.test(t) && t.length < 40) out.add.push(t)
    else if (/^(edit|configure|manage|details)$/i.test(t) || /^edit\b/i.test(e.title || e.getAttribute('aria-label') || '')) out.edit.push(t || e.title || e.getAttribute('aria-label'))
  })
  out.tabs = [...new Set(out.tabs)]; out.add = [...new Set(out.add)]; out.edit = out.edit.slice(0, 1)
  return out
}
const press = (label, tab) => {
  const root = document.querySelector('[class*=modal-overlay]') || document.querySelector('main') || document.body
  const text = (e) => (e.innerText || '').trim().replace(/\s+/g, ' ')
  const all = [...root.querySelectorAll('button, a[href], [role=tab]')].filter((e) => e.offsetParent && !e.disabled)
  const isTab = (e) => e.matches('[role=tab], .tab, .tab-btn, [class~=tab-button], .tabs > button, .modal-tab')
  const b = all.find((e) => isTab(e) === tab && [text(e), e.title, e.getAttribute('aria-label')].includes(label))
  b?.click()
  return !!b
}

const shots = []
const slug = (s) => s.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')
async function shoot(tab, page, state) {
  const file = `${slug(`${page.area}-${page.group}-${page.name}-${state}`)}.jpg`
  const found = await tab.run(audit)
  await tab.picture(file)
  shots.push({ ...page, state, file, url: await tab.run(() => location.pathname), faults: found.faults, look: found.look, errors: [...new Set(tab.errors)] })
}
async function withTabs(tab, page, state) {
  await shoot(tab, page, state)
  const { tabs: list } = await tab.run(offers)
  for (const t of list.slice(1)) {
    if (!(await tab.run(press, t, true))) continue
    await tab.settle()
    await shoot(tab, page, `${state} / ${t}`)
  }
}
async function visit(tab, page) {
  const path = page.path.replace(':t', TENANT)
  await tab.go(path)
  const { add, edit } = await tab.run(offers)
  await withTabs(tab, page, 'page')
  for (const label of page.look ? [] : [...add, ...edit]) {
    await tab.go(path)
    if (!(await tab.run(press, label, false))) continue
    await tab.settle()
    await withTabs(tab, page, label)
  }
}

try {
  rmSync(OUT, { recursive: true, force: true })
  mkdirSync(OUT, { recursive: true })
  const first = await Tab.open()
  await first.go(PORTAL ? '/login' : '/admin/login')
  await first.until(() => !!document.querySelector('input[type=password]'))
  await first.run((u, p) => {
    const [user, pass] = [document.querySelector('input:not([type=password]):not([type=checkbox])'), document.querySelector('input[type=password]')]
    for (const [e, v] of [[user, u], [pass, p]]) { e.value = v; e.dispatchEvent(new Event('input')) }
    setTimeout(() => pass.form.requestSubmit(), 50)
  }, USER, PASS)
  if (!(await first.until(() => !location.pathname.includes('login')))) {
    await first.picture('sign-in.jpg')
    throw new Error('The sign-in was refused: see sign-in.jpg')
  }

  const queue = PAGES.filter((p) => (p.area === 'Portal') === !!PORTAL).filter((p) => ONLY.test(`${p.area} ${p.group} ${p.name}`))
  const order = new Map(queue.map((p, i) => [p.path, i]))
  const work = async (tab) => {
    for (let p; (p = queue.shift());) {
      try { await visit(tab, p) } catch (e) { shots.push({ ...p, state: 'failed', errors: [e.message], faults: {} }) }
      process.stdout.write('.')
    }
  }
  await Promise.all([work(first), work(await Tab.open()), work(await Tab.open()), work(await Tab.open())])
  shots.sort((a, b) => order.get(a.path) - order.get(b.path))
  writeFileSync(join(OUT, 'report.json'), JSON.stringify(shots, null, 1))
  writeFileSync(join(OUT, 'index.html'), gallery())
  console.log(`\n${shots.length} pictures: ${join(OUT, 'index.html')}`)
} catch (e) {
  console.error('\n' + e.message)
  process.exitCode = 1
} finally {
  ws.close()
  proc.kill()
  await wait(500)
  rmSync(profile, { recursive: true, force: true })
}

function gallery() {
  const esc = (s) => String(s).replace(/[&<>"]/g, (c) => `&#${c.charCodeAt(0)};`)
  let html = '<!doctype html><meta charset=utf-8><title>CallSign screens</title><style>body{font:14px system-ui;margin:24px;background:#f1f5f9}h2{margin-top:40px}section{display:grid;grid-template-columns:repeat(auto-fill,minmax(420px,1fr));gap:16px}figure{margin:0;background:#fff;padding:10px;border-radius:8px}img{width:100%;height:280px;object-fit:cover;object-position:top;border:1px solid #e2e8f0}.f{color:#b45309;font-size:12px}.e{color:#b91c1c;font-size:12px}</style><h1>CallSign screens</h1>'
  let group = ''
  for (const s of shots) {
    const g = `${s.area}: ${s.group}`
    if (g !== group) { html += `${group ? '</section>' : ''}<h2>${esc(g)}</h2><section>`; group = g }
    const faults = Object.entries(s.faults || {}).map(([k, v]) => `${k}: ${v.length} (${v.slice(0, 3).join('; ')})`)
    html += `<figure><a href="${s.file || '#'}"><img loading=lazy src="${s.file || ''}"></a><figcaption><b>${esc(s.name)}</b> ${esc(s.state)}${faults.map((f) => `<div class=f>${esc(f)}</div>`).join('')}${(s.errors || []).map((f) => `<div class=e>${esc(f)}</div>`).join('')}</figcaption></figure>`
  }
  return html + '</section>'
}
