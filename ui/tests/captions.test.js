// Live captions: partial text replaces itself, and a softphone takes only its
// own call's lines.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { load } from './load.js'

const { withLine, sideOf } = await load('utils/captions.js')

test('a line being spoken replaces itself, in place', () => {
  let lines = withLine([], { id: '0-1', track: 0, text: 'Hel', final: false })
  lines = withLine(lines, { id: '1-1', track: 1, text: 'Hi.' })
  lines = withLine(lines, { id: '0-1', track: 0, text: 'Hello.', final: true }, { mine: true })
  assert.deepEqual(lines.map((l) => [l.text, l.final, !!l.mine]), [['Hello.', true, true], ['Hi.', true, false]])
  // Uploaded utterances have no id: each is a line of its own.
  assert.equal(withLine(withLine([], { text: 'a' }), { text: 'b' }).length, 2)
  let many = []
  for (let i = 0; i < 250; i++) many = withLine(many, { text: String(i) })
  assert.deepEqual([many.length, many[0].text], [200, '50'])
})

test('only its own call, on either side', () => {
  assert.equal(sideOf({ sip_calls: ['a', 'b'] }, 'b'), 1)
  assert.equal(sideOf({ sip_calls: ['a', ''] }, 'a'), 0)
  assert.equal(sideOf({ sip_calls: ['a', ''] }, 'c'), -1)
  assert.equal(sideOf({ sip_calls: ['a', ''] }, ''), -1) // no call yet
  assert.equal(sideOf({}, 'a'), -1)
})
