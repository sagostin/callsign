// Settings in words, and what forms refuse before asking the server.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { load } from './load.js'

test('phone numbers are grouped for North America only', async () => {
  const { formatPhoneNumber: f, formatTime } = await load('utils/formatters.js')
  const { locale } = await load('services/locale.js')
  locale.calling_code = '1'
  assert.equal(f('+14155550100'), '+1 (415) 555-0100')
  assert.equal(f('4155550100'), '(415) 555-0100')
  assert.equal(f('+442079460101'), '+442079460101')
  assert.equal(f('442079460101'), '+442079460101')
  assert.equal(f('02079460101'), '02079460101')
  assert.equal(f('201'), '201')
  assert.equal(f(null), '')
  locale.calling_code = '44'
  assert.equal(f('4155550100'), '4155550100')
  assert.equal(formatTime(125), '2:05')
  assert.equal(formatTime(0), '0:00')
})

test("a trunk's address and port", async () => {
  const { splitAddress, joinAddress, portError } = await load('utils/trunkAddress.js')
  assert.deepEqual(splitAddress('sip:sbc.example.test:5080;transport=tcp'), { host: 'sip:sbc.example.test', port: '5080', rest: ';transport=tcp' })
  assert.deepEqual(splitAddress('[2001:db8::1]:5060'), { host: '[2001:db8::1]', port: '5060', rest: '' })
  assert.equal(joinAddress('sbc.example.test;transport=tcp', '5080'), 'sbc.example.test:5080;transport=tcp')
  assert.equal(joinAddress('sbc.example.test:5060', ''), 'sbc.example.test:5060')
  assert.equal(portError('sbc.example.test', '5060'), '')
  assert.match(portError('sbc.example.test', '70000'), /65535/)
  assert.match(portError('sbc.example.test:5060', '5080'), /Keep one/)
})

test('classes of service', async () => {
  const { describeCalls, classChoice, tagList } = await load('views/admin/classText.js')
  assert.equal(describeCalls(''), 'Every call')
  assert.equal(describeCalls('none'), 'Internal and emergency only')
  assert.equal(describeCalls('local,domestic'), 'National calls')
  assert.equal(describeCalls('local,domestic,international'), 'National, international numbers')
  assert.equal(classChoice({ name: 'National calls', toll_allow: 'local,domestic' }), 'National calls')
  assert.equal(classChoice({ name: 'Lobby', toll_allow: 'none' }), 'Lobby (internal and emergency only)')
  assert.deepEqual(tagList('Room, Floor 2,,'), ['room', 'floor-2'])
})

test('routing rules', async () => {
  const { matchText, thenText, changeText } = await load('components/routing/ruleText.js')
  const choices = { trunks: [{ id: 1, name: 'Main' }, { id: 2, name: 'Spare' }], globals: [{ id: 4, name: 'National' }] }
  assert.equal(matchText({ digit_prefix: '+1', digit_min: 11, digit_max: 11 }), '+1… (11 digits)')
  assert.equal(matchText({ digit_min: 7, digit_max: 10 }), 'any 7–10 digits')
  assert.equal(thenText({ action: 'refuse' }, choices), 'Refuse the call')
  assert.equal(thenText({ action: 'global', global_route_id: 4 }, choices), "Provider's route National")
  assert.equal(thenText({ gateway_id: 1, gateway_2_id: 2 }, choices), 'Trunk Main, then Spare')
  assert.equal(thenText({ gateway_id: 9 }, choices), 'Trunk (unavailable)')
  assert.equal(changeText({ strip_digits: 1, prepend_digits: '011' }), 'remove 1, add 011')
})

test('days', async () => {
  const { daysOf, isOutside, numbersToSend } = await load('services/callHandling.js')
  assert.deepEqual(daysOf('mon-fri'), ['mon', 'tue', 'wed', 'thu', 'fri'])
  assert.deepEqual(daysOf('sat-mon'), ['mon', 'sat', 'sun'])
  assert.deepEqual(daysOf('Sunday, wed'), ['wed', 'sun'])
  assert.equal(daysOf('someday'), null)
  assert.ok(isOutside('+14155550100') && !isOutside('201'))
  assert.deepEqual(numbersToSend([{ number: ' 201 ' }, { number: '' }]), [{ number: '201', delay: 0, timeout: 30, confirm: false }])
})

test("a phone's keys", async () => {
  const k = await load('services/phoneKeys.js')
  const key = { line_type: 'blf' }
  k.setLamp(key, 'park', 'slot 3')
  assert.equal(key.blf_extension, 'park+*5703')
  assert.equal(k.lampTarget(key), '3')
  assert.equal(k.describeKey(key), 'Parking slot 3')
  k.setLamp(key, 'dnd', '')
  assert.equal(k.keyProblem(key, true), '')
  assert.notEqual(k.keyProblem(key), '')
  // The phone's own do not disturb gets its extension; what it has already is left out.
  const got = k.keysFromProfile([{ line_type: 'line' }, { line_type: 'blf', blf_extension: '102' }],
    [{ line_type: 'blf', blf_extension: '102' }, { line_type: 'blf', blf_extension: 'dnd+' }, { line_type: 'speed_dial', speed_dial: '911' }], '201')
  assert.deepEqual(got.map((x) => [x.number, x.blf_extension || x.speed_dial]), [[3, 'dnd+201'], [4, '911']])
})

test('caller rules go there and back', async () => {
  const c = await load('services/callerRules.js')
  const [r] = c.rulesFromServer([{ name: 'VIP', callers: ['+14155550100', 'anonymous'], destination_type: 'extension', destination_target: 201 }])
  assert.equal(r.callers, '+14155550100')
  assert.ok(r.hidden)
  assert.deepEqual(c.rulesToServer([r])[0].callers, ['+14155550100', 'anonymous'])
  assert.deepEqual([r.priority, r.skill], ['', null])
  const [w] = c.rulesToServer(c.rulesFromServer([{ name: 'a', callers: [], queue_priority: 'urgent', queue_skill_id: 3 }]))
  assert.deepEqual([w.queue_priority, w.queue_skill_id], ['urgent', 3])
  assert.equal(c.rulesError([r], () => true), '')
  assert.match(c.rulesError([{ ...c.newRule(), name: 'X' }], () => true), /Add the callers/)
  assert.match(c.rulesError([{ ...r, destinationTarget: '' }], () => true), /Choose where/)
})

test("a status is shown only when it's known", async () => {
  const { presenceOf } = await load('composables/extensionStatus.js')
  assert.deepEqual(presenceOf({ presence: 'idle' }), { label: 'Available', type: 'success' })
  assert.deepEqual(presenceOf({ presence: 'dnd' }), { label: 'Do not disturb', type: 'warning' })
  assert.equal(presenceOf({ presence: 'offline' }), null)
  assert.equal(presenceOf(undefined), null)
})

test('call flow form', async () => {
  const { callFlowErrors } = await load('composables/callFlowForm.js')
  const find = (t) => ({ target: t === 'hangup' ? 'none' : 'entity' })
  assert.deepEqual(callFlowErrors({ name: 'Day', extension: '702', destinations: [{ dest_type: 'hangup' }] }, find), {})
  const e = callFlowErrors({ name: ' ', extension: '702', feature_code: '702', destinations: [{ dest_type: 'extension' }] }, find)
  assert.deepEqual(Object.keys(e).sort(), ['feature_code', 'name', 'state0'])
})

test('queue survey goes there and back', async () => {
  const q = await load('services/queueSurvey.js')
  const d = { survey_on: true, survey_days: 7, survey_questions: [{ name: 'Help', text: 'How well?', sound: '' }, { name: 'Speed', text: '', sound: 'recording:4' }] }
  const s = q.surveyFromServer(d)
  assert.deepEqual(q.surveyToServer(s), d)
  assert.equal(q.surveyError(s), '')
  s.questions[1].name = 'help'
  assert.match(q.surveyError(s), /Two survey/)
  s.questions[1].recorded = false
  assert.match(q.surveyError(s), /question 2 needs the words/)
  s.on = false
  assert.equal(q.surveyError(s), '')
  assert.equal(q.surveyToServer(s).survey_questions.length, 1)
})
