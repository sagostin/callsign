// Where the API's WebSockets are, however VITE_API_URL is set.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { load } from './load.js'

const { socketUrl } = await load('utils/socketUrl.js')
const page = 'https://pbx.example/t/1/admin/operator-panel'

test('a path, as the standard install sets it, or nothing', () => {
  for (const api of ['/api', '', undefined]) {
    assert.equal(socketUrl('/ws/notifications', { tenant: 1 }, api, page), 'wss://pbx.example/api/ws/notifications?tenant=1')
  }
})

test('an API somewhere else', () => {
  assert.equal(socketUrl('/ws/notifications', {}, 'http://10.0.0.5:8080/api', page), 'ws://10.0.0.5:8080/api/ws/notifications')
})
