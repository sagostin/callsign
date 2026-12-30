// Where a call can be sent, as the server describes it for this tenant.
//
// GET /destinations returns the destination types the tenant can use right
// now (types whose module is off are left out), in display order, each with
// the items that can be picked:
//   [{ type, label, target: 'entity'|'mailbox'|'number'|'none',
//      options: [{ value, id, label, detail }] }]
//
// Every <DestinationPicker> and destination label on a page shares one copy:
// the list is fetched once per page (tenant + path) however many pickers ask
// for it, and refresh() fetches it again.

import { reactive } from 'vue'
import { destinationsAPI, extensionPortalAPI } from './api'
import { getTenantId } from './tenantContext'

const state = reactive({
  key: null,
  types: [],
  loaded: false,
  loading: false,
  error: null,
})

let inflight = null
let inflightKey = null

// Portal users have a list of their own: what they could dial.
const inPortal = () => !/^\/(t\/|admin|system)/.test(window.location.pathname)

const pageKey = () => `${getTenantId() || ''}|${window.location.pathname}`

const asList = (data) => (Array.isArray(data) ? data : Array.isArray(data?.data) ? data.data : [])

export function loadDestinations(force = false) {
  const key = pageKey()
  if (!force) {
    if (inflight && inflightKey === key) return inflight
    if (state.loaded && state.key === key) return Promise.resolve(state.types)
  }
  state.loading = true
  inflightKey = key
  const p = (inPortal() ? extensionPortalAPI.getDestinations() : destinationsAPI.list())
    .then((res) => {
      if (inflightKey !== key) return state.types // a newer load replaced this one
      state.types = asList(res.data).map((t) => ({ ...t, options: Array.isArray(t.options) ? t.options : [] }))
      state.key = key
      state.loaded = true
      state.error = null
      return state.types
    })
    .catch((err) => {
      if (inflightKey === key) {
        state.error = err?.message || 'Failed to load destinations'
        state.key = key
      }
      return state.types
    })
    .finally(() => {
      if (inflight === p) {
        inflight = null
        inflightKey = null
        state.loading = false
      }
    })
  inflight = p
  return p
}

const humanize = (type) => {
  const s = String(type || '').replace(/_/g, ' ')
  return s.charAt(0).toUpperCase() + s.slice(1)
}

export function findType(type) {
  return state.types.find((t) => t.type === type) || null
}

export function typeLabel(type) {
  return findType(type)?.label || humanize(type)
}

// The option a stored target points at. Saved data may hold the item's value
// (extension number / mailbox), its numeric id, or (older IVR references) a
// uuid or name, so all of those match.
export function findOption(type, target) {
  if (target === '' || target === null || target === undefined) return null
  const t = typeof type === 'string' ? findType(type) : type
  if (!t) return null
  const s = String(target)
  return t.options.find((o) => String(o.value) === s)
    || t.options.find((o) => o.id !== undefined && o.id !== null && String(o.id) === s)
    || t.options.find((o) => (o.uuid && o.uuid === s) || (Array.isArray(o.aliases) && o.aliases.map(String).includes(s)))
    || t.options.find((o) => o.name && o.name === s)
    || null
}

// "Queue 8000 · Support", "Outside number +15551234", "Hang up",
// "Ring group 6005 (not found)".
export function describeDestination(type, target) {
  if (!type) return ''
  const t = findType(type)
  const label = t?.label || humanize(type)
  const kind = t?.target
  if (kind === 'none') return label
  if (target === '' || target === null || target === undefined) return label
  if (kind === 'entity' || kind === 'mailbox') {
    const o = findOption(t, target)
    if (o) return `${label} ${o.label}`
    return state.loaded ? `${label} ${target} (not found)` : `${label} ${target}`
  }
  return `${label} ${target}`
}

// "Used by: Ring group Sales (timeout destination), Number +1555…", or ''
// when nothing routes to the item (or the check fails: it must not block a
// delete).
export async function usedByText(type, target) {
  if (target === '' || target === null || target === undefined) return ''
  try {
    const res = await destinationsAPI.usage(type, String(target))
    const refs = asList(res.data)
    if (!refs.length) return ''
    await loadDestinations()
    const parts = refs.map((r) => {
      const kind = r.kind === 'number' ? 'Number' : r.kind === 'routing_rule' ? 'Routing rule' : typeLabel(r.kind)
      const name = r.name || (r.id !== undefined ? `#${r.id}` : '')
      return `${kind} ${name}${r.field ? ` (${r.field})` : ''}`.trim()
    })
    return `Used by: ${parts.join(', ')}`
  } catch {
    return ''
  }
}

export function useDestinations() {
  loadDestinations()
  return {
    destinationState: state,
    refresh: () => loadDestinations(true),
    findType,
    findOption,
    typeLabel,
    describeDestination,
    usedByText,
  }
}
