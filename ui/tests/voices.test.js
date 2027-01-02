// How long a text may be, and what's left of the month.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { charsLeft, leftNote, maxChars } from '../src/composables/useVoices.js'
import { lastMonths } from '../src/composables/useMonth.js'

const list = { voices: [], spoken: { used: 900, limit: 1000 }, providers: [{ id: 'flite' }, { id: 'profile:1', max_chars: 2000 }, { id: 'profile:2', own: true }] }

test('only the system\'s providers count towards the month', () => {
  assert.equal(charsLeft(list, 'profile:1|a'), 100)
  assert.equal(charsLeft(list, 'profile:2|a'), null)
  assert.equal(charsLeft(list, 'flite|slt'), null)
  assert.equal(charsLeft({ ...list, spoken: undefined }, 'profile:1|a'), null)
  assert.equal(leftNote({ ...list, spoken: { used: 12, limit: 10 } }, 'profile:1|a'), 'No characters left this month')
})

test('each voice has its longest text', () => {
  assert.equal(maxChars(list, 'flite|slt'), 1200)
  assert.equal(maxChars(list, 'profile:1|a'), 2000)
  assert.equal(maxChars(list, 'profile:2|a'), 5000)
})

test('months are the API\'s, newest first', () => {
  assert.deepEqual(lastMonths(3, new Date('2027-01-01T00:30:00Z')), ['2027-01', '2026-12', '2026-11'])
})
