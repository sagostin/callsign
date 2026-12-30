// Runs in the page: faults that can be measured, and how the page is styled.
export const audit = () => {
  const root = document.querySelector('[class*=modal-overlay]') || document.querySelector('main') || document.body
  const seen = (e) => { const r = e.getBoundingClientRect(); return r.width > 1 && r.height > 1 && getComputedStyle(e).visibility !== 'hidden' }
  const name = (e) => (e.innerText || e.placeholder || e.name || e.className || e.tagName).toString().trim().replace(/\s+/g, ' ').slice(0, 50)
  const faults = {}
  const add = (kind, what) => { (faults[kind] ||= []).includes(what) || faults[kind].push(what) }

  for (const e of root.querySelectorAll('input:not([type=hidden]), select, textarea')) {
    if (!seen(e)) continue
    if (!(e.labels?.length || e.getAttribute('aria-label') || e.getAttribute('aria-labelledby') || e.title)) {
      add('field without a linked label', e.closest('.form-group, .field, div')?.querySelector('label')?.innerText?.trim() || name(e))
    }
  }
  for (const e of root.querySelectorAll('button, a[href]')) {
    if (seen(e) && !e.innerText.trim() && !e.getAttribute('aria-label') && !e.title) add('button without a name', e.className || e.tagName)
  }
  for (const e of root.querySelectorAll('*')) {
    if (!seen(e)) continue
    const s = getComputedStyle(e)
    if (!e.children.length && e.scrollWidth > e.clientWidth + 2 && s.overflowX === 'hidden' && s.textOverflow !== 'ellipsis' && !/INPUT|SELECT|TEXTAREA/.test(e.tagName)) add('text cut off', name(e))
    if (e.scrollWidth > e.clientWidth + 8 && /auto|scroll/.test(s.overflowX)) add('scrolls sideways', e.className || e.tagName)
  }
  const links = [...root.querySelectorAll('button, a')].filter((e) => seen(e) && e.innerText.trim())
  links.forEach((a, i) => {
    const b = links[i + 1]
    if (!b || a.parentElement !== b.parentElement) return
    const [p, q] = [a, b].map((e) => { const r = document.createRange(); r.selectNodeContents(e); return r.getBoundingClientRect() })
    const bare = [a, b].every((e) => { const s = getComputedStyle(e); return s.borderTopWidth === '0px' && s.backgroundColor === 'rgba(0, 0, 0, 0)' })
    if (bare && Math.abs(p.top - q.top) < 6 && q.left - p.right < 10) add('actions run together', `${name(a)} ${name(b)}`)
  })
  const edge = innerWidth + 1
  for (const e of root.querySelectorAll('button, input, select, h1, h2, h3, h4, p, [class*=stat-]')) {
    if (seen(e) && e.getBoundingClientRect().right > edge && !e.closest('[style*=overflow], table, [class*=scroll], [class*=table], [class*=list], [class*=tabs], .cmap-view')) add('runs off the page', name(e))
  }
  for (const e of root.querySelectorAll('[class*=stat-card]')) if (seen(e) && e.scrollWidth > e.clientWidth + 2) add('card too narrow', name(e))
  const words = root.innerText || ''
  for (const m of words.match(/\b(undefined|NaN|\[object Object\]|Invalid Date|null)\b/g) || []) add('raw value shown', m)
  for (const line of words.split('\n')) if (/\bgateways?\b/i.test(line)) add('says gateway', line.trim().slice(0, 80))
  if (root.matches('[class*=modal-overlay]')) {
    const box = root.firstElementChild?.getBoundingClientRect()
    if (box && (box.bottom > innerHeight + 1 || box.top < -1)) add('dialog taller than the window', `${Math.round(box.height)}px`)
  }
  const h = [...root.querySelectorAll('h1, h2')].find(seen)
  const primary = [...root.querySelectorAll('[class*=btn-primary]')].find(seen)
  const input = [...root.querySelectorAll('input[type=text], select')].find(seen)
  const css = (e, ...p) => e ? p.map((x) => getComputedStyle(e)[x]).join(' ') : ''
  return { faults, look: { heading: h ? `${h.tagName} ${css(h, 'fontSize', 'fontWeight')}` : 'none', button: css(primary, 'backgroundColor', 'height', 'borderRadius', 'fontSize'), field: css(input, 'height', 'fontSize', 'borderRadius') } }
}
