// Every menu entry, link and picture leads to a page that is there.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync, readdirSync } from 'node:fs'
import { load } from './load.js'
import { PAGES } from '../screens/pages.mjs'

const { default: router } = await load('router.js')
const { TENANT_MENU, SYSTEM_MENU } = await load('components/layout/menus.js')
const items = (menu) => menu.flatMap((g) => g.items)

const pageAt = (path) => {
  const found = router.resolve(path)
  return found.matched.length && !String(found.name).endsWith('NotFound') ? found : null
}

test('an address with no page shows "no page here", in the right frame', () => {
  for (const [path, name] of [['/nowhere', 'PortalNotFound'], ['/conferences/schedule', 'PortalNotFound'],
    ['/system/nowhere', 'SystemNotFound'], ['/t/3/admin/nowhere/5', 'TenantNotFound']]) {
    assert.equal(router.resolve(path).name, name, path)
  }
})

test('menu entries have pages', () => {
  for (const i of items(TENANT_MENU)) assert.ok(pageAt(`/t/3${i.to}`), i.to)
  for (const i of items(SYSTEM_MENU)) assert.ok(pageAt(i.to), i.to)
})

test('tenant menu entries say which area opens them', () => {
  for (const i of items(TENANT_MENU)) assert.ok(i.area, i.to)
})

test('menu names are not used twice in one menu', () => {
  for (const menu of [TENANT_MENU, SYSTEM_MENU]) {
    const names = items(menu).map((i) => i.label)
    assert.deepEqual(names.filter((n, i) => names.indexOf(n) !== i), [])
  }
})

test('links in the pages lead somewhere', () => {
  const src = new URL('../src/', import.meta.url)
  const dead = []
  let seen = 0
  for (const file of readdirSync(src, { recursive: true }).filter((f) => /\.(vue|js)$/.test(f))) {
    const text = readFileSync(new URL(file, src), 'utf8')
    // to="/…", router.push('/…') and push(`/…/${id}`); a variable part stands for an id
    for (const m of text.matchAll(/(?:\sto=|:to=["']|back-to=|\.(?:push|replace)\()["'`]+(\/[^"'`]*)/g)) {
      const path = m[1].replace(/\$\{[^}]*\}/g, '1').split(/[?#]/)[0]
      if (path.includes('$') || path.startsWith('/api')) continue
      seen++
      if (!pageAt(path.startsWith('/admin') && path !== '/admin/login' ? `/t/3${path}` : path)) dead.push(`${file}: ${m[1]}`)
    }
  }
  assert.ok(seen > 150, `found only ${seen} links`)
  assert.deepEqual(dead, [])
})

test('the screenshot tool knows every menu entry, and only pages that are there', () => {
  const shown = PAGES.map((p) => p.path.replace('/t/:t', '').split(/[?#]/)[0])
  for (const i of [...items(TENANT_MENU), ...items(SYSTEM_MENU)]) assert.ok(shown.includes(i.to), `${i.to} isn't in screens/pages.mjs`)
  for (const p of PAGES) assert.ok(pageAt(p.path.replace(':t', '3')), p.path)
})
