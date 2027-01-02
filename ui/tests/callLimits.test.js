import test from 'node:test'
import assert from 'node:assert/strict'
import { limitText, kindChoices, kindName } from '../src/utils/callLimits.js'
import { callCountries, placesOf } from '../src/utils/callingCodes.js'

test('limits in words', () => {
  assert.equal(limitText({ calls: 20, minutes: 120, period: 'hour' }), '20 calls or 120 minutes an hour')
  assert.equal(limitText({ calls: 0, minutes: 1, period: 'day' }), '1 minute a day')
  assert.equal(limitText({ calls: 0, minutes: 0, period: 'day' }), 'No limit')
  assert.deepEqual(kindChoices(['local', 'domestic', 'international', 'satellite']), ['', 'international', 'premium', 'satellite'])
  assert.equal(kindName('satellite_phone'), 'Satellite phone calls')
})

test('countries and their codes', () => {
  const all = callCountries()
  const codes = all.flatMap((c) => c.codes)
  assert.equal(new Set(codes).size, codes.length, 'no code is in twice')
  assert.ok(codes.every((c) => /^\+[1-9]\d{0,6}$/.test(c)))
  assert.deepEqual(placesOf(['+44', '+1876', '+1658', '+331'], all).map((p) => p.name).sort(), ['+331', 'Jamaica', 'United Kingdom'])
  // One of a country's codes alone isn't the country.
  assert.deepEqual(placesOf(['+1876'], all), [{ name: '+1876', codes: ['+1876'] }])
})
