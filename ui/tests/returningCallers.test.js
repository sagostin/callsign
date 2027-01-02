import test from 'node:test'
import assert from 'node:assert/strict'
import { returnChoices, ringTimeError, spanText } from '../src/utils/returningCallers.js'

test('time spans read well, and a saved one is kept', () => {
  assert.equal(spanText(1), '1 hour')
  assert.equal(spanText(36), '36 hours')
  assert.equal(spanText(72), '3 days')
  const labels = returnChoices(36).map(c => c.label)
  assert.ok(labels.includes('In the last hour') && labels.includes('In the last day') && labels.includes('In the last 36 hours'))
  assert.equal(returnChoices(24).length, returnChoices().length)
})

test('the ring time only matters when it is on', () => {
  assert.equal(ringTimeError(0, ''), '')
  assert.equal(ringTimeError(24, 15), '')
  assert.match(ringTimeError(24, 61), /5 to 60/)
  assert.match(ringTimeError(24, ''), /5 to 60/)
})
