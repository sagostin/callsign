// The bell: which alerts pop up, and how their time reads.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { load } from './load.js'

const { arrivals, ago } = await load('services/bell.js')
const a = (id, isNew = true) => ({ id, new: isNew })
const ids = (list) => list.map((x) => x.id)

test('only what comes in while the page is open pops up', () => {
  assert.deepEqual(arrivals(null, [a('fax-1')]), [])
  assert.deepEqual(ids(arrivals([], [a('fax-1')])), ['fax-1'])
  assert.deepEqual(ids(arrivals(['fax-1'], [a('fax-2'), a('fax-1')])), ['fax-2'])
  assert.deepEqual(arrivals(['fax-1'], [a('fax-2', false)]), []) // seen in another window
})

test('how long ago', () => {
  const now = new Date('2027-01-01T12:00:00Z').getTime()
  const at = (minutes) => new Date(now - minutes * 60000).toISOString()
  assert.equal(ago(at(0), now), 'Just now')
  assert.equal(ago(at(-2), now), 'Just now') // the server's clock is ahead
  assert.equal(ago(at(59), now), '59 min ago')
  assert.equal(ago(at(61), now), '1 h ago')
  assert.match(ago(at(3 * 24 * 60), now), /29/)
})
