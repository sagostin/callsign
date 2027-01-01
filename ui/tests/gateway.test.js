// Extensions on a gateway's ports.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { load } from './load.js'

const { fillPorts, gatewayLines } = await load('services/gatewayPorts.js')
const exts = ['104', '101', '102', '103', 'desk'].map((extension, i) => ({ id: i + 1, extension }))
const show = (lines) => lines.map((l) => `${l.line_number}:${exts.find((e) => e.id === l.extension_id).extension}`).sort().join(' ')

test('filling goes in number order and around ports in use', () => {
  const lines = [{ line_number: 3, extension_id: 3, label: 'kept' }]
  const r = fillPorts(lines, 4, exts, { start: 2, first: '101', last: '104' })
  assert.equal(show(r.lines), '2:101 3:102 4:103')
  assert.equal(r.added, 2)
  assert.deepEqual(r.left, ['104'])
  assert.equal(r.lines.find((l) => l.line_number === 3).label, 'kept')
})

test('ports keep their numbers, empty ones are left out', () => {
  const lines = [{ line_number: 1, extension_id: null }, { line_number: 7, extension_id: 2 }, { line_number: 9, extension_id: 3 }]
  assert.deepEqual(gatewayLines(lines, 8).map((l) => l.line_number), [7])
})
