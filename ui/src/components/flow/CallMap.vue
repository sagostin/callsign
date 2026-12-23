<template>
  <div class="cmap">
    <div ref="view" class="cmap-view" :class="{ dragging }" @pointerdown="dragStart" @wheel="onWheel">
      <div class="cmap-size" :style="{ width: drawing.width * zoom + 'px', height: drawing.height * zoom + 'px' }">
        <div class="cmap-canvas" :style="{ width: drawing.width + 'px', height: drawing.height + 'px', transform: `scale(${zoom})` }">
          <svg class="wires" :width="drawing.width" :height="drawing.height" aria-hidden="true">
            <defs>
              <marker id="cmap-arrow" markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto" markerUnits="userSpaceOnUse">
                <path d="M 0 0 L 8 4 L 0 8 z" fill="context-stroke" />
              </marker>
            </defs>
            <path v-for="e in lines" :key="e.id" :d="drawing.paths[e.id]" class="line"
              :class="{ idle: e.live === false, on: trail?.edges.has(e.id), dim: trail && !trail.edges.has(e.id) }"
              marker-end="url(#cmap-arrow)" />
          </svg>
          <ul class="cards" aria-label="Call routing steps">
            <li v-for="c in cards" :key="c.node.id" :style="{ left: drawing.places[c.node.id].x + 'px', top: drawing.places[c.node.id].y + 'px' }">
              <button type="button" class="card" :data-node="c.node.id"
                :class="[mapType(c.node.type).tone, { selected: selected === c.node.id, off: c.node.disabled, dim: trail && !trail.nodes.has(c.node.id) }]"
                :style="{ width: CARD_W + 'px', height: c.height + 'px' }" :aria-pressed="selected === c.node.id"
                @click="$emit('select', selected === c.node.id ? '' : c.node.id)">
                <span class="card-head">
                  <span class="card-icon"><component :is="mapType(c.node.type).icon" :size="16" aria-hidden="true" /></span>
                  <span class="card-text">
                    <span class="card-title" :title="c.title">{{ c.title }}</span>
                    <span v-if="c.sub" class="card-sub" :title="c.sub">{{ c.sub }}</span>
                  </span>
                  <TriangleAlert v-if="c.node.problems?.length" class="card-warn" :size="16" role="img"
                    :aria-label="c.node.problems.length === 1 ? '1 problem' : `${c.node.problems.length} problems`" />
                </span>
                <span v-if="c.info" class="card-info" :title="c.info">{{ c.info }}</span>
                <span v-if="c.rows.length" class="card-rows">
                  <span v-for="r in c.rows" :key="r.id" class="row" :class="{ idle: r.live === false }" :style="{ height: r.height + 'px' }" :title="r.text">
                    <span class="row-text"><span v-for="l in r.lines" :key="l">{{ l }}</span></span>
                    <span v-if="r.live" class="row-now">Now</span>
                  </span>
                </span>
              </button>
            </li>
          </ul>
        </div>
      </div>
    </div>
    <div class="cmap-zoom" role="group" aria-label="Zoom">
      <button type="button" aria-label="Zoom out" title="Zoom out" :disabled="zoom <= MIN" @click="setZoom(zoom / 1.2)"><Minus :size="16" /></button>
      <button type="button" class="pct" title="Actual size" @click="setZoom(1)">{{ Math.round(zoom * 100) }}%</button>
      <button type="button" aria-label="Zoom in" title="Zoom in" :disabled="zoom >= MAX" @click="setZoom(zoom * 1.2)"><Plus :size="16" /></button>
      <button type="button" aria-label="Fit to view" title="Fit to view" @click="fit"><Maximize :size="16" /></button>
    </div>
  </div>
</template>

<script setup>
// Draws a part of the call map (GET /call-map): a card per step, with a row
// for each way on. Lines start at their row, so labels never overlap.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Maximize, Minus, Plus, TriangleAlert } from 'lucide-vue-next'
import { layoutFlow, ENTRY_Y } from '../../utils/flowLayout'
import { mapType } from './callMapTypes'
import { nodeTitle, nodeSub, nodeInfo } from './callMapText'

const props = defineProps({
  nodes: { type: Array, required: true },
  edges: { type: Array, required: true },
  selected: { type: String, default: '' },
})
defineEmits(['select'])

const CARD_W = 236
const HEAD_H = 56
const INFO_H = 24
const ROW_H = 26
const LINE_H = 16
const MIN = 0.3
const MAX = 1.6

const view = ref(null)
const zoom = ref(1)
const dragging = ref(false)

// The reasons for one way on, packed into at most three lines.
const LINE_CHARS = 34
const packLabels = (labels) => {
  const lines = []
  for (const l of labels) {
    const last = lines[lines.length - 1]
    if (last && last.length + l.length + 2 <= LINE_CHARS) lines[lines.length - 1] = `${last}, ${l}`
    else lines.push(l)
  }
  return lines.length > 3 ? [...lines.slice(0, 2), `+${lines.length - 2} more`] : lines
}

const cards = computed(() => {
  const out = new Map()
  props.edges.forEach((e) => {
    if (!out.has(e.from)) out.set(e.from, [])
    out.get(e.from).push(e)
  })
  return props.nodes.map((node) => {
    const rows = (out.get(node.id) || []).filter((e) => e.labels?.length)
      .map((e) => ({ id: e.id, text: e.labels.join(', '), lines: packLabels(e.labels), live: e.live }))
    const info = nodeInfo(node)
    let height = HEAD_H + (info ? INFO_H : 0)
    rows.forEach((r) => {
      r.height = ROW_H + (r.lines.length - 1) * LINE_H
      r.mid = height + r.height / 2
      height += r.height
    })
    return { node, title: nodeTitle(node), sub: nodeSub(node), info, rows, height }
  })
})

const lines = computed(() => {
  const card = new Map(cards.value.map((c) => [c.node.id, c]))
  return props.edges.filter((e) => card.has(e.from) && card.has(e.to)).map((e) => {
    const c = card.get(e.from)
    return { ...e, y: c.rows.find((r) => r.id === e.id)?.mid ?? ENTRY_Y }
  })
})

const drawing = computed(() => layoutFlow(cards.value.map((c) => ({ id: c.node.id, width: CARD_W, height: c.height })), lines.value))

// Everything before and after the selected step.
const trail = computed(() => {
  if (!props.selected || !props.nodes.some((n) => n.id === props.selected)) return null
  const nodes = new Set([props.selected])
  const edges = new Set()
  for (const [near, far] of [['from', 'to'], ['to', 'from']]) {
    const seen = new Set([props.selected])
    const todo = [props.selected]
    while (todo.length) {
      const id = todo.pop()
      for (const e of lines.value) {
        if (e[near] !== id) continue
        edges.add(e.id)
        nodes.add(e[far])
        if (!seen.has(e[far])) { seen.add(e[far]); todo.push(e[far]) }
      }
    }
  }
  return { nodes, edges }
})

const setZoom = (z, at) => {
  const el = view.value
  if (!el) return
  const next = Math.min(MAX, Math.max(MIN, z))
  const x = at?.x ?? el.clientWidth / 2
  const y = at?.y ?? el.clientHeight / 2
  const cx = (el.scrollLeft + x) / zoom.value
  const cy = (el.scrollTop + y) / zoom.value
  zoom.value = next
  nextTick(() => {
    el.scrollLeft = cx * next - x
    el.scrollTop = cy * next - y
  })
}

const fit = () => {
  const el = view.value
  if (!el || !drawing.value.width) return
  // Wide maps stay readable and scroll rather than shrink to nothing.
  zoom.value = Math.min(1, Math.max(0.8, Math.min(el.clientWidth / drawing.value.width, (el.clientHeight - 48) / drawing.value.height)))
  nextTick(() => { el.scrollLeft = 0; el.scrollTop = 0 })
}

// After a redraw has been fitted, so the fit doesn't scroll away again.
const show = (id) => requestAnimationFrame(() => {
  const el = view.value
  const card = el?.querySelector(`[data-node="${CSS.escape(id)}"]`)
  if (!card) return
  const v = el.getBoundingClientRect()
  const c = card.getBoundingClientRect()
  el.scrollBy({ left: c.left - v.left - (v.width - c.width) / 2, top: c.top - v.top - (v.height - c.height) / 2 })
})
defineExpose({ show })

const onWheel = (e) => {
  if (!e.ctrlKey && !e.metaKey) return // plain scrolling scrolls
  e.preventDefault()
  const r = view.value.getBoundingClientRect()
  setZoom(zoom.value * Math.exp(-e.deltaY / 300), { x: e.clientX - r.left, y: e.clientY - r.top })
}

let stopDrag = null
const dragStart = (e) => {
  if (e.button !== 0 || e.pointerType === 'touch' || e.target.closest('button')) return
  const el = view.value
  const from = { x: e.clientX, y: e.clientY, l: el.scrollLeft, t: el.scrollTop }
  const move = (m) => {
    dragging.value = true
    el.scrollLeft = from.l - (m.clientX - from.x)
    el.scrollTop = from.t - (m.clientY - from.y)
  }
  stopDrag = () => {
    dragging.value = false
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', stopDrag)
    window.removeEventListener('pointercancel', stopDrag)
  }
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', stopDrag)
  window.addEventListener('pointercancel', stopDrag)
}

watch(() => props.nodes.map((n) => n.id).join(), () => nextTick(fit))
onMounted(fit)
onBeforeUnmount(() => stopDrag?.())
</script>

<style scoped>
.cmap { position: relative; min-width: 0; min-height: 0; display: flex; }
.cmap-view { flex: 1; min-width: 0; overflow: auto; background: var(--bg-hover); cursor: grab; }
.cmap-view.dragging { cursor: grabbing; user-select: none; }
.cmap-size { position: relative; overflow: hidden; margin-bottom: 48px; }
.cmap-canvas { position: relative; transform-origin: 0 0; }
.wires { position: absolute; inset: 0; pointer-events: none; }
.line { fill: none; stroke: #94a3b8; stroke-width: 1.5; transition: opacity var(--transition-fast), stroke var(--transition-fast); }
.line.idle { stroke-dasharray: 5 5; }
.line.on { stroke: var(--primary-color); stroke-width: 2; }
.line.dim { opacity: 0.25; }

.cards { list-style: none; margin: 0; padding: 0; }
.cards li { position: absolute; }
.card {
  display: flex; flex-direction: column; padding: 0; text-align: left; font-family: inherit; color: var(--text-main);
  background: var(--bg-card); border: 1px solid var(--border-hover); border-radius: var(--radius-md); cursor: pointer;
  transition: opacity var(--transition-fast), border-color var(--transition-fast), box-shadow var(--transition-fast);
}
.card:hover { border-color: var(--text-placeholder); box-shadow: var(--shadow-md); }
.card:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 2px; }
.card.selected { border-color: var(--primary-color); box-shadow: 0 0 0 1px var(--primary-color); }
.card.dim { opacity: 0.4; }
.card.off { border-style: dashed; }
.card.off .card-title { color: var(--text-muted); text-decoration: line-through; }
.card.bad { border-color: var(--status-bad); }
.card-head { display: flex; align-items: center; gap: 10px; height: 54px; flex-shrink: 0; padding: 0 12px; }
.card-icon { width: 30px; height: 30px; flex-shrink: 0; display: grid; place-items: center; border-radius: var(--radius-sm); background: var(--status-neutral-bg); color: var(--text-secondary); }
.entry .card-icon { background: var(--status-good-bg); color: var(--status-good); }
.logic .card-icon { background: var(--status-warn-bg); color: var(--status-warn); }
.menu .card-icon { background: var(--secondary-light); color: var(--secondary-hover); }
.people .card-icon { background: var(--status-info-bg); color: var(--status-info); }
.bad .card-icon { background: var(--status-bad-bg); color: var(--status-bad); }
.card-text { display: flex; flex-direction: column; min-width: 0; flex: 1; }
.card-title, .card-sub, .card-info, .row-text > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.card-title { font-size: 13px; font-weight: 600; line-height: 18px; color: var(--text-primary); font-variant-numeric: tabular-nums; }
.card-sub { font-size: 12px; line-height: 16px; color: var(--text-muted); }
.card-warn { color: var(--status-warn); flex-shrink: 0; }
.card-info { height: 24px; line-height: 16px; padding: 0 12px; font-size: 12px; color: var(--text-secondary); flex-shrink: 0; }
.card-rows { display: flex; flex-direction: column; }
.row { display: flex; align-items: center; gap: 8px; box-sizing: border-box; flex-shrink: 0; padding: 0 12px; font-size: 12px; line-height: 16px; border-top: 1px solid var(--border-color); }
.row-text { flex: 1; min-width: 0; }
.row-text > span { display: block; }
.row.idle { color: var(--text-muted); }
.row-now { font-size: 11px; font-weight: 600; line-height: 16px; padding: 0 6px; border-radius: var(--radius-full); color: var(--status-good); background: var(--status-good-bg); }

.cmap-zoom { position: absolute; left: 12px; bottom: 12px; display: flex; background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-sm); box-shadow: var(--shadow-sm); }
.cmap-zoom button { min-width: 34px; height: 32px; display: grid; place-items: center; border: none; background: none; color: var(--text-secondary); cursor: pointer; }
.cmap-zoom button:hover:not(:disabled) { background: var(--bg-hover); color: var(--text-primary); }
.cmap-zoom button:focus-visible { outline: 2px solid var(--primary-color); outline-offset: -2px; }
.cmap-zoom button:disabled { opacity: 0.4; cursor: default; }
.cmap-zoom .pct { width: 48px; font-size: 12px; font-variant-numeric: tabular-nums; }
@media (prefers-reduced-motion: reduce) { .line, .card { transition: none; } }
</style>
