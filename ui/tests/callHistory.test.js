// What a call was to the extension looking at its history.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { load } from './load.js'

const { callFor } = await load('utils/callHistory.js')
const kind = (call, me = '101') => callFor(me, call).type

test('calls an extension made', () => {
  const out = { direction: 'outbound', extension: '101', caller_id_number: '+15550001000', destination_number: '+15550002000' }
  assert.deepEqual(callFor('101', out), { type: 'outbound', number: '+15550002000', name: null, answeredBy: null })
  assert.equal(kind({ direction: 'local', extension: '101', caller_id_number: '101', destination_number: '102' }), 'outbound')
  assert.equal(kind({ direction: 'outbound', caller_id_number: '+15550001000' }), 'outbound') // stored before it had an extension
})

test('calls an extension got', () => {
  const call = { direction: 'inbound', caller_id_number: '+15550002000', caller_id_name: 'Ann', destination_number: '+15550001000', answer_time: 'x' }
  assert.equal(kind(call), 'missed') // only the menu answered
  assert.equal(kind({ ...call, bridge_time: 'x', answered_by: '101' }), 'inbound')
  assert.equal(callFor('101', { ...call, bridge_time: 'x', answered_by: '102' }).answeredBy, '102')
  assert.equal(callFor('101', call).name, 'Ann')
  assert.equal(kind({ direction: 'local', extension: '102', caller_id_number: '102', destination_number: '101' }), 'missed')
})
