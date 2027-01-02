import test from 'node:test'
import assert from 'node:assert/strict'
import { noteDraft, resultChoices } from '../src/utils/callNote.js'

test('a note is sent over the version it was read at', async () => {
  const sent = []
  const d = noteDraft({ result: '', note: 'Old', version: 3 }, async (n) => { sent.push(n); return { ...n, version: 4, by: 'Ann' } })
  assert.equal(d.changed(), false)
  assert.equal(await d.save(), true) // nothing to send
  d.text = ' New '
  d.result = 'Sold'
  assert.equal(await d.save(), true)
  assert.deepEqual(sent, [{ result: 'Sold', note: 'New', version: 3 }])
  assert.equal(d.saved.version, 4)
  assert.equal(d.changed(), false)
})

test("someone else's change is shown, not overwritten, and can then be replaced", async () => {
  let theirs = true
  const d = noteDraft(null, async (n) => {
    if (!theirs) return { ...n, version: n.version + 1 }
    theirs = false
    throw Object.assign(new Error('409'), { response: { data: { code: 'changed', data: { result: 'Sold', note: 'Hers', version: 1, by: 'Ann' } } } })
  })
  d.text = 'Mine'
  assert.equal(await d.save(), false)
  assert.match(d.error, /Ann.*Sold: Hers/)
  assert.equal(d.text, 'Mine')
  assert.equal(d.clash, true)
  assert.equal(await d.save(), true)
  assert.equal(d.saved.version, 2)
  assert.equal(d.clash, false)
  assert.equal(d.error, '')
})

test('a call keeps a result that is off the list', () => {
  assert.deepEqual(resultChoices([{ name: 'A' }], 'B'), ['A', 'B'])
  assert.deepEqual(resultChoices([{ name: 'A' }], 'A'), ['A'])
})
