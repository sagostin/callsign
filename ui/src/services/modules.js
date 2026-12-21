// Capability modules (voicemail, ...) for the current tenant.
//
// The API decides whether a module is on (tenant override, then plan, then
// default). Pages use isModuleEnabled() to hide navigation, tabs and
// destination choices for modules the tenant doesn't have. Until the state
// has loaded every module counts as on, so nothing flickers away and back.

import { reactive } from 'vue'
import { tenantSettingsAPI } from './api'
import { getTenantId } from './tenantContext'

const state = reactive({
  tenantId: null,
  modules: [], // [{ key, label, description, effects, enabled, source, allowed_by_plan, override, plan_value }]
  loaded: false,
})

let inflight = null

export function loadModules(force = false) {
  const tenantId = getTenantId()
  if (!force && state.loaded && state.tenantId === tenantId) return Promise.resolve(state.modules)
  if (inflight && !force) return inflight
  inflight = tenantSettingsAPI.listModules()
    .then((res) => {
      state.modules = Array.isArray(res.data) ? res.data : []
      state.tenantId = tenantId
      state.loaded = true
      return state.modules
    })
    .catch(() => state.modules) // keep defaults (everything on) if it fails
    .finally(() => { inflight = null })
  return inflight
}

// Replace the cached list, e.g. with the response from setModule.
export function setModules(list) {
  state.modules = list || []
  state.tenantId = getTenantId()
  state.loaded = true
}

export function isModuleEnabled(key) {
  if (!state.loaded || state.tenantId !== getTenantId()) return true
  const m = state.modules.find((x) => x.key === key)
  return m ? m.enabled : true
}

export function useModules() {
  return { moduleState: state, loadModules, isModuleEnabled, setModules }
}

// Destination types whose module key differs from the type.
const DEST_MODULE = { queue: 'call_center' }
const moduleFor = (key) => DEST_MODULE[key] || key

// For destination pickers: show a module's option when the module is on, or
// when the record already uses it (so existing settings stay visible and can
// be changed, rather than silently showing something else).
// key is a module key or a destination type (queue -> call_center).
export function moduleOptionVisible(key, current) {
  return isModuleEnabled(moduleFor(key)) || current === key
}

// The option's label, marked when the module is off.
export function moduleOptionLabel(key, label) {
  return isModuleEnabled(moduleFor(key)) ? label : `${label} (turned off)`
}

// A default destination type for new records: preferred when its module is
// on, otherwise fallback.
export function defaultDestType(preferred, fallback = 'hangup') {
  return isModuleEnabled(moduleFor(preferred)) ? preferred : fallback
}
