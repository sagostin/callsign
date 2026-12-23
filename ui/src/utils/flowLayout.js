// Lays out a directed graph left to right in columns, for the call map.
//
// nodes: [{ id, width, height }], edges: [{ id, from, to, y }] where y is how
// far down the source card the line leaves. Returns each node's place, each
// edge's SVG path and the size of the whole drawing.
//
// The usual layered method: columns by longest path, extra points where a
// line passes a column, ordering to cut crossings, then each card as close
// to its neighbours' height as the order allows. Lines that go back (a loop)
// run below the drawing.

const COL_GAP = 64
const ROW_GAP = 22
const PAD = 24
const BACK_LANE = 14

export function layoutFlow(nodes, edges) {
  const byId = new Map(nodes.map((n) => [n.id, n]))
  const good = edges.filter((e) => byId.has(e.from) && byId.has(e.to))
  const outOf = new Map(nodes.map((n) => [n.id, []]))
  good.forEach((e) => outOf.get(e.from).push(e))

  // Find the lines that close a loop.
  const back = new Set()
  const state = new Map()
  const visitOrder = []
  const hasIn = new Set(good.map((e) => e.to))
  const roots = [...nodes.filter((n) => !hasIn.has(n.id)), ...nodes]
  for (const root of roots) {
    if (state.has(root.id)) continue
    const stack = [{ id: root.id, i: 0 }]
    state.set(root.id, 'open')
    visitOrder.push(root.id)
    while (stack.length) {
      const top = stack[stack.length - 1]
      const e = outOf.get(top.id)[top.i++]
      if (!e) {
        state.set(top.id, 'done')
        stack.pop()
      } else if (state.get(e.to) === 'open') {
        back.add(e.id)
      } else if (!state.has(e.to)) {
        state.set(e.to, 'open')
        visitOrder.push(e.to)
        stack.push({ id: e.to, i: 0 })
      }
    }
  }

  // Columns: the longest way there.
  const forward = good.filter((e) => !back.has(e.id))
  const inCount = new Map(nodes.map((n) => [n.id, 0]))
  forward.forEach((e) => inCount.set(e.to, inCount.get(e.to) + 1))
  const rank = new Map(nodes.map((n) => [n.id, 0]))
  const ready = visitOrder.filter((id) => !inCount.get(id))
  for (let i = 0; i < ready.length; i++) {
    for (const e of outOf.get(ready[i])) {
      if (back.has(e.id)) continue
      rank.set(e.to, Math.max(rank.get(e.to), rank.get(ready[i]) + 1))
      inCount.set(e.to, inCount.get(e.to) - 1)
      if (!inCount.get(e.to)) ready.push(e.to)
    }
  }

  // Cells: the cards, and a small one wherever a line passes a column.
  const cols = []
  const cells = new Map()
  const addCell = (c) => {
    ;(cols[c.col] ||= []).push(c)
    cells.set(c.id, c)
  }
  visitOrder.forEach((id) => addCell({ id, col: rank.get(id), h: byId.get(id).height, w: byId.get(id).width, in: [], out: [] }))
  const chains = new Map()
  for (const e of forward) {
    const chain = [e.from]
    for (let c = rank.get(e.from) + 1; c < rank.get(e.to); c++) {
      const id = `${e.id}#${c}`
      addCell({ id, col: c, h: 6, w: 0, in: [], out: [], pass: true })
      chain.push(id)
    }
    chain.push(e.to)
    chains.set(e.id, chain)
    for (let i = 1; i < chain.length; i++) {
      const a = cells.get(chain[i - 1])
      const b = cells.get(chain[i])
      const link = { a, b, y: i === 1 ? e.y : 3 }
      a.out.push(link)
      b.in.push(link)
    }
  }

  // Order each column by the middle of its neighbours, keeping the best
  // order seen.
  const index = () => cols.forEach((col) => col.forEach((c, i) => { c.i = i }))
  const crossings = () => {
    let n = 0
    for (const col of cols) {
      const links = col.flatMap((c) => c.out).sort((p, q) => p.a.i - q.a.i || p.y - q.y)
      for (let i = 0; i < links.length; i++) {
        for (let j = i + 1; j < links.length; j++) if (links[i].b.i > links[j].b.i) n++
      }
    }
    return n
  }
  index()
  const linkCount = cols.reduce((n, col) => n + col.reduce((m, c) => m + c.out.length, 0), 0)
  let best = { n: linkCount > 600 ? Infinity : crossings(), order: cols.map((c) => [...c]) }
  for (let pass = 0; pass < 12 && best.n > 0; pass++) {
    const down = pass % 2 === 0
    const list = down ? cols.slice(1) : cols.slice(0, -1).reverse()
    for (const col of list) {
      col.forEach((c) => {
        const at = down
          ? c.in.map((l) => l.a.i + l.y / (l.a.h + 1))
          : c.out.map((l) => l.b.i)
        c.key = at.length ? at.reduce((s, v) => s + v, 0) / at.length : c.i
      })
      col.sort((a, b) => a.key - b.key || a.i - b.i)
      col.forEach((c, i) => { c.i = i })
    }
    const n = linkCount > 600 ? 0 : crossings()
    if (n < best.n) best = { n, order: cols.map((c) => [...c]) }
  }
  best.order.forEach((col, i) => { cols[i] = col })
  index()

  // Heights: stack each column, then pull cards towards their neighbours.
  cols.forEach((col) => {
    let y = 0
    col.forEach((c) => { c.y = y; y += c.h + ROW_GAP })
  })
  const settle = (col, want) => {
    // Closest places to the wanted ones that keep the order and the gaps
    // (pool adjacent violators).
    const blocks = []
    let offset = 0
    col.forEach((c) => {
      blocks.push({ sum: want(c) - offset, n: 1, cells: [[c, offset]] })
      offset += c.h + ROW_GAP
      while (blocks.length > 1) {
        const b = blocks[blocks.length - 1]
        const a = blocks[blocks.length - 2]
        if (a.sum / a.n <= b.sum / b.n) break
        blocks.splice(-2, 2, { sum: a.sum + b.sum, n: a.n + b.n, cells: [...a.cells, ...b.cells] })
      }
    })
    blocks.forEach((b) => b.cells.forEach(([c, o]) => { c.y = b.sum / b.n + o }))
  }
  const mean = (list, fallback) => (list.length ? list.reduce((s, v) => s + v, 0) / list.length : fallback)
  const fromLeft = (c) => mean(c.in.map((l) => l.a.y + l.y - entryY(c)), c.y)
  const fromRight = (c) => mean(c.out.map((l) => l.b.y + entryY(l.b) - l.y), c.y)
  for (let i = 0; i < 10; i++) {
    cols.slice(1).forEach((col) => settle(col, fromLeft))
    cols.slice(0, -1).reverse().forEach((col) => settle(col, fromRight))
  }
  if (cols.length > 1) cols.slice(1).forEach((col) => settle(col, fromLeft))

  const all = [...cells.values()]
  const top = Math.min(0, ...all.map((c) => c.y))
  all.forEach((c) => { c.y = Math.round(c.y - top + PAD) })
  let x = PAD
  cols.forEach((col) => {
    const w = Math.max(...col.map((c) => c.w))
    col.forEach((c) => { c.x = x; if (c.pass) c.w = w })
    x += w + COL_GAP
  })
  const bottom = Math.max(PAD, ...all.map((c) => c.y + c.h))

  const curve = (x1, y1, x2, y2) => {
    const m = (x1 + x2) / 2
    return `C ${m} ${y1}, ${m} ${y2}, ${x2} ${y2}`
  }
  const paths = {}
  for (const e of forward) {
    const chain = chains.get(e.id).map((id) => cells.get(id))
    let px = chain[0].x + chain[0].w
    let py = chain[0].y + e.y
    let d = `M ${px} ${py}`
    for (const c of chain.slice(1)) {
      const y = c.y + entryY(c)
      d += ` ${curve(px, py, c.x, y)}`
      if (c.pass) d += ` L ${c.x + c.w} ${y}`
      px = c.x + c.w
      py = y
    }
    paths[e.id] = d
  }
  let lane = 0
  for (const e of good) {
    if (!back.has(e.id)) continue
    const a = cells.get(e.from)
    const b = cells.get(e.to)
    const low = bottom + 20 + BACK_LANE * lane++
    const x1 = a.x + a.w
    const y1 = a.y + e.y
    const y2 = b.y + entryY(b)
    paths[e.id] = `M ${x1} ${y1} C ${x1 + 40} ${y1}, ${x1 + 40} ${low}, ${x1} ${low} L ${b.x} ${low} C ${b.x - 40} ${low}, ${b.x - 40} ${y2}, ${b.x} ${y2}`
  }

  return {
    places: Object.fromEntries(nodes.map((n) => [n.id, { x: cells.get(n.id).x, y: cells.get(n.id).y }])),
    paths,
    width: x - COL_GAP + PAD,
    height: bottom + PAD + (lane ? 20 + BACK_LANE * lane : 0),
  }
}

// Lines come in level with a card's title.
export const ENTRY_Y = 28
function entryY(c) {
  return c.pass ? c.h / 2 : ENTRY_Y
}
