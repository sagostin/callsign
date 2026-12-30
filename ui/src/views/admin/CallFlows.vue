<template>
  <div class="call-flows-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Call Flows</h2>
        <p class="text-muted text-sm">Where calls to each number go, and the flows you can switch, such as day and night.</p>
      </div>
      <div class="header-actions">
        <button class="btn-secondary" :disabled="loading" @click="refresh">
          <RefreshCw :size="14" aria-hidden="true" /> Refresh
        </button>
        <button class="btn-primary" @click="$router.push('/admin/call-flows/new')">+ New Call Flow</button>
      </div>
    </div>

    <div class="toolbar">
      <div v-if="view !== 'switches'" class="tool">
        <label for="cf-from">Show</label>
        <select id="cf-from" :value="from" class="input-field" @change="setFrom($event.target.value)">
          <option value="">All numbers</option>
          <optgroup v-if="entries.length" label="One number">
            <option v-for="n in entries" :key="n.id" :value="n.id">{{ entryLabel(n) }}</option>
          </optgroup>
          <optgroup v-for="g in itemGroups" :key="g.type" :label="g.label">
            <option v-for="n in g.nodes" :key="n.id" :value="n.id">{{ nodeTitle(n) }}{{ n.number ? ` (${n.number})` : '' }}</option>
          </optgroup>
        </select>
      </div>
      <div class="view-toggle" role="group" aria-label="View">
        <button type="button" :aria-pressed="view === 'diagram'" @click="setView('diagram')">Diagram</button>
        <button type="button" :aria-pressed="view === 'list'" @click="setView('list')">Numbers</button>
        <button type="button" :aria-pressed="view === 'switches'" @click="setView('switches')">Switches</button>
      </div>
      <template v-if="view === 'diagram'">
        <label class="check"><input type="checkbox" :checked="showPersonal" @change="personalChoice = $event.target.checked" /> Extension forwarding and voicemail</label>
        <label v-if="!from && unreachedItems.length && entries.length" class="check">
          <input v-model="unreachedChoice" type="checkbox" /> Items no number reaches ({{ unreachedItems.length }})
        </label>
      </template>
      <button v-if="problems.length && view !== 'switches'" type="button" class="problems-btn" :aria-expanded="problemsOpen" @click="openProblems">
        <TriangleAlert :size="14" aria-hidden="true" /> {{ problemCount }} {{ problemCount === 1 ? 'problem' : 'problems' }}
      </button>
    </div>

    <CallFlowSwitches v-if="view === 'switches'" ref="switches" @changed="load" />
    <div v-else-if="error" class="state" role="alert">
      <p>{{ error }}</p>
      <button class="btn-secondary" @click="load">Try again</button>
    </div>
    <div v-else-if="!map" class="state" role="status">Working out the call flow…</div>
    <div v-else-if="!map.nodes.length" class="state">
      <h3>No numbers yet</h3>
      <p>Once you have a number, choose where its calls go. The diagram builds itself from there.</p>
      <button class="btn-primary" @click="$router.push('/admin/numbers/new')">Add a number</button>
    </div>

    <template v-else-if="view === 'diagram'">
      <p v-if="!entries.length" class="notice">No numbers are set up yet, so this shows only what can be dialled inside. <router-link to="/admin/numbers/new">Add a number</router-link></p>
      <div class="stage">
        <CallMap ref="diagram" class="stage-map" :nodes="shown.nodes" :edges="shown.edges" :selected="selected" @select="select" />

        <aside v-if="problemsOpen" class="side" aria-label="Problems">
          <div class="side-head">
            <h3>Problems</h3>
            <button type="button" class="close" aria-label="Close" @click="problemsOpen = false"><X :size="16" /></button>
          </div>
          <ul class="problem-list">
            <li v-for="p in problems" :key="p.node.id">
              <button type="button" class="link-row" @click="goTo(p.node)">{{ nodeTitle(p.node) }}<span class="muted">{{ nodeSub(p.node) }}</span></button>
              <p v-for="t in p.node.problems" :key="t">{{ t }}</p>
            </li>
          </ul>
        </aside>

        <aside v-else-if="node" class="side" :aria-label="nodeTitle(node)">
          <div class="side-head">
            <div>
              <h3>{{ nodeTitle(node) }}</h3>
              <p v-if="nodeSub(node)" class="muted">{{ nodeSub(node) }}</p>
            </div>
            <button type="button" class="close" aria-label="Close" @click="selected = ''"><X :size="16" /></button>
          </div>
          <div v-if="editPath(node) || canFocus(node)" class="side-actions">
            <router-link v-if="editPath(node)" class="btn-secondary" :to="editPath(node)">{{ mapType(node.type).tone === 'end' ? 'Open' : 'Edit' }}</router-link>
            <button v-if="canFocus(node)" type="button" class="btn-secondary" @click="setFrom(node.id)">Show only this</button>
          </div>
          <div v-if="node.problems?.length" class="side-problems">
            <p v-for="t in node.problems" :key="t"><TriangleAlert :size="14" aria-hidden="true" /><span>{{ t }}</span></p>
          </div>
          <ul v-if="node.details?.length" class="plain">
            <li v-for="d in node.details" :key="d">{{ d }}</li>
          </ul>
          <template v-if="node.members?.length">
            <h4>{{ node.type === 'number_group' ? 'Numbers' : 'Rings' }}</h4>
            <ul class="ways">
              <li v-for="(m, i) in node.members" :key="i">
                <button v-if="m.node" type="button" class="link-row" @click="setFrom(m.node)">{{ m.label }}<span v-if="m.sub" class="muted">{{ m.sub }}</span></button>
                <router-link v-else-if="m.type === 'extension'" class="link-row" :to="`/admin/extensions/${m.ref_id}`">{{ m.label }}</router-link>
                <span v-else class="link-row">{{ m.label }}</span>
              </li>
            </ul>
          </template>
          <template v-if="waysOut.length">
            <h4>Calls go to</h4>
            <ul class="ways">
              <li v-for="w in waysOut" :key="w.edge.id">
                <button type="button" class="link-row" @click="goTo(w.node)">{{ nodeTitle(w.node) }}<span v-if="nodeSub(w.node)" class="muted">{{ nodeSub(w.node) }}</span></button>
                <span v-for="l in w.edge.labels" :key="l" class="why">{{ l }}</span>
                <span v-if="w.edge.live" class="why now">Calls go here now</span>
              </li>
            </ul>
          </template>
          <template v-if="waysIn.length">
            <h4>Calls come from</h4>
            <ul class="ways">
              <li v-for="w in waysIn" :key="w.edge.id">
                <button type="button" class="link-row" @click="goTo(w.node)">{{ nodeTitle(w.node) }}<span v-if="nodeSub(w.node)" class="muted">{{ nodeSub(w.node) }}</span></button>
                <span v-for="l in w.edge.labels" :key="l" class="why">{{ l }}</span>
              </li>
            </ul>
          </template>
        </aside>
      </div>
    </template>

    <div v-else class="list">
      <table>
        <thead>
          <tr><th scope="col">Number</th><th scope="col">First goes to</th><th scope="col">Can end at</th><th scope="col">Problems</th></tr>
        </thead>
        <tbody>
          <tr v-for="r in rows" :key="r.node.id">
            <td>
              <button type="button" class="link-row" @click="openRow(r.node)">{{ nodeTitle(r.node) }}</button>
              <span class="muted">{{ nodeSub(r.node) }}{{ r.node.disabled ? ' (turned off)' : '' }}</span>
            </td>
            <td>{{ r.first.map(fullName).join(', ') }}</td>
            <td>{{ r.ends.map(fullName).join(', ') }}</td>
            <td>{{ r.problems || '' }}</td>
          </tr>
          <tr v-if="!rows.length"><td colspan="4" class="muted">No numbers yet.</td></tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script setup>
// The tenant's routing, worked out by the server from its settings
// (GET /call-map): everything at once, or what follows one number or item.
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { RefreshCw, TriangleAlert, X } from 'lucide-vue-next'
import { callMapAPI } from '../../services/api'
import CallMap from '../../components/flow/CallMap.vue'
import CallFlowSwitches from '../../components/flow/CallFlowSwitches.vue'
import { MAP_TYPES, editPath, mapType } from '../../components/flow/callMapTypes'
import { nodeSub, nodeTitle } from '../../components/flow/callMapText'

const route = useRoute()
const router = useRouter()

const map = ref(null)
const loading = ref(false)
const error = ref('')
const selected = ref('')
const problemsOpen = ref(false)
const personalChoice = ref(null) // null: on for one number, off for all
const unreachedChoice = ref(false)
const diagram = ref(null)
const switches = ref(null)

const load = async () => {
  loading.value = true
  error.value = ''
  try {
    const { data } = await callMapAPI.get()
    map.value = data
  } catch (e) {
    error.value = e.response?.status === 404
      ? 'The server doesn’t have the call map yet. Update the API, then try again.'
      : `Couldn’t load the call flow: ${e.response?.data?.error || e.message}`
  } finally {
    loading.value = false
  }
}
onMounted(load)
const refresh = () => Promise.all([load(), switches.value?.load()])

const byId = computed(() => new Map((map.value?.nodes || []).map((n) => [n.id, n])))
const entries = computed(() => (map.value?.entries || []).map((id) => byId.value.get(id)))

// The view and what to start from live in the address, so they can be linked to.
const view = computed(() => (['list', 'switches'].includes(route.query.view) ? route.query.view : 'diagram'))
const setView = (v) => router.replace({ query: { ...route.query, view: v === 'diagram' ? undefined : v } })
const from = computed(() => (byId.value.has(route.query.from) ? route.query.from : ''))
const setFrom = (id) => {
  selected.value = ''
  router.push({ query: { ...route.query, from: id || undefined } })
}

const ITEMS = ['time_condition', 'call_flow', 'ivr', 'ring_group', 'queue']
const itemGroups = computed(() => ITEMS
  .map((type) => ({ type, label: `${MAP_TYPES[type].label}s`, nodes: (map.value?.nodes || []).filter((n) => n.type === type) }))
  .filter((g) => g.nodes.length))
const canFocus = (n) => n.id !== from.value && byId.value.has(n.id) && (ITEMS.includes(n.type) || n.type === 'number' || n.type === 'route' || n.type === 'extension')
const entryLabel = (n) => (n.label && n.type === 'number' ? `${nodeTitle(n)} · ${n.label}` : nodeTitle(n))
const fullName = (n) => {
  const t = nodeTitle(n)
  const s = nodeSub(n)
  return s && s !== t ? `${t} (${s})` : t
}

const unreachedItems = computed(() => (map.value?.unreached || []).map((id) => byId.value.get(id)).filter((n) => ITEMS.includes(n.type)))
const showPersonal = computed(() => personalChoice.value ?? !!from.value)

const reach = (roots, edges) => {
  const out = new Map()
  edges.forEach((e) => out.set(e.from, [...(out.get(e.from) || []), e]))
  const seen = new Set(roots)
  const todo = [...roots]
  while (todo.length) {
    for (const e of out.get(todo.pop()) || []) {
      if (!seen.has(e.to)) { seen.add(e.to); todo.push(e.to) }
    }
  }
  return seen
}

const shown = computed(() => {
  if (!map.value) return { nodes: [], edges: [] }
  const edges = map.value.edges.filter((e) => showPersonal.value || !e.personal)
  const roots = from.value ? [from.value] : [...map.value.entries]
  if (!from.value && (unreachedChoice.value || !entries.value.length)) roots.push(...unreachedItems.value.map((n) => n.id))
  const seen = reach(roots, edges)
  const part = { nodes: map.value.nodes.filter((n) => seen.has(n.id)), edges: edges.filter((e) => seen.has(e.from)) }
  return from.value ? part : groupNumbers(part)
})

// Many plain numbers going to one place become one card in the overview.
const GROUP_FROM = 4
const groupNumbers = ({ nodes, edges }) => {
  const outs = new Map()
  edges.forEach((e) => outs.set(e.from, [...(outs.get(e.from) || []), e]))
  const sets = new Map()
  for (const n of nodes) {
    const o = outs.get(n.id) || []
    if (n.type !== 'number' || n.disabled || n.problems?.length || o.length !== 1) continue
    sets.set(o[0].to, [...(sets.get(o[0].to) || []), n])
  }
  const hidden = new Set()
  const groups = []
  const links = []
  for (const [to, list] of sets) {
    if (list.length < GROUP_FROM) continue
    list.forEach((n) => hidden.add(n.id))
    const id = `numbers>${to}`
    groups.push({ id, type: 'number_group', label: `${list.length} numbers`,
      members: list.map((n) => ({ label: nodeTitle(n), sub: n.label, type: 'number', node: n.id })) })
    links.push({ id: `${id}:`, from: id, to })
  }
  return { nodes: [...groups, ...nodes.filter((n) => !hidden.has(n.id))], edges: [...links, ...edges.filter((e) => !hidden.has(e.from))] }
}

const shownById = computed(() => new Map(shown.value.nodes.map((n) => [n.id, n])))
const node = computed(() => shownById.value.get(selected.value))
const waysOut = computed(() => shown.value.edges.filter((e) => e.from === selected.value).map((edge) => ({ edge, node: shownById.value.get(edge.to) })))
const waysIn = computed(() => shown.value.edges.filter((e) => e.to === selected.value).map((edge) => ({ edge, node: shownById.value.get(edge.from) })))

const problems = computed(() => {
  const list = from.value ? shown.value.nodes : map.value?.nodes || []
  return list.filter((n) => n.problems?.length).map((n) => ({ node: n }))
})
const problemCount = computed(() => problems.value.reduce((n, p) => n + p.node.problems.length, 0))
const openProblems = () => {
  if (view.value !== 'diagram') setView('diagram')
  problemsOpen.value = !problemsOpen.value
}

const select = (id) => {
  selected.value = id
  problemsOpen.value = false
}
const goTo = (n) => {
  if (!shownById.value.has(n.id)) {
    if (from.value || !unreachedItems.value.includes(n)) personalChoice.value = true
    else unreachedChoice.value = true
  }
  select(n.id)
  diagram.value?.show(n.id)
}
const openRow = (n) => {
  selected.value = ''
  router.push({ query: { ...route.query, view: undefined, from: n.id } })
}
watch(from, () => { selected.value = ''; problemsOpen.value = false; personalChoice.value = null })

const rows = computed(() => {
  const list = from.value ? entries.value.filter((n) => n.id === from.value) : entries.value
  const edges = map.value?.edges || []
  const hasOut = new Set(edges.filter((e) => !e.personal).map((e) => e.from))
  return list.map((n) => {
    const seen = [...reach([n.id], edges.filter((e) => !e.personal))].map((id) => byId.value.get(id))
    const ends = seen.filter((x) => !hasOut.has(x.id))
    return {
      node: n,
      first: edges.filter((e) => e.from === n.id).map((e) => byId.value.get(e.to)),
      ends: ends.filter((x, i) => ends.findIndex((y) => fullName(y) === fullName(x)) === i),
      problems: seen.reduce((s, x) => s + (x.problems?.length || 0), 0),
    }
  })
})
</script>

<style scoped>
.call-flows-page { display: flex; flex-direction: column; height: calc(100vh - var(--header-height) - 2 * var(--spacing-6)); min-height: 520px; background: var(--bg-card); border: 1px solid var(--border-color); border-radius: var(--radius-md); overflow: hidden; }
.view-header { display: flex; justify-content: space-between; align-items: center; gap: 16px; flex-wrap: wrap; padding: 16px 20px; margin: 0; border-bottom: 1px solid var(--border-color); }
.view-header h2 { margin: 0; }
.view-header p { margin: 2px 0 0; }
.header-actions { display: flex; gap: 8px; }
.btn-primary, .btn-secondary { display: inline-flex; align-items: center; gap: 6px; min-height: 34px; padding: 6px 14px; border: 1px solid; border-radius: var(--radius-sm); font-size: 13px; font-weight: 500; text-decoration: none; cursor: pointer; }
.btn-primary { border-color: var(--primary-color); }
.btn-secondary { border-color: var(--border-color); }

.toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 10px 20px; padding: 10px 20px; border-bottom: 1px solid var(--border-color); }
.tool { display: flex; align-items: center; gap: 8px; font-size: 13px; }
.tool label { color: var(--text-secondary); }
.tool .input-field { width: 300px; max-width: 60vw; padding: 7px 10px; font-size: 13px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); background: var(--bg-card); color: var(--text-primary); }
.view-toggle { display: flex; border: 1px solid var(--border-color); border-radius: var(--radius-sm); overflow: hidden; }
.view-toggle button { padding: 7px 12px; border: none; background: none; font-size: 13px; color: var(--text-secondary); cursor: pointer; }
.view-toggle button + button { border-left: 1px solid var(--border-color); }
.view-toggle button[aria-pressed="true"] { background: var(--primary-light); color: var(--primary-text); font-weight: 500; }
.check { display: flex; align-items: center; gap: 6px; font-size: 13px; color: var(--text-main); cursor: pointer; }
.problems-btn { margin-left: auto; display: inline-flex; align-items: center; gap: 6px; padding: 7px 12px; border: 1px solid transparent; border-radius: var(--radius-sm); background: var(--status-warn-bg); color: var(--status-warn); font-size: 13px; font-weight: 500; cursor: pointer; }
.problems-btn:hover { border-color: var(--status-warn); }
button:focus-visible, .link-row:focus-visible, .input-field:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 1px; }

.state { flex: 1; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 12px; padding: 32px; text-align: center; color: var(--text-secondary); }
.state h3, .state p { margin: 0; }
.state p { max-width: 48ch; }
.notice { margin: 0; padding: 10px 20px; font-size: 13px; background: var(--status-info-subtle); border-bottom: 1px solid var(--border-color); }

.stage { flex: 1; min-height: 0; display: flex; }
.stage-map { flex: 1; }
.side { width: 300px; flex-shrink: 0; overflow-y: auto; padding: 16px; border-left: 1px solid var(--border-color); font-size: 13px; }
.side h3 { margin: 0; font-size: 15px; overflow-wrap: anywhere; }
.side h4 { margin: 20px 0 4px; font-size: 13px; font-weight: 600; color: var(--text-primary); }
.side p { margin: 0; }
.side-head { display: flex; justify-content: space-between; align-items: flex-start; gap: 8px; }
.close { display: grid; place-items: center; width: 28px; height: 28px; flex-shrink: 0; border: none; border-radius: var(--radius-sm); background: none; color: var(--text-muted); cursor: pointer; }
.close:hover { background: var(--bg-app); color: var(--text-primary); }
.side-actions { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 12px; }
.side-problems { display: grid; gap: 8px; margin-top: 14px; padding: 10px 12px; border-radius: var(--radius-sm); background: var(--status-warn-subtle); color: var(--status-warn); }
.side-problems p { display: flex; gap: 8px; line-height: 1.45; }
.side-problems svg { flex-shrink: 0; margin-top: 2px; }
.side-problems span { overflow-wrap: anywhere; min-width: 0; }
.plain, .ways, .problem-list { list-style: none; padding: 0; margin: 0; }
.plain { margin-top: 14px; display: grid; gap: 4px; color: var(--text-secondary); overflow-wrap: anywhere; }
.ways li { padding: 8px 0; border-top: 1px solid var(--border-color); }
.ways li:first-child { border-top: none; }
.link-row { display: block; width: 100%; padding: 0; border: none; background: none; text-align: left; font: inherit; font-weight: 500; color: var(--text-primary); text-decoration: none; overflow-wrap: anywhere; }
button.link-row, a.link-row { color: var(--primary-color); cursor: pointer; }
button.link-row:hover, a.link-row:hover { text-decoration: underline; }
.link-row .muted { display: block; font-weight: 400; }
.muted { font-size: 12px; color: var(--text-muted); }
.why { display: block; margin-top: 2px; color: var(--text-secondary); }
.why.now { color: var(--status-good); font-weight: 500; }
.problem-list li { padding: 12px 0; border-top: 1px solid var(--border-color); }
.problem-list li:first-child { border-top: none; }
.problem-list p { margin-top: 6px; line-height: 1.45; color: var(--text-main); overflow-wrap: anywhere; }

.list { flex: 1; overflow: auto; }
table { width: 100%; border-collapse: collapse; font-size: 13px; }
th { position: sticky; top: 0; padding: 10px 20px; text-align: left; font-weight: 600; color: var(--text-secondary); background: var(--bg-hover); border-bottom: 1px solid var(--border-color); }
td { padding: 12px 20px; vertical-align: top; border-bottom: 1px solid var(--border-color); line-height: 1.45; }
td .link-row { white-space: nowrap; font-variant-numeric: tabular-nums; }

@media (max-width: 900px) {
  .call-flows-page { height: auto; }
  .stage { flex-direction: column; }
  .stage-map { flex: none; height: 60vh; }
  .side { width: auto; border-left: none; border-top: 1px solid var(--border-color); }
}
</style>
