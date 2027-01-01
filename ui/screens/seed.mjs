// Makes a tenant with one or more of everything, so the pictures show pages
// in use. "node seed.mjs up" prints its id; "node seed.mjs down <id>" deletes it.
const BASE = (process.env.SCREENS_URL || 'http://127.0.0.1:5173').replace(/\/$/, '')
if (!/^(localhost|127\.0\.0\.1|\[::1\]|.*\.(localhost|test))$/.test(new URL(BASE).hostname)) { console.error('SCREENS_URL must be on this machine'); process.exit(1) }
let token = '', tenant = ''
async function call(method, path, body) {
  const r = await fetch(BASE + '/api' + path, { method, headers: { 'Content-Type': 'application/json', ...(token && { Authorization: 'Bearer ' + token }), ...(tenant && { 'X-Tenant-ID': String(tenant) }) }, body: body && JSON.stringify(body) })
  const text = await r.text()
  let d = {}; try { d = JSON.parse(text) } catch { d = { error: text } }
  return { status: r.status, ok: r.ok, data: d.data ?? d, error: d.error || d.message }
}
async function make(path, body) {
  const r = await call('POST', path, body)
  if (!r.ok) console.error(`${path}: ${r.status} ${r.error}`)
  return r.data?.id
}
const signIn = await call('POST', '/auth/admin/login', { username: process.env.SCREENS_USER, password: process.env.SCREENS_PASS })
token = signIn.data?.token
if (!token) { console.error('The sign-in was refused'); process.exit(1) }

const NAME = 'Screens Example Ltd'
if (process.argv[2] === 'down') {
  const id = process.argv[3]
  const t = await call('GET', `/system/tenants/${id}`)
  if (t.data?.name !== NAME) { console.error(`Tenant ${id} isn't the example tenant; left alone`); process.exit(1) }
  const r = await call('DELETE', `/system/tenants/${id}`, { confirm: NAME })
  console.log(r.status, r.error || 'deleted')
  process.exit(r.ok ? 0 : 1)
}

const id = await make('/system/tenants', { name: NAME, domain: `screens-${Date.now().toString(36)}.test`, description: 'Sample data for screenshots', enabled: true })
if (!id) process.exit(1)
tenant = id
const london = await make('/tenant/locations', { name: 'London office', address1: '1 Example Street', city: 'London', zip_code: 'EC1A 1AA', country: 'GB', is_default: true })
const classes = Object.fromEntries(((await call('GET', '/classes-of-service')).data || []).map(c => [c.key, c.id]))
const sales = await make('/extension-profiles', { name: 'Sales', color: '#22c55e', class_of_service_id: classes.every_call, tags: ['sales'], permissions: { portal: true, forward_outside: true }, call_handling: { ring_timeout: 25 } })
await make('/extension-profiles', { name: 'Lobby phones', color: '#f59e0b', class_of_service_id: classes.internal_only, permissions: { portal: false } })
const people = [['201', 'Priya', 'Raman'], ['202', 'Tomás', 'Oliveira'], ['203', 'Ingrid', 'Solheim'], ['204', 'Front', 'Desk'], ['205', 'Meeting', 'Room']]
const ext = []
for (const [n, first, last] of people) {
  ext.push(await make('/extensions', { extension: n, enabled: true, directory_first_name: first, directory_last_name: last, effective_caller_id_name: `${first} ${last}`, voicemail_enabled: true, web_password: process.env.SCREENS_PORTAL_PASS, tags: n === '205' ? ['room'] : [], profile_id: n < '203' ? sales : null }))
}
await make(`/extensions/${ext[0]}/call-rules`, { name: 'After hours', enabled: true, events: { any_call: true }, conditions: [{ type: 'time_of_day', op: 'not_between', value: '09:00-17:30' }], action_type: 'voicemail' })
await make('/devices', { mac: '00155D0A0B01', name: 'Front desk phone', manufacturer: 'yealink', model: 'T54W', enabled: true })
await make('/device-profiles', { name: 'Desk phones', manufacturer: 'yealink', enabled: true })
await make('/numbers', { destination_number: '+442079460101', description: 'Main line', destination_type: 'extension', destination_target: '201', enabled: true })
await make('/numbers', { destination_number: '+442079460102', description: 'Sales', destination_type: 'extension', destination_target: '202', enabled: true })
await make('/ring-groups', { name: 'Sales team', extension: '301', strategy: 'simultaneous', ring_timeout: 25, enabled: true, destinations: [{ destination: '201', enabled: true }, { destination: '202', enabled: true }] })
await make('/queues', { name: 'support', extension: '401', strategy: 'longest-idle-agent', enabled: true })
await make('/ivr/menus', { name: 'Main menu', extension: '501', timeout: 5, enabled: true, options: [{ digits: '1', action: 'extension', destination: '201' }] })
await make('/conferences', { name: 'Weekly meeting', extension: '601', enabled: true })
const hol = await make('/holidays', { name: 'Bank holidays', enabled: true, dates: [{ date: '2027-01-01', name: "New Year's Day" }] })
await make('/time-conditions', { name: 'Office hours', extension: '701', weekdays: [1, 2, 3, 4, 5], start_time: '09:00', end_time: '17:30', holiday_list_id: hol, match_dest_type: 'extension', match_dest_value: '201', nomatch_dest_type: 'voicemail', nomatch_dest_value: '201', enabled: true })
await make('/call-flows', { name: 'Day and night', extension: '702', enabled: true, destinations: [{ label: 'Day', dest_type: 'extension', dest_value: '201' }, { label: 'Night', dest_type: 'voicemail', dest_value: '201' }] })
await make('/page-groups', { name: 'All desks', extension: '801', enabled: true, destinations: [{ destination: '201' }, { destination: '204' }] })
await make('/speed-dials', { name: 'Suppliers', prefix: '*0', enabled: true, entries: [{ slot: 1, label: 'Courier', destination: '+442079460199' }] })
await make('/bridges', { name: 'Door intercom', extension: '901', address: 'door@192.0.2.10', enabled: true })
await make('/account-codes', { name: 'Project Alpha', account_code: '441000', pin: '4410', enabled: true })
await make('/number-lists', { name: 'Local numbers', country: 'GB', numbers: '+4420\n+44161' })
await make('/wakeup-calls', { extension: '205', time: '07:30', recurrence: 'daily' })
await make('/contacts', { first_name: 'Amara', last_name: 'Okafor', phone: '+442079460150' })
console.log(id)
