// The IVR editor's checks, and the call map's drawing.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { load } from './load.js'

const ivr = await load('components/flow/ivrNodes.js')
const { layoutFlow } = await load('utils/flowLayout.js')
const findType = (t) => ({ extension: { label: 'Extension', target: 'entity' }, hangup: { label: 'Hang up', target: 'none' }, external: { label: 'Outside number', target: 'number' } })[t]
const findOption = (t, v) => (String(v) === '201' ? {} : null)
const problems = (type, config) => ivr.nodeProblems({ type, config: { ...ivr.newNodeConfig(type), ...config } }, { findType, findOption })

test('a key without a destination gets a way out of its own', () => {
  const outs = ivr.nodeOutputs({ type: 'gather', config: { options: [{ digits: '1', label: 'Sales' }, { digits: '2', destType: 'extension' }] } })
  assert.deepEqual(outs.map((o) => o.id), ['opt_1', 'match', 'timeout', 'invalid'])
  assert.equal(outs[0].label, '1 · Sales')
})

test("steps that wouldn't work are named", () => {
  assert.deepEqual(problems('gather', { options: [{ digits: '1', destType: 'extension', destTarget: 201 }] }), [])
  assert.match(problems('gather', { options: [{ digits: '1' }, { digits: '1' }] }).join(), /used twice/)
  assert.match(problems('gather', { options: [{ digits: '12' }] }).join(), /longer than maximum/)
  assert.match(problems('gather', { options: [{ digits: '1', destType: 'extension', destTarget: 999 }] }).join(), /doesn't exist/)
  assert.match(problems('web_request', { url: 'ftp://x' }).join(), /http/)
  assert.match(problems('web_request', { url: 'https://example.test', headers: '[1]' }).join(), /JSON object/)
  assert.match(problems('transfer', { destType: 'external', destTarget: 'abc' }).join(), /not a phone number/)
  assert.deepEqual(problems('transfer', { destType: 'hangup' }), [])
  assert.equal(problems('set_variable', { name: '2x' }).length, 1)
})

test('a flow from an older version is mended', () => {
  const { flow, dropped } = ivr.normalizeFlow({
    nodes: [{ id: 'a', type: 'web_request' }, { id: 'b', type: 'play_tts', config: { text: 'Hi', voice: 'kal' } }, { id: 'c', type: 'hangup' }],
    connections: [
      { sourceId: 'a', sourceOutput: 'timeout', targetId: 'c' }, // now "error"
      { sourceId: 'a', sourceOutput: 'error', targetId: 'b' }, // a second one
      { sourceId: 'b', sourceOutput: 'next', targetId: 'gone' },
    ],
  })
  assert.equal(dropped, 2)
  assert.deepEqual(flow.connections.map((c) => [c.sourceOutput, c.label]), [['error', 'Error']])
  assert.equal(flow.nodes[0].config.method, 'GET')
  assert.equal(flow.nodes[1].config.voice, '')
  assert.deepEqual(ivr.normalizeFlow(null), { flow: { nodes: [], connections: [] }, dropped: 0 })
})

test('every step in the palette can be made and has a group', () => {
  const groups = ivr.PALETTE_GROUPS.map((g) => g.id)
  for (const [type, t] of Object.entries(ivr.NODE_TYPES)) {
    assert.ok(t.group === null || groups.includes(t.group), type)
    assert.equal(typeof ivr.newNodeConfig(type), 'object')
  }
})

test('the call map draws left to right without cards on top of each other, loops included', () => {
  const nodes = ['n', 'menu', 'a', 'b', 'end'].map((id) => ({ id, width: 200, height: 60 }))
  const edge = (from, to) => ({ id: `${from}-${to}`, from, to, y: 20 })
  const out = layoutFlow(nodes, [edge('n', 'menu'), edge('menu', 'a'), edge('menu', 'b'), edge('a', 'end'), edge('b', 'menu'), edge('b', 'missing')])
  const at = out.places
  const p = nodes.map((n) => at[n.id])
  assert.ok(p.every((x) => Number.isFinite(x.x) && Number.isFinite(x.y)))
  assert.ok(at.n.x < at.menu.x && at.menu.x < at.a.x && at.a.x < at.end.x)
  for (let i = 0; i < p.length; i++) for (let j = i + 1; j < p.length; j++) {
    assert.ok(p[i].x !== p[j].x || Math.abs(p[i].y - p[j].y) >= 60, 'cards overlap')
  }
})
