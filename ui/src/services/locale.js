import { reactive } from 'vue'
import api from './api'

// What the tenant's country and time zone are (the provider's on system
// pages), so that examples in fields and new things start from them.
//
// useLocale() returns it at once, with neutral values until it has loaded.
// Await loadLocale() where a form's starting values depend on it.
export const locale = reactive({
  country: '', calling_code: '', timezone: '', example: '+442079460958', example_dialled: '', date_format: 'YYYY-MM-DD', time_format: '24h',
})

let scope = null
let loading = null

// Which tenant a request made now is for: see tenantContext.js.
const here = () => (location.pathname.match(/^\/t\/(\d+)/)?.[1] ?? (location.pathname.startsWith('/system') ? 'system' : 'own'))

export function loadLocale() {
  const now = here()
  if (loading && scope === now) return loading
  scope = now
  loading = api.get('/locale').then((r) => {
    if (scope === now) Object.assign(locale, r.data)
    return locale
  }).catch(() => {
    if (scope === now) loading = null // asked again next time
    return locale
  })
  return loading
}

// After the tenant's settings were saved, or someone signed out.
export function forgetLocale() { loading = null }

export function useLocale() {
  loadLocale()
  return locale
}
