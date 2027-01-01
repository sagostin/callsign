// What an admin in a permission group sees, and which tenant a page is for.
import { test, beforeEach } from 'node:test'
import assert from 'node:assert/strict'
import { load } from './load.js'

const { allows, menuItemOf, insteadOf } = await load('services/access.js')
const t = await load('services/tenantContext.js')
const { accessSummary } = await load('views/admin/permissionGroupText.js')
const inGroup = (areas) => ({ role: 'tenant_admin', access: { full: false, group: 'Front desk', areas } })

test('only an admin in a group is limited', () => {
  for (const user of [null, { role: 'system_admin' }, { role: 'tenant_admin' }, { role: 'tenant_admin', access: { full: true } }]) {
    assert.ok(allows(user, 'outbound', 'manage'))
  }
})

test('seeing is not changing', () => {
  const u = inGroup({ hours: 'manage', numbers: 'view' })
  assert.ok(allows(u, 'hours') && allows(u, 'hours', 'manage') && allows(u, 'numbers'))
  assert.ok(!allows(u, 'numbers', 'manage'))
  assert.ok(!allows(u, 'outbound'))
  assert.ok(!allows(u, 'full'))
  assert.ok(allows(u, ['live', 'numbers'])) // any one will do
})

test("a page belongs to the menu entry with the longest path before it", () => {
  assert.equal(menuItemOf('/t/3/admin/devices/templates/5').to, '/admin/devices/templates')
  assert.equal(menuItemOf('/t/3/admin/devices/7').to, '/admin/devices')
  assert.equal(menuItemOf('/t/3/admin/').to, '/admin')
  assert.equal(menuItemOf('/t/3/admin/numbers/9').to, '/admin/routing')
})

test("someone is sent from a page they can't see to one they can", () => {
  assert.equal(insteadOf('/t/3/admin/time-conditions', inGroup({ hours: 'view' })), '')
  assert.equal(insteadOf('/t/3/admin/own-trunks', inGroup({ hours: 'view' })), '/admin/call-flows')
  assert.equal(insteadOf('/t/3/admin/own-trunks', inGroup({})), '/admin/account')
})

test('a group in a sentence', () => {
  const areas = [{ key: 'hours', label: 'Hours' }, { key: 'live', label: 'Live calls' }]
  assert.equal(accessSummary({ areas: { hours: 'manage', live: 'view' } }, areas), 'Changes hours. Sees live calls.')
  assert.equal(accessSummary({ areas: { hours: 'manage', live: 'manage' } }, areas), 'Changes everything a group can open.')
  assert.equal(accessSummary({ areas: {} }, areas), '')
})

beforeEach(() => t.forgetTenant())

test("a page's requests are for the tenant in its address", () => {
  t.setTenant(8, 'Other')
  assert.equal(t.activeTenantId('/t/3/admin/extensions'), '3')
  assert.equal(t.activeTenantId('/voicemail'), '8')
  assert.equal(t.activeTenantId('/system/tenants'), null)
  assert.equal(t.isSystemPath('/systematic'), false)
})

test('old links get the tenant, other paths are left alone', () => {
  assert.equal(t.scopedAdminPath('/admin/extensions/5?tab=x', 3), '/t/3/admin/extensions/5?tab=x')
  assert.equal(t.scopedAdminPath('/admin', 3), '/t/3/admin')
  for (const same of ['/admin/login', '/administer', '/system', '/t/4/admin']) assert.equal(t.scopedAdminPath(same, 3), same)
})

test('a tab keeps its own tenant', () => {
  t.setTenant(3)
  localStorage.setItem('tenantId', '9') // another tab
  assert.equal(t.getTenantId(), '3')
  t.forgetTenant()
  assert.equal(t.getTenantId(), null)
})
