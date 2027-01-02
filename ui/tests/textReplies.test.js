import test from 'node:test'
import assert from 'node:assert/strict'
import { fillText, matchReplies } from '../src/utils/textReplies.js'

test('fills in the organization and the person', () => {
  assert.equal(fillText('Hi {person}, this is {name}.', 'Acme', 'Ann'), 'Hi Ann, this is Acme.')
  assert.equal(fillText('Hi {person}, this is {name}.', 'Acme', ''), 'Hi, this is Acme.')
  assert.equal(fillText("{person}, we're closed", 'Acme', ''), "we're closed")
  assert.equal(fillText('Thanks, {person}! Bye {person}', 'Acme', ''), 'Thanks! Bye')
  assert.equal(fillText('{person}: {name}', '$& Co', '{name}'), '{name}: $& Co')
})

test('finds replies by title or text', () => {
  const list = [{ title: 'Hours', body: '9 to 5' }, { title: 'Parking', body: 'Behind us' }]
  assert.deepEqual(matchReplies(list, ' BEHIND '), [list[1]])
  assert.equal(matchReplies(list, ' ').length, 2)
})
