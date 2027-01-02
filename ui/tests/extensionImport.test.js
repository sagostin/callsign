import test from 'node:test'
import assert from 'node:assert/strict'
import { EXAMPLE, addsText, doesText, isWorkbook, readText, sortedRows, stopText } from '../src/services/extensionImport.js'

const plan = (p) => ({ rows: [], problems: [], notes: [], extensions: 0, phones: 0, same: 0, bad: 0, ...p })

test('reads the ways a spreadsheet saves letters', () => {
  assert.equal(readText(new TextEncoder().encode('Zoë')), 'Zoë')
  assert.equal(readText(Uint8Array.from([0x5a, 0x6f, 0xeb])), 'Zoë')
  assert.equal(readText(Uint8Array.from([0xff, 0xfe, 0x5a, 0, 0xeb, 0])), 'Zë')
  assert.ok(isWorkbook(Uint8Array.from([0x50, 0x4b, 3, 4])))
  assert.ok(!isWorkbook(new TextEncoder().encode(EXAMPLE)))
})

test('says what a file adds and why it can\'t go in', () => {
  assert.equal(addsText(plan({ extensions: 2, phones: 1 })), '2 extensions and 1 phone')
  assert.equal(addsText(plan({ phones: 3 })), '3 phones')
  assert.equal(stopText(plan({ extensions: 1 })), '')
  assert.equal(stopText(plan({ extensions: 1, bad: 1 })), '1 line needs fixing')
  assert.equal(stopText(plan({ problems: ['x'] })), 'The file needs fixing')
  assert.equal(stopText(plan({ same: 2 })), 'Everything in the file is here already')
})

test('puts the lines to fix first', () => {
  const rows = [{ line: 2, problems: [] }, { line: 3, problems: ['x'] }, { line: 4, problems: [] }]
  assert.deepEqual(sortedRows(plan({ rows })).map((r) => r.line), [3, 2, 4])
  assert.equal(doesText({ action: 'add', mac: '001565aabb01' }), 'Add, with phone')
  assert.equal(doesText({ action: 'same', mac: '' }), 'Here already')
})
