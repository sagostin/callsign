// What the contacts pages say, and whose name a call has.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { load } from './load.js'

const { doesText, leavesText, labelOf, sortedRows } = await load('services/contacts.js')
const { callFor } = await load('utils/callHistory.js')

test('says what an import does', () => {
  assert.equal(doesText({ add: 2000, change: 1 }), '2,000 contacts added and 1 changed')
  assert.equal(doesText({ add: 1, change: 0 }), '1 contact added')
  assert.equal(doesText({ add: 0, change: 0 }), '')
  assert.equal(leavesText({ same: 2, skip: 1 }), '2 are the same already, and 1 line is left out')
  assert.equal(leavesText({ same: 0, skip: 0 }), '')
})

test('puts what needs a look first', () => {
  const rows = [{ line: 2, action: 'add', notes: [] }, { line: 3, action: 'change', notes: ['x'] }, { line: 4, action: 'skip', notes: ['y'] }]
  assert.deepEqual(sortedRows({ rows }).map((r) => r.line), [4, 3, 2])
})

test('names a contact', () => {
  assert.equal(labelOf({ first_name: 'Ana', last_name: 'Lopez', company: 'Acme' }), 'Ana Lopez')
  assert.equal(labelOf({ company: 'Acme' }), 'Acme')
})

test('a contact’s name is on calls both ways', () => {
  const out = { direction: 'outbound', extension: '101', destination_number: '+15550002000', contact_name: 'Ana' }
  assert.equal(callFor('101', out).name, 'Ana')
  assert.equal(callFor('101', { direction: 'inbound', caller_id_name: 'WIRELESS', caller_id_number: '+1', contact_name: 'Ana' }).name, 'Ana')
})
